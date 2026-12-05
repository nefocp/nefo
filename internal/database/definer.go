package database

import (
	"bytes"
	"io"
	"sync/atomic"
)

// definerRewriter makes every DEFINER clause of a dump name the account
// that runs the import, while the dump streams through, so that the
// triggers, views, stored routines and events an import creates run as
// that account (which may only use the database, see Import) and never as
// another user, such as root@localhost:
//
//	CREATE DEFINER=`root`@`localhost` PROCEDURE …             (routines)
//	CREATE ALGORITHM=UNDEFINED DEFINER=root@localhost SQL SECURITY DEFINER VIEW …
//	/*!50013 DEFINER=`root`@`localhost` SQL SECURITY DEFINER */  (views)
//	/*!50017 DEFINER=`root`@`localhost`*/                      (triggers)
//	/*!50020 DEFINER=…*/, /*!50117 DEFINER=…*/                 (routines, events)
//
// all say DEFINER=CURRENT_USER afterwards. The import account has no
// privilege to name another definer, so the server refuses a DEFINER
// clause this misses: the rewriting keeps such dumps importing, and the
// server's refusal is what makes them safe.
//
// It reads the SQL as the server and the mariadb client do, so text inside
// string literals, quoted names and comments never changes: a row holding
// "DEFINER=`root`@`localhost`" imports as it is. A DEFINER clause is one
// only where the grammar has it, right after CREATE, OR REPLACE, ALTER or
// ALGORITHM = …; executable comments (/*!50017 …*/, /*M!…*/) are SQL, as
// the server runs them. DELIMITER lines change nothing here: the delimiter
// only splits statements, and a clause is always inside one. Memory stays
// at the read buffer plus at most one held-back clause, whatever the size
// of the dump.
type definerRewriter struct {
	src io.Reader
	in  []byte
	err error // from src, returned once everything before it is out

	out  []byte // processed bytes; out[sent:] not handed out yet
	sent int

	st    lexSt
	quote byte // the quote that lxQuoteEnd saw
	exec  int  // depth of the executable comments the lexer is in
	ver   int  // digits read after /*! or /*M!

	// The word (identifier, keyword or number) being read: where it starts
	// in out and its first bytes in upper case. A word that may still turn
	// out to be DEFINER is held back until it ends.
	inWord    bool
	wordStart int // -1: not held back (too long for a keyword)
	word      [16]byte
	wordLen   int // the whole word's
	one       [1]byte

	// The last three tokens of SQL (words, quoted names and strings,
	// punctuation), newest first. Space and comments don't count; gap says
	// that some came after the newest.
	prev [3]token
	gap  bool

	// The DEFINER clause being read: from out[clauseStart] (-1: none) to
	// out[clauseEnd], the end of its last complete token.
	ds          defState
	clauseStart int
	clauseEnd   int

	// DEFINER clauses made CURRENT_USER. Atomic: Import reads it when the
	// client has exited, which may be before the copy to its stdin stopped.
	rewritten atomic.Int64
}

type lexSt uint8

const (
	lxNormal     lexSt = iota
	lxSingle           // '…
	lxSingleEsc        // '…\
	lxDouble           // "…
	lxDoubleEsc        // "…\
	lxBacktick         // `…
	lxQuoteEnd         // a closing quote: a second one right after it is a quote inside
	lxLine             // -- or # comment, to the end of the line
	lxBlock            // /* … comment
	lxBlockStar        // /* … *
	lxDash             // -
	lxDash2            // --
	lxSlash            // /
	lxSlashStar        // /*
	lxSlashStarM       // /*M
	lxVersion          // /*! or /*M!, reading the version's digits
	lxStar             // * in an executable comment: */ may end it
)

// token is a token of SQL, as far as DEFINER clauses go.
type token uint8

const (
	tkNone token = iota
	tkOther
	tkQuoted
	tkEq
	tkAt
	tkDot
	tkOpen
	tkClose
	tkCreate
	tkOr
	tkReplace
	tkAlter
	tkAlgorithm
	tkAlgValue // UNDEFINED, MERGE, TEMPTABLE
	tkDefiner
	tkCurrentUser // CURRENT_USER, CURRENT_ROLE
)

var definerKeywords = map[string]token{
	"CREATE": tkCreate, "OR": tkOr, "REPLACE": tkReplace, "ALTER": tkAlter,
	"ALGORITHM": tkAlgorithm, "UNDEFINED": tkAlgValue, "MERGE": tkAlgValue, "TEMPTABLE": tkAlgValue,
	"DEFINER": tkDefiner, "CURRENT_USER": tkCurrentUser, "CURRENT_ROLE": tkCurrentUser,
}

// defState is where the rewriter is in a DEFINER clause:
// DEFINER = user[@host] or DEFINER = CURRENT_USER[()].
type defState uint8

const (
	dsNone      defState = iota
	dsEq                 // DEFINER, wants =
	dsUser               // DEFINER =, wants the user
	dsAfterUser          // the user: complete, unless @host follows
	dsHost               // user @, wants the host
	dsHostWord           // an unquoted host: complete, unless .more follows
	dsHostDot            // an unquoted host and a dot, wants the next part
	dsAfterCU            // CURRENT_USER: complete, unless () follows
	dsCUOpen             // CURRENT_USER (, wants )
)

// maxClause bounds a held-back DEFINER clause: a longer one (no account
// name is that long) passes through unchanged, for the server to judge.
const maxClause = 4 << 10

const definerSQL = "DEFINER=CURRENT_USER"

func newDefinerRewriter(r io.Reader) *definerRewriter {
	return &definerRewriter{src: r, in: make([]byte, 64<<10), wordStart: -1, clauseStart: -1}
}

func (f *definerRewriter) Read(p []byte) (int, error) {
	for {
		if end := f.ready(); end > f.sent {
			n := copy(p, f.out[f.sent:end])
			f.sent += n
			f.compact()
			return n, nil
		}
		if f.err != nil {
			return 0, f.err
		}
		n, err := f.src.Read(f.in)
		f.process(f.in[:n])
		if err != nil {
			f.finish()
			f.err = err
		}
	}
}

// ready is how far out may be handed out: up to a word that may be
// DEFINER, or a DEFINER clause being read.
func (f *definerRewriter) ready() int {
	switch {
	case f.clauseStart >= 0:
		return f.clauseStart
	case f.inWord && f.wordStart >= 0:
		return f.wordStart
	}
	return len(f.out)
}

// compact drops what was handed out from the buffer.
func (f *definerRewriter) compact() {
	switch {
	case f.sent == len(f.out):
		f.out, f.sent = f.out[:0], 0
	case f.sent >= 32<<10:
		n := copy(f.out, f.out[f.sent:])
		f.out = f.out[:n]
		if f.wordStart >= 0 {
			f.wordStart -= f.sent
		}
		if f.clauseStart >= 0 {
			f.clauseStart -= f.sent
			f.clauseEnd -= f.sent
		}
		f.sent = 0
	}
}

// process runs the lexer over a piece of the dump.
func (f *definerRewriter) process(b []byte) {
	for i := 0; i < len(b); {
		switch {
		case f.st == lxSingle || f.st == lxDouble || f.st == lxBacktick || f.st == lxLine || f.st == lxBlock:
			// Inside a string, a quoted name or a comment, which is most of
			// a dump: go straight to the next byte that may end it.
			j := f.skip(b[i:])
			f.out = append(f.out, b[i:i+j]...)
			i += j
			f.limitClause()
			if i == len(b) {
				return
			}
		case f.st == lxNormal && sqlClass[b[i]] == clWord:
			j := i + 1
			for j < len(b) && sqlClass[b[j]] == clWord {
				j++
			}
			f.wordBytes(b[i:j])
			if j < len(b) {
				f.endWord()
			}
			i = j
			f.limitClause()
			continue
		case f.st == lxNormal && f.ds == dsNone && !f.inWord && sqlClass[b[i]] >= clSpace:
			// Space, commas and semicolons, as between the values of an
			// INSERT: nothing that could start a DEFINER clause.
			j, punct := i, false
			for ; j < len(b) && sqlClass[b[j]] >= clSpace; j++ {
				if sqlClass[b[j]] == clPunct {
					punct = true
				}
			}
			f.out = append(f.out, b[i:j]...)
			if punct {
				f.prev = [3]token{tkOther, tkOther, tkOther}
			}
			f.gap = !punct || sqlClass[b[j-1]] == clSpace
			i = j
			continue
		}
		f.feed(b[i])
		i++
		f.limitClause()
	}
}

// limitClause gives up a DEFINER clause that grows too long.
func (f *definerRewriter) limitClause() {
	if f.clauseStart >= 0 && len(f.out)-f.clauseStart > maxClause {
		f.cancel()
	}
}

// skip returns how many bytes at the start of b stay in the current
// string, quoted name or comment.
func (f *definerRewriter) skip(b []byte) int {
	var end byte
	switch f.st {
	case lxSingle:
		end = '\''
	case lxDouble:
		end = '"'
	case lxBacktick:
		end = '`'
	case lxLine:
		end = '\n'
	case lxBlock:
		end = '*'
	}
	j := bytes.IndexByte(b, end)
	if j < 0 {
		j = len(b)
	}
	if f.st == lxSingle || f.st == lxDouble {
		// A backslash before the quote escapes the next byte.
		if k := bytes.IndexByte(b[:j], '\\'); k >= 0 {
			j = k
		}
	}
	return j
}

// The classes of bytes outside strings, quoted names and comments.
const (
	clOther = iota
	clWord  // part of a word: a name, keyword or number
	clSpace // space, which only separates tokens
	clPunct // , and ;, which are neither part of a DEFINER clause nor of what may come before one
)

var sqlClass = func() (t [256]uint8) {
	for c := range 256 {
		switch {
		case c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80:
			t[c] = clWord
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' || c == '\v':
			t[c] = clSpace
		case c == ',' || c == ';':
			t[c] = clPunct
		}
	}
	return t
}()

func isWordByte(c byte) bool { return sqlClass[c] == clWord }

func isSQLSpace(c byte) bool { return sqlClass[c] == clSpace }

// feed runs the lexer on one byte.
func (f *definerRewriter) feed(c byte) {
	switch f.st {
	case lxNormal:
		f.normal(c)
	case lxSingle, lxDouble:
		f.out = append(f.out, c)
		switch {
		case c == '\\' && f.st == lxSingle:
			f.st = lxSingleEsc
		case c == '\\':
			f.st = lxDoubleEsc
		case c == '\'' && f.st == lxSingle, c == '"' && f.st == lxDouble:
			f.st, f.quote = lxQuoteEnd, c
		}
	case lxSingleEsc:
		f.out = append(f.out, c)
		f.st = lxSingle
	case lxDoubleEsc:
		f.out = append(f.out, c)
		f.st = lxDouble
	case lxBacktick:
		f.out = append(f.out, c)
		if c == '`' {
			f.st, f.quote = lxQuoteEnd, c
		}
	case lxQuoteEnd:
		if c == f.quote { // '' or `` in a string or name: it goes on
			f.out = append(f.out, c)
			switch c {
			case '\'':
				f.st = lxSingle
			case '"':
				f.st = lxDouble
			default:
				f.st = lxBacktick
			}
			return
		}
		f.st = lxNormal
		f.token(tkQuoted)
		f.normal(c)
	case lxLine:
		f.out = append(f.out, c)
		if c == '\n' {
			f.st = lxNormal
		}
	case lxBlock:
		f.out = append(f.out, c)
		if c == '*' {
			f.st = lxBlockStar
		}
	case lxBlockStar:
		f.out = append(f.out, c)
		switch c {
		case '/':
			f.st = lxNormal
		case '*':
		default:
			f.st = lxBlock
		}
	case lxDash:
		if c == '-' {
			f.st = lxDash2
			return
		}
		f.st = lxNormal
		f.out = append(f.out, '-')
		f.token(tkOther)
		f.normal(c)
	case lxDash2:
		f.out = append(f.out, '-', '-')
		if c <= ' ' { // -- and a space or a control character
			f.comment()
			f.st = lxLine
			f.feed(c)
			return
		}
		f.st = lxNormal
		f.token(tkOther)
		f.token(tkOther)
		f.normal(c)
	case lxSlash:
		if c == '*' {
			f.st = lxSlashStar
			return
		}
		f.st = lxNormal
		f.out = append(f.out, '/')
		f.token(tkOther)
		f.normal(c)
	case lxSlashStar:
		switch c {
		case '!':
			f.out = append(f.out, '/', '*', '!')
			f.st, f.ver = lxVersion, 0
		case 'M':
			f.st = lxSlashStarM
		default:
			f.out = append(f.out, '/', '*')
			f.comment()
			f.st = lxBlock
			f.feed(c)
		}
	case lxSlashStarM:
		if c == '!' {
			f.out = append(f.out, '/', '*', 'M', '!')
			f.st, f.ver = lxVersion, 0
			return
		}
		f.out = append(f.out, '/', '*', 'M')
		f.comment()
		f.st = lxBlock
		f.feed(c)
	case lxVersion:
		if c >= '0' && c <= '9' && f.ver < 6 {
			f.out = append(f.out, c)
			f.ver++
			return
		}
		// An executable comment: what it holds is SQL, and its markers
		// are no tokens (the server reads /*!50003 CREATE*/ /*!50017
		// DEFINER=…*/ as CREATE DEFINER=…).
		f.exec++
		f.marker()
		f.st = lxNormal
		f.normal(c)
	case lxStar:
		f.st = lxNormal
		if c == '/' {
			f.out = append(f.out, '*', '/')
			f.exec--
			f.marker()
			return
		}
		f.out = append(f.out, '*')
		f.token(tkOther)
		f.normal(c)
	}
}

// wordBytes reads bytes of a word.
func (f *definerRewriter) wordBytes(w []byte) {
	if !f.inWord {
		f.inWord, f.wordStart, f.wordLen = true, len(f.out), 0
	}
	if n := len(f.word) - f.wordLen; n > 0 {
		for i, c := range w[:min(n, len(w))] {
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			f.word[f.wordLen+i] = c
		}
	}
	f.wordLen += len(w)
	if f.wordLen > len(f.word) {
		f.wordStart = -1 // too long for a keyword: no need to hold it back
	}
	f.out = append(f.out, w...)
}

// normal reads one byte of SQL outside strings, quoted names and comments.
func (f *definerRewriter) normal(c byte) {
	if isWordByte(c) {
		f.one[0] = c
		f.wordBytes(f.one[:])
		return
	}
	if f.inWord {
		f.endWord()
	}
	switch {
	case isSQLSpace(c):
		f.out = append(f.out, c)
		f.gap = true
	case c == '\'':
		f.out = append(f.out, c)
		f.st = lxSingle
	case c == '"':
		f.out = append(f.out, c)
		f.st = lxDouble
	case c == '`':
		f.out = append(f.out, c)
		f.st = lxBacktick
	case c == '#':
		f.comment()
		f.out = append(f.out, c)
		f.st = lxLine
	case c == '-':
		f.st = lxDash
	case c == '/':
		f.st = lxSlash
	case c == '*' && f.exec > 0:
		f.st = lxStar
	default:
		f.out = append(f.out, c)
		switch c {
		case '=':
			f.token(tkEq)
		case '@':
			f.token(tkAt)
		case '.':
			f.token(tkDot)
		case '(':
			f.token(tkOpen)
		case ')':
			f.token(tkClose)
		default:
			f.token(tkOther)
		}
	}
}

// endWord ends the word being read, whose bytes are in out.
func (f *definerRewriter) endWord() {
	f.inWord = false
	start := f.wordStart
	f.wordStart = -1
	t := tkOther
	if n := f.wordLen; n >= 2 && n <= 12 {
		switch f.word[0] { // the keywords' first letters, to skip numbers and most names
		case 'A', 'C', 'D', 'M', 'O', 'R', 'T', 'U':
			if k, ok := definerKeywords[string(f.word[:n])]; ok {
				t = k
			}
		}
	}
	if t == tkDefiner && f.ds == dsNone && f.definerPlace() {
		f.ds, f.clauseStart, f.clauseEnd = dsEq, start, len(f.out)
		f.gap = false
		f.shift(t)
		return
	}
	f.token(t)
}

// definerPlace tells whether the tokens before a DEFINER keyword make it
// the start of a DEFINER clause.
func (f *definerRewriter) definerPlace() bool {
	switch f.prev[0] {
	case tkCreate, tkReplace, tkAlter:
		return true
	case tkAlgValue:
		return f.prev[1] == tkEq && f.prev[2] == tkAlgorithm
	}
	return false
}

func (f *definerRewriter) shift(t token) {
	f.prev[2], f.prev[1], f.prev[0] = f.prev[1], f.prev[0], t
}

// comment notes a comment, which is space to the server. In a DEFINER
// clause it changes nothing: should the clause go on, it is replaced with
// the rest.
func (f *definerRewriter) comment() { f.gap = true }

// marker notes the start or end of an executable comment. A DEFINER clause
// ends there; one that is not complete is left as it is.
func (f *definerRewriter) marker() {
	f.gap = true
	switch f.ds {
	case dsNone:
	case dsAfterUser, dsHostWord, dsAfterCU:
		f.rewrite()
	default:
		f.cancel()
	}
}

// token takes a complete token, whose bytes are in out.
func (f *definerRewriter) token(t token) {
	adjacent := !f.gap
	f.gap = false
	switch f.ds {
	case dsNone:
	case dsEq:
		if t != tkEq {
			f.cancel()
			break
		}
		f.ds, f.clauseEnd = dsUser, len(f.out)
		return
	case dsUser:
		switch t {
		case tkCurrentUser:
			f.ds, f.clauseEnd = dsAfterCU, len(f.out)
			return
		case tkEq, tkAt, tkDot, tkOpen, tkClose:
			f.cancel()
		default: // a name, quoted or not (keywords are fine as names)
			f.ds, f.clauseEnd = dsAfterUser, len(f.out)
			return
		}
	case dsAfterUser:
		if t == tkAt {
			f.ds = dsHost
			return
		}
		f.rewrite() // a user without a host; t comes after the clause
	case dsHost:
		switch t {
		case tkQuoted:
			f.clauseEnd = len(f.out)
			f.rewrite()
			return
		case tkEq, tkAt, tkDot, tkOpen, tkClose:
			f.cancel()
		default:
			// An unquoted host (localhost, 127.0.0.1) follows the @ at
			// once: the server reads root@ PROCEDURE as no host.
			if !adjacent {
				f.cancel()
				break
			}
			f.ds, f.clauseEnd = dsHostWord, len(f.out)
			return
		}
	case dsHostWord:
		if t == tkDot && adjacent {
			f.ds = dsHostDot
			return
		}
		f.rewrite()
	case dsHostDot:
		switch t {
		case tkQuoted, tkEq, tkAt, tkDot, tkOpen, tkClose:
			f.cancel()
		default:
			if !adjacent {
				f.cancel()
				break
			}
			f.ds, f.clauseEnd = dsHostWord, len(f.out)
			return
		}
	case dsAfterCU:
		if t == tkOpen {
			f.ds = dsCUOpen
			return
		}
		f.rewrite()
	case dsCUOpen:
		if t == tkClose {
			f.clauseEnd = len(f.out)
			f.rewrite()
			return
		}
		f.cancel()
	}
	f.shift(t)
}

// rewrite replaces the DEFINER clause with DEFINER=CURRENT_USER; what came
// after its last token stays.
func (f *definerRewriter) rewrite() {
	start, end := f.clauseStart, f.clauseEnd
	f.ds, f.clauseStart = dsNone, -1
	tail := len(f.out) - end
	n := start + len(definerSQL) + tail
	if n > len(f.out) {
		f.out = append(f.out, make([]byte, n-len(f.out))...)
	}
	copy(f.out[start+len(definerSQL):], f.out[end:end+tail])
	copy(f.out[start:], definerSQL)
	f.out = f.out[:n]
	f.rewritten.Add(1)
}

// cancel leaves a DEFINER clause that is not one this understands as it
// is: the server refuses it unless it names the import account.
func (f *definerRewriter) cancel() { f.ds, f.clauseStart = dsNone, -1 }

// finish ends the dump: what the lexer still holds goes out.
func (f *definerRewriter) finish() {
	switch f.st {
	case lxQuoteEnd:
		f.token(tkQuoted)
	case lxDash:
		f.out = append(f.out, '-')
	case lxDash2:
		f.out = append(f.out, '-', '-')
	case lxSlash:
		f.out = append(f.out, '/')
	case lxSlashStar:
		f.out = append(f.out, '/', '*')
	case lxSlashStarM:
		f.out = append(f.out, '/', '*', 'M')
	case lxStar:
		f.out = append(f.out, '*')
	}
	f.st = lxNormal
	if f.inWord {
		f.endWord()
	}
	switch f.ds {
	case dsNone:
	case dsAfterUser, dsHostWord, dsAfterCU:
		f.rewrite()
	default:
		f.cancel()
	}
}

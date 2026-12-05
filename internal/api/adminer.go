package api

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/nefocp/nefo/internal/hosting"
)

// isAdminer reports whether a request (path after the entrance) is for the
// Adminer database UI, which has its own CSP and CSRF tokens.
func isAdminer(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/adminer/") }

// isPhpMyAdmin is isAdminer for phpMyAdmin.
func isPhpMyAdmin(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/phpmyadmin/") }

// isDBTool reports whether a request is for one of the database web UIs
// behind the sign-in, which send their own CSP and check their own CSRF
// tokens.
func isDBTool(r *http.Request) bool { return isAdminer(r) || isPhpMyAdmin(r) }

// The database tools.
const (
	toolAdminer    = "Adminer"
	toolPhpMyAdmin = "phpMyAdmin"
)

// handleAdminer forwards signed-in requests to Adminer on its internal port.
func (s *Server) handleAdminer(w http.ResponseWriter, r *http.Request, a *authed) {
	addr, token := s.hosting.AdminerTarget(r.Context())
	s.proxyDBTool(w, r, toolAdminer, addr, hosting.AdminerTokenHeader, token)
}

// handlePhpMyAdmin forwards signed-in requests to phpMyAdmin on its
// internal port. Like Adminer's, the route is for browser sessions only
// (s.sessionOnly): an API key cannot reach it.
func (s *Server) handlePhpMyAdmin(w http.ResponseWriter, r *http.Request, a *authed) {
	addr, token := s.hosting.PhpMyAdminTarget(r.Context())
	s.proxyDBTool(w, r, toolPhpMyAdmin, addr, hosting.PhpMyAdminTokenHeader, token)
}

// proxyDBTool forwards a request to a database web UI's internal server at
// addr with its secret token in tokenHeader. The panel's own cookies stay
// behind.
//
// The tools run on the panel's own address, so a page of theirs that ran a
// script chosen by someone else could use the panel's API as the signed-in
// administrator. Their pages carry their own CSP; on top of it the proxy
// refuses phpMyAdmin's transformation wrapper (it sends a database cell
// with a Content-Type taken from the address: a hostile website's table
// could hold an SVG with a script in it), and keeps whatever else the tools
// answer from running on the panel's address (hardenDBToolResponse).
func (s *Server) proxyDBTool(w http.ResponseWriter, r *http.Request, tool, addr, tokenHeader, token string) {
	if addr == "" {
		http.NotFound(w, r)
		return
	}
	// A request for phpMyAdmin's transformation wrapper goes through only
	// as a bitmap image (pmaWrapperImage); wrapperImage is the type its
	// answer must have ("" for any bitmap type).
	wrapper, wrapperImage := false, ""
	if tool == toolPhpMyAdmin {
		switch isWrapper, tooLarge := pmaWrapperRequest(r); {
		case tooLarge:
			http.Error(w, "This form is too large for the panel to check.", http.StatusRequestEntityTooLarge)
			return
		case isWrapper:
			ct, ok := pmaWrapperImage(r)
			if !ok {
				s.log.Warn("database tool proxy: refused the phpMyAdmin transformation wrapper", "path", r.URL.Path)
				http.Error(w, pmaWrapperRefused, http.StatusForbidden)
				return
			}
			wrapper, wrapperImage = true, ct
			w.Header().Set("X-Content-Type-Options", "nosniff") // also set by securityHeaders
		}
	}
	asset, script := dbToolAsset(tool, r)
	entrance := s.cfg.Entrance
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			// The tools build their links and cookie paths from the full path.
			pr.Out.URL = &url.URL{Scheme: "http", Host: addr, Path: "/" + entrance + pr.In.URL.Path, RawQuery: pr.In.URL.RawQuery}
			pr.Out.Host = pr.In.Host // they compare the Origin with the Host
			// A browser cannot pass either tool's token along.
			pr.Out.Header.Del(hosting.AdminerTokenHeader)
			pr.Out.Header.Del(hosting.PhpMyAdminTokenHeader)
			pr.Out.Header.Set(tokenHeader, token)
			pr.Out.Header.Del(hosting.AdminerHTTPSHeader)
			if pr.In.TLS != nil {
				pr.Out.Header.Set(hosting.AdminerHTTPSHeader, "on")
			}
			pr.Out.Header.Del("Cookie")
			// Pass on the tool's own cookies only, never the panel's session.
			for _, c := range pr.In.Cookies() {
				if !strings.HasPrefix(c.Name, "panel_") {
					pr.Out.AddCookie(c)
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// The panel already set these (securityHeaders); drop the tool's
			// copies so each is sent once, and do not reveal the server version.
			for _, h := range []string{"Referrer-Policy", "X-Frame-Options", "X-Content-Type-Options", "Server"} {
				resp.Header.Del(h)
			}
			if wrapper && !pmaWrapperAnswerOK(resp.StatusCode, resp.Header, wrapperImage) {
				s.log.Warn("database tool proxy: the phpMyAdmin transformation wrapper answered with something else than a bitmap image",
					"type", resp.Header.Get("Content-Type"), "status", resp.StatusCode)
				refuseDBToolAnswer(resp, pmaWrapperRefused)
			}
			hardenDBToolResponse(resp.StatusCode, resp.Header, asset, script)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			s.log.Warn("database tool proxy", "tool", tool, "err", err)
			http.Error(w, tool+" is not available", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}

// ---- phpMyAdmin's transformation wrapper ----

// pmaWrapperRe matches the route of phpMyAdmin's transformation wrapper
// (index.php?route=/transformation/wrapper&…&ct=image/svg%2Bxml), which
// sends a cell of a table with the Content-Type given in ct, or else the
// one set for the column in phpMyAdmin's configuration storage.
var pmaWrapperRe = regexp.MustCompile(`(?i)transformation/+wrapper`)

const pmaWrapperRefused = "Nefo lets phpMyAdmin's transformation wrapper show only PNG, JPEG, GIF and WebP images: anything else would show a database cell as a page of the panel."

// pmaWrapperImageTypes are the only types the wrapper may answer with:
// bitmap images, which a browser only ever draws, and never runs.
var pmaWrapperImageTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// pmaWrapperImage reports whether a request for the wrapper may go through,
// as a bitmap image, and which type the answer must then have: ct is the
// type the request names, or "" when it names none (phpMyAdmin's own
// inline image links have no ct: the type comes from the column's settings)
// and the answer may be any of pmaWrapperImageTypes. Only phpMyAdmin's own
// form of the request goes through: a GET or HEAD of index.php without a
// body, and every ct in it exactly one of pmaWrapperImageTypes (compared
// without case, decoded as pmaWrapperRequest decodes, nothing around it).
// pmaWrapperAnswerOK then checks the answer itself.
func pmaWrapperImage(r *http.Request) (ct string, ok bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return "", false
	}
	if r.Body != nil && r.Body != http.NoBody {
		return "", false
	}
	if r.URL.Path != "/phpmyadmin/" && r.URL.Path != "/phpmyadmin/index.php" {
		return "", false
	}
	pairs := strings.Split(r.URL.RawQuery, "&")
	if len(pairs) > 500 { // PHP would drop pairs past max_input_vars
		return "", false
	}
	for _, pair := range pairs {
		name, value, _ := strings.Cut(pair, "=")
		name = strings.ToLower(strings.TrimLeft(decodeAll(name), " "))
		if strings.HasPrefix(name, "ct[") { // PHP would make ct an array
			return "", false
		}
		if name != "ct" {
			continue
		}
		value = strings.ToLower(decodeAll(value))
		if !pmaWrapperImageTypes[value] || (ct != "" && value != ct) {
			return "", false
		}
		ct = value
	}
	return ct, true
}

// pmaWrapperAnswerOK reports whether the wrapper answered with the bitmap
// image the request allows: 200, and one Content-Type, without parameters,
// that is ct (any of pmaWrapperImageTypes when ct is "").
func pmaWrapperAnswerOK(status int, h http.Header, ct string) bool {
	types := h.Values("Content-Type")
	if status != http.StatusOK || len(types) != 1 {
		return false
	}
	mt, params, err := mime.ParseMediaType(types[0])
	if err != nil || len(params) != 0 || !pmaWrapperImageTypes[mt] {
		return false
	}
	return ct == "" || mt == ct
}

// refuseDBToolAnswer replaces a tool's answer with a 403 and msg: none of
// the tool's body or headers reach the browser, but its cookies.
func refuseDBToolAnswer(resp *http.Response, msg string) {
	resp.Body.Close()
	body := msg + "\n"
	cookies := resp.Header.Values("Set-Cookie")
	resp.Header = http.Header{}
	for _, c := range cookies {
		resp.Header.Add("Set-Cookie", c)
	}
	resp.Header.Set("Content-Type", "text/plain; charset=utf-8")
	resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
	resp.StatusCode, resp.Status = http.StatusForbidden, "403 Forbidden"
	resp.Body = io.NopCloser(strings.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.TransferEncoding = nil
	resp.Uncompressed = false
}

// maxPmaForm is the largest form body (application/x-www-form-urlencoded)
// the panel reads to look for the wrapper's route, when the address has no
// route. phpMyAdmin's own forms put the route in the address.
const maxPmaForm = 8 << 20

// pmaWrapperRequest reports whether r asks phpMyAdmin 5.2 for its
// transformation wrapper, however the route is spelled. phpMyAdmin takes
// the route from $_GET['route'], else $_POST['route'], and URL-decodes it
// once more before matching it (Routing::getCurrentRoute and
// callControllerForRoute), so the path, the query string and a form body
// are each decoded until nothing changes before they are searched. With a
// route in the query string the body does not matter and is not read.
// tooLarge is set for a form body too large to read. A wrapper request
// goes through only as pmaWrapperImage allows.
func pmaWrapperRequest(r *http.Request) (wrapper, tooLarge bool) {
	if pmaWrapperRe.MatchString(decodeAll(r.URL.EscapedPath())) || pmaWrapperRe.MatchString(decodeAll(r.URL.RawQuery)) {
		return true, false
	}
	if queryHasRoute(r.URL.RawQuery) || r.Body == nil || r.Body == http.NoBody {
		return false, false
	}
	switch phpContentType(r.Header.Get("Content-Type")) {
	case "application/x-www-form-urlencoded":
		body, err := io.ReadAll(io.LimitReader(r.Body, maxPmaForm+1))
		r.Body.Close()
		if err != nil || len(body) > maxPmaForm {
			return false, true
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		return pmaWrapperRe.MatchString(decodeAll(string(body))), false
	case "multipart/form-data":
		// phpMyAdmin's own uploads (imports, files) always have the route
		// in the address; the panel does not take uploads apart to look.
		return true, false
	}
	return false, false
}

// phpContentType returns the content type as PHP reads it to decide how
// to parse a POST body: lower case, up to the first ';', ',' or space.
func phpContentType(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if i := strings.IndexAny(v, ";, \t"); i >= 0 {
		v = v[:i]
	}
	return v
}

// queryHasRoute reports whether a query string surely sets PHP's
// $_GET['route']: a pair whose name decodes to "route" (PHP drops leading
// spaces from names) among the first 500 (PHP reads at most
// max_input_vars, 1000 by default, and drops the rest).
func queryHasRoute(raw string) bool {
	pairs := strings.Split(raw, "&")
	if len(pairs) > 500 {
		return false
	}
	for _, pair := range pairs {
		name, _, _ := strings.Cut(pair, "=")
		if strings.TrimLeft(decodeOnce(name), " ") == "route" {
			return true
		}
	}
	return false
}

// decodeAll URL-decodes s ("+" is a space, %XX a byte; a % that starts no
// valid escape stays, as PHP keeps it) until it no longer changes, at most
// eight times.
func decodeAll(s string) string {
	for i := 0; i < 8; i++ {
		d := decodeOnce(s)
		if d == s {
			break
		}
		s = d
	}
	return s
}

func decodeOnce(s string) string {
	if !strings.ContainsAny(s, "%+") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '+':
			b.WriteByte(' ')
		case c == '%' && i+2 < len(s) && isHex(s[i+1]) && isHex(s[i+2]):
			b.WriteByte(unhex(s[i+1])<<4 | unhex(s[i+2]))
			i += 2
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func isHex(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F'
}

func unhex(c byte) byte {
	switch {
	case c >= 'a':
		return c - 'a' + 10
	case c >= 'A':
		return c - 'A' + 10
	}
	return c - '0'
}

// ---- what the tools may answer on the panel's address ----

// pmaAssetRe matches phpMyAdmin's own files that its internal server sends
// as they are (hosting/phpmyadmin.go): scripts, styles and images.
var pmaAssetRe = regexp.MustCompile(`^/phpmyadmin/(?:(?:js|themes)/[A-Za-z0-9._/-]+\.(?:js|css|map|png|svg|gif|jpg|ico)|favicon\.ico)$`)

// adminerFileRe matches the names of the files Adminer has inside it and
// sends for ?file= (its scripts, styles and logo).
var adminerFileRe = regexp.MustCompile(`^[a-z0-9_-]+\.(?:js|css|svg|ico|png|gif)$`)

// dbToolAsset reports whether r asks a tool for one of its own files
// rather than for something made from a database, and whether that file
// is a script. Only these may be sent as JavaScript.
func dbToolAsset(tool string, r *http.Request) (asset, script bool) {
	switch tool {
	case toolPhpMyAdmin:
		if r.URL.Path == "/phpmyadmin/js/messages.php" { // its translations, as a script
			return true, true
		}
		if pmaAssetRe.MatchString(r.URL.Path) {
			return true, strings.HasSuffix(r.URL.Path, ".js")
		}
	case toolAdminer:
		// Adminer answers ?file=<name> with its own file and stops. Only
		// "file" and "version" in the query: nothing PHP might read
		// differently.
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["file"]) != 1 || !adminerFileRe.MatchString(q.Get("file")) {
			return false, false
		}
		for k := range q {
			if k != "file" && k != "version" {
				return false, false
			}
		}
		return true, strings.HasSuffix(q.Get("file"), ".js")
	}
	return false, false
}

// inertInline are the content types a tool may show in the browser tab:
// they cannot run anything.
var inertInline = map[string]bool{
	"text/plain": true, "application/json": true,
	"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true,
}

func isScriptType(mt string) bool {
	return strings.Contains(mt, "javascript") || strings.Contains(mt, "ecmascript") || mt == "text/jscript" || mt == "text/livescript"
}

// hardenDBToolResponse keeps what a database tool answers from running on
// the panel's address, other than the tools' own pages (HTML, with their
// own CSP) and files:
//   - a script or a style sheet that is not one of the tool's own files is
//     sent as application/octet-stream, which a page can neither run nor
//     apply (the panel sends X-Content-Type-Options: nosniff);
//   - everything else gets "Content-Security-Policy: sandbox" (no scripts,
//     an origin of its own) and, unless it is plain text, JSON or a bitmap
//     image, "Content-Disposition: attachment", so the browser saves it
//     instead of showing it.
//
// Scripts and pages fetch the tools' JSON answers and images, which these
// headers do not change.
func hardenDBToolResponse(status int, h http.Header, asset, script bool) {
	if status == http.StatusNotModified || status == http.StatusNoContent {
		return
	}
	mt, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		mt = ""
	}
	active := isScriptType(mt) || mt == "text/css"
	switch {
	case mt == "text/html":
		return
	case asset && mt != "" && (!active || script || mt == "text/css"):
		return
	}
	if active || mt == "" { // without a type, the server would guess one
		h.Set("Content-Type", "application/octet-stream")
		mt = "application/octet-stream"
	}
	h.Add("Content-Security-Policy", "sandbox")
	if !inertInline[mt] && !strings.HasPrefix(strings.ToLower(h.Get("Content-Disposition")), "attachment") {
		h.Set("Content-Disposition", "attachment")
	}
}

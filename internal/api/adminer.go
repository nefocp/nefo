package api

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nefocp/nefo/internal/hosting"
)

// The database tools.
const (
	toolAdminer    = "Adminer"
	toolPhpMyAdmin = "phpMyAdmin"
)

// handleAdminer forwards requests to Adminer's internal server. It serves
// the tools port (dbtools.go), behind the ticket and the tools cookie; the
// path has lost its /dbtools prefix.
func (s *Server) handleAdminer(w http.ResponseWriter, r *http.Request, a *authed) {
	addr, token := s.hosting.AdminerTarget(r.Context())
	s.proxyDBTool(w, r, toolAdminer, addr, hosting.AdminerTokenHeader, token)
}

// handlePhpMyAdmin is handleAdminer for phpMyAdmin. Only a browser session
// of the panel gets a ticket: an API key cannot reach either tool.
func (s *Server) handlePhpMyAdmin(w http.ResponseWriter, r *http.Request, a *authed) {
	addr, token := s.hosting.PhpMyAdminTarget(r.Context())
	s.proxyDBTool(w, r, toolPhpMyAdmin, addr, hosting.PhpMyAdminTokenHeader, token)
}

// proxyDBTool forwards a request to a database web UI's internal server at
// addr with its secret token in tokenHeader. r.URL.Path is the path on the
// tools port without its /dbtools prefix (/phpmyadmin/…, /adminer/…). Only the
// tool's own cookies go along: never the panel's, nor the tools port's.
//
// The tools run on their own port (dbtools.go), so a page of theirs that
// ran a script chosen by someone else cannot use the panel's API. On top of
// that, and of their own CSP, the proxy refuses phpMyAdmin's transformation
// wrapper (it sends a database cell with a Content-Type taken from the
// address: a hostile website's table could hold an SVG with a script in
// it), keeps whatever else the tools answer from running as a page
// (hardenDBToolResponse), and drops cookies they set outside their own
// paths (dropForeignCookies).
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
			w.Header().Set("X-Content-Type-Options", "nosniff") // also set by toolsHeaders
		}
	}
	asset, script := dbToolAsset(tool, r)
	host, transport := dbToolTransport(addr)
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			// The tools build their links and cookie paths from the full
			// path: the one the browser uses on the tools port.
			pr.Out.URL = &url.URL{Scheme: "http", Host: host, Path: toolsPrefix + pr.In.URL.Path, RawQuery: pr.In.URL.RawQuery}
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
			pr.Out.Header.Del("Authorization")
			// Pass on the tool's own cookies only, never the panel's session
			// or the tools port's.
			for _, c := range pr.In.Cookies() {
				if !panelCookie(c.Name) {
					pr.Out.AddCookie(c)
				}
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			// The tools port already set these (toolsHeaders); drop the tool's
			// copies so each is sent once, and do not reveal the server version.
			for _, h := range []string{"Referrer-Policy", "X-Frame-Options", "X-Content-Type-Options", "Server",
				"Cross-Origin-Opener-Policy", "Cross-Origin-Resource-Policy", "Permissions-Policy"} {
				resp.Header.Del(h)
			}
			dropForeignCookies(resp.Header, tool)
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

// ---- reaching the internal servers ----

// dialDBTool connects to a tool's internal server: hosting.DialDBTool,
// which makes sure that the web server is at the other end, and not a
// program of a website's user that took its address. Tests replace it.
var dialDBTool = hosting.DialDBTool

// dbToolTransports holds one transport, and so its idle connections, per
// internal address.
var dbToolTransports sync.Map

// dbToolTransport returns the transport that reaches a tool's internal
// server at addr ("unix:<socket>" or a loopback address, see
// hosting.AdminerTarget) through dialDBTool only, and the host for the
// forwarded request's URL.
func dbToolTransport(addr string) (host string, rt http.RoundTripper) {
	host = addr
	if strings.HasPrefix(addr, "unix:") {
		host = "localhost"
	}
	if t, ok := dbToolTransports.Load(addr); ok {
		return host, t.(http.RoundTripper)
	}
	t, _ := dbToolTransports.LoadOrStore(addr, &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialDBTool(ctx, addr)
		},
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: time.Second,
	})
	return host, t.(http.RoundTripper)
}

// panelCookie reports whether a cookie is the panel's or the tools port's
// own, which the tools never see.
func panelCookie(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, "panel_") || n == toolsCookie || strings.HasPrefix(n, "nefo")
}

// dropForeignCookies removes the cookies a tool sets outside its own path
// (/dbtools/phpmyadmin/ or /dbtools/adminer/), for another domain, or under one of
// the panel's names. Cookies do not tell ports apart: a cookie for "/" or
// for /<entrance>/ set on the tools port would reach the panel too.
func dropForeignCookies(h http.Header, tool string) {
	cookies := h.Values("Set-Cookie")
	if len(cookies) == 0 {
		return
	}
	own := toolsPrefix + "/" + strings.ToLower(tool) + "/"
	h.Del("Set-Cookie")
	for _, line := range cookies {
		c, err := http.ParseSetCookie(line)
		if err != nil || panelCookie(c.Name) || c.Domain != "" || (c.Path != "" && !strings.HasPrefix(c.Path, own)) {
			continue
		}
		h.Add("Set-Cookie", line)
	}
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

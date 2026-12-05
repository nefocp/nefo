package api

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nefocp/nefo/internal/hosting"
)

// dbToolBackend is a database tool's internal server: it records what it
// receives and answers with the content type, disposition and status the
// test asks for in X-Test-Type, X-Test-Disposition and X-Test-Status.
type dbToolBackend struct {
	srv  *httptest.Server
	hits int
	body string
}

func newDBToolBackend(t *testing.T) *dbToolBackend {
	b := &dbToolBackend{}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.hits++
		raw, _ := io.ReadAll(r.Body)
		b.body = string(raw)
		if ct := r.Header.Get("X-Test-Type"); ct == "none" {
			w.Header()["Content-Type"] = nil // no sniffing either
		} else if ct != "" {
			w.Header().Set("Content-Type", ct)
		} else {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		if cd := r.Header.Get("X-Test-Disposition"); cd != "" {
			w.Header().Set("Content-Disposition", cd)
		}
		if r.Header.Get("X-Test-Status") == "304" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		io.WriteString(w, "<svg xmlns='http://www.w3.org/2000/svg' onload='alert(1)'/>")
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *dbToolBackend) proxy(t *testing.T, e *testEnv, tool string, req *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	header := hosting.PhpMyAdminTokenHeader
	if tool == toolAdminer {
		header = hosting.AdminerTokenHeader
	}
	rec := httptest.NewRecorder()
	e.srv.proxyDBTool(rec, req, tool, strings.TrimPrefix(b.srv.URL, "http://"), header, "0123456789abcdef0123456789abcdef")
	return rec
}

func multipartBody(t *testing.T, fields map[string]string) (*bytes.Buffer, string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		mw.WriteField(k, v)
	}
	fw, _ := mw.CreateFormFile("import_file", "dump.sql")
	io.WriteString(fw, "SELECT 1;")
	mw.Close()
	return &buf, mw.FormDataContentType()
}

// UI-1: phpMyAdmin's transformation wrapper sends a database cell with the
// Content-Type named in the address. The proxy refuses it however the route
// is spelled, before phpMyAdmin sees the request, unless it asks for a
// bitmap image in phpMyAdmin's own form (TestPhpMyAdminWrapperImages).
func TestPhpMyAdminWrapperRefused(t *testing.T) {
	e := newEnv(t)
	b := newDBToolBackend(t)
	const cell = "&db=shop&table=t&transform_key=c&ct=image/svg%2Bxml"
	const wrap = "/phpmyadmin/index.php?route=/transformation/wrapper&db=shop&table=t&transform_key=c"
	form := func(target, ct, body string) *http.Request {
		r := httptest.NewRequest("POST", target, strings.NewReader(body))
		r.Header.Set("Content-Type", ct)
		return r
	}
	mp, mpType := multipartBody(t, map[string]string{"route": "/transformation/wrapper", "db": "shop", "table": "t", "transform_key": "c", "ct": "image/svg+xml"})
	many := strings.Repeat("a=1&", 600) + "route=/import"
	mp2, mpType2 := multipartBody(t, map[string]string{"route": "/transformation/wrapper"})

	for name, req := range map[string]*http.Request{
		"query":                  httptest.NewRequest("GET", "/phpmyadmin/index.php?route=/transformation/wrapper"+cell, nil),
		"encoded":                httptest.NewRequest("GET", "/phpmyadmin/index.php?route=%2Ftransformation%2Fwrapper"+cell, nil),
		"double encoded":         httptest.NewRequest("GET", "/phpmyadmin/index.php?route=%252Ftransformation%252Fwrapper"+cell, nil),
		"encoded letters":        httptest.NewRequest("GET", "/phpmyadmin/index.php?route=/%74ransformation/%77rapper"+cell, nil),
		"name with a space":      httptest.NewRequest("GET", "/phpmyadmin/index.php?%20route=/transformation/wrapper"+cell, nil),
		"upper case":             httptest.NewRequest("GET", "/phpmyadmin/index.php?route=/Transformation/Wrapper"+cell, nil),
		"no index.php":           httptest.NewRequest("GET", "/phpmyadmin/?route=/transformation/wrapper"+cell, nil),
		"path":                   httptest.NewRequest("GET", "/phpmyadmin/index.php/transformation/wrapper?db=shop", nil),
		"encoded path":           httptest.NewRequest("GET", "/phpmyadmin/index.php/transformation%2Fwrapper?db=shop", nil),
		"form body":              form("/phpmyadmin/index.php", "application/x-www-form-urlencoded", "route=/transformation/wrapper"+cell),
		"form body encoded":      form("/phpmyadmin/index.php", "Application/X-WWW-Form-Urlencoded; charset=UTF-8", "db=shop&route=%2Ftransformation%2Fwrapper"),
		"form body double":       form("/phpmyadmin/index.php?db=shop", "application/x-www-form-urlencoded,x", "route=%252Ftransformation%252Fwrapper"),
		"multipart":              form("/phpmyadmin/index.php", mpType, mp.String()),
		"multipart, many fields": form("/phpmyadmin/index.php?"+many, mpType2, mp2.String()),
		// Only bitmap types, exactly, in phpMyAdmin's own form of the request.
		"html":                    httptest.NewRequest("GET", wrap+"&ct=text/html", nil),
		"script":                  httptest.NewRequest("GET", wrap+"&ct=application/javascript", nil),
		"xml":                     httptest.NewRequest("GET", wrap+"&ct=text/xml", nil),
		"svg encoded":             httptest.NewRequest("GET", wrap+"&ct=image%2Fsvg%2Bxml", nil),
		"svg upper case":          httptest.NewRequest("GET", wrap+"&ct=IMAGE/SVG%2BXML", nil),
		"bitmap with a parameter": httptest.NewRequest("GET", wrap+"&ct=image/png;charset=utf-8", nil),
		"bitmap with a space":     httptest.NewRequest("GET", wrap+"&ct=image/png%20", nil),
		"bitmap, then html":       httptest.NewRequest("GET", wrap+"&ct=image/png&ct=text/html", nil),
		"two bitmap types":        httptest.NewRequest("GET", wrap+"&ct=image/png&ct=image/jpeg", nil),
		"ct as an array":          httptest.NewRequest("GET", wrap+"&ct[]=image/png", nil),
		"empty ct":                httptest.NewRequest("GET", wrap+"&ct=", nil),
		"encoded name":            httptest.NewRequest("GET", wrap+"&%63t=text/html", nil),
		"name with a space, html": httptest.NewRequest("GET", wrap+"&%20ct=text/html", nil),
		"bitmap in a POST":        form("/phpmyadmin/index.php", "application/x-www-form-urlencoded", "route=/transformation/wrapper&ct=image/png"),
		"bitmap in the path form": httptest.NewRequest("GET", "/phpmyadmin/index.php/transformation/wrapper?ct=image/png", nil),
		"bitmap with a body":      httptest.NewRequest("GET", wrap+"&ct=image/png", strings.NewReader("ct=text/html")),
		"bitmap, too many fields": httptest.NewRequest("GET", wrap+"&ct=image/png&"+strings.Repeat("a=1&", 600), nil),
	} {
		b.hits = 0
		rec := b.proxy(t, e, toolPhpMyAdmin, req)
		if rec.Code != http.StatusForbidden || b.hits != 0 {
			t.Errorf("%s: %d, reached phpMyAdmin %d times", name, rec.Code, b.hits)
		}
	}

	// Too large a form to look into.
	b.hits = 0
	big := "route=/sql&sql_query=" + strings.Repeat("x", maxPmaForm)
	if rec := b.proxy(t, e, toolPhpMyAdmin, form("/phpmyadmin/index.php", "application/x-www-form-urlencoded", big)); rec.Code != http.StatusRequestEntityTooLarge || b.hits != 0 {
		t.Errorf("large form: %d", rec.Code)
	}

	// phpMyAdmin's own requests go through, with their bodies intact.
	mp3, mpType3 := multipartBody(t, map[string]string{"db": "shop", "token": "x"})
	for name, c := range map[string]struct {
		req  *http.Request
		body string
	}{
		"page":   {httptest.NewRequest("GET", "/phpmyadmin/index.php?route=/sql&db=shop&table=t", nil), ""},
		"start":  {httptest.NewRequest("GET", "/phpmyadmin/", nil), ""},
		"script": {httptest.NewRequest("GET", "/phpmyadmin/js/messages.php?l=en&v=5.2.3", nil), ""},
		"form":   {form("/phpmyadmin/index.php?route=/sql", "application/x-www-form-urlencoded", "db=shop&sql_query=SELECT+1"), "db=shop&sql_query=SELECT+1"},
		// The route in the address wins: phpMyAdmin never reads this one.
		"form with a route in the address": {form("/phpmyadmin/index.php?route=/sql", "application/x-www-form-urlencoded", "route=/transformation/wrapper"), "route=/transformation/wrapper"},
		"form with the route in it":        {form("/phpmyadmin/index.php", "application/x-www-form-urlencoded", "route=%2Fsql&ajax_request=true&sql_query=SELECT+%27wrapper%27"), "route=%2Fsql&ajax_request=true&sql_query=SELECT+%27wrapper%27"},
		"import":                           {form("/phpmyadmin/index.php?route=/import", mpType3, mp3.String()), mp3.String()},
		"json":                             {form("/phpmyadmin/index.php?route=/navigation&ajax_request=1", "application/json", `{"route":"/transformation/wrapper"}`), `{"route":"/transformation/wrapper"}`},
	} {
		b.hits, b.body = 0, ""
		rec := b.proxy(t, e, toolPhpMyAdmin, c.req)
		if rec.Code != http.StatusOK || b.hits != 1 || b.body != c.body {
			t.Errorf("%s: %d, %d hits, body %.60q", name, rec.Code, b.hits, b.body)
		}
	}

	// Adminer has no such route: its requests are not looked into.
	b.hits = 0
	if rec := b.proxy(t, e, toolAdminer, httptest.NewRequest("GET", "/adminer/?username=u&db=transformation/wrapper", nil)); rec.Code != 200 || b.hits != 1 {
		t.Errorf("adminer: %d", rec.Code)
	}
}

// UI-1: the wrapper may show a cell as a PNG, JPEG, GIF or WebP image: the
// request names one of these types (or none, as phpMyAdmin's own inline
// image links), and the answer must have exactly that type, else the
// browser gets a 403 instead. A cell holding SVG or HTML sent as image/png
// stays an image: nosniff, and a sandbox CSP.
func TestPhpMyAdminWrapperImages(t *testing.T) {
	e := newEnv(t)
	b := newDBToolBackend(t)
	const wrap = "/phpmyadmin/index.php?route=/transformation/wrapper&db=shop&table=t&transform_key=c"
	// phpMyAdmin's inline image link (InlineTransformationsPlugin): no ct.
	const inline = "/phpmyadmin/index.php?route=%2Ftransformation%2Fwrapper&db=shop&table=t" +
		"&where_clause_sign=abc&where_clause=%60t%60.%60id%60+%3D+1&transform_key=c&resize=jpeg&newWidth=100&newHeight=100&lang=en"
	for _, c := range []struct {
		name, method, target, answer, status string
		shown                                bool
	}{
		{"png", "GET", wrap + "&ct=image/png", "image/png", "", true},
		{"jpeg, encoded and upper case", "GET", wrap + "&ct=IMAGE%2FJPEG", "image/jpeg", "", true},
		{"gif, encoded twice", "GET", wrap + "&ct=image%252Fgif", "image/gif", "", true},
		{"webp, the same twice", "GET", wrap + "&ct=image/webp&ct=image/webp", "image/webp", "", true},
		{"head", "HEAD", wrap + "&ct=image/png", "image/png", "", true},
		{"answer in upper case", "GET", wrap + "&ct=image/png", "Image/PNG", "", true},
		{"no index.php", "GET", "/phpmyadmin/?route=/transformation/wrapper&ct=image/png", "image/png", "", true},
		{"inline link", "GET", inline, "image/jpeg", "", true},
		{"inline link, png column", "GET", inline, "image/png", "", true},
		// The answer decides as well.
		{"svg answer", "GET", wrap + "&ct=image/png", "image/svg+xml", "", false},
		{"html answer", "GET", wrap + "&ct=image/png", "text/html; charset=utf-8", "", false},
		{"other bitmap type", "GET", wrap + "&ct=image/png", "image/jpeg", "", false},
		{"bitmap with a parameter", "GET", wrap + "&ct=image/png", "image/png; charset=utf-8", "", false},
		{"no type", "GET", wrap + "&ct=image/png", "none", "", false},
		{"not 200", "GET", wrap + "&ct=image/png", "image/png", "304", false},
		{"inline link, svg column", "GET", inline, "image/svg+xml", "", false},
		{"inline link, html column", "GET", inline, "text/html", "", false},
		// What phpMyAdmin sends without its configuration storage (as Nefo
		// sets it up): the column has no type.
		{"inline link, no column type", "GET", inline, "application/octet-stream", "", false},
	} {
		b.hits = 0
		req := httptest.NewRequest(c.method, c.target, nil)
		req.Header.Set("X-Test-Type", c.answer)
		req.Header.Set("X-Test-Status", c.status)
		rec := b.proxy(t, e, toolPhpMyAdmin, req)
		h := rec.Header()
		body := rec.Body.String()
		if b.hits != 1 {
			t.Errorf("%s: reached phpMyAdmin %d times", c.name, b.hits)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || !slices.Contains(h.Values("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s: nosniff %q, CSP %q", c.name, h.Get("X-Content-Type-Options"), h.Values("Content-Security-Policy"))
		}
		switch {
		case c.shown && (rec.Code != 200 || h.Get("Content-Type") != c.answer || h.Get("Content-Disposition") != ""):
			t.Errorf("%s: %d %q %q, want the image shown", c.name, rec.Code, h.Get("Content-Type"), h.Get("Content-Disposition"))
		case c.shown && c.method == "GET" && !strings.Contains(body, "<svg"):
			t.Errorf("%s: the cell's bytes did not come through: %.60q", c.name, body)
		case !c.shown && (rec.Code != 403 || h.Get("Content-Type") != "text/plain; charset=utf-8" ||
			!strings.Contains(body, "transformation wrapper") || strings.Contains(body, "<svg")):
			t.Errorf("%s: %d %q %.80q, want the answer refused", c.name, rec.Code, h.Get("Content-Type"), body)
		}
	}
}

// UI-1: what the tools answer cannot run on the panel's address unless it
// is one of their pages or their own files: other answers get a sandbox
// CSP and, unless inert, are saved instead of shown; a script that is not
// one of their files is not sent as a script.
func TestDBToolResponseHeaders(t *testing.T) {
	e := newEnv(t)
	b := newDBToolBackend(t)
	const (
		keep     = iota // headers as the tool sent them
		sandbox         // CSP sandbox, shown in the tab
		download        // CSP sandbox, saved as a file
	)
	for _, c := range []struct {
		tool, target string
		typ, disp    string // what the tool sends
		want         int
		wantType     string
	}{
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "", "", keep, "text/html; charset=utf-8"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "Text/HTML;charset=UTF-8", "", keep, "Text/HTML;charset=UTF-8"},
		{toolPhpMyAdmin, "/phpmyadmin/js/dist/sql.js?v=5.2.3", "text/javascript", "", keep, "text/javascript"},
		{toolPhpMyAdmin, "/phpmyadmin/js/vendor/jquery/jquery.min.js", "application/javascript", "", keep, "application/javascript"},
		{toolPhpMyAdmin, "/phpmyadmin/js/messages.php?l=en&v=5.2.3", "text/javascript; charset=UTF-8", "", keep, "text/javascript; charset=UTF-8"},
		{toolPhpMyAdmin, "/phpmyadmin/themes/pmahomme/css/theme.css", "text/css", "", keep, "text/css"},
		{toolPhpMyAdmin, "/phpmyadmin/themes/pmahomme/img/logo_right.svg", "image/svg+xml", "", keep, "image/svg+xml"},
		{toolPhpMyAdmin, "/phpmyadmin/favicon.ico", "image/x-icon", "", keep, "image/x-icon"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "image/svg+xml", "", download, "image/svg+xml"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/table/get-field", "image/svg+xml", `attachment; filename="t.bin"`, download, "image/svg+xml"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "text/javascript", "", download, "application/octet-stream"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "application/x-javascript", "", download, "application/octet-stream"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "text/css", "", download, "application/octet-stream"},
		{toolPhpMyAdmin, "/phpmyadmin/js/messages.php/x.css", "text/javascript", "", download, "application/octet-stream"},
		{toolPhpMyAdmin, "/phpmyadmin/themes/x.css", "text/javascript", "", download, "application/octet-stream"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "application/xhtml+xml", "", download, "application/xhtml+xml"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "text/xml", "", download, "text/xml"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "image/svg+xml", "inline", download, "image/svg+xml"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/export", "text/x-sql", `attachment; filename="shop.sql"`, download, "text/x-sql"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/navigation", "application/json; charset=UTF-8", "", sandbox, "application/json; charset=UTF-8"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", "none", "", download, "application/octet-stream"},
		{toolPhpMyAdmin, "/phpmyadmin/index.php?route=/sql", ";;", "", download, "application/octet-stream"},
		{toolPhpMyAdmin, "/phpmyadmin/js/dist/sql.js", "none", "", download, "application/octet-stream"},
		{toolAdminer, "/adminer/?username=u&db=shop", "", "", keep, "text/html; charset=utf-8"},
		{toolAdminer, "/adminer/?file=functions.js&version=6.3.1", "text/javascript", "", keep, "text/javascript"},
		{toolAdminer, "/adminer/?file=default.css&version=6.3.1", "text/css", "", keep, "text/css"},
		{toolAdminer, "/adminer/?file=logo.svg&version=6.3.1", "image/svg+xml", "", keep, "image/svg+xml"},
		{toolAdminer, "/adminer/?file=functions.js&username=u", "text/javascript", "", download, "application/octet-stream"},
		{toolAdminer, "/adminer/?file=../x.js", "text/javascript", "", download, "application/octet-stream"},
		{toolAdminer, "/adminer/?file=a.js&file=b.js", "text/javascript", "", download, "application/octet-stream"},
		{toolAdminer, "/adminer/?username=u&script=db", "text/javascript", "", download, "application/octet-stream"},
		{toolAdminer, "/adminer/?username=u&db=shop&dump=", "text/plain; charset=utf-8", "", sandbox, "text/plain; charset=utf-8"},
		{toolAdminer, "/adminer/?username=u&db=shop&dump=", "text/csv", "attachment; filename=t.csv", download, "text/csv"},
		{toolAdminer, "/adminer/?username=u&download=t", "application/octet-stream", "attachment", download, "application/octet-stream"},
	} {
		req := httptest.NewRequest("GET", c.target, nil)
		req.Header.Set("X-Test-Type", c.typ)
		req.Header.Set("X-Test-Disposition", c.disp)
		rec := b.proxy(t, e, c.tool, req)
		h := rec.Header()
		csp := strings.Join(h.Values("Content-Security-Policy"), ", ")
		cd := h.Get("Content-Disposition")
		var got int
		switch {
		case csp == "" && cd == c.disp:
			got = keep
		case csp == "sandbox" && strings.HasPrefix(cd, "attachment"):
			got = download
		case csp == "sandbox" && cd == "":
			got = sandbox
		default:
			got = -1
		}
		if rec.Code != 200 || got != c.want || h.Get("Content-Type") != c.wantType {
			t.Errorf("%s as %q: %d, CSP %q, disposition %q, type %q; want %d %q", c.target, c.typ, rec.Code, csp, cd, h.Get("Content-Type"), c.want, c.wantType)
		}
	}

	// A 304 has no body: left alone.
	req := httptest.NewRequest("GET", "/phpmyadmin/index.php?route=/sql", nil)
	req.Header.Set("X-Test-Type", "image/svg+xml")
	req.Header.Set("X-Test-Status", "304")
	rec := b.proxy(t, e, toolPhpMyAdmin, req)
	if rec.Code != 304 || rec.Header().Get("Content-Security-Policy") != "" {
		t.Errorf("304: %d %q", rec.Code, rec.Header())
	}
}

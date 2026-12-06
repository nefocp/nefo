package dnsprov

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nefocp/nefo/internal/version"
)

// maxBody is the largest answer the panel reads from a provider.
const maxBody = 4 << 20

// httpClient is shared by the providers: a timeout, and no redirects, so
// credentials never go to another host.
var httpClient = &http.Client{
	Timeout: 30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// api is a provider's HTTP API. Each provider fills in its base URL, how
// requests are authenticated and how its error answers read.
type api struct {
	name string // the provider's name, for errors
	base string // the API's base URL, without the final slash
	// auth adds the credentials to a request; body is the request's body.
	auth func(req *http.Request, body []byte)
	// errText reads the provider's message from an error answer ("" when
	// there is none).
	errText func(status int, body []byte) string
	// secrets are removed from every error text, in case a provider
	// echoes them.
	secrets []string
}

// do sends a request with a JSON body (in, unless nil) and decodes a JSON
// answer into out (unless nil). path may carry a query string.
func (a *api) do(ctx context.Context, method, path string, in, out any) error {
	var body []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = b
	}
	status, data, err := a.raw(ctx, method, path, "application/json", body)
	if err != nil {
		return err
	}
	if out == nil || status == http.StatusNoContent || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s API: unexpected answer (HTTP %d)", a.name, status)
	}
	return nil
}

// raw sends a request and returns the answer's status and body (at most
// maxBody). An answer outside 2xx is returned as an *Error.
func (a *api) raw(ctx context.Context, method, path, contentType string, body []byte) (int, []byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, rd)
	if err != nil {
		return 0, nil, fmt.Errorf("%s API: %s", a.name, a.clean(err.Error()))
	}
	if body != nil {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", version.AppName+"/"+version.Version)
	if a.auth != nil {
		a.auth(req, body)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		// url.Error carries the URL, which can hold credentials (Namecheap
		// sends its key in the query string): keep only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, fmt.Errorf("%s API: %s", a.name, a.clean(err.Error()))
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, nil, fmt.Errorf("%s API: %s", a.name, a.clean(err.Error()))
	}
	if len(data) > maxBody {
		return 0, nil, fmt.Errorf("%s API: the answer is larger than %d MB", a.name, maxBody>>20)
	}
	if resp.StatusCode >= 300 {
		return resp.StatusCode, data, a.refusal(resp.StatusCode, data)
	}
	return resp.StatusCode, data, nil
}

// refusal turns an error answer into an *Error.
func (a *api) refusal(status int, body []byte) *Error {
	text := ""
	if a.errText != nil {
		text = a.errText(status, body)
	}
	text = a.clean(text)
	if text == "" {
		text = fmt.Sprintf("HTTP %d", status)
	}
	e := &Error{Provider: a.name, Status: status, Text: text}
	switch {
	case status == http.StatusUnauthorized:
		e.Kind = ErrAuth
	case status == http.StatusForbidden:
		e.Kind = ErrDenied
	case status == http.StatusNotFound:
		e.Kind = ErrNotFound
	case status >= 300 && status < 400:
		e.Text = fmt.Sprintf("unexpected redirect (HTTP %d)", status)
	}
	return e
}

// clean makes a provider's text safe to show: the secrets removed, one
// line of printable characters, at most 300 bytes.
func (a *api) clean(s string) string {
	for _, sec := range a.secrets {
		if len(sec) >= 4 {
			s = strings.ReplaceAll(s, sec, "…")
		}
	}
	return Clean(s, 300)
}

// Clean turns s into one line of printable text of at most n bytes.
func Clean(s string, n int) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "?")
	}
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// jsonMessage reads the first non-empty string of these keys from a JSON
// error answer, also inside an "error" object.
func jsonMessage(body []byte, keys ...string) string {
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return ""
	}
	pick := func(m map[string]any) string {
		for _, k := range keys {
			if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
				return s
			}
		}
		return ""
	}
	if s := pick(m); s != "" {
		return s
	}
	if inner, ok := m["error"].(map[string]any); ok {
		return pick(inner)
	}
	return ""
}

// pathEscape escapes one path segment.
func pathEscape(s string) string { return url.PathEscape(s) }

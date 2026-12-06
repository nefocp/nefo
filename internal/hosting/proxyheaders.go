package hosting

// The forwarding headers a website's backend gets: an app site's process,
// a Docker app from the app store (both on 127.0.0.1:<ProxyPort>) and a
// reverse proxy site's upstream.
//
// Apps take the visitor's address from their proxy's headers for sign-in
// limits, bans, audit logs and access rules (Express "trust proxy", Ghost,
// Directus, Uptime Kuma, Django/Flask ProxyFix, Laravel's TrustProxies, Go's
// chi RealIP, …), and the scheme and host for the links they build. Many
// take the left-most X-Forwarded-For address, or read True-Client-IP,
// X-Client-IP or Forwarded first. So the web server sends one trustworthy
// hop and nothing the visitor chose:
//
//   - X-Forwarded-For and X-Real-IP are exactly the visitor's address as the
//     web server determined it: the connection's, or with "Visitors come
//     through Cloudflare's proxy" (realip.go) the CF-Connecting-IP of a
//     request from Cloudflare. CF-Connecting-IP itself is set to the same
//     address then (CFRealIP), so a forged one sent straight to the server
//     cannot reach an app that reads it. Without the setting, and on
//     OpenLiteSpeed (which has no such setting), it is removed: an app that
//     prefers it (Umami) then takes X-Forwarded-For like the others, which
//     behind Cloudflare is Cloudflare's address.
//   - X-Forwarded-Proto and X-Forwarded-Host are the request's scheme and
//     host.
//   - The other headers apps read for the client's address, the scheme, the
//     port or a path prefix (proxyClearHeaders) are removed.
//
// Nginx sets them (proxy_set_header replaces the visitor's header; an empty
// value leaves it out). Apache sets X-Real-IP and X-Forwarded-Proto and
// removes the rest; mod_proxy then adds X-Forwarded-For (the client address
// after mod_remoteip), X-Forwarded-Host and X-Forwarded-Server, which it
// would otherwise append to the visitor's own. OpenLiteSpeed 1.9 cannot put
// the client's address into a header (RequestHeader values are not
// expanded) and decides X-Forwarded-For, -Host and -Proto itself: it appends
// the client's address to the visitor's X-Forwarded-For, or, once that is
// removed, sends the client's address alone; it replaces X-Forwarded-Host
// with the Host header; and it sends X-Forwarded-Proto https for HTTPS, but
// also passes a visitor's own "X-Forwarded-Proto: https" over plain HTTP (it
// reads it as a CDN's). X-Real-IP and CF-Connecting-IP are removed there.
// Its WebSocket connections (the websocket directive, which has no header
// settings) keep the visitor's own headers, next to OpenLiteSpeed's
// X-Forwarded-For. Measured in sandboxes, see the e2e tests.
//
// With a reverse proxy site's "X-Forwarded-* headers" off, Nginx and Apache
// send none of them, CF-Connecting-IP included; OpenLiteSpeed still adds its
// own.

// proxyClearHeaders are removed from every proxied request.
var proxyClearHeaders = []string{
	"Forwarded",
	"Forwarded-For",
	"X-Forwarded",
	"X-Forwarded-Port",
	"X-Forwarded-Prefix",
	"X-Forwarded-Server",
	"X-Forwarded-Ssl",
	"Client-IP",
	"True-Client-IP",
	"X-Client-IP",
	"X-Cluster-Client-IP",
}

// vhostProxyHeaders is Nginx's, in a location that proxies (the data is
// vhostData): the reverse proxy site's option decides for an upstream.
const vhostProxyHeaders = `
{{- if or (not .Upstream) .Upstream.Forwarded}}
        # The visitor's address, scheme and host as this server saw them,
        # never the visitor's own forwarding headers.
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-Host $host;
{{- if .CFRealIP}}
        proxy_set_header CF-Connecting-IP $remote_addr;
{{- else}}
        proxy_set_header CF-Connecting-IP "";
{{- end}}
{{- else}}
        # No forwarding headers, not even the visitor's own.
        proxy_set_header X-Real-IP "";
        proxy_set_header X-Forwarded-For "";
        proxy_set_header X-Forwarded-Proto "";
        proxy_set_header X-Forwarded-Host "";
        proxy_set_header CF-Connecting-IP "";
{{- end}}
{{- range proxyclear}}
        proxy_set_header {{.}} "";
{{- end}}`

// apacheProxyHeaders is Apache's, in the virtual host.
const apacheProxyHeaders = `
{{- if or (not .Upstream) .Upstream.Forwarded}}
    # The visitor's address, scheme and host as this server saw them, never
    # the visitor's own forwarding headers: Apache adds X-Forwarded-For,
    # -Host and -Server once the visitor's are removed.
    RequestHeader set X-Real-IP expr=%{REMOTE_ADDR}
    RequestHeader set X-Forwarded-Proto expr=%{REQUEST_SCHEME}
    RequestHeader unset X-Forwarded-For
    RequestHeader unset X-Forwarded-Host
{{- if .CFRealIP}}
    RequestHeader set CF-Connecting-IP expr=%{REMOTE_ADDR}
{{- else}}
    RequestHeader unset CF-Connecting-IP
{{- end}}
{{- else}}
    # No forwarding headers, not even the visitor's own.
    ProxyAddHeaders Off
    RequestHeader unset X-Real-IP
    RequestHeader unset X-Forwarded-For
    RequestHeader unset X-Forwarded-Proto
    RequestHeader unset X-Forwarded-Host
    RequestHeader unset CF-Connecting-IP
{{- end}}
{{- range proxyclear}}
    RequestHeader unset {{.}}
{{- end}}`

// olsProxyHeaders are OpenLiteSpeed's request header lines, inside a
// context's extraHeaders. CF-Connecting-IP is always removed: OpenLiteSpeed
// has no per-website Cloudflare setting.
const olsProxyHeaders = `
RequestHeader unset CF-Connecting-IP
{{- range proxyclear}}
RequestHeader unset {{.}}
{{- end}}`

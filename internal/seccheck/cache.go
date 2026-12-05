package seccheck

import (
	"errors"
	"io"
	"os"
)

// Caches that every website on the server shares. Each website's PHP runs
// as its own Linux user, but Redis without a password, and Memcached
// always, let any of them read and change what the others keep there:
// WordPress's options (siteurl, users_can_register), sessions, objects
// that PHP unserializes. With one website that runs code there is nobody
// to share with; from two it is a warning (Redis: checks.go).

// codeSites counts the websites that run code on this server as their own
// user: PHP sites and app sites. Static sites, redirects and reverse
// proxies to other servers run nothing.
func codeSites(sites []Site) int {
	n := 0
	for _, s := range sites {
		if s.PHP || s.Proxy {
			n++
		}
	}
	return n
}

// checkMemcachedShared: Memcached has no sign-in that PHP's clients use
// (SASL needs the binary protocol and a setting in each application, and
// still gives one shared account), so it can't keep websites apart. The
// fix is Redis with an access for each website, or Memcached for a single
// website.
func checkMemcachedShared(c *runner) ([]Finding, bool) {
	if c.f.Ports == nil {
		return nil, false
	}
	running := false
	for _, p := range c.f.Ports {
		running = running || p.Process == "memcached"
	}
	if !running {
		return nil, false
	}
	n := codeSites(c.f.Sites)
	if n <= 1 {
		return nil, true
	}
	f := finding("memcached_shared", "memcached_shared", Warning, page("databases", "tab", "memcached"))
	f.Extra = map[string]string{"sites": itoa(n)}
	return []Finding{f}, true
}

// readACLFile reads Redis's aclfile, at most 1 MB of a regular file.
func readACLFile(path string) (string, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("not a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return string(b), err
}

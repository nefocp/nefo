package software

import (
	"context"
	"strings"
	"testing"
)

// Docker from the distribution: Ubuntu's docker.io has the docker command
// and docker-compose-v2 goes with it; Debian 13 has the command in
// docker-cli, which docker.io only recommends, so the panel asks for it.
func TestInstallDockerPackages(t *testing.T) {
	for _, c := range []struct {
		name, v2, cli, want string
	}{
		{"ubuntu", "Package: docker-compose-v2\n", "", "install --no-install-recommends docker.io docker-compose-v2"},
		{"debian 13", "", "Package: docker-cli\nVersion: 26.1.5+dfsg1-9+deb13u1+b1\n", "install --no-install-recommends docker.io docker-cli"},
		{"debian 12", "", "", "install --no-install-recommends docker.io"},
	} {
		m, f, _ := newTestManager(t)
		f.answers["apt-cache show docker-compose-v2"] = c.v2
		f.answers["apt-cache show docker-cli"] = c.cli
		f.answers["docker compose version"] = "Docker Compose version v2.26.1\n"
		if err := m.installDocker(context.Background(), &nopLog{}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		found := false
		for _, a := range f.apt {
			if strings.HasSuffix(a, c.want) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: apt %q, want %q", c.name, f.apt, c.want)
		}
	}
}

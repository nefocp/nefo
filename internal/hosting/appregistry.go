package hosting

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/nefocp/nefo/internal/docker"
)

// The App store's apps pull their images with the credentials of the
// private registries saved on the Docker page, like the page's own pulls
// (docker/registry.go): compose pull and up, and a legacy app's docker
// run, get "--config <folder>" with the credentials of the registries
// their images come from, for that command only. Without saved registries,
// or when none matches the images, the commands run exactly as before.

// RegistryAuth runs fn with the docker options that give it the saved
// credentials of the registries images come from: none when none is saved
// or none matches. images is asked for only when some are saved
// (docker.Manager.WithRegistryAuth).
type RegistryAuth func(ctx context.Context, images func(context.Context) ([]string, error), w io.Writer, fn func(global []string) error) error

// SetRegistryAuth gives the App store's pulls the saved registries'
// credentials. Until it is called, they run without them.
func (m *Manager) SetRegistryAuth(fn RegistryAuth) { m.registryAuth = fn }

// withRegistryAuth runs fn, a docker command that may pull the images of
// the instance name, with the saved credentials of their registries. The
// images are read from the instance's final configuration only when
// credentials are saved.
func (m *Manager) withRegistryAuth(ctx context.Context, name string, w io.Writer, fn func(global []string) error) error {
	if m.registryAuth == nil {
		return fn(nil)
	}
	return m.registryAuth(ctx, func(ctx context.Context) ([]string, error) { return m.instanceImages(ctx, name) }, w, fn)
}

// withImageAuth is withRegistryAuth for a command whose images are known.
func (m *Manager) withImageAuth(ctx context.Context, images []string, w io.Writer, fn func(global []string) error) error {
	if m.registryAuth == nil {
		return fn(nil)
	}
	return m.registryAuth(ctx, func(context.Context) ([]string, error) { return images, nil }, w, fn)
}

// instanceImages lists the images of an instance's services.
func (m *Manager) instanceImages(ctx context.Context, name string) ([]string, error) {
	out, err := m.run.Output(ctx, "docker", composeArgs(name, "config", "--format", "json")...)
	if err != nil {
		return nil, fmt.Errorf("docker compose config: %w", err)
	}
	// Output may start with warnings; the JSON starts at the first brace.
	if i := strings.Index(out, "{"); i > 0 {
		out = out[i:]
	}
	return docker.ConfigImages([]byte(out)), nil
}

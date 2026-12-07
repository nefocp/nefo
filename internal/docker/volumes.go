package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/nefocp/nefo/internal/files"
	"github.com/nefocp/nefo/internal/usererr"
)

// Volumes
//
// The panel lists Docker's volumes with the containers that use them and
// who owns them, creates volumes with the local driver (no options: an
// NFS or other mount would need kernel modules and outside servers), and
// deletes those no container uses, running or stopped. Their sizes are
// measured only when asked: Docker's own "docker system df -v" measures
// every image, container and volume each time, which can take long. The
// panel walks the volumes' folders itself instead, at the lowest CPU and
// disk priority, with the disk usage walker of the file manager: it never
// follows a link, reads names and sizes only, and stops after a time limit.
// What a volume holds comes from a container and is not trusted.

// Volume is one Docker volume.
type Volume struct {
	Name      string     `json:"name"`
	Driver    string     `json:"driver"`
	Created   *time.Time `json:"created,omitempty"`
	Owner     *Owner     `json:"owner"`
	Anonymous bool       `json:"anonymous"` // made by Docker for a container, with a random name
	UsedBy    []string   `json:"used_by"`   // the containers using it, running or not
	InUse     bool       `json:"in_use"`
	// Prunable: "Remove unused" may delete it. Unused volumes of the
	// panel's Compose projects and apps are kept: their data is the
	// project's.
	Prunable bool `json:"prunable"`
}

// anonRe is the name Docker gives an anonymous volume.
var anonRe = regexp.MustCompile(`^[a-f0-9]{64}$`)

// volumeInspect is the part of "docker volume inspect" the panel reads.
type volumeInspect struct {
	Name       string
	Driver     string
	Mountpoint string
	CreatedAt  string
	Labels     map[string]string
}

func (m *Manager) volumeList(ctx context.Context) ([]volumeInspect, error) {
	out, err := m.inspectAll(ctx, "volume")
	if err != nil {
		return nil, err
	}
	var raw []volumeInspect
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, fmt.Errorf("read docker volume inspect: %w", err)
	}
	return raw, nil
}

// Volumes lists the volumes and the containers using them.
func (m *Manager) Volumes(ctx context.Context) ([]Volume, error) {
	raw, err := m.volumeList(ctx)
	if err != nil {
		return nil, err
	}
	links, err := m.containerLinks(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string][]string{}
	for _, c := range links {
		for _, mt := range c.Mounts {
			if mt.Type == "volume" && mt.Name != "" && !slices.Contains(used[mt.Name], c.Name) {
				used[mt.Name] = append(used[mt.Name], c.Name)
			}
		}
	}
	list := []Volume{}
	for _, v := range raw {
		vol := Volume{Name: v.Name, Driver: v.Driver, Owner: ownerOf(v.Name, v.Labels), UsedBy: used[v.Name],
			Anonymous: anonRe.MatchString(v.Name) || v.Labels["com.docker.volume.anonymous"] != ""}
		if vol.UsedBy == nil {
			vol.UsedBy = []string{}
		}
		vol.InUse = len(vol.UsedBy) > 0
		if at, err := time.Parse(time.RFC3339, v.CreatedAt); err == nil {
			at = at.UTC()
			vol.Created = &at
		}
		vol.Prunable = !vol.InUse && !m.ownerExists(vol.Owner)
		list = append(list, vol)
	}
	slices.SortFunc(list, func(a, b Volume) int {
		if a.Anonymous != b.Anonymous {
			if a.Anonymous {
				return 1
			}
			return -1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return list, nil
}

// appsDir holds the App store's instances; tests replace it.
var appsDir = "/var/lib/panel-apps"

// ownerExists reports whether a volume's owner is a Compose project or an
// app of the panel that still exists.
func (m *Manager) ownerExists(o *Owner) bool {
	if o == nil {
		return false
	}
	switch o.Kind {
	case "project":
		return m.projectExists(o.Name)
	case "app":
		_, err := os.Stat(path.Join(appsDir, o.Name))
		return err == nil
	}
	return false
}

// CreateVolume creates a volume with the local driver.
func (m *Manager) CreateVolume(ctx context.Context, name string) error {
	if err := checkName("invalid_volume", name); err != nil {
		return err
	}
	// "docker volume create" answers success for a name that exists.
	if _, err := m.stdout(ctx, "volume", "inspect", "--format", "{{.Name}}", name); err == nil {
		return usererr.New("volume_exists", name)
	}
	_, err := m.run.Output(ctx, "docker", "volume", "create", "--driver", "local", name)
	return err
}

// ValidVolume checks the name of an existing volume.
func ValidVolume(name string) error {
	if !netNameRe.MatchString(name) && !anonRe.MatchString(name) {
		return usererr.New("invalid_volume", truncate(name, 80))
	}
	return nil
}

// findVolume returns a volume by name.
func (m *Manager) findVolume(ctx context.Context, name string) (*Volume, error) {
	if err := ValidVolume(name); err != nil {
		return nil, err
	}
	vols, err := m.Volumes(ctx)
	if err != nil {
		return nil, err
	}
	for i := range vols {
		if vols[i].Name == name {
			return &vols[i], nil
		}
	}
	return nil, usererr.New("volume_not_found", name)
}

// RemoveVolume deletes a volume that no container uses.
func (m *Manager) RemoveVolume(ctx context.Context, name string) error {
	v, err := m.findVolume(ctx, name)
	if err != nil {
		return err
	}
	if v.InUse {
		return usererr.New("volume_in_use", name+" ("+strings.Join(v.UsedBy, ", ")+")")
	}
	_, err = m.run.Output(ctx, "docker", "volume", "rm", v.Name)
	return err
}

// RemoveVolumes deletes the volumes named, those of them that are still
// unused and prunable, one by one, and says what it did in lg. It goes on
// after a failure and returns an error if any failed.
func (m *Manager) RemoveVolumes(ctx context.Context, names []string, lg Logger) error {
	for _, n := range names {
		if err := ValidVolume(n); err != nil {
			return err
		}
	}
	vols, err := m.Volumes(ctx)
	if err != nil {
		return err
	}
	byName := map[string]Volume{}
	for _, v := range vols {
		byName[v.Name] = v
	}
	var failed []string
	removed := 0
	for _, n := range names {
		v, ok := byName[n]
		switch {
		case !ok:
			lg.Logf("%s: no longer exists", n)
			continue
		case v.InUse:
			lg.Logf("%s: kept, used by %s now", n, strings.Join(v.UsedBy, ", "))
			continue
		case !v.Prunable:
			lg.Logf("%s: kept, it belongs to %s", n, ownerText(v.Owner))
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if out, err := m.run.Output(ctx, "docker", "volume", "rm", n); err != nil {
			lg.Logf("%s: not removed: %s", n, strings.TrimSpace(out))
			failed = append(failed, n)
			continue
		}
		lg.Logf("%s: removed", n)
		removed++
	}
	lg.Logf("%d removed", removed)
	if len(failed) > 0 {
		return fmt.Errorf("%d volumes could not be removed: %s", len(failed), strings.Join(failed, ", "))
	}
	return nil
}

// VolumeSize is how much space a volume takes.
type VolumeSize struct {
	Bytes     int64  `json:"bytes"`
	Truncated bool   `json:"truncated"` // a limit stopped the walk: it takes more
	Error     string `json:"error,omitempty"`
}

// Limits of a size measurement of all volumes.
const (
	sizeTime    = 60 * time.Second
	sizeEntries = 2_000_000
)

// VolumeSizes measures the space each volume of the local driver takes on
// the disk, at the lowest priority, within a minute in all. One measure
// runs at a time: another request meanwhile gets volume_sizes_running.
func (m *Manager) VolumeSizes(ctx context.Context) (map[string]VolumeSize, error) {
	if !m.sizing.TryLock() {
		return nil, usererr.New("volume_sizes_running")
	}
	defer m.sizing.Unlock()
	raw, err := m.volumeList(ctx)
	if err != nil {
		return nil, err
	}
	root, err := m.dockerRoot(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]VolumeSize{}
	deadline := time.Now().Add(sizeTime)
	entries := sizeEntries
	files.LowPriority(func() {
		for _, v := range raw {
			out[v.Name] = measureVolume(ctx, root, v, deadline, &entries)
		}
	})
	return out, nil
}

// dockerRoot is Docker's data folder, where volumes of the local driver
// are.
func (m *Manager) dockerRoot(ctx context.Context) (string, error) {
	out, err := m.stdout(ctx, "info", "--format", "{{.DockerRootDir}}")
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(out)
	if !path.IsAbs(dir) || path.Clean(dir) != dir {
		return "", fmt.Errorf("docker info: unexpected DockerRootDir %q", dir)
	}
	return dir, nil
}

// measureVolume walks one volume's folder.
func measureVolume(ctx context.Context, root string, v volumeInspect, deadline time.Time, entries *int) VolumeSize {
	// Only the local driver's folders, as Docker names them: the mount
	// point is not taken from anywhere else.
	want := path.Join(root, "volumes", v.Name, "_data")
	if v.Driver != "local" || v.Mountpoint != want || ValidVolume(v.Name) != nil {
		return VolumeSize{Error: "not_local"}
	}
	if *entries <= 0 || !time.Now().Before(deadline) {
		return VolumeSize{Truncated: true}
	}
	r, err := os.OpenRoot(want)
	if err != nil {
		return VolumeSize{Error: "unreadable"}
	}
	defer r.Close()
	res, err := files.Usage(ctx, r, files.DUOptions{MaxEntries: *entries, Deadline: deadline, OneDevice: true})
	if err != nil {
		return VolumeSize{Error: "unreadable"}
	}
	*entries -= res.Entries
	return VolumeSize{Bytes: res.Root.Bytes, Truncated: res.Truncated}
}

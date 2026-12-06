package files

import (
	"context"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/nefocp/nefo/internal/usererr"
)

// Preview of images, video and audio in the file manager.
//
// The type a file is served as comes from a fixed list, by its extension,
// never from its content, and the panel sends it with nosniff: a file of a
// website named photo.png that holds HTML is shown as a broken image,
// never run as a page in the panel's origin. SVG can hold scripts, so the
// panel's page shows it only as an image (an <img> element, which runs no
// script), and the answer itself is an attachment with a sandbox policy,
// so opening its address directly runs nothing either.

// PreviewKind is what a previewable file is shown as.
type PreviewKind struct {
	Type    string `json:"type"` // the Content-Type it is served with
	Kind    string `json:"kind"` // image, video or audio
	MaxSize int64  `json:"max_size"`
}

const (
	maxImagePreview = 20 << 20
	maxSVGPreview   = 2 << 20
	maxMediaPreview = 4 << 30 // streamed with ranges, like a download
)

var previewTypes = map[string]PreviewKind{
	".png":  {"image/png", "image", maxImagePreview},
	".jpg":  {"image/jpeg", "image", maxImagePreview},
	".jpeg": {"image/jpeg", "image", maxImagePreview},
	".gif":  {"image/gif", "image", maxImagePreview},
	".webp": {"image/webp", "image", maxImagePreview},
	".avif": {"image/avif", "image", maxImagePreview},
	".bmp":  {"image/bmp", "image", maxImagePreview},
	".ico":  {"image/x-icon", "image", maxImagePreview},
	".svg":  {"image/svg+xml", "svg", maxSVGPreview},
	".mp4":  {"video/mp4", "video", maxMediaPreview},
	".m4v":  {"video/mp4", "video", maxMediaPreview},
	".webm": {"video/webm", "video", maxMediaPreview},
	".ogv":  {"video/ogg", "video", maxMediaPreview},
	".mp3":  {"audio/mpeg", "audio", maxMediaPreview},
	".m4a":  {"audio/mp4", "audio", maxMediaPreview},
	".ogg":  {"audio/ogg", "audio", maxMediaPreview},
	".oga":  {"audio/ogg", "audio", maxMediaPreview},
	".opus": {"audio/ogg", "audio", maxMediaPreview},
	".wav":  {"audio/wav", "audio", maxMediaPreview},
	".flac": {"audio/flac", "audio", maxMediaPreview},
}

// PreviewType returns how a file name can be previewed.
func PreviewType(name string) (PreviewKind, bool) {
	k, ok := previewTypes[strings.ToLower(path.Ext(name))]
	return k, ok
}

// OpenPreview opens a regular file that can be previewed (see PreviewType)
// and is not larger than its kind allows.
func (m *Manager) OpenPreview(ctx context.Context, p string) (*os.File, fs.FileInfo, PreviewKind, error) {
	k, ok := PreviewType(p)
	if !ok {
		return nil, nil, k, usererr.New("preview_unsupported", path.Base(p))
	}
	f, fi, err := m.OpenFile(ctx, p)
	if err != nil {
		return nil, nil, k, err
	}
	if fi.Size() > k.MaxSize {
		f.Close()
		return nil, nil, k, usererr.New("preview_too_large", path.Base(p))
	}
	return f, fi, k, nil
}

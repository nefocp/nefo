package files

import "testing"

// Previews are served with a type from a fixed list, by extension; pages,
// scripts and anything else are not previewed.
func TestPreviewType(t *testing.T) {
	for name, want := range map[string]string{
		"a.png": "image/png", "B.JPG": "image/jpeg", "c.jpeg": "image/jpeg", "d.gif": "image/gif",
		"e.webp": "image/webp", "f.avif": "image/avif", "logo.svg": "image/svg+xml", "v.mp4": "video/mp4",
		"v.webm": "video/webm", "s.mp3": "audio/mpeg", "s.ogg": "audio/ogg", "s.wav": "audio/wav",
		"index.html": "", "x.htm": "", "a.php": "", "a.js": "", "a.svgz": "", "a.xml": "", "a.pdf": "",
		"noext": "", "a.png.html": "", ".png": "image/png",
	} {
		k, ok := PreviewType(name)
		if ok != (want != "") || k.Type != want {
			t.Errorf("%s: %v %q, want %q", name, ok, k.Type, want)
		}
	}
	if k, _ := PreviewType("x.svg"); k.Kind != "svg" || k.MaxSize > 4<<20 {
		t.Errorf("svg: %+v", k)
	}
}

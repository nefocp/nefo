package files

import (
	"reflect"
	"testing"
)

func TestMountinfo(t *testing.T) {
	all := ParseMountinfo([]byte("22 1 252:1 / / rw shared:1 - ext4 /dev/vda1 rw\n" +
		"31 22 252:1 /usr /srv/du/bound rw shared:1 - ext4 /dev/vda1 rw\n" +
		"35 22 252:17 / /srv/my\\040disk rw - ext4 /dev/vdc rw\n" +
		"broken line\n"))
	if len(all) != 3 {
		t.Fatalf("%d entries: %+v", len(all), all)
	}
	if all[1].Root != "/usr" || all[1].Point != "/srv/du/bound" || all[2].Point != "/srv/my disk" || all[0].FSType != "ext4" {
		t.Errorf("parsed: %+v", all)
	}
	if got := MountsBelow("/srv", all); !reflect.DeepEqual(got, map[string]bool{"du/bound": true, "my disk": true}) {
		t.Errorf("below /srv: %v", got)
	}
	if got := MountsBelow("/srv/du/bound", all); len(got) != 0 {
		t.Errorf("a mount point is not below itself: %v", got)
	}
	if got := MountsBelow("/", all); !got["srv/du/bound"] || got[""] {
		t.Errorf("below /: %v", got)
	}
	if got := unescapeMount(`/a\040b\134c\0`); got != `/a b\c\0` {
		t.Errorf("unescape: %q", got)
	}
}

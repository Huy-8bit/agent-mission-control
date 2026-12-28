package knowledge

import "testing"

func TestLeaveOut(t *testing.T) {
	t.Parallel()
	for p, harm := range map[string]bool{
		"a:b.md": false, "docs/aux.md": false, "draft~1.md": false, "docs/a .md ": false, "docs/x./a.md": false, "a\\b.md": false, "a\u202Eb.md": false, "a\x01.md": false, "\xff.md": false, "docs/c:.md": false,
		"": true, "/etc/a.md": true, "../a.md": true, "docs/../../a.md": true, "docs/./a.md": true, "docs//a.md": true, `..\a.md`: true, `docs\..\..\a.md`: true, `C:\a.md`: true, "c:/a.md": true, `\\host\a.md`: true, "../a:b.md": true, "docs/.. /a.md": true, "docs/": true,
	} {
		_, err := CleanPath(p)
		if err == nil {
			t.Errorf("%q is a path", p)
			continue
		}
		if x, ok := LeaveOut(err); ok == harm || ok && (x.Reason != ReasonUnsafePath || x.Detail == "" || x.Path == "") {
			t.Errorf("%q: %+v %v", p, x, ok)
		}
	}
}

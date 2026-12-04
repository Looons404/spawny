package cli

import (
	"reflect"
	"testing"
)

func TestSplitSelf(t *testing.T) {
	for _, c := range []struct {
		args    []string
		self    bool
		version string
		rest    []string
	}{
		{[]string{"claude", "codex"}, false, "", []string{"claude", "codex"}},
		{[]string{"spawny"}, true, "", nil},
		{[]string{"claude", "spawny@v0.3.0"}, true, "v0.3.0", []string{"claude"}},
	} {
		self, version, rest := splitSelf(c.args)
		if self != c.self || version != c.version || !reflect.DeepEqual(rest, c.rest) {
			t.Errorf("splitSelf(%v) = %v %q %v", c.args, self, version, rest)
		}
	}
}

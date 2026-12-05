package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	spawny "github.com/looons404/spawny"
)

func TestBuiltinManifestsLoad(t *testing.T) {
	r, err := Load(spawny.Harnesses, "harnesses", "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"antigravity", "claude", "cline", "codebuddy", "codex", "copilot", "crush",
		"deepseek", "droid", "freebuff", "fx", "grok", "kilo", "kimi", "kiro", "mimo", "minimax",
		"muse", "opencode", "pi", "qwen", "stepcode", "t3code", "vibe"}
	for _, id := range want {
		if _, err := r.Get(id); err != nil {
			t.Errorf("missing builtin harness %s: %v", id, err)
		}
	}
	if got := len(r.All()); got != len(want) {
		t.Errorf("got %d harnesses, want %d", got, len(want))
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	_, err := Parse([]byte("id: x\nname: X\ninstall: true\ncommand: [x]\nbogus: 1\n"), "t")
	if err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("expected unknown field error, got %v", err)
	}
}

func TestValidate(t *testing.T) {
	cases := map[string]string{
		"bad id":       "id: Bad_ID\nname: X\ninstall: x\ncommand: [x]\n",
		"no install":   "id: x\nname: X\ncommand: [x]\n",
		"no command":   "id: x\nname: X\ninstall: x\n",
		"bad port":     "id: x\nname: X\ninstall: x\ncommand: [x]\nports: [70000]\n",
		"share no env": "id: x\nname: X\ninstall: x\ncommand: [x]\nshare: [{harness: y}]\n",
	}
	for name, src := range cases {
		if _, err := Parse([]byte(src), name); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestUserManifestOverridesBuiltin(t *testing.T) {
	fsys := fstest.MapFS{
		"h/a.yaml": {Data: []byte("id: a\nname: A\ninstall: echo builtin\ncommand: [a]\n")},
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("id: a\nname: Mine\ninstall: echo user\ncommand: [a]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.yml"), []byte("id: b\nname: B\ninstall: echo b\ncommand: [b]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := Load(fsys, "h", dir)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := r.Get("a")
	if a.Name != "Mine" {
		t.Errorf("user manifest did not override builtin: %q", a.Name)
	}
	if _, err := r.Get("b"); err != nil {
		t.Error(err)
	}
}

func TestUnknownShareIsRejected(t *testing.T) {
	fsys := fstest.MapFS{
		"h/a.yaml": {Data: []byte("id: a\nname: A\ninstall: x\ncommand: [a]\nshare: [{harness: nope, env: X}]\n")},
	}
	if _, err := Load(fsys, "h", ""); err == nil {
		t.Fatal("expected error for unknown shared harness")
	}
}

func TestShimName(t *testing.T) {
	h, err := Parse([]byte("id: x\nname: X\ninstall: x\ncommand: [/opt/x/bin/xcli, --flag]\n"), "t")
	if err != nil {
		t.Fatal(err)
	}
	if h.ShimName() != "xcli" {
		t.Errorf("ShimName = %q", h.ShimName())
	}
	h, err = Parse([]byte("id: x\nname: X\ninstall: x\ncommand: [xcli]\nbin: myx\n"), "t")
	if err != nil {
		t.Fatal(err)
	}
	if h.ShimName() != "myx" {
		t.Errorf("ShimName = %q", h.ShimName())
	}
	if _, err := Parse([]byte("id: x\nname: X\ninstall: x\ncommand: [x]\nbin: ../evil\n"), "t"); err == nil {
		t.Error("bad bin accepted")
	}
}

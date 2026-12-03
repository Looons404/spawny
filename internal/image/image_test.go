package image

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	spawny "github.com/looons404/spawny"
	"github.com/looons404/spawny/internal/harness"
)

var update = flag.Bool("update", false, "rewrite golden files")

func testHarness() *harness.Harness {
	return &harness.Harness{
		ID:      "demo",
		Name:    "Demo",
		Install: "npm install -g demo\r\necho done",
		Command: []string{"demo"},
		SetEnv:  map[string]string{"B": "two words", "A": `has "quotes" and $VAR`},
		Share:   []harness.Share{{Harness: "codex", Env: "CODEX_HOME", Path: ".codex"}},
	}
}

func TestHarnessContainerfileGolden(t *testing.T) {
	ctx := HarnessContext(testHarness(), "localhost/spawny-base:abc")
	got := string(ctx.Files["Containerfile"])
	golden := filepath.Join("testdata", "demo.Containerfile")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("Containerfile mismatch (run go test ./internal/image -update)\n--- got\n%s\n--- want\n%s", got, want)
	}
	if strings.Contains(string(ctx.Files["install.sh"]), "\r") {
		t.Error("install.sh kept CRLF line endings")
	}
}

func TestTagsAreStableAndSensitive(t *testing.T) {
	h := testHarness()
	a := HarnessTag(h, "localhost/spawny-base:abc")
	if b := HarnessTag(h, "localhost/spawny-base:abc"); a != b {
		t.Fatalf("tag not stable: %s vs %s", a, b)
	}
	if b := HarnessTag(h, "localhost/spawny-base:def"); a == b {
		t.Error("tag ignores the base image")
	}
	h2 := testHarness()
	h2.Install = "npm install -g demo@2"
	if b := HarnessTag(h2, "localhost/spawny-base:abc"); a == b {
		t.Error("tag ignores the install script")
	}
	if !strings.HasPrefix(a, "localhost/spawny-demo:") {
		t.Errorf("unexpected tag %s", a)
	}
}

func TestBaseContext(t *testing.T) {
	c, err := BaseContext(spawny.BaseImage, "images/base")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"Containerfile", "spawny-entrypoint", "spawny-open", "spawny-link-bin"} {
		if _, ok := c.Files[f]; !ok {
			t.Errorf("base context lacks %s", f)
		}
	}
	if c.Modes["spawny-entrypoint"] != 0o755 {
		t.Error("entrypoint is not executable")
	}
	if !strings.HasPrefix(BaseTag(c), "localhost/spawny-base:") {
		t.Error("bad base tag")
	}
	dir := t.TempDir()
	if err := c.WriteTo(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "spawny-open")); err != nil {
		t.Error(err)
	}
}

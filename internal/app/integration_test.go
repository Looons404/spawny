//go:build integration

package app

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestIntegrationBuildAndRun needs a working Podman. Run with `make integration`.
// SPAWNY_IT_HARNESS picks the harness to build (default: pi, a small npm install).
func TestIntegrationBuildAndRun(t *testing.T) {
	a, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Podman.LookPath(); err != nil {
		t.Skip(err)
	}
	id := os.Getenv("SPAWNY_IT_HARNESS")
	if id == "" {
		id = "pi"
	}
	h, err := a.Registry.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := a.EnsureImage(h, BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(a.Podman.Bin, append([]string{"run", "--rm", tag}, h.VersionCommand()...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", strings.Join(h.VersionCommand(), " "), err, out)
	}
	t.Logf("%s", out)

	// The project directory must be writable from the container (keep-id).
	dir := t.TempDir()
	plan, err := a.Resolve(Launch{Harness: h, Mode: ModeShell, Dir: dir, Args: []string{"-c", "touch from-container"}}, tag, a.CurrentHost(), "")
	if err != nil {
		t.Fatal(err)
	}
	plan.Spec.TTY = false
	if code, err := a.Podman.Run(plan.Spec); err != nil || code != 0 {
		t.Fatalf("shell run failed: code=%d err=%v", code, err)
	}
	if _, err := os.Stat(dir + "/from-container"); err != nil {
		t.Fatalf("file written in the container is missing on the host: %v", err)
	}
}

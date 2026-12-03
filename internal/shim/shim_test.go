package shim

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteListRemove(t *testing.T) {
	s := &Set{Dir: filepath.Join(t.TempDir(), "bin"), OS: "linux", Spawny: "/opt/spawny's/spawny"}
	changed, err := s.Write("claude", "claude")
	if err != nil || !changed {
		t.Fatalf("first write: changed=%v err=%v", changed, err)
	}
	if changed, err := s.Write("claude", "claude"); err != nil || changed {
		t.Fatalf("second write should be a no-op: changed=%v err=%v", changed, err)
	}
	if got := s.Owner("claude"); got != "claude" {
		t.Errorf("Owner = %q", got)
	}
	// A shim for another harness is replaced.
	if changed, err := s.Write("claude", "other"); err != nil || !changed {
		t.Fatalf("retarget: changed=%v err=%v", changed, err)
	}
	if err := os.WriteFile(s.File("crush"), []byte("#!/bin/sh\necho mine\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write("crush", "crush"); !errors.Is(err, ErrForeign) {
		t.Errorf("foreign file overwritten? err=%v", err)
	}
	if _, err := s.Remove("crush"); !errors.Is(err, ErrForeign) {
		t.Errorf("foreign file removed? err=%v", err)
	}
	got, err := s.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["claude"] != "other" {
		t.Errorf("List = %v", got)
	}
	if removed, err := s.Remove("claude"); err != nil || !removed {
		t.Errorf("Remove: removed=%v err=%v", removed, err)
	}
	if removed, err := s.Remove("missing"); err != nil || removed {
		t.Errorf("Remove missing: removed=%v err=%v", removed, err)
	}
}

func TestUnixShimRunsSpawny(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "fake spawny")
	out := filepath.Join(dir, "args")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > '" + out + "'\n"
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &Set{Dir: filepath.Join(dir, "bin"), OS: "linux", Spawny: fake}
	if _, err := s.Write("codex", "codex"); err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command(s.File("codex"), "--model", "a b", "--").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	b, _ := os.ReadFile(out)
	want := "run\ncodex\n--\n--model\na b\n--\n"
	if string(b) != want {
		t.Errorf("args = %q, want %q", b, want)
	}
}

func TestWindowsShim(t *testing.T) {
	s := &Set{Dir: `C:\Users\me\AppData\Local\spawny\bin`, OS: "windows", Spawny: `C:\Tools\spawny.exe`}
	if !strings.HasSuffix(s.File("pi"), "pi.cmd") {
		t.Errorf("File = %s", s.File("pi"))
	}
	got := s.Script("pi", "pi")
	for _, want := range []string{"@echo off\r\n", "rem spawny-shim: pi\r\n", `"C:\Tools\spawny.exe" run pi -- %*`} {
		if !strings.Contains(got, want) {
			t.Errorf("script lacks %q:\n%s", want, got)
		}
	}
	if !s.OnPath(`C:\Windows;c:\users\me\appdata\local\spawny\bin\`) {
		t.Error("OnPath should ignore case and trailing separators on Windows")
	}
}

func TestOnPath(t *testing.T) {
	s := &Set{Dir: "/home/u/.local/share/spawny/bin", OS: "linux"}
	if !s.OnPath("/usr/bin:/home/u/.local/share/spawny/bin/") {
		t.Error("expected on PATH")
	}
	if s.OnPath("/usr/bin:/home/u/.local/bin") {
		t.Error("expected not on PATH")
	}
}

func TestValidName(t *testing.T) {
	for _, n := range []string{"claude", "agy", "t3", "kilo-code"} {
		if err := ValidName(n); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	for _, n := range []string{"", "spawny", "podman", "../x", "a b", "-x"} {
		if ValidName(n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestDirOverride(t *testing.T) {
	t.Setenv("SPAWNY_BIN_DIR", "/x/bin")
	if d, _ := Dir(); d != "/x/bin" {
		t.Errorf("Dir = %s", d)
	}
}

func TestOthers(t *testing.T) {
	root := t.TempDir()
	native := filepath.Join(root, "native")
	late := filepath.Join(root, "late")
	for _, d := range []string{native, late} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "claude"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := &Set{Dir: filepath.Join(root, "shims"), OS: "linux"}
	sep := string(os.PathListSeparator)
	before, after := s.Others("claude", strings.Join([]string{native, s.Dir, late}, sep))
	if len(before) != 1 || before[0] != filepath.Join(native, "claude") {
		t.Errorf("before = %v", before)
	}
	if len(after) != 1 || after[0] != filepath.Join(late, "claude") {
		t.Errorf("after = %v", after)
	}
	if b, a := s.Others("codex", native); len(b)+len(a) != 0 {
		t.Errorf("codex found: %v %v", b, a)
	}
}

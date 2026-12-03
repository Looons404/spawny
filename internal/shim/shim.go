// Package shim writes the small launcher scripts that make a harness's own
// command (claude, codex, pi...) start it through Spawny.
//
// Shims live in their own directory (see Dir), which the install script puts
// at the front of PATH, so `claude` runs `spawny run claude` on the current
// directory. Only files Spawny wrote are ever replaced or removed: each one
// carries a marker line naming its harness.
package shim

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strings"
)

// marker starts the line that identifies a Spawny shim and its harness.
const marker = "spawny-shim:"

// reserved names are never shimmed: they would break Spawny itself.
var reserved = map[string]bool{"spawny": true, "podman": true, "sh": true, "bash": true, "env": true}

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Dir is where shims are written: $SPAWNY_BIN_DIR, else
// $XDG_DATA_HOME/spawny/bin (~/.local/share/spawny/bin) on Linux and macOS,
// %LocalAppData%\spawny\bin on Windows.
func Dir() (string, error) {
	if d := os.Getenv("SPAWNY_BIN_DIR"); d != "" {
		return d, nil
	}
	if goruntime.GOOS == "windows" {
		base, err := os.UserCacheDir() // %LocalAppData%
		if err != nil {
			return "", err
		}
		return filepath.Join(base, "spawny", "bin"), nil
	}
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return filepath.Join(d, "spawny", "bin"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "spawny", "bin"), nil
}

// ValidName reports whether name can be used as a shim.
func ValidName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%q is not a usable command name", name)
	}
	if reserved[name] {
		return fmt.Errorf("%q is reserved", name)
	}
	return nil
}

// Set manages the shims of one directory for one operating system.
type Set struct {
	Dir string
	// OS is the target operating system ("windows" writes .cmd files).
	OS string
	// Spawny is the absolute path of the spawny executable the shims call.
	Spawny string
}

// New returns the shim set of this machine.
func New() (*Set, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return &Set{Dir: dir, OS: goruntime.GOOS, Spawny: exe}, nil
}

// File is the path of the shim for a command name.
func (s *Set) File(name string) string {
	if s.OS == "windows" {
		return filepath.Join(s.Dir, name+".cmd")
	}
	return filepath.Join(s.Dir, name)
}

// Script returns the content of the shim that runs harness id.
func (s *Set) Script(name, id string) string {
	if s.OS == "windows" {
		return "@echo off\r\n" +
			"setlocal\r\n" +
			"rem " + marker + " " + id + "\r\n" +
			"rem Runs " + name + " through Spawny. Remove with: spawny unlink " + id + "\r\n" +
			"\"" + s.Spawny + "\" run " + id + " -- %*\r\n"
	}
	return "#!/bin/sh\n" +
		"# " + marker + " " + id + "\n" +
		"# Runs " + name + " through Spawny. Remove with: spawny unlink " + id + "\n" +
		"spawny=" + shellQuote(s.Spawny) + "\n" +
		"[ -x \"$spawny\" ] || spawny=spawny\n" +
		"exec \"$spawny\" run " + id + " -- \"$@\"\n"
}

// Owner returns the harness a file in the shim directory runs, or "" when
// the file is not a Spawny shim (or does not exist).
func (s *Set) Owner(name string) string {
	return ownerOf(s.File(name))
}

func ownerOf(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for i := 0; i < 4 && sc.Scan(); i++ {
		line := sc.Text()
		if i := strings.Index(line, marker); i >= 0 {
			return strings.TrimSpace(line[i+len(marker):])
		}
	}
	return ""
}

// ErrForeign is returned when a file Spawny did not write is in the way.
var ErrForeign = errors.New("was not written by Spawny, so it is left alone")

// Write creates or refreshes the shim name -> harness id. It reports whether
// the file changed. A Spawny shim for another harness is replaced; any other
// file is left alone (ErrForeign).
func (s *Set) Write(name, id string) (bool, error) {
	if err := ValidName(name); err != nil {
		return false, err
	}
	path := s.File(name)
	want := s.Script(name, id)
	if cur, err := os.ReadFile(path); err == nil {
		if string(cur) == want {
			return false, nil
		}
		if ownerOf(path) == "" {
			return false, fmt.Errorf("%s already exists and %w", path, ErrForeign)
		}
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return false, err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(want), 0o755); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return false, err
	}
	return true, nil
}

// Remove deletes the shim of a command name if Spawny wrote it.
// It reports whether a file was removed.
func (s *Set) Remove(name string) (bool, error) {
	path := s.File(name)
	if ownerOf(path) == "" {
		if _, err := os.Stat(path); err == nil {
			return false, fmt.Errorf("%s %w", path, ErrForeign)
		}
		return false, nil
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	return true, nil
}

// List returns the shims in the directory: command name -> harness id.
func (s *Set) List() (map[string]string, error) {
	out := map[string]string{}
	entries, err := os.ReadDir(s.Dir)
	if os.IsNotExist(err) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if s.OS == "windows" {
			if !strings.HasSuffix(strings.ToLower(name), ".cmd") {
				continue
			}
			name = name[:len(name)-len(".cmd")]
		}
		if id := s.Owner(name); id != "" {
			out[name] = id
		}
	}
	return out, nil
}

// Names returns the command names in m, sorted.
func Names(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// OnPath reports whether the shim directory is listed in pathEnv.
func (s *Set) OnPath(pathEnv string) bool {
	return indexInPath(s.Dir, pathEnv, s.OS) >= 0
}

func indexInPath(dir, pathEnv, goos string) int {
	sep := string(os.PathListSeparator)
	if goos == "windows" {
		sep = ";"
	}
	want := cleanDir(dir, goos)
	for i, p := range strings.Split(pathEnv, sep) {
		if p != "" && cleanDir(p, goos) == want {
			return i
		}
	}
	return -1
}

func cleanDir(p, goos string) string {
	p = filepath.Clean(p)
	if goos == "windows" {
		p = strings.ToLower(strings.TrimRight(p, `\/`))
	}
	return p
}

// Others lists the other programs called name in pathEnv (a native install of
// the same tool, for instance): before are found ahead of the shim directory
// and run instead of the shim; after are hidden by it.
func (s *Set) Others(name, pathEnv string) (before, after []string) {
	sep := string(os.PathListSeparator)
	exts := []string{""}
	if s.OS == "windows" {
		sep = ";"
		exts = []string{".exe", ".cmd", ".bat", ".com", ".ps1"}
	}
	shimDir := cleanDir(s.Dir, s.OS)
	passed, seen := false, map[string]bool{}
	for _, dir := range strings.Split(pathEnv, sep) {
		if dir == "" {
			continue
		}
		if cleanDir(dir, s.OS) == shimDir {
			passed = true
			continue
		}
		for _, ext := range exts {
			p := filepath.Join(dir, name+ext)
			if seen[cleanDir(p, s.OS)] || !isExecutable(p, s.OS) {
				continue
			}
			seen[cleanDir(p, s.OS)] = true
			if passed {
				after = append(after, p)
			} else {
				before = append(before, p)
			}
		}
	}
	return before, after
}

func isExecutable(p, goos string) bool {
	fi, err := os.Stat(p)
	if err != nil || fi.IsDir() {
		return false
	}
	return goos == "windows" || fi.Mode()&0o111 != 0
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

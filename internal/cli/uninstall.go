package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/looons404/spawny/internal/app"
	"github.com/looons404/spawny/internal/config"
	"github.com/looons404/spawny/internal/runtime"
	"github.com/looons404/spawny/internal/shim"
)

// Markers around the PATH lines install.sh adds to shell startup files.
const (
	rcBegin = "# >>> spawny >>>"
	rcEnd   = "# <<< spawny <<<"
)

func uninstallCmd() *cobra.Command {
	var yes, keepBinary bool
	c := &cobra.Command{
		Use:   "uninstall",
		Short: "Remove Spawny and everything it created (containers, images, logins, config)",
		Long: `Deletes everything Spawny created, after asking:

  - its Podman containers (running agents are stopped) and images
  - the spawny-home-<id> volumes: logins, OAuth tokens, settings and history
  - the config directory, with API keys saved by ` + "`spawny env set`" + `
  - the claude, codex... shortcuts
  - the spawny binary and the PATH lines the install script added
    (keep them with --keep-binary)

Only objects Spawny made are touched: your other containers, images and
volumes, and native installs of the agents, are left alone.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			plan := planUninstall(keepBinary)
			if plan.empty() {
				fmt.Println("Nothing to remove: Spawny left nothing behind.")
				return nil
			}
			plan.print()
			if !yes {
				if !stdinIsTerminal() {
					return errors.New("not a terminal: pass --yes to confirm")
				}
				if !confirm("\nDelete all of this? It cannot be undone.") {
					return errors.New("cancelled")
				}
			}
			fmt.Println()
			if failed := plan.run(); failed > 0 {
				return fmt.Errorf("%d step(s) failed, see above", failed)
			}
			fmt.Println("\nSpawny is uninstalled. Open a new terminal so your PATH is refreshed.")
			return nil
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	c.Flags().BoolVar(&keepBinary, "keep-binary", false, "keep the spawny binary and its PATH lines (only delete data)")
	return c
}

type uninstallPlan struct {
	a         *app.App
	inv       app.Inventory
	podmanErr error

	shims    *shim.Set
	links    map[string]string
	shimDir  bool // the shortcut directory exists
	cfgDir   string
	rcFiles  []string // shell files holding the install script's PATH block
	binary   string
	winPaths []string // Windows user PATH entries to drop
}

func planUninstall(keepBinary bool) *uninstallPlan {
	p := &uninstallPlan{a: &app.App{Podman: runtime.New(podmanBin())}}
	if _, err := p.a.Podman.LookPath(); err != nil {
		p.podmanErr = err
	} else {
		p.inv, p.podmanErr = p.a.List()
	}
	if s, err := shim.New(); err == nil {
		p.shims = s
		p.links, _ = s.List()
		if fi, err := os.Stat(s.Dir); err == nil && fi.IsDir() {
			p.shimDir = true
		}
	}
	if d, err := config.Dir(); err == nil {
		if _, err := os.Stat(d); err == nil {
			p.cfgDir = d
		}
	}
	if keepBinary {
		return p
	}
	if exe, err := os.Executable(); err == nil {
		if r, err := filepath.EvalSymlinks(exe); err == nil {
			exe = r
		}
		if !strings.Contains(exe, "go-build") { // not `go run`
			p.binary = exe
		}
	}
	if goruntime.GOOS == "windows" {
		if p.shims != nil {
			p.winPaths = append(p.winPaths, p.shims.Dir)
		}
		if p.binary != "" && onlySpawnyIn(filepath.Dir(p.binary)) {
			p.winPaths = append(p.winPaths, filepath.Dir(p.binary))
		}
	} else {
		for _, f := range rcCandidates() {
			if b, err := os.ReadFile(f); err == nil && strings.Contains(string(b), rcBegin) {
				p.rcFiles = append(p.rcFiles, f)
			}
		}
	}
	return p
}

// podmanBin is the configured podman, without failing on a broken config.
func podmanBin() string {
	if b := os.Getenv("SPAWNY_PODMAN"); b != "" {
		return b
	}
	if c, err := config.Load(); err == nil && c.Podman != "" {
		return c.Podman
	}
	return ""
}

func rcCandidates() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	zdot := os.Getenv("ZDOTDIR")
	if zdot == "" {
		zdot = home
	}
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" {
		xdg = filepath.Join(home, ".config")
	}
	return []string{
		filepath.Join(home, ".bashrc"),
		filepath.Join(zdot, ".zshrc"),
		filepath.Join(home, ".profile"),
		filepath.Join(xdg, "fish", "conf.d", "spawny.fish"),
	}
}

// onlySpawnyIn reports whether dir holds nothing but Spawny's binary, so it
// can be dropped from PATH (and deleted) without hurting anything else.
func onlySpawnyIn(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		n := strings.ToLower(e.Name())
		if !strings.HasPrefix(n, "spawny") {
			return false
		}
	}
	return true
}

func (p *uninstallPlan) empty() bool {
	return p.inv.Empty() && !p.shimDir && p.cfgDir == "" && p.binary == "" && len(p.rcFiles) == 0 && len(p.winPaths) == 0
}

func (p *uninstallPlan) print() {
	fmt.Println("This removes Spawny and everything it created:")
	item := func(label string, names []string) {
		if len(names) == 0 {
			return
		}
		fmt.Printf("  - %s (%d): %s\n", label, len(names), strings.Join(names, ", "))
	}
	if p.podmanErr != nil {
		fmt.Printf("  ! Podman is not usable (%v): its containers, images and volumes are skipped\n", p.podmanErr)
	}
	item("containers, stopped if running", p.inv.Containers)
	item("volumes with logins, tokens, settings and history", p.inv.Volumes)
	item("images", p.inv.Images)
	if p.cfgDir != "" {
		fmt.Printf("  - config and saved API keys: %s\n", p.cfgDir)
	}
	if p.shimDir {
		names := shim.Names(p.links)
		if len(names) == 0 {
			fmt.Printf("  - shortcut directory: %s\n", p.shims.Dir)
		} else {
			fmt.Printf("  - shortcuts %s in %s\n", strings.Join(names, ", "), p.shims.Dir)
		}
	}
	for _, f := range p.rcFiles {
		fmt.Printf("  - the PATH lines added to %s\n", f)
	}
	for _, d := range p.winPaths {
		fmt.Printf("  - %s from your user PATH\n", d)
	}
	if p.binary != "" {
		fmt.Printf("  - the spawny binary: %s\n", p.binary)
	}
}

// run executes the plan, printing each step. It returns the number of failures.
func (p *uninstallPlan) run() int {
	failed := 0
	step := func(label string, err error) {
		if err != nil {
			failed++
			fmt.Printf("[FAIL] %s: %v\n", label, err)
			return
		}
		fmt.Printf("[ok]   %s\n", label)
	}
	if !p.inv.Empty() {
		errs := p.a.Remove(p.inv)
		step("removed containers, volumes and images", errors.Join(errs...))
	}
	if p.shimDir {
		step("removed shortcuts", removeShims(p.shims))
	}
	if p.cfgDir != "" {
		step("removed "+p.cfgDir, os.RemoveAll(p.cfgDir))
	}
	for _, f := range p.rcFiles {
		step("cleaned "+f, stripRCFile(f))
	}
	if len(p.winPaths) > 0 {
		step("cleaned your user PATH", removeWindowsPath(p.winPaths))
	}
	if p.binary != "" {
		err := removeBinary(p.binary)
		if err != nil {
			err = fmt.Errorf("%w (delete it yourself, e.g. with sudo)", err)
		}
		step("removed "+p.binary, err)
	}
	return failed
}

func removeShims(s *shim.Set) error {
	links, err := s.List()
	if err != nil {
		return err
	}
	for name := range links {
		if _, err := s.Remove(name); err != nil {
			return err
		}
	}
	// Leave the directory if something else was put in it.
	if err := os.Remove(s.Dir); err != nil && !os.IsNotExist(err) {
		if entries, _ := os.ReadDir(s.Dir); len(entries) > 0 {
			return nil
		}
		return err
	}
	// And its parent (~/.local/share/spawny) when it is Spawny's and now empty.
	if parent := filepath.Dir(s.Dir); strings.EqualFold(filepath.Base(parent), "spawny") {
		_ = os.Remove(parent)
	}
	return nil
}

// stripRCFile removes the install script's PATH block from a shell file, or
// the whole file when it only held that block (fish's conf.d/spawny.fish).
func stripRCFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out := stripBlock(string(b))
	if strings.TrimSpace(out) == "" && filepath.Base(path) == "spawny.fish" {
		return os.Remove(path)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.WriteFile(path, []byte(out), fi.Mode().Perm())
}

// stripBlock drops the lines from rcBegin to rcEnd (inclusive).
func stripBlock(s string) string {
	var out []string
	skip := false
	for _, l := range strings.SplitAfter(s, "\n") {
		switch strings.TrimRight(l, "\r\n") {
		case rcBegin:
			skip = true
			continue
		case rcEnd:
			if skip {
				skip = false
				continue
			}
		}
		if !skip {
			out = append(out, l)
		}
	}
	return strings.Join(out, "")
}

func removeBinary(path string) error {
	if goruntime.GOOS != "windows" {
		return os.Remove(path) // a running binary can be unlinked on Unix
	}
	// Windows cannot delete a running exe: a detached cmd does it once we exit.
	script := fmt.Sprintf(`ping 127.0.0.1 -n 3 >nul & del /f /q "%s" "%s.old" 2>nul & rmdir "%s" 2>nul`,
		path, path, filepath.Dir(path))
	return exec.Command("cmd", "/c", script).Start()
}

func removeWindowsPath(dirs []string) error {
	quoted := make([]string, len(dirs))
	for i, d := range dirs {
		quoted[i] = "'" + strings.ReplaceAll(strings.TrimRight(d, `\`), "'", "''") + "'"
	}
	ps := `$drop = @(` + strings.Join(quoted, ",") + `) | ForEach-Object { $_.ToLowerInvariant() }
$p = [Environment]::GetEnvironmentVariable('Path', 'User')
if ($p) {
  $keep = $p.Split(';') | Where-Object { $_ -and ($drop -notcontains $_.TrimEnd('\').ToLowerInvariant()) }
  [Environment]::SetEnvironmentVariable('Path', ($keep -join ';'), 'User')
}`
	out, err := exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", ps).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

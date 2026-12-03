package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/looons404/spawny/internal/app"
	"github.com/looons404/spawny/internal/harness"
	"github.com/looons404/spawny/internal/shim"
)

func linkCmd() *cobra.Command {
	var all, printDir bool
	c := &cobra.Command{
		Use:   "link [harness...]",
		Short: "Make a harness's own command (claude, codex...) start it through Spawny",
		Long: `Puts a small launcher named after each harness's command (claude, codex, pi...)
in Spawny's command directory. With that directory in PATH, typing ` + "`claude`" + `
in a project runs ` + "`spawny run claude`" + ` there: no picker, no extra typing.

Harnesses are linked automatically when they are installed; ` + "`spawny unlink`" + `
removes a link and keeps it removed. Set ` + "`auto_link: false`" + ` in the config to
turn automatic links off.

Without arguments, links every installed harness and refreshes existing links.`,
		Example: `  spawny link claude codex
  spawny link --all
  spawny link --dir`,
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			set, err := shim.New()
			if err != nil {
				return err
			}
			if printDir {
				fmt.Println(set.Dir)
				return nil
			}
			a, err := load()
			if err != nil {
				return err
			}
			explicit := all || len(args) > 0
			var targets []*harness.Harness
			if explicit {
				if targets, err = pickTargets(a, args, all); err != nil {
					return err
				}
			} else if targets, err = installedOrLinked(a, set); err != nil {
				return err
			}
			if len(targets) == 0 {
				fmt.Println("No harness installed yet. Link one with `spawny link <harness>`, or install it with `spawny build <harness>`.")
				return nil
			}
			linked := map[string]string{}
			var failed []string
			for _, h := range targets {
				name := h.ShimName()
				if !explicit && !a.Config.AutoLinks(h.ID) && set.Owner(name) != h.ID {
					continue // unlinked on purpose
				}
				if prev, ok := linked[name]; ok {
					fmt.Fprintf(os.Stderr, "spawny: %s and %s both use the command %q; keeping %s\n", prev, h.ID, name, prev)
					continue
				}
				if old := set.Owner(name); old != "" && old != h.ID {
					fmt.Fprintf(os.Stderr, "spawny: %q started %s, it now starts %s\n", name, old, h.ID)
				}
				if _, err := set.Write(name, h.ID); err != nil {
					fmt.Fprintf(os.Stderr, "spawny: %s: %v\n", h.ID, err)
					failed = append(failed, h.ID)
					continue
				}
				linked[name] = h.ID
				a.Config.SetNoLink(h.ID, false)
			}
			if explicit {
				if err := a.Config.Save(); err != nil {
					return err
				}
			}
			w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			for _, name := range shim.Names(linked) {
				h, _ := a.Registry.Get(linked[name])
				fmt.Fprintf(w, "%s\t-> spawny run %s\t(%s)\n", name, h.ID, h.Name)
			}
			w.Flush()
			if len(linked) > 0 {
				printPathAdvice(os.Stdout, set, shim.Names(linked))
			}
			if len(failed) > 0 {
				return fmt.Errorf("not linked: %s", strings.Join(failed, ", "))
			}
			return nil
		},
	}
	c.Flags().BoolVar(&all, "all", false, "every harness, installed or not (the first launch installs it)")
	c.Flags().BoolVar(&printDir, "dir", false, "print the directory the commands are written to")
	return c
}

func unlinkCmd() *cobra.Command {
	var all bool
	c := &cobra.Command{
		Use:               "unlink [harness...]",
		Short:             "Give a harness's command back to the system (undo `spawny link`)",
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			set, err := shim.New()
			if err != nil {
				return err
			}
			a, err := load()
			if err != nil {
				return err
			}
			targets, err := pickTargets(a, args, all)
			if err != nil {
				return err
			}
			for _, h := range targets {
				name := h.ShimName()
				removed := false
				if set.Owner(name) == h.ID {
					if removed, err = set.Remove(name); err != nil {
						return err
					}
				}
				a.Config.SetNoLink(h.ID, true)
				if removed {
					fmt.Printf("%s no longer starts %s through Spawny.\n", name, h.Name)
				} else if !all {
					fmt.Printf("%s was not linked.\n", name)
				}
			}
			return a.Config.Save()
		},
	}
	c.Flags().BoolVar(&all, "all", false, "every harness")
	return c
}

// installedOrLinked returns the harnesses that already have a link or an image.
func installedOrLinked(a *app.App, set *shim.Set) ([]*harness.Harness, error) {
	links, err := set.List()
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, id := range links {
		have[id] = true
	}
	podman := true
	if _, err := a.Podman.LookPath(); err != nil {
		podman = false
	}
	var out []*harness.Harness
	for _, h := range a.Registry.All() {
		if have[h.ID] || (podman && a.Built(h)) {
			out = append(out, h)
		}
	}
	if !podman && len(out) == 0 {
		return nil, errors.New("podman not found, so installed harnesses cannot be listed: name them (`spawny link claude`) or pass --all")
	}
	return out, nil
}

// autoLink links a harness's command after it is installed, unless the user
// turned that off. It only talks when it creates a link.
func autoLink(a *app.App, h *harness.Harness) {
	if !a.Config.AutoLinks(h.ID) {
		return
	}
	set, err := shim.New()
	if err != nil {
		return
	}
	name := h.ShimName()
	if owner := set.Owner(name); owner != "" && owner != h.ID {
		return // another harness has this command; `spawny link` decides
	}
	existed := set.Owner(name) == h.ID
	changed, err := set.Write(name, h.ID)
	if err != nil {
		if !errors.Is(err, shim.ErrForeign) {
			fmt.Fprintf(os.Stderr, "spawny: could not link %s: %v\n", name, err)
		}
		return
	}
	if !changed || existed {
		return
	}
	fmt.Fprintf(os.Stderr, "spawny: `%s` now starts %s through Spawny (undo: spawny unlink %s)\n", name, h.Name, h.ID)
	printPathAdvice(os.Stderr, set, []string{name})
}

// printPathAdvice explains how to put the command directory in PATH, or
// which other programs would run instead of the links.
func printPathAdvice(w *os.File, set *shim.Set, names []string) {
	if !set.OnPath(os.Getenv("PATH")) {
		fmt.Fprintf(w, "\n%s is not in your PATH yet, so these commands will not be found.\n", set.Dir)
		if goruntime.GOOS == "windows" {
			fmt.Fprintf(w, "Re-run the install script, or in PowerShell:\n  [Environment]::SetEnvironmentVariable('Path', '%s;' + [Environment]::GetEnvironmentVariable('Path', 'User'), 'User')\nthen open a new terminal.\n", set.Dir)
		} else {
			fmt.Fprintf(w, "Re-run the install script, or add this line to %s and open a new terminal:\n  export PATH=\"%s:$PATH\"\n", shellRC(), homeRel(set.Dir))
		}
		return
	}
	for _, n := range names {
		for _, line := range conflictNotes(set, n) {
			fmt.Fprintln(w, line)
		}
	}
}

// conflictNotes explains how a shortcut and another install of the same
// command (e.g. a native Claude Code) coexist. Nothing is ever deleted: PATH
// order decides which one runs.
func conflictNotes(set *shim.Set, name string) []string {
	before, after := set.Others(name, os.Getenv("PATH"))
	var out []string
	if len(before) > 0 {
		out = append(out, fmt.Sprintf(
			"note: %s comes before %s in PATH, so `%s` still runs it, not Spawny.\n      Put %s first in PATH (re-run the install script) or use `spawny run` directly.",
			before[0], set.Dir, name, set.Dir))
	} else if len(after) > 0 {
		out = append(out, fmt.Sprintf(
			"note: you also have %s installed (%s). It is untouched: `%s` now goes through Spawny,\n      run that path to use it directly, or `spawny unlink` to give `%s` back.",
			name, after[0], name, name))
	}
	return out
}

func shellRC() string {
	switch filepath.Base(os.Getenv("SHELL")) {
	case "zsh":
		return "~/.zshrc"
	case "fish":
		return "~/.config/fish/config.fish (fish_add_path)"
	case "bash":
		return "~/.bashrc"
	}
	return "~/.profile"
}

func homeRel(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
		return "$HOME/" + filepath.ToSlash(rel)
	}
	return p
}

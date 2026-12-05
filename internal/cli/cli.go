// Package cli implements the spawny command line.
package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/looons404/spawny/internal/app"
	"github.com/looons404/spawny/internal/config"
	"github.com/looons404/spawny/internal/harness"
	"github.com/looons404/spawny/internal/image"
	"github.com/looons404/spawny/internal/selfupdate"
	"github.com/looons404/spawny/internal/shim"
	"github.com/looons404/spawny/internal/tui"
)

// Version is set at build time with -ldflags.
var Version = "dev"

// exitError carries a container exit code up to main.
type exitError struct{ code int }

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// ExitCode extracts the exit code to use for err.
func ExitCode(err error) int {
	var e exitError
	if errors.As(err, &e) {
		return e.code
	}
	if err != nil {
		return 1
	}
	return 0
}

// IsExit reports whether err only carries a container's exit code.
func IsExit(err error) bool {
	var e exitError
	return errors.As(err, &e)
}

// Execute runs the CLI.
func Execute() error {
	selfupdate.CleanupOld()
	root := newRoot()
	return root.Execute()
}

func load() (*app.App, error) {
	a, err := app.New()
	if err != nil {
		return nil, err
	}
	a.Installed = func(h *harness.Harness) { autoLink(a, h) }
	return a, nil
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "spawny",
		Short: "Launch any coding-agent harness in an isolated Podman container",
		Long: `Spawny installs coding agents (Claude Code, Codex, OpenCode, ...) into
Podman containers and launches them on the current directory.

Run without arguments for an interactive picker.`,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runPicker()
		},
	}
	root.AddCommand(
		runCmd(), loginCmd(), shellCmd(), listCmd(), buildCmd(), updateCmd(),
		linkCmd(), unlinkCmd(), resetCmd(), pruneCmd(), envCmd(), doctorCmd(), infoCmd(), exportCmd(),
		uninstallCmd(),
	)
	return root
}

func harnessArgs(a *app.App) cobra.CompletionFunc {
	return func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveDefault
		}
		var ids []string
		for _, h := range a.Registry.All() {
			ids = append(ids, h.ID+"\t"+h.Name)
		}
		return ids, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeHarness(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	a, err := load()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	return harnessArgs(a)(cmd, args, toComplete)
}

func start(l app.Launch) error {
	a, err := load()
	if err != nil {
		return err
	}
	code, err := a.Start(l)
	if err != nil {
		return err
	}
	if code != 0 {
		return exitError{code}
	}
	return nil
}

func withHarness(id string, fn func(*app.App, *harness.Harness) error) error {
	a, err := load()
	if err != nil {
		return err
	}
	h, err := a.Registry.Get(id)
	if err != nil {
		return err
	}
	return fn(a, h)
}

func runCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "run <harness> [args...]",
		Short: "Launch a harness on the current directory",
		Example: `  spawny run claude
  spawny run codex --model gpt-5
  spawny run opencode -- --help`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withHarness(args[0], func(a *app.App, h *harness.Harness) error {
				return start(app.Launch{Harness: h, Mode: app.ModeRun, Args: stripDash(args[1:])})
			})
		},
	}
	c.Flags().SetInterspersed(false)
	return c
}

func loginCmd() *cobra.Command {
	var useBrowser bool
	c := &cobra.Command{
		Use:   "login <harness>",
		Short: "Sign a harness in (once; the login is kept in its volume)",
		Long: `Runs the harness's login flow inside its container.

By default the flow that needs no browser redirect is used when the harness
has one (device code, paste-the-code, API key). With --browser, the localhost
OAuth callback is forwarded from your machine into the container instead.`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withHarness(args[0], func(a *app.App, h *harness.Harness) error {
				mode := app.ModeLogin
				if useBrowser {
					mode = app.ModeLoginBrowser
				}
				return start(app.Launch{Harness: h, Mode: mode, Args: stripDash(args[1:])})
			})
		},
	}
	c.Flags().BoolVar(&useBrowser, "browser", false, "use the browser login with the localhost callback")
	return c
}

func shellCmd() *cobra.Command {
	c := &cobra.Command{
		Use:               "shell <harness>",
		Short:             "Open bash inside a harness container",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withHarness(args[0], func(a *app.App, h *harness.Harness) error {
				return start(app.Launch{Harness: h, Mode: app.ModeShell, Args: stripDash(args[1:])})
			})
		},
	}
	c.Flags().SetInterspersed(false)
	return c
}

func stripDash(args []string) []string {
	if len(args) > 0 && args[0] == "--" {
		return args[1:]
	}
	return args
}

func listCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List available harnesses",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := load()
			if err != nil {
				return err
			}
			status := statuses(a)
			linked := linkedCommands()
			w := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tNAME\tVENDOR\tSTATUS\tCOMMAND")
			for _, h := range a.Registry.All() {
				st := "-"
				if s, ok := status[h.ID]; ok {
					switch {
					case s.Built && s.HasHome:
						st = "ready, has data"
					case s.Built:
						st = "ready"
					case s.HasHome:
						st = "outdated image, has data"
					default:
						st = "not installed"
					}
				}
				command := "-"
				if linked[h.ID] != "" {
					command = linked[h.ID]
				}
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", h.ID, h.Name, h.Vendor, st, command)
			}
			return w.Flush()
		},
	}
}

// linkedCommands maps harness IDs to the command linked to them (`spawny link`).
func linkedCommands() map[string]string {
	out := map[string]string{}
	set, err := shim.New()
	if err != nil {
		return out
	}
	links, _ := set.List()
	for name, id := range links {
		out[id] = name
	}
	return out
}

// statuses returns nil when podman is unavailable.
func statuses(a *app.App) map[string]tui.Status {
	if _, err := a.Podman.LookPath(); err != nil {
		return nil
	}
	out := map[string]tui.Status{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, h := range a.Registry.All() {
		wg.Add(1)
		go func(h *harness.Harness) {
			defer wg.Done()
			s := tui.Status{Built: a.Built(h), HasHome: a.HasHome(h)}
			mu.Lock()
			out[h.ID] = s
			mu.Unlock()
		}(h)
	}
	wg.Wait()
	return out
}

func pickTargets(a *app.App, args []string, all bool) ([]*harness.Harness, error) {
	if all {
		return a.Registry.All(), nil
	}
	if len(args) == 0 {
		return nil, errors.New("name at least one harness, or pass --all")
	}
	var out []*harness.Harness
	for _, id := range args {
		h, err := a.Registry.Get(id)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, nil
}

func buildLike(use, short string, force bool) *cobra.Command {
	var all, base, keepGoing bool
	c := &cobra.Command{
		Use:               use + " [harness...]",
		Short:             short,
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := load()
			if err != nil {
				return err
			}
			targets, err := pickTargets(a, args, all)
			if err != nil {
				if base && len(args) == 0 {
					return a.EnsureBase(true)
				}
				return err
			}
			if all && force {
				// update --all refreshes what is installed, it does not install the rest.
				var installed []*harness.Harness
				for _, h := range targets {
					if a.Built(h) || a.HasHome(h) {
						installed = append(installed, h)
					}
				}
				targets = installed
				if len(targets) == 0 {
					fmt.Println("No harness installed yet, nothing to update.")
				}
			}
			if base {
				if err := a.EnsureBase(true); err != nil {
					return err
				}
			}
			var failed []string
			for _, h := range targets {
				if _, err := a.EnsureImage(h, app.BuildOptions{Force: force || base}); err != nil {
					if !keepGoing {
						return err
					}
					fmt.Fprintf(os.Stderr, "spawny: %s failed: %v\n", h.ID, err)
					failed = append(failed, h.ID)
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("failed: %s", strings.Join(failed, ", "))
			}
			return nil
		},
	}
	allHelp := "every harness"
	if force {
		allHelp = "every installed harness"
	}
	c.Flags().BoolVar(&all, "all", false, allHelp)
	c.Flags().BoolVar(&base, "base", false, "also rebuild the base image (pulls newer Node/Debian)")
	c.Flags().BoolVarP(&keepGoing, "keep-going", "k", false, "continue after a failure")
	return c
}

func buildCmd() *cobra.Command {
	return buildLike("build", "Install harnesses ahead of time (build their images)", false)
}

func resetCmd() *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:               "reset <harness>",
		Short:             "Delete a harness's persistent home (logins, settings, history)",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withHarness(args[0], func(a *app.App, h *harness.Harness) error {
				vol := image.HomeVolume(h.ID)
				if !a.Podman.VolumeExists(vol) {
					fmt.Printf("%s has no saved data.\n", h.Name)
					return nil
				}
				if !yes && !confirm(fmt.Sprintf("Delete volume %s (logins, settings and history of %s)?", vol, h.Name)) {
					return errors.New("cancelled")
				}
				if err := a.Reset(h); err != nil {
					return err
				}
				fmt.Printf("Removed %s.\n", vol)
				return nil
			})
		},
	}
	c.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return c
}

func stdinIsTerminal() bool { return term.IsTerminal(int(os.Stdin.Fd())) }

func confirm(q string) bool {
	if !stdinIsTerminal() {
		return false
	}
	fmt.Printf("%s [y/N] ", q)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	line = strings.ToLower(strings.TrimSpace(line))
	return line == "y" || line == "yes"
}

func pruneCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "prune",
		Short: "Remove outdated Spawny images",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := load()
			if err != nil {
				return err
			}
			removed, err := a.Prune()
			if err != nil {
				return err
			}
			if len(removed) == 0 {
				fmt.Println("Nothing to remove.")
			}
			for _, r := range removed {
				fmt.Println("removed", r)
			}
			return nil
		},
	}
}

func envCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "env",
		Short: "Manage API keys given to harnesses",
		Long: `Variables a harness asks for (see ` + "`spawny info <harness>`" + `) are taken
from your environment first, then from Spawny's config file.`,
	}
	c.AddCommand(&cobra.Command{
		Use:   "set <NAME> [value]",
		Short: "Store a variable (prompts for the value when omitted)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			val := ""
			if len(args) == 2 {
				val = args[1]
			} else {
				fmt.Printf("Value for %s: ", args[0])
				if term.IsTerminal(int(os.Stdin.Fd())) {
					b, err := term.ReadPassword(int(os.Stdin.Fd()))
					fmt.Println()
					if err != nil {
						return err
					}
					val = string(b)
				} else {
					line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
					val = strings.TrimSpace(line)
				}
			}
			if cfg.Env == nil {
				cfg.Env = map[string]string{}
			}
			cfg.Env[args[0]] = val
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Printf("Saved %s in %s\n", args[0], config.Path())
			return nil
		},
	})
	c.AddCommand(&cobra.Command{
		Use:   "unset <NAME>",
		Short: "Remove a stored variable",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			delete(cfg.Env, args[0])
			return cfg.Save()
		},
	})
	c.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List stored variables (values hidden)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			keys := make([]string, 0, len(cfg.Env))
			for k := range cfg.Env {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Printf("%s=%s\n", k, mask(cfg.Env[k]))
			}
			return nil
		},
	})
	return c
}

func mask(v string) string {
	if len(v) <= 8 {
		return "********"
	}
	return v[:4] + "…" + v[len(v)-2:]
}

func infoCmd() *cobra.Command {
	return &cobra.Command{
		Use:               "info <harness>",
		Short:             "Show how a harness is installed and launched",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeHarness,
		RunE: func(cmd *cobra.Command, args []string) error {
			return withHarness(args[0], func(a *app.App, h *harness.Harness) error {
				fmt.Printf("%s (%s)\n", h.Name, h.ID)
				if h.Vendor != "" {
					fmt.Printf("  vendor:    %s\n", h.Vendor)
				}
				if h.Homepage != "" {
					fmt.Printf("  homepage:  %s\n", h.Homepage)
				}
				if h.Description != "" {
					fmt.Printf("  about:     %s\n", h.Description)
				}
				fmt.Printf("  command:   %s\n", strings.Join(h.Command, " "))
				fmt.Printf("  shortcut:  %s (spawny link %s)\n", h.ShimName(), h.ID)
				fmt.Printf("  image:     %s\n", a.Tag(h))
				fmt.Printf("  home:      volume %s\n", image.HomeVolume(h.ID))
				if len(h.Env) > 0 {
					fmt.Printf("  env:       %s\n", strings.Join(h.Env, ", "))
				}
				if len(h.LoginHeadless) > 0 {
					fmt.Printf("  login:     %s\n", strings.Join(h.LoginHeadless, " "))
				}
				if len(h.Login) > 0 {
					fmt.Printf("  browser:   %s (callback ports %v)\n", strings.Join(h.Login, " "), h.CallbackPorts)
				}
				if len(h.Ports) > 0 {
					fmt.Printf("  ports:     %v\n", h.Ports)
				}
				fmt.Printf("  source:    %s\n", h.Source)
				if h.Notes != "" {
					fmt.Printf("\n%s\n", strings.TrimSpace(h.Notes))
				}
				fmt.Printf("\ninstall script:\n%s\n", indent(strings.TrimSpace(h.Install), "  "))
				return nil
			})
		},
	}
}

func indent(s, pre string) string {
	return pre + strings.ReplaceAll(s, "\n", "\n"+pre)
}

func runPicker() error {
	a, err := load()
	if err != nil {
		return err
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("the picker needs a terminal; use `spawny run <harness>`")
	}
	res, err := tui.Pick(a.Registry.All(), func() (map[string]tui.Status, error) {
		st := statuses(a)
		if st == nil {
			return nil, errors.New("podman not found (run `spawny doctor`)")
		}
		return st, nil
	})
	if err != nil {
		return err
	}
	switch res.Action {
	case tui.ActionRun:
		return start(app.Launch{Harness: res.Harness, Mode: app.ModeRun})
	case tui.ActionLogin:
		return start(app.Launch{Harness: res.Harness, Mode: app.ModeLogin})
	case tui.ActionShell:
		return start(app.Launch{Harness: res.Harness, Mode: app.ModeShell})
	case tui.ActionUpdate:
		_, err := a.EnsureImage(res.Harness, app.BuildOptions{Force: true})
		return err
	}
	return nil
}

func exportCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "export <harness|base> <dir>",
		Short:  "Write an image build context to a directory (debugging)",
		Hidden: true,
		Args:   cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := load()
			if err != nil {
				return err
			}
			if args[0] == "base" {
				fmt.Println(a.BaseTag())
				return a.Base.WriteTo(args[1])
			}
			h, err := a.Registry.Get(args[0])
			if err != nil {
				return err
			}
			fmt.Println(a.Tag(h))
			return image.HarnessContext(h, a.BaseTag()).WriteTo(args[1])
		},
	}
}

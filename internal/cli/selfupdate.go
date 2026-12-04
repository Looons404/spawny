package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"

	"github.com/looons404/spawny/internal/selfupdate"
)

// selfName is the argument of `spawny update` that means Spawny itself.
const selfName = "spawny"

func updateCmd() *cobra.Command {
	c := buildLike("update", "Reinstall harnesses to get their latest release, or update Spawny itself", true)
	c.Use = "update [spawny[@version]] [harness...]"
	c.Long = `Reinstalls harnesses to get their latest release.

` + "`spawny update spawny`" + ` updates Spawny itself to its latest release (the same
download the install script does, checksum included). Add @<version> to pick
one: ` + "`spawny update spawny@v0.3.0`" + `. Both can be combined:
` + "`spawny update spawny --all`" + ` updates Spawny, then every harness.`
	c.Example = `  spawny update spawny
  spawny update claude codex
  spawny update spawny --all`
	harnesses := c.RunE
	c.RunE = func(cmd *cobra.Command, args []string) error {
		self, version, rest := splitSelf(args)
		if !self && len(args) == 0 && !c.Flags().Changed("all") && !c.Flags().Changed("base") {
			return errors.New("name spawny, at least one harness, or pass --all")
		}
		if self {
			if err := updateSelf(version); err != nil {
				return err
			}
			all, _ := cmd.Flags().GetBool("all")
			base, _ := cmd.Flags().GetBool("base")
			if len(rest) == 0 && !all && !base {
				return nil
			}
			fmt.Println()
		}
		return harnesses(cmd, rest)
	}
	c.ValidArgsFunction = func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ids, dir := completeHarness(cmd, nil, toComplete)
		return append([]string{selfName + "\tSpawny itself"}, ids...), dir
	}
	return c
}

// splitSelf takes "spawny" or "spawny@<version>" out of the arguments.
func splitSelf(args []string) (self bool, version string, rest []string) {
	for _, a := range args {
		name, v, _ := strings.Cut(a, "@")
		if name == selfName {
			self, version = true, v
			continue
		}
		rest = append(rest, a)
	}
	return self, version, rest
}

func updateSelf(version string) error {
	exe, err := selfupdate.Executable()
	if err != nil {
		return fmt.Errorf("cannot find the spawny binary: %w", err)
	}
	if strings.Contains(exe, "go-build") {
		return errors.New("this spawny was started with `go run`: there is no binary to update")
	}
	if version == "" {
		version = os.Getenv("SPAWNY_VERSION")
	}
	u := selfupdate.New(Version)
	rel, err := u.Release(version)
	if err != nil {
		return err
	}
	if selfupdate.SameVersion(Version, rel.Tag) {
		fmt.Printf("Spawny is up to date (%s).\n", rel.Tag)
		return nil
	}
	fmt.Printf("Updating Spawny %s -> %s (%s/%s)...\n", Version, rel.Tag, u.OS, u.Arch)
	bin, err := u.Download(rel, func(msg string) { fmt.Fprintln(os.Stderr, "spawny: warning:", msg) })
	if err != nil {
		return err
	}
	if err := selfupdate.Replace(exe, bin); err != nil {
		return fmt.Errorf("installing %s: %w", exe, err)
	}
	fmt.Printf("Updated %s to %s.\n", exe, rel.Tag)
	// Refresh the claude, codex... shortcuts with the new version, as the
	// install script does. Best effort: they keep working either way.
	link := exec.Command(exe, "link")
	link.Stdout, link.Stderr = io.Discard, io.Discard
	_ = link.Run()
	return nil
}

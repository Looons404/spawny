package cli

import (
	"fmt"
	"os"
	goruntime "runtime"
	"strings"

	"github.com/spf13/cobra"

	"github.com/looons404/spawny/internal/config"
	"github.com/looons404/spawny/internal/shim"
)

func doctorCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check that Podman is ready",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := load()
			if err != nil {
				return err
			}
			ok := true
			check := func(good bool, label, detail string) {
				mark := "ok  "
				if !good {
					mark = "FAIL"
					ok = false
				}
				fmt.Printf("[%s] %s", mark, label)
				if detail != "" {
					fmt.Printf(": %s", detail)
				}
				fmt.Println()
			}
			info := func(label, detail string) { fmt.Printf("[info] %s: %s\n", label, detail) }

			info("spawny", Version+" ("+goruntime.GOOS+"/"+goruntime.GOARCH+")")
			info("config", config.Path())
			if set, err := shim.New(); err == nil {
				where := "in PATH"
				if !set.OnPath(os.Getenv("PATH")) {
					where = "NOT in PATH: `claude`, `codex`... will not start through Spawny"
				}
				info("commands", set.Dir+" ("+where+")")
				links, _ := set.List()
				for _, name := range shim.Names(links) {
					for _, line := range conflictNotes(set, name) {
						fmt.Println("       " + strings.ReplaceAll(line, "\n", "\n       "))
					}
				}
			}
			path, err := a.Podman.LookPath()
			check(err == nil, "podman installed", firstNonEmpty(path, errString(err)))
			if err != nil {
				fmt.Println("\nInstall Podman: https://podman.io/docs/installation")
				return fmt.Errorf("podman is required")
			}
			ver, err := a.Podman.Output("version", "--format", "{{.Client.Version}}")
			check(err == nil, "podman version", firstNonEmpty(ver, errString(err)))

			if goruntime.GOOS == "windows" || goruntime.GOOS == "darwin" {
				out, err := a.Podman.Output("machine", "list", "--format", "{{.Name}} {{.Running}}")
				running := err == nil && strings.Contains(out, "true")
				check(running, "podman machine running", firstNonEmpty(strings.ReplaceAll(out, "\n", "; "), errString(err)))
				if !running {
					fmt.Println("\nStart it with: podman machine init (first time) then podman machine start")
				}
			}
			out, err := a.Podman.Output("info", "--format", "{{.Host.Security.Rootless}}")
			check(err == nil, "podman reachable", errString(err))
			if err == nil {
				info("rootless", out)
			}
			base := a.BaseTag()
			info("base image", base+" "+present(a.Podman.ImageExists(base)))
			if !ok {
				return fmt.Errorf("some checks failed")
			}
			fmt.Println("\nAll good. Try: spawny")
			return nil
		},
	}
}

func present(b bool) string {
	if b {
		return "(built)"
	}
	return "(not built yet, built on first launch)"
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

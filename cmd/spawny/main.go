// Command spawny launches coding-agent harnesses in isolated Podman containers.
package main

import (
	"fmt"
	"os"

	"github.com/looons404/spawny/internal/cli"
)

func main() {
	err := cli.Execute()
	if err != nil && !cli.IsExit(err) {
		fmt.Fprintln(os.Stderr, "spawny:", err)
	}
	os.Exit(cli.ExitCode(err))
}

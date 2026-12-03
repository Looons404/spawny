//go:build !windows

package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looons404/spawny/internal/runtime"
)

// fakePodman answers the listing commands and records every call.
func fakePodman(t *testing.T) (*runtime.Podman, string) {
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$*" >> '` + log + `'
case "$1 $2" in
"ps --all") printf 'spawny-claude-ab12cd\nspawny-codex-ef34ab\n' ;;
"images --filter") printf 'aaa localhost/spawny-claude:111\nbbb localhost/spawny-base:222\nbbb localhost/spawny-base:latest\nccc <none>:<none>\n' ;;
"volume ls") printf 'spawny-home-claude\nmy-database\nspawny-home-codex\n' ;;
esac
`
	bin := filepath.Join(dir, "podman")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return runtime.New(bin), log
}

func TestListAndRemoveOnlyTouchSpawnyObjects(t *testing.T) {
	p, log := fakePodman(t)
	a := &App{Podman: p}
	inv, err := a.List()
	if err != nil {
		t.Fatal(err)
	}
	want := Inventory{
		Containers: []string{"spawny-claude-ab12cd", "spawny-codex-ef34ab"},
		Images:     []string{"localhost/spawny-claude:111", "localhost/spawny-base:222", "ccc"},
		Volumes:    []string{"spawny-home-claude", "spawny-home-codex"},
	}
	if !reflect.DeepEqual(inv, want) {
		t.Fatalf("List = %+v\nwant   %+v", inv, want)
	}
	if errs := a.Remove(inv); len(errs) > 0 {
		t.Fatal(errs)
	}
	b, _ := os.ReadFile(log)
	calls := string(b)
	for _, c := range []string{
		"ps --all --filter label=io.spawny.managed=true",
		"rm --force --time 2 spawny-claude-ab12cd spawny-codex-ef34ab",
		"volume rm --force spawny-home-claude spawny-home-codex",
		"rmi --force localhost/spawny-claude:111 localhost/spawny-base:222 ccc",
	} {
		if !strings.Contains(calls, c) {
			t.Errorf("missing call %q in:\n%s", c, calls)
		}
	}
	if strings.Contains(calls, "my-database") {
		t.Error("removed a volume Spawny did not create")
	}
	if strings.Index(calls, "rm --force --time") > strings.Index(calls, "volume rm") {
		t.Error("containers must go before their volumes")
	}
}

# Notes for coding agents

Spawny is a Go CLI that installs coding-agent harnesses into Podman containers
and launches them on the current directory.

- Layout: `cmd/spawny` (entry), `internal/cli` (cobra commands),
  `internal/app` (image builds and launch plans), `internal/image`
  (Containerfile rendering), `internal/runtime` (podman wrapper),
  `internal/browser` (URL bridge to the host browser), `internal/tui` (picker
  and its spinning logos from `logos/*.png`, build progress bar),
  `internal/shim` (`claude`, `codex`... shortcuts on the host PATH),
  `harnesses/*.yaml` (one manifest per harness), `images/base` (base image),
  `install.sh` / `install.ps1` (release installers).
- Tests: `go vet ./... && go test ./...`. `make integration` needs Podman.
- **Adding or fixing a harness:** follow
  [`.claude/skills/add-harness/SKILL.md`](.claude/skills/add-harness/SKILL.md).

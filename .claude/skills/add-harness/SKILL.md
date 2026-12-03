---
name: add-harness
description: Add a new coding-agent harness to Spawny (or fix an existing one) by writing its YAML manifest in harnesses/, verifying the install recipe, login flow and ports, building it with Podman and updating tests and docs. Use when asked to "add <agent> to spawny", "support <tool>", "new harness", or when a harness's install or login breaks.
---

# Adding a harness to Spawny

A harness is one YAML file in `harnesses/<id>.yaml`. It is embedded into the
binary (`assets.go`), turned into a Containerfile by
`internal/image/image.go` (`HarnessContext`) and launched by
`internal/app/app.go` (`Resolve`). Most harnesses need no Go changes.

## 1. Research the harness (do not guess)

Find, from official sources (docs, README, npm, the install script itself):

- **Install method.** Prefer, in order: npm package, `uv tool install` (Python),
  the vendor's install script, a release binary.
  - npm: `npm view <pkg> version bin engines` gives the real binary name(s) and
    the Node version it needs (the base image has Node 24).
  - Install script: download it and read it. Note where it puts the binary
    (often `~/.local/bin`), which flags it really accepts (never invent flags
    like `--skip-path`), and every host it downloads from.
- **Launcher packages.** Some npm packages only download the real binary on
  first run (Freebuff, T3 Code). Say so in `notes`; the download then lands in
  the harness's home volume.
- **Command** to start it, and how to print its version.
- **Auth.** API key variables it reads, and its login commands:
  - a flow without localhost redirect (device code, paste-a-code, API key);
  - a browser flow that redirects to `http://localhost:<port>/...`: find the
    port (docs, source, or run the login and read the URL's `redirect_uri`).
    Many ChatGPT-based logins use 1455.
- **Ports** if it serves a web UI, and how to make it bind `0.0.0.0`.
- **Config dir env var** if another harness should reuse its login
  (e.g. `CODEX_HOME`, `CLAUDE_CONFIG_DIR`).

## 2. Write the manifest

```yaml
id: mytool                 # lowercase, digits, dashes; used on the command line
name: My Tool              # display name
vendor: Acme
description: One line shown in the picker.
homepage: https://example.com
install: |                 # bash, run as root at build time, `set -euo pipefail`
  npm install -g @acme/mytool
command: [mytool]          # what `spawny run mytool` executes
bin: mytool                # host shortcut name (`spawny link`); default: first word of command
version: [mytool, version] # only if `<command> --version` does not work
env: [ACME_API_KEY]        # forwarded from the host env or `spawny env set`
set_env:                   # fixed env inside the container (non-secret)
  ACME_NO_UPDATE: "1"
login_headless: [mytool, login, --device]  # preferred by `spawny login`
login: [mytool, login]                     # browser flow (`spawny login --browser`)
callback_ports: [1455]     # localhost ports of the browser flow's callback
ports: [8080]              # web UI ports, published on the host's 127.0.0.1
open_url: http://localhost:8080   # opened once the port answers (only if the app does not open it itself)
share:                     # reuse another harness's home volume
  - harness: codex
    env: CODEX_HOME
    path: .codex
notes: |
  Anything the user must know (plans required, first-run downloads...).
```

Rules that matter:

- During the build `HOME=/opt/spawny/<id>`, not `/home/agent`: installers that
  write to `~/.local/bin` are fine, `spawny-link-bin` symlinks the binary
  named by `command[0]` into `/usr/local/bin` and fails the build if it is
  missing. `/home/agent` is a persistent volume at run time, so never install
  anything there.
- Disable self-updaters when there is a switch for it (`spawny update` reinstalls).
- Only list `callback_ports` for servers bound to the container's `127.0.0.1`.
  A web UI goes in `ports` and must bind `0.0.0.0` (pass the flag in `command`).
- Secrets never go in `set_env`; list the variable names in `env`.
- Fields are strict: unknown keys fail to load (`harness.Parse`).

## 3. Verify

```
go test ./...                               # manifest loads and validates
go build -o /tmp/spawny ./cmd/spawny
/tmp/spawny info mytool                     # rendered recipe and image tag
/tmp/spawny build mytool                    # real build with Podman
/tmp/spawny shell mytool -c 'mytool --version'
/tmp/spawny shell mytool -c 'mytool login --help'   # each login command exists
cd some-project && /tmp/spawny run mytool   # starts in /workspace/<folder>
```

`spawny export mytool <dir>` (hidden command) writes the build context, useful
to debug a failing build by hand. If Podman is not available, report that the
build was not run instead of claiming it works.

For a browser login, check the callback bridge: run `/tmp/spawny login mytool
--browser`, open the printed URL, and confirm the redirect to `localhost:<port>`
completes.

## 4. Update the repo

- Add the id to the list in `internal/harness/harness_test.go`
  (`TestBuiltinManifestsLoad`).
- Add a row to the harness table in `README.md`.
- Add its logo as `logos/<id>.png` (see `logos/README.md`); the picker falls
  back to a default logo, but `TestEveryBuiltinHarnessHasALogo` requires one
  for built-in harnesses.
- If the harness needed Go changes (new manifest field, entrypoint change in
  `images/base/`), add tests in the matching package; changing anything in
  `images/base/` changes the base image hash and rebuilds every image.

## User-only harnesses

To add a harness for one user without changing the repo, put the same YAML in
`~/.config/spawny/harnesses/` (or `%AppData%\spawny\harnesses\` on Windows).
A file with an existing `id` overrides the built-in one.

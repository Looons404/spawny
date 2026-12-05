# spawny

Launch any coding-agent harness in one command. Spawny installs each agent
into its own [Podman](https://podman.io) container and runs it on your current
directory, so you can try or switch agents without installing anything on your
machine.

```
$ cd my-project
$ spawny                 # pick an agent from a list
$ spawny run claude      # or launch one directly
$ claude                 # or just type its usual command (see Shortcuts)
▶ Claude Code · running via Spawny (/workspace/my-project)
```

## Supported harnesses

| id | Harness | Vendor |
|---|---|---|
| `antigravity` | Antigravity CLI (`agy`) | Google |
| `claude` | Claude Code | Anthropic |
| `cline` | Cline CLI | Cline |
| `codebuddy` | CodeBuddy Code | Tencent |
| `codex` | Codex | OpenAI |
| `copilot` | Copilot CLI | GitHub |
| `crush` | Crush | Charm |
| `deepseek` | DeepSeek Harness (web UI, `dsh`) | DeepSeek |
| `droid` | Droid | Factory |
| `freebuff` | Freebuff | Codebuff |
| `fx` | fx | Vercel |
| `grok` | Grok Build | xAI |
| `kilo` | Kilo Code CLI | Kilo Code |
| `kimi` | Kimi Code | Moonshot AI |
| `kiro` | Kiro CLI (`kiro-cli`) | AWS |
| `mimo` | MiMo Code | Xiaomi |
| `minimax` | MiniMax Code (`mcode`) | MiniMax |
| `muse` | Muse Code | Meta |
| `opencode` | OpenCode | Anomaly |
| `pi` | Pi | Earendil |
| `qwen` | Qwen Code | Alibaba |
| `stepcode` | Step Code (`step`, shortcut `stepcode`) | StepFun |
| `t3code` | T3 Code (web UI) | T3 Tools |
| `vibe` | Mistral Vibe | Mistral AI |

`spawny info <id>` shows how a harness is installed and which API keys it reads.

## Install

### Installation video
_(the quality of this video is horrible because GitHub's upload limit is 10mb)_


https://github.com/user-attachments/assets/54d06905-92ac-4df0-805b-9b5ddf78de7f

### Quick start
1. Install Podman.
   - **Linux**: `sudo apt install podman` (or your distro's package). Rootless Podman is recommended.
   - **Windows**: install Podman Desktop or the Podman CLI, then `podman machine init` and `podman machine start` (uses WSL2).
2. Install Spawny with the install script. It downloads the latest release,
   checks its checksum, and puts Spawny and its shortcuts directory in your
   `PATH`. Update later with `spawny update spawny` (or run the script again).
   - **Linux**:
     ```
     curl -fsSL https://raw.githubusercontent.com/looons404/spawny/main/install.sh | sh
     ```
   - **Windows** (PowerShell):
     ```
     irm https://raw.githubusercontent.com/looons404/spawny/main/install.ps1 | iex
     ```

   Settings: `SPAWNY_VERSION=v0.2.0` (a given version), `SPAWNY_INSTALL_DIR`
   (default `~/.local/bin`, or `%LocalAppData%\Programs\spawny`),
   `SPAWNY_NO_MODIFY_PATH=1` (Linux: leave your shell files alone).

   While the repository is private, the links above need a GitHub login: log
   in with `gh auth login` (the scripts then use its token to download the
   release, or set `GITHUB_TOKEN`) and fetch the script through the API:
   ```
   gh api repos/looons404/spawny/contents/install.sh -H 'Accept: application/vnd.github.raw' | sh
   ```
   To remove Spawny, see [Uninstall](#uninstall).

   Or build it with Go 1.26+: `go install github.com/looons404/spawny/cmd/spawny@latest`.
3. Check everything is ready: `spawny doctor`.

## Usage

```
spawny                          interactive picker (type to filter, enter to run; the selected harness's logo spins on the right)
spawny run <id> [args...]       run a harness on the current directory
spawny login <id> [--browser]   sign a harness in (kept between runs)
spawny shell <id>               bash inside the harness container
spawny list                     harnesses and whether they are installed
spawny build <id>... | --all    install ahead of time
spawny link [<id>...] [--all]   make `claude`, `codex`... start through Spawny
spawny unlink <id>... | --all   give a command back to the system
spawny update <id>... | --all   reinstall to get the latest release (--base also refreshes Node/Debian)
spawny update spawny[@v0.3.0]   update Spawny itself to its latest (or a given) release
spawny reset <id>               delete a harness's saved logins, settings and history
spawny env set <NAME>           store an API key (prompted, hidden)
spawny prune                    remove outdated images
spawny uninstall [--yes]        remove Spawny and everything it created
spawny doctor                   check Podman
```

Arguments after the harness id go to the harness: `spawny run codex --model gpt-5`.

### Shortcuts: `claude`, `codex`, `pi`...

When a harness is installed, Spawny also links its usual command: typing
`claude` (or `codex`, `pi`, `opencode`, `agy`...) in a project runs
`spawny run claude` there, arguments included, and prints
`▶ Claude Code · running via Spawny` so you know it is the containerized one.

- The shortcuts are small scripts in `~/.local/share/spawny/bin`
  (`%LocalAppData%\spawny\bin` on Windows; `spawny link --dir` prints it).
  The install script puts that directory first in `PATH`, so they win over a
  local install of the same tool.
- `spawny link` links every installed harness; `spawny link --all` links them
  all (the first launch installs the harness). `spawny list` shows the links.
- `spawny unlink claude` removes the shortcut and keeps it removed. Set
  `auto_link: false` in the config to never link automatically.
- Spawny never overwrites a file it did not write in that directory.

**Already have Claude Code (or Codex...) installed natively?** Nothing breaks
and nothing is removed: the shortcut lives in its own directory and `PATH`
order decides which one runs. With the install script's setup, `claude` goes
through Spawny and your native install stays reachable by its full path
(`spawny link` and `spawny doctor` print it). If your native install's
directory comes first in `PATH`, `claude` keeps running the native one and
Spawny tells you so. `spawny unlink claude` gives the command back. Tools that
start `claude` or `codex` from `PATH` themselves (some editors, scripts) also
get the Spawny version while the shortcut wins.

### How it works

- **Images.** A shared base image (Debian + Node.js, Python/uv, git, ripgrep...)
  is built once, then each harness gets a thin layer built the first time you
  launch it. Image tags are content hashes of the recipes, so changing a recipe
  rebuilds automatically. In a terminal, builds show a progress bar (the full
  build output is printed only if a build fails, and saved to a log file);
  `SPAWNY_BUILD_OUTPUT=raw` shows podman's output as it comes instead.
- **Your project.** The current directory is mounted read-write at
  `/workspace/<folder-name>`. On Linux, rootless Podman's `keep-id` maps your
  user to the container user, so files the agent creates belong to you.
- **Logins and settings.** Each harness has its own volume (`spawny-home-<id>`)
  mounted as its home directory: you sign in once and stay signed in.
  `spawny reset <id>` deletes it.
- **API keys.** Variables a harness asks for (e.g. `ANTHROPIC_API_KEY`) are
  passed from your environment when set, otherwise from Spawny's config file
  (`spawny env set`). Values are never put on the command line.

### Signing in (OAuth in a container)

Browser logins usually redirect to a server the agent runs on
`localhost:<port>` (Codex uses 1455). Inside a container that server is on the
container's own `localhost`, which your browser cannot reach. Spawny handles
this in three ways:

1. **No-redirect logins first.** `spawny login <id>` uses a device code or
   paste-the-code flow when the harness has one (`codex login --device-auth`,
   `claude auth login`).
2. **Callback bridge.** For harnesses that need the redirect (`spawny login codex --browser`,
   or a `/login` inside the agent), Spawny publishes the callback port on your
   machine's `127.0.0.1` and forwards it to the server on the container's
   loopback.
3. **Opening your browser.** Inside the container, `xdg-open` and `$BROWSER`
   hand the URL to Spawny, which opens it in your normal browser (only
   `http`/`https` URLs). The URL is also printed in case that fails.

### T3 Code

`spawny run t3code` starts the T3 Code web UI on http://localhost:3773 and
opens its pairing link. It drives the Codex and Claude Code installed in its
container and reuses the logins from `spawny login codex` and `spawny login claude`.

## Uninstall

```
spawny uninstall
```

It lists what it will delete, asks, then removes:

- Spawny's Podman containers (running agents are stopped) and images;
- the `spawny-home-<id>` volumes: logins, OAuth tokens, settings and history;
- the config directory, with the API keys saved by `spawny env set`;
- the `claude`, `codex`... shortcuts;
- the `spawny` binary and the `PATH` lines the install script added.

Only what Spawny created is touched: your other containers, images and
volumes, and native installs of the agents, stay. `--keep-binary` deletes the
data but keeps Spawny installed; `--yes` skips the question (needed when not
in a terminal). `sh install.sh --uninstall` does the opposite: it removes the
binary, shortcuts and `PATH` lines but keeps images, logins and config.

## Configuration

`~/.config/spawny/config.yaml` (Linux) or `%AppData%\spawny\config.yaml` (Windows):

```yaml
podman: podman            # podman executable (or set SPAWNY_PODMAN)
auto_link: true           # link `claude`, `codex`... when a harness is installed
env:                      # used when the variable is not set in your shell
  ANTHROPIC_API_KEY: sk-ant-...
harnesses:
  claude:
    args: [--model, opus] # always passed to `spawny run claude`
    env:
      SOME_FLAG: "1"      # always set for this harness
```

### Adding or overriding a harness

Drop a YAML file in `~/.config/spawny/harnesses/`. A file with the same `id`
as a built-in one replaces it.

```yaml
id: aider
name: Aider
vendor: Aider
install: |
  uv tool install --python 3.12 aider-chat
command: [aider]
env: [ANTHROPIC_API_KEY, OPENAI_API_KEY]
```

Fields: `install` (bash, run as root at build time), `command`, `bin` (name
of the shortcut, default: first word of `command`), `env` (keys to forward), `set_env`, `login_headless`, `login`, `callback_ports`, `ports`,
`open_url`, `share` (reuse another harness's home), `notes`. See
[`harnesses/`](harnesses) for examples.

## Development

```
make test          # unit tests
make integration   # builds real images with Podman
make cross         # Linux and Windows binaries in dist/
```

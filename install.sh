#!/bin/sh
# Spawny installer for Linux.
#
#   curl -fsSL https://raw.githubusercontent.com/looons404/spawny/main/install.sh | sh
#
# Downloads the latest release from GitHub, checks its checksum, installs the
# binary, and puts both Spawny and its command directory (where `claude`,
# `codex`, `pi`... shortcuts go) in your PATH. Running it again updates Spawny
# (so does `spawny update spawny`).
#
# Settings (environment variables):
#   SPAWNY_VERSION=v0.2.0       install this version instead of the latest
#   SPAWNY_INSTALL_DIR=DIR      where the binary goes (default: ~/.local/bin)
#   SPAWNY_NO_MODIFY_PATH=1     do not edit your shell startup file
#   GITHUB_TOKEN / GH_TOKEN     token for a private repository; a logged-in
#                               `gh` CLI is used as well when needed
# Pass --uninstall to remove Spawny, its shortcuts and the PATH lines.
# Your harness images and logins (Podman volumes) are kept: to delete those
# too, run `spawny uninstall` instead.
set -eu

REPO="looons404/spawny"
API="https://api.github.com/repos/$REPO"
MARK_BEGIN="# >>> spawny >>>"
MARK_END="# <<< spawny <<<"

info() { printf '%s\n' "$*"; }
warn() { printf 'spawny-install: %s\n' "$*" >&2; }
die() {
	warn "$*"
	exit 1
}
has() { command -v "$1" >/dev/null 2>&1; }

INSTALL_DIR="${SPAWNY_INSTALL_DIR:-$HOME/.local/bin}"
SHIM_DIR_DEFAULT="${SPAWNY_BIN_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/spawny/bin}"

# ---- shell startup files -------------------------------------------------

rc_file() {
	case "$(basename "${SHELL:-sh}")" in
	zsh) echo "${ZDOTDIR:-$HOME}/.zshrc" ;;
	bash) echo "$HOME/.bashrc" ;;
	fish) echo "${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/spawny.fish" ;;
	*) echo "$HOME/.profile" ;;
	esac
}

# pretty prints a path with $HOME instead of the home directory.
pretty() {
	case "$1" in
	"$HOME"/*) printf '$HOME/%s' "${1#"$HOME"/}" ;;
	*) printf '%s' "$1" ;;
	esac
}

# strip_block removes the lines between the spawny markers from a file.
strip_block() {
	[ -f "$1" ] || return 0
	grep -qF "$MARK_BEGIN" "$1" || return 0
	tmp="$1.spawny-tmp"
	awk -v b="$MARK_BEGIN" -v e="$MARK_END" '
		$0 == b { skip = 1; next }
		$0 == e { skip = 0; next }
		!skip' "$1" >"$tmp"
	cat "$tmp" >"$1" # keep the file's owner and permissions
	rm -f "$tmp"
}

setup_path() {
	shim_dir=$1
	rc=$(rc_file)
	mkdir -p "$(dirname "$rc")"
	case "$rc" in
	*.fish)
		{
			echo "$MARK_BEGIN"
			echo "# Spawny first, so \`claude\`, \`codex\`... start through it. Undo: spawny unlink <harness>"
			printf 'set -gx PATH "%s" "%s" $PATH\n' "$(pretty "$shim_dir")" "$(pretty "$INSTALL_DIR")"
			echo "$MARK_END"
		} >"$rc"
		;;
	*)
		strip_block "$rc"
		{
			echo "$MARK_BEGIN"
			echo "# Spawny first, so \`claude\`, \`codex\`... start through it. Undo: spawny unlink <harness>"
			printf 'export PATH="%s:%s:$PATH"\n' "$(pretty "$shim_dir")" "$(pretty "$INSTALL_DIR")"
			echo "$MARK_END"
		} >>"$rc"
		;;
	esac
	info "PATH updated in $rc"
}

# ---- downloads -----------------------------------------------------------

TOKEN="${GITHUB_TOKEN:-${GH_TOKEN:-}}"

# get URL OUTPUT [ACCEPT]
get() {
	accept=${3:-application/vnd.github+json}
	if has curl; then
		if [ -n "$TOKEN" ]; then
			curl -fsSL -H "Accept: $accept" -H "Authorization: Bearer $TOKEN" -o "$2" "$1"
		else
			curl -fsSL -H "Accept: $accept" -o "$2" "$1"
		fi
	elif has wget; then
		if [ -n "$TOKEN" ]; then
			wget -q --header="Accept: $accept" --header="Authorization: Bearer $TOKEN" -O "$2" "$1"
		else
			wget -q --header="Accept: $accept" -O "$2" "$1"
		fi
	else
		die "curl or wget is needed"
	fi
}

# release_json writes the release's metadata, using a token when the
# repository is private.
release_json() {
	if [ -n "${SPAWNY_VERSION:-}" ]; then
		v=$SPAWNY_VERSION
		case "$v" in v*) ;; *) v="v$v" ;; esac
		url="$API/releases/tags/$v"
	else
		url="$API/releases/latest"
	fi
	get "$url" "$1" && return 0
	if [ -z "$TOKEN" ] && has gh && TOKEN=$(gh auth token 2>/dev/null) && [ -n "$TOKEN" ]; then
		get "$url" "$1" && return 0
	fi
	die "cannot read release information from $url
  If the repository is private, set GITHUB_TOKEN or log in with \`gh auth login\`."
}

# asset_url JSON NAME prints the API URL of a release asset.
asset_url() {
	tr ',{}' '\n\n\n' <"$1" | awk -v want="\"$2\"" '
		/"url":/ { u = $0; sub(/.*"url": *"/, "", u); sub(/".*/, "", u) }
		/"name":/ { n = $0; sub(/.*"name": */, "", n); sub(/ *$/, "", n); if (n == want) { print u; exit } }'
}

tag_name() {
	tr ',' '\n' <"$1" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1
}

sha256() {
	if has sha256sum; then
		sha256sum "$1" | cut -d' ' -f1
	elif has shasum; then
		shasum -a 256 "$1" | cut -d' ' -f1
	fi
}

# ---- uninstall -----------------------------------------------------------

uninstall() {
	bin="$INSTALL_DIR/spawny"
	shim_dir=$SHIM_DIR_DEFAULT
	if [ -x "$bin" ]; then
		shim_dir=$("$bin" link --dir 2>/dev/null || echo "$SHIM_DIR_DEFAULT")
	fi
	if [ -d "$shim_dir" ]; then
		for f in "$shim_dir"/*; do
			[ -f "$f" ] && head -n 3 "$f" | grep -q "spawny-shim:" && rm -f "$f"
		done
		rmdir "$shim_dir" 2>/dev/null || true
	fi
	rm -f "$bin"
	for rc in "$HOME/.bashrc" "${ZDOTDIR:-$HOME}/.zshrc" "$HOME/.profile"; do
		strip_block "$rc"
	done
	rm -f "${XDG_CONFIG_HOME:-$HOME/.config}/fish/conf.d/spawny.fish"
	info "Spawny removed. Images, logins and config are kept (\`spawny uninstall\` deletes everything)."
	exit 0
}

# ---- main ----------------------------------------------------------------

case "${1:-}" in
--uninstall) uninstall ;;
"") ;;
*) die "unknown option $1 (only --uninstall)" ;;
esac

case "$(uname -s)" in
Linux) os=linux ;;
*) die "this script is for Linux; on Windows use install.ps1, elsewhere build with: go install github.com/$REPO/cmd/spawny@latest" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "unsupported CPU $(uname -m)" ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM

release_json "$tmp/release.json"
tag=$(tag_name "$tmp/release.json")
[ -n "$tag" ] || die "no release found"
archive="spawny_${tag#v}_${os}_${arch}.tar.gz"

info "Installing Spawny $tag ($os/$arch)..."
url=$(asset_url "$tmp/release.json" "$archive")
[ -n "$url" ] || die "release $tag has no $archive"
get "$url" "$tmp/$archive" application/octet-stream || die "download of $archive failed"

sums=$(asset_url "$tmp/release.json" checksums.txt)
if [ -n "$sums" ] && get "$sums" "$tmp/checksums.txt" application/octet-stream; then
	want=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
	got=$(sha256 "$tmp/$archive")
	if [ -z "$got" ]; then
		warn "no sha256sum or shasum: checksum not verified"
	elif [ "$want" != "$got" ]; then
		die "checksum mismatch for $archive"
	fi
else
	warn "checksums.txt not found: checksum not verified"
fi

tar -xzf "$tmp/$archive" -C "$tmp" spawny
mkdir -p "$INSTALL_DIR"
# Write next to the target then rename, so a running spawny is not disturbed.
cp "$tmp/spawny" "$INSTALL_DIR/.spawny.new"
chmod 755 "$INSTALL_DIR/.spawny.new"
mv -f "$INSTALL_DIR/.spawny.new" "$INSTALL_DIR/spawny"
bin="$INSTALL_DIR/spawny"
info "Installed $bin ($("$bin" --version))"

shim_dir=$("$bin" link --dir 2>/dev/null || echo "$SHIM_DIR_DEFAULT")
mkdir -p "$shim_dir"

if [ "${SPAWNY_NO_MODIFY_PATH:-}" = "1" ]; then
	info "PATH not modified. Add this to your shell startup file:"
	info "  export PATH=\"$(pretty "$shim_dir"):$(pretty "$INSTALL_DIR"):\$PATH\""
else
	setup_path "$shim_dir"
fi

# Link harnesses that are already installed (and refresh existing links).
if has podman; then
	out=$(PATH="$shim_dir:$INSTALL_DIR:$PATH" "$bin" link 2>&1) || true
	case "$out" in *"-> spawny run"*)
		info ""
		info "Commands that now start through Spawny:"
		printf '%s\n' "$out" | grep -e '-> spawny run' -e '^note:' -e '^      ' | sed 's/^/  /'
		;;
	esac
else
	info ""
	info "Podman is not installed yet: install it (e.g. sudo apt install podman), then run spawny doctor."
fi

other=$(command -v spawny 2>/dev/null || true)
if [ -n "$other" ] && [ "$other" != "$bin" ]; then
	warn "another spawny is in your PATH ($other); the new one is $bin"
fi

info ""
info "Done. Open a new terminal (or run: export PATH=\"$shim_dir:$INSTALL_DIR:\$PATH\"), then:"
info "  cd your-project"
info "  spawny            # pick an agent"
info "  claude            # or start one directly once it is installed (spawny build claude)"

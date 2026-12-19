#!/usr/bin/env bash
# Install binaries from https://github.com/rainhuang0220/whereToken/releases. No Go required.
#   curl -fsSL https://raw.githubusercontent.com/rainhuang0220/whereToken/main/scripts/install.sh | bash
# Optional: PREFIX=$HOME/.local WHERETOKEN_VERSION=0.1.0 bash scripts/install.sh
set -euo pipefail

REPO="${WHERETOKEN_REPO:-rainhuang0220/whereToken}"

# A piped installer cannot export PATH back into its parent. Prefer an
# existing user directory that the invoking shell already searches.
explicit_dir="${BIN_DIR:-${PREFIX:-}}"
choose_bin_dir() {
  if [ -n "${BIN_DIR:-}" ]; then
    printf '%s\n' "$BIN_DIR"
    return
  fi
  if [ -n "${PREFIX:-}" ]; then
    printf '%s\n' "$PREFIX/bin"
    return
  fi
  local home dir physical rest="$PATH:"
  case "${HOME:-}" in /*) ;; *) echo "wheretoken: need an absolute HOME or BIN_DIR" >&2; return 1 ;; esac
  home=$(CDPATH= cd -P -- "$HOME" && pwd -P) || return 1
  while [ -n "$rest" ]; do
    dir=${rest%%:*}
    rest=${rest#*:}
    # Ignore relative entries, system paths and symlinks out of HOME.
    case "$dir" in "${HOME%/}"/*) ;; *) continue ;; esac
    [ -d "$dir" ] && [ -O "$dir" ] && [ -w "$dir" ] && [ -x "$dir" ] || continue
    physical=$(CDPATH= cd -P -- "$dir" && pwd -P) || continue
    case "$physical" in "$home"/*) ;; *) continue ;; esac
    [ ! -L "$dir/wheretoken" ] || continue
    printf '%s\n' "$dir"
    return
  done
  # The fallback may not exist. Check its nearest existing parent before
  # mkdir so a redirected .local cannot silently turn into a shared install.
  dir="$HOME/.local/bin"
  while [ ! -e "$dir" ] && [ ! -L "$dir" ]; do
    dir=${dir%/*}
  done
  physical=$(CDPATH= cd -P -- "$dir" && pwd -P) || return 1
  case "$physical" in
    "$home"|"$home"/*) ;;
    *) echo "wheretoken: choose an explicit BIN_DIR outside HOME" >&2; return 1 ;;
  esac
  if [ -L "$HOME/.local/bin/wheretoken" ]; then
    echo "wheretoken: refusing to replace a linked launcher" >&2
    return 1
  fi
  printf '%s\n' "$HOME/.local/bin"
}

BIN_DIR="$(choose_bin_dir)"

need() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "wheretoken: need $1 on PATH" >&2
    exit 1
  fi
}

need curl
need tar
need uname
need mkdir

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$os" in
  darwin) os=darwin ;;
  linux) os=linux ;;
  mingw*|msys*|cygwin*)
    echo "wheretoken: on Windows use scripts/install.ps1" >&2
    exit 1
    ;;
  *)
    echo "wheretoken: unsupported OS $os" >&2
    exit 1
    ;;
esac
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *)
    echo "wheretoken: unsupported arch $arch" >&2
    exit 1
    ;;
esac

asset="wheretoken_${os}_${arch}.tar.gz"

version="${WHERETOKEN_VERSION:-}"
version="${version#v}"

if [ -n "${WHERETOKEN_RELEASE_URL:-}" ]; then
  base="${WHERETOKEN_RELEASE_URL%/}"
elif [ -n "$version" ]; then
  base="https://github.com/${REPO}/releases/download/v${version}"
else
  base="https://github.com/${REPO}/releases/latest/download"
fi

url="${base}/${asset}"
sums_url="${base}/checksums.txt"

remember_path() {
  [ -n "${HOME:-}" ] || return 0
  local line="$1" rc="${ZDOTDIR:-$HOME}/.zshrc"
  if [ -n "${SHELL:-}" ] && [ "${SHELL##*/}" = bash ]; then
    rc="$HOME/.bashrc"
    if [ -f "$HOME/.bash_profile" ]; then rc="$HOME/.bash_profile"; fi
  fi
  if [ -f "$rc" ] && grep -Fx -- "$line" "$rc" >/dev/null 2>&1; then
    return 0
  fi
  printf '\n# whereToken\n%s\n' "$line" >>"$rc"
  echo "wheretoken: saved PATH in $rc" >&2
}

finish() {
  local ver resolved line
  ver=$("${BIN_DIR}/wheretoken" --version) || { echo "wheretoken: installed binary did not start" >&2; exit 1; }
  if [ -z "$ver" ]; then
    echo "wheretoken: version unavailable" >&2
    exit 1
  fi
  resolved=$(command -v wheretoken || true)
  if [ -n "$resolved" ] && [ "$resolved" -ef "$BIN_DIR/wheretoken" ]; then
    echo "wheretoken: command available ($ver)" >&2
    printf '%q\n' "$resolved" >&2
    return
  fi
  printf -v line 'export PATH=%q:"$PATH"' "$BIN_DIR"
  printf 'wheretoken: verified %s at %q\n' "$ver" "$BIN_DIR/wheretoken" >&2
  if [ -n "$resolved" ]; then
    printf 'wheretoken: new binary shadowed by %q\n' "$resolved" >&2
  else
    echo "wheretoken: not on this shell's PATH" >&2
  fi
  printf 'wheretoken: to use it here, run %s\n' "$line" >&2
  if [ -z "$resolved" ]; then
    remember_path "$line"
    # An explicit destination also supports staging outside PATH.
    if [ -n "$explicit_dir" ]; then return; fi
  fi
  exit 1
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "wheretoken: downloading ${url}" >&2
if ! curl -fsSL -A wheretoken-install -o "$tmp/$asset" "$url"; then
  echo "wheretoken: download failed" >&2
  exit 1
fi
if ! curl -fsSL -A wheretoken-install -o "$tmp/checksums.txt" "$sums_url"; then
  echo "wheretoken: no checksums.txt; refusing to install" >&2
  exit 1
fi
if command -v sha256sum >/dev/null 2>&1; then
  (cd "$tmp" && grep -F "$asset" checksums.txt | sha256sum -c -)
elif command -v shasum >/dev/null 2>&1; then
  (cd "$tmp" && grep -F "$asset" checksums.txt | shasum -a 256 -c -)
else
  echo "wheretoken: need sha256sum or shasum to verify the download" >&2
  exit 1
fi
tar -xzf "$tmp/$asset" -C "$tmp"
bin=""
if [ -f "$tmp/wheretoken" ]; then
  bin="$tmp/wheretoken"
else
  bin=$(find "$tmp" -type f -name wheretoken | head -n 1)
fi
if [ -z "$bin" ]; then
  echo "wheretoken: archive had no binary" >&2
  exit 1
fi
mkdir -p "$BIN_DIR"
if command -v install >/dev/null 2>&1; then
  install -m 0755 "$bin" "$BIN_DIR/wheretoken"
else
  cp "$bin" "$BIN_DIR/wheretoken"
  chmod 0755 "$BIN_DIR/wheretoken"
fi
finish

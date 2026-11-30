#!/bin/sh
set -eu

repo=${GLOWBOM_REPO:-${GLOWBY_REPO:-glowbom/glowbom-oss}}
install_dir=${GLOWBOM_INSTALL_DIR:-${GLOWBY_INSTALL_DIR:-"$HOME/.local/bin"}}

fail() { printf 'error: %s\n' "$*" >&2; exit 1; }

check_source() {
  [ -f "$1/backend/go.mod" ] && [ -f "$1/cli/go.mod" ] && [ -f "$1/web/package.json" ] ||
    fail "The selected OSS source is missing its backend, CLI, or web files."
}

download() {
  curl --proto '=https' --proto-redir '=https' -fsSL "$1" -o "$2" || fail "Could not download $1."
}

quote_path() {
  printf "'"
  printf '%s' "$1" | sed "s/'/'\\\\''/g"
  printf "'"
}

link_runtime() {
  mv "$work/$binary" "$runtime/$binary"
  ln -s "$runtime/$binary" "$work/$binary"
  if [ "$os" = darwin ] && [ "$local_source" = false ]; then
    # Older Mac CLIs look beside the invoking symlink. Check with a clean home and
    # no tools on PATH so doctor only needs to report where it found the sources.
    mkdir "$work/check-home"
    report=$(cd "$work/check-home" && env -i HOME="$work/check-home" PATH=/nonexistent "$work/$binary" doctor 2>&1) || :
    if ! printf '%s\n' "$report" | grep -F "($runtime)" >/dev/null; then
      {
        printf '#!/bin/sh\nexec '
        quote_path "$runtime/$binary"
        printf ' "$@"\n'
      } > "$runtime/.glowbom-launch"
      chmod 755 "$runtime/.glowbom-launch"
      ln -sf "$runtime/.glowbom-launch" "$work/$binary"
    fi
  fi
}

install_hint() {
  printf 'Installed %s\n' "$install_dir/$binary"
  if [ "$(command -v "$binary" || :)" != "$install_dir/$binary" ]; then
    # Print a command that also works for paths with spaces or apostrophes.
    quoted_dir=$(quote_path "$install_dir")
    printf 'To use this installation in your current shell, run:\n'
    shell_path=${SHELL:-sh}
    case "${shell_path##*/}" in
      fish) printf '  fish_add_path --prepend %s\n' "$quoted_dir" ;;
      csh|tcsh) printf '  setenv PATH %s:"$PATH"\n' "$quoted_dir" ;;
      *) printf '  export PATH=%s:"$PATH"\n' "$quoted_dir" ;;
    esac
  fi
  if [ "$os" = windows ]; then
    printf 'Run glowbom version to check the Windows CLI. Use WSL for the local OSS app.\n'
  else
    printf 'Run glowbom doctor to check your tools, then glowbom start to open the app.\n'
  fi
}

main() {
  case "$#:${1:-}" in
    0:) local_source=false ;;
    1:--from-source) local_source=true ;;
    *) fail "Usage: sh scripts/install.sh [--from-source]" ;;
  esac
  case "$(uname -s)" in
    Darwin*) os=darwin ;;
    Linux*) os=linux ;;
    MINGW*|MSYS*|CYGWIN*) os=windows ;;
    *) fail "Unsupported system: $(uname -s)" ;;
  esac
  case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) fail "Unsupported architecture: $(uname -m)" ;;
  esac

  binary=glowbom
  [ "$os" != windows ] || binary=glowbom.exe
  mkdir -p "$install_dir" || fail "Choose a writable GLOWBOM_INSTALL_DIR."
  install_dir=$(CDPATH='' cd -- "$install_dir" && pwd -P)
  [ ! -d "$install_dir/$binary" ] || fail "$install_dir/$binary is a directory."
  work=$(mktemp -d "$install_dir/.glowbom-install.XXXXXXXX") || fail "Cannot write to $install_dir. Choose a writable GLOWBOM_INSTALL_DIR."
  runtime=''
  keep_runtime=false
  trap 'rm -rf "$work"; if [ -n "$runtime" ] && [ "$keep_runtime" = false ]; then rm -rf "$runtime"; fi' 0
  trap 'exit 1' HUP INT TERM

  if [ "$local_source" = true ]; then
    source_root=$(CDPATH='' cd -- "$(dirname "$0")/.." && pwd -P)
    check_source "$source_root"
    command -v go >/dev/null 2>&1 || fail "Install Go to build the CLI from your checkout."
    release=checkout
    (cd "$source_root/cli" && go build -buildvcs=false -o "$work/$binary" .)
  else
    release_url=$(curl --proto '=https' --proto-redir '=https' -fsSLI -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
      fail "Could not find the latest release for $repo."
    tag_prefix="https://github.com/$repo/releases/tag/"
    case "$release_url" in
      "$tag_prefix"v*) release=${release_url#"$tag_prefix"} ;;
      *) fail "Expected a versioned Glowbom release at $release_url." ;;
    esac
    case "$release" in *[!A-Za-z0-9.+_-]*) fail "Unsupported release tag: $release" ;; esac
  fi

  if [ "$os" != windows ]; then
    data_dir=${XDG_DATA_HOME:-"$HOME/.local/share"}/glowbom/oss
    mkdir -p "$data_dir" || fail "Cannot create the OSS runtime directory at $data_dir."
    data_dir=$(CDPATH='' cd -- "$data_dir" && pwd -P)
    if [ "$local_source" = false ]; then
      linked=$(readlink "$install_dir/$binary" 2>/dev/null || :)
      case "$linked" in
        "$data_dir/$release-$os-$arch."*/glowbom|"$data_dir/$release-$os-$arch."*/.glowbom-launch)
          installed=${linked%/*}
          if [ -x "$installed/glowbom" ] && [ -x "$linked" ] && [ -f "$installed/backend/go.mod" ] &&
             [ -f "$installed/cli/go.mod" ] && [ -f "$installed/web/package.json" ] &&
             [ "$(cat "$installed/.glowbom-install-source" 2>/dev/null || :)" = "1 $repo/$release" ]; then
            install_hint
            return
          fi ;;
      esac
    fi
    runtime=$(mktemp -d "$data_dir/$release-$os-$arch.XXXXXXXX")
  fi

  if [ "$local_source" = true ]; then
    if [ "$os" != windows ]; then
      for dir in backend cli web extras project; do
        [ ! -d "$source_root/$dir" ] || ln -s "$source_root/$dir" "$runtime/$dir"
      done
    fi
  else
    assets="https://github.com/$repo/releases/download/$release"
    archive="glowbom-$os-$arch"
    printf 'Downloading Glowbom OSS %s for %s/%s...\n' "$release" "$os" "$arch"
    if [ "$os" = windows ]; then
      download "$assets/$archive.zip" "$work/cli.zip"
      unzip -p "$work/cli.zip" "$binary" > "$work/$binary"
    else
      download "$assets/$archive.tar.gz" "$work/cli.tar.gz"
      tar -xzOf "$work/cli.tar.gz" "$binary" > "$work/$binary"
      download "https://github.com/$repo/archive/refs/tags/$release.tar.gz" "$work/source.tar.gz"
      tar -xzf "$work/source.tar.gz" --strip-components=1 -C "$runtime"
      check_source "$runtime"
      for reserved in glowbom .glowbom-launch .glowbom-install-source; do
        if [ -e "$runtime/$reserved" ] || [ -L "$runtime/$reserved" ]; then
          fail "Unexpected file in source archive: $reserved"
        fi
      done
      printf '1 %s\n' "$repo/$release" > "$runtime/.glowbom-install-source"
    fi
  fi

  [ -s "$work/$binary" ] || fail "The CLI archive did not contain $binary."
  chmod 755 "$work/$binary"
  if [ "$os" != windows ]; then
    link_runtime
  fi
  # Publish only the complete installation. Retain an older runtime for running processes.
  keep_runtime=true
  if ! mv -f "$work/$binary" "$install_dir/$binary"; then
    keep_runtime=false
    fail "Could not install $binary in $install_dir."
  fi
  install_hint
}

main "$@"

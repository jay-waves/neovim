#!/bin/sh
# Install the current main branch; requires Git, Go, Python 3 with pip, and a POSIX shell.
(
    set -eu
    command -v git >/dev/null 2>&1 || { echo 'git is required.' >&2; exit 1; }
    command -v go >/dev/null 2>&1 || { echo 'Go is required to build finder.' >&2; exit 1; }
    command -v python3 >/dev/null 2>&1 || { echo 'Python 3 is required for WrapText.' >&2; exit 1; }
    app=${NVIM_APPNAME:-nvim}
    case "$app" in .|..|*/*|*\\*) echo 'NVIM_APPNAME must be a directory name.' >&2; exit 1 ;; esac
    target="${XDG_CONFIG_HOME:-${HOME:?HOME is required}/.config}/$app"
    parent=$(dirname "$target")
    mkdir -p "$parent"
    stage=$(mktemp -d "$parent/.nvim-install.XXXXXXXX")
    backup=
    cleanup() {
        code=$?
        trap - EXIT HUP INT TERM
        if [ "$code" -ne 0 ] && [ -n "$backup" ] && [ ! -e "$target" ] && [ ! -L "$target" ]; then
            mv "$backup" "$target" || echo "Restore backup manually: $backup" >&2
        fi
        rm -rf "$stage"
        exit "$code"
    }
    trap cleanup EXIT
    trap 'exit 130' HUP INT TERM
    git clone --depth 1 --branch main https://github.com/jay-waves/neovim.git "$stage/config"
    test -f "$stage/config/init.lua"
    if ! (
        cd "$stage/config/finder" || exit 1
        export GOTOOLCHAIN=local
        host_os=$(go env GOHOSTOS) || exit 1
        host_arch=$(go env GOHOSTARCH) || exit 1
        case "$host_os" in windows) finder_exe=finder.exe ;; *) finder_exe=finder ;; esac
        GOOS="$host_os" GOARCH="$host_arch" go build -o "./$finder_exe" .
    ); then
        echo 'Failed to build finder with the local Go toolchain.' >&2
        exit 1
    fi
    python3 -m pip install --user budoux
    if [ -e "$target" ] || [ -L "$target" ]; then
        backup="$target.backup.$(date +%Y%m%d%H%M%S).${stage##*.}"
        mv "$target" "$backup"
        printf 'Backup: %s\n' "$backup"
    fi
    mv "$stage/config" "$target"
    printf 'Installed main: %s\n' "$target"
)

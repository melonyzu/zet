#!/usr/bin/env bash
# Install a built Zet binary for the current user; never change host services.
set -euo pipefail
umask 077
if [[ $(id -u) == 0 ]]; then
  echo "Run this installer as your own unprivileged user, not root." >&2
  exit 1
fi
root=$(cd -- "$(dirname -- "$0")/.." && pwd)
prefix="$HOME/.local"
config_dir="${XDG_CONFIG_HOME:-$HOME/.config}/zet"
upgrade=false
while (($#)); do
  case "$1" in
    --prefix) [[ $# -ge 2 ]] || exit 2; prefix=$2; shift 2 ;;
    --config-dir) [[ $# -ge 2 ]] || exit 2; config_dir=$2; shift 2 ;;
    --upgrade) upgrade=true; shift ;;
    --help) echo "Usage: $0 [--prefix /absolute/path] [--config-dir /absolute/path] [--upgrade]"; exit 0 ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
done
[[ $prefix == /* && $config_dir == /* ]] || { echo "Use absolute paths." >&2; exit 2; }
src="$root/bin/zet"
[[ -x $src ]] || { echo "No built binary. Run make build or extract the matching binary release." >&2; exit 1; }
[[ -r $root/config.example.json ]] || { echo "Missing configuration example." >&2; exit 1; }
"$src" version
mkdir -p -- "$prefix/bin" "$config_dir"
dest="$prefix/bin/zet"
config="$config_dir/zet.json"
if [[ -e $dest || -L $dest ]]; then
  [[ $upgrade == true && -f $dest && ! -L $dest ]] || { echo "Binary already exists; pass --upgrade to replace a regular file." >&2; exit 1; }
fi
if [[ -e $config || -L $config ]]; then
  [[ -f $config && ! -L $config ]] || { echo "Existing configuration is not a regular file." >&2; exit 1; }
  echo "Keeping existing configuration: $config"
else
  (set -o noclobber; cat "$root/config.example.json" > "$config")
fi
temp=$(mktemp "$prefix/bin/.zet.XXXXXX")
trap 'rm -f -- "$temp"' EXIT
install -m 0755 -- "$src" "$temp"
if [[ $upgrade == true ]]; then
  mv -fT -- "$temp" "$dest"
else
  # link fails rather than overwriting if a binary appeared since the check.
  ln -- "$temp" "$dest"
fi
printf '\nInstalled %s\n' "$dest"
printf 'First run: %q init-user --config %q --username admin\n' "$dest" "$config"
printf 'Start:     %q serve --config %q\n' "$dest" "$config"
printf 'Doctor:    %q doctor --config %q\n' "$dest" "$config"
echo "Open the configured origin in your browser. No background service was started."

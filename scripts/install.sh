#!/bin/sh
# Links bin/amc into a personal folder that a new terminal finds. It changes no shell
# configuration. BINDIR=... chooses the folder.
set -eu
cd "$(dirname "$0")/.."

# The PATH of a new terminal, without what this process inherited.
seen=$(env -i HOME="$HOME" USER="${USER:-}" TERM=xterm SHELL="${SHELL:-/bin/sh}" "${SHELL:-/bin/sh}" -lic 'printf "\n:%s:\n" "$PATH"' 2>/dev/null </dev/null | tail -n 1) || seen=":$PATH:"
dir="${BINDIR:-}"
if [ -z "$dir" ]; then
  for d in "$HOME/.local/bin" "$HOME/bin" "$HOME/go/bin" /opt/homebrew/bin /usr/local/bin; do
    case "$seen" in *":$d:"*) if [ -d "$d" ] && [ -w "$d" ]; then dir=$d; break; fi ;; esac
  done
fi
dir="${dir:-$HOME/.local/bin}"
mkdir -p "$dir"
if [ -e "$dir/amc" ] && [ ! -L "$dir/amc" ]; then
  echo "install: $dir/amc exists and is another program; set BINDIR to another folder" >&2
  exit 1
fi
ln -sf "$PWD/bin/amc" "$dir/amc"
echo "Installed: $dir/amc"
case "$seen" in
  *":$dir:"*) ;;
  *) echo "Add $dir to your PATH, or run $PWD/bin/amc" ;;
esac

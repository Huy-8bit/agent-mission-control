#!/bin/sh
# Starts the server in Docker, builds the native tools and enrolls this machine.
# Safe to run again: it keeps the database password, the machine ID and your settings.
set -eu
cd "$(dirname "$0")/.."

for c in docker go; do
  command -v "$c" >/dev/null || { echo "setup: $c is required" >&2; exit 1; }
done
if [ ! -f .env ]; then
  (umask 077; echo "AMC_DB_PASSWORD=$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom | head -c 32)" > .env)
  echo "Created .env with a random database password."
fi

echo "Starting PostgreSQL and the server ..."
docker compose up -d --build --wait

echo "Building the collector and the CLI ..."
make -s install

url="http://localhost:${AMC_PORT:-7410}"
case "$(uname -s)" in
  Darwin) config="$HOME/Library/Application Support/agent-mission-control/collector.json" ;;
  *) config="${XDG_CONFIG_HOME:-$HOME/.config}/agent-mission-control/collector.json" ;;
esac
config="${AMC_CONFIG:-$config}"
if [ -f "$config" ]; then
  echo "Kept $config. Delete it to enroll this machine again."
else
  docker compose exec -T server /amc-server token create -name "$(hostname -s)" -role collector |
    ./bin/amc-collector init --server "$url" --token -
fi

cat <<TEXT

Next:
  1. Start everything and open $url (no login on this machine):  amc
  2. Create a task and choose the folder it works in. You allow a folder once.
  3. See Claude Code live. This prints the hooks; add --write to install them (a backup is made):
       ./bin/amc integrate claude-code --settings-file ~/.claude/settings.json

Without the hooks, sessions still appear from the session logs, a few seconds later.
Codex needs no setup: its sessions are read from its session logs.
TEXT

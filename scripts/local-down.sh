#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUN_DIR="${HANZO_RUN_DIR:-$ROOT_DIR/.hanzo/run}"

if [[ ! -d "$RUN_DIR" ]]; then
  echo "[ok] no running local processes ($RUN_DIR does not exist)"
  exit 0
fi

stop_pidfile() {
  local pidfile="$1"
  local name pid
  name="$(basename "$pidfile" .pid)"
  pid="$(cat "$pidfile" 2>/dev/null || true)"

  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
    echo "[stop] stopping $name (pid $pid)"
    kill -TERM "$pid" 2>/dev/null || true
    for _ in 1 2 3 4 5; do
      if ! kill -0 "$pid" 2>/dev/null; then
        break
      fi
      sleep 1
    done
    if kill -0 "$pid" 2>/dev/null; then
      echo "[stop] force-stopping $name (pid $pid)"
      kill -KILL "$pid" 2>/dev/null || true
    fi
  else
    echo "[ok]   $name not running (clearing stale pidfile)"
  fi
  rm -f "$pidfile"
}

shopt -s nullglob
for pidfile in "$RUN_DIR"/*.pid; do
  stop_pidfile "$pidfile"
done

if [[ -f "$RUN_DIR/cloud.cid" ]]; then
  cid="$(cat "$RUN_DIR/cloud.cid" 2>/dev/null || true)"
  if [[ -n "$cid" ]] && command -v docker >/dev/null 2>&1; then
    echo "[stop] stopping container $cid"
    docker stop "$cid" >/dev/null 2>&1 || true
  fi
  rm -f "$RUN_DIR/cloud.cid"
fi

echo "[ok] local stack stopped"

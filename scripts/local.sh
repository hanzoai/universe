#!/usr/bin/env bash
# One machine, whole stack. Usage: scripts/local.sh up|down|status|e2e
#
# up builds hanzoai/cloud (the host plus the apps listed in APPS) at the version
# pinned in releases.lock.yaml, then runs it with its own IAM and SQLite data.
# Nothing leaves this machine: the issuer and API URL are the local host, and no
# key is needed.
#
# Optional parts say what they need and are skipped otherwise:
#   hanzod  (local engine)  - found on PATH or HANZOD_BIN
#   web     (browser app)   - a checkout of the web app at APP_DIR
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STATE="${HANZO_DIR:-$ROOT/.hanzo}"
SRC="${HANZO_CLOUD_DIR:-$STATE/cloud}"
DATA="$STATE/data"
RUN="$STATE/run"
PORT="${PORT:-8080}"
APPS="${APPS:-iam audit pubsub kms o11y s3 platform project agent webhook sync destination notify auto studio reward triage ai flag base team bot code node}"
HANZOD_URL="http://127.0.0.1:${HANZOD_PORT:-3690}"
APP_URL="http://127.0.0.1:${APP_PORT:-3000}"
CLOUD_URL="http://127.0.0.1:$PORT"

# One number, a block of seven ports from it, so two stacks can run side by side.
ports() {
  export CLOUD_HEALTH_LISTEN=":$((PORT + 1))" CLOUD_ZAP_LISTEN="127.0.0.1:$((PORT + 2))" \
    CLOUD_TASKS_GATED_PORT="$((PORT + 3))" CLOUD_PUBSUB_PORT="$((PORT + 4))" \
    CLOUD_KAFKA_PORT="$((PORT + 5))" CLOUD_AMQP_PORT="$((PORT + 6))"
}

up_url() { curl --noproxy '*' -fsS --max-time 2 "$1" >/dev/null 2>&1; }
alive()  { [[ -f "$RUN/$1.pid" ]] && kill -0 "$(cat "$RUN/$1.pid")" 2>/dev/null; }
listening() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

pinned() { sed -n '/^  cloud:/,/^  [a-z]/s/^    tag: "\(.*\)"/\1/p' "$ROOT/releases.lock.yaml" | head -1; }

build() {
  command -v go >/dev/null || { echo "[error] Go is needed to build the stack (https://go.dev/dl)" >&2; exit 1; }
  local tag; tag="$(pinned)"
  if [[ ! -d "$SRC/.git" ]]; then
    echo "[build] fetching hanzoai/cloud v$tag"
    git clone -q --depth 1 --branch "v$tag" https://github.com/hanzoai/cloud "$SRC"
  fi
  local stamp="$SRC/bin/.built"
  if [[ -x "$SRC/bin/cloud" && "$(cat "$stamp" 2>/dev/null)" == "$tag $APPS" ]]; then return; fi
  echo "[build] host and apps: $APPS"
  ( cd "$SRC"
    export CGO_ENABLED=0
    flags=(-p "${BUILD_JOBS:-2}" -trimpath -tags "sqlite_fts5 sqlite_math_functions" -ldflags "-s -w")
    go build "${flags[@]}" -o bin/cloud ./cmd/cloud
    # shellcheck disable=SC2046
    go build "${flags[@]}" -o bin/ $(for a in $APPS; do echo "./plugin/$a"; done)
  )
  echo "$tag $APPS" >"$stamp"
}

wait_ready() {
  for _ in $(seq 1 "${TIMEOUT:-60}"); do
    up_url "$CLOUD_URL/readyz" && return 0
    alive cloud || { echo "[error] cloud exited; see $RUN/cloud.log" >&2; tail -n 20 "$RUN/cloud.log" >&2; return 1; }
    sleep 1
  done
  echo "[error] cloud not ready after ${TIMEOUT:-60}s; see $RUN/cloud.log" >&2; return 1
}

cmd_up() {
  mkdir -p "$DATA" "$RUN"
  ports
  if alive cloud; then echo "[ok]   cloud already running (pid $(cat "$RUN/cloud.pid"))"; else
    for p in $(seq "$PORT" $((PORT + 6))); do
      listening "$p" && { echo "[error] port $p is busy; pick another block: PORT=<n> make up" >&2; exit 1; }
    done
    local bin="${CLOUD_BIN:-}"
    if [[ -z "$bin" ]]; then build; bin="$SRC/bin/cloud"; fi
    # A key for the local encrypted store, made once and kept beside the data.
    [[ -f "$DATA/.key" ]] || (umask 077; openssl rand -base64 32 >"$DATA/.key")
    export CLOUD_KMS_MASTER_KEY_REF="$(cat "$DATA/.key")" CLOUD_DATA_DIR="$DATA" CLOUD_PLACEMENT=private
    export IAM_DEV_BOOTSTRAP=1 IAM_DEV_HOST_RELATIVE=1
    export CLOUD_IAM_ISSUER="${CLOUD_IAM_ISSUER:-$CLOUD_URL}" IAM_ENDPOINT="$CLOUD_URL" CLOUD_API_URL="${CLOUD_API_URL:-$CLOUD_URL}"
    export CLOUD_JWKS_URL="$CLOUD_URL/v1/iam/.well-known/jwks"
    nohup "$bin" --listen "127.0.0.1:$PORT" --data-dir "$DATA" --domain "127.0.0.1:$PORT" \
      --iam-issuer "$CLOUD_IAM_ISSUER" >"$RUN/cloud.log" 2>&1 </dev/null &
    echo $! >"$RUN/cloud.pid"
    wait_ready
    echo "[ok]   cloud  $CLOUD_URL"
  fi

  if up_url "$HANZOD_URL/healthz"; then echo "[ok]   hanzod already serving at $HANZOD_URL (left as is)"
  else
    local h="${HANZOD_BIN:-$(command -v hanzod || true)}"
    if [[ -n "$h" && -x "$h" ]]; then
      nohup "$h" >"$RUN/hanzod.log" 2>&1 </dev/null &
      echo $! >"$RUN/hanzod.pid"
      echo "[ok]   hanzod $HANZOD_URL"
    else
      echo "[skip] hanzod: not installed (npm i -g hanzo, or set HANZOD_BIN)"
    fi
  fi

  if up_url "$APP_URL/"; then echo "[ok]   web    already serving at $APP_URL (left as is)"
  elif [[ -n "${APP_DIR:-}" && -f "$APP_DIR/package.json" ]]; then
    PORT="${APP_PORT:-3000}" HANZO_API_URL="$CLOUD_URL" nohup pnpm --dir "$APP_DIR" run dev >"$RUN/web.log" 2>&1 </dev/null &
    echo $! >"$RUN/web.pid"
    echo "[ok]   web    $APP_URL"
  else
    echo "[skip] web: set APP_DIR to a checkout of the web app to run it"
  fi
  echo "Sign in and API: $CLOUD_URL   Data: $DATA   Logs: $RUN"
}

cmd_down() {
  shopt -s nullglob
  for f in "$RUN"/*.pid; do
    n="$(basename "$f" .pid)"; pid="$(cat "$f")"
    if kill -0 "$pid" 2>/dev/null; then
      kill "$pid" 2>/dev/null || true
      for _ in 1 2 3 4 5 6 7 8 9 10; do kill -0 "$pid" 2>/dev/null || break; sleep 1; done
      kill -0 "$pid" 2>/dev/null && kill -9 "$pid" 2>/dev/null || true
      echo "[stop] $n"
    fi
    rm -f "$f"
  done
}

# Memory of a process and its children (the apps run as child processes).
tree_mb() {
  ps -axo pid=,ppid=,rss= | awk -v root="$1" '{p[$1]=$2; r[$1]=$3} END {
    for (i in p) { j=i; while (j!=""&&j!=0) { if (j==root) { t+=r[i]; break } j=p[j] } } printf "%.0f MB with apps", t/1024 }'
}

cmd_status() {
  local mem
  for n in cloud hanzod web; do
    if alive "$n"; then
      mem="$(tree_mb "$(cat "$RUN/$n.pid")")"
      echo "[up]   $n (pid $(cat "$RUN/$n.pid"), $mem)"
    fi
  done
  up_url "$CLOUD_URL/healthz" && echo "[ok]   cloud  $CLOUD_URL/healthz" || echo "[off]  cloud  $CLOUD_URL/healthz"
  up_url "$CLOUD_URL/readyz"  && echo "[ok]   ready  $CLOUD_URL/readyz"  || echo "[off]  ready  $CLOUD_URL/readyz"
  up_url "$HANZOD_URL/healthz" && echo "[ok]   hanzod $HANZOD_URL/healthz" || echo "[off]  hanzod $HANZOD_URL/healthz"
  up_url "$APP_URL/" && echo "[ok]   web    $APP_URL/" || echo "[off]  web    $APP_URL/"
}

cmd_e2e() {
  STARTED=0
  if ! up_url "$CLOUD_URL/readyz"; then cmd_up; STARTED=1; fi
  # Stop only what this run started; KEEP=1 leaves it up.
  trap '[[ $STARTED == 1 && -z "${KEEP:-}" ]] && cmd_down || true' EXIT
  cd "$ROOT/e2e"
  [[ -d node_modules ]] || { command -v pnpm >/dev/null && pnpm install --no-frozen-lockfile || npm install --no-audit --no-fund; }
  E2E_CLOUD_URL="$CLOUD_URL" E2E_HANZOD_URL="$HANZOD_URL" E2E_PUBLIC=0 \
    npm test --silent -- "$@"
}

case "${1:-}" in
  up) cmd_up ;; down) cmd_down ;; status) cmd_status ;; e2e) shift; cmd_e2e "$@" ;;
  *) echo "usage: scripts/local.sh up|down|status|e2e" >&2; exit 2 ;;
esac

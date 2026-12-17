#!/usr/bin/env bash
# One machine, whole stack. Usage: scripts/local.sh up|down|status|apps|e2e|build
#
# up builds hanzoai/cloud at the version pinned in releases.yaml: the host,
# and every app that version lists, as one multi-call binary (cloud's own
# `cmd/fleet`). Each app still runs as its own process, started on its first
# request and stopped when idle. It runs with its own IAM and SQLite data.
# APPS="iam ai" builds only those, from the same list.
# Nothing leaves this machine: the issuer and API URL are the local host, and no
# key is needed.
#
# Optional parts say what they need and are skipped otherwise:
#   hanzod  (local engine)  - found on PATH or HANZOD_BIN
#   web     (browser app)   - a checkout of the web app at APP_DIR
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
STATE="${HANZO_DIR:-$ROOT/.hanzo}"
MANAGED_SRC=1
if [[ -n "${HANZO_CLOUD_DIR:-}" ]]; then
  MANAGED_SRC=0
  SRC="$HANZO_CLOUD_DIR"
else
  SRC="$STATE/cloud"
fi
CLOUD_REPO="${CLOUD_REPO:-https://github.com/hanzoai/cloud}"
DATA="$STATE/data"
RUN="$STATE/run"
PORT="${PORT:-8080}"
APPS="${APPS:-}"
HANZOD_URL="http://127.0.0.1:${HANZOD_PORT:-3690}"
APP_URL="http://127.0.0.1:${APP_PORT:-3000}"
CLOUD_URL="http://127.0.0.1:$PORT"
BUILD_REV=""

# One number, a block of seven ports from it, so two stacks can run side by side.
ports() {
  export CLOUD_HEALTH_LISTEN=":$((PORT + 1))" CLOUD_ZAP_LISTEN="127.0.0.1:$((PORT + 2))" \
    CLOUD_TASKS_GATED_PORT="$((PORT + 3))" CLOUD_PUBSUB_PORT="$((PORT + 4))" \
    CLOUD_KAFKA_PORT="$((PORT + 5))" CLOUD_AMQP_PORT="$((PORT + 6))"
}

up_url() { curl --noproxy '*' -fsS --max-time 2 "$1" >/dev/null 2>&1; }
alive()  { [[ -f "$RUN/$1.pid" ]] && kill -0 "$(cat "$RUN/$1.pid")" 2>/dev/null; }
listening() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

pinned() {
  awk '
    /^  cloud:/ { in_cloud = 1; next }
    in_cloud && /^  [a-zA-Z0-9_-]+:/ { exit }
    in_cloud && /^    tag:/ {
      sub(/^    tag:[[:space:]]*/, "")
      gsub(/^["'\'']|["'\'']$/, "")
      print
      exit
    }
  ' "$ROOT/releases.yaml"
}

normalize_apps() {
  if [[ -n "$APPS" ]]; then
    APPS="${APPS//,/ }"
    APPS="$(echo "$APPS" | tr -s ' ' | sed 's/^ //; s/ $//')"
    [[ " $APPS " == *" ai "* ]] || APPS="$APPS ai"
  fi
}

git_tag_for() {
  local t="$1"
  if [[ "$t" == v* ]]; then echo "$t"; else echo "v$t"; fi
}

resolve_managed_src() {
  local tag="$1"
  local git_tag; git_tag="$(git_tag_for "$tag")"
  local freshly_cloned=0

  if [[ ! -d "$SRC/.git" ]]; then
    echo "[build] cloning $CLOUD_REPO ($git_tag)" >&2
    mkdir -p "$(dirname "$SRC")"
    git clone --quiet --no-checkout "$CLOUD_REPO" "$SRC"
    freshly_cloned=1
  fi

  if [[ "$freshly_cloned" == "0" && -n "$(git -C "$SRC" status --porcelain -- . ':!bin' 2>/dev/null)" ]]; then
    echo "[error] managed cloud checkout at $SRC is dirty; refusing to reset or stamp" >&2
    exit 1
  fi

  if ! git -C "$SRC" fetch --quiet --force origin "refs/tags/${git_tag}:refs/tags/${git_tag}" 2>/dev/null; then
    echo "[error] pinned tag ${git_tag} not found in $CLOUD_REPO" >&2
    exit 1
  fi

  local want_sha
  want_sha="$(git -C "$SRC" rev-parse --verify "${git_tag}^{commit}" 2>/dev/null || true)"
  if [[ -z "$want_sha" ]]; then
    echo "[error] failed to resolve ${git_tag} to a commit in $SRC" >&2
    exit 1
  fi

  local cur_sha
  cur_sha="$(git -C "$SRC" rev-parse --verify HEAD 2>/dev/null || true)"
  if [[ "$freshly_cloned" == "1" || "$cur_sha" != "$want_sha" ]]; then
    echo "[build] checking out $git_tag ($want_sha)" >&2
    git -C "$SRC" checkout --quiet --detach "$want_sha"
  fi

  local actual_sha
  actual_sha="$(git -C "$SRC" rev-parse --verify HEAD)"
  if [[ "$actual_sha" != "$want_sha" ]]; then
    echo "[error] checkout mismatch: HEAD is $actual_sha, expected $want_sha ($git_tag)" >&2
    exit 1
  fi

  echo "$actual_sha"
}

compute_desired_rev() {
  normalize_apps
  local apps_key="${APPS:-all}"
  if [[ -n "${CLOUD_BIN:-}" ]]; then
    echo "mode=binary bin=${CLOUD_BIN}"
    return
  fi
  if [[ "$MANAGED_SRC" == "0" ]]; then
    local sha="unknown" dirty=""
    if [[ -d "$SRC/.git" ]]; then
      sha="$(git -C "$SRC" rev-parse --verify HEAD 2>/dev/null || echo unknown)"
      [[ -n "$(git -C "$SRC" status --porcelain -- . ':!bin' 2>/dev/null)" ]] && dirty="+dirty"
    fi
    echo "mode=override dir=${SRC} sha=${sha}${dirty} apps=${apps_key}"
    return
  fi
  local tag; tag="$(pinned)"
  local git_tag; git_tag="$(git_tag_for "$tag")"
  local sha="unresolved"
  if [[ -d "$SRC/.git" ]]; then
    sha="$(git -C "$SRC" rev-parse --verify "${git_tag}^{commit}" 2>/dev/null || echo unresolved)"
  fi
  echo "mode=pinned tag=${tag} sha=${sha} apps=${apps_key}"
}

build() {
  command -v go >/dev/null || { echo "[error] Go is needed to build the stack (https://go.dev/dl)" >&2; exit 1; }
  normalize_apps
  local apps_key="${APPS:-all}"
  local stamp="$SRC/bin/.built"
  local want="" can_reuse=1

  if [[ "$MANAGED_SRC" == "1" ]]; then
    local tag; tag="$(pinned)"
    [[ -n "$tag" ]] || { echo "[error] cloud tag missing in $ROOT/releases.yaml" >&2; exit 1; }
    local actual_sha; actual_sha="$(resolve_managed_src "$tag")"
    want="mode=pinned tag=${tag} sha=${actual_sha} apps=${apps_key}"
  else
    [[ -d "$SRC" ]] || { echo "[error] HANZO_CLOUD_DIR does not exist: $SRC" >&2; exit 1; }
    local sha="unknown" dirty=""
    if [[ -d "$SRC/.git" ]]; then
      sha="$(git -C "$SRC" rev-parse --verify HEAD 2>/dev/null || echo unknown)"
      if [[ -n "$(git -C "$SRC" status --porcelain -- . ':!bin' 2>/dev/null)" ]]; then
        dirty="+dirty"
        can_reuse=0
      fi
    fi
    want="mode=override dir=${SRC} sha=${sha}${dirty} apps=${apps_key}"
  fi

  BUILD_REV="$want"
  if [[ "$can_reuse" == "1" && -x "$SRC/bin/cloud" && -x "$SRC/bin/apps" && "$(cat "$stamp" 2>/dev/null)" == "$want" ]]; then
    return
  fi

  echo "[build] host and ${apps_key} (one binary, ${BUILD_JOBS:-2} jobs) [$want]"
  ( cd "$SRC"
    mkdir -p bin
    export CGO_ENABLED=0 GOFLAGS="-p=${BUILD_JOBS:-2}"
    tags="sqlite_fts5 sqlite_math_functions"
    go build -trimpath -tags "$tags" -ldflags "-s -w" -o bin/cloud ./cmd/cloud
    # An app whose source needs a private module cannot be built from outside; name it and go on.
    skip="$(go list -e -tags "$tags" -f '{{.ImportPath}} {{if or .Error .DepsErrors}}BAD{{end}}' ./plugin/... 2>/dev/null |
      awk '/BAD/ {sub(".*/plugin/", "", $1); printf "%s ", $1}')"
    sel=(-group all -exclude "$skip"); [[ -n "$APPS" ]] && sel=(-apps "$APPS")
    [[ -z "$skip" ]] || echo "[skip] private source, not built: $skip"
    echo "$skip" >bin/.skipped
    find bin -type l -delete   # links from an earlier, different choice
    go run ./cmd/fleet "${sel[@]}" -tags "$tags" -ldflags "-s -w" -o bin/apps -links bin
  )
  printf '%s\n' "$want" >"$stamp"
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
  if alive cloud; then
    local pid; pid="$(cat "$RUN/cloud.pid")"
    local running_rev; running_rev="$(cat "$RUN/cloud.rev" 2>/dev/null || true)"
    local want_rev; want_rev="$(compute_desired_rev)"
    if [[ -n "$running_rev" && "$running_rev" != "$want_rev" ]]; then
      echo "[warn] cloud already running (pid $pid) from a different revision; not restarting automatically"
      echo "       running: $running_rev"
      echo "       wanted:  $want_rev"
      echo "       run 'make down && make up' to switch revisions"
    else
      echo "[ok]   cloud already running (pid $pid)"
    fi
  else
    for p in $(seq "$PORT" $((PORT + 6))); do
      listening "$p" && { echo "[error] port $p is busy; pick another block: PORT=<n> make up" >&2; exit 1; }
    done
    local bin="${CLOUD_BIN:-}"
    if [[ -z "$bin" ]]; then
      build
      bin="$SRC/bin/cloud"
    else
      BUILD_REV="mode=binary bin=${bin}"
    fi
    # A key for the local encrypted store, made once and kept beside the data.
    [[ -f "$DATA/.key" ]] || (umask 077; openssl rand -base64 32 >"$DATA/.key")
    # The object store admin identity, made once like the key above. Local only.
    [[ -f "$DATA/.secrets" ]] || (umask 077; printf 'S3_ADMIN_ACCESS_KEY=local%s\nS3_ADMIN_SECRET_KEY=%s\n' \
      "$(openssl rand -hex 6)" "$(openssl rand -hex 24)" >"$DATA/.secrets")
    set -a; . "$DATA/.secrets"; set +a
    export CLOUD_KMS_MASTER_KEY_REF="$(cat "$DATA/.key")" CLOUD_DATA_DIR="$DATA" CLOUD_PLACEMENT=private
    export IAM_DEV_BOOTSTRAP=1 IAM_DEV_HOST_RELATIVE=1
    export CLOUD_IAM_ISSUER="${CLOUD_IAM_ISSUER:-$CLOUD_URL}" IAM_ENDPOINT="$CLOUD_URL" CLOUD_API_URL="${CLOUD_API_URL:-$CLOUD_URL}"
    export CLOUD_JWKS_URL="$CLOUD_URL/v1/iam/.well-known/jwks"
    nohup "$bin" --listen "127.0.0.1:$PORT" --data-dir "$DATA" --domain "127.0.0.1:$PORT" \
      --iam-issuer "$CLOUD_IAM_ISSUER" >"$RUN/cloud.log" 2>&1 </dev/null &
    echo $! >"$RUN/cloud.pid"
    printf '%s\n' "$BUILD_REV" >"$RUN/cloud.rev"
    wait_ready
    echo "[ok]   cloud  $CLOUD_URL ($BUILD_REV)"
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
    rm -f "$f" "$RUN/$n.rev"
  done
}

# Memory of a process and its children (each app is a child process). Shared
# pages are counted once: Pss on Linux, the physical footprint on macOS.
tree_mb() {
  local pid total=0 kb
  for pid in $1 $(ps -axo pid=,ppid= | awk -v r="$1" '$2==r {print $1}'); do
    if [[ -r /proc/$pid/smaps_rollup ]]; then
      kb="$(awk '/^Pss:/ {print $2}' "/proc/$pid/smaps_rollup")"
    else
      kb="$(footprint -p "$pid" 2>/dev/null | awk '/phys_footprint:/ {v=$2; if ($3=="GB") v*=1048576; else if ($3=="MB") v*=1024; print int(v); exit}')"
    fi
    total=$((total + ${kb:-0}))
  done
  echo "$((total / 1024)) MB with apps"
}

cmd_status() {
  local mem
  for n in cloud hanzod web; do
    if alive "$n"; then
      mem="$(tree_mb "$(cat "$RUN/$n.pid")")"
      echo "[up]   $n (pid $(cat "$RUN/$n.pid"), $mem)"
      if [[ "$n" == "cloud" && -f "$RUN/cloud.rev" ]]; then
        echo "       rev: $(cat "$RUN/cloud.rev")"
      fi
    fi
  done
  up_url "$CLOUD_URL/healthz" && echo "[ok]   cloud  $CLOUD_URL/healthz" || echo "[off]  cloud  $CLOUD_URL/healthz"
  up_url "$CLOUD_URL/readyz"  && echo "[ok]   ready  $CLOUD_URL/readyz"  || echo "[off]  ready  $CLOUD_URL/readyz"
  up_url "$HANZOD_URL/healthz" && echo "[ok]   hanzod $HANZOD_URL/healthz" || echo "[off]  hanzod $HANZOD_URL/healthz"
  up_url "$APP_URL/" && echo "[ok]   web    $APP_URL/" || echo "[off]  web    $APP_URL/"
}

cmd_apps() {
  up_url "$CLOUD_URL/readyz" || { echo "[error] stack is not up: make up" >&2; exit 1; }
  local skipped; skipped="$(cat "$SRC/bin/.skipped" 2>/dev/null || true)"
  ( cd "$ROOT" && go run ./cmd/universe apps "$CLOUD_URL" "$SRC/manifest/apps.go" $skipped )
  local rc=$?
  alive cloud && echo "memory now: $(tree_mb "$(cat "$RUN/cloud.pid")"), $(ps -axo ppid= | awk -v r="$(cat "$RUN/cloud.pid")" '$1==r' | wc -l | tr -d ' ') app processes"
  return $rc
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
  up) cmd_up ;;
  down) cmd_down ;;
  status) cmd_status ;;
  apps) cmd_apps ;;
  build) build ;;
  e2e) shift; cmd_e2e "$@" ;;
  *) echo "usage: scripts/local.sh up|down|status|apps|build|e2e" >&2; exit 2 ;;
esac

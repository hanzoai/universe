#!/usr/bin/env bash
# The stack on one machine, run through the Makefile (`make help`): cloud at the
# pin in releases.yaml, as devnet or testnet, with its own IAM and SQLite data.
# Also accepts optional UI E2E bundles via CONSOLE_OUT_DIR, CONSOLE_CRM_OUT_DIR, CONSOLE_URL.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"

# The real path of a file or folder, which need not exist yet.
canonical() {
  local path="$1"
  [[ "$path" == /* ]] || path="$PWD/$path"
  if [[ -d "$path" ]]; then (cd "$path" && pwd -P); return; fi
  [[ "$path" != / ]] || { echo /; return; }
  local parent; parent="$(canonical "$(dirname "$path")")"
  case "$(basename "$path")" in
    .) echo "$parent" ;;
    ..) dirname "$parent" ;;
    *) echo "${parent%/}/$(basename "$path")" ;;
  esac
}

STATE="$(canonical "${HANZO_DIR:-$ROOT/.hanzo}")"
DATA="$STATE/data"
RUN="$STATE/run"
MARK="$STATE/.universe"
# A managed checkout keeps the name given, so that a link there is seen.
if [[ -n "${HANZO_CLOUD_DIR:-}" ]]; then MANAGED=0 SRC="$(canonical "$HANZO_CLOUD_DIR")"
else MANAGED=1 SRC="$STATE/cloud"; fi
CLOUD_REPO="${CLOUD_REPO:-https://github.com/hanzoai/cloud}"
CLOUD_BIN="${CLOUD_BIN:+$(canonical "$CLOUD_BIN")}"
NETWORK="${NETWORK:-devnet}"
PORT="${PORT:-8080}"
CLOUD_URL="http://127.0.0.1:$PORT"
APP_URL="http://127.0.0.1:${APP_PORT:-3000}"
HANZOD_URL="http://127.0.0.1:${HANZOD_PORT:-3690}"
CONSOLE_URL="${E2E_CONSOLE_URL:-${CONSOLE_URL:-}}"
CONSOLE_OUT_DIR="${E2E_CONSOLE_OUT_DIR:-${CONSOLE_OUT_DIR:-}}"
CONSOLE_CRM_OUT_DIR="${E2E_CONSOLE_CRM_OUT_DIR:-${CONSOLE_CRM_OUT_DIR:-}}"

# Kafka and AMQP take no real login and cloud opens their ports on every
# interface (cmd/cloud/host/wire.go), so their apps are not built.
OFF="kafka amqp"
APPS="${APPS:-}"
if [[ -n "$APPS" ]]; then
  wanted=""
  for app in ${APPS//,/ } ai; do
    [[ " $OFF $wanted " == *" $app "* ]] || wanted="${wanted:+$wanted }$app"
  done
  APPS="$wanted"
fi

# --- state folder -----------------------------------------------------------

# Never / or home; outside the repository only when HANZO_DIR names the real path.
guard_state() {
  [[ "$MANAGED" == 0 || ! -L "$SRC" ]] ||
    { echo "[error] $SRC is a link, and this stack resets and cleans it: remove it or use HANZO_CLOUD_DIR" >&2; exit 1; }
  [[ "$STATE" != / && "$STATE" != "$(canonical "$HOME")" ]] ||
    { echo "[error] $STATE cannot be the state folder: point HANZO_DIR at a folder of its own" >&2; exit 1; }
  [[ "$STATE" == "$ROOT"/* || "${HANZO_DIR:-}" == "$STATE" ]] ||
    { echo "[error] the state folder is $STATE, outside the repository; to use it: HANZO_DIR=$STATE" >&2; exit 1; }
}

# Marks a new or empty folder, and the default one, as this stack's.
claim_state() {
  guard_state
  [[ ! -f "$MARK" ]] || return 0
  [[ "$STATE" == "$ROOT/.hanzo" || -z "$(ls -A "$STATE" 2>/dev/null)" ]] ||
    { echo "[error] $STATE is not empty and not this stack's; if it is, run: touch $MARK" >&2; exit 1; }
  mkdir -p "$STATE"
  : >"$MARK"
}

# --- private modules --------------------------------------------------------

# What the pinned cloud builds from that is not public.
PRIVATE_REPOS="luxfi/consensus luxfi/corona luxfi/crypto luxfi/dkg luxfi/kms luxfi/lattice
  luxfi/magnetar luxfi/math luxfi/mlwe luxfi/pulsar luxfi/threshold
  zap-proto/mcp zap-proto/md zap-proto/zap2pb"
FORGE="${FORGE:-https://git.hanzo.ai}"
FORGE="${FORGE%/}"
# A CI job's token is kept out of the environment of everything but the downloads.
TOKEN="${CLOUD_MODULE_TOKEN:-}"
unset CLOUD_MODULE_TOKEN

git_setting() {
  local n="${GIT_CONFIG_COUNT:-0}"
  export "GIT_CONFIG_KEY_$n=$1" "GIT_CONFIG_VALUE_$n=$2" GIT_CONFIG_COUNT=$((n + 1))
}

# Forge access for this process only. The empty helper drops every earlier one,
# so no other is handed (or stores) the token.
module_access() {
  local repo private="" helper='!hanzo auth git-credential'
  if [[ -n "${GITHUB_ACTIONS:-}" ]]; then
    # A job uses the token it was given or nothing: never a sign-in on its host.
    [[ ! -e "$HOME/.netrc" ]] ||
      { echo "[error] CI must have no ~/.netrc: the host's sign-in is never used" >&2; exit 1; }
    export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
    helper=''
    # shellcheck disable=SC2016 # git expands these when it runs the helper
    [[ -z "$TOKEN" ]] || helper='!f() { [ "$1" != get ] || printf "username=x-access-token\npassword=%s\n" "$CLOUD_MODULE_TOKEN"; }; f'
  fi
  git_setting "credential.$FORGE.helper" ''
  git_setting "credential.$FORGE.helper" "$helper"
  for repo in $PRIVATE_REPOS; do
    git_setting "url.$FORGE/$repo.insteadOf" "https://github.com/$repo"
    private="${private:+$private,}github.com/$repo"
  done
  export GOPRIVATE="$private${GOPRIVATE:+,$GOPRIVATE}"
}

# whoami asks the identity service, so only these words mean signed out.
check_sign_in() {
  local out
  [[ -z "${GITHUB_ACTIONS:-}" ]] || return 0
  out="$(hanzo auth whoami 2>&1)" && return 0
  if [[ "$out" =~ not\ signed\ in|signed\ out|userinfo\ failed\ \(401|session\ has\ ended ]]; then
    echo "[sign-in] not signed in: run 'hanzo auth login', then 'make setup'"
  else
    echo "[sign-in] could not check your sign-in: the identity service is not answering; this is not your sign-in; retry later"
  fi
  return 1
}

# git hides the body of a refusal, where the forge says it cannot check a
# sign-in. True unless the forge answers properly. The token goes on stdin.
forge_unwell() {
  local cred out
  cred="$(printf 'url=%s/%s\n\n' "$FORGE" "$1" |
    CLOUD_MODULE_TOKEN="$TOKEN" GIT_TERMINAL_PROMPT=0 GIT_ASKPASS='' SSH_ASKPASS='' git credential fill 2>/dev/null)" || cred=""
  out="$(printf 'user = "%s:%s"\n' "$(sed -n 's/^username=//p' <<<"$cred")" "$(sed -n 's/^password=//p' <<<"$cred")" |
    curl -q -sS -m 20 -w '\n%{http_code}' -K - "$FORGE/$1/info/refs?service=git-upload-pack" 2>&1)" || return 0
  [[ "$out" == *"IAM token: unavailable"* || "${out##*$'\n'}" == 5?? ]]
}

# forge_try <repo> <command...>: 0 done, 1 refused, 2 no answer after 5 retries.
forge_try() {
  local repo="$1" err try=0
  local down='IAM token: unavailable|returned error: 5[0-9][0-9]|[Tt]imed out|Connection reset'
  local denied='returned error: (401|403|404)|Authentication failed|could not read Username|[Rr]epository .*not found'
  shift
  until err="$(CLOUD_MODULE_TOKEN="$TOKEN" LC_ALL=C GIT_TERMINAL_PROMPT=0 GIT_ASKPASS='' SSH_ASKPASS='' "$@" 2>&1 >/dev/null)"; do
    if [[ ! "$err" =~ $down && "$err" =~ $denied ]] && ! forge_unwell "$repo"; then return 1; fi
    if ((++try > 5)); then
      echo "[forge] the forge at $FORGE is not answering; this is not your sign-in; retry later" >&2
      echo "        git said: ${err//$'\n'/; }" >&2
      return 2
    fi
    echo "[wait] no answer from the forge for $repo; retry $try of 5 in 15 s" >&2
    sleep 15
  done
}

cmd_access() {
  check_sign_in || return 1
  module_access
  local repo rc total=0 refused=0
  for repo in $PRIVATE_REPOS; do
    total=$((total + 1)) rc=0
    forge_try "$repo" git -c http.lowSpeedLimit=1 -c http.lowSpeedTime=20 ls-remote "https://github.com/$repo" HEAD || rc=$?
    case $rc in
      0) ;;
      1) echo "[refused] github.com/$repo: signed in, but $FORGE refused to let you read it"; refused=1 ;;
      *) return 1 ;;
    esac
  done
  ((!refused)) ||
    { echo "          ask for read access to each one named, or 'hanzo auth login' again if your sign-in expired"; return 1; }
  echo "[ok] read access to all $total private modules"
}

# Downloads the private modules go.mod names; prints the repositories refused.
fetch_private() {
  local repo modules rc
  for repo in $PRIVATE_REPOS; do
    modules="$(awk -v p="github.com/$repo" '/=>/ { next } { m = $1 == "require" ? $2 : $1 }
      m == p || index(m, p "/") == 1 { print m }' go.mod | sort -u)"
    [[ -n "$modules" ]] || continue
    rc=0
    # shellcheck disable=SC2086 # a list of module paths
    forge_try "$repo" go mod download $modules || rc=$?
    case $rc in
      0) ;;
      1) echo "github.com/$repo" ;;
      *) return 1 ;;
    esac
  done
}

# The source and private modules make e2e builds from. In CI this is the one
# step given the token; nothing it fetches is run.
cmd_modules() {
  [[ "$STATE" == "$ROOT/.e2e" ]] ||
    CLOUD_MODULE_TOKEN="$TOKEN" HANZO_DIR="$ROOT/.e2e" exec "$ROOT/scripts/local.sh" modules
  [[ -z "${GITHUB_ACTIONS:-}" || -n "$TOKEN" ]] ||
    { echo "[error] CI needs CLOUD_MODULE_TOKEN to fetch the private modules" >&2; exit 1; }
  claim_state
  ((!MANAGED)) || checkout_pin
  (
    cd "$SRC"
    module_access
    refused="$(fetch_private)"
    [[ -z "$refused" ]] || { echo "[error] $FORGE refused: ${refused//$'\n'/ }" >&2; exit 1; }
  )
}

# --- build ------------------------------------------------------------------

pin() { go run -C "$ROOT" ./cmd/universe pin "$@" cloud; }
dirty() { [[ -n "$(git -C "$SRC" status --porcelain -- . ':!bin' 2>/dev/null)" ]]; }

# What `up` should be running, as recorded in bin/.built and run/cloud.rev.
revision() {
  if [[ -n "$CLOUD_BIN" ]]; then echo "mode=binary bin=$CLOUD_BIN"; return; fi
  local from
  if ((MANAGED)); then from="mode=pinned tag=$(pin) sha=$(pin --commit)"
  else
    from="mode=override dir=$SRC sha=$(git -C "$SRC" rev-parse HEAD 2>/dev/null || echo unknown)"
    ! dirty || from+="+dirty"
  fi
  echo "$from apps=${APPS:-all} without=${OFF// /,}"
}

warn_missing() {
  [[ "$1" != *" missing="* ]] || echo "[warn] apps not built, no access to their private modules: ${1##* missing=}"
}

# Puts the managed checkout on the pinned commit, offline when it is already here.
checkout_pin() {
  local tag commit
  tag="$(pin)" commit="$(pin --commit)"
  tag="v${tag#v}"
  if [[ ! -d "$SRC/.git" ]]; then
    echo "[build] cloning $CLOUD_REPO ($tag)"
    git clone --quiet --no-checkout "$CLOUD_REPO" "$SRC"
  elif dirty; then
    echo "[error] managed cloud checkout at $SRC is dirty; refusing to reset or stamp" >&2; exit 1
  fi
  if [[ "$(git -C "$SRC" rev-parse --verify --quiet "refs/tags/$tag^{commit}")" != "$commit" ]]; then
    git -C "$SRC" fetch --quiet --force origin "refs/tags/$tag:refs/tags/$tag" 2>/dev/null ||
      { echo "[error] could not fetch tag $tag from $CLOUD_REPO, and it is not here already" >&2; exit 1; }
    [[ "$(git -C "$SRC" rev-parse "refs/tags/$tag^{commit}")" == "$commit" ]] ||
      { echo "[error] tag $tag moved away from the pinned $commit: refusing to build" >&2; exit 1; }
  fi
  git -C "$SRC" checkout --quiet --detach "$commit"
}

build() {
  claim_state
  if ((MANAGED)); then checkout_pin
  else [[ -d "$SRC" ]] || { echo "[error] HANZO_CLOUD_DIR does not exist: $SRC" >&2; exit 1; }; fi
  local want; want="$(revision)"
  if [[ "$want" != *+dirty* && -x "$SRC/bin/cloud" && -x "$SRC/bin/apps" && "$(cat "$SRC/bin/.built" 2>/dev/null)" == "$want" ]]; then
    return
  fi
  echo "[build] [$want]"
  (
    cd "$SRC"
    module_access
    mkdir -p bin
    export CGO_ENABLED=0 GOFLAGS="-p=${BUILD_JOBS:-2}"
    tags="sqlite_fts5 sqlite_math_functions"
    # Fetched first, so that a forge failure says so for the host's modules too.
    refused="$(fetch_private)"
    go build -trimpath -tags "$tags" -ldflags "-s -w" -o bin/cloud ./cmd/cloud ||
      { [[ -z "$refused" ]] || echo "[refused] $FORGE refused these, and the host may need them: ${refused//$'\n'/ }" >&2; exit 1; }
    # Only an app that needs a refused module is left out; any other error fails.
    listed="$(go list -e -tags "$tags" -f '{{if or .Error .DepsErrors}}{{.ImportPath}}{{with .Error}} {{printf "%q" .Err}}{{end}}{{range .DepsErrors}} {{printf "%q" .Err}}{{end}}{{end}}' ./plugin/...)"
    skip=""
    while read -r pkg why; do
      [[ -n "$pkg" ]] || continue
      private=""
      for module in $refused; do [[ "$why" != *"$module"* ]] || private=1; done
      [[ -n "$private" ]] || { echo "[error] $pkg does not load: $why" >&2; exit 1; }
      skip="${skip:+$skip }${pkg##*/plugin/}"
    done <<<"$listed"
    fleet=(-group all -exclude "$skip $OFF")
    [[ -z "$APPS" ]] || fleet=(-apps "$APPS")
    echo "$skip $OFF" >bin/.skipped
    find bin -type l -delete
    go run ./cmd/fleet "${fleet[@]}" -tags "$tags" -ldflags "-s -w" -o bin/apps -links bin
    # A partial build names what is missing, and its stamp never matches again.
    [[ -z "$skip" ]] || want="${want/ apps=/ apps=partial requested=} missing=${skip// /,}"
    echo "$want" >bin/.built
  )
  warn_missing "$(cat "$SRC/bin/.built")"
}

# --- processes --------------------------------------------------------------

up_url() { curl -q --noproxy '*' -fsS --max-time 2 "$1" >/dev/null 2>&1; }
cwd_of() {
  if [[ -e "/proc/$1/cwd" ]]; then readlink "/proc/$1/cwd"
  else lsof -a -p "$1" -d cwd -Fn 2>/dev/null | sed -n 's/^n//p'; fi
}
cmd_of() {
  if [[ -r "/proc/$1/cmdline" ]]; then tr '\0' ' ' <"/proc/$1/cmdline"
  else ps -ww -o command= -p "$1"; fi
}

# When a process started: a number reused by another has another start time.
started_of() {
  if [[ -r "/proc/$1/stat" ]]; then awk '{ sub(/.*\) /, ""); print $20 }' "/proc/$1/stat"
  else LC_ALL=C TZ=UTC0 ps -o lstart= -p "$1" 2>/dev/null | awk '{ $1 = $1; print }'; fi
}

# False when the recorded leader's number now names a process started at another
# time. True when nothing has that number: a dead host's group keeps it.
same_leader() {
  local now recorded
  recorded="$(cat "$RUN/$1.start" 2>/dev/null)" || return 0
  now="$(started_of "$2" 2>/dev/null)" || true
  [[ -z "$now" || "$now" == "$recorded" ]]
}

# A pid file outlives a reboot: the command line and folder must be ours too.
# $ROOT is where an earlier version of this script started processes.
alive() {
  local pid cmd dir data
  pid="$(cat "$RUN/$1.pid" 2>/dev/null)" && [[ "$pid" =~ ^[0-9]+$ ]] && same_leader "$1" "$pid" || return 1
  cmd="$(cmd_of "$pid" 2>/dev/null)" && dir="$(cwd_of "$pid")" && [[ -n "$dir" ]] || return 1
  case "$1" in
    cloud)
      [[ "$cmd" == *" --data-dir "*" --domain "* && ("$dir" == "$(canonical "$DATA")" || "$dir" == "$ROOT") ]] || return 1
      data="${cmd#* --data-dir }"
      [[ "$(cd "$dir" && canonical "${data%% --domain *}")" == "$(canonical "$DATA")" ]] ;;
    web) [[ "$cmd" == *"run dev"* && ("$dir" == "$(cat "$RUN/web.dir" 2>/dev/null)" || "$dir" == "$ROOT") ]] ;;
    hanzod) [[ "${cmd%% *}" == *hanzod && "$dir" == "$ROOT" ]] ;;
    *) return 1 ;;
  esac
}

# The processes still in the group launch made for <name> and running from its
# folder. App processes stay in the host's group and folder, and outlive a host
# that is killed.
members() {
  local leader folder pid
  leader="$(cat "$RUN/$1.pid" 2>/dev/null)" && [[ "$leader" =~ ^[0-9]+$ ]] && same_leader "$1" "$leader" || return 0
  if [[ "$1" == web ]]; then folder="$(cat "$RUN/web.dir" 2>/dev/null)"; else folder="$(canonical "$DATA")"; fi
  for pid in $(ps -axo pid=,pgid= | awk -v g="$leader" '$2 == g { print $1 }'); do
    [[ "$(cwd_of "$pid")" != "$folder" ]] || echo "$pid"
  done
}

# The process and everything started under it.
tree_of() {
  ps -axo pid=,ppid= | awk -v root="$1" '{ parent[$1] = $2 }
    END { for (p in parent) for (q = p; q in parent && q > 1; q = parent[q]) if (q == root) { print p; break } }'
}

# Of "pid start" lines, those that still live: same number, same start time. A
# line with no start time names nothing.
living() {
  local pid since
  while read -r pid since; do
    [[ -z "$since" || "$(started_of "$pid" 2>/dev/null)" != "$since" ]] || echo "$pid"
  done
}
recorded() { living 2>/dev/null <"$RUN/$1.children" || true; }

# Everything of <name> that is still running: its group, what a live host started,
# and what was recorded, whatever folder it runs from.
running() {
  local pids; pids="$(members "$1"; recorded "$1")"
  ! alive "$1" || pids="$(printf '%s\n' "$pids"; tree_of "$(cat "$RUN/$1.pid")")"
  echo "$pids" | awk 'NF && !seen[$0]++'
}

# A process that exits while it is being read is left out.
record() {
  local pid since
  for pid in $(running "$1"); do
    since="$(started_of "$pid")" || continue
    if [[ -n "$since" ]] && kill -0 "$pid" 2>/dev/null; then echo "$pid $since"; fi
  done >"$RUN/$1.children.new"
  mv -f "$RUN/$1.children.new" "$RUN/$1.children"
}

# launch <name> <folder> <command...>: starts the command with only PASS, what
# PASS_ENV names, and SET. The values travel in a private file, never in argv,
# and nothing starts unless it was read and names the network.
PASS="PATH TMPDIR LANG LC_ALL LC_CTYPE TZ TERM USER LOGNAME SSL_CERT_FILE SSL_CERT_DIR"
ENV_FILE=""
launch() {
  local name="$1" dir="$2" key pair
  shift 2
  (umask 077; : >"$ENV_FILE")
  for key in $PASS ${PASS_ENV:-}; do
    [[ -z "${!key+x}" ]] || printf 'export %q\n' "$key=${!key}" >>"$ENV_FILE"
  done
  for pair in "${SET[@]}"; do printf 'export %q\n' "$pair" >>"$ENV_FILE"; done
  [[ ! -f "$RUN/$name.log.1" ]] || mv -f "$RUN/$name.log.1" "$RUN/$name.log.2"
  [[ ! -f "$RUN/$name.log" ]] || mv -f "$RUN/$name.log" "$RUN/$name.log.1"
  (
    cd "$dir"
    set -m # a process group of its own, whose id is the pid recorded below
    env -i /bin/bash --noprofile --norc -c '. "$0" && rm -f "$0" && [[ "${CLOUD_NETWORK:-}" == "$1" ]] &&
      shift && exec nohup "$@"
      echo "[error] not started: its environment was not read" >&2
      exit 1' "$ENV_FILE" "$NETWORK" "$@" >"$RUN/$name.log" 2>&1 </dev/null &
    echo $! >"$RUN/$name.pid"
    started_of $! >"$RUN/$name.start"
  )
  for _ in $(seq 1 300); do [[ -f "$ENV_FILE" ]] || return 0; sleep 0.1; done
  rm -f "$ENV_FILE"
}

# PASS_ENV takes names. A value is never echoed back.
check_pass_env() {
  local names name
  read -r -d '' -a names <<<"${PASS_ENV:-}" || true
  for name in ${names[@]+"${names[@]}"}; do
    [[ "$name" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] ||
      { echo "[error] PASS_ENV takes variable names; not one: ${name%%=*}" >&2; exit 2; }
  done
}

SUITE=0 STARTED=0 LOCK=""
release_lock() { [[ -z "$LOCK" ]] || rm -f "$LOCK"; LOCK=""; }
on_exit() {
  [[ -z "$ENV_FILE" ]] || rm -f "$ENV_FILE"
  release_lock
  # The suite stops a stack it started itself (KEEP=1 leaves it up).
  if [[ $SUITE == 1 && $STARTED == 1 && -z "${KEEP:-}" ]]; then cmd_down || true; fi
}

# True when the pid is still this checkout's local.sh, started when the lock says.
holds_lock() {
  local cmd
  [[ "$1" =~ ^[0-9]+$ && "$(started_of "$1" 2>/dev/null)" == "$2" ]] && cmd="$(cmd_of "$1" 2>/dev/null)" || return 1
  [[ "$cmd" == *"$ROOT/scripts/local.sh"* || ( "$cmd" == *scripts/local.sh* && "$(cwd_of "$1")" == "$ROOT" ) ]]
}

# One `up` at a time on a data folder. The lock names its owner.
take_lock() {
  local mine owner since
  mine="$$ $(started_of $$)"
  if ! (set -C; echo "$mine" >"$DATA/.lock") 2>/dev/null; then
    read -r owner since <"$DATA/.lock" || true
    ! holds_lock "$owner" "$since" ||
      { echo "[error] another 'make up' (pid $owner) holds $DATA" >&2; exit 1; }
    echo "$mine" >"$DATA/.lock"
  fi
  LOCK="$DATA/.lock"
}

listening() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }

# --- verbs ------------------------------------------------------------------

start_cloud() {
  local port bin="$CLOUD_BIN" rev line
  for port in $(seq "$PORT" $((PORT + 6))); do
    ! listening "$port" ||
      { echo "[error] port $port is busy; a second stack needs its own HANZO_DIR=<folder> and PORT=<n>" >&2; exit 1; }
  done
  if [[ -z "$bin" ]]; then build; bin="$SRC/bin/cloud" rev="$(cat "$SRC/bin/.built")"
  else rev="$(revision)"; fi
  # The key of the local encrypted store and the object store's admin identity.
  [[ -f "$DATA/.key" ]] || (umask 077; openssl rand -base64 32 >"$DATA/.key")
  [[ -f "$DATA/.secrets" ]] || (umask 077; printf 'S3_ADMIN_ACCESS_KEY=local%s\nS3_ADMIN_SECRET_KEY=%s\n' \
    "$(openssl rand -hex 6)" "$(openssl rand -hex 24)" >"$DATA/.secrets")
  mkdir -p "$STATE/home"
  # Everything this script sets for cloud. Off mainnet every app needs the two
  # sandbox settings (sdk/network/sandbox_money.go); an empty kubeconfig leaves
  # no cluster to deploy to; a private HOME and no git config hide your sign-ins.
  SET=(
    "CLOUD_NETWORK=$NETWORK" SQUARE_ENVIRONMENT=sandbox PAYPAL_ENVIRONMENT=sandbox KUBECONFIG=/dev/null
    "HOME=$STATE/home" GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0
    "CLOUD_DATA_DIR=$DATA" CLOUD_PLACEMENT=private "CLOUD_KMS_MASTER_KEY_REF=$(cat "$DATA/.key")"
    "CLOUD_HEALTH_LISTEN=127.0.0.1:$((PORT + 1))" "CLOUD_ZAP_LISTEN=127.0.0.1:$((PORT + 2))"
    "CLOUD_TASKS_GATED_PORT=$((PORT + 3))" CLOUD_PUBSUB_HOST=127.0.0.1 "CLOUD_PUBSUB_PORT=$((PORT + 4))"
    "CLOUD_KAFKA_PORT=$((PORT + 5))" "CLOUD_AMQP_PORT=$((PORT + 6))" O11Y_PROBES=false
    "CLOUD_IAM_ISSUER=$CLOUD_URL" "IAM_ENDPOINT=$CLOUD_URL" "CLOUD_API_URL=$CLOUD_URL"
    "CLOUD_JWKS_URL=$CLOUD_URL/v1/iam/.well-known/jwks" IAM_DEV_BOOTSTRAP=1 IAM_DEV_HOST_RELATIVE=1
  )
  while IFS= read -r line; do SET+=("$line"); done <"$DATA/.secrets"
  STARTED=1
  launch cloud "$DATA" "$bin" --listen "127.0.0.1:$PORT" --data-dir "$DATA" \
    --domain "127.0.0.1:$PORT" --iam-issuer "$CLOUD_URL"
  echo "$rev" >"$RUN/cloud.rev"
  echo "$NETWORK" >"$RUN/cloud.net"
  for _ in $(seq 1 "${TIMEOUT:-60}"); do
    up_url "$CLOUD_URL/readyz" && { echo "[ok]   cloud  $CLOUD_URL $NETWORK ($rev)"; return; }
    alive cloud || break
    sleep 1
  done
  echo "[error] cloud is not ready; see $RUN/cloud.log" >&2
  tail -n 20 "$RUN/cloud.log" >&2
  return 1
}

check_running() {
  local pid net running want seen
  pid="$(cat "$RUN/cloud.pid")"
  # No recorded network means a stack from before networks were: mainnet.
  net="$(cat "$RUN/cloud.net" 2>/dev/null || echo unrecorded)"
  [[ "$net" == "$NETWORK" ]] ||
    { echo "[error] cloud (pid $pid) runs network '$net', not '$NETWORK': 'make down', then 'make up'" >&2; exit 1; }
  up_url "$CLOUD_URL/readyz" ||
    { echo "[error] cloud (pid $pid) does not answer; see $RUN/cloud.log, then: make down && make up" >&2; exit 1; }
  running="$(cat "$RUN/cloud.rev" 2>/dev/null || true)" want="$(revision)"
  warn_missing "$running"
  seen="${running/ apps=partial requested=/ apps=}"
  if [[ -z "$running" || "${seen% missing=*}" == "$want" ]]; then echo "[ok]   cloud already running (pid $pid)"
  else echo "[warn] cloud already running (pid $pid) from a different revision; not restarting: make down && make up"; fi
}

start_web() {
  if up_url "$APP_URL/"; then
    echo "[ok]   web    already serving at $APP_URL (left as is)"
    return 1
  fi
  if [[ -n "${APP_DIR:-}" && -f "$APP_DIR/package.json" ]]; then
    mkdir -p "$RUN"
    if command -v pnpm >/dev/null 2>&1; then
      PORT="${APP_PORT:-3000}" HANZOD_URL="$HANZOD_URL" HANZO_API_URL="$CLOUD_URL" \
        nohup pnpm --dir "$APP_DIR" run dev >"$RUN/web.log" 2>&1 </dev/null &
    else
      PORT="${APP_PORT:-3000}" HANZOD_URL="$HANZOD_URL" HANZO_API_URL="$CLOUD_URL" \
        nohup npm --prefix "$APP_DIR" run dev >"$RUN/web.log" 2>&1 </dev/null &
    fi
    echo $! >"$RUN/web.pid"
    if command -v node >/dev/null 2>&1; then
      node -e '
        const fs = require("node:fs");
        const log = process.argv[1];
        const pid = Number(process.argv[2]);
        const check = () => {
          try {
            const txt = fs.readFileSync(log, "utf8");
            if (/running at|listening on/i.test(txt)) { process.exit(0); }
          } catch {}
          try { process.kill(pid, 0); } catch { process.exit(1); }
        };
        check();
        const w = fs.watch(log, check);
        setTimeout(() => { w.close(); process.exit(0); }, 15000).unref();
      ' "$RUN/web.log" "$(cat "$RUN/web.pid")" >/dev/null 2>&1 || true
    fi
    echo "[ok]   web    $APP_URL"
    return 0
  fi
  echo "[skip] web: set APP_DIR to a checkout of the web app to run it"
  return 1
}

cmd_up() {
  # cloud reads an unset or unknown CLOUD_NETWORK as mainnet.
  [[ "$NETWORK" == devnet || "$NETWORK" == testnet ]] ||
    { echo "[error] a local stack runs devnet or testnet, not '$NETWORK'" >&2; exit 2; }
  check_pass_env
  claim_state
  mkdir -p "$DATA" "$RUN"
  ENV_FILE="$RUN/$$.env"
  trap on_exit EXIT
  take_lock
  local name
  for name in cloud web; do
    alive "$name" || [[ -z "$(running "$name")" ]] ||
      { echo "[error] a previous run is still partly alive: run \`make down\`" >&2; exit 1; }
  done
  if alive cloud; then check_running; else start_cloud; fi
  record cloud

  if up_url "$HANZOD_URL/healthz"; then echo "[ok]   hanzod serving at $HANZOD_URL (its own network and settings)"
  else echo "[skip] hanzod: none at $HANZOD_URL"; fi

  if up_url "$APP_URL/"; then echo "[ok]   web    already serving at $APP_URL (left as is)"
  elif [[ -n "${APP_DIR:-}" && -f "$APP_DIR/package.json" ]]; then
    canonical "$APP_DIR" >"$RUN/web.dir"
    SET=("HOME=$HOME" "PORT=${APP_PORT:-3000}" "HANZO_API_URL=$CLOUD_URL" "CLOUD_NETWORK=$NETWORK")
    launch web "$APP_DIR" pnpm run dev
    echo "[ok]   web    $APP_URL"
  else echo "[skip] web: set APP_DIR to a checkout of the web app to run it"; fi

  local behind="their apps are not built, so nothing answers behind them"
  [[ -z "$CLOUD_BIN" ]] || behind="with CLOUD_BIN their apps may run, open to anyone on this network"
  echo "[warn] ports $((PORT + 5)) (kafka) and $((PORT + 6)) (amqp) are open on every network interface; $behind"
  echo "Sign in and API: $CLOUD_URL   Data: $DATA   Logs: $RUN"
  release_lock
}

# Stops the host and every process of its group, a dead host's included. Cloud
# writes its encrypted stores only when it closes them (it builds without cgo),
# so a stop waits for the whole drain: up to 150 s for the slowest app.
cmd_down() {
  shopt -s nullglob
  local file name pids waited kept=0
  for file in "$RUN"/*.pid; do
    name="$(basename "$file" .pid)" waited=0
    pids="$(running "$name")"
    if [[ -n "$pids" ]]; then
      alive "$name" ||
        echo "[warn] $name: its host had died; stopping $(wc -w <<<"$pids" | tr -d ' ') processes it left"
      # shellcheck disable=SC2086 # a list of pids
      kill $pids 2>/dev/null || true
      # shellcheck disable=SC2086
      while kill -0 $pids 2>/dev/null; do
        if ((waited >= 200)); then
          echo "[warn] $name did not stop in 200 s; killing it: recent writes may be lost" >&2
          # shellcheck disable=SC2046 # re-read, so only processes still ours
          kill -9 $(running "$name") 2>/dev/null || true
          sleep 1
          break
        fi
        sleep 1
        ((++waited % 10)) || echo "[wait] $name is stopping ($waited s of 200)"
      done
      pids="$(running "$name")"
      if [[ -n "$pids" ]]; then
        echo "[error] $name: still alive: ${pids//$'\n'/ }" >&2
        kept=1
        continue
      fi
      echo "[stop] $name"
    elif kill -0 "$(cat "$file")" 2>/dev/null; then
      echo "[stale] $name: pid $(cat "$file") is not this stack's; left alone, record kept: $file" >&2
      kept=1
      continue
    fi
    rm -f "$file" "$RUN/$name.start" "$RUN/$name.rev" "$RUN/$name.net" "$RUN/$name.children"
  done
  return $kept
}

# Memory of a process and its app processes, shared pages counted once.
tree_mb() {
  local pid total=0 kb
  for pid in $1 $(ps -axo pid=,ppid= | awk -v r="$1" '$2 == r { print $1 }'); do
    if [[ -r /proc/$pid/smaps_rollup ]]; then kb="$(awk '/^Pss:/ { print $2 }' "/proc/$pid/smaps_rollup")"
    else kb="$(footprint -p "$pid" 2>/dev/null |
      awk '/phys_footprint:/ { v = $2; if ($3 == "GB") v *= 1048576; else if ($3 == "MB") v *= 1024; print int(v); exit }')"; fi
    total=$((total + ${kb:-0}))
  done
  echo "$((total / 1024)) MB with apps"
}

cmd_status() {
  local name url pid
  for name in cloud web; do
    alive "$name" || continue
    pid="$(cat "$RUN/$name.pid")"
    echo "[up]   $name (pid $pid, $(tree_mb "$pid"))"
    record "$name"
    [[ "$name" == cloud && -f "$RUN/cloud.rev" ]] || continue
    echo "       rev: $(cat "$RUN/cloud.rev")"
    echo "       network: $(cat "$RUN/cloud.net" 2>/dev/null || echo unrecorded)"
    warn_missing "$(cat "$RUN/cloud.rev")"
  done
  for url in "cloud  $CLOUD_URL/healthz" "ready  $CLOUD_URL/readyz" "hanzod $HANZOD_URL/healthz" "web    $APP_URL/"; do
    if up_url "${url##* }"; then echo "[ok]   $url"; else echo "[off]  $url"; fi
  done
}

cmd_apps() {
  up_url "$CLOUD_URL/readyz" || { echo "[error] stack is not up: make up" >&2; exit 1; }
  [[ -f "$SRC/manifest/apps.go" ]] ||
    { echo "[error] apps reads routes from the cloud source: set HANZO_CLOUD_DIR to the checkout CLOUD_BIN came from" >&2; exit 1; }
  # shellcheck disable=SC2046 # a list of names
  (cd "$ROOT" && go run ./cmd/universe apps "$CLOUD_URL" "$SRC/manifest/apps.go" $(cat "$SRC/bin/.skipped" 2>/dev/null))
  alive cloud || return 0
  local pid; pid="$(cat "$RUN/cloud.pid")"
  echo "memory now: $(tree_mb "$pid"), $(ps -axo ppid= | awk -v r="$pid" '$1 == r' | wc -l | tr -d ' ') app processes"
}

# The local suite of `make test`. It makes accounts, so it goes through up, and
# it stops what it started.
cmd_suite() {
  SUITE=1
  cmd_up
  cd "$ROOT/e2e"
  [[ -d node_modules ]] || npm ci --no-audit --no-fund
  export E2E_CLOUD_URL="$CLOUD_URL" E2E_HANZOD_URL="$HANZOD_URL" E2E_PUBLIC=0 E2E_OWN_STACK="${E2E_OWN_STACK:-$STARTED}"
  if [[ -n "$CONSOLE_OUT_DIR" ]]; then export E2E_CONSOLE_OUT_DIR="$CONSOLE_OUT_DIR"; fi
  if [[ -n "$CONSOLE_CRM_OUT_DIR" ]]; then export E2E_CONSOLE_CRM_OUT_DIR="$CONSOLE_CRM_OUT_DIR"; fi
  if [[ -n "$CONSOLE_URL" ]]; then export E2E_CONSOLE_URL="$CONSOLE_URL"; fi
  npm test --silent
  # Alone, after the others: it stops and starts the stack.
  npm run --silent test:restart
}

free_block() {
  local base port
  for base in $(seq 18200 10 18900); do
    for port in $(seq "$base" $((base + 6))); do ! listening "$port" || continue 2; done
    echo "$base"
    return
  done
  echo "[error] no free block of ports" >&2
  return 1
}

# step <label> <command...>: ok, skipped (the command returns 3) or failed.
step() {
  local label="$1" rc=0
  shift
  "$@" || rc=$?
  case $rc in
    0) echo "[e2e] ok   $label"; PASSED=$((PASSED + 1)) ;;
    3) echo "[e2e] SKIP $label"; SKIPPED=$((SKIPPED + 1)) ;;
    *) echo "[e2e] FAIL $label"; exit 1 ;;
  esac
}

stack_ready() { local out; out="$(cmd_status)" && echo "$out" && [[ "$out" == *"[ok]   ready"* ]]; }

# Kills the host, remembering every process it had first.
kill_host() {
  record cloud
  LEFT="$(cat "$RUN/cloud.children")"
  kill -9 "$(cat "$RUN/cloud.pid")" && sleep 5
}

refuses_partly_alive() {
  local out
  [[ -n "$(running cloud)" ]] || { echo "its apps died with the host, so there is nothing to refuse"; return 3; }
  if out="$("$SELF" up 2>&1)" || [[ "$out" != *"partly alive"* ]]; then echo "$out"; return 1; fi
}

# None of the processes seen before the kill is alive, wherever it ran.
no_survivors() {
  local left; left="$(living <<<"$LEFT")"
  [[ -z "$left" ]] || { echo "still alive: $left"; return 1; }
}

ports_closed() {
  local port
  for port in $(seq "$1" $(($1 + 6))); do ! listening "$port" || { echo "port $port is still open"; return 1; }; done
}

restart_keeps_data() {
  [[ "${RESTART_KEEPS_DATA:-}" == 1 ]] ||
    { echo "hanzoai/sqlite without cgo saves only on close (upstream)"; return 3; }
}

# The run a release is checked with, in a state folder and ports of its own:
# nothing of yours is touched, and nothing is left running however it ends.
cmd_e2e() {
  SELF="$ROOT/scripts/local.sh"
  [[ "$STATE" == "$ROOT/.e2e" ]] || exec env HANZO_DIR="$ROOT/.e2e" "$SELF" e2e
  PORT="$(free_block)"
  export PORT HANZO_DIR NETWORK=devnet APP_DIR="" HANZOD_PORT=1 APP_PORT=1 E2E_OWN_STACK=1
  CLOUD_URL="http://127.0.0.1:$PORT"
  PASSED=0 SKIPPED=0 LEFT=""
  trap '"$SELF" down >/dev/null 2>&1 || true' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  step "up" "$SELF" up
  echo "$PORT" >"$STATE/port"
  step "status reports ready" stack_ready
  step "sign up, sign in and the local suite" "$SELF" suite
  step "accounts survive a restart" restart_keeps_data
  step "every app route answers" "$SELF" apps
  step "kill the host" kill_host
  step "up refuses a partly alive run" refuses_partly_alive
  step "down after the kill" "$SELF" down
  step "no process survived the kill" no_survivors
  step "up again" "$SELF" up
  step "down" "$SELF" down
  step "nothing left listening" ports_closed "$PORT"
  step "clean the run's data" env CONFIRM=data "$SELF" clean
  echo "[e2e] passed: $PASSED ok, $SKIPPED skipped"
}

# After a run that was cut off: stops what it left and fails if anything remains.
cmd_e2e_down() {
  SELF="$ROOT/scripts/local.sh"
  [[ "$STATE" == "$ROOT/.e2e" ]] || exec env HANZO_DIR="$ROOT/.e2e" "$SELF" e2e_down
  cmd_down
  [[ ! -f "$STATE/port" ]] || ports_closed "$(cat "$STATE/port")"
}

cmd_logs() {
  shopt -s nullglob
  local files=("$RUN"/*.log)
  ((${#files[@]})) || { echo "[error] no logs in $RUN yet: make up" >&2; exit 1; }
  exec tail -n 50 -F "${files[@]}"
}

# Removes build output; data only with CONFIRM=data.
cmd_clean() {
  shopt -s nullglob
  local file
  for file in "$RUN"/*.pid; do
    { ! kill -0 "$(cat "$file")" 2>/dev/null && [[ -z "$(running "$(basename "$file" .pid)")" ]]; } ||
      { echo "[error] a process recorded in $file is running: make down first" >&2; exit 1; }
  done
  rm -rf "${ROOT:?}/bin" "$ROOT/e2e/node_modules" "$ROOT/e2e/coverage" "$ROOT/e2e/.vitest"
  echo "[ok]   build output removed from the repository"
  guard_state
  [[ -f "$MARK" ]] || { echo "[skip] $STATE: not marked as this stack's, nothing removed there"; return; }
  ((!MANAGED)) || rm -rf "${SRC:?}/bin"
  if [[ "${CONFIRM:-}" != data ]]; then echo "[skip] $DATA (CONFIRM=data removes it)"; return; fi
  rm -rf "${DATA:?}" "${RUN:?}"
  echo "[ok]   data removed: $DATA"
}

case "${1:-}" in
  up | down | status | apps | logs | clean | access | modules | suite | e2e | e2e_down) "cmd_$1" ;;
  build) build ;;
  *) echo "usage: make help" >&2; exit 2 ;;
esac

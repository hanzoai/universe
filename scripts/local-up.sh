#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RUN_DIR="${HANZO_RUN_DIR:-$ROOT_DIR/.hanzo/run}"
DATA_DIR="${CLOUD_DATA_DIR:-$ROOT_DIR/.hanzo/data}"

mkdir -p "$RUN_DIR" "$DATA_DIR"

export IAM_DEV_BOOTSTRAP="${IAM_DEV_BOOTSTRAP:-1}"
export CLOUD_IAM_ISSUER="${CLOUD_IAM_ISSUER:-https://hanzo.ai}"
export CLOUD_API_URL="${CLOUD_API_URL:-https://api.hanzo.ai}"
export CLOUD_LISTEN="${CLOUD_LISTEN:-127.0.0.1:8080}"
export CLOUD_ZAP_LISTEN="${CLOUD_ZAP_LISTEN:-127.0.0.1:9653}"
export CLOUD_DATA_DIR="$DATA_DIR"

HANZOD_LISTEN="${HANZOD_LISTEN:-127.0.0.1:3690}"
APP_PORT="${APP_PORT:-3000}"
START_APP="${START_APP:-1}"
STARTUP_TIMEOUT="${STARTUP_TIMEOUT:-45}"

CLOUD_URL="http://${CLOUD_LISTEN}"
HANZOD_URL="http://${HANZOD_LISTEN}"
APP_URL="http://127.0.0.1:${APP_PORT}"

probe() {
  curl --noproxy '*' -fsS --max-time 2 "$1" >/dev/null 2>&1
}

wait_for() {
  local name="$1"
  local url="$2"
  local timeout="$3"
  local elapsed=0
  while (( elapsed < timeout )); do
    if probe "$url"; then
      return 0
    fi
    sleep 1
    elapsed=$((elapsed + 1))
  done
  echo "[error] $name did not become healthy at $url within ${timeout}s" >&2
  return 1
}

# 1. Local AI / reconcile daemon: hanzod (:3690)
if probe "${HANZOD_URL}/healthz"; then
  echo "[ok]   hanzod already running at ${HANZOD_URL}"
else
  HANZOD_BIN="${HANZOD_BIN:-}"
  if [[ -z "$HANZOD_BIN" ]]; then
    if command -v hanzod >/dev/null 2>&1; then
      HANZOD_BIN="$(command -v hanzod)"
    elif [[ -x "${HOME}/.hanzo/bin/hanzod" ]]; then
      HANZOD_BIN="${HOME}/.hanzo/bin/hanzod"
    fi
  fi

  if [[ -n "$HANZOD_BIN" && -x "$HANZOD_BIN" ]]; then
    echo "[boot] starting hanzod (${HANZOD_BIN}) on ${HANZOD_LISTEN}"
    nohup "$HANZOD_BIN" >"${RUN_DIR}/hanzod.log" 2>&1 &
    echo $! >"${RUN_DIR}/hanzod.pid"
    wait_for "hanzod" "${HANZOD_URL}/healthz" "$STARTUP_TIMEOUT"
  else
    echo "[warn] hanzod binary not found (set HANZOD_BIN or install via hanzo CLI); continuing without local hanzod"
  fi
fi

# 2. Sovereign Cloud (embedded SQLite, native ZAP plugins, IAM_DEV_BOOTSTRAP)
if probe "${CLOUD_URL}/healthz"; then
  echo "[ok]   cloud already running at ${CLOUD_URL}"
else
  CLOUD_BIN="${CLOUD_BIN:-}"
  CLOUD_REPO="${HANZO_CLOUD_DIR:-}"
  if [[ -z "$CLOUD_REPO" ]]; then
    for candidate in "$ROOT_DIR/../cloud" "$HOME/work/hanzoai/cloud"; do
      if [[ -f "$candidate/cmd/cloud/main.go" ]]; then
        CLOUD_REPO="$candidate"
        break
      fi
    done
  fi

  if [[ -z "$CLOUD_BIN" ]]; then
    if [[ -n "$CLOUD_REPO" && -f "$CLOUD_REPO/cmd/cloud/main.go" ]] && command -v go >/dev/null 2>&1; then
      echo "[build] building hanzoai/cloud from ${CLOUD_REPO}"
      (cd "$CLOUD_REPO" && GOWORK=off go build -o "${RUN_DIR}/cloud" ./cmd/cloud)
      CLOUD_BIN="${RUN_DIR}/cloud"
    elif command -v hanzo-cloud >/dev/null 2>&1; then
      CLOUD_BIN="$(command -v hanzo-cloud)"
    elif command -v cloud >/dev/null 2>&1; then
      CLOUD_BIN="$(command -v cloud)"
    fi
  fi

  # Generate & persist a local 0600 KMS master key so encrypted SQLite boots out-of-the-box
  # and survives restarts across `make down && make up`.
  if [[ -z "${CLOUD_KMS_MASTER_KEY_REF:-}" ]]; then
    KMS_KEY_FILE="${CLOUD_DATA_DIR}/.kms-master-key"
    if [[ ! -f "$KMS_KEY_FILE" ]]; then
      (umask 077 && openssl rand -base64 32 >"$KMS_KEY_FILE")
    fi
    CLOUD_KMS_MASTER_KEY_REF="$(cat "$KMS_KEY_FILE")"
    export CLOUD_KMS_MASTER_KEY_REF
  fi
  export CLOUD_PLACEMENT="${CLOUD_PLACEMENT:-private}"

  if [[ -n "$CLOUD_BIN" && -x "$CLOUD_BIN" ]]; then
    echo "[boot] starting hanzoai/cloud (sqlite=${CLOUD_DATA_DIR}, placement=${CLOUD_PLACEMENT}, IAM_DEV_BOOTSTRAP=${IAM_DEV_BOOTSTRAP})"
    nohup "$CLOUD_BIN" \
      --listen "$CLOUD_LISTEN" \
      --data-dir "$CLOUD_DATA_DIR" \
      --iam-issuer "$CLOUD_IAM_ISSUER" \
      >"${RUN_DIR}/cloud.log" 2>&1 &
    echo $! >"${RUN_DIR}/cloud.pid"
    wait_for "cloud" "${CLOUD_URL}/healthz" "$STARTUP_TIMEOUT"
  elif [[ "${CLOUD_ALLOW_CONTAINER:-0}" == "1" ]] && command -v docker >/dev/null 2>&1; then
    CLOUD_IMAGE="${CLOUD_IMAGE:-oci.hanzo.ai/hanzoai/cloud:1.801.613}"
    echo "[boot] starting ${CLOUD_IMAGE} via container fallback"
    docker run -d --rm \
      --name hanzo-universe-cloud \
      -p "${CLOUD_LISTEN}:8080" \
      -v "${CLOUD_DATA_DIR}:/data" \
      -e "CLOUD_DATA_DIR=/data" \
      -e "CLOUD_IAM_ISSUER=${CLOUD_IAM_ISSUER}" \
      -e "CLOUD_ZAP_LISTEN=${CLOUD_ZAP_LISTEN}" \
      -e "CLOUD_KMS_MASTER_KEY_REF=${CLOUD_KMS_MASTER_KEY_REF}" \
      -e "CLOUD_PLACEMENT=${CLOUD_PLACEMENT}" \
      -e "IAM_DEV_BOOTSTRAP=${IAM_DEV_BOOTSTRAP}" \
      "${CLOUD_IMAGE}" >"${RUN_DIR}/cloud.cid"
    wait_for "cloud" "${CLOUD_URL}/healthz" "$STARTUP_TIMEOUT"
  else
    echo "[error] hanzoai/cloud binary or checkout not found." >&2
    echo "        Set CLOUD_BIN=/path/to/cloud, HANZO_CLOUD_DIR=/path/to/hanzoai/cloud, or CLOUD_ALLOW_CONTAINER=1." >&2
    exit 1
  fi
fi

# 3. OSS Web runner (hanzoai/web or hanzoai/app web/) (:3000)
if [[ "$START_APP" == "1" ]]; then
  if probe "${APP_URL}/"; then
    echo "[ok]   app web already running at ${APP_URL}"
  else
    APP_WEB_DIR="${HANZO_APP_WEB_DIR:-}"
    if [[ -z "$APP_WEB_DIR" ]]; then
      for candidate in "$ROOT_DIR/../web" "$HOME/work/hanzoai/web" "$ROOT_DIR/../app/web" "$HOME/work/hanzoai/app/web"; do
        if [[ -f "$candidate/package.json" ]]; then
          APP_WEB_DIR="$candidate"
          break
        fi
      done
    fi

    if [[ -n "$APP_WEB_DIR" && -f "$APP_WEB_DIR/package.json" ]]; then
      echo "[boot] starting OSS web runner from ${APP_WEB_DIR} on :${APP_PORT}"
      if command -v bun >/dev/null 2>&1; then
        PORT="$APP_PORT" HANZO_PLACEMENT="${HANZO_PLACEMENT:-private}" HANZO_API_URL="$CLOUD_URL" \
          nohup bun --cwd "$APP_WEB_DIR" run dev >"${RUN_DIR}/app.log" 2>&1 &
      elif command -v npm >/dev/null 2>&1; then
        PORT="$APP_PORT" HANZO_PLACEMENT="${HANZO_PLACEMENT:-private}" HANZO_API_URL="$CLOUD_URL" \
          nohup npm --prefix "$APP_WEB_DIR" run dev >"${RUN_DIR}/app.log" 2>&1 &
      else
        PORT="$APP_PORT" HANZO_PLACEMENT="${HANZO_PLACEMENT:-private}" HANZO_API_URL="$CLOUD_URL" \
          nohup pnpm --dir "$APP_WEB_DIR" run dev >"${RUN_DIR}/app.log" 2>&1 &
      fi
      echo $! >"${RUN_DIR}/app.pid"
      wait_for "app" "${APP_URL}/" "$STARTUP_TIMEOUT" || echo "[warn] app did not respond within ${STARTUP_TIMEOUT}s (see ${RUN_DIR}/app.log)"
    else
      echo "[info] hanzoai/web (or hanzoai/app/web) checkout not found (set HANZO_APP_WEB_DIR); skipping web UI"
    fi
  fi
fi

echo ""
echo "Hanzo Universe (OSS) — local sovereign stack ready"
echo "  Cloud API : ${CLOUD_URL} (healthz: ${CLOUD_URL}/healthz)"
echo "  IAM OIDC  : ${CLOUD_URL}/v1/iam/.well-known/openid-configuration"
echo "  Cloud ZAP : ${CLOUD_ZAP_LISTEN}"
echo "  hanzod    : ${HANZOD_URL} (tee: ${HANZOD_URL}/v1/hanzod/tee)"
echo "  Web App   : ${APP_URL}"
echo "  SQLite    : ${CLOUD_DATA_DIR}"
echo "  Logs/PIDs : ${RUN_DIR}"

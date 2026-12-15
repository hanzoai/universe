#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
E2E_DIR="$ROOT_DIR/e2e"

STARTED_LOCAL=0
EPHEMERAL_DATA=""

cleanup() {
  if [[ "$STARTED_LOCAL" == "1" && "${E2E_KEEP_UP:-0}" != "1" ]]; then
    echo "[e2e] tearing down ephemeral local stack"
    "$ROOT_DIR/scripts/local-down.sh" || true
    if [[ -n "$EPHEMERAL_DATA" && -d "$EPHEMERAL_DATA" ]]; then
      rm -rf "$EPHEMERAL_DATA"
    fi
  fi
}
trap cleanup EXIT

if [[ "${E2E_SKIP_LOCAL_UP:-0}" == "1" ]]; then
  echo "[e2e] E2E_SKIP_LOCAL_UP=1; skipping local stack boot"
elif [[ -z "${E2E_CLOUD_URL:-}" ]]; then
  EPHEMERAL_DATA="$(mktemp -d "${TMPDIR:-/tmp}/hanzo-universe-e2e.XXXXXX")"
  export CLOUD_DATA_DIR="$EPHEMERAL_DATA"
  export IAM_DEV_BOOTSTRAP="${IAM_DEV_BOOTSTRAP:-1}"
  export START_APP="${START_APP:-0}"

  if "$ROOT_DIR/scripts/local-up.sh"; then
    STARTED_LOCAL=1
    export E2E_CLOUD_URL="http://${CLOUD_LISTEN:-127.0.0.1:8080}"
  else
    echo "[warn] local cloud did not start; running remaining live probes (public, hanzod, chains, manifests)"
  fi
else
  echo "[e2e] attaching to existing E2E_CLOUD_URL=${E2E_CLOUD_URL}"
fi

export E2E_HANZOD_URL="${E2E_HANZOD_URL:-http://127.0.0.1:3690}"

cd "$E2E_DIR"
if [[ ! -d node_modules ]]; then
  if command -v pnpm >/dev/null 2>&1; then
    pnpm install --no-frozen-lockfile
  else
    npm install --no-audit --no-fund
  fi
fi

if command -v pnpm >/dev/null 2>&1; then
  pnpm test -- "$@"
else
  npm test -- "$@"
fi

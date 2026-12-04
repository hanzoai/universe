# Hanzo Universe (OSS)

Open-source declarative stack for running the full Hanzo sovereign cloud locally (Dockerless, embedded SQLite, native ZAP) or in multi-node high availability (`hanzo-kube` / `k3s`), complete with self-contained Helm charts and a `@hanzo/browser` + Vitest agentic E2E suite.

## Architecture

- **Issuer**: `https://hanzo.ai`
- **Public API**: `https://api.hanzo.ai` (`/v1/*`)
- **Declarative manifest**: [`universe.yaml`](./universe.yaml) (`apiVersion: hanzo.ai/v1`, `edition: oss`, reconciled by `hanzod /v1/reconcile`)
- **Profiles**:
  - `local`: Dockerless developer stack — embedded SQLite, `IAM_DEV_BOOTSTRAP=1`, `hanzoai/cloud` + ZAP plugins, `hanzod :3690` local AI engine, and OSS `hanzoai/app` (`web/` on `:3000`).
  - `ha`: Multi-node `hanzo-kube` / `k3s` — native `ghcr.io/hanzoai/sql` (ZAP `:9651`), `ghcr.io/hanzoai/kv` (ZAP `:9653` via `/usr/lib/kv/modules/zap.so`), `ghcr.io/hanzoai/s3` (ZAP `:18901`, rack-aware replication `010`), `ghcr.io/hanzoai/git`, `ghcr.io/hanzoai/cloud` (HA `replicas: 2`), and `ghcr.io/hanzoai/ingress` (HA `replicas: 2`, S3-backed static sites).

## Quickstart

```bash
# Boot local Dockerless sovereign stack (embedded SQLite + IAM_DEV_BOOTSTRAP=1)
make up

# Check health & PIDs
make status

# Run Vitest + @hanzo/browser agentic E2E suite
make e2e

# Tear down local stack
make down
```

## Helm Charts

A single self-contained chart (`charts/app`) drives every profile overlay under `values/local/` and `values/ha/`:

```bash
make helm-check

# Render a specific service manifest
helm template cloud charts/app -f values/local/cloud.yaml
helm template sql   charts/app -f values/ha/sql.yaml
helm template kv    charts/app -f values/ha/kv.yaml
helm template s3    charts/app -f values/ha/s3.yaml
```

## Agentic E2E Suite (`e2e/`)

Uses **Vitest** and **`@hanzo/browser`** (native CDP/ZAP automation):

- `e2e/tests/01-cloud-health-and-plugins.test.ts` — `/healthz`, OIDC discovery, `/v1/iam/auth/methods`, and core `/v1/*` plugin routes.
- `e2e/tests/02-local-iam-password-and-wallet.test.ts` — local password signup, login, token introspection, wallet nonce, and `@hanzo/browser` auth UI verification.
- `e2e/tests/03-hanzod-engine-and-tee.test.ts` — live `hanzod` (`127.0.0.1:3690`), fail-closed `/v1/hanzod/tee` (`public` vs `confidential-tee-io`), and `/v1/engine/catalog`.
- `e2e/tests/04-agentic-loop.test.ts` — local agentic completion and tool-execution loop against `hanzod` / `hanzoai/cloud`.

## License

Apache-2.0 — see [`LICENSE`](./LICENSE).

# Hanzo Universe

The whole Hanzo cloud on one machine. Sign-in, API, data and the agent engine, all local, nothing sent to anyone.

```bash
make up        # build and start it (first run builds from source, a few minutes)
make status    # what is running, and how much memory it takes
make e2e       # check it works
make down      # stop it
```

You need Go 1.27+ and git. No Docker, no account, no keys.

## What you get

| | Where | Needs |
|---|---|---|
| Cloud: API, sign-in (IAM), keys (KMS), storage, agents, billing | `http://127.0.0.1:8080` | Go |
| Data: embedded SQLite under `.hanzo/data` | local disk | nothing |
| `hanzod`: the local engine | `http://127.0.0.1:3690` | `hanzod` installed (`npm i -g hanzo`); skipped if missing |
| Web app | `http://127.0.0.1:3000` | `APP_DIR=<web app checkout>`; skipped if unset |

Sign-in is served by the local cloud itself, so the issuer is `http://127.0.0.1:8080`. Change the port with `PORT=9000 make up`; the stack uses that port and the six after it.

`make up` fetches [`hanzoai/cloud`](https://github.com/hanzoai/cloud) at the version in [`releases.lock.yaml`](./releases.lock.yaml) into `.hanzo/cloud`, builds the host and the apps listed in `APPS`, and starts it. Data, logs and process ids live in `.hanzo/`. Use `CLOUD_BIN=<path>` to run a binary you built yourself.

Everything is one script: [`scripts/local.sh`](./scripts/local.sh).

## Deploy it for real

The same pinned releases run on a cluster. Charts, profiles and overlays below.

## Pinned Images & Native ZAP Ports

All images use immutable semver tags with native ZAP built directly into each service binary (no floating tags, no wrapper images):

| Service | Image | Native ZAP | Values Overlay |
|---------|-------|------------|----------------|
| Operator | `ghcr.io/hanzoai/operator:1.0.32` | — | [`values/ha/operator.yaml`](./values/ha/operator.yaml) |
| SQL | `ghcr.io/hanzoai/sql:19.0.0` | `:9651` | [`values/ha/sql.yaml`](./values/ha/sql.yaml) |
| KV | `ghcr.io/hanzoai/kv:9.1.0` | `:9653` | [`values/ha/kv.yaml`](./values/ha/kv.yaml) |
| S3 | `ghcr.io/hanzoai/s3:1.0.41` | `:18901` | [`values/ha/s3.yaml`](./values/ha/s3.yaml) |
| Git | `ghcr.io/hanzoai/git:1.28.3` | — | [`values/ha/git.yaml`](./values/ha/git.yaml) |
| Cloud | `ghcr.io/hanzoai/cloud:1.801.613` | `:9653` | [`values/ha/cloud.yaml`](./values/ha/cloud.yaml) |
| Ingress | `ghcr.io/hanzoai/ingress:1.10.21` | — | [`values/ha/ingress.yaml`](./values/ha/ingress.yaml) |
| Reseller | `ghcr.io/hanzoai/cloud:1.801.613` | `:9653` | [`values/ha/reseller.yaml`](./values/ha/reseller.yaml) |

## Launch & Resell Your Own Cloud (`hanzoai/k8s` + `hanzod`)

Every deployment includes the complete commercial launch & resell plugin suite (`iam`, `billing`, `commerce`, `marketplace`, `affiliate`, `referrals`, `authors`, `domain`, `compute`, `blueprint`, `deploy`, `payout`, `platform`, `s3`, `git`, `ai`, `agent`, `tasks`, `team`, `bot`, `code`, `base`, `flag`):

1. **Bootstrap the cluster** with [`hanzoai/k8s`](https://github.com/hanzoai/k8s) (`hanzo-ingress` pre-wired) and install the `hanzoai/operator` for `HelmRelease` CRD reconciliation:
   ```bash
   helm upgrade --install operator charts/app -n hanzo --create-namespace -f values/ha/operator.yaml
   ```
2. **Deploy the native ZAP data plane & core services**:
   ```bash
   for svc in sql kv s3 git cloud ingress; do
     helm upgrade --install "$svc" charts/app -n hanzo -f "values/ha/${svc}.yaml"
   done
   ```
3. **Launch a white-label reseller cloud** using [`values/ha/reseller.yaml`](./values/ha/reseller.yaml) — customize `CLOUD_BRAND`, `CLOUD_IAM_ISSUER`, `ADMIN_WL_TENANT_ORGS`, and your domain to enable 15% recurring affiliate commissions, x402 pay-per-call marketplace, GPU/compute resale, domain registrar resale, and S3 static sites:
   ```bash
   # Provision payment rails in Kubernetes Secrets / Hanzo KMS (never commit secrets)
   # Secrets: reseller-stripe-credentials, reseller-square-credentials, reseller-x402-credentials
   helm upgrade --install reseller charts/app -n hanzo -f values/ha/reseller.yaml
   ```

## Consolidated Architecture (Inventory, Release Lock, Composable Profiles)

All deployments (native `systemd` / `compose.yml` and Kubernetes) are driven from one unified contract:

- **Canonical Service Inventory**: [`inventory.yaml`](./inventory.yaml)
- **Immutable Release Lockfile**: [`releases.lock.yaml`](./releases.lock.yaml) (semver tags + verified `@sha256` digests)
- **Reusable Dual-Target Helm Chart**: [`charts/hanzo-service`](./charts/hanzo-service) (`renderTarget=kubernetes|native|all`)
- **Composable Capability Overlays** (`profiles/*.yaml`): `local`, `sovereign`, `ha`, `distributed`, `mining`, `proving`, `validator`, `reseller`

```bash
# Render any single profile (Kubernetes + systemd units + compose.yml)
helm template ha charts/hanzo-service -f profiles/ha.yaml

# Compose multiple capability overlays cleanly
helm template prod charts/hanzo-service \
  -f profiles/ha.yaml \
  -f profiles/distributed.yaml \
  -f profiles/validator.yaml \
  -f profiles/reseller.yaml
```

## Helm Validation

A single self-contained chart (`charts/app`) drives every profile overlay under `values/local/` and `values/ha/`:

```bash
make lint
make helm-check

# Render individual manifests
helm template operator charts/app -f values/ha/operator.yaml
helm template cloud    charts/app -f values/ha/cloud.yaml
helm template reseller charts/app -f values/ha/reseller.yaml
```

## Agentic E2E Suite (`e2e/`)

`make e2e` runs tests 01 to 04 and 07 against the local stack. `make e2e-live` runs 05 and 06 against the public internet (opt in):

- `e2e/tests/01-cloud-health-and-plugins.test.ts` — local `/healthz`, `/readyz`, OIDC/JWKS discovery, `/v1/iam/auth/methods`, canonical `/v1/<svc>` plugins, and fail-closed auth checks.
- `e2e/tests/02-local-iam-password-and-wallet.test.ts` — local password signup, invalid-password rejection, login, token introspection, wallet capability, and `@hanzo/browser` CDP auth UI verification.
- `e2e/tests/03-hanzod-engine-and-tee.test.ts` — live `hanzod` (`127.0.0.1:3690`), `/healthz`, `/readyz`, `/v1/platform/health`, `/v1/node/health`, `/v1/ai/health`, `/v1/ai/models`, `/v1/dev/health`, fail-closed `/v1/hanzod/tee`, and bearer enforcement on privileged routes.
- `e2e/tests/04-agentic-loop.test.ts` — local agentic completion and tool-execution loop against `hanzod` / `hanzoai/cloud`.
- `e2e/tests/05-public-gateway-and-auth.test.ts` — live public endpoint verification (`api.hanzo.ai`, `hanzo.ai`, `hanzo.id`, `kms.hanzo.ai`, `hanzo.app`), canonical `/v1/<svc>` contracts, and 401/403 negative auth enforcement.
- `e2e/tests/06-node-networks-and-rpc.test.ts` — canonical 9-environment multi-client node registry (`lux`, `hanzo`, `zoo` × `mainnet`, `testnet`, `devnet`) and live EVM JSON-RPC schema verification (`eth_chainId`, `net_version`, `eth_blockNumber`).
- `e2e/tests/07-manifests-and-helm.test.ts` — offline YAML, inventory, release lock, HIP-0119 path hygiene, and Helm chart lint/template validation.

## License

Apache-2.0 — see [`LICENSE`](./LICENSE).

## Hanzo HA & Quasar Consensus architecture

Universe is the canonical desired state for cloud, network/ingress, data-plane, and blockchain infrastructure. Bootstrap independent native Quasar coordination through Hanzo HA (`hanzoai/ha`, `github.com/luxfi/consensus/protocol/quasar`) with `hanzoai/kine` retained as the Kubernetes etcd-compatible adapter before dependent Kubernetes and application services. Rendezvous hashing in `hanzoai/ha` is for placement preferences only; Quasar/Kine coordination provides fenced writer ownership. CD owns Git-to-CR specs; Operator reconciles workloads; Hanzo Ingress (`hanzoai/ingress`, retiring and absorbing `hanzo-ha-proxy`) owns L4/L7 routing and failover; Gateway is the stateless API trust boundary before Cloud. The live 3-node 2/3 CFT quorum profile is distinct from HIP-0125's 7-voter 5/7 BFT finality profile. Replica counts alone do not establish HA: qualify Hanzo SQL (PG 18 in production) physical replication, Hanzo KV (`hanzoai/kv`) persistence, Hanzo S3 (`hanzoai/s3`) master/filer/volume durability, fencing, recovery and partition behavior. SQL major upgrades require separate qualification. See [HIP-0125](https://github.com/hanzoai/hips/blob/main/HIPs/hip-0125-consensus-plugin-placement-platform.md). This is the target integration contract, not a claim of shipped implementation.

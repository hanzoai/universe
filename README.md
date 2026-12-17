# Hanzo Universe

The whole Hanzo cloud on one machine. Sign-in, API, data and every app, all local, nothing sent to anyone.

```bash
make up        # build and start it (first run builds from source, a few minutes)
make status    # what is running, and how much memory it takes
make apps      # one read on every app: which answer, which refuse, which fail
make e2e       # check it works
make down      # stop it
```

You need Go 1.27+ and git. No Docker, no account, no keys.

## What starts

`make up` builds [`hanzoai/cloud`](https://github.com/hanzoai/cloud) at the version in [`releases.lock.yaml`](./releases.lock.yaml) and starts it. The list of apps comes from that source, not from this repo: 139 at the pinned version.

| | What happens |
|---|---|
| Host | Starts at `make up`, on `http://127.0.0.1:8080`. Sign-in (IAM) is served by it, so the issuer is local. |
| 29 apps | Start at `make up`: the ones the host needs running (iam, ai, kms, s3, platform and others). |
| 108 other apps | Start on their first request, stop after 15 minutes idle. `make apps` touches each once. |
| `company`, `dataroom` | Not built. Their source needs private modules. |
| `ml` | Built, refuses with 503 until a Kubernetes cluster with KServe is reachable. |
| `bot` (served by `team`) | Built, refuses with 503 "signing secret not configured" until `SERVER_SECRET_REF` names a secret in KMS. |
| `ai` completions | Need a provider key. Without one they refuse. |
| `hanzod` | Starts if installed (`npm i -g hanzo`); left alone if already running; skipped otherwise. |
| Web app | Starts only with `APP_DIR=<web app checkout>`. |
| Data | SQLite under `.hanzo/data`. The store key and the object store admin key are made on first run and kept there. |

`make apps` on the pinned version: 135 answer, 2 refuse (`ml`, `bot`, each with its reason), 2 absent (`company`, `dataroom`), 0 fail. An app that needs sign-in answers 401 from the host, which counts as answering and may not start the app: 83 processes were running afterwards.

## What it costs

Measured on an Apple silicon Mac, 2 build jobs, a busy machine:

| | Every app | `APPS="iam audit ai"` |
|---|---|---|
| Build (modules already downloaded) | 3 min (137 apps) | 17 s |
| Disk | 0.5 GB | 0.14 GB |
| Memory at start | 4.2 GB (29 processes) | 0.4 GB (3 processes) |
| Memory with every app touched | 11.6 GB (83 processes) | n/a |

The apps are one multi-call binary (cloud's own `cmd/fleet`), each still run as its own process. One binary per app would be about 9 GB (24 apps built that way took 1.6 GB). If your machine has under 16 GB, choose fewer: `APPS="iam audit ai" make up`. The `ai` app is always added, since readiness depends on it. With fewer apps, two checks in `make e2e` that look for the other apps fail by design.

## More

- `PORT=9000 make up` moves the stack to that port and the six after it.
- `CLOUD_BIN=<path>` runs a host you built yourself. `HANZO_CLOUD_DIR=<path>` builds from your own checkout.
- Data, logs and process ids live in `.hanzo/`. `make down` stops only what `make up` started.
- It is all one script: [`scripts/local.sh`](./scripts/local.sh).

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

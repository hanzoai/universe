# Hanzo Universe Deployment Profiles

Declarative, composable deployment overlays built on **one reusable Helm chart** ([`charts/app`](../charts/app)), **one canonical service inventory** ([`inventory/services.yaml`](../inventory/services.yaml)), and **one immutable image lockfile** ([`releases/lockfile.yaml`](../releases/lockfile.yaml)).

Profiles are **composable overlays — never separate chart implementations**. Combine a base topology (`local`, `sovereign`, or `distributed`) with any capability overlay (`ha`, `mining`, `proving`, `validator`, `reseller`).

## Canonical Architecture Roles

| Component | Canonical Role |
|---|---|
| **Lux Consensus** | Quasar algorithms (`hanzod`, `zood`, `luxd`) |
| **Hanzo HA** | Infrastructure coordination (native Rust `hanzo-ha` in `hanzod`, 2/3 CFT quorum) |
| **Kine** | Kubernetes etcd adapter (`hanzo-kine` Quasar+ZAP sidecar) |
| **Universe** | Desired state (`hanzo-inc/universe`: `charts/app`, `inventory/`, `profiles/`, `releases/`) |
| **Operator** | Lifecycle reconciliation (Hanzo CD + declarative controllers) |
| **Ingress** | Edge & cluster networking (`hanzo-ingress` + `hanzo-edge-tunnel` DaemonSets) |
| **Gateway** | API trust boundary (IAM token verification, KMS grants, multi-provider routing) |
| **Cloud** | Application runtime (single binary with embedded IAM, KMS, Commerce, DNS, Skills) |

## Available Profiles

| Profile | Type | Fault Domains | Purpose |
|---|---|---|---|
| [`local`](local/profile.yaml) | Base | 1 host | Single-workstation / native Dockerless dev stack (`replicas: 1`, no PDB/spread) |
| [`sovereign`](sovereign/profile.yaml) | Base | 3 LAN hosts (`dgx`, `evo`, `van`) | Sovereign bare-metal k3s production cluster with native Rust `hanzo-ha` (2/3 CFT) |
| [`distributed`](distributed/profile.yaml) | Base | >=3 AZs / regions | Provider-agnostic multi-AZ / multi-cluster production topology |
| [`ha`](ha/profile.yaml) | Overlay | >=3 hosts/zones | Enforces multi-replica spread, PDBs, `FinancialSyncStrict` SQL & Valkey Sentinel |
| [`mining`](mining/profile.yaml) | Overlay | GPU/ASIC pool | Compute mining & inference worker scheduling with `hanzod` payout telemetry |
| [`proving`](proving/profile.yaml) | Overlay | Prover pool | ZK/FHE proving workers with high-memory/GPU scheduling and queue isolation |
| [`validator`](validator/profile.yaml) | Overlay | >=4–5 domains | Strict 1-per-host `podAntiAffinity` for BFT `hanzod` + threshold `mpc-node` |
| [`reseller`](reseller/profile.yaml) | Overlay | Any base | White-label brand/domain/IAM/billing overlay without forking charts |

## Usage (Composable Overlays)

Render any service from `inventory/services.yaml` by layering `charts/app` values with one or more profile `values.yaml` overlays:

```bash
# Sovereign production Cloud + HA overlay
helm template cloud charts/app \
  -f charts/app/values/hanzo/cloud.yaml \
  -f profiles/sovereign/values.yaml \
  -f profiles/ha/values.yaml

# Validator profile for threshold MPC ring (strict 1-per-host anti-affinity)
helm template mpc-node charts/app \
  -f charts/app/values/hanzo-mpc/node.yaml \
  -f profiles/sovereign/values.yaml \
  -f profiles/validator/values.yaml

# White-label reseller Cloud instance on sovereign HA
helm template partner-cloud charts/app \
  -f charts/app/values/hanzo/cloud.yaml \
  -f profiles/sovereign/values.yaml \
  -f profiles/ha/values.yaml \
  -f profiles/reseller/values.yaml
```

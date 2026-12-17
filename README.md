# Hanzo Universe

The entire Hanzo cloud on one machine or a multi-node cluster, declared from one schema.

## Quickstart

Requires Go 1.25+ and git. No Docker, no account, no keys.

```bash
make up        # build hanzoai/cloud at the pinned release and start locally
make status    # running processes, active revision, and memory footprint
make apps      # probe every app route (ok / refuse / absent / fail)
make e2e       # run local E2E suite (01-04, 07); make e2e-live for public checks
make down      # stop local processes
```

Overrides: `APPS="iam audit ai" make up`, `PORT=9000 make up`, `HANZO_CLOUD_DIR=<dir>`, `CLOUD_BIN=<bin>`, `APP_DIR=<web-dir>`.

## Local Footprint

Measured on Apple Silicon (2 build jobs):

| | Every app | `APPS="iam audit ai"` |
|---|---|---|
| Build (warm Go cache) | ~3 min | ~17 s |
| Disk | 0.5 GB | 0.14 GB |
| Memory at start | 4.2 GB (29 procs) | 0.4 GB (3 procs) |
| Memory (all apps hit) | 11.6 GB (83 procs) | n/a |

## Schema & Validation

Four orthogonal source-of-truth files drive every target (Kubernetes, systemd, compose, and local):

| File | Owns |
|---|---|
| [`releases.yaml`](./releases.yaml) | Immutable OCI tags + `@sha256` digests (or explicit `sourceOnly: true`) |
| [`services.yaml`](./services.yaml) | Service kind, release reference, binary, ports, ZAP port, health probe |
| [`networks.yaml`](./networks.yaml) | Canonical 3x3 network matrix (`lux \| hanzo \| zoo` x `mainnet \| testnet \| devnet`) |
| [`profiles/*.yaml`](./profiles) | Thin capability deltas only (`local`, `sovereign`, `ha`, `distributed`, `mining`, `proving`, `validator`, `reseller`) |
| [`charts/service/`](./charts/service) | Single Helm chart emitting Kubernetes + native systemd/compose manifests |

```bash
make check                                                   # validate schema, hygiene, tests, and Helm
make render PROFILE=ha | helm template ha charts/service -f - # render a profile to K8s + native manifests
make render PROFILE=ha,distributed,reseller | helm template prod charts/service -f -
```

## Architecture

Universe declares desired state for cloud, ingress, data plane, and chain networks. Native Quasar consensus (`hanzoai/ha`, `hanzoai/kine`) provides fenced coordination; `hanzoai/cd` and `hanzoai/operator` reconcile cluster workloads; `hanzoai/ingress` and pluggable `hanzoai/edge` own L4/L7 edge routing. See [HIP-0125](https://github.com/hanzoai/hips/blob/main/HIPs/hip-0125-consensus-plugin-placement-platform.md).

## License

Apache-2.0 — see [`LICENSE`](./LICENSE).

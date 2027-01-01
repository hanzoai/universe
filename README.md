# Hanzo Universe

The entire Hanzo cloud on one machine or a multi-node cluster, declared from one schema.

## Getting started

```bash
make setup     # check tools, sign-in and module access (Go 1.27.5, git, curl, openssl, Helm, Bun, hanzo)
make up        # build hanzoai/cloud at the pinned release and start it, as devnet
make test      # Go tests, e2e typecheck and the local suite (LIVE=1 adds public checks)
make status    # processes, revision, network and memory
make down      # stop
```

**Local accounts and data do not survive yet, whether the stack is stopped cleanly (`make down`) or crashes.** `hanzoai/sqlite` built without cgo saves only on close, and the cloud host does not close lazily started apps. It is being fixed upstream. Once the pinned library has the fix, `RESTART_KEEPS_DATA=1 make test` proves it: the restart test in `e2e/tests/08-restart-keeps-data.test.ts` is listed as skipped until then.

No Docker. **Building the stack is not open to outsiders today:** the pinned cloud depends on private modules, so `make up` needs `hanzo auth login` with an account that can read them; `make setup` names any it cannot. `make lint` and the schema work without it.

A cold start needs about 15 GB of disk for the module and build caches, and 4.5 GB of memory for the stack (11.5 GB after `make apps`).

`make help` lists the rest, among them `make logs`, `make apps` (probe every app route) and `make clean`.

Ports of the pinned cloud that listen on all interfaces, with no setting to change it: tasks (`PORT+3`), Kafka (`PORT+5`), AMQP (`PORT+6`) and telemetry (4317, 4318). The Kafka and AMQP apps are not built, so nothing answers behind those two. Keep the machine behind a firewall.

Overrides for `make up`: `NETWORK=testnet`, `APPS="iam audit ai"`, `PORT=9000`, `HANZO_CLOUD_DIR=<dir>`, `CLOUD_BIN=<bin>`, `APP_DIR=<web-dir>`, `CONSOLE_OUT_DIR=<dir>`, `CONSOLE_CRM_OUT_DIR=<dir>`, `CONSOLE_URL=<url>`. `up` starts no other daemon. See [`e2e/README.md`](./e2e/README.md) for browser UI (`test:ui`) and live edition (`test:ui:live`) gates.

The stack starts from an empty environment: model keys and other credentials in your shell are not passed on unless you name them, as in `PASS_ENV="OPENAI_API_KEY" make up`.

What the local copy contacts: at start the pinned cloud fetches cloud providers' public address-range lists (no off switch, `apps/event/clouds.go:56`) and probes an object-store address that does not resolve on a laptop; in the tested run nothing else left the machine.

This repository deploys nothing. Hanzo's own production is declared elsewhere, in a private repository; `make devnet`, `make testnet` and `make mainnet` only read: what [`networks.yaml`](./networks.yaml) declares and whether its endpoints answer (mainnet asks for `CONFIRM=mainnet` and an admin sign-in for more than the ids).

## Platforms

| Platform | Where it is proven |
|---|---|
| macOS arm64 | booted on a clean machine, 30 Dec 2026, at `f9ec6d2` |
| Linux amd64 (arm64 opt-in) | by CI (`.hanzo/workflows/ci.yml`): lint, tests and coverage. No run has passed yet. CI does not boot the stack: it cannot read the private modules |
| Windows | the local stack is not supported |

`make test E2E=0` runs the native Go and Helm checks, checks coverage and runs the pinned `tsgo` type checker. Bun installs the locked browser dependencies without install scripts.

CI: branch protection should require the job **`gates`**, which fails unless `check` really ran and passed. arm64 runs only with the variable `CI_ARM64` set to `true`. The `boot` job needs a KMS-backed secret `CLOUD_MODULE_TOKEN` that can read, and only read, `luxfi/`{consensus, corona, crypto, dkg, kms, lattice, magnetar, math, mlwe, pulsar, threshold} and `zap-proto/`{mcp, md, zap2pb} on the forge, then `CLOUD_MODULE_ACCESS` set to `true`; it runs on pushes to `main` only, hands the token to the module download alone, and never uses a sign-in found on its runner.

`make e2e` boots its own copy (state in `.e2e`), signs up and in, probes every app, kills the host, recovers, stops and removes its data. `make cover` holds Go coverage to [`coverage.floor`](./coverage.floor).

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
make test E2E=0                                              # schema, hygiene, vet and Helm
make render PROFILE=ha | helm template ha charts/service -f - # render a profile to K8s + native manifests
make render PROFILE=ha,distributed,reseller | helm template prod charts/service -f -
```

## Architecture

Universe declares desired state for cloud, ingress, data plane, and chain networks. Only `hanzod` runs directly on a host (`User=hanzo`, `Group=hanzo`, `NoNewPrivileges=true`, without root or privilege escalation), providing Quasar-native Pure-PQ ZAP coordination (`:9999`); all cluster and container workloads run non-root (`runAsNonRoot: true`, `runAsUser: 1000`, `allowPrivilegeEscalation: false`, `privileged: false`). `hanzoai/cd` and `hanzoai/operator` reconcile cluster workloads; `hanzoai/ingress` and pluggable `hanzoai/edge` own L4/L7 edge routing. See [HIP-0125](https://github.com/hanzoai/hips/blob/main/HIPs/hip-0125-consensus-plugin-placement-platform.md).

## License

Apache-2.0 — see [`LICENSE`](./LICENSE).

# Hanzo Universe E2E Suite

Browser automation and schema/gateway verification for Hanzo Universe (OSS), powered by Vitest and native `@hanzo/browser` Chrome DevTools Protocol (CDP) — zero legacy third-party browser runners.

## Test Suites

| Suite | Scope | Mode | Script |
|---|---|---|---|
| `01-cloud-health-and-plugins.test.ts` | Local `cloud` health, OIDC discovery, auth methods, `/v1/<svc>` plugins | Local | `npm test` |
| `02-local-iam-password-and-wallet.test.ts` | Local IAM signup/signin, token introspection, Web3 wallet, optional `@hanzo/browser` app UI | Local | `npm test` |
| `03-hanzod-engine-and-tee.test.ts` | Local `hanzod` probes, `/v1/hanzod`, `/v1/ai/models`, TEE posture, fail-closed auth | Local | `npm test` |
| `04-agentic-loop.test.ts` | Local `hanzod` coding/agent surfaces & `/v1/ai/chat/completions` tool contract | Local | `npm test` |
| `07-schema-and-helm.test.ts` | YAML schema parse, Go `universe check`, dependency hygiene, Helm template check | Offline | `npm test` / `npm run test:schema` |
| `08-local-ui-editions.test.ts` | Local real-Chrome CDP checks for `@hanzo/console` faces (`out`/`out-crm`), `@hanzo/app-web`, and `hanzoai/cloud` UI fallback | Local | `npm test` / `npm run test:ui` |
| `05-public-gateway-and-auth.test.ts` | Read-only live `api.hanzo.ai`, `hanzo.id`, `kms.hanzo.ai`, `hanzo.app`, RFC 9457 fail-closed probes | Live | `npm run test:live` |
| `06-node-networks-and-rpc.test.ts` | Canonical 3x3 `networks.yaml` registry & live EVM JSON-RPC schema probes | Live | `npm run test:live` |
| `09-public-ui-editions.test.ts` | Read-only real-Chrome CDP checks for public Cloud, Marketplace, and white-label editions | Live | `npm run test:live` / `npm run test:ui:live` |

## OSS Editions & Surfaces Matrix

### Local UI Faces (`08-local-ui-editions.test.ts`)

1. **`@hanzo/console` static SPA (`out/` & `out-crm/`)**:
   Verifies unauthenticated `/signin?from=logout` plus all 11 faces (`console`, `crm`, `platform`, `billing`, `marketing`, `ads`, `social`, `sentry`, `dns`, `tracker`, `instance`) via `?shell=` and host switching (`*.localhost` / `admin.lux.cloud`), interactive navigation (`/companies`), zero error boundary, zero uncaught exceptions/console errors, and zero horizontal overflow at `1440x900` & `390x844`.
2. **`@hanzo/app-web` (`hanzoai/app/web`)**:
   Verifies DOM hydration of `/chat`, placement controls, models UI, interactive mode switching, and responsive layout (`1440x900` and `390x844`) against `E2E_APP_URL` or local built `dist/`.
3. **`hanzoai/cloud` console mount**:
   Verifies `E2E_CLOUD_URL/` honors either mounted SPA HTML (`200 text/html`) or fail-closed unmounted fallback (`503 console unavailable`) while keeping `/v1/iam/.well-known/openid-configuration` operational.

### Public Cloud, Marketplace & White-Label Editions (`09-public-ui-editions.test.ts`)

- **Production Cloud & Marketplace** (read-only `GET`): `hanzo.ai`, `hanzo.ai/login`, `platform.hanzo.ai`, `hanzo.app`, `hanzo.app/crm`, `crm.hanzo.ai`, `oss.hanzo.ai` (interactive search for `postgres` + `platform.hanzo.ai` deploy CTA), `docs.hanzo.ai` (interactive search/ask input), `status.hanzo.ai`, `hanzo.chat`.
- **White-Label / OSS Network Editions** (read-only `GET`): `lux.id`, `lux.cloud`, `explore.lux.network`, `lux.exchange`, `zoolabs.id`, `zoo.ngo`, `pars.id`, `zenlm.io`.

## Environment Variables

| Variable | Default | Purpose |
|---|---|---|
| `E2E_CLOUD_URL` | `http://127.0.0.1:8080` | Local `hanzoai/cloud` gateway base URL |
| `E2E_HANZOD_URL` | `http://127.0.0.1:3690` | Local `hanzod` daemon base URL |
| `E2E_APP_URL` | _(unset)_ | Running `@hanzo/app-web` URL (set automatically by `scripts/local.sh e2e` when active) |
| `E2E_APP_DIST_DIR` | _(auto-detect)_ | Optional path to built `@hanzo/app-web` `dist/` |
| `E2E_CONSOLE_URL` | _(unset)_ | Running `@hanzo/console` URL |
| `E2E_CONSOLE_OUT_DIR` | _(auto-detect)_ | Path to built `@hanzo/console` static `out/` bundle |
| `E2E_CONSOLE_CRM_OUT_DIR` | _(auto-detect)_ | Path to built `@hanzo/console` `out-crm/` bundle |
| `E2E_PUBLIC` | `1` | Set `0` to skip live public checks (`05`, `06`, `09`) |
| `HANZO_BROWSER_BIN` | _(auto-detect Chrome)_ | Override Chrome/Chromium executable for `@hanzo/browser` |

## Running Tests & Coverage Targets

```bash
# Schema, hygiene, Go unit tests (target >= 90% coverage in cmd/universe), and Helm chart checks
make check
GOWORK=off go test -race -cover ./cmd/universe

# Local stack + browser UI E2E (starts cloud + optional APP_DIR web UI)
APP_DIR=/path/to/hanzoai/app/web E2E_CONSOLE_OUT_DIR=/path/to/console/out make e2e

# Local UI-only Chrome CDP gate
cd e2e && npm run typecheck && npm run test:ui

# Public read-only gateway, RPC, and UI editions E2E
make e2e-live
```

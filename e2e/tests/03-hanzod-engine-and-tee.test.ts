import { describe, expect, it } from "bun:test";
import { HANZOD_TOKEN, HANZOD_URL, httpRequest, isReachable } from "./helpers.ts";

interface HanzodInfo {
  name: string;
  version: string;
  capabilities: Record<string, unknown>;
  routes: Array<{ name: string; prefix: string; running: boolean }>;
  surfaces: string[];
}

interface PlatformHealth {
  ok: boolean;
  api_version: string;
  service: string;
  version: string;
  placement?: string;
  node?: { name?: string; online?: boolean; version?: string };
  routes?: Array<{ name: string; prefix: string; running: boolean }>;
}

interface ModelsResponse {
  object?: string;
  data: Array<{
    id: string;
    object?: string;
    owned_by?: string;
    architecture?: string;
    format?: string;
    loaded?: boolean;
  }>;
}

interface TeeStatus {
  mode?: string;
  tier?: string;
  attested?: boolean;
  attestation_ready?: boolean;
  hardware_capable?: boolean;
  workload_classes?: string[];
  error?: string;
  quote?: unknown;
}

const hanzodUp = await isReachable(`${HANZOD_URL}/healthz`);

describe.skipIf(!hanzodUp)("03 — hanzod OSS local daemon health, /v1/<svc> routes, /v1/ai/models, and TEE posture", () => {
  it("reports healthy operational probes at /healthz and /readyz", async () => {
    const healthz = await httpRequest<{ ok?: boolean }>(`${HANZOD_URL}/healthz`);
    expect(healthz.status).toBe(200);
    expect(healthz.json?.ok).toBe(true);

    const readyz = await httpRequest<{ ok?: boolean; ready?: boolean }>(`${HANZOD_URL}/readyz`);
    expect(readyz.status).toBe(200);
    expect(readyz.json?.ok).toBe(true);
    expect(readyz.json?.ready).toBe(true);
  });

  it("serves canonical /v1/platform/health, /v1/node/health, /v1/ai/health, and /v1/dev/health", async () => {
    const platform = await httpRequest<PlatformHealth>(`${HANZOD_URL}/v1/platform/health`);
    expect(platform.status).toBe(200);
    expect(platform.json?.ok).toBe(true);
    expect(platform.json?.api_version).toBe("1");
    expect(platform.json?.service).toBe("hanzod");
    expect(platform.json?.node?.online).toBe(true);

    const nodeHealth = await httpRequest<{ ok?: boolean; name?: string; running?: boolean }>(
      `${HANZOD_URL}/v1/node/health`,
    );
    expect(nodeHealth.status).toBe(200);
    expect(nodeHealth.json?.ok).toBe(true);
    expect(nodeHealth.json?.name).toBe("hanzod");
    expect(nodeHealth.json?.running).toBe(true);

    const aiHealth = await httpRequest<{ status?: string; version?: string }>(
      `${HANZOD_URL}/v1/ai/health`,
    );
    expect(aiHealth.status).toBe(200);
    expect(typeof aiHealth.json?.status).toBe("string");

    const devHealth = await httpRequest<{ ok?: boolean; runtime?: string }>(
      `${HANZOD_URL}/v1/dev/health`,
    );
    expect(devHealth.status).toBe(200);
    expect(devHealth.json?.ok).toBe(true);
    expect(typeof devHealth.json?.runtime).toBe("string");
  });

  it("exposes hanzod metadata, ZAP capability, and canonical /v1/<svc> routes at /v1/hanzod", async () => {
    const res = await httpRequest<HanzodInfo>(`${HANZOD_URL}/v1/hanzod`);
    expect(res.status).toBe(200);
    expect(res.json?.name).toBe("hanzod");
    expect(typeof res.json?.version).toBe("string");
    expect(res.json?.capabilities).toBeTruthy();
    expect(res.json?.capabilities.zap).toBe(true);
    expect(Array.isArray(res.json?.routes)).toBe(true);

    const prefixes = res.json?.routes.map((r) => r.prefix) ?? [];
    for (const requiredPrefix of [
      "/v1/platform",
      "/v1/node",
      "/v1/iam",
      "/v1/ai",
      "/v1/ai/catalog",
      "/v1/dev",
      "/v1/reconcile",
      "/v1/chain",
    ]) {
      expect(prefixes, `missing canonical route ${requiredPrefix}`).toContain(requiredPrefix);
    }
  });

  it("enforces fail-closed TEE posture at /v1/hanzod/tee (public vs confidential-tee-io)", async () => {
    const unauth = await httpRequest<TeeStatus>(`${HANZOD_URL}/v1/hanzod/tee`);
    expect([200, 401, 403]).toContain(unauth.status);

    if (unauth.status === 401 || unauth.status === 403) {
      expect(typeof unauth.json?.error).toBe("string");
    } else {
      const effectiveTier = unauth.json?.tier ?? unauth.json?.mode;
      expect(["public", "confidential-tee-io"]).toContain(effectiveTier);
      if (unauth.json?.mode !== undefined) {
        expect(["auto", "public", "confidential-tee-io"]).toContain(unauth.json.mode);
      }
      if (Array.isArray(unauth.json?.workload_classes)) {
        expect(unauth.json.workload_classes.length).toBeGreaterThan(0);
      }
      if (effectiveTier === "confidential-tee-io") {
        expect(
          unauth.json?.attestation_ready === true ||
            unauth.json?.attested === true ||
            Boolean(unauth.json?.quote),
        ).toBe(true);
      }
    }

    if (HANZOD_TOKEN) {
      const authed = await httpRequest<TeeStatus>(`${HANZOD_URL}/v1/hanzod/tee`, {
        headers: { authorization: `Bearer ${HANZOD_TOKEN}` },
      });
      expect(authed.status).toBe(200);
      const tier = authed.json?.tier ?? authed.json?.mode;
      expect(["public", "confidential-tee-io"]).toContain(tier);
    }
  });

  it("serves canonical /v1/ai/models contract with structured model entries", async () => {
    const res = await httpRequest<ModelsResponse>(`${HANZOD_URL}/v1/ai/models`);
    expect(res.status).toBe(200);
    expect(res.json).toBeTruthy();
    expect(Array.isArray(res.json?.data)).toBe(true);

    for (const model of res.json!.data) {
      expect(typeof model.id).toBe("string");
      expect(model.id.length).toBeGreaterThan(0);
      if (model.object !== undefined) {
        expect(model.object).toBe("model");
      }
    }
  });

  it("enforces fail-closed bearer authentication on privileged /v1/ai/catalog, /v1/reconcile, /v1/node/status, and /v1/chain", async () => {
    for (const protectedPath of [
      "/v1/ai/catalog",
      "/v1/reconcile",
      "/v1/node/status",
      "/v1/chain",
    ]) {
      const noAuth = await httpRequest<{ error?: string }>(`${HANZOD_URL}${protectedPath}`);
      expect(noAuth.status, `${protectedPath} without auth`).toBe(401);
      expect(typeof noAuth.json?.error).toBe("string");

      const badAuth = await httpRequest<{ error?: string }>(`${HANZOD_URL}${protectedPath}`, {
        headers: { authorization: "Bearer invalid-e2e-probe-token" },
      });
      expect(badAuth.status, `${protectedPath} with invalid bearer`).toBe(401);
      expect(typeof badAuth.json?.error).toBe("string");
    }

    if (HANZOD_TOKEN) {
      const catalog = await httpRequest<{ memory_bytes?: number; models?: unknown[] }>(
        `${HANZOD_URL}/v1/ai/catalog`,
        { headers: { authorization: `Bearer ${HANZOD_TOKEN}` } },
      );
      expect(catalog.status).toBe(200);
      expect(Array.isArray(catalog.json?.models)).toBe(true);
    }
  });
});

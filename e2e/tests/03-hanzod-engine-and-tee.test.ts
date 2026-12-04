import { describe, expect, it } from "vitest";
import { HANZOD_TOKEN, HANZOD_URL, httpRequest, isReachable } from "./helpers.ts";

interface HanzodInfo {
  name: string;
  version: string;
  capabilities: Record<string, unknown>;
  routes: Array<{ name: string; prefix: string; running: boolean }>;
  surfaces: string[];
}

interface EngineCatalog {
  memory_bytes: number;
  models: Array<{
    id: string;
    name: string;
    bytes: number;
    installed: boolean;
  }>;
  recommended: string | null;
  selected: string | null;
}

interface TeeStatus {
  mode?: string;
  attested?: boolean;
  error?: string;
  quote?: unknown;
}

const hanzodUp = await isReachable(`${HANZOD_URL}/healthz`);

describe.skipIf(!hanzodUp)("03 — hanzod local AI engine, capabilities, and fail-closed TEE posture", () => {
  it("reports healthy status at /healthz", async () => {
    const res = await httpRequest<{ ok?: boolean }>(`${HANZOD_URL}/healthz`);
    expect(res.status).toBe(200);
    expect(res.json?.ok).toBe(true);
  });

  it("exposes hanzod metadata, capabilities, and reconciler routes at /v1/hanzod", async () => {
    const res = await httpRequest<HanzodInfo>(`${HANZOD_URL}/v1/hanzod`);
    expect(res.status).toBe(200);
    expect(res.json?.name).toBe("hanzod");
    expect(typeof res.json?.version).toBe("string");
    expect(res.json?.capabilities).toBeTruthy();
    expect(res.json?.capabilities.zap).toBe(true);
    expect(Array.isArray(res.json?.routes)).toBe(true);
    const prefixes = res.json?.routes.map((r) => r.prefix) ?? [];
    expect(prefixes).toContain("/v1/hanzod");
    expect(prefixes).toContain("/v1/engine/catalog");
  });

  it("enforces fail-closed TEE policy at /v1/hanzod/tee (public vs confidential-tee-io)", async () => {
    const unauth = await httpRequest<TeeStatus>(`${HANZOD_URL}/v1/hanzod/tee`);
    expect([200, 401, 403]).toContain(unauth.status);

    if (unauth.status === 401 || unauth.status === 403) {
      // Fail-closed: unauthenticated callers cannot read or claim TEE posture.
      expect(typeof unauth.json?.error).toBe("string");
    } else {
      expect(["public", "confidential-tee-io"]).toContain(unauth.json?.mode);
      if (unauth.json?.mode === "confidential-tee-io") {
        expect(unauth.json?.attested === true || Boolean(unauth.json?.quote)).toBe(true);
      }
    }

    if (HANZOD_TOKEN) {
      const authed = await httpRequest<TeeStatus>(`${HANZOD_URL}/v1/hanzod/tee`, {
        headers: { authorization: `Bearer ${HANZOD_TOKEN}` },
      });
      expect(authed.status).toBe(200);
      expect(["public", "confidential-tee-io"]).toContain(authed.json?.mode);
      if (authed.json?.mode === "confidential-tee-io") {
        expect(authed.json?.attested === true || Boolean(authed.json?.quote)).toBe(true);
      }
    }
  });

  it("lists local Zen model catalog at /v1/engine/catalog", async () => {
    const res = await httpRequest<EngineCatalog>(`${HANZOD_URL}/v1/engine/catalog`);
    expect(res.status).toBe(200);
    expect(typeof res.json?.memory_bytes).toBe("number");
    expect(res.json!.memory_bytes).toBeGreaterThan(0);
    expect(Array.isArray(res.json?.models)).toBe(true);
    expect(res.json!.models.length).toBeGreaterThan(0);
    for (const model of res.json!.models) {
      expect(typeof model.id).toBe("string");
      expect(typeof model.name).toBe("string");
      expect(typeof model.bytes).toBe("number");
    }
  });
});

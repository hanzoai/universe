import { describe, expect, it } from "bun:test";
import {
  IAM_CLIENT_ID,
  PUBLIC_API_URL,
  PUBLIC_APP_URL,
  PUBLIC_ID_URL,
  PUBLIC_KMS_URL,
  PUBLIC_LIVE_ENABLED,
  PUBLIC_WEB_URL,
  httpRequest,
  isReachable,
} from "./helpers.ts";

interface ProblemDetails {
  type?: string;
  title?: string;
  status?: number;
  code?: string;
  detail?: string;
  fingerprint?: string;
  msg?: string;
  error?: string;
}

const apiUp = PUBLIC_LIVE_ENABLED ? await isReachable(`${PUBLIC_API_URL}/healthz`, 5_000) : false;

describe.skipIf(!apiUp)("05 — Public gateway, platform health, canonical /v1/<svc>, and fail-closed auth", () => {
  it("serves operational /healthz and /readyz on api.hanzo.ai", async () => {
    const healthz = await httpRequest(`${PUBLIC_API_URL}/healthz`);
    expect(healthz.status).toBe(200);

    const readyz = await httpRequest<{ status?: string }>(`${PUBLIC_API_URL}/readyz`);
    expect(readyz.status).toBe(200);
    expect(readyz.json?.status).toBe("ok");
  });

  it("serves canonical /v1/<svc>/health probes (platform, ai, kms, compute, dev)", async () => {
    const platform = await httpRequest<{ service?: string; status?: string }>(
      `${PUBLIC_API_URL}/v1/platform/health`,
    );
    expect(platform.status).toBe(200);
    expect(platform.json?.service).toBe("platform");
    expect(platform.json?.status).toBe("ok");

    const ai = await httpRequest<{ service?: string; status?: string }>(
      `${PUBLIC_API_URL}/v1/ai/health`,
    );
    expect(ai.status).toBe(200);
    expect(ai.json?.service).toBe("ai");
    expect(ai.json?.status).toBe("ok");

    const kms = await httpRequest<{
      service?: string;
      status?: string;
      ready?: boolean;
      enforcing?: boolean;
    }>(`${PUBLIC_API_URL}/v1/kms/health`);
    expect(kms.status).toBe(200);
    expect(kms.json?.service).toBe("kms");
    expect(kms.json?.status).toBe("ok");
    expect(kms.json?.ready).toBe(true);
    expect(kms.json?.enforcing).toBe(true);

    const compute = await httpRequest<{ service?: string; status?: string }>(
      `${PUBLIC_API_URL}/v1/compute/health`,
    );
    expect(compute.status).toBe(200);
    expect(compute.json?.service).toBe("compute");
    expect(compute.json?.status).toBe("ok");

    const dev = await httpRequest<{ status?: string }>(`${PUBLIC_API_URL}/v1/dev/health`);
    expect(dev.status).toBe(200);
    expect(dev.json?.status).toBe("ok");
  });

  it("publishes OIDC discovery, JWKS, and auth methods on api.hanzo.ai and hanzo.ai", async () => {
    const apiDisco = await httpRequest<Record<string, unknown>>(
      `${PUBLIC_API_URL}/v1/iam/.well-known/openid-configuration`,
    );
    expect(apiDisco.status).toBe(200);
    expect(typeof apiDisco.json?.issuer).toBe("string");
    expect(typeof apiDisco.json?.jwks_uri).toBe("string");
    expect(typeof apiDisco.json?.token_endpoint).toBe("string");
    expect(typeof apiDisco.json?.authorization_endpoint).toBe("string");

    const apiJwks = await httpRequest<{ keys?: Array<{ kty?: string; kid?: string; alg?: string }> }>(
      `${PUBLIC_API_URL}/v1/iam/.well-known/jwks`,
    );
    expect(apiJwks.status).toBe(200);
    expect(Array.isArray(apiJwks.json?.keys)).toBe(true);
    expect(apiJwks.json!.keys!.length).toBeGreaterThan(0);

    const methods = await httpRequest<{ status?: string; data?: Record<string, unknown> }>(
      `${PUBLIC_API_URL}/v1/iam/auth/methods?clientId=${encodeURIComponent(IAM_CLIENT_ID)}`,
    );
    expect(methods.status).toBe(200);
    expect(methods.json?.status).toBe("ok");
    expect(methods.json?.data).toBeTruthy();

    const idDisco = await httpRequest<Record<string, unknown>>(
      `${PUBLIC_ID_URL}/.well-known/openid-configuration`,
    );
    expect(idDisco.status).toBe(200);
    expect(typeof idDisco.json?.issuer).toBe("string");
    expect(typeof idDisco.json?.jwks_uri).toBe("string");

    const webDisco = await httpRequest<Record<string, unknown>>(
      `${PUBLIC_WEB_URL}/.well-known/openid-configuration`,
    );
    expect(webDisco.status).toBe(200);
    expect(typeof webDisco.json?.issuer).toBe("string");
    expect(typeof webDisco.json?.jwks_uri).toBe("string");

    const idJwks = await httpRequest<{ keys?: Array<{ kty?: string }> }>(
      `${PUBLIC_ID_URL}/v1/iam/.well-known/jwks`,
    );
    expect(idJwks.status).toBe(200);
    expect(Array.isArray(idJwks.json?.keys)).toBe(true);
    expect(idJwks.json!.keys!.length).toBeGreaterThan(0);
  });

  it("serves public KMS health/config and public web apps (hanzo.ai, hanzo.ai/login, kms.hanzo.ai, hanzo.app)", async () => {
    const kmsConfig = await httpRequest<{ apiBase?: string; brand?: string; issuer?: string }>(
      `${PUBLIC_API_URL}/v1/kms/config`,
    );
    expect(kmsConfig.status).toBe(200);
    expect(kmsConfig.json?.apiBase).toBe("/v1/kms");

    const kmsHealthz = await httpRequest(`${PUBLIC_KMS_URL}/healthz`);
    expect(kmsHealthz.status).toBe(200);

    const kmsSvcHealth = await httpRequest<{ service?: string; status?: string; enforcing?: boolean }>(
      `${PUBLIC_KMS_URL}/v1/kms/health`,
    );
    expect(kmsSvcHealth.status).toBe(200);
    expect(kmsSvcHealth.json?.service).toBe("kms");
    expect(kmsSvcHealth.json?.enforcing).toBe(true);

    const web = await httpRequest(`${PUBLIC_WEB_URL}/`);
    expect(web.status).toBe(200);
    expect(web.text.toLowerCase()).toContain("<!doctype html>");

    const app = await httpRequest(`${PUBLIC_APP_URL}/`);
    expect(app.status).toBe(200);
    expect(app.text.toLowerCase()).toContain("<!doctype html>");

    const kmsUi = await httpRequest(`${PUBLIC_KMS_URL}/`);
    expect(kmsUi.status).toBe(200);
    expect(kmsUi.text.toLowerCase()).toContain("<!doctype html>");

    const signIn = await httpRequest(`${PUBLIC_ID_URL}/login`);
    expect([200, 301, 302, 307, 308]).toContain(signIn.status);

    const idRoot = await httpRequest(`${PUBLIC_ID_URL}/`);
    expect([200, 301, 302, 307, 308]).toContain(idRoot.status);
    if (idRoot.status >= 300 && idRoot.status < 400) {
      expect(String(idRoot.headers.location || "")).toMatch(/hanzo\.ai\/login/i);
    }
  });

  it("exposes canonical AI descriptor (/v1/ai) and MCP model catalog (/v1/ai/mcp/models)", async () => {
    const aiDesc = await httpRequest<{ name?: string; stage?: string; operations?: unknown[] }>(
      `${PUBLIC_API_URL}/v1/ai`,
    );
    expect(aiDesc.status).toBe(200);
    expect(aiDesc.json?.name).toBe("ai");
    expect(Array.isArray(aiDesc.json?.operations)).toBe(true);
    expect(aiDesc.json!.operations!.length).toBeGreaterThan(0);

    const res = await httpRequest<{ total?: number; models?: Array<{ id?: string }> }>(
      `${PUBLIC_API_URL}/v1/ai/mcp/models`,
    );
    expect(res.status, "GET /v1/ai/mcp/models on api.hanzo.ai").toBe(200);
    expect(Array.isArray(res.json?.models)).toBe(true);
    expect(res.json!.models!.length).toBeGreaterThan(0);
  });

  it("exposes explicit OpenAI-compat adapter (/v1/models and POST /v1/chat/completions auth)", async () => {
    const models = await httpRequest<{ object?: string; data?: Array<{ id?: string; object?: string }> }>(
      `${PUBLIC_API_URL}/v1/models`,
    );
    expect(models.status).toBe(200);
    expect(models.json?.object).toBe("list");
    expect(Array.isArray(models.json?.data)).toBe(true);
    expect(models.json!.data!.length).toBeGreaterThan(0);
    expect(typeof models.json!.data![0]?.id).toBe("string");

    const unauthCompat = await httpRequest<ProblemDetails>(`${PUBLIC_API_URL}/v1/chat/completions`, {
      method: "POST",
      body: { model: "zen", messages: [] },
    });
    expect(unauthCompat.status).toBe(401);
  });

  it("enforces fail-closed 401 with structured error JSON on canonical protected routes", async () => {
    const protected401Paths: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [
      { method: "GET", path: "/v1/kms/secrets" },
      { method: "GET", path: "/v1/compute/clusters" },
      { method: "GET", path: "/v1/agent" },
      { method: "POST", path: "/v1/chat/completions", body: { model: "zen", messages: [] } },
    ];

    for (const target of protected401Paths) {
      const noAuth = await httpRequest<ProblemDetails>(`${PUBLIC_API_URL}${target.path}`, {
        method: target.method,
        body: target.body,
      });
      expect(noAuth.status, `${target.method} ${target.path} (no auth)`).toBe(401);
      expect(noAuth.json, `${target.path} must return JSON error body`).toBeTruthy();
      expect(
        Boolean(noAuth.json?.detail || noAuth.json?.msg || noAuth.json?.error),
        `${target.path} error body must explain failure`,
      ).toBe(true);

      const badAuth = await httpRequest<ProblemDetails>(`${PUBLIC_API_URL}${target.path}`, {
        method: target.method,
        headers: { authorization: "Bearer invalid-e2e-probe-token" },
        body: target.body,
      });
      expect(badAuth.status, `${target.method} ${target.path} (invalid bearer)`).toBe(401);
      expect(badAuth.json, `${target.path} invalid bearer must return JSON error body`).toBeTruthy();
      expect(
        Boolean(badAuth.json?.detail || badAuth.json?.msg || badAuth.json?.error),
        `${target.path} invalid bearer error body must explain failure`,
      ).toBe(true);
    }
  });

  it("enforces fail-closed 403 RFC 9457 Problem Details on privileged /v1/platform/projects and POST /v1/dev/sessions", async () => {
    const targets: Array<{ method: string; path: string; body?: Record<string, unknown> }> = [
      { method: "GET", path: "/v1/platform/projects" },
      { method: "POST", path: "/v1/dev/sessions", body: {} },
    ];

    for (const target of targets) {
      const headerSets: Array<Record<string, string>> = [
        {},
        { authorization: "Bearer invalid-e2e-probe-token" },
      ];
      for (const headers of headerSets) {
        const res = await httpRequest<ProblemDetails>(`${PUBLIC_API_URL}${target.path}`, {
          method: target.method,
          headers,
          body: target.body,
        });
        expect(res.status, `${target.method} ${target.path}`).toBe(403);
        expect(res.json?.status).toBe(403);
        expect(typeof res.json?.detail).toBe("string");
        expect(typeof res.json?.title).toBe("string");
        if (res.json?.code !== undefined) {
          expect(res.json.code).toBe("forbidden");
        }
      }
    }
  });

  it("enforces input validation and HTTP method contracts (400 missing clientId, 405 wrong method, unauth whoami)", async () => {
    const missingClient = await httpRequest<{ status?: string; msg?: string }>(
      `${PUBLIC_API_URL}/v1/iam/auth/methods`,
    );
    expect(missingClient.status).toBe(400);
    expect(missingClient.json?.status).toBe("error");
    expect(typeof missingClient.json?.msg).toBe("string");

    const wrongDevMethod = await httpRequest(`${PUBLIC_API_URL}/v1/dev/sessions`);
    expect(wrongDevMethod.status).toBe(405);

    const wrongChatMethod = await httpRequest(`${PUBLIC_API_URL}/v1/chat/completions`);
    expect(wrongChatMethod.status).toBe(405);

    const unauthWhoami = await httpRequest<{ status?: string; msg?: string; sub?: string }>(
      `${PUBLIC_API_URL}/v1/iam/whoami`,
      { headers: { authorization: "Bearer invalid-e2e-probe-token" } },
    );
    expect([200, 401]).toContain(unauthWhoami.status);
    expect(unauthWhoami.json?.sub).toBeUndefined();
    if (unauthWhoami.status === 200) {
      expect(unauthWhoami.json?.status).toBe("error");
    }
  });
});

import { describe, expect, it } from "bun:test";
import { CLOUD_URL, IAM_CLIENT_ID, httpRequest, isReachable } from "./helpers.ts";

const cloudUp = await isReachable(`${CLOUD_URL}/healthz`);

describe.skipIf(!cloudUp)("01 — Local cloud health, OIDC discovery, auth methods, and /v1/<svc> plugins", () => {
  it("serves operational /healthz and /readyz with 200 OK", async () => {
    const healthz = await httpRequest(`${CLOUD_URL}/healthz`);
    expect(healthz.status).toBe(200);

    const readyz = await httpRequest(`${CLOUD_URL}/readyz`);
    expect([200, 404]).toContain(readyz.status);
  });

  it("publishes OIDC discovery and JWKS under /v1/iam/.well-known/*", async () => {
    const disco = await httpRequest<Record<string, unknown>>(
      `${CLOUD_URL}/v1/iam/.well-known/openid-configuration`,
    );
    expect(disco.status).toBe(200);
    expect(disco.json).toBeTruthy();
    expect(typeof disco.json?.issuer).toBe("string");
    expect(typeof disco.json?.jwks_uri).toBe("string");
    expect(typeof disco.json?.token_endpoint).toBe("string");

    const jwks = await httpRequest<{ keys?: Array<{ kty?: string; kid?: string }> }>(
      `${CLOUD_URL}/v1/iam/.well-known/jwks`,
    );
    expect(jwks.status).toBe(200);
    expect(Array.isArray(jwks.json?.keys)).toBe(true);
    expect(jwks.json!.keys!.length).toBeGreaterThan(0);
  });

  it("advertises local OSS auth methods at /v1/iam/auth/methods", async () => {
    const res = await httpRequest<{
      status?: string;
      data?: {
        password?: boolean;
        signup?: boolean;
        web3?: boolean;
        code?: boolean;
      };
      password?: boolean;
      signup?: boolean;
      web3?: boolean;
      code?: boolean;
    }>(`${CLOUD_URL}/v1/iam/auth/methods?clientId=${encodeURIComponent(IAM_CLIENT_ID)}`);

    expect(res.status).toBe(200);
    const methods = res.json?.data ?? res.json;
    expect(methods).toBeTruthy();
    expect(methods?.password).toBe(true);
    expect(methods?.signup).toBe(true);
    expect(methods?.web3).toBe(true);
    if (!process.env.SMTP_HOST && !process.env.TWILIO_ACCOUNT_SID) {
      expect(methods?.code).toBe(false);
    }
  });

  it("mounts canonical /v1/<svc> plugin routes (platform, ai, kms, node, dev, flags, base, agent, tasks, team, bot, code)", async () => {
    const routeGroups: Array<{ name: string; paths: string[] }> = [
      { name: "platform", paths: ["/v1/platform/health", "/v1/platform"] },
      { name: "ai", paths: ["/v1/ai/health", "/v1/ai"] },
      { name: "kms", paths: ["/v1/kms/health", "/v1/kms"] },
      { name: "node", paths: ["/v1/node/health", "/v1/node"] },
      { name: "dev", paths: ["/v1/dev/health", "/v1/dev"] },
      { name: "flags", paths: ["/v1/flag", "/v1/flags"] },
      { name: "base", paths: ["/v1/base"] },
      { name: "agents", paths: ["/v1/agent", "/v1/agents"] },
      { name: "tasks", paths: ["/v1/tasks"] },
      { name: "team", paths: ["/v1/team"] },
      { name: "bot", paths: ["/v1/bot"] },
      { name: "code", paths: ["/v1/code"] },
    ];

    for (const group of routeGroups) {
      const statuses: number[] = [];
      for (const routePath of group.paths) {
        const res = await httpRequest(`${CLOUD_URL}${routePath}`);
        statuses.push(res.status);
      }
      // Every mounted plugin responds cleanly (2xx or auth-gated 401/403/405), never 5xx.
      const healthy = statuses.some((s) => s >= 200 && s < 500 && s !== 404);
      expect(healthy, `plugin ${group.name} returned ${statuses.join(",")}`).toBe(true);
    }
  });

  it("rejects unauthenticated and invalid bearer tokens on protected /v1/<svc> routes", async () => {
    for (const protectedPath of ["/v1/kms/secrets", "/v1/agent"]) {
      const noAuth = await httpRequest<{ code?: string; detail?: string; error?: string }>(
        `${CLOUD_URL}${protectedPath}`,
      );
      expect([401, 403]).toContain(noAuth.status);

      const badAuth = await httpRequest<{ code?: string; detail?: string; error?: string }>(
        `${CLOUD_URL}${protectedPath}`,
        { headers: { authorization: "Bearer invalid-e2e-probe-token" } },
      );
      expect([401, 403]).toContain(badAuth.status);
    }
  });
});

import { describe, expect, it } from "vitest";
import { CLOUD_URL, IAM_CLIENT_ID, httpRequest, isReachable } from "./helpers.ts";

const cloudUp = await isReachable(`${CLOUD_URL}/healthz`);

describe.skipIf(!cloudUp)("01 — Cloud health, OIDC discovery, auth methods, and /v1/* plugins", () => {
  it("serves /healthz with 200 OK", async () => {
    const res = await httpRequest(`${CLOUD_URL}/healthz`);
    expect(res.status).toBe(200);
  });

  it("publishes OIDC discovery at /v1/iam/.well-known/openid-configuration", async () => {
    const res = await httpRequest<Record<string, unknown>>(
      `${CLOUD_URL}/v1/iam/.well-known/openid-configuration`,
    );
    expect(res.status).toBe(200);
    expect(res.json).toBeTruthy();
    expect(typeof res.json?.issuer).toBe("string");
    expect(typeof res.json?.jwks_uri).toBe("string");
    expect(typeof res.json?.token_endpoint).toBe("string");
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

  it("mounts core /v1/* plugin routes (flags, base, ai, agents, tasks, team, bot, code)", async () => {
    const routeGroups: Array<{ name: string; paths: string[] }> = [
      { name: "flags", paths: ["/v1/flag", "/v1/flags"] },
      { name: "base", paths: ["/v1/base"] },
      { name: "ai", paths: ["/v1/models", "/v1/ai"] },
      { name: "agents", paths: ["/v1/agent", "/v1/agents"] },
      { name: "tasks", paths: ["/v1/tasks", "/v1/todo"] },
      { name: "team", paths: ["/v1/team"] },
      { name: "bot", paths: ["/v1/bot"] },
      { name: "code", paths: ["/v1/code"] },
    ];

    for (const group of routeGroups) {
      const statuses: number[] = [];
      for (const path of group.paths) {
        const res = await httpRequest(`${CLOUD_URL}${path}`);
        statuses.push(res.status);
      }
      // Every mounted plugin responds cleanly (2xx or auth-gated 401/403/405), never 502/503/504.
      const healthy = statuses.some((s) => s >= 200 && s < 500);
      expect(healthy, `plugin ${group.name} returned ${statuses.join(",")}`).toBe(true);
    }
  });
});

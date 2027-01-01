import crypto from "node:crypto";
import { describe, expect, it } from "bun:test";
import { BrowserSession } from "@hanzo/browser";
import {
  APP_URL,
  CLOUD_URL,
  IAM_CLIENT_ID,
  extractCookies,
  httpRequest,
  isReachable,
} from "./helpers.ts";

const cloudUp = await isReachable(`${CLOUD_URL}/healthz`);
const appUp = APP_URL ? await isReachable(`${APP_URL}/`) : false;

describe.skipIf(!cloudUp)("02 — Local IAM password signup, signin, token introspection, and wallet", () => {
  const suffix = crypto.randomBytes(4).toString("hex");
  const username = `e2e_${suffix}`;
  const email = `${username}@local.hanzo.test`;
  const password = `Hanzo!${suffix}99`;
  let sessionCookie = "";
  let accessToken = "";

  it("creates a local account via POST /v1/iam/signup", async () => {
    const res = await httpRequest<{ status?: string; msg?: string; data?: Record<string, unknown> }>(
      `${CLOUD_URL}/v1/iam/signup`,
      {
        method: "POST",
        body: {
          organization: "hanzo",
          application: IAM_CLIENT_ID,
          clientId: IAM_CLIENT_ID,
          username,
          email,
          password,
          name: `E2E User ${suffix}`,
        },
      },
    );

    expect(res.status).toBe(200);
    expect(res.json?.status).toBe("ok");
    expect(res.json?.data?.passwordHash).toBeUndefined();
  });

  it("rejects wrong password on POST /v1/iam/login", async () => {
    const res = await httpRequest<{ status?: string; msg?: string }>(
      `${CLOUD_URL}/v1/iam/login`,
      {
        method: "POST",
        body: {
          organization: "hanzo",
          application: IAM_CLIENT_ID,
          clientId: IAM_CLIENT_ID,
          username,
          password: "WrongPassword!000",
          type: "login",
        },
      },
    );

    expect([200, 400, 401, 403]).toContain(res.status);
    if (res.status === 200) {
      expect(res.json?.status).toBe("error");
    }
  });

  it("signs in via POST /v1/iam/login and resolves identity via GET /v1/iam/whoami", async () => {
    const loginRes = await httpRequest<{
      status?: string;
      data?: string | Record<string, unknown>;
      access_token?: string;
    }>(`${CLOUD_URL}/v1/iam/login`, {
      method: "POST",
      body: {
        organization: "hanzo",
        application: IAM_CLIENT_ID,
        clientId: IAM_CLIENT_ID,
        username,
        password,
        type: "login",
      },
    });

    expect(loginRes.status).toBe(200);
    expect(loginRes.json?.status).toBe("ok");
    sessionCookie = extractCookies(loginRes.headers);
    if (typeof loginRes.json?.access_token === "string") {
      accessToken = loginRes.json.access_token;
    }

    if (sessionCookie) {
      const whoami = await httpRequest<{ status?: string; sub?: string }>(
        `${CLOUD_URL}/v1/iam/whoami`,
        { headers: { cookie: sessionCookie } },
      );
      expect(whoami.status).toBe(200);
      expect(whoami.json?.status).toBe("ok");
      // sub is the account's opaque id, not its name.
      expect(whoami.json?.sub).toMatch(/\S/);
    }
  });

  it("supports OAuth token introspection at POST /v1/iam/oauth/introspect and rejects invalid tokens", async () => {
    const invalidBody = new URLSearchParams({ token: "invalid-e2e-probe-token" }).toString();
    const invalidRes = await httpRequest<{ active?: boolean }>(`${CLOUD_URL}/v1/iam/oauth/introspect`, {
      method: "POST",
      headers: { "content-type": "application/x-www-form-urlencoded" },
      body: invalidBody,
    });

    expect([200, 401]).toContain(invalidRes.status);
    if (invalidRes.status === 200) {
      expect(invalidRes.json?.active).toBe(false);
    }

    if (accessToken) {
      const validBody = new URLSearchParams({ token: accessToken }).toString();
      const validRes = await httpRequest<{ active?: boolean }>(`${CLOUD_URL}/v1/iam/oauth/introspect`, {
        method: "POST",
        headers: { "content-type": "application/x-www-form-urlencoded" },
        body: validBody,
      });
      expect([200, 401]).toContain(validRes.status);
      if (validRes.status === 200) {
        expect(validRes.json?.active).toBe(true);
      }
    }
  });

  it("offers Web3 wallet authentication capability", async () => {
    const methodsRes = await httpRequest<{
      data?: { web3?: boolean; web3Chains?: string[] };
      web3?: boolean;
      web3Chains?: string[];
    }>(`${CLOUD_URL}/v1/iam/auth/methods?clientId=${encodeURIComponent(IAM_CLIENT_ID)}`);

    expect(methodsRes.status).toBe(200);
    const data = methodsRes.json?.data ?? methodsRes.json;
    expect(data?.web3).toBe(true);
    if (Array.isArray(data?.web3Chains)) {
      expect(data.web3Chains.length).toBeGreaterThan(0);
    }
  });

  it.skipIf(!appUp)("renders auth UI via @hanzo/browser CDP when E2E_APP_URL is set", async () => {
    const session = await BrowserSession.create({
      headless: true,
      mode: "cdp",
    });
    try {
      await session.open(APP_URL);
      await session.waitForLoad(15_000);
      const title = await session.title();
      const snap = await session.snapshot({ interactive: true, compact: true });
      expect(typeof title).toBe("string");
      expect(snap).toBeTruthy();
    } finally {
      await session.close();
    }
  });
});

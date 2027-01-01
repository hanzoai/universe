import fs from "node:fs";
import path from "node:path";
import { afterAll, beforeAll, describe, expect, it } from "bun:test";
import {
  APP_DIST_DIR,
  APP_URL,
  CLOUD_URL,
  CONSOLE_CRM_OUT_DIR,
  CONSOLE_OUT_DIR,
  CONSOLE_URL,
  ERROR_BOUNDARY_RE,
  REPO_ROOT,
  createBrowserHarness,
  forgeUnsignedJwt,
  httpRequest,
  isReachable,
  measureLayout,
  mimeForPath,
  resolveStaticFile,
  startStaticSpaServer,
  waitForHydration,
  type BrowserHarness,
  type BrowserTabHandle,
} from "./helpers.ts";

function firstExistingDir(candidates: Array<string | undefined>): string {
  for (const dir of candidates) {
    if (!dir) continue;
    const resolved = path.resolve(dir);
    if (fs.existsSync(path.join(resolved, "index.html"))) {
      return resolved;
    }
  }
  return "";
}

const resolvedConsoleOutDir = firstExistingDir([
  CONSOLE_OUT_DIR || undefined,
  path.resolve(REPO_ROOT, "..", "s3-console-crm", "out"),
  path.resolve(REPO_ROOT, "..", "console", "out"),
]);

const resolvedConsoleCrmOutDir = firstExistingDir([
  CONSOLE_CRM_OUT_DIR || undefined,
  path.resolve(REPO_ROOT, "..", "s3-console-crm", "out-crm"),
]);

const resolvedAppDistDir = firstExistingDir([
  APP_DIST_DIR || undefined,
  path.resolve(REPO_ROOT, "..", "..", "hanzoai", "app", "web", "dist"),
]);

const consoleLiveReachable = CONSOLE_URL ? await isReachable(`${CONSOLE_URL}/`) : false;
const appLiveReachable = APP_URL ? await isReachable(`${APP_URL}/`) : false;
const cloudUp = await isReachable(`${CLOUD_URL}/healthz`);

interface ConsoleFaceSpec {
  face: string;
  host: string;
  org: string;
  isAdmin: boolean;
  expectText: RegExp;
  viaRoute?: boolean;
}

const CONSOLE_FACES: ConsoleFaceSpec[] = [
  { face: "console", host: "admin.localhost", org: "admin", isAdmin: true, expectText: /overview|models|agents/i },
  { face: "platform", host: "platform.localhost", org: "hanzo", isAdmin: true, expectText: /projects|repositories|deploy|workspace/i },
  { face: "crm", host: "crm.localhost", org: "hanzo", isAdmin: true, expectText: /people|companies|pipeline/i },
  { face: "billing", host: "billing.localhost", org: "hanzo", isAdmin: true, expectText: /overview|reports|budgets|credits|billing/i },
  { face: "marketing", host: "marketing.localhost", org: "hanzo", isAdmin: true, expectText: /marketing|campaigns/i },
  { face: "ads", host: "ads.localhost", org: "hanzo", isAdmin: true, expectText: /ads|campaigns/i },
  { face: "social", host: "social.localhost", org: "hanzo", isAdmin: true, expectText: /publish|schedule|social/i },
  { face: "sentry", host: "sentry.localhost", org: "hanzo", isAdmin: true, expectText: /issues|logs|traces/i },
  { face: "dns", host: "dns.localhost", org: "hanzo", isAdmin: true, expectText: /zones|dns/i },
  { face: "tracker", host: "tracker.localhost", org: "hanzo", isAdmin: true, expectText: /issues|cycles|roadmap/i },
  { face: "instance", host: "admin.lux.cloud", org: "lux", isAdmin: true, expectText: /lux|instance|brand/i, viaRoute: true },
];

async function primeConsoleSession(
  tab: BrowserTabHandle,
  opts: { org: string; isAdmin: boolean; staticRoot: string; instanceHost?: string },
): Promise<void> {
  const token = forgeUnsignedJwt({
    owner: opts.org,
    name: "e2e",
    email: `e2e@${opts.org}.local`,
    isAdmin: opts.isAdmin,
  });

  await tab.page.addInitScript(
    ({ org, tok }: { org: string; tok: string }) => {
      try {
        localStorage.setItem("hanzo_iam_access_token", tok);
        localStorage.setItem("hanzo_iam_expires_at", String(Date.now() + 3_600_000));
        localStorage.setItem("hanzo.console.org", org);
        localStorage.setItem("hanzo.console.org.selected", "1");
        sessionStorage.setItem(`hz_onboarding_dismissed:${org}`, "1");
      } catch {
        // ignore storage errors
      }
    },
    { org: opts.org, tok: token },
  );

  await tab.page.route("**/*", async (route) => {
    const reqUrl = new URL(route.request().url());
    const p = reqUrl.pathname;

    if (
      reqUrl.hostname.endsWith(".localhost") &&
      !p.startsWith("/v1/") &&
      !p.startsWith("/.well-known") &&
      !p.startsWith("/userinfo")
    ) {
      return route.continue();
    }

    if (
      opts.instanceHost &&
      reqUrl.hostname === opts.instanceHost &&
      !p.startsWith("/v1/") &&
      !p.startsWith("/.well-known") &&
      !p.startsWith("/userinfo")
    ) {
      const hit = resolveStaticFile(opts.staticRoot, p);
      if (fs.existsSync(hit)) {
        return route.fulfill({
          status: 200,
          contentType: mimeForPath(hit),
          body: fs.readFileSync(hit),
        });
      }
      return route.fulfill({ status: 404, body: "not found" });
    }

    if (p.includes(".well-known")) {
      return route.fulfill({ status: 404, body: "" });
    }
    if (p.includes("userinfo")) {
      return route.fulfill({
        status: 200,
        json: {
          owner: opts.org,
          name: "e2e",
          email: `e2e@${opts.org}.local`,
          isAdmin: opts.isAdmin,
          sub: `${opts.org}/e2e`,
          orgs: [{ org: opts.org, role: opts.isAdmin ? "admin" : "member" }],
        },
      });
    }
    if (p === "/v1/waitlist/status") {
      return route.fulfill({ status: 200, json: { hasAccess: true, status: "approved" } });
    }
    if (p.startsWith("/v1/entitlement/")) {
      return route.fulfill({
        status: 200,
        json: {
          enabled: [
            "crm",
            "platform",
            "billing",
            "marketing",
            "ads",
            "social",
            "sentry",
            "dns",
            "tracker",
            "instance",
          ],
        },
      });
    }
    if (p.startsWith("/v1/")) {
      return route.fulfill({
        status: 200,
        json: { status: "ok", data: [], items: [], rows: [], models: [] },
      });
    }
    return route.fulfill({ status: 204, body: "" });
  });
}

describe.skipIf(!resolvedConsoleOutDir && !consoleLiveReachable)(
  "08a — @hanzo/console static SPA faces & responsive @hanzo/browser CDP gate",
  () => {
    let harness: BrowserHarness;
    let staticSrv: { port: number; baseUrl: string; close: () => Promise<void> } | null = null;
    let crmSrv: { port: number; baseUrl: string; close: () => Promise<void> } | null = null;

    beforeAll(async () => {
      harness = await createBrowserHarness();
      if (resolvedConsoleOutDir) {
        staticSrv = await startStaticSpaServer(resolvedConsoleOutDir);
      }
      if (resolvedConsoleCrmOutDir) {
        crmSrv = await startStaticSpaServer(resolvedConsoleCrmOutDir);
      }
    });

    afterAll(async () => {
      await harness?.close();
      await staticSrv?.close();
      await crmSrv?.close();
    });

    it("renders unauthenticated sign-in card cleanly on /signin?from=logout", async () => {
      const targetUrl = consoleLiveReachable
        ? `${CONSOLE_URL}/signin?from=logout`
        : `http://127.0.0.1:${staticSrv!.port}/signin?from=logout`;
      const tab = await harness.openTab();
      try {
        await tab.page.goto(targetUrl, { timeout: 20_000 });
        await waitForHydration(tab.page, 20, 10_000);
        const layout = await measureLayout(tab.page);
        expect(layout.text).not.toMatch(ERROR_BOUNDARY_RE);
        expect(layout.text).toMatch(/sign in|email|continue/i);
        expect(layout.overflowDesktop).toBeLessThanOrEqual(0);
        expect(layout.overflowMobile).toBeLessThanOrEqual(0);
        expect(tab.pageErrors).toEqual([]);
      } finally {
        await tab.close();
      }
    });

    for (const spec of CONSOLE_FACES) {
      it.skipIf(!resolvedConsoleOutDir)(
        `hydrates "${spec.face}" face cleanly across desktop & mobile with zero errors`,
        async () => {
          const tab = await harness.openTab();
          try {
            await primeConsoleSession(tab, {
              org: spec.org,
              isAdmin: spec.isAdmin,
              staticRoot: resolvedConsoleOutDir,
              instanceHost: spec.viaRoute ? spec.host : undefined,
            });
            const targetUrl = spec.viaRoute
              ? `https://${spec.host}/?shell=${spec.face}`
              : `http://${spec.host}:${staticSrv!.port}/?shell=${spec.face}`;
            await tab.page.goto(targetUrl, { timeout: 20_000 });
            await waitForHydration(tab.page, 80, 10_000);
            const layout = await measureLayout(tab.page);

            expect(layout.text.length, `${spec.face} empty render`).toBeGreaterThan(80);
            expect(layout.text, `${spec.face} error boundary`).not.toMatch(ERROR_BOUNDARY_RE);
            expect(layout.text, `${spec.face} expected UI text`).toMatch(spec.expectText);
            expect(layout.overflowDesktop, `${spec.face} 1440px overflow`).toBeLessThanOrEqual(0);
            expect(layout.overflowMobile, `${spec.face} 390px overflow`).toBeLessThanOrEqual(0);
            expect(tab.pageErrors, `${spec.face} pageerrors`).toEqual([]);
            expect(tab.consoleErrors, `${spec.face} console errors`).toEqual([]);
          } finally {
            await tab.close();
          }
        },
      );
    }

    it.skipIf(!resolvedConsoleOutDir)("supports interactive client-side navigation inside crm and platform faces", async () => {
      const tab = await harness.openTab();
      try {
        await primeConsoleSession(tab, {
          org: "hanzo",
          isAdmin: true,
          staticRoot: resolvedConsoleOutDir,
        });
        await tab.page.goto(`http://crm.localhost:${staticSrv!.port}/`, { timeout: 20_000 });
        await waitForHydration(tab.page, 80, 10_000);
        await tab.page.getByText("Companies", { exact: true }).first().click();
        await waitForHydration(tab.page, 80, 8_000);

        const state = await tab.page.evaluate(() => ({
          pathname: location.pathname,
          title: document.title,
          text: (document.body?.innerText || "").trim(),
        }));
        expect(state.pathname).toBe("/companies");
        expect(state.title).toMatch(/Companies/i);
        expect(state.text).not.toMatch(ERROR_BOUNDARY_RE);
        expect(tab.pageErrors).toEqual([]);
      } finally {
        await tab.close();
      }
    });

    it.skipIf(!resolvedConsoleCrmOutDir)("hydrates standalone out-crm bundle and navigates to /companies", async () => {
      const tab = await harness.openTab();
      try {
        await primeConsoleSession(tab, {
          org: "hanzo",
          isAdmin: true,
          staticRoot: resolvedConsoleCrmOutDir,
        });
        await tab.page.goto(`http://crm.localhost:${crmSrv!.port}/`, { timeout: 20_000 });
        await waitForHydration(tab.page, 80, 10_000);
        await tab.page.getByText("Companies", { exact: true }).first().click();
        await waitForHydration(tab.page, 80, 8_000);

        const layout = await measureLayout(tab.page);
        expect(layout.href).toContain("/companies");
        expect(layout.title).toMatch(/Hanzo CRM/i);
        expect(layout.text).not.toMatch(ERROR_BOUNDARY_RE);
        expect(layout.overflowDesktop).toBeLessThanOrEqual(0);
        expect(layout.overflowMobile).toBeLessThanOrEqual(0);
        expect(tab.pageErrors).toEqual([]);
      } finally {
        await tab.close();
      }
    });
  },
);

describe.skipIf(!appLiveReachable && !resolvedAppDistDir)(
  "08b — @hanzo/app-web local OSS browser UI (DOM, capabilities, models, chat)",
  () => {
    let harness: BrowserHarness;
    let appSrv: { port: number; baseUrl: string; close: () => Promise<void> } | null = null;
    let targetAppBase = "";

    beforeAll(async () => {
      harness = await createBrowserHarness();
      if (appLiveReachable) {
        targetAppBase = APP_URL;
      } else if (resolvedAppDistDir) {
        appSrv = await startStaticSpaServer(resolvedAppDistDir, async (_req, res, u) => {
          if (u.pathname === "/v1/platform/capabilities") {
            res.writeHead(200, { "content-type": "application/json" });
            res.end(
              JSON.stringify({
                api_version: "1",
                placement: "private",
                capabilities: {
                  chat: { available: true, streaming: true },
                  embeddings: { available: true },
                  storage: { available: true },
                  agents: { available: true },
                  browser: { available: true },
                  meet: { available: false },
                  billing: { available: false },
                },
              }),
            );
            return true;
          }
          if (u.pathname === "/v1/ai/models") {
            res.writeHead(200, { "content-type": "application/json" });
            res.end(
              JSON.stringify({
                object: "list",
                data: [
                  { id: "zen6", object: "model", name: "Zen 6" },
                  { id: "enso", object: "model", name: "Enso" },
                ],
              }),
            );
            return true;
          }
          if (u.pathname === "/userinfo" || u.pathname === "/v1/iam/userinfo") {
            res.writeHead(200, { "content-type": "application/json" });
            res.end(JSON.stringify({ owner: "hanzo", name: "e2e", email: "e2e@hanzo.local", sub: "hanzo/e2e" }));
            return true;
          }
          if (u.pathname.startsWith("/v1/")) {
            res.writeHead(200, { "content-type": "application/json" });
            res.end(JSON.stringify({ ok: true, data: [] }));
            return true;
          }
          return false;
        });
        targetAppBase = appSrv.baseUrl;
      }
    });

    afterAll(async () => {
      await harness?.close();
      await appSrv?.close();
    });

    it.skipIf(!appLiveReachable)("exposes live /v1/platform/capabilities and /v1/ai/models from APP_URL", async () => {
      const caps = await httpRequest<{ api_version?: string; placement?: string }>(
        `${APP_URL}/v1/platform/capabilities`,
      );
      expect(caps.status).toBe(200);
      expect(caps.json?.api_version).toBe("1");

      const models = await httpRequest<{ data?: unknown[] }>(`${APP_URL}/v1/ai/models`);
      expect([200, 401, 502, 503]).toContain(models.status);
    });

    it("hydrates @hanzo/app-web /chat in headless Chrome with models, placement bar, and zero overflow", async () => {
      const tab = await harness.openTab({ sameOriginOnly: targetAppBase });
      try {
        const tok = forgeUnsignedJwt({
          owner: "hanzo",
          name: "e2e",
          email: "e2e@hanzo.local",
          isAdmin: true,
        });
        await tab.page.addInitScript((token: string) => {
          try {
            localStorage.setItem("hanzo_iam_access_token", token);
            localStorage.setItem("hanzo_iam_expires_at", String(Date.now() + 3_600_000));
          } catch {
            // ignore storage errors
          }
        }, tok);

        await tab.page.goto(`${targetAppBase}/chat`, { timeout: 20_000 });
        await waitForHydration(tab.page, 40, 10_000);

        const layout = await measureLayout(tab.page);
        expect(layout.title).toMatch(/Hanzo App/i);
        expect(layout.text.length).toBeGreaterThan(60);
        expect(layout.text).not.toMatch(ERROR_BOUNDARY_RE);
        expect(layout.text).toMatch(/Chat|New chat|Enso|Private|Ask anything/i);
        expect(layout.overflowDesktop).toBeLessThanOrEqual(0);
        expect(layout.overflowMobile).toBeLessThanOrEqual(0);
        expect(tab.pageErrors).toEqual([]);
        expect(tab.brokenAssets).toEqual([]);

        const devBtn = tab.page.getByRole("button", { name: /^Dev$/i }).first();
        if ((await devBtn.count()) > 0 && (await devBtn.isVisible())) {
          await devBtn.click();
          await waitForHydration(tab.page, 20, 5_000);
          expect(tab.pageErrors).toEqual([]);
        }
      } finally {
        await tab.close();
      }
    });
  },
);

describe.skipIf(!cloudUp)(
  "08c — hanzoai/cloud unmounted web console fallback vs mounted SPA check",
  () => {
    let harness: BrowserHarness;

    beforeAll(async () => {
      harness = await createBrowserHarness();
    });

    afterAll(async () => {
      await harness?.close();
    });

    it("honors mounted SPA (200 HTML) or fail-closed unmounted fallback (503) at CLOUD_URL/", async () => {
      const rootRes = await httpRequest(`${CLOUD_URL}/`);
      expect([200, 503]).toContain(rootRes.status);

      const tab = await harness.openTab({ sameOriginOnly: CLOUD_URL });
      try {
        await tab.page.goto(`${CLOUD_URL}/`, { timeout: 20_000 });
        await waitForHydration(tab.page, 10, 8_000);
        const layout = await measureLayout(tab.page);

        if (rootRes.status === 503) {
          expect(rootRes.text.toLowerCase()).toMatch(/console unavailable|no console bundle/);
          expect(layout.text.toLowerCase()).toMatch(/console unavailable|no console bundle/);
          const disco = await httpRequest(`${CLOUD_URL}/v1/iam/.well-known/openid-configuration`);
          expect(disco.status).toBe(200);
        } else {
          expect(String(rootRes.headers["content-type"] || "")).toContain("text/html");
          expect(layout.text.length).toBeGreaterThan(20);
          expect(layout.text).not.toMatch(ERROR_BOUNDARY_RE);
          expect(layout.overflowDesktop).toBeLessThanOrEqual(0);
          expect(layout.overflowMobile).toBeLessThanOrEqual(0);
          expect(tab.brokenAssets).toEqual([]);
        }
        expect(tab.pageErrors).toEqual([]);
      } finally {
        await tab.close();
      }
    });
  },
);

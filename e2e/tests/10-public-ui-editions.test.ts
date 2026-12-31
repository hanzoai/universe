import { afterAll, beforeAll, describe, expect, it } from "bun:test";
import {
  ERROR_BOUNDARY_RE,
  PUBLIC_LIVE_ENABLED,
  createBrowserHarness,
  measureLayout,
  waitForHydration,
  type BrowserHarness,
} from "./helpers.ts";

interface PublicSurfaceSpec {
  name: string;
  url: string;
  expectText: RegExp;
  expectFinalUrl?: RegExp;
  minTextLen?: number;
}

const PRODUCTION_SURFACES: PublicSurfaceSpec[] = [
  {
    name: "hanzo.ai home",
    url: "https://hanzo.ai/",
    expectText: /hanzo|sign in|intelligence|products/i,
    minTextLen: 200,
  },
  {
    name: "hanzo.ai login",
    url: "https://hanzo.ai/login",
    expectText: /sign in|create account|continue with google|github/i,
    minTextLen: 80,
  },
  {
    name: "platform.hanzo.ai",
    url: "https://platform.hanzo.ai/",
    expectText: /hanzo platform|deploy|enso|zen/i,
    minTextLen: 150,
  },
  {
    name: "hanzo.app",
    url: "https://hanzo.app/",
    expectText: /hanzo|models|download|local ai/i,
    minTextLen: 100,
  },
  {
    name: "hanzo.app/crm",
    url: "https://hanzo.app/crm",
    expectText: /hanzo crm|sales|founders|crm/i,
    minTextLen: 80,
  },
  {
    name: "crm.hanzo.ai",
    url: "https://crm.hanzo.ai/",
    expectText: /sign in|crm\.hanzo\.ai|continue/i,
    expectFinalUrl: /^https:\/\/hanzo\.ai\/login/i,
    minTextLen: 80,
  },
  {
    name: "oss.hanzo.ai",
    url: "https://oss.hanzo.ai/",
    expectText: /hanzo oss|open-source|deploy/i,
    minTextLen: 150,
  },
  {
    name: "docs.hanzo.ai",
    url: "https://docs.hanzo.ai/",
    expectText: /hanzo docs|documentation|quickstart/i,
    minTextLen: 150,
  },
  {
    name: "status.hanzo.ai",
    url: "https://status.hanzo.ai/",
    expectText: /status|operational/i,
    minTextLen: 100,
  },
  {
    name: "hanzo.chat",
    url: "https://hanzo.chat/",
    expectText: /hanzo|models|chat|download/i,
    minTextLen: 100,
  },
];

const WHITE_LABEL_EDITIONS: PublicSurfaceSpec[] = [
  {
    name: "lux.id",
    url: "https://lux.id",
    expectText: /sign in|continue/i,
    expectFinalUrl: /^https:\/\/hanzo\.ai\/login/i,
    minTextLen: 80,
  },
  {
    name: "lux.cloud",
    url: "https://lux.cloud",
    expectText: /lux cloud|blockchain|infrastructure/i,
    minTextLen: 100,
  },
  {
    name: "explore.lux.network",
    url: "https://explore.lux.network",
    expectText: /lux explorer|blocks|transactions|mainnet/i,
    minTextLen: 100,
  },
  {
    name: "lux.exchange",
    url: "https://lux.exchange",
    expectText: /swap|lux|explore|trade|pool/i,
    minTextLen: 100,
  },
  {
    name: "zoolabs.id",
    url: "https://zoolabs.id",
    expectText: /sign in|continue/i,
    expectFinalUrl: /^https:\/\/hanzo\.ai\/login/i,
    minTextLen: 80,
  },
  {
    name: "zoo.ngo",
    url: "https://zoo.ngo",
    expectText: /zoo|research|foundation|open ai/i,
    minTextLen: 150,
  },
  {
    name: "pars.id",
    url: "https://pars.id",
    expectText: /sign in|continue/i,
    expectFinalUrl: /^https:\/\/hanzo\.ai\/login/i,
    minTextLen: 80,
  },
  {
    name: "zenlm.io",
    url: "https://zenlm.io",
    expectText: /zen lm|zen|models|benchmarks/i,
    minTextLen: 150,
  },
];

describe.skipIf(!PUBLIC_LIVE_ENABLED)(
  "09 — Public Cloud, Marketplace & White-Label UI Editions (@hanzo/browser read-only CDP)",
  () => {
    let harness: BrowserHarness;

    beforeAll(async () => {
      harness = await createBrowserHarness();
    });

    afterAll(async () => {
      await harness?.close();
    });

    async function assertSurfaceHealthy(spec: PublicSurfaceSpec): Promise<void> {
      const tab = await harness.openTab();
      try {
        await tab.page.goto(spec.url, { timeout: 25_000 });
        await waitForHydration(tab.page, spec.minTextLen ?? 80, 15_000, spec.expectFinalUrl);
        const layout = await measureLayout(tab.page);
        const finalOrigin = new URL(layout.href).origin;
        const sameOriginBroken = tab.brokenAssets.filter((entry) =>
          entry.includes(finalOrigin),
        );

        expect(layout.text.length, `${spec.name} hydrated text length`).toBeGreaterThanOrEqual(
          spec.minTextLen ?? 80,
        );
        expect(layout.text, `${spec.name} error boundary`).not.toMatch(ERROR_BOUNDARY_RE);
        expect(layout.text, `${spec.name} expected content`).toMatch(spec.expectText);
        if (spec.expectFinalUrl) {
          expect(layout.href, `${spec.name} final URL`).toMatch(spec.expectFinalUrl);
        }
        expect(layout.overflowDesktop, `${spec.name} 1440px overflow`).toBeLessThanOrEqual(0);
        expect(layout.overflowMobile, `${spec.name} 390px overflow`).toBeLessThanOrEqual(0);
        expect(sameOriginBroken, `${spec.name} broken same-origin assets`).toEqual([]);
        expect(tab.pageErrors, `${spec.name} uncaught pageerrors`).toEqual([]);
        expect(tab.consoleErrors, `${spec.name} console errors`).toEqual([]);
      } finally {
        await tab.close();
      }
    }

    describe("Production Cloud & Marketplace surfaces", () => {
      for (const spec of PRODUCTION_SURFACES) {
        it(`renders ${spec.name} cleanly across 1440px and 390px viewports`, async () => {
          await assertSurfaceHealthy(spec);
        });
      }

      it("filters oss.hanzo.ai catalog for postgres and exposes platform.hanzo.ai deploy CTA", async () => {
        const tab = await harness.openTab({ sameOriginOnly: "https://oss.hanzo.ai" });
        try {
          await tab.page.goto("https://oss.hanzo.ai/", { timeout: 25_000 });
          await waitForHydration(tab.page, 150, 12_000);

          const searchInput = tab.page.locator('input[type="search"]').first();
          await searchInput.waitFor({ state: "visible", timeout: 8_000 });
          await searchInput.fill("postgres");

          await tab.page.evaluate(() =>
            new Promise<void>((resolve) => {
              const check = () => /postgres/i.test(document.body?.innerText || "");
              if (check()) return resolve();
              const obs = new MutationObserver(() => {
                if (check()) {
                  obs.disconnect();
                  resolve();
                }
              });
              obs.observe(document.body, { childList: true, subtree: true, characterData: true });
              setTimeout(() => {
                obs.disconnect();
                resolve();
              }, 3_000);
            }),
          );

          const result = await tab.page.evaluate(() => ({
            matches: (document.body?.innerText || "").match(/postgres/gi)?.length || 0,
            deployLinks: Array.from(
              document.querySelectorAll('a[href*="platform.hanzo.ai"]'),
            ).map((a) => a.getAttribute("href") || ""),
          }));
          expect(result.matches).toBeGreaterThan(0);
          expect(result.deployLinks.length).toBeGreaterThan(0);
          expect(result.deployLinks.some((h) => h.includes("platform.hanzo.ai"))).toBe(true);
          expect(tab.pageErrors).toEqual([]);
        } finally {
          await tab.close();
        }
      });

      it("renders docs.hanzo.ai with interactive search/ask input", async () => {
        const tab = await harness.openTab({ sameOriginOnly: "https://docs.hanzo.ai" });
        try {
          await tab.page.goto("https://docs.hanzo.ai/", { timeout: 25_000 });
          await waitForHydration(tab.page, 150, 12_000);

          const trigger = tab.page.locator("button").getByText("Search or ask AI", { exact: false }).first();
          if ((await trigger.count()) > 0 && (await trigger.isVisible())) {
            await trigger.click();
          }

          const input = tab.page.locator("input").first();
          await input.waitFor({ state: "visible", timeout: 8_000 });
          await input.fill("quickstart");
          expect(await input.inputValue()).toBe("quickstart");
          expect(tab.pageErrors).toEqual([]);
        } finally {
          await tab.close();
        }
      });
    });

    describe("White-label / OSS Network Editions", () => {
      for (const spec of WHITE_LABEL_EDITIONS) {
        it(`renders ${spec.name} cleanly across 1440px and 390px viewports`, async () => {
          await assertSurfaceHealthy(spec);
        });
      }
    });
  },
);

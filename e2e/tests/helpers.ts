import fs from "node:fs";
import http from "node:http";
import https from "node:https";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { BrowserSession, Page, type CdpConnection } from "@hanzo/browser";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
export const REPO_ROOT = path.resolve(__dirname, "../..");

export const CLOUD_URL = (process.env.E2E_CLOUD_URL || "http://127.0.0.1:8080").replace(/\/+$/, "");
export const HANZOD_URL = (process.env.E2E_HANZOD_URL || "http://127.0.0.1:3690").replace(/\/+$/, "");
export const APP_URL = (process.env.E2E_APP_URL || "").replace(/\/+$/, "");
export const APP_DIST_DIR = process.env.E2E_APP_DIST_DIR || "";
export const CONSOLE_URL = (process.env.E2E_CONSOLE_URL || "").replace(/\/+$/, "");
export const CONSOLE_OUT_DIR = process.env.E2E_CONSOLE_OUT_DIR || "";
export const CONSOLE_CRM_OUT_DIR = process.env.E2E_CONSOLE_CRM_OUT_DIR || "";
export const IAM_CLIENT_ID = process.env.E2E_IAM_CLIENT_ID || "hanzo-app";
export const HANZOD_TOKEN = process.env.E2E_HANZOD_TOKEN || process.env.HANZOD_TOKEN || "";

export const PUBLIC_API_URL = (process.env.E2E_PUBLIC_API_URL || "https://api.hanzo.ai").replace(/\/+$/, "");
export const PUBLIC_WEB_URL = (process.env.E2E_PUBLIC_WEB_URL || "https://hanzo.ai").replace(/\/+$/, "");
export const PUBLIC_ID_URL = (process.env.E2E_PUBLIC_ID_URL || "https://hanzo.ai").replace(/\/+$/, "");
export const PUBLIC_KMS_URL = (process.env.E2E_PUBLIC_KMS_URL || "https://kms.hanzo.ai").replace(/\/+$/, "");
export const PUBLIC_APP_URL = (process.env.E2E_PUBLIC_APP_URL || "https://hanzo.app").replace(/\/+$/, "");
export const PUBLIC_LIVE_ENABLED = process.env.E2E_PUBLIC !== "0";

export interface HttpResponse<T = unknown> {
  status: number;
  headers: http.IncomingHttpHeaders;
  text: string;
  json: T | null;
}

export interface JsonRpcResponse<T = unknown> {
  jsonrpc?: string;
  id?: number | string | null;
  result?: T;
  error?: { code?: number; message?: string; data?: unknown };
}

/**
 * Direct HTTP/HTTPS client over node:http(s) so loopback targets
 * (127.0.0.1 / localhost) bypass ambient HTTP_PROXY variables.
 */
export function httpRequest<T = unknown>(
  url: string,
  opts: {
    method?: string;
    headers?: Record<string, string>;
    body?: string | Record<string, unknown>;
    timeoutMs?: number;
  } = {},
): Promise<HttpResponse<T>> {
  return new Promise((resolve, reject) => {
    const parsed = new URL(url);
    const mod = parsed.protocol === "https:" ? https : http;
    const headers: Record<string, string> = {
      "user-agent": "hanzo-universe-e2e/1.0",
      ...(opts.headers || {}),
    };
    let payload: string | undefined;

    if (opts.body !== undefined) {
      if (typeof opts.body === "string") {
        payload = opts.body;
      } else {
        payload = JSON.stringify(opts.body);
        headers["content-type"] = headers["content-type"] || "application/json";
      }
      headers["content-length"] = String(Buffer.byteLength(payload));
    }

    const req = mod.request(
      parsed,
      {
        method: opts.method || "GET",
        headers,
        agent: false,
        timeout: opts.timeoutMs ?? 15_000,
      },
      (res) => {
        const chunks: Buffer[] = [];
        res.on("data", (chunk: Buffer) => chunks.push(chunk));
        res.on("end", () => {
          const text = Buffer.concat(chunks).toString("utf8");
          let json: T | null = null;
          try {
            json = text.length > 0 ? (JSON.parse(text) as T) : null;
          } catch {
            json = null;
          }
          resolve({
            status: res.statusCode ?? 0,
            headers: res.headers,
            text,
            json,
          });
        });
      },
    );

    req.on("timeout", () => {
      req.destroy(new Error(`request timed out: ${url}`));
    });
    req.on("error", reject);

    if (payload !== undefined) {
      req.write(payload);
    }
    req.end();
  });
}

export async function jsonRpc<T = unknown>(
  url: string,
  method: string,
  params: unknown[] = [],
  timeoutMs = 8_000,
): Promise<HttpResponse<JsonRpcResponse<T>>> {
  return httpRequest<JsonRpcResponse<T>>(url, {
    method: "POST",
    body: { jsonrpc: "2.0", id: 1, method, params },
    timeoutMs,
  });
}

export async function isReachable(url: string, timeoutMs = 2_500): Promise<boolean> {
  try {
    const res = await httpRequest(url, { timeoutMs });
    return res.status > 0 && res.status < 500;
  } catch {
    return false;
  }
}

export function extractCookies(headers: http.IncomingHttpHeaders): string {
  const setCookie = headers["set-cookie"];
  if (!setCookie || setCookie.length === 0) return "";
  return setCookie.map((c) => c.split(";")[0]).join("; ");
}

export const ERROR_BOUNDARY_RE =
  /Application error:\s*a client-side exception|Unhandled Runtime Error|ChunkLoadError|Something went wrong/i;

export interface BrowserTabHandle {
  page: Page;
  pageErrors: string[];
  consoleErrors: string[];
  brokenAssets: string[];
  close: () => Promise<void>;
}

export interface BrowserHarness {
  session: BrowserSession;
  cdp: CdpConnection;
  openTab: (opts?: { sameOriginOnly?: string }) => Promise<BrowserTabHandle>;
  close: () => Promise<void>;
}

export async function createBrowserHarness(): Promise<BrowserHarness> {
  const session = await BrowserSession.create({ headless: true, mode: "cdp" });
  const cdpInfo = session.cdpSession;
  if (!cdpInfo) {
    await session.close();
    throw new Error("Expected active CDP session from BrowserSession");
  }
  const { cdp } = cdpInfo;

  async function openTab(opts: { sameOriginOnly?: string } = {}): Promise<BrowserTabHandle> {
    const { browserContextId } = await cdp.send("Target.createBrowserContext");
    const { targetId } = await cdp.send("Target.createTarget", {
      url: "about:blank",
      browserContextId,
    });
    const { sessionId } = await cdp.send("Target.attachToTarget", {
      targetId,
      flatten: true,
    });
    await cdp.send("Page.enable", {}, sessionId);
    await cdp.send("Runtime.enable", {}, sessionId);
    await cdp.send("DOM.enable", {}, sessionId);
    await cdp.send("Network.enable", {}, sessionId);

    const pageErrors: string[] = [];
    const consoleErrors: string[] = [];
    const brokenAssets: string[] = [];

    const offExc = cdp.on("Runtime.exceptionThrown", (params, sid) => {
      if (sid !== sessionId) return;
      const msg =
        params?.exceptionDetails?.exception?.description ||
        params?.exceptionDetails?.text ||
        "Uncaught runtime exception";
      pageErrors.push(String(msg));
    });

    const offConsole = cdp.on("Runtime.consoleAPICalled", (params, sid) => {
      if (sid !== sessionId || params?.type !== "error") return;
      const msg = (params.args || [])
        .map((a: { value?: unknown; description?: string }) => a.value ?? a.description ?? "")
        .join(" ")
        .trim();
      if (msg) consoleErrors.push(msg);
    });

    const offResp = cdp.on("Network.responseReceived", (params, sid) => {
      if (sid !== sessionId) return;
      const rtype = params?.type;
      const status = params?.response?.status ?? 0;
      const rurl = String(params?.response?.url || "");
      if ((rtype === "Script" || rtype === "Stylesheet") && status >= 400) {
        if (!opts.sameOriginOnly || rurl.startsWith(opts.sameOriginOnly)) {
          brokenAssets.push(`${status} ${rurl}`);
        }
      }
    });

    const page = new Page(cdp, sessionId);
    await page.setViewportSize({ width: 1440, height: 900 });

    return {
      page,
      pageErrors,
      consoleErrors,
      brokenAssets,
      close: async () => {
        offExc();
        offConsole();
        offResp();
        await cdp.send("Target.closeTarget", { targetId }).catch(() => {});
        await cdp.send("Target.disposeBrowserContext", { browserContextId }).catch(() => {});
      },
    };
  }

  return {
    session,
    cdp,
    openTab,
    close: () => session.close(),
  };
}

/** Wait via MutationObserver + requestAnimationFrame until SPA root hydrates (handles client-side redirects). */
export async function waitForHydration(
  page: Page,
  minTextLen = 25,
  timeoutMs = 10_000,
  expectFinalUrl?: RegExp,
): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const remaining = Math.max(500, deadline - Date.now());
      const ok = await page.evaluate(
        ({
          minLen,
          timeout,
          urlPattern,
          urlFlags,
        }: {
          minLen: number;
          timeout: number;
          urlPattern?: string;
          urlFlags?: string;
        }) =>
          new Promise<boolean>((resolve) => {
            const urlRe = urlPattern ? new RegExp(urlPattern, urlFlags) : null;
            const isReady = () => {
              if (document.readyState !== "complete") return false;
              if (urlRe && !urlRe.test(location.href)) return false;
              const text = (document.body?.innerText || "").trim();
              return text.length >= minLen && text !== "Loading Hanzo";
            };
            if (isReady()) return resolve(true);
            let finished = false;
            const done = (val: boolean) => {
              if (finished) return;
              finished = true;
              obs.disconnect();
              clearTimeout(timer);
              resolve(val);
            };
            const obs = new MutationObserver(() => {
              if (isReady()) done(true);
            });
            if (document.documentElement) {
              obs.observe(document.documentElement, {
                childList: true,
                subtree: true,
                characterData: true,
              });
            }
            const timer = setTimeout(() => done(isReady()), Math.min(timeout, 2_500));
            requestAnimationFrame(() => {
              if (isReady()) done(true);
            });
          }),
        {
          minLen: minTextLen,
          timeout: remaining,
          urlPattern: expectFinalUrl?.source,
          urlFlags: expectFinalUrl?.flags,
        },
      );
      if (ok) return;
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (!/navigated|closed|execution context|cannot find context/i.test(msg)) {
        throw err;
      }
      await page
        .evaluate(() => new Promise<void>((r) => requestAnimationFrame(() => r())))
        .catch(() => {});
    }
  }
}

export async function measureLayout(page: Page): Promise<{
  href: string;
  title: string;
  text: string;
  overflowDesktop: number;
  overflowMobile: number;
}> {
  await page.setViewportSize({ width: 1440, height: 900 });
  const desktop = await page.evaluate(() => ({
    href: location.href,
    title: document.title,
    text: (document.body?.innerText || "").trim(),
    overflow: document.documentElement.scrollWidth - window.innerWidth,
  }));
  await page.setViewportSize({ width: 390, height: 844 });
  const overflowMobile = await page.evaluate(
    () => document.documentElement.scrollWidth - window.innerWidth,
  );
  await page.setViewportSize({ width: 1440, height: 900 });
  return {
    href: desktop.href,
    title: desktop.title,
    text: desktop.text,
    overflowDesktop: desktop.overflow,
    overflowMobile,
  };
}

const STATIC_MIME: Record<string, string> = {
  ".html": "text/html; charset=utf-8",
  ".js": "text/javascript; charset=utf-8",
  ".mjs": "text/javascript; charset=utf-8",
  ".css": "text/css; charset=utf-8",
  ".json": "application/json; charset=utf-8",
  ".svg": "image/svg+xml",
  ".png": "image/png",
  ".jpg": "image/jpeg",
  ".jpeg": "image/jpeg",
  ".webp": "image/webp",
  ".ico": "image/x-icon",
  ".woff2": "font/woff2",
  ".txt": "text/plain; charset=utf-8",
  ".map": "application/json; charset=utf-8",
};

export function resolveStaticFile(rootDir: string, pathname: string): string {
  const clean = decodeURIComponent(pathname).replace(/^\/+/, "");
  const candidates = [clean, `${clean}.html`, path.join(clean, "index.html")]
    .filter(Boolean)
    .map((rel) => path.resolve(rootDir, rel));
  for (const cand of candidates) {
    if (!cand.startsWith(path.resolve(rootDir))) continue;
    try {
      if (fs.existsSync(cand) && fs.statSync(cand).isFile()) return cand;
    } catch {
      // keep trying
    }
  }
  return path.join(rootDir, "index.html");
}

export function mimeForPath(filePath: string): string {
  return STATIC_MIME[path.extname(filePath).toLowerCase()] || "application/octet-stream";
}

export async function startStaticSpaServer(
  rootDir: string,
  extraHandler?: (req: http.IncomingMessage, res: http.ServerResponse, url: URL) => Promise<boolean> | boolean,
): Promise<{ port: number; baseUrl: string; close: () => Promise<void> }> {
  const srv = http.createServer(async (req, res) => {
    const u = new URL(req.url || "/", "http://127.0.0.1");
    if (extraHandler && (await extraHandler(req, res, u))) return;
    const hit = resolveStaticFile(rootDir, u.pathname);
    if (!fs.existsSync(hit)) {
      res.writeHead(404, { "content-type": "text/plain; charset=utf-8" });
      res.end("not found");
      return;
    }
    res.writeHead(200, { "content-type": mimeForPath(hit), "cache-control": "no-store" });
    fs.createReadStream(hit).pipe(res);
  });
  await new Promise<void>((resolve) => srv.listen(0, "127.0.0.1", resolve));
  const addr = srv.address();
  const port = typeof addr === "object" && addr ? addr.port : 0;
  return {
    port,
    baseUrl: `http://127.0.0.1:${port}`,
    close: () => new Promise<void>((resolve) => srv.close(() => resolve())),
  };
}

export function forgeUnsignedJwt(claims: {
  owner: string;
  name: string;
  email: string;
  isAdmin?: boolean;
}): string {
  const b64 = (obj: unknown) =>
    Buffer.from(JSON.stringify(obj))
      .toString("base64")
      .replace(/\+/g, "-")
      .replace(/\//g, "_")
      .replace(/=+$/, "");
  const iat = Math.floor(Date.now() / 1000);
  const payload = {
    orgs: [{ org: claims.owner, role: claims.isAdmin ? "admin" : "member" }],
    owner: claims.owner,
    name: claims.name,
    email: claims.email,
    displayName: claims.name,
    isAdmin: Boolean(claims.isAdmin),
    sub: `${claims.owner}/${claims.name}`,
    iat,
    exp: iat + 86_400,
  };
  return `${b64({ alg: "none" })}.${b64(payload)}.x`;
}

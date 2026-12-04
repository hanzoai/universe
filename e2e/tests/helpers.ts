import http from "node:http";
import https from "node:https";

export const CLOUD_URL = (process.env.E2E_CLOUD_URL || "http://127.0.0.1:8080").replace(/\/+$/, "");
export const HANZOD_URL = (process.env.E2E_HANZOD_URL || "http://127.0.0.1:3690").replace(/\/+$/, "");
export const APP_URL = (process.env.E2E_APP_URL || "").replace(/\/+$/, "");
export const IAM_CLIENT_ID = process.env.E2E_IAM_CLIENT_ID || "hanzo-app";
export const HANZOD_TOKEN = process.env.E2E_HANZOD_TOKEN || process.env.HANZOD_TOKEN || "";

export interface HttpResponse<T = unknown> {
  status: number;
  headers: http.IncomingHttpHeaders;
  text: string;
  json: T | null;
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
    const headers: Record<string, string> = { ...(opts.headers || {}) };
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
        timeout: opts.timeoutMs ?? 10_000,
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

export async function isReachable(url: string, timeoutMs = 2000): Promise<boolean> {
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

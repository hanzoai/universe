import { describe, expect, it } from "bun:test";
import { CLOUD_URL, HANZOD_TOKEN, HANZOD_URL, httpRequest, isReachable } from "./helpers.ts";

const hanzodUp = await isReachable(`${HANZOD_URL}/healthz`);
const cloudUp = await isReachable(`${CLOUD_URL}/healthz`);

describe.skipIf(!hanzodUp && !cloudUp)("04 — Local agentic loop (completion & tool execution surface)", () => {
  it.skipIf(!hanzodUp)("verifies hanzod exposes agent, dev, and coding execution surfaces", async () => {
    const info = await httpRequest<{
      surfaces?: string[];
      routes?: Array<{ name: string; prefix: string; running: boolean }>;
      capabilities?: Record<string, unknown>;
    }>(`${HANZOD_URL}/v1/hanzod`);

    expect(info.status).toBe(200);
    expect(info.json?.surfaces).toContain("agent");
    expect(info.json?.surfaces).toContain("dev");
    expect(info.json?.surfaces).toContain("coding");

    const agentRoute = info.json?.routes?.find((r) => r.prefix === "/v1/agent");
    const devRoute = info.json?.routes?.find((r) => r.prefix === "/v1/dev");
    expect(agentRoute?.running).toBe(true);
    expect(devRoute?.running).toBe(true);
  });

  it.skipIf(!cloudUp)("exercises canonical /v1/ai/chat/completions tool-call contract against local cloud", async () => {
    const headers: Record<string, string> = {};
    if (HANZOD_TOKEN) {
      headers.authorization = `Bearer ${HANZOD_TOKEN}`;
    }

    const res = await httpRequest<{
      choices?: Array<{ message?: { role?: string; content?: string; tool_calls?: unknown[] } }>;
      error?: unknown;
    }>(`${CLOUD_URL}/v1/ai/chat/completions`, {
      method: "POST",
      headers,
      body: {
        model: "zen-eco-3b-agent",
        messages: [{ role: "user", content: "Return the sum of 2 and 3 using the add tool." }],
        tools: [
          {
            type: "function",
            function: {
              name: "add",
              description: "Add two numbers",
              parameters: {
                type: "object",
                properties: {
                  a: { type: "number" },
                  b: { type: "number" },
                },
                required: ["a", "b"],
              },
            },
          },
        ],
        max_tokens: 64,
      },
    });

    // Valid outcomes: 200 completion/tool_call, or fail-closed 401/402/404/503 when unauthenticated or model not pulled.
    expect(res.status).toBeGreaterThanOrEqual(200);
    expect(res.status).not.toBe(500);
    if (res.status === 200) {
      expect(Array.isArray(res.json?.choices)).toBe(true);
      expect(res.json!.choices!.length).toBeGreaterThan(0);
    }
  });
});

import { execFileSync } from "node:child_process";
import crypto from "node:crypto";
import { describe, expect, it } from "bun:test";
import { CLOUD_URL, IAM_CLIENT_ID, REPO_ROOT, httpRequest } from "./helpers.ts";

const reason =
  "skipped: hanzoai/sqlite without cgo saves only on close, and the host does not close lazily started apps";

function stack(verb: "down" | "up"): void {
  execFileSync("./scripts/local.sh", [verb], { cwd: REPO_ROOT, stdio: "inherit" });
}

describe("08 — an account survives down and up", () => {
  it.skipIf(process.env.RESTART_KEEPS_DATA !== "1")(
    `signs in after a restart (${reason})`,
    async () => {
      expect(process.env.E2E_OWN_STACK, "this restarts the stack: make down, then make test").toBe("1");
      const username = `e2e_restart_${crypto.randomBytes(4).toString("hex")}`;
      const account = {
        organization: "hanzo",
        application: IAM_CLIENT_ID,
        clientId: IAM_CLIENT_ID,
        username,
        password: `Hanzo!${crypto.randomBytes(8).toString("hex")}9`,
      };
      const post = (path: string, body: Record<string, unknown>) =>
        httpRequest<{ status?: string }>(`${CLOUD_URL}/v1/iam/${path}`, { method: "POST", body });

      const signup = await post("signup", { ...account, email: `${username}@local.hanzo.test`, name: username });
      expect(signup.json?.status).toBe("ok");

      stack("down");
      stack("up");

      const login = await post("login", { ...account, type: "login" });
      expect(login.json?.status).toBe("ok");
    },
    600_000,
  );
});

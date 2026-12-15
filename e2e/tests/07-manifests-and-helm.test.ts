import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import YAML from "yaml";
import { REPO_ROOT } from "./helpers.ts";

function hasCommand(cmd: string): boolean {
  try {
    execFileSync("which", [cmd], { stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}

function readYaml(relPath: string): unknown {
  return YAML.parse(fs.readFileSync(path.join(REPO_ROOT, relPath), "utf8"));
}

function listYamlFiles(relDir: string): string[] {
  const full = path.join(REPO_ROOT, relDir);
  if (!fs.existsSync(full)) return [];
  const out: string[] = [];
  for (const entry of fs.readdirSync(full, { withFileTypes: true })) {
    const next = path.join(relDir, entry.name);
    if (entry.isDirectory()) {
      out.push(...listYamlFiles(next));
    } else if (entry.name.endsWith(".yaml") || entry.name.endsWith(".yml")) {
      out.push(next);
    }
  }
  return out.sort();
}

const helmAvailable = hasCommand("helm");

describe("07 — Manifest, inventory, release lock, HIP-0119 hygiene, and Helm chart lint", () => {
  it("parses universe.yaml, inventory.yaml, releases.lock.yaml, hanzo.yml, profiles/*, and values/*", () => {
    const files = [
      "universe.yaml",
      "inventory.yaml",
      "releases.lock.yaml",
      "hanzo.yml",
      "charts/app/Chart.yaml",
      "charts/app/values.yaml",
      "charts/hanzo-service/Chart.yaml",
      "charts/hanzo-service/values.yaml",
      ...listYamlFiles("profiles"),
      ...listYamlFiles("values"),
    ];
    expect(files.length).toBeGreaterThanOrEqual(15);

    for (const f of files) {
      const parsed = readYaml(f);
      expect(parsed, `failed to parse ${f}`).toBeTruthy();
    }
  });

  it("ensures every inventory service releaseKey resolves in releases.lock.yaml without floating latest tags", () => {
    const inv = readYaml("inventory.yaml") as {
      services: Array<{ name: string; releaseKey: string; healthz?: string }>;
    };
    const lock = readYaml("releases.lock.yaml") as {
      releases: Record<string, { repository: string; tag: string; digest?: string }>;
    };
    const floatingTag = [":", "latest"].join("");

    expect(inv.services.length).toBeGreaterThan(0);
    for (const svc of inv.services) {
      const rel = lock.releases[svc.releaseKey];
      expect(rel, `inventory service ${svc.name} references unknown releaseKey ${svc.releaseKey}`).toBeTruthy();
      expect(rel.tag, `${svc.releaseKey} must not use floating latest tag`).not.toBe("latest");
      expect(rel.repository).not.toContain(floatingTag);
      if (svc.healthz) {
        const legacyPrefix = ["/", "api", "/"].join("");
        expect(svc.healthz, `${svc.name} healthz must not use legacy prefix`).not.toContain(
          legacyPrefix,
        );
      }
    }
  });

  it("verifies universe.yaml profileOverlays exist and hanzod declares canonical /v1/<svc> endpoints", () => {
    const uni = readYaml("universe.yaml") as {
      profileOverlays: Record<string, string>;
      profiles: {
        local: {
          services: Array<{ name: string; endpoints?: Record<string, string> }>;
        };
      };
    };

    for (const [name, overlayPath] of Object.entries(uni.profileOverlays)) {
      expect(
        fs.existsSync(path.join(REPO_ROOT, overlayPath)),
        `missing profile overlay ${name}: ${overlayPath}`,
      ).toBe(true);
    }

    const hanzod = uni.profiles.local.services.find((s) => s.name === "hanzod");
    expect(hanzod?.endpoints?.platformHealth).toBe("/v1/platform/health");
    expect(hanzod?.endpoints?.aiModels).toBe("/v1/ai/models");
    expect(hanzod?.endpoints?.aiCatalog).toBe("/v1/ai/catalog");
    expect(hanzod?.endpoints?.nodeHealth).toBe("/v1/node/health");
    expect(hanzod?.endpoints?.devHealth).toBe("/v1/dev/health");
  });

  it("enforces zero legacy browser-driver dependencies in e2e/ (requires @hanzo/browser)", () => {
    const pkg = JSON.parse(
      fs.readFileSync(path.join(REPO_ROOT, "e2e/package.json"), "utf8"),
    ) as { dependencies?: Record<string, string>; devDependencies?: Record<string, string> };
    const allDeps = { ...(pkg.dependencies || {}), ...(pkg.devDependencies || {}) };
    const forbiddenDrivers = [
      ["play", "wright"].join(""),
      ["puppe", "teer"].join(""),
    ];
    expect(allDeps["@hanzo/browser"]).toBeTruthy();
    for (const dep of Object.keys(allDeps)) {
      for (const forbidden of forbiddenDrivers) {
        expect(dep.toLowerCase()).not.toContain(forbidden);
      }
    }
  });

  it.skipIf(!helmAvailable)("lints charts/app and charts/hanzo-service and renders all values & profiles", () => {
    for (const chart of ["charts/app", "charts/hanzo-service"]) {
      const out = execFileSync("helm", ["lint", chart], { cwd: REPO_ROOT, encoding: "utf8" });
      expect(out).toContain("0 chart(s) failed");
    }

    for (const valFile of listYamlFiles("values")) {
      const rel = path.basename(valFile, ".yaml");
      const rendered = execFileSync("helm", ["template", rel, "charts/app", "-f", valFile], {
        cwd: REPO_ROOT,
        encoding: "utf8",
      });
      expect(rendered.length).toBeGreaterThan(50);
    }

    for (const profFile of listYamlFiles("profiles")) {
      const rel = path.basename(profFile, ".yaml");
      const rendered = execFileSync("helm", ["template", rel, "charts/hanzo-service", "-f", profFile], {
        cwd: REPO_ROOT,
        encoding: "utf8",
      });
      expect(rendered.length).toBeGreaterThan(50);
    }
  });
});

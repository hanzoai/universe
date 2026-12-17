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

function listProfiles(): string[] {
  const full = path.join(REPO_ROOT, "profiles");
  return fs
    .readdirSync(full)
    .filter((f) => f.endsWith(".yaml"))
    .map((f) => path.basename(f, ".yaml"))
    .sort();
}

const helmAvailable = hasCommand("helm");
const goAvailable = hasCommand("go");

describe("07 — Schema totality, native validator, and Helm chart rendering", () => {
  it("parses releases.yaml, services.yaml, networks.yaml, hanzo.yml, charts/service, and profiles/*", () => {
    const files = [
      "releases.yaml",
      "services.yaml",
      "networks.yaml",
      "hanzo.yml",
      "charts/service/Chart.yaml",
      "charts/service/values.yaml",
      ...listProfiles().map((p) => `profiles/${p}.yaml`),
    ];
    expect(files.length).toBeGreaterThanOrEqual(14);
    for (const f of files) {
      expect(readYaml(f), `failed to parse ${f}`).toBeTruthy();
    }
  });

  it.skipIf(!goAvailable)("passes native Go validator (universe check)", () => {
    const out = execFileSync("go", ["run", "./cmd/universe", "check"], {
      cwd: REPO_ROOT,
      encoding: "utf8",
    });
    expect(out).toContain("universe check ok");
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

  it.skipIf(!helmAvailable || !goAvailable)("lints charts/service and templates every rendered profile", () => {
    const lint = execFileSync("helm", ["lint", "charts/service"], {
      cwd: REPO_ROOT,
      encoding: "utf8",
    });
    expect(lint).toContain("0 chart(s) failed");

    const profiles = listProfiles();
    for (const profile of profiles) {
      const vals = execFileSync("go", ["run", "./cmd/universe", "render", "--profile", profile], {
        cwd: REPO_ROOT,
        encoding: "utf8",
      });
      const rendered = execFileSync("helm", ["template", profile, "charts/service", "-f", "-"], {
        cwd: REPO_ROOT,
        input: vals,
        encoding: "utf8",
      });
      expect(rendered.length).toBeGreaterThan(50);
    }

    const composedVals = execFileSync(
      "go",
      ["run", "./cmd/universe", "render", "--profile", "ha,distributed,mining,proving,validator,reseller"],
      { cwd: REPO_ROOT, encoding: "utf8" },
    );
    const composed = execFileSync("helm", ["template", "composed", "charts/service", "-f", "-"], {
      cwd: REPO_ROOT,
      input: composedVals,
      encoding: "utf8",
    });
    expect(composed).toContain("ghcr.io/hanzoai/edge");
  });
});

import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import YAML from "yaml";
import { PUBLIC_LIVE_ENABLED, REPO_ROOT, jsonRpc } from "./helpers.ts";

interface NetworkCell {
  networkId: number;
  chainId: number;
  client: "luxd" | "hanzod" | "zood";
  rpcUrl: string;
}

interface NetworksDoc {
  networks: Record<"lux" | "hanzo" | "zoo", Record<"mainnet" | "testnet" | "devnet", NetworkCell>>;
}

interface ServicesDoc {
  services: Record<string, { release: string; binary: string; healthz: string }>;
}

interface ReleasesDoc {
  releases: Record<string, { repo?: string; tag?: string; digest?: string; sourceOnly?: boolean }>;
}

const networksDoc = YAML.parse(
  fs.readFileSync(path.join(REPO_ROOT, "networks.yaml"), "utf8"),
) as NetworksDoc;
const servicesDoc = YAML.parse(
  fs.readFileSync(path.join(REPO_ROOT, "services.yaml"), "utf8"),
) as ServicesDoc;
const releasesDoc = YAML.parse(
  fs.readFileSync(path.join(REPO_ROOT, "releases.yaml"), "utf8"),
) as ReleasesDoc;

const CANONICAL_NINE: Array<{
  id: string;
  family: "lux" | "hanzo" | "zoo";
  environment: "mainnet" | "testnet" | "devnet";
  networkId: number;
  chainId: number;
  client: "luxd" | "hanzod" | "zood";
}> = [
  { id: "lux-mainnet", family: "lux", environment: "mainnet", networkId: 1, chainId: 96369, client: "luxd" },
  { id: "lux-testnet", family: "lux", environment: "testnet", networkId: 2, chainId: 96368, client: "luxd" },
  { id: "lux-devnet", family: "lux", environment: "devnet", networkId: 3, chainId: 96367, client: "luxd" },
  { id: "hanzo-mainnet", family: "hanzo", environment: "mainnet", networkId: 1, chainId: 36963, client: "hanzod" },
  { id: "hanzo-testnet", family: "hanzo", environment: "testnet", networkId: 2, chainId: 36962, client: "hanzod" },
  { id: "hanzo-devnet", family: "hanzo", environment: "devnet", networkId: 3, chainId: 36964, client: "hanzod" },
  { id: "zoo-mainnet", family: "zoo", environment: "mainnet", networkId: 1, chainId: 200200, client: "zood" },
  { id: "zoo-testnet", family: "zoo", environment: "testnet", networkId: 2, chainId: 200201, client: "zood" },
  { id: "zoo-devnet", family: "zoo", environment: "devnet", networkId: 3, chainId: 200202, client: "zood" },
];

describe("06 — Multi-client node canonical 3x3 registry & live chain RPC schema", () => {
  it("declares all 9 canonical (family x environment) cells in networks.yaml with unique chain IDs", () => {
    const chainIds = new Set<number>();
    for (const expected of CANONICAL_NINE) {
      const actual = networksDoc.networks?.[expected.family]?.[expected.environment];
      expect(actual, `missing canonical network ${expected.id}`).toBeTruthy();
      expect(actual.networkId).toBe(expected.networkId);
      expect(actual.chainId).toBe(expected.chainId);
      expect(actual.client).toBe(expected.client);
      expect(actual.rpcUrl).toMatch(/^https:\/\/.+\/v1\/chain\/(c|zoo|hanzo)\/rpc$/);
      chainIds.add(actual.chainId);
    }
    expect(chainIds.size).toBe(9);
  });

  it("pins luxd, hanzod, and zood clients in services.yaml and releases.yaml with digests", () => {
    for (const client of ["luxd", "hanzod", "zood"]) {
      const svc = servicesDoc.services[client];
      expect(svc, `services.yaml missing ${client}`).toBeTruthy();
      expect(path.basename(svc.binary)).toBe(client);

      const rel = releasesDoc.releases[svc.release];
      expect(rel, `releases.yaml missing ${svc.release}`).toBeTruthy();
      expect(rel.tag).not.toBe("latest");
      expect(rel.digest).toMatch(/^sha256:[0-9a-f]{64}$/);
    }
  });

  describe.skipIf(!PUBLIC_LIVE_ENABLED)("Live EVM JSON-RPC schema verification (eth_chainId, net_version, eth_blockNumber)", () => {
    for (const entry of CANONICAL_NINE) {
      const net = networksDoc.networks[entry.family][entry.environment];
      it(`${entry.id} (chainId ${net.chainId}) responds with valid JSON-RPC 2.0 schema at ${net.rpcUrl}`, async () => {
        const expectedHex = `0x${net.chainId.toString(16)}`;
        const chainIdRes = await jsonRpc<string>(net.rpcUrl, "eth_chainId");
        expect(
          chainIdRes.status,
          `${entry.id} HTTP ${chainIdRes.status}: ${chainIdRes.text.slice(0, 160)}`,
        ).toBe(200);
        expect(chainIdRes.json?.jsonrpc).toBe("2.0");
        expect(chainIdRes.json?.error).toBeUndefined();
        expect(chainIdRes.json?.result?.toLowerCase()).toBe(expectedHex);

        const netVerRes = await jsonRpc<string>(net.rpcUrl, "net_version");
        expect(netVerRes.status).toBe(200);
        expect(netVerRes.json?.jsonrpc).toBe("2.0");
        expect(netVerRes.json?.result).toBe(String(net.chainId));

        const blockRes = await jsonRpc<string>(net.rpcUrl, "eth_blockNumber");
        expect(blockRes.status).toBe(200);
        expect(blockRes.json?.jsonrpc).toBe("2.0");
        expect(blockRes.json?.result).toMatch(/^0x[0-9a-fA-F]+$/);
      });
    }
  });
});

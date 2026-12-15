import fs from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import YAML from "yaml";
import { PUBLIC_LIVE_ENABLED, REPO_ROOT, jsonRpc } from "./helpers.ts";

interface NetworkEntry {
  id: string;
  family: "lux" | "hanzo" | "zoo";
  environment: "mainnet" | "testnet" | "devnet";
  networkId: number;
  chainId: number;
  client: "luxd" | "hanzod" | "zood";
  releaseKey: string;
  rpcUrl: string;
}

interface UniverseDoc {
  networks?: NetworkEntry[];
}

interface InventoryDoc {
  services?: Array<{ name: string; releaseKey: string; binary: string; healthz?: string }>;
}

interface ReleaseLockDoc {
  releases?: Record<string, { repository: string; tag: string; digest?: string }>;
}

const universeDoc = YAML.parse(
  fs.readFileSync(path.join(REPO_ROOT, "universe.yaml"), "utf8"),
) as UniverseDoc;
const inventoryDoc = YAML.parse(
  fs.readFileSync(path.join(REPO_ROOT, "inventory.yaml"), "utf8"),
) as InventoryDoc;
const releaseLockDoc = YAML.parse(
  fs.readFileSync(path.join(REPO_ROOT, "releases.lock.yaml"), "utf8"),
) as ReleaseLockDoc;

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

const networks = universeDoc.networks ?? [];

describe("06 — Multi-client node canonical 9-environment registry & live chain RPC schema", () => {
  it("declares all 9 canonical (family × environment) cells in universe.yaml with exact chain IDs", () => {
    expect(networks).toHaveLength(9);

    const chainIds = new Set<number>();
    for (const expected of CANONICAL_NINE) {
      const actual = networks.find((n) => n.id === expected.id);
      expect(actual, `missing canonical network ${expected.id}`).toBeTruthy();
      expect(actual?.family).toBe(expected.family);
      expect(actual?.environment).toBe(expected.environment);
      expect(actual?.networkId).toBe(expected.networkId);
      expect(actual?.chainId).toBe(expected.chainId);
      expect(actual?.client).toBe(expected.client);
      expect(actual?.rpcUrl).toMatch(/^https:\/\/.+\/v1\/bc\/C\/rpc$/);
      chainIds.add(actual!.chainId);
    }

    // All 9 EVM chain IDs must be globally unique.
    expect(chainIds.size).toBe(9);
  });

  it("pins luxd, hanzod, and zood clients in inventory.yaml and releases.lock.yaml with digests", () => {
    for (const client of ["luxd", "hanzod", "zood"]) {
      const svc = inventoryDoc.services?.find((s) => s.name === client);
      expect(svc, `inventory.yaml missing ${client}`).toBeTruthy();
      expect(svc?.binary).toBe(client);

      const rel = releaseLockDoc.releases?.[svc!.releaseKey];
      expect(rel, `releases.lock.yaml missing ${svc!.releaseKey}`).toBeTruthy();
      expect(rel?.tag).not.toBe("latest");
      expect(rel?.digest).toMatch(/^sha256:[0-9a-f]{64}$/);
    }
  });

  describe.skipIf(!PUBLIC_LIVE_ENABLED)("Live EVM JSON-RPC schema verification (eth_chainId, net_version, eth_blockNumber)", () => {
    for (const net of networks) {
      it(`${net.id} (chainId ${net.chainId}) responds with valid JSON-RPC 2.0 schema at ${net.rpcUrl}`, async () => {
        const expectedHex = `0x${net.chainId.toString(16)}`;
        const chainIdRes = await jsonRpc<string>(net.rpcUrl, "eth_chainId");
        expect(
          chainIdRes.status,
          `${net.id} HTTP ${chainIdRes.status}: ${chainIdRes.text.slice(0, 160)}`,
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

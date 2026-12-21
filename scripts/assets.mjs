import { readFileSync, realpathSync } from "node:fs";
import { join, sep } from "node:path";
import { LOCALES, sha256Hex } from "./core.mjs";
const STRING_FIELDS = [
  "id",
  "articleUrl",
  "filePageUrl",
  "originalSourceUrl",
  "creator",
  "rightsHolder",
  "licenceName",
  "licenceUrl",
  "attributionText",
  "permissionEvidencePath",
  "reviewedBy",
  "reviewedAt",
  "sha256",
  "localRelativePath"
];
export function parseManifest(json) {
  const raw = JSON.parse(json);
  if (typeof raw.release !== "string" || !Array.isArray(raw.items)) throw new Error("manifest: bad shape");
  const seen = /* @__PURE__ */ new Set();
  for (const item of raw.items) {
    for (const f of STRING_FIELDS) {
      if (typeof item[f] !== "string") throw new Error(`manifest: ${String(item.id)}.${f} must be a string`);
    }
    const id = item.id;
    if (!/^[a-z0-9-]{1,40}$/.test(id) || seen.has(id)) throw new Error(`manifest: bad or duplicate id ${id}`);
    seen.add(id);
    const labels = item.labels;
    for (const l of LOCALES) {
      if (typeof labels?.[l] !== "string" || !labels[l]) throw new Error(`manifest: ${id} lacks label ${l}`);
    }
    if (!["pending", "approved", "rejected"].includes(item.approval)) {
      throw new Error(`manifest: ${id} has invalid approval`);
    }
    if (!Array.isArray(item.modifications)) throw new Error(`manifest: ${id}.modifications must be an array`);
    const rel = item.localRelativePath;
    if (rel.startsWith("/") || rel.split(/[\\/]/).includes("..")) throw new Error(`manifest: ${id} path escapes`);
  }
  return raw;
}
export class LocalAssetStore {
  manifest;
  root;
  cache = /* @__PURE__ */ new Map();
  constructor(assetsDir) {
    this.root = realpathSync(assetsDir);
    this.manifest = parseManifest(readFileSync(join(this.root, "manifest.json"), "utf8"));
  }
  approvedIds() {
    return this.manifest.items.filter((i) => i.approval === "approved").map((i) => i.id);
  }
  item(id) {
    return this.manifest.items.find((i) => i.id === id);
  }
  async readApprovedAsset(assetId) {
    const cached = this.cache.get(assetId);
    if (cached) return cached;
    const item = this.item(assetId);
    if (!item || item.approval !== "approved") throw new Error(`asset ${assetId} is not approved`);
    const resolved = realpathSync(join(this.root, item.localRelativePath));
    if (!resolved.startsWith(this.root + sep)) throw new Error(`asset ${assetId} escapes the assets directory`);
    const bytes = new Uint8Array(readFileSync(resolved));
    if (bytes.byteLength > 2 * 1024 * 1024) throw new Error(`asset ${assetId} is too large`);
    if (sha256Hex(bytes) !== item.sha256) throw new Error(`asset ${assetId} failed its hash check`);
    this.cache.set(assetId, bytes);
    return bytes;
  }
}

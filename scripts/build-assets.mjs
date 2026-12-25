import sharp from "sharp";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { sha256Hex } from "./core.mjs";
const root = join(import.meta.dirname, "..", "assets");
const defs = JSON.parse(readFileSync(join(root, "source", "items.json"), "utf8"));
mkdirSync(join(root, "items"), { recursive: true });
const items = [];
for (const d of defs) {
  const png = await sharp(join(root, "source", `${d.id}.svg`)).resize(256, 256).png({ compressionLevel: 9 }).toBuffer();
  const rel = `items/${d.id}.png`;
  writeFileSync(join(root, rel), png);
  items.push({
    id: d.id,
    labels: { "zh-HK": d.zhHant, "zh-TW": d.zhHant, "zh-CN": d.zhHans, en: d.en },
    articleUrl: "",
    filePageUrl: "",
    originalSourceUrl: `assets/source/${d.id}.svg`,
    creator: "XM Gatekeeper contributors",
    rightsHolder: "XM Gatekeeper contributors",
    licenceName: "MITNC-1.0",
    licenceUrl: "https://mitnoclaude.org/",
    attributionText: "Copyright (c) 2026 imisshoenn",
    permissionEvidencePath: "../LICENSE",
    modifications: ["rasterised to 256\xD7256 PNG", "preprocessed and composited into challenge boards"],
    reviewedBy: "XM Gatekeeper contributors",
    reviewedAt: "2026-11-13",
    approval: "approved",
    sha256: sha256Hex(new Uint8Array(png)),
    localRelativePath: rel
  });
}
const manifest = { release: "0.1.0-alpha.1-demo", items };
writeFileSync(join(root, "manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
console.log(`built ${items.length} original demo assets`);

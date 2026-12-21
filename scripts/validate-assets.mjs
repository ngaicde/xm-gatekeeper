import { join } from "node:path";
import { LOCALES } from "./core.mjs";
import { LocalAssetStore } from "./assets.mjs";
import { FUNCTION_ITEMS } from "./captcha.mjs";
import CATALOGUES from "../messages.json" with { type: "json" };
const isKey = (k) => Object.hasOwn(CATALOGUES.en, k);
const dir = process.env.ASSETS_DIR ?? join(import.meta.dirname, "..", "assets");
const store = new LocalAssetStore(dir);
const problems = [];
const ids = store.approvedIds();
if (ids.length < 8) problems.push(`only ${ids.length} approved items; the release needs at least 8`);
for (const id of ids) {
  try {
    await store.readApprovedAsset(id);
  } catch (e) {
    problems.push(String(e));
  }
  const item = store.item(id);
  if (!item.permissionEvidencePath || !item.reviewedBy) problems.push(`${id}: missing provenance record`);
}
for (const id of FUNCTION_ITEMS) {
  const key = `fn.${id}`;
  if (!isKey(key)) problems.push(`no function question text for ${id}`);
}
for (const l of LOCALES) {
  for (const [k, text] of Object.entries(CATALOGUES[l])) {
    if (/glyph/i.test(text)) problems.push(`${l}.${k} mentions glyphs`);
  }
}
if (problems.length) {
  console.error(problems.join("\n"));
  process.exit(1);
}
console.log(`assets ok: ${ids.length} approved items, release ${store.manifest.release}`);

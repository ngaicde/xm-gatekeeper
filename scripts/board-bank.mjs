import { readFileSync } from "node:fs";
import { join } from "node:path";
import { sha256Hex } from "./core.mjs";
import { BOARD, FUNCTION_ITEMS } from "./captcha.mjs";
export const bankFingerprint = (assets) => sha256Hex(Buffer.from(JSON.stringify(
  assets.approvedIds().sort().map((id) => [id, assets.item(id).sha256])
)));
export class BoardBank {
  constructor(directory, assets) {
    this.directory = directory;
    const m = JSON.parse(readFileSync(join(directory, "manifest.json"), "utf8"));
    if (m.version !== 1 || m.assetsFingerprint !== bankFingerprint(assets) || !Array.isArray(m.entries) || !m.entries.length) throw Error("board bank missing or stale");
    const approved = new Set(assets.approvedIds());
    const seen = /* @__PURE__ */ new Set();
    for (const e of m.entries) {
      if (!/^[a-f0-9]{64}$/.test(e.hash) || seen.has(e.hash) || !Array.isArray(e.itemIds) || e.itemIds.length !== 6 || new Set(e.itemIds).size !== 6 || e.itemIds.some((id) => !approved.has(id)) || !Number.isInteger(e.answerPosition) || e.answerPosition < 0 || e.answerPosition > 5 || !e.question || e.itemIds[e.answerPosition] !== e.question.itemId || !["identify", "function"].includes(e.question.kind) || e.question.kind === "function" && !FUNCTION_ITEMS.includes(e.question.itemId)) throw Error("invalid board bank entry");
      seen.add(e.hash);
      const bytes = this.read(e.hash);
      if (bytes.length > BOARD.maxBytes || bytes[0] !== 255 || bytes[1] !== 216) throw Error("invalid board image");
    }
    if ([...approved].some((id) => !m.entries.some((e) => e.question.itemId === id))) throw Error("board bank lacks answer coverage");
    this.entries = m.entries;
    this.size = this.entries.length;
  }
  directory;
  size;
  entries;
  pick(rng, excluded) {
    const candidates = this.entries.filter((e) => !excluded.includes(e.question.itemId));
    if (!candidates.length) throw Error("board bank exhausted");
    const round = candidates[rng.int(candidates.length)];
    return { round, bytes: this.read(round.hash) };
  }
  read(hash) {
    const bytes = new Uint8Array(readFileSync(join(this.directory, `${hash}.jpg`)));
    if (sha256Hex(bytes) !== hash) throw Error("board bank image hash mismatch");
    return bytes;
  }
}

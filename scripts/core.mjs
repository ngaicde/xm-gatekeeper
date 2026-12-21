import { createHash, randomBytes, randomInt } from "node:crypto";
export const LOCALES = ["zh-HK", "zh-TW", "zh-CN", "en"];
export const LANGUAGE_OPTIONS = [
  { locale: "zh-TW", label: "\u7E41\u9AD4\u4E2D\u6587" },
  { locale: "zh-CN", label: "\u7B80\u4F53\u4E2D\u6587" },
  { locale: "en", label: "English" }
];
export function languageLabel(locale) {
  return LANGUAGE_OPTIONS.find((x) => x.locale === (locale === "zh-HK" ? "zh-TW" : locale))?.label ?? locale;
}
export function isLocale(x) {
  return typeof x === "string" && LOCALES.includes(x);
}
export const systemClock = { now: () => Date.now() };
export const secureRng = {
  int: (max) => randomInt(max),
  token: () => randomBytes(16).toString("base64url")
};
export function shuffled(input, rng) {
  const result = [...input];
  for (let i = result.length - 1; i > 0; i--) {
    const j = rng.int(i + 1);
    [result[i], result[j]] = [result[j], result[i]];
  }
  return result;
}
export function tokenHash(token) {
  return createHash("sha256").update(token).digest("hex");
}
export function sha256Hex(bytes) {
  return createHash("sha256").update(bytes).digest("hex");
}
export const TOKEN_PATTERN = /^[A-Za-z0-9_-]{22}$/;
export const POLICY = { rounds: 2, choices: 6 };

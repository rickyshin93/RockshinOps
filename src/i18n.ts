import { createInstance } from "i18next";
import { initReactI18next } from "react-i18next";
import { initialEnCatalog, loadEnCatalog } from "./en-catalog";
import { zhCatalog } from "./zh-catalog";

export type Language = "system" | "en" | "zh";
export { resolveLanguage } from "./i18n-language";
export const i18n = createInstance();
let enLoaded = Object.keys(initialEnCatalog).length > 0;
let enPending: Promise<void> | null = null;
let languageRequest = 0;

void i18n.use(initReactI18next).init({
  resources: { en: { translation: initialEnCatalog }, zh: { translation: zhCatalog } },
  lng: "en",
  fallbackLng: code => (typeof code === "string" && code.startsWith("zh") ? [] : ["en"]),
  supportedLngs: ["en", "zh"], initAsync: false,
  keySeparator: false, nsSeparator: false, interpolation: { escapeValue: false },
});

export async function ensureLanguage(language: string): Promise<boolean> {
  const request = ++languageRequest;
  if (!language.startsWith("zh") && !enLoaded) {
    enPending ??= loadEnCatalog().then(catalog => {
      i18n.addResourceBundle("en", "translation", catalog, true, true);
      enLoaded = true;
    }).finally(() => { enPending = null; });
    await enPending;
    if (request !== languageRequest) return false;
  }
  await i18n.changeLanguage(language);
  return request === languageRequest;
}

export function t(key: string, values?: Record<string, unknown>): string { return i18n.t(key, values ?? {}); }

import zh from "../internal/localization/zh.json";

// Only entries whose Chinese label differs from the key are needed when
// missing keys fall back to the key string itself.
export const zhCatalog: Record<string, string> = Object.fromEntries(
  Object.entries(zh).filter(([key, value]) => key !== value),
);

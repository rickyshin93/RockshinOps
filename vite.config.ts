import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { defineConfig, type Plugin } from "vite";
import tailwindcss from "@tailwindcss/vite";

function slimLocalizationPlugin(): Plugin {
  const root = process.cwd();
  const zhCatalogPath = resolve(root, "src/zh-catalog.ts");
  const enCatalogPath = resolve(root, "src/en-catalog.ts");
  const launcherCatalogsPath = resolve(root, "src/launcher-catalogs.ts");
  const enPath = resolve(root, "internal/localization/en.json");
  const zhPath = resolve(root, "internal/localization/zh.json");
  const launcherSources = [resolve(root, "src/launcher.ts"), resolve(root, "src/clipboard-ui.ts")];

  return {
    name: "rockshinops-slim-localization",
    enforce: "pre",
    load(id) {
      const cleanId = id.split("?")[0];
      if (cleanId === zhCatalogPath) {
        const zh = JSON.parse(readFileSync(zhPath, "utf8")) as Record<string, string>;
        const diff = Object.fromEntries(Object.entries(zh).filter(([k, v]) => k !== v));
        return `export const zhCatalog = ${JSON.stringify(diff)};\n`;
      }
      if (cleanId === enCatalogPath) {
        return `export const initialEnCatalog = {};\nexport const loadEnCatalog = () => import("../internal/localization/en.json").then(m => m.default);\n`;
      }
      if (cleanId === launcherCatalogsPath) {
        const en = JSON.parse(readFileSync(enPath, "utf8")) as Record<string, string>;
        const zh = JSON.parse(readFileSync(zhPath, "utf8")) as Record<string, string>;
        const usedKeys = new Set<string>();
        for (const file of launcherSources) {
          const source = readFileSync(file, "utf8");
          for (const match of source.matchAll(/["']([^"'\n\\]+)["']/g)) {
            const key = match[1];
            if (key && Object.hasOwn(en, key)) usedKeys.add(key);
          }
        }
        const enSub: Record<string, string> = {};
        const zhSub: Record<string, string> = {};
        for (const key of usedKeys) {
          enSub[key] = en[key]!;
          if (zh[key] !== key) zhSub[key] = zh[key]!;
        }
        return `export const launcherCatalogs = ${JSON.stringify({ en: enSub, zh: zhSub })};\n`;
      }
      return null;
    },
  };
}

export default defineConfig({
  plugins: [slimLocalizationPlugin(), tailwindcss()],
  // The launcher panel loads its own small page instead of the main app bundle.
  build: { rollupOptions: { input: { main: "index.html", launcher: "launcher.html", battery: "battery.html" } } },
  server: {
    // The app loads this address during `mygo dev` (devUrl in mygo.json).
    port: 5173,
    strictPort: true,
    // The development app and the packaged builds are not the page's.
    watch: { ignored: ["**/.mygo/**", "**/build/**"] },
  },
});

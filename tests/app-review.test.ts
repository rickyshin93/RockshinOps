import { afterAll, beforeAll, expect, test } from "bun:test";
import { bindAppUninstall, installedAppsView } from "../src/app-uninstall";
import { i18n, t } from "../src/i18n";
import type { AppReview } from "../src/mygo";

const app = { name: "Example", path: "/Applications/Example.app" };
const extra = "/Library/Example";
const quick: AppReview = { app, bundleId: "example", files: [{ path: app.path, reason: "应用包" }], scanIssues: [], reviewId: 2 };
const full = { ...quick, files: [...quick.files, { path: extra, reason: "缓存" }] };
const previous = { mygo: (globalThis as any).mygo, document: globalThis.document, language: i18n.language };
const handlers: Record<string, (e: any) => void> = {};
const click = (dataset: Record<string, string>) => handlers.click!({ target: { closest: () => ({ dataset }) } });
const check = (dataset: Record<string, string>) => handlers.change!({ target: { checked: true, dataset } });
const flush = () => new Promise<void>(resolve => setTimeout(resolve, 0));
let review = Promise.withResolvers<AppReview>();
let failReload = false;

beforeAll(async () => {
  await i18n.changeLanguage("en");
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  (globalThis as any).mygo = { callWith: async (method: string, args: unknown[]) => {
    switch (method) {
      case "Storage.InstalledApps": if (failReload) throw Error("list offline"); return [app];
      case "Storage.ReviewAppQuick": return quick;
      case "Storage.ReviewApp": return review.promise;
      case "Storage.RemoveAppFiles": return { succeeded: args[1], failed: [] };
      default: throw Error(method);
    }
  } };
  bindAppUninstall({ addEventListener: (key: string, handler: (e: any) => void) => { handlers[key] = handler; } } as unknown as HTMLElement, () => {});
});
afterAll(async () => {
  click({ action: "running-apps" });
  (globalThis as any).mygo = previous.mygo;
  globalThis.document = previous.document;
  await i18n.changeLanguage(previous.language);
});

async function openReview() {
  failReload = false;
  review = Promise.withResolvers<AppReview>();
  click({ action: "installed-apps" });
  await flush();
  click({ reviewApp: app.path });
  await flush();
  expect(installedAppsView("")).toContain("stop-app-search");
}

test.each(["select all", "single checkbox"])("only explicit select all follows later discoveries (%s)", async mode => {
  await openReview();
  const all = mode === "select all";
  check(all ? { appSelectAll: "true" } : { appFile: app.path });
  review.resolve(full);
  await flush();
  const confirm = installedAppsView("").split("<dialog")[1]!;
  expect(confirm).toContain(app.path);
  expect(confirm.includes(extra)).toBe(all);
});

test("list failure after removal preserves the receipt without stale app buttons", async () => {
  await openReview();
  review.resolve(full);
  await flush();
  check({ appFile: app.path });
  failReload = true;
  handlers.submit!({ submitter: { hasAttribute: (name: string) => name === "data-confirm-uninstall" } });
  await flush();
  const html = installedAppsView("");
  expect(html).toContain("list offline");
  expect(html).toContain(t("已将 {{count}} 项移入废纸篓。", { count: 1 }));
  expect(html).not.toContain('data-review-app=');
  expect(html).toContain('data-action="installed-apps"');
});

test("installed app search accepts pasted names with whitespace", () => {
  const html = installedAppsView(" Example ", { apps: [app], review: null, selection: [], busy: false, searching: false, message: "", outcome: null });
  expect(html).toContain('data-review-app=');
});

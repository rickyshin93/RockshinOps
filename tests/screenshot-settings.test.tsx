import { expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { ScreenshotGroup } from "../src/screenshot-settings";
import { createScreenshotStore } from "../src/screenshot-store";
import type { ScreenshotStatus } from "../src/mygo";
import "../src/i18n";

function setup(supported = true) {
  let requests = 0;
  let current: ScreenshotStatus = {
    supported, permission: false, registered: false, error: "",
    settings: { enabled: false, shortcut: "Alt+A", recordingShortcut: "Alt+Shift+R", saveDir: "~/Desktop", format: "png" },
  };
  const store = createScreenshotStore({
    screenshotConfiguration: async () => current,
    requestScreenshotPermission: async () => { requests++; return { ...current, permission: true }; },
    saveScreenshotSettings: async settings => {
      if (settings.shortcut === "Cmd+Space") throw new Error("Shortcut taken");
      current = { ...current, settings, registered: settings.enabled };
      return current;
    },
  });
  return { store, requests: () => requests, render: () => renderToStaticMarkup(<ScreenshotGroup store={store} />) };
}

test("capture is opt-in, reports failed shortcuts and only requests access explicitly", async () => {
  const { store, requests, render } = setup();
  await store.refresh();
  expect(render()).toContain('data-action="toggle-screenshot"');
  expect(render()).not.toContain("request-screenshot-permission");
  expect(render()).toContain('aria-labelledby="recording-shortcut"');
  await store.save({ recordingShortcut: "Alt+Shift+P" });
  await store.save({ enabled: true, format: "jpg" });
  expect(render()).toContain("request-screenshot-permission");
  await store.save({ shortcut: "Cmd+Space" });
  expect(render()).toContain("Shortcut taken");
  expect(store.get().value?.settings).toMatchObject({ enabled: true, shortcut: "Alt+A", recordingShortcut: "Alt+Shift+P", format: "jpg" });
  expect(requests()).toBe(0);
  await store.request();
  expect(requests()).toBe(1);
  expect(render()).not.toContain("request-screenshot-permission");
});

test("unsupported platforms expose no capture actions", async () => {
  const { store, render } = setup(false);
  await store.refresh();
  expect(render()).toBe("");
  await store.save({ enabled: true });
  expect(store.get().value?.settings.enabled).toBe(false);
});

test("returning from System Settings rechecks permission after an outstanding request", async () => {
  const status: ScreenshotStatus = {
    supported: true, permission: false, registered: true, error: "",
    settings: { enabled: true, shortcut: "Alt+A", recordingShortcut: "Alt+Shift+R", saveDir: "~/Desktop", format: "png" },
  };
  let reads = 0;
  const store = createScreenshotStore({
    screenshotConfiguration: async () => { reads++; return { ...status }; },
    requestScreenshotPermission: async () => ({ ...status }),
    saveScreenshotSettings: async () => { throw new Error("unexpected save"); },
  });
  await store.refresh();
  const request = store.request();
  status.permission = true;
  void store.refresh();
  void store.refresh();
  expect(store.save({ format: "jpg" })).toBeUndefined();
  await request;
  expect(store.get().value?.permission).toBe(true);
  expect(reads).toBe(2);
  expect(store.get().busy).toBe(false);
});

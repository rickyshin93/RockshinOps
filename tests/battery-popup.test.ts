import { expect, test } from "bun:test";
import { i18n } from "../src/i18n";

test("the charge panel waits for its first reading and presents the measured result even on error", async () => {
  const initial = { mygo: globalThis.mygo, document: globalThis.document, language: i18n.language };
  const reading = Promise.withResolvers<void>();
  const started = Promise.withResolvers<void>();
  const shown = Promise.withResolvers<number>();
  const panel = {
    textContent: "", addEventListener() {},
    getBoundingClientRect: () => ({ height: panel.textContent === "Battery unavailable" ? 81.5 : 34 }),
  };
  const runtime = {
    locale: "zh", on() {},
    async callWith(method: string, args: number[]) {
      if (method === "Battery.ChargePanel") { started.resolve(); return reading.promise; }
      if (method === "Battery.PresentChargePanel") { shown.resolve(args[0]!); return; }
      throw new Error(method);
    },
  };
  try {
    Object.assign(globalThis, {
      mygo: runtime,
      document: { documentElement: {}, getElementById: () => panel, addEventListener() {} },
    });
    await import("../src/battery-popup");
    await started.promise;
    expect(panel.textContent).toBe("");
    reading.reject("Battery unavailable");
    expect(await shown.promise).toBe(82);
  } finally {
    Object.assign(globalThis, { mygo: initial.mygo, document: initial.document });
    await i18n.changeLanguage(initial.language);
  }
});

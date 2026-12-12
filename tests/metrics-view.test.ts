import { expect, test } from "bun:test";
import { renderBody, type ViewState } from "../src/views";
import { t } from "../src/i18n";

function view(page: ViewState["page"], sample: object) {
  const previous = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    return renderBody({ page, info: { machine: { platform: "darwin" }, displays: [] },
      snapshot: { updatedAt: "2026-01-01T00:00:00Z", ...sample }, range: 60, history: [], query: "" } as ViewState);
  } finally { globalThis.document = previous; }
}

const disk = { volume: { available: 0, total: 0 }, capacityError: "denied", readBytes: 0, writeBytes: 0, ready: false, error: "" };

test("failed capacity does not present an empty disk or suppress measured I/O", () => {
  const html = view("disk", { disk: { ...disk, writeBytes: 500_000_000 } });
  expect(html).toContain("denied");
  expect(html).not.toContain("100.0%");
  expect(html).not.toContain("value-total");
  expect(html).toContain("500.0 MB");
});

test("failed I/O does not report zero totals or suppress valid free space", () => {
  const html = view("disk", { disk: { ...disk, capacityError: "", volume: { available: 25e9, total: 100e9 }, error: "I/O failed" } });
  expect(html).toContain("25.0%");
  expect(html).not.toContain(">0.0 GB<");
  expect(html).not.toContain(t("采样中"));
});

test("system totals require an included interface, even before the second rate sample", () => {
  const network = { ready: false, received: 0, sent: 0, interfaces: [] };
  expect(view("network", { network: { ...network, error: "no counters" } })).not.toContain("0.0 GB");
  expect(view("network", { network })).not.toContain("0.0 GB");
  expect(view("network", { network: { ...network, interfaces: [{ name: "en0", included: true, received: 0, sent: 0 }] } })).toContain("<strong>0.0 GB</strong>");
});

test("unavailable uptime and process count do not become a future boot time and zero processes", () => {
  const html = view("about", { disk, uptimeSeconds: -1, processCount: 0, processError: "denied" });
  for (const label of ["启动时间", "进程"]) {
    expect(html).toContain(`<dt>${t(label)}</dt><dd><span class="unavailable">`);
  }
});

import { expect, test } from "bun:test";
import { renderBody, type ViewState } from "../src/views";
import { t } from "../src/i18n";

function view(page: ViewState["page"], sample: object, platform = "darwin") {
  const previous = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    return renderBody({ page, info: { machine: { platform }, displays: [] },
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
  expect(html).not.toContain(">0 B<");
  expect(html).not.toContain(t("采样中"));
});

test("system totals require an included interface, even before the second rate sample", () => {
  const network = { ready: false, received: 0, sent: 0, interfaces: [] };
  expect(view("network", { network: { ...network, error: "no counters" } })).not.toContain("<strong>0 B</strong>");
  expect(view("network", { network })).not.toContain("<strong>0 B</strong>");
  expect(view("network", { network: { ...network, interfaces: [{ name: "en0", included: true, received: 0, sent: 0 }] } })).toContain("<strong>0 B</strong>");
});

test("unavailable uptime and process count do not become a future boot time and zero processes", () => {
  const html = view("about", { disk, uptimeSeconds: -1, processCount: 0, processError: "denied" });
  for (const label of ["启动时间", "进程"]) {
    expect(html).toContain(`<dt>${t(label)}</dt><dd><span class="unavailable">`);
  }
});

test("overview distinguishes missing readings from pending samples and real zero", () => {
  const base = { disk, cpu: { ready: false, error: "failed" }, memory: { total: 0, used: 0 }, gpu: { available: false, error: "unsupported" },
    network: { ready: false, interfaces: [] }, battery: { present: false }, topCPU: [], topMemory: [] };
  const html = view("overview", base);
  expect(html).not.toContain("NaN");
  expect(html).not.toContain(t("估算中"));
  expect(html.match(new RegExp('class="waiting-value">' + t("不可用"), "g"))?.length).toBe(6);
  expect(view("overview", { ...base, cpu: { ready: false, error: "" } })).toContain('class="waiting-value">' + t("采样中"));
  expect(view("overview", { ...base, battery: { present: true, percent: 0, minutes: 0 } })).toContain(t("不到 1 分钟"));
});

test("zero battery power has no direction, and a sub-minute estimate is not pending", () => {
  const html = view("energy", { battery: { present: true, watts: 0, minutes: 0, percent: 0 }, topCPU: [], powerAssertions: { items: [] } });
  expect(html).toContain("0.0 W");
  expect(html).not.toMatch(/data-charge-input|data-charge=/);
  expect(html).not.toContain('class="power-flow');
  expect(html).not.toContain("flow-link active");
  expect(html).toContain('data-action="toggle-charge-management"');
  expect(html).not.toContain('data-metric="battery"');
  expect(html).not.toContain(t("（输出）"));
  expect(html).not.toContain(t("（充入）"));
  expect(html).toContain(t("不到 1 分钟"));
});

test("Windows does not report a time-to-full estimate from battery life remaining", () => {
  const charging = { present: true, externalPower: true, charging: true, percent: 40, minutes: -1 };
  const sample = { battery: charging, topCPU: [], powerAssertions: { items: [] } };
  expect(view("energy", sample, "windows")).not.toContain(t("估算中"));
  expect(view("energy", sample, "darwin")).toContain(t("估算中"));
});

test("Energy names a system power source only when it supplied a reading", () => {
  const sample = (powerTelemetry: string, systemWatts: number | null) => ({
    battery: { present: true, percent: 72, minutes: -1, systemWatts, powerTelemetry },
    topCPU: [], powerAssertions: { items: [] },
  });
  for (const platform of ["windows", "linux", "darwin"]) {
    expect(view("energy", sample("", null), platform)).not.toContain("AppleSmartBattery");
  }
  expect(view("energy", sample("AppleSmartBattery", null))).not.toContain("PowerTelemetryData.SystemLoad");
  expect(view("energy", sample("AppleSmartBattery", 0))).toContain("PowerTelemetryData.SystemLoad");
  expect(view("energy", sample("AppleSMC", 8))).toContain("PSTR");
});

test("the GPU page names only the collector that supplied the reading", () => {
  for (const [platform, source] of [["windows", "NVIDIA SMI"], ["linux", "AMD sysfs"], ["linux", "NVIDIA SMI"]] as const) {
    const html = view("gpu", { gpu: { available: true, name: "Test", usage: 20, memory: 1e9, source } }, platform);
    expect(html).toContain(`<dt>${t("来源")}</dt><dd>${source}</dd>`);
    expect(html).not.toContain("AMD sysfs / NVIDIA SMI");
  }
});

test("small interface and disk counters remain distinguishable from zero", () => {
  const network = { ready: false, received: 850, sent: 2048, interfaces: [{ name: "en0", included: true, received: 850, sent: 2048 }] };
  const details = view("network", { network });
  expect(details).toContain("<strong>850 B</strong>");
  expect(details).toContain("<td>2.0 KB</td>");
  expect(view("disk", { disk: { ...disk, writeBytes: 512, readBytes: 8192 } })).toContain("8.2 KB");
});

test("missing disk capacity does not make a zero-sized volume look fully writable", () => {
  const html = view("disk", { disk: { ...disk, capacityError: "" } });
  expect(html).not.toContain("100.0%");
  expect(html).not.toContain('class="value-total"');
});

test("sub-percent CPU activity is not displayed as idle in the core chart", () => {
  const cpu = { ready: true, user: 0.7, system: 0, usage: 0.7, cores: [0.7, 0] };
  const html = view("cpu", { cpu, sensors: { cpu: null }, topCPU: [] }, "linux");
  expect(html).toContain('class="hw-core-pct">0.7%</span>');
  expect(html).toContain('class="hw-core-pct">0%</span>');
});

test("failed process enumeration is not presented as waiting for the first sample", () => {
  const cpu = { ready: false, cores: [], error: "" };
  const html = view("cpu", { cpu, processError: "list failed", topCPU: [] }, "linux");
  expect(html).toContain(t("无法读取进程"));
  expect(html).not.toContain(t("等待进程采样"));
});

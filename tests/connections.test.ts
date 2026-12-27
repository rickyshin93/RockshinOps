import { expect, test } from "bun:test";
import { connectionRows, nextConnectionSort, splitEndpoint } from "../src/connections";
import { actionControls, connectionSubtitle, processSubtitle, renderBody, type ViewState } from "../src/views";
import type { Connection, Process } from "../src/mygo";
import { i18n, t } from "../src/i18n";

test.each([
  ["127.0.0.1:443", "127.0.0.1", "443"],
  ["[fe80::1%en0]:5173", "fe80::1%en0", "5173"],
  ["*:80", "*", "80"],
  ["example.local", "example.local", ""],
  ["", "", ""],
])("separates native endpoint %s without assuming its service", (endpoint, host, port) => {
  expect(splitEndpoint(endpoint)).toEqual({ host, port });
});

const connection: Connection = { pid: 42, processIdentity: "111", process: "Chrome He", userId: "501", protocol: "TCP", family: "IPv6", local: "[::1]:54321", remote: "[2001:db8::1]:443", state: "ESTABLISHED" };
const process = { pid: 42, identity: "111", name: "Chrome Helper", app: "/Applications/Chrome.app", path: "/Applications/Chrome.app/Contents/Helper" } as Process;

test("a stale listener keeps its sampled name when another process reuses its PID", () => {
  const bound = { ...connection, state: "LISTEN", processIdentity: "111", remote: "" };
  const rows = connectionRows([bound], [{ ...process, name: "Replacement", identity: "222" }], "");
  expect(rows[0]).toMatchObject({ process: connection.process, path: "" });
});

test("an unidentified socket never picks up a later process with the same PID", () => {
  for (const identity of [undefined, "", "0"]) {
    const [row] = connectionRows([{ ...connection, processIdentity: identity }], [process], "");
    expect(row).toMatchObject({ stale: true, process: "Chrome He", path: "" });
  }
});

test("header sorting toggles direction and sorts numeric ports with missing values last", () => {
  const items = [443, 80, 9].map((port, index) => ({ ...connection, pid: index, remote: `127.0.0.1:${port}` }));
  items.push({ ...connection, pid: 3, remote: "", local: "host" });
  const ascending = nextConnectionSort(null, "port");
  expect(connectionRows(items, [], "", ascending).map(row => row.pid)).toEqual([2, 1, 0, 3]);
  const descending = nextConnectionSort(ascending, "port");
  expect(connectionRows(items, [], "", descending).map(row => row.pid)).toEqual([0, 1, 2, 3]);
  expect(nextConnectionSort(descending, "process")).toEqual({ key: "process", direction: "ascending" });
  expect(connectionRows(items, [], "443", descending)).toHaveLength(1);
  expect(items.map(row => row.pid)).toEqual([0, 1, 2, 3]);
});

test.each(["process", "host", "protocol", "state"] as const)("sorts %s in both directions", key => {
  const items = [
    { ...connection, pid: 1, process: "Zulu", remote: "10.0.0.10:80", protocol: "UDP", state: "LISTEN" },
    { ...connection, pid: 2, process: "Alpha", remote: "10.0.0.2:80", protocol: "TCP", state: "ESTABLISHED" },
  ];
  expect(connectionRows(items, [], "", { key, direction: "ascending" }).map(row => row.pid)).toEqual([2, 1]);
  expect(connectionRows(items, [], "", { key, direction: "descending" }).map(row => row.pid)).toEqual([1, 2]);
});

test("uses exact PID metadata for name and icon, and filters complete names and endpoints", () => {
  expect(connectionRows([connection], [process], "chrome helper")).toMatchObject([{ process: "Chrome Helper", path: "/Applications/Chrome.app" }]);
  expect(connectionRows([connection], [], " 2001:db8::1 ")).toHaveLength(1);
  expect(connectionRows([connection], [], "42")).toHaveLength(1);
  expect(connectionRows([connection], [{ ...process, pid: 43 }], "helper")).toHaveLength(0);
  expect(connectionRows([connection], [], "")[0]).toMatchObject({ process: "Chrome He", path: "" });
});

test.each(["rtt", "download", "upload", "received", "sent"] as const)("sorts measured %s numerically with unavailable values last", key => {
  const items = [100, 9, 0, null].map((value, pid) => ({ ...connection, pid, metrics: { rtt: value, download: value, upload: value, received: value, sent: value } }));
  expect(connectionRows(items, [], "", { key, direction: "ascending" }).map(row => row.pid)).toEqual([2, 1, 0, 3]);
  expect(connectionRows(items, [], "", { key, direction: "descending" }).map(row => row.pid)).toEqual([0, 1, 2, 3]);
});

test("connection filters match the displayed language, address family and original status", async () => {
  const language = i18n.language;
  try {
    for (const locale of ["zh", "en"]) {
      await i18n.changeLanguage(locale);
      for (const search of [t("已连接"), "ESTABLISHED", "ipv6"]) {
        expect(connectionRows([connection], [], search)).toHaveLength(1);
      }
    }
  } finally {
    await i18n.changeLanguage(language);
  }
});

test("portable socket statuses display localized labels and sort unknowns last", () => {
  const previousDocument = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const items = [{ ...connection, protocol: "UDP", state: "NONE" }, { ...connection, state: "SYN_RECEIVED" }];
    const state = { page: "connections", connections: { items, warning: "" }, info: { machine: { platform: "windows" } }, snapshot: {}, query: "" } as ViewState;
    const html = renderBody(state);
    expect(html).toContain(`title="SYN_RECEIVED">${t("连接中")}</td>`);
    expect(html).toContain('title="NONE">—</td>');
    for (const direction of ["ascending", "descending"] as const) {
      expect(connectionRows(items, [], "", { key: "state", direction }).at(-1)?.state).toBe("NONE");
    }
  } finally {
    globalThis.document = previousDocument;
  }
});

test("connection view keeps unavailable telemetry explicit and exposes pause without metric ranges", () => {
  const previousDocument = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const state = { page: "connections", connections: { items: [connection], updatedAt: "2026-10-29T01:00:00Z", warning: "" }, processes: { items: [process] }, info: { machine: { platform: "darwin" } }, snapshot: {}, connectionError: "", query: "", paused: false } as ViewState;
    const html = renderBody(state);
    expect(html.match(/<th scope=/g)).toHaveLength(10);
    expect(html.match(/data-connection-sort=/g)).toHaveLength(10);
    expect(renderBody({ ...state, connectionSort: { key: "port", direction: "descending" } })).toContain('aria-sort="descending"');
    expect(html.match(/class="connection-unavailable"/g)).toHaveLength(5);
    expect(html).not.toContain("0 B/s");
    const stale = renderBody({ ...state, connectionError: "collection failed" });
    expect(stale).toContain("connection-table");
    expect(stale).toContain("collection failed");
    expect(stale).toContain(t("更新中断 · 上次数据"));
    const measured = renderBody({ ...state, connections: { ...state.connections!, items: [{ ...connection, metrics: { rtt: 12.3, download: 0, upload: 1500, received: 1200000, sent: null } }] } });
    expect(measured).toContain("12.3 ms");
    expect(measured).toContain("0 B/s");
    expect(measured).toContain("1.5 KB/s");
    expect(measured).toContain("1.2 MB");
    expect(measured.match(/class="connection-unavailable"/g)).toHaveLength(1);
    expect(measured).toContain(t("TCP 平均往返时间，不是 ping 延迟。"));
    for (const [received, label] of [[0, "0 B"], [531, "531 B"], [12300, "12.3 KB"]] as const) {
      const small = renderBody({ ...state, connections: { ...state.connections!, items: [{ ...connection, metrics: { rtt: null, download: null, upload: null, received, sent: null } }] } });
      expect(small).toContain(`>${label}</td>`);
    }
    expect(html).toContain("2001:db8::1");
    expect(html).toContain("appicon://localhost/?path=%2FApplications%2FChrome.app");
    expect(html).toContain("PID 42");
    expect(html).toContain("[::1]:54321");
    for (const [code, label] of [["SYN_RCVD", "连接中"], ["FIN_WAIT_1", "关闭中"], ["FIN_WAIT_2", "关闭中"]] as const) {
      const status = renderBody({ ...state, connections: { ...state.connections!, items: [{ ...connection, state: code }] } });
      expect(status).toContain(`title="${code}">${t(label)}</td>`);
    }
    const listener = { ...state.connections!, items: [{ ...connection, state: "LISTEN", processIdentity: "111", remote: "" }] };
    const owner = (identity: string) => renderBody({ ...state, connections: listener, processes: { ...state.processes!, items: [{ ...process, identity }] } });
    expect(owner("111")).toContain('data-process="42"');
    expect(owner("222")).not.toContain('data-process="42"');
    expect(owner("222")).toContain('class="connection-process" disabled');
    expect(actionControls(state)).toContain('data-action="pause"');
    expect(actionControls(state)).not.toContain("data-range=");
    expect(actionControls({ ...state, paused: true })).toContain('aria-pressed="true"');
    expect(connectionSubtitle({ ...state, query: "no match" })).toContain("0 / 1");
    expect(renderBody({ ...state, query: "no match" })).not.toContain('<table');
    expect(renderBody({ ...state, connectionError: "Read failed" })).toContain("Read failed");
  } finally { globalThis.document = previousDocument; }
});

test("process details show measured values and handle a process leaving the snapshot", () => {
  const previousDocument = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const item = { ...process, identity: "123456", cpu: 12, cpuReady: true, memory: 1024, threads: 3, userId: 501, ioReady: false, own: true } as Process;
    const state = { page: "processes", snapshot: {}, processes: { items: [item], total: 1, skipped: 0, updatedAt: "2026-10-29T01:00:00Z" }, selectedProcess: { pid: 42, identity: item.identity }, info: { machine: { platform: "darwin" } }, query: "", sort: "cpu", paused: false } as ViewState;
    const html = renderBody(state);
    expect(html).toContain('data-select-process="42" aria-pressed="true"');
    expect(html).toContain("PID 42");
    expect(html).toContain("501");
    expect(html).toContain("/Applications/Chrome.app/Contents/Helper");
    expect(html).toContain(t("当前采集源未提供单进程 GPU、功率或 CPU 时间；用户列显示 UID。"));
    expect(html).not.toContain("data-action=\"kill");
    expect(html).toContain('data-action="quit-process"  title=');
    expect(html).toContain('data-action="force-quit-process"  class=');
    const reused = renderBody({ ...state, processes: { ...state.processes!, items: [{ ...item, identity: "999", name: "Replacement" }] } });
    expect(reused).toContain(t("进程可能已退出或不再可见。"));
    expect(reused).not.toContain('aria-pressed="true"');
    expect(reused).not.toContain('data-action="force-quit-process"');
    const other = renderBody({ ...state, processAction: { pid: 42, identity: "999", busy: false, error: false, message: "sent to another process" } });
    expect(other).not.toContain("sent to another process");
    for (const invalid of [{ ...item, identity: "0" }, { ...item, pid: 1 }, { ...item, name: "" }]) {
      const readOnly = renderBody({ ...state, selectedProcess: invalid, processes: { ...state.processes!, items: [invalid] } });
      expect(readOnly).toContain('data-action="force-quit-process" disabled');
    }
    const unknownUID = renderBody({ ...state, processes: { ...state.processes!, items: [{ ...item, userId: -1 }] } });
    expect(unknownUID).not.toContain("UID -1");
    expect(unknownUID).not.toContain("<td>-1</td>");
    const root = renderBody({ ...state, processes: { ...state.processes!, items: [{ ...item, userId: 0 }] } });
    expect(root).toContain("UID 0");
    const app = renderBody({ ...state, page: "apps", processes: { ...state.processes!, items: [{ ...item, app: "/Applications/Fixture.APP" }] } });
    expect(app).toContain("<strong>Fixture</strong>");
    const pending = renderBody({ ...state, processAction: { pid: 42, identity: item.identity, busy: true, error: false, message: "Sending" } });
    expect(pending).toContain('data-action="quit-process" disabled');
    expect(pending).toContain('data-action="force-quit-process" disabled');
    expect(pending).toContain('role="status">Sending');
    expect(renderBody({ ...state, processAction: { pid: 42, identity: item.identity, busy: false, error: true, message: "Permission denied" } })).toContain('role="alert">Permission denied');
    expect(actionControls(state)).toContain('data-action="pause"');
    expect(renderBody({ ...state, processes: { ...state.processes!, items: [] } })).toContain(t("进程可能已退出或不再可见。"));
    const scoped = { ...state, selectedProcess: null, processes: { ...state.processes!, items: [item, { ...item, pid: 9, name: "daemon", app: "", own: false, memory: 2048 }, { ...item, pid: 7, name: "shell", app: "" }] } };
    const visiblePids = (value: ViewState) => [...renderBody(value).matchAll(/<tr[^>]*data-select-process="(\d+)"/g)].map(match => Number(match[1]));
    expect(visiblePids({ ...scoped, processScope: "apps" })).toEqual([42]);
    expect(visiblePids({ ...scoped, processScope: "mine" })).toEqual([7, 42]);
    expect(visiblePids({ ...scoped, processScope: "system" })).toEqual([9]);
    expect(visiblePids({ ...scoped, processOrder: { key: "memory", descending: true } })).toEqual([9, 7, 42]);
    expect(visiblePids({ ...scoped, processOrder: { key: "pid", descending: false } })).toEqual([7, 9, 42]);
    expect(visiblePids({ ...scoped, query: "shell" })).toEqual([7]);
    expect(visiblePids({ ...scoped, query: "  shell  " })).toEqual([7]);
    const mixed = { ...state, processes: { ...state.processes!, items: [
      { ...item, pid: 1, cpu: 0, cpuReady: false, userId: -1 },
      { ...item, pid: 2, cpu: 0, userId: 0 }, item,
    ] } };
    for (const key of ["cpu", "userId"] as const) {
      expect(visiblePids({ ...mixed, processOrder: { key, descending: false } })).toEqual([2, 42, 1]);
      expect(visiblePids({ ...mixed, processOrder: { key, descending: true } })).toEqual([42, 2, 1]);
    }
    expect(visiblePids({ ...mixed, sort: "cpu" })).toEqual([42, 2, 1]);
  } finally { globalThis.document = previousDocument; }
});

test("process links match the sampled PID or bundle exactly, while typing keeps substring search", () => {
  const before = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const item = { ...process, identity: "111", cpu: 0, cpuReady: true, memory: 1, threads: 1, userId: 0 };
    const neighbor = { ...item, pid: 142, identity: "222", app: item.app + "2", path: item.app + "2/Helper" };
    const state = { page: "processes", snapshot: {}, processes: { items: [item, neighbor], total: 2, skipped: 0, updatedAt: "2026-10-29T01:00:00Z" },
      info: { machine: { platform: "darwin" } }, query: "42", sort: "cpu" } as ViewState;
    const target = { pid: item.pid, identity: item.identity };
    expect(renderBody(state)).toContain('data-select-process="142"');
    const linked = renderBody({ ...state, processTarget: target });
    expect(linked).toContain('data-select-process="42"');
    expect(linked).not.toContain('data-select-process="142"');
    expect(renderBody({ ...state, processTarget: { pid: 42, identity: "old" } })).not.toContain("data-select-process=");
    const app = renderBody({ ...state, query: item.app, processTarget: { app: item.app } });
    expect(app).toContain('data-select-process="42"');
    expect(app).not.toContain('data-select-process="142"');
  } finally { globalThis.document = before; }
});

test("partially sampled apps sort below fully measured CPU readings", () => {
  const before = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const item = { ...process, cpu: 80, cpuReady: true, memory: 1 };
    const html = renderBody({ page: "apps", snapshot: {}, query: "", sort: "cpu", info: { machine: { platform: "darwin" } },
      processes: { items: [item, { ...item, cpu: 0, cpuReady: false }, { ...item, app: "/Idle.app", cpu: 0 }] } } as ViewState);
    expect(html.indexOf('data-app="/Idle.app"')).toBeLessThan(html.indexOf('data-app="/Applications/Chrome.app"'));
  } finally { globalThis.document = before; }
});

test("search by a helper PID finds its entire running app", () => {
  const before = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const item = { ...process, cpu: 10, cpuReady: true, memory: 1024 ** 2 };
    const state = { page: "apps", snapshot: {}, query: " 79 ", sort: "cpu", info: { machine: { platform: "darwin" } },
      processes: { items: [item, { ...item, pid: 79 }, { ...item, pid: 81, app: "/Other.app" }] } } as ViewState;
    const html = renderBody(state);
    expect(html).toContain('data-app="/Applications/Chrome.app"');
    expect(html).toContain("2.0 MiB");
    expect(html).not.toContain('data-app="/Other.app"');
    expect(renderBody({ ...state, query: "  Chrome  " })).toContain("2.0 MiB");
    expect(renderBody({ ...state, query: "7" })).not.toContain('data-app="/Applications/Chrome.app"');
  } finally { globalThis.document = before; }
});

test("unavailable thread counts do not look like zero or lower the process total", () => {
  const previous = globalThis.document;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const items = [{ ...process, memory: 1234, threads: 0 }, { ...process, pid: 64, memory: 5678, threads: 4 }];
    const state = { page: "processes", processes: { items }, info: { machine: { platform: "linux" } }, query: "", processOrder: { key: "threads", descending: false }, snapshot: {} } as unknown as ViewState;
    const html = renderBody(state);
    expect(processSubtitle(state)).not.toContain(`4 ${t("个线程")}`);
    expect(html.indexOf('data-select-process="64"')).toBeLessThan(html.indexOf('data-select-process="42"'));
    expect(html).not.toContain("<td>0</td>");
    expect(renderBody({ ...state, selectedProcess: { pid: 42, identity: "111" } })).not.toContain(`${t("线程")}</dt><dd>0</dd>`);
  } finally { globalThis.document = previous; }
});

test("failed process sampling never describes the cached process count as current", () => {
  const state = { page: "processes", processError: "denied", processes: { items: [{ threads: 40 }] } } as ViewState;
  expect(processSubtitle(state)).toContain(t("无法读取进程"));
  expect(processSubtitle({ ...state, processes: null })).toContain(t("无法读取进程"));
});

test("connection subtitle names a failed first read, and flags subsequent stale data", () => {
  const state = { page: "connections", connectionError: "offline", connections: null, query: "" } as ViewState;
  expect(connectionSubtitle(state)).toContain(t("无法读取连接"));
  const cached = { ...state, connections: { items: [connection], updatedAt: "2026-12-13T00:00:00Z", warning: "" } };
  expect(connectionSubtitle(cached)).toContain(t("更新中断 · 上次数据"));
  expect(connectionSubtitle({ ...cached, connectionMode: "ports" })).toContain(t("更新中断 · 上次数据"));
});

test("cached connection rows stay accurate across scroll shifts, query changes and language switches", async () => {
  const previousDocument = globalThis.document;
  const previousLanguage = i18n.language;
  globalThis.document = { createElementNS: () => ({ setAttribute() {}, appendChild() {}, outerHTML: "<svg></svg>" }) } as unknown as Document;
  try {
    const items = [
      { ...connection, pid: 1, process: "Alpha", state: "ESTABLISHED" },
      { ...connection, pid: 2, process: "Beta", state: "LISTEN" },
    ];
    const base = {
      page: "connections",
      connections: { items, updatedAt: "2026-12-13T00:00:00Z", warning: "" },
      processes: { items: [] },
      info: { machine: { platform: "darwin" } },
      snapshot: {},
      query: "",
      connectionSort: { key: "process", direction: "ascending" },
      tableWindow: { start: 0, count: 1, rowHeight: 34 },
    } as unknown as ViewState;
    expect(renderBody(base)).toContain("Alpha");
    expect(renderBody({ ...base, tableWindow: { start: 1, count: 1, rowHeight: 34 } })).toContain("Beta");
    await i18n.changeLanguage("zh");
    const zhQuery = { ...base, query: t("监听中"), tableWindow: { start: 0, count: 10, rowHeight: 34 } };
    expect(connectionSubtitle(zhQuery)).toContain("1 / 2");
    expect(renderBody(zhQuery)).toContain("Beta");
    await i18n.changeLanguage("en");
    expect(connectionSubtitle(zhQuery)).toContain("0 / 2");
  } finally {
    await i18n.changeLanguage(previousLanguage);
    globalThis.document = previousDocument;
  }
});

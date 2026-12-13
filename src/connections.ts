import { t } from "./i18n";
import type { Connection, Process } from "./mygo";

export type ConnectionSortKey = "process" | "host" | "port" | "protocol" | "state" | "rtt" | "download" | "upload" | "received" | "sent";
export interface ConnectionSort { key: ConnectionSortKey; direction: "ascending" | "descending" }

export function nextConnectionSort(current: ConnectionSort | null, key: ConnectionSortKey): ConnectionSort {
  return { key, direction: current?.key === key && current.direction === "ascending" ? "descending" : "ascending" };
}

export function splitEndpoint(endpoint: string): { host: string; port: string } {
  const separator = endpoint.lastIndexOf(":");
  if (separator < 0) return { host: endpoint, port: "" };
  const rawHost = endpoint.slice(0, separator);
  const host = rawHost.length >= 2 && rawHost.charCodeAt(0) === 91 && rawHost.charCodeAt(rawHost.length - 1) === 93
    ? rawHost.slice(1, -1)
    : rawHost;
  return { host, port: endpoint.slice(separator + 1) };
}

const connectionCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: "base" });

export function connectionOwner(connection: Connection, byPID: Map<number, Process>) {
  const identity = connection.processIdentity;
  if (!identity || identity === "0") return undefined;
  const process = byPID.get(connection.pid);
  return process?.identity === identity ? process : undefined;
}

export function connectionStatus(status: string): string {
  switch (status) {
    case "ESTABLISHED": return t("已连接");
    case "LISTEN": return t("监听中");
    case "SYN_RECEIVED": case "SYN_SENT": case "SYN_RECV": case "SYN_RCVD": return t("连接中");
    case "DELETE": case "TIME_WAIT": case "CLOSE_WAIT": case "FIN_WAIT1": case "FIN_WAIT2": case "FIN_WAIT_1": case "FIN_WAIT_2": case "LAST_ACK": case "CLOSING": return t("关闭中");
    case "CLOSED": case "CLOSE": return t("已关闭");
    case "NONE": return "—";
    default: return status || "—";
  }
}

export function connectionRows(items: Connection[], processes: Process[], query: string, sort: ConnectionSort | null = null) {
  const byPID = new Map<number, Process>();
  for (let i = 0; i < processes.length; i++) {
    const process = processes[i]!;
    byPID.set(process.pid, process);
  }
  const search = query.trim().toLowerCase();
  const labels = search ? new Map<string, string>() : null;
  type Row = Connection & { stale: boolean; path: string };
  const rows: Row[] = [];
  for (let i = 0; i < items.length; i++) {
    const connection = items[i]!;
    const process = connectionOwner(connection, byPID);
    const name = process?.name || connection.process;
    const path = process?.app || "";
    if (search) {
      let label = labels!.get(connection.state);
      if (label === undefined) {
        label = connectionStatus(connection.state);
        labels!.set(connection.state, label);
      }
      if (!`${name} ${connection.pid} ${path} ${connection.protocol} ${connection.family} ${connection.local} ${connection.remote} ${connection.state} ${label}`.toLowerCase().includes(search)) {
        continue;
      }
    }
    rows.push({ ...connection, stale: !process, process: name, path });
  }
  if (sort && rows.length > 1) {
    const dir = sort.direction === "ascending" ? 1 : -1;
    const sortKey = sort.key;
    const keyed = new Array<{ row: Row; value: string | number | null | undefined; missing: boolean }>(rows.length);
    for (let i = 0; i < rows.length; i++) {
      const row = rows[i]!;
      const value = sortKey === "host" || sortKey === "port"
        ? splitEndpoint(row.remote || row.local)[sortKey]
        : sortKey === "process" ? row.process || String(row.pid)
        : sortKey === "state" ? (row.state === "NONE" ? "" : row.state)
        : sortKey === "protocol" ? row.protocol : row.metrics?.[sortKey];
      keyed[i] = { row, value, missing: value == null || value === "" };
    }
    keyed.sort((a, b) => {
      if (a.missing || b.missing) return Number(a.missing) - Number(b.missing);
      const left = a.value, right = b.value;
      const order = typeof left === "number" && typeof right === "number" ? left - right : connectionCollator.compare(String(left), String(right));
      return order * dir;
    });
    for (let i = 0; i < keyed.length; i++) rows[i] = keyed[i]!.row;
  }
  return rows;
}

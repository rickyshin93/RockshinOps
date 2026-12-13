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
  return { host: endpoint.slice(0, separator).replace(/^\[(.*)\]$/, "$1"), port: endpoint.slice(separator + 1) };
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
  const byPID = new Map(processes.map(process => [process.pid, process]));
  const search = query.trim().toLowerCase();
  const labels = new Map<string, string>();
  const rows = items.map(connection => {
    const process = connectionOwner(connection, byPID);
    return { ...connection, stale: !process, process: process?.name || connection.process, path: process?.app || "" };
  }).filter(row => {
    if (!search) return true;
    if (!labels.has(row.state)) labels.set(row.state, connectionStatus(row.state));
    return `${row.process} ${row.pid} ${row.path} ${row.protocol} ${row.family} ${row.local} ${row.remote} ${row.state} ${labels.get(row.state)}`.toLowerCase().includes(search);
  });
  if (sort) {
    const value = (row: typeof rows[number]) => sort.key === "host" || sort.key === "port"
      ? splitEndpoint(row.remote || row.local)[sort.key]
      : sort.key === "process" ? row.process || String(row.pid)
      : sort.key === "state" ? (row.state === "NONE" ? "" : row.state)
      : sort.key === "protocol" ? row.protocol : row.metrics?.[sort.key];
    rows.sort((a, b) => {
      const left = value(a), right = value(b);
      const missingLeft = left == null || left === "", missingRight = right == null || right === "";
      if (missingLeft || missingRight) return Number(missingLeft) - Number(missingRight);
      const order = typeof left === "number" && typeof right === "number" ? left - right : connectionCollator.compare(String(left), String(right));
      return order * (sort.direction === "ascending" ? 1 : -1);
    });
  }
  return rows;
}

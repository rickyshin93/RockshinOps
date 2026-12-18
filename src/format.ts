import { temperatureColorThresholds } from "../rockshinops.json";
import { t, i18n } from "./i18n";
export function capacityParts(bytes: number): { value: string; unit: string } {
  if (bytes === 0) return { value: "0.0", unit: "GB" };
  if (bytes < 1_000) return { value: bytes.toFixed(0), unit: "B" };
  if (bytes < 1_000_000) return { value: (Math.round(bytes / 100) / 10).toFixed(1), unit: "KB" };
  if (bytes < 1_000_000_000) return { value: (Math.round(bytes / 100_000) / 10).toFixed(1), unit: "MB" };
  if (bytes < 1_000_000_000_000) return { value: (Math.round(bytes / 100_000_000) / 10).toFixed(1), unit: "GB" };
  return { value: (Math.round(bytes / 10_000_000_000) / 100).toFixed(2), unit: "TB" };
}

export function formatCapacity(bytes: number): string {
  const { value, unit } = capacityParts(bytes);
  return `${value} ${unit}`;
}

export function formatBytes(bytes: number): string {
  return bytes === 0 ? "0 B" : formatCapacity(bytes);
}

export function memoryParts(bytes: number): { value: string; unit: string } {
  if (bytes >= 1024 ** 3) return { value: (bytes / 1024 ** 3).toFixed(1), unit: "GiB" };
  return { value: (bytes / 1024 ** 2).toFixed(1), unit: "MiB" };
}
export function formatMemory(bytes: number): string { const p = memoryParts(bytes); return `${p.value} ${p.unit}`; }
export function rateParts(bytes: number): { value: string; unit: string } {
  if (bytes >= 1e9) return { value: (bytes / 1e9).toFixed(2), unit: "GB/s" };
  if (bytes >= 1e6) return { value: (bytes / 1e6).toFixed(1), unit: "MB/s" };
  if (bytes >= 1e3) return { value: (bytes / 1e3).toFixed(1), unit: "KB/s" };
  return { value: bytes.toFixed(0), unit: "B/s" };
}
export function formatRate(bytes: number): string { const p = rateParts(bytes); return `${p.value} ${p.unit}`; }
export function temperatureLevel(value: number | null): string {
  if (value == null) return "unavailable";
  const displayed = Number(value.toFixed(1));
  return displayed >= temperatureColorThresholds.highCelsius ? "high" : displayed >= temperatureColorThresholds.mediumCelsius ? "medium" : "low";
}
export function percent(value: number): string { return `${value.toFixed(value >= 10 ? 0 : 1)}%`; }
export function duration(seconds: number): string {
  if (seconds < 0) return t("不可用");
  if (seconds >= 86400) return `${Math.floor(seconds / 86400)} ${t("天")} ${Math.floor(seconds % 86400 / 3600)} ${t("小时")}`;
  if (seconds >= 3600) return `${Math.floor(seconds / 3600)} ${t("小时")} ${Math.floor(seconds % 3600 / 60)} ${t("分钟")}`;
  return `${Math.floor(seconds / 60)} ${t("分钟")}`;
}
let timeFormatterLang = "";
let timeFormatter: Intl.DateTimeFormat | null = null;
export function timeLabel(time: string): string {
  const lang = i18n.language || "en";
  if (!timeFormatter || timeFormatterLang !== lang) {
    timeFormatterLang = lang;
    timeFormatter = new Intl.DateTimeFormat(lang, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
  }
  return timeFormatter.format(Date.parse(time));
}
const HTML_ESCAPES: Record<string, string> = { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" };
const HTML_ESCAPE_RE = /[&<>"']/g;
export function escapeHTML(value: string | number): string {
  const text = String(value);
  if (!/[&<>"']/.test(text)) return text;
  return text.replace(HTML_ESCAPE_RE, c => HTML_ESCAPES[c]!);
}

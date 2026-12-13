import type { LauncherAppearance } from "./mygo";

export const defaultLauncherAppearance: LauncherAppearance = {
  theme: "frost",
  width: "medium",
  fontSize: "medium",
  radius: "medium",
  separation: "clear",
};

export interface LauncherThemePreset {
  id: string;
  label: string;
  surface: string;
  well: string;
  border: string;
  selection: string;
  accent: string;
  ink: string;
  muted: string;
  dark: boolean;
}

export const launcherThemes: readonly LauncherThemePreset[] = [
  { id: "frost", label: "清霜", surface: "#f3f4f7", well: "#e7e9ef", border: "rgba(15, 23, 42, .08)", selection: "#dfe3ec", accent: "#3b4454", ink: "#15171c", muted: "#5a606e", dark: false },
  { id: "slate", label: "云蓝", surface: "#eff4fa", well: "#e2eaf3", border: "rgba(23, 64, 128, .09)", selection: "#d8e7fa", accent: "#155ca3", ink: "#141b26", muted: "#505e73", dark: false },
  { id: "paper", label: "暖纸", surface: "#f6f2eb", well: "#eee9e1", border: "rgba(64, 50, 32, .09)", selection: "#eae0ce", accent: "#7a4518", ink: "#211c15", muted: "#62584b", dark: false },
  { id: "obsidian", label: "曜石", surface: "#282c34", well: "#21252b", border: "rgba(255, 255, 255, .12)", selection: "#383f4c", accent: "#61afef", ink: "#e6ebf5", muted: "#949ca9", dark: true },
  { id: "midnight", label: "午夜", surface: "#151923", well: "#0e1119", border: "rgba(160, 190, 255, .13)", selection: "#242f46", accent: "#7aa2f7", ink: "#e8eef9", muted: "#8b98b2", dark: true },
];

export function isDarkLauncherTheme(theme: string): boolean {
  return launcherThemes.some(preset => preset.id === theme && preset.dark);
}

export const launcherWidths = [
  ["compact", "紧凑", 600],
  ["medium", "标准", 680],
  ["wide", "宽敞", 760],
] as const;

export const launcherFontSizes = [
  ["small", "偏小"],
  ["medium", "标准"],
  ["large", "偏大"],
] as const;

export const launcherRadii = [
  ["compact", "精巧"],
  ["medium", "标准"],
  ["round", "圆润"],
] as const;

export const launcherSeparations = [
  ["soft", "柔和"],
  ["clear", "清晰"],
  ["strong", "强烈"],
] as const;

export function normalizeLauncherAppearance(a?: Partial<LauncherAppearance> | null): LauncherAppearance {
  return {
    theme: a?.theme || defaultLauncherAppearance.theme,
    width: a?.width || defaultLauncherAppearance.width,
    fontSize: a?.fontSize || defaultLauncherAppearance.fontSize,
    radius: a?.radius || defaultLauncherAppearance.radius,
    separation: a?.separation || defaultLauncherAppearance.separation,
  };
}

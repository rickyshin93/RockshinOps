import type { Page } from "./views";

export interface PageController {
  readonly id: Page;
  enter?(epoch: number): void | Promise<void>;
  leave?(): void;
  onFocus?(): void;
  onVisibilityChange?(hidden: boolean): void;
  onAfterRender?(body: HTMLElement): void;
  onSearch?(query: string): boolean;
  onClick?(button: HTMLButtonElement): boolean;
  onInput?(target: HTMLInputElement): boolean;
  onChange?(target: HTMLInputElement): boolean;
  onKeyDown?(event: KeyboardEvent): boolean;
}

const focusDataKeys = [
  "focusKey", "action", "range", "page", "app", "appFile", "appSelectAll",
  "process", "selectProcess", "metric", "connectionSort", "processSort",
  "processScope", "connectionMode", "favoritePort", "copyPort",
  "portProcess", "closePort", "portScope", "portQuery", "clipboardId",
] as const;

export function focusKeyOf(node: HTMLElement | null): string | undefined {
  if (!node) return undefined;
  for (const key of focusDataKeys) {
    const value = node.dataset[key];
    if (value) return value;
  }
  return undefined;
}

import type { LauncherResult } from "./mygo";

// Enter may wait for a native query. Confirmation has to be visible when the
// key goes down, not when a queued callback eventually runs.
export function processIntent(item: LauncherResult, confirmedAtKeyDown: string, confirming: string) {
  if (!item.confirmation) return "open";
  return item.id === confirmedAtKeyDown && item.id === confirming ? "confirm" : "review";
}

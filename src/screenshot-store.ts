import { Screenshot, type ScreenshotSettings, type ScreenshotStatus } from "./mygo";

type State = { value?: ScreenshotStatus; busy: boolean; error: string };

export function createScreenshotStore(port: typeof Screenshot) {
  let state: State = { busy: false, error: "" };
  let pendingRefresh = false;
  const listeners = new Set<() => void>();
  function publish(next: State) {
    state = next;
    for (const listener of listeners) listener();
  }
  async function run(call: () => Promise<ScreenshotStatus>) {
    if (state.busy) return;
    publish({ ...state, busy: true, error: "" });
    let value = state.value;
    try {
      value = await call();
      while (pendingRefresh) {
        pendingRefresh = false;
        value = await port.screenshotConfiguration();
      }
      publish({ value, busy: false, error: "" });
    } catch (err) {
      pendingRefresh = false;
      publish({ value, busy: false, error: err instanceof Error ? err.message : String(err) });
    }
  }
  return {
    get: () => state,
    subscribe(listener: () => void) {
      listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    refresh() {
      if (state.busy) {
        pendingRefresh = true;
        return;
      }
      return run(port.screenshotConfiguration);
    },
    request: () => run(port.requestScreenshotPermission),
    save: (patch: Partial<ScreenshotSettings>) => {
      const current = state.value;
      if (!current?.supported || state.busy) return;
      return run(() => port.saveScreenshotSettings({ ...current.settings, ...patch }));
    },
  };
}

export const screenshotStore = createScreenshotStore(Screenshot);

import { clipboardIntent, pasteError } from "./clipboard-ui";
import type { ClipboardViewState } from "./clipboard-view";
import type { History as ClipboardHistory } from "./mygo";
import type { PageController } from "./page-controller";

export type ClipboardAction = "copy" | "clear" | "pin" | "paste" | "plain";

export interface ClipboardPort {
  history(query: string): Promise<ClipboardHistory>;
  copy(id: string): Promise<void>;
  paste(id: string, plain: boolean, targetVersion: number): Promise<void>;
  setPinned(id: string, pinned: boolean): Promise<void>;
  clear(): Promise<void>;
  saveSnippet(id: string, name: string): Promise<void>;
  openAccessibility(): Promise<void>;
}

export interface ClipboardHost {
  state: ClipboardViewState & { query: string };
  isActive(): boolean;
  isHidden(): boolean;
  render(filters?: boolean): void;
  resetScroll(): void;
  clearBody(): void;
  focusSearch(): void;
  isCurrentEpoch(epoch: number): boolean;
  openSnippetDialog(save: (name: string) => Promise<void>): void;
  openPreview(id: string): void;
  closeDialogs(): void;
  scheduleCopyFeedbackReset(callback: () => void, ms: number): ReturnType<typeof setTimeout>;
  cancelCopyFeedbackReset(timer: ReturnType<typeof setTimeout> | undefined): void;
  nextFrame(): Promise<void>;
}

export interface ClipboardController extends PageController {
  load(): Promise<void>;
  runAction(action: ClipboardAction, id?: string, pinned?: boolean): Promise<void>;
  setMode(mode: "history" | "snippets"): void;
  clearView(): void;
  markRendered(): void;
  submitEnter(options: {
    fromSearch: boolean;
    targetId?: string;
    modifier: boolean;
    shift: boolean;
    isFocusStillOnTarget: () => boolean;
  }): Promise<void>;
}

export function createClipboardController(port: ClipboardPort, host: ClipboardHost): ClipboardController {
  const { state } = host;
  let clipboardRequest = 0;
  let clipboardSearch: Promise<void> = Promise.resolve();
  let displayedClipboard: ClipboardHistory | null | undefined;
  let copyFeedbackTimer: ReturnType<typeof setTimeout> | undefined;

  function setCopyFeedback(id?: string) {
    host.cancelCopyFeedbackReset(copyFeedbackTimer);
    state.clipboardCopiedId = id;
    copyFeedbackTimer = id
      ? host.scheduleCopyFeedbackReset(() => {
        setCopyFeedback();
        host.render();
      }, 1000)
      : undefined;
  }

  function clearView() {
    clipboardRequest++;
    state.clipboardHistory = null;
    state.clipboardReadError = false;
    state.clipboardError = undefined;
    setCopyFeedback();
    host.closeDialogs();
  }

  function markRendered() {
    displayedClipboard = host.isActive() ? state.clipboardHistory : null;
  }

  async function load(): Promise<void> {
    if (!host.isActive() || host.isHidden() || state.clipboardBusy) return;
    const request = ++clipboardRequest;
    try {
      const history = await port.history(state.query);
      if (request !== clipboardRequest) return;
      state.clipboardHistory = history;
      state.clipboardReadError = false;
    } catch (reason) {
      if (request !== clipboardRequest) return;
      console.error(reason);
      state.clipboardHistory = null;
      state.clipboardReadError = true;
    }
    host.render();
  }

  async function runAction(action: ClipboardAction, id = "", pinned = false): Promise<void> {
    const status = state.clipboardHistory?.clipboardStatus;
    if (!host.isActive() || !status || state.clipboardBusy) return;
    if ((action === "paste" || action === "plain") && displayedClipboard?.pasteTarget?.version !== state.clipboardHistory?.pasteTarget?.version) {
      state.clipboardError = "目标应用已变化，请返回编辑位置后重新打开剪贴板。";
      host.render();
      return;
    }
    const request = ++clipboardRequest;
    const mode = state.clipboardMode;
    const isCurrent = () => request === clipboardRequest && mode === state.clipboardMode && !host.isHidden();
    state.clipboardBusy = true;
    state.clipboardError = undefined;
    if (action === "clear") setCopyFeedback();
    host.render();
    try {
      if (action === "copy") {
        await port.copy(id);
        if (isCurrent()) setCopyFeedback(id);
      } else if (action === "paste" || action === "plain") {
        await port.paste(id, action === "plain", state.clipboardHistory?.pasteTarget?.version ?? 0);
      } else if (action === "pin") {
        await port.setPinned(id, pinned);
      } else {
        await port.clear();
      }
    } catch (reason) {
      console.error(reason);
      if (isCurrent()) {
        setCopyFeedback();
        state.clipboardError = action === "paste" || action === "plain"
          ? pasteError(reason)
          : {
            copy: "无法复制这条记录，请重新搜索。",
            clear: "无法清空剪贴板历史。",
            pin: "无法更新置顶状态。",
          }[action];
      }
    } finally {
      state.clipboardBusy = false;
      void load();
      host.render();
    }
  }

  function setMode(mode: "history" | "snippets") {
    if ((state.clipboardMode ?? "history") === mode) return;
    state.clipboardMode = mode;
    state.clipboardError = undefined;
    setCopyFeedback();
    host.resetScroll();
    host.render(true);
  }

  async function submitEnter(options: {
    fromSearch: boolean;
    targetId?: string;
    modifier: boolean;
    shift: boolean;
    isFocusStillOnTarget: () => boolean;
  }): Promise<void> {
    const request = clipboardRequest;
    // A typed query can still be loading. Background refreshes must keep the visible row.
    const typed = options.fromSearch && !state.clipboardHistory;
    const id = typed ? undefined : options.targetId;
    if (!typed && (!id || displayedClipboard !== state.clipboardHistory)) return;
    await clipboardSearch;
    if (typed) await host.nextFrame();
    if (request !== clipboardRequest || !options.isFocusStillOnTarget() || state.clipboardReadError) return;
    const history = displayedClipboard;
    if (history !== state.clipboardHistory) return;
    const rows = state.clipboardMode === "snippets" ? history?.clipboardSnippets : history?.items;
    const item = id ? rows?.find(row => row.id === id) : rows?.[0];
    if (!item) return;
    const intent = clipboardIntent(options.modifier, options.shift, !!item.clipboardImage && !item.clipboardImageText);
    if (intent === "unsupported") {
      state.clipboardError = "只有文本可以去除格式。";
      host.render();
      return;
    }
    await runAction(intent, item.id);
  }

  return {
    id: "clipboard",
    load,
    runAction,
    setMode,
    clearView,
    markRendered,
    submitEnter,

    async enter(epoch) {
      requestAnimationFrame(() => {
        if (host.isCurrentEpoch(epoch)) host.focusSearch();
      });
      clipboardSearch = load();
      await clipboardSearch;
    },

    leave() {
      clearView();
    },

    onFocus() {
      void load();
    },

    onVisibilityChange(hidden) {
      if (hidden) {
        clearView();
        host.clearBody();
      } else {
        void load();
      }
    },

    onSearch() {
      clipboardRequest++;
      state.clipboardHistory = null;
      state.clipboardReadError = false;
      state.clipboardError = undefined;
      setCopyFeedback();
      host.render();
      clipboardSearch = load();
      return true;
    },

    onClick(button) {
      if (button.dataset.clipboardPaste) { void runAction("paste", button.dataset.clipboardPaste); return true; }
      if (button.dataset.clipboardPlain) { void runAction("plain", button.dataset.clipboardPlain); return true; }
      if (button.dataset.clipboardId) { void runAction("copy", button.dataset.clipboardId); return true; }
      if (button.dataset.clipboardPin) { void runAction("pin", button.dataset.clipboardPin, button.getAttribute("aria-pressed") !== "true"); return true; }
      if (button.dataset.clipboardSnippet) {
        const id = button.dataset.clipboardSnippet;
        if (state.clipboardHistory && !state.clipboardBusy) {
          host.openSnippetDialog(async name => {
            await port.saveSnippet(id, name);
            await load();
          });
        }
        return true;
      }
      if (button.dataset.clipboardPreview) {
        if (state.clipboardHistory) host.openPreview(button.dataset.clipboardPreview);
        return true;
      }
      switch (button.dataset.action) {
        case "clipboard-accessibility":
          void port.openAccessibility().catch(() => {
            state.clipboardError = "请允许辅助功能权限后再粘贴。";
            host.render();
          });
          return true;
        case "load-clipboard":
          void load();
          return true;
        case "clear-clipboard":
          void runAction("clear");
          return true;
        case "clipboard-show-history":
          setMode("history");
          return true;
        case "clipboard-show-snippets":
          setMode("snippets");
          return true;
        default:
          return false;
      }
    },

    onKeyDown(event) {
      if (event.isComposing || event.altKey || !["Enter", "ArrowDown", "ArrowUp"].includes(event.key)) return false;
      const target = event.target as HTMLElement;
      const fromSearch = target.id === "search";
      if (!fromSearch && !target.dataset.clipboardPaste) return false;
      const entries = Array.from(document.querySelectorAll<HTMLButtonElement>("[data-clipboard-paste]"));
      if (event.key === "ArrowDown" || event.key === "ArrowUp") {
        event.preventDefault();
        const direction = event.key === "ArrowDown" ? 1 : -1;
        const index = entries.indexOf(target as HTMLButtonElement);
        const next = fromSearch ? (direction === 1 ? 0 : entries.length - 1) : index + direction;
        (entries[next] ?? document.getElementById("search"))?.focus();
        return true;
      }
      event.preventDefault();
      if (event.repeat) return true;
      void submitEnter({
        fromSearch,
        targetId: (fromSearch ? entries[0] : target)?.dataset.clipboardPaste,
        modifier: event.metaKey || event.ctrlKey,
        shift: event.shiftKey,
        isFocusStillOnTarget: () => document.activeElement === target,
      });
      return true;
    },
  };
}

export function clipboardImageURL(id: string, preview = false): string {
  return `clipboard-preview://localhost/${preview ? "preview" : "thumbnail"}?id=${encodeURIComponent(id)}`;
}

export function clipboardWarningKey(code?: string): string {
  if (code === "too-large") return "这条剪贴板内容超过单条大小上限，未记录。";
  if (code === "pinned-full") return "置顶记录占用了所需空间。取消置顶可继续记录。";
  if (code === "write") return "无法保存剪贴板内容，请检查本机存储。";
  return "";
}

export function pasteError(reason: unknown): string {
  return reason instanceof Error && reason.message ? reason.message : "无法粘贴，请检查目标应用和辅助功能权限。";
}

export function clipboardIntent(modifier: boolean, shift: boolean, imageOnly: boolean) {
  if (modifier) return "copy";
  if (!shift) return "paste";
  return imageOnly ? "unsupported" : "plain";
}

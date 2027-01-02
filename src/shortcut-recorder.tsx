import { useState, type KeyboardEvent } from "react";
import { useTranslation } from "react-i18next";
import { acceleratorFromEvent, formatShortcut } from "./shortcut";

// Click, then press the new shortcut; Escape or leaving the control cancels.
export function ShortcutRecorder({ value, isMacOS, disabled, labelledBy, onChange }: { value: string; isMacOS: boolean; disabled: boolean; labelledBy: string; onChange: (shortcut: string) => void }) {
  const { t } = useTranslation();
  const [recording, setRecording] = useState(false);
  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>) => {
    if (!recording) return;
    event.preventDefault();
    event.stopPropagation();
    if (event.key === "Escape" && !event.metaKey && !event.ctrlKey && !event.altKey) { setRecording(false); return; }
    const shortcut = acceleratorFromEvent(event.nativeEvent, isMacOS);
    if (!shortcut) return;
    setRecording(false);
    if (shortcut !== value) onChange(shortcut);
  };
  // WebKit does not focus buttons on click; recording needs keyboard focus.
  return <button type="button" className={recording ? "shortcut-recorder recording" : "shortcut-recorder"} aria-labelledby={labelledBy} disabled={disabled} onClick={event => { event.currentTarget.focus(); setRecording(true); }} onKeyDown={onKeyDown} onBlur={() => setRecording(false)}>{recording ? t("按下快捷键…") : formatShortcut(value, isMacOS)}</button>;
}

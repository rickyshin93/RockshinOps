import { expect, test } from "bun:test";
import { processIntent } from "../src/launcher-intent";
import { clipboardIntent } from "../src/clipboard-ui";

test("Enter pastes, Shift strips formatting only on text and Command preserves copy", () => {
  expect(clipboardIntent(false, false, false)).toBe("paste");
  expect(clipboardIntent(false, true, false)).toBe("plain");
  expect(clipboardIntent(true, false, false)).toBe("copy");
  expect(clipboardIntent(false, false, true)).toBe("paste");
  expect(clipboardIntent(false, true, true)).toBe("unsupported");
  expect(clipboardIntent(true, false, true)).toBe("copy");
});

test("two Enters queued before results arrive never confirm a process", () => {
  const item = { id: "quick:process:42", kind: "process", title: "node · PID 42", subtitle: "", path: "", confirmation: "Quit node?" };
  expect(processIntent(item, "", "")).toBe("review");
  expect(processIntent(item, "", item.id)).toBe("review");
  expect(processIntent(item, item.id, "another")).toBe("review");
  expect(processIntent(item, item.id, item.id)).toBe("confirm");
});

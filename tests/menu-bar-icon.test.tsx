import { expect, test } from "bun:test";
import { renderToStaticMarkup } from "react-dom/server";
import { MenuBarIcon } from "../src/menu-bar-icon";

test("pending captures show an icon placeholder instead of app-name text", () => {
  const html = renderToStaticMarkup(<MenuBarIcon pending size={24} image="" name="Flux" />);
  expect(html).toContain("<svg");
  expect(html).toContain('width:24px;height:24px');
  expect(html).not.toContain("Flux");
  expect(html).not.toContain("<img");
});

test("successful captures render the real menu-bar image with its accessible name", () => {
  const html = renderToStaticMarkup(<MenuBarIcon pending size={24} image="data:image/png;base64,captured" name="Flux" />);
  expect(html).toContain('src="data:image/png;base64,captured"');
  expect(html).toContain('alt="Flux"');
  expect(html).toContain('height:24px');
  expect(html).not.toContain("<svg");
});

test("visible tray previews and placeholders use 20px without forcing wide images square", () => {
  const html = renderToStaticMarkup(<MenuBarIcon pending size={20} image="data:image/png;base64,tray" name="98%" />);
  expect(html).toContain('height:20px');
  expect(html).not.toContain('width=');
  const missing = renderToStaticMarkup(<MenuBarIcon pending size={20} image="" name="Disk" />);
  expect(missing).toContain('width:20px;height:20px');
});

test("unavailable previews identify the item after capture finishes", () => {
  const html = renderToStaticMarkup(<MenuBarIcon pending={false} size={20} image="" name="微信输入法" />);
  expect(html).toBe("<span>微信</span>");
});

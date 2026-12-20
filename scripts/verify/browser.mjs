import assert from "node:assert/strict";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { chromium } from "playwright-core";
import { build } from "vite";
import { installMyGo } from "./mygo.mjs";
import { pages, panels } from "./scenarios.mjs";

const targets = process.argv.slice(2);
const names = [...Object.keys(pages), ...Object.keys(panels)];
for (const name of targets) assert.ok(names.includes(name), `Unknown entry: ${name}. Choose from ${names.join(", ")}`);
const selected = names.filter(name => !targets.length || targets.includes(name));
const defaults = JSON.parse(readFileSync("rockshinops.json", "utf8"));
mkdirSync(".logs", { recursive: true });
const dir = mkdtempSync(resolve(".logs/browser-"));
console.log("Browser evidence:", dir);
const outDir = join(dir, "dist");
await build({ logLevel: "warn", build: { outDir } });
const browser = await chromium.launch({ channel: "chrome", headless: true });
const report = { chrome: browser.version(), mode: "mock MyGo", results: [] };
const origin = "https://rockshinops.test";

async function exercise(name, language) {
  const panel = panels[name];
  const { width, height } = panel ?? (language === "en" ? { width: 900, height: 600 } : { width: 1250, height: 820 });
  const page = await browser.newPage({
    viewport: { width, height },
    locale: language,
    reducedMotion: "reduce",
    userAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15",
  });
  const result = { name, language, width, height, errors: [], screenshot: `${name}-${language}.png` };
  report.results.push(result);
  page.setDefaultTimeout(3000);
  page.on("pageerror", error => result.errors.push(error.message));
  page.on("console", message => {
    if (message.type() === "error") result.errors.push(message.text());
  });
  await page.route("**/*", route => {
    const url = new URL(route.request().url());
    if (url.protocol === "appicon:" && url.hostname === "localhost") return route.fulfill({ path: "resources/logo.svg" });
    if (url.origin !== origin) {
      result.errors.push("Unexpected external resource: " + url.protocol + url.hostname);
      return route.abort();
    }
    const path = join(outDir, url.pathname);
    return existsSync(path) ? route.fulfill({ path }) : route.fulfill({ status: 404 });
  });
  await page.addInitScript(installMyGo, { language, defaults });
  try {
    await page.goto(origin + "/" + (panel?.file ?? "index.html"));
    if (panel) {
      await panel.run(page);
      assert.equal(await page.locator("html").getAttribute("lang"), language);
    } else {
      await page.locator('.metric-card[data-page="cpu"]').waitFor();
      assert.equal(await page.locator("html").getAttribute("lang"), language);
      const ids = await page.locator("#navigation [data-page]").evaluateAll(nodes => nodes.map(node => node.dataset.page));
      assert.deepEqual(ids.sort(), Object.keys(pages).sort(), "Main navigation coverage");
      const nav = page.locator(`#navigation [data-page="${name}"]`);
      if (name !== "overview") await nav.click();
      await page.locator(`#content-scroll[data-page="${name}"] #page-body[aria-busy=false]`).waitFor();
      await pages[name](page);
      assert.equal(await nav.getAttribute("aria-current"), "page");
      await page.locator("#connection-error").waitFor({ state: "hidden" });
    }
    result.layout = await page.evaluate(() => {
      const root = document.documentElement;
      const main = document.getElementById("content-scroll");
      return {
        documentX: root.scrollWidth - innerWidth,
        documentY: root.scrollHeight - innerHeight,
        shellHeight: document.querySelector(".app-shell")?.clientHeight ?? null,
        contentX: main ? main.scrollWidth - main.clientWidth : 0,
        nativeSelects: document.querySelectorAll("select").length,
      };
    });
    assert.deepEqual(result.layout, { documentX: 0, documentY: 0, shellHeight: panel ? null : height, contentX: 0, nativeSelects: 0 });
  } catch (error) {
    result.failure = error.stack;
  } finally {
    await page.screenshot({ path: join(dir, result.screenshot), animations: "disabled" });
    const { calls, unexpected } = await page.evaluate(() => ({ calls: window.fixture.calls, unexpected: window.fixture.unexpected }));
    result.calls = calls.map(call => call.name);
    result.errors.push(...unexpected);
    result.passed = !result.failure && !result.errors.length;
    console.log(result.passed ? "PASS" : "FAIL", name, language, result.failure?.split("\n")[0] ?? "", ...result.errors);
    await page.close();
  }
}
try {
  for (const language of ["en", "zh"]) {
    for (const name of selected) await exercise(name, language);
  }
} finally {
  writeFileSync(join(dir, "report.json"), JSON.stringify(report, null, 2));
  await browser.close();
}
const passed = report.results.filter(r => r.passed).length;
console.log(`${passed}/${report.results.length} cases passed for ${selected.length} entries`);
if (passed !== report.results.length) process.exitCode = 1;

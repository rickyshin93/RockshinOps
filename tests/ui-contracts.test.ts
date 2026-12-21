import { expect, test } from "bun:test";
import { readFileSync, readdirSync } from "node:fs";
import postcss from "postcss";
import { parseSync } from "vite";
import en from "../internal/localization/en.json";
import { pages } from "../src/views";
import { pages as scenarios, panels } from "../scripts/verify/scenarios.mjs";

const windows = readdirSync(".").filter(path => path.endsWith(".html"));
test("browser scenarios cover every navigation entry and window", () => {
  expect(Object.keys(scenarios).sort()).toEqual(pages.map(page => page.id).sort());
  expect(["index.html", ...Object.values(panels).map(panel => panel.file)].sort()).toEqual(windows.sort());
  for (const run of Object.values(scenarios)) expect(typeof run).toBe("function");
  for (const panel of Object.values(panels)) expect(typeof panel.run).toBe("function");
});

const runtimeHelpers = new Set(["isMyGo", "locale", "onLocaleChange", "Channel"]);
const labels = new Set(["aria-label", "title", "placeholder", "alt"]);
const stickyClass = /(?:^|[\s:])!?sticky(?=[\s!]|$)/;
const generatedBindings = (file: string) => file.replaceAll("\\", "/") === "src/mygo.ts";
function sourceIssues(file: string, source: string) {
  const { program, errors } = parseSync(file, source);
  const issues = errors.map(error => file + ": " + error.message);
  function visit(node: any) {
    if (!node || typeof node !== "object") return;
    const report = (reason: string) => issues.push(`${file}:${source.slice(0, node.start).split("\n").length} ${reason}`);
    if (node.source?.value === "mygo-runtime" && node.importKind !== "type") {
      const approved =
        node.type === "ImportDeclaration" &&
        node.specifiers.length > 0 &&
        node.specifiers.every((spec: any) => spec.importKind === "type" || runtimeHelpers.has(spec.imported?.name));
      if (!approved) report("Use the generated System and events bindings in src/mygo.ts");
    }
    if (
      node.type === "MemberExpression" &&
      ["window", "globalThis"].includes(node.object.name) &&
      (node.property.name ?? node.property.value) === "mygo"
    )
      report("Direct MyGo bridge access");
    if (node.type === "CallExpression") {
      const name = node.callee.name ?? node.callee.property?.name;
      const arg = node.arguments[0];
      if (name === "createElement" && arg?.value === "select") report("Use a themed selector");
      if (name === "t" && arg) {
        const keys = arg.type === "ConditionalExpression" ? [arg.consequent, arg.alternate] : [arg];
        for (const key of keys) {
          if (typeof key.value === "string" && !Object.hasOwn(en, key.value)) report("Unknown translation: " + key.value);
        }
      }
    }
    if (node.type === "JSXOpeningElement" && node.name.name === "select") report("Use a themed selector");
    if (node.type === "JSXAttribute" && labels.has(node.name.name)) {
      const text = node.value?.value ?? node.value?.expression?.value;
      if (typeof text === "string" && /\p{L}/u.test(text)) report("Localize " + node.name.name);
    }
    if (node.type === "JSXAttribute" && node.name.name === "className" && stickyClass.test(node.value?.value ?? ""))
      report("Sticky layout");
    if (node.type === "Property" && node.key.name === "position" && node.value.value === "sticky") report("Sticky layout");
    if (node.type === "TemplateElement" || node.type === "Literal") {
      const text = node.type === "TemplateElement" ? node.value.cooked : node.value;
      if (/<select(?:\s|>)/i.test(text)) report("Use a themed selector");
      if (/<[a-z][^>]*\s(?:aria-label|placeholder|title|alt)=["']\p{L}/u.test(text)) report("Localize HTML label");
    }
    for (const child of Object.values(node)) visit(child);
  }
  visit(program);
  return issues;
}

function styleIssues(file: string, source: string) {
  const issues: string[] = [];
  const root = postcss.parse(source, { from: file });
  root.walkDecls("position", decl => {
    if (decl.value === "sticky") issues.push(`${file}:${decl.source?.start?.line} sticky position`);
  });
  root.walkAtRules("apply", rule => {
    if (stickyClass.test(rule.params)) issues.push(`${file}:${rule.source?.start?.line} sticky utility`);
  });
  return issues;
}

test("UI code uses the typed bridge, catalog keys and bounded layouts", () => {
  const issues: string[] = [];
  for (const file of new Bun.Glob("src/**/*.{ts,tsx,css}").scanSync(".")) {
    if (generatedBindings(file)) continue;
    const source = readFileSync(file, "utf8");
    issues.push(...(file.endsWith(".css") ? styleIssues(file, source) : sourceIssues(file, source)));
  }
  for (const file of windows) expect(readFileSync(file, "utf8"), file).not.toMatch(/<select(?:\s|>)/i);
  expect(issues).toEqual([]);
});

test("reject bypasses without treating comments or translation variables as violations", () => {
  expect(generatedBindings("src/mygo.ts")).toBe(true);
  expect(generatedBindings("src\\mygo.ts")).toBe(true);
  expect(generatedBindings("src/other.ts")).toBe(false);
  const check = (source: string) => sourceIssues("sample.tsx", source);
  expect(check('import { call as invoke } from "mygo-runtime"')).toHaveLength(1);
  expect(check('window.mygo.call("System.Initialize")')).toHaveLength(1);
  expect(check('import("mygo-runtime")')).toHaveLength(1);
  expect(check('t(active ? "设置" : "__missing__")')).toHaveLength(1);
  expect(check('<input placeholder="Search" />')).toHaveLength(1);
  expect(check('const html = `<button aria-label="清除"></button>`')).toHaveLength(1);
  expect(check('<input aria-label={t("设置")} />')).toEqual([]);
  expect(check('<select className="md:sticky" />')).toHaveLength(2);
  expect(check('import { locale } from "mygo-runtime"; t(key); // <select>')).toEqual([]);
  expect(styleIssues("sample.css", ".panel { position: sticky; @apply flex sticky; }")).toHaveLength(2);
});

import { readFileSync } from "node:fs";
import pkg from "../package.json";

export function checkRelease(tag: string | undefined, version: string, changelog: string) {
  if (tag !== `v${version}`) throw new Error(`Release tag ${tag} must match package.json version v${version}`);
  const section = changelog.replaceAll("\r\n", "\n").split(/^## /m).find(section => section.startsWith(`${version}\n`));
  if (!section?.slice(version.length).trim()) throw new Error(`CHANGELOG.md has no notes for ${version}`);
}

export function checkReleaseNotes(version: string, notes: string) {
  if (!notes.split(/\r?\n/).includes(`### Changes in v${version}`)) throw new Error(`RELEASE_NOTES.md heading must match v${version}`);
  if (!notes.includes(`rockshinops-setup-${version}-amd64.exe`)) throw new Error(`RELEASE_NOTES.md must name the ${version} Windows installer`);
}

if (import.meta.main) {
  checkRelease(process.argv[2], pkg.version, readFileSync(new URL("../CHANGELOG.md", import.meta.url), "utf8"));
  checkReleaseNotes(pkg.version, readFileSync(new URL("../.github/RELEASE_NOTES.md", import.meta.url), "utf8"));
}

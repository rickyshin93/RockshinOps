import { execFileSync, spawnSync } from "node:child_process";
import { existsSync, lstatSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, renameSync, rmSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import config from "../mygo.config";
import { verifyUpdate, type UpdateManifest } from "./collect-release";

const appName = "RockshinOps.app";
const marker = "Contents/Resources/rockshinops-local-signing";
const identityFile = join(homedir(), "Library/Application Support/RockshinOps/local-signing.json");
const installPath = join("/Applications", appName);
const releaseURL = `https://github.com/${config.updates!.github}/releases`;
const versionPattern = /^\d+\.\d+\.\d+$/;

function capture(program: string, args: string[]): string {
  return execFileSync(program, args, { encoding: "utf8" }).trim();
}

export function macHardwareArch(processArch: string, arm64Flag = () => capture("/usr/sbin/sysctl", ["-in", "hw.optional.arm64"])) {
  if (processArch === "arm64") return "arm64";
  if (processArch !== "x64") throw new Error(`Unsupported macOS architecture: ${processArch}`);
  // Under Rosetta, Bun reports x64. Intel Macs can omit the optional hardware flag.
  const flag = arm64Flag();
  if (flag === "1") return "arm64";
  if (flag === "0" || flag === "") return "amd64";
  throw new Error(`Unexpected hw.optional.arm64 value: ${flag}`);
}

function run(program: string, args: string[]) {
  const result = spawnSync(program, args, { stdio: "inherit" });
  if (result.error) throw result.error;
  if (result.status !== 0) throw new Error(`${program} failed (${result.status ?? result.signal})`);
}

function displaySignature(app: string, ...options: string[]): string {
  const result = spawnSync("/usr/bin/codesign", ["--display", ...options, app], { encoding: "utf8" });
  if (result.status !== 0) throw new Error(`Unable to read the installed code signature: ${result.stderr}`);
  return `${result.stdout}\n${result.stderr}`;
}

function plist(app: string, key: string): string {
  return capture("/usr/libexec/PlistBuddy", ["-c", `Print :${key}`, join(app, "Contents/Info.plist")]);
}

function identity(): string {
  if (!existsSync(identityFile)) throw new Error(`Set the local signing fingerprint in ${identityFile} (see README.md).`);
  const { fingerprint } = JSON.parse(readFileSync(identityFile, "utf8"));
  if (typeof fingerprint !== "string" || !/^[a-f0-9]{40}$/i.test(fingerprint)) {
    throw new Error(`Invalid code-signing fingerprint in ${identityFile}`);
  }
  const identities = capture("/usr/bin/security", ["find-identity", "-v", "-p", "codesigning"]);
  if (!identities.includes(fingerprint.toUpperCase())) {
    throw new Error("The pinned code-signing identity is unavailable. Check its certificate, private key and trust in Keychain Access.");
  }
  return fingerprint.toLowerCase();
}

function requirement(fingerprint: string): string {
  return `identifier "${config.identifier}" and certificate leaf = H"${fingerprint}"`;
}

function checkBundle(app: string, version: string) {
  if (plist(app, "CFBundleIdentifier") !== config.identifier || plist(app, "CFBundleShortVersionString") !== version) {
    throw new Error(`Unexpected RockshinOps identity or version in ${app}`);
  }
}

const chargeDaemon = "Contents/Library/LaunchDaemons/dev.rockshinops.desktop.charge.plist";

function chargeHelper(action: "build" | "resign" | "verify", app: string, fingerprint: string) {
  run("/bin/bash", ["scripts/charge-helper.sh", action, app, fingerprint]);
}

function verifyLocal(app: string, fingerprint: string) {
  if (readFileSync(join(app, marker), "utf8").trim() !== fingerprint) throw new Error("Local signing marker does not match the pinned certificate");
  run("/usr/bin/codesign", ["--verify", "--strict", "--deep", `-R=${requirement(fingerprint)}`, app]);
  if (existsSync(join(app, chargeDaemon))) chargeHelper("verify", app, fingerprint);
}

export function signLocal(app: string, version: string, fingerprint: string, source: "build" | "upgrade") {
  checkBundle(app, version);
  if (source === "build") {
    chargeHelper("build", app, fingerprint);
  } else if (existsSync(join(app, chargeDaemon))) {
    const release = readFileSync("scripts/macos-release-fingerprint.txt", "utf8").trim();
    run("/usr/bin/codesign", ["--verify", "--strict", "--deep", `-R=${requirement(release)}`, app]);
    chargeHelper("verify", app, release);
    chargeHelper("resign", app, fingerprint);
  }
  writeFileSync(join(app, marker), `${fingerprint}\n`, { flag: "wx" });
  run("/usr/bin/codesign", ["--force", "--options", "runtime", "--timestamp=none", "--sign", fingerprint, app]);
  verifyLocal(app, fingerprint);
}

function compareVersions(a: string, b: string): number {
  if (!versionPattern.test(a) || !versionPattern.test(b)) throw new Error("Expected a stable RockshinOps version (x.y.z)");
  const current = b.split(".").map(Number);
  return a.split(".").map((part, index) => Number(part) - current[index]!).find(difference => difference !== 0) ?? 0;
}

export function install(app: string, version: string, fingerprint: string, path = installPath) {
  const parent = dirname(path);
  const stage = join(parent, ".RockshinOps-local-install");
  mkdirSync(stage, { mode: 0o700 });
  let keepBackup = false;
  try {
    const candidate = join(stage, appName);
    const backup = join(stage, "previous.app");
    run("/usr/bin/ditto", [app, candidate]);
    checkBundle(candidate, version);
    verifyLocal(candidate, fingerprint);

    const executable = join(path, "Contents/MacOS/RockshinOps");
    if (capture("/bin/ps", ["-ax", "-o", "comm="]).split("\n").some(command => command.trim() === executable)) {
      throw new Error("Quit RockshinOps before running the installer.");
    }
    if (readdirSync(parent).some(name => name.startsWith(`.${appName}.update-`))) {
      throw new Error("A MyGo update is staged. Finish the pending update and quit RockshinOps before installing.");
    }
    let installed = false;
    try {
      installed = lstatSync(path).isDirectory();
      if (!installed) throw new Error(`Expected an application directory at ${path}`);
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    }
    if (installed) {
      const current = plist(path, "CFBundleShortVersionString");
      checkBundle(path, current);
      if (compareVersions(version, current) < 0) throw new Error(`Refusing to downgrade from ${current} to ${version}`);
      if (existsSync(join(path, marker)) || !/^Signature=adhoc$/m.test(displaySignature(path, "--verbose=2"))) {
        run("/usr/bin/codesign", ["--verify", "--strict", `-R=${requirement(fingerprint)}`, path]);
        const designated = displaySignature(path, "-r-").match(/^designated => (.+)$/m)?.[1];
        if (!designated) throw new Error("Could not read the installed designated requirement");
        run("/usr/bin/codesign", ["--verify", "--strict", `-R=${designated}`, candidate]);
      }
      renameSync(path, backup);
    }
    try {
      renameSync(candidate, path);
    } catch (error) {
      if (installed) {
        keepBackup = true;
        renameSync(backup, path);
        keepBackup = false;
      }
      throw error;
    }
    console.log(`Installed RockshinOps ${version} at ${path}`);
  } finally {
    if (!keepBackup) rmSync(stage, { recursive: true });
    else console.error(`The previous app is saved in ${stage}/previous.app`);
  }
}

async function download(url: string): Promise<Response> {
  const response = await fetch(url, { signal: AbortSignal.timeout(120_000) });
  if (!response.ok) throw new Error(`Download failed (${response.status}): ${url}`);
  return response;
}

async function upgrade(platform: string, fingerprint: string, tag?: string) {
  if (tag !== undefined && (tag[0] !== "v" || !versionPattern.test(tag.slice(1)))) {
    throw new Error("Usage: bun run upgrade:local [vX.Y.Z]");
  }
  const feed = tag ? `download/${tag}` : "latest/download";
  const manifest = await (await download(`${releaseURL}/${feed}/update-${platform}.json`)).json() as UpdateManifest;
  const version = tag ? tag.slice(1) : manifest.version;
  if (manifest.version !== version || compareVersions(version, "0.3.7") < 0) {
    throw new Error("Local upgrades require a matching release of RockshinOps 0.3.7 or later.");
  }
  const archiveName = `rockshinops-${version}-${platform}.tar.gz`;
  const url = `${releaseURL}/download/v${version}/${archiveName}`;
  const archive = new Uint8Array(await (await download(url)).arrayBuffer());
  verifyUpdate(manifest, archive, config.updates!.publicKey, version, url);

  const stage = mkdtempSync(join(tmpdir(), "rockshinops-local-"));
  try {
    const archivePath = join(stage, archiveName);
    writeFileSync(archivePath, archive);
    run("/usr/bin/tar", ["-xzf", archivePath, "-C", stage]);
    const app = join(stage, appName);
    signLocal(app, version, fingerprint, "upgrade");
    install(app, version, fingerprint);
  } finally {
    rmSync(stage, { recursive: true });
  }
}

if (import.meta.main) {
  try {
    if (process.platform !== "darwin") throw new Error("Local signing is available only on macOS.");
    const arch = macHardwareArch(process.arch);
    const platform = `darwin-${arch}`;
    const output = resolve("build/local-signed");
    const app = join(output, platform, appName);
    const fingerprint = identity();
    const [action, tag, extra] = process.argv.slice(2);
    if (action === "build" && tag === undefined) {
      run("/bin/sh", ["scripts/mygo.sh", "build", "-platform", `darwin/${arch}`, "-skip-dmg", "-o", output]);
      signLocal(app, config.version!, fingerprint, "build");
      console.log(app);
    } else if (action === "install" && tag === undefined) {
      install(app, config.version!, fingerprint);
    } else if (action === "upgrade" && extra === undefined) {
      await upgrade(platform, fingerprint, tag);
    } else {
      throw new Error("Expected build, install or upgrade [vX.Y.Z]");
    }
  } catch (error) {
    console.error(error instanceof Error ? error.message : error);
    process.exitCode = 1;
  }
}

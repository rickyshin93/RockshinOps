import { defineConfig } from "mygo-cli";
import pkg from "./package.json";

export default defineConfig({
  name: "RockshinOps",
  identifier: "dev.rockshinops.desktop",
  version: pkg.version,
  updates: {
    github: "rickyshin93/RockshinOps",
    publicKey: "kOxLJUSMhx/BmI9BovPOHCPvC0nOV7JXgQ03IsLA/Ik=",
    deltas: 0,
  },
  devUrl: "http://localhost:5173",
  devCommand: "bun run dev:web",
  buildCommand: "bun run build:web",
  frontendDist: "dist",
  icon: "resources/icon.png",
  resources: ["LICENSE", "THIRD_PARTY_NOTICES.md"],
  resourcesExclude: ["icon.png", "logo.svg"],
  bindings: "src/mygo.ts",
  out: "build",
  macos: { minimumSystemVersion: "15.0", infoPlist: { NSCameraUsageDescription: "Include a camera overlay only when you enable Camera and start recording.", NSMicrophoneUsageDescription: "Include microphone audio only when you enable the microphone for MP4 recording.", NSAudioCaptureUsageDescription: "Include system sound when you enable it for MP4 recording.", NSAppleEventsUsageDescription: "RockshinOps asks System Events to switch the system appearance when you select this Launcher action.", NSLocationUsageDescription: "RockshinOps uses location permission to show Wi-Fi network names and nearby networks when you request them.", NSLocationWhenInUseUsageDescription: "RockshinOps uses location permission to show Wi-Fi network names and nearby networks when you request them.", NSBluetoothAlwaysUsageDescription: "RockshinOps uses Bluetooth permission to show and connect your paired devices when you request it.", CFBundleName: "RockshinOps", CFBundleDisplayName: "RockshinOps", CFBundleDevelopmentRegion: "en", CFBundleLocalizations: ["en", "zh-Hans"] } },
});

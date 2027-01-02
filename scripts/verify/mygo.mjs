// Serialized into a fresh browser context. Only explicitly modeled calls can succeed.
export function installMyGo({ language, defaults }) {
  const updatedAt = "2026-11-15T09:00:00Z";
  const memory = 16 * 1024 ** 3;
  const machine = {
    platform: "darwin",
    hostname: "Fixture Mac",
    chip: "Apple M4",
    architecture: "arm64",
    name: "Mac mini",
    os: "macOS",
    osBuild: "15.0",
    model: "Mac16,10",
    kernel: "Darwin",
    serialNumber: "DEMO",
    physicalCPUs: 10,
    logicalCPUs: 10,
    performanceCores: 4,
    efficiencyCores: 6,
    gpuCores: 10,
    memory,
    error: "",
  };
  const info = {
    machine,
    historySeconds: 3600,
    refreshSeconds: 1,
    processRefreshSeconds: 5,
    diskRefreshSeconds: 5,
    displays: [],
    version: "1.0.0",
    goVersion: "go1.27.3",
    localUpdates: false,
  };
  const items = ["Atlas", "Beacon"].map((name, i) => ({
    pid: 101 + i,
    name,
    app: "/Applications/" + name + ".app",
    identity: "fixture-" + i,
    own: true,
    userId: 501,
    path: "/Applications/" + name + ".app/Contents/MacOS/" + name,
    cpu: 23 - i,
    cpuReady: true,
    ioReady: true,
    ioError: "",
    memory: 45000000,
    threads: 3,
    readBytes: 100,
    writeBytes: 200,
    readRate: 100,
    writeRate: 200,
  }));
  const battery = {
    present: true,
    percent: 76,
    minutes: 125,
    cycles: 101,
    externalPower: true,
    charging: false,
    volts: 12.15,
    amps: 0,
    adapterWatts: 96,
    inputWatts: 53,
    watts: 0,
    systemWatts: 52.58,
    health: 96,
    temperature: 30,
    error: "",
  };
  let lowPower = false;
  const care = {
    backend: "powerui",
    limit: 80,
    original: 0,
    topUpFrom: 0,
    pending: false,
    temporary: false,
    conflict: false,
    helper: "enabled",
    maximumCapacity: 96,
    levels: [80, 85, 90, 95, 100],
    customMin: defaults.customChargeMinimum,
    error: "",
    energy: { source: "macOS SystemStats", apps: [{ name: "Atlas", path: items[0].app, impact: 100000 }], error: "" },
  };
  const snapshot = {
    sequence: 3,
    historyGeneration: 1,
    updatedAt,
    uptimeSeconds: 3600,
    battery,
    cpu: { usage: 42, user: 30, system: 12, cores: [42, 42], ready: true, error: "" },
    memory: {
      total: memory,
      used: memory / 2,
      available: memory / 2,
      app: memory / 4,
      wired: 0,
      compressed: 0,
      cached: 0,
      swapUsed: 0,
      swapTotal: 0,
      swapError: "",
      pressure: "normal",
      error: "",
    },
    gpu: { name: "Apple M4", source: "Fixture", usage: 17, memory: 50000000, available: true, error: "" },
    disk: {
      volume: { name: "Demo", mount: "/", format: "APFS", available: 120e9, total: 500e9 },
      capacityError: "",
      readBytes: 50000,
      writeBytes: 10000,
      readRate: 14000,
      writeRate: 3000,
      ready: true,
      error: "",
    },
    network: { received: 41000, sent: 2300, download: 4000, upload: 300, interfaces: [], ready: true, error: "" },
    sensors: {
      dieTemperature: 48,
      temperatureSource: "Fixture",
      powerRails: [],
      fans: [],
      electrical: [],
      temperatureSummary: { cpu: 48, gpu: 40, ssd: 38, battery: 30 },
      temperatures: [{ key: "TC0P", component: "cpu", kind: "die", celsius: 48, source: "Fixture" }],
    },
    thermal: { pressure: "normal", source: "Fixture", error: "" },
    powerAssertions: { items: [], updatedAt, source: "Fixture", error: "" },
    processUpdatedAt: updatedAt,
    processCount: items.length,
    processSkipped: 0,
    processError: "",
    topCPU: items,
    topMemory: items.map(p => ({ ...p, processes: 1, path: p.app })),
  };
  const history = [36, 39, 42].map((cpu, i) => ({
    at: new Date(Date.parse(updatedAt) - (2 - i) * 1000).toISOString(),
    cpu,
    memory: 50,
    gpu: 17,
    diskRead: 14000,
    diskWrite: 3000,
    download: 4000,
    upload: 300,
    battery: 76,
    power: 52,
    cpuTemperature: 48,
    gpuTemperature: 40,
    ssdTemperature: 38,
    batteryTemperature: 30,
  }));
  const preferences = {
    language,
    chargeManagement: defaults.defaultChargeManagement,
    energyThreshold: defaults.appEnergy.defaultLevel,
    batteryIcon: defaults.defaultBatteryIcon,
    alerts: defaults.defaultAlerts,
    menuBarItems: ["disk", "battery"],
    sidebarTools: { calculator: true, clipboard: true },
    displayKeys: false,
    updateUseSystemProxy: false,
  };
  const launcher = {
    enabled: true,
    files: true,
    weChat: false,
    shortcut: "Cmd+Space",
    appearance: defaults.launcher.defaultAppearance,
    indexing: false,
    fileCount: 12,
    spotlightConflict: false,
    error: "",
  };
  const devices = {
    updatedAt,
    supported: true,
    sequence: 1,
    error: "",
    wifi: {
      available: true,
      powered: true,
      connected: true,
      interface: "en0",
      ssid: "Studio WiFi",
      signal: -55,
      noise: -90,
      rate: 800,
      channel: 44,
      band: "5 GHz",
      width: 80,
      phy: "ax",
      security: "WPA2",
      location: "allowed",
      source: "Fixture",
    },
    bluetooth: { devices: [], available: true, powered: true, authorization: "allowed", source: "Fixture" },
    audio: {
      defaultId: "a",
      outputs: [{ id: "a", name: "Studio Audio" }],
      volume: 40,
      volumeSettable: true,
      error: "",
      source: "Fixture",
    },
  };
  const displays = { items: [], access: false, listening: false, error: "" };
  const appearance = { tint: "none", color: "#3478ef", shadow: false, border: false, shape: "none" };
  const settings = {
    enabled: true,
    alwaysHidden: true,
    usePanel: true,
    light: appearance,
    dark: appearance,
    divider: "line",
    toggleHotkey: "",
    searchHotkey: "",
    panelHotkey: "",
    menusHotkey: "",
    hoverDelay: 1,
    rehideDelay: 5,
    revealCheckInterval: 1,
    temporaryRevealSeconds: 5,
    captureTimeoutSeconds: 1,
  };
  const state = {
    supported: true,
    agentLayout: true,
    accessibility: true,
    screenRecording: true,
    expanded: false,
    items: items.map((p, i) => ({
      pid: p.pid,
      id: i + 1,
      name: p.name,
      owner: p.name,
      section: i ? "hidden" : "visible",
      movable: true,
      image: "",
      x: i * 24,
      width: 24,
    })),
    error: "",
  };
  const clipboard = {
    items: [{ id: "clip-1", kind: "clipboard", path: "", title: "Fixture note", subtitle: "Text" }],
    clipboardCount: 1,
    clipboardBytes: 12,
    pasteTarget: { version: 1, name: "Editor", accessible: true },
  };
  const calls = [],
    unexpected = [],
    listeners = new Map();
  window.fixture = {
    calls,
    unexpected,
    holdMenuRead() {
      this.menuGate = new Promise(resolve => { this.releaseMenuRead = resolve; });
    },
    holdLauncherQuery() {
      this.launcherGate = new Promise(resolve => { this.releaseLauncherQuery = resolve; });
    },
    holdAppReview() {
      this.reviewGate = new Promise(resolve => { this.releaseAppReview = resolve; });
    },
    holdDeviceRefresh() {
      this.deviceGate = new Promise(resolve => { this.releaseDeviceRefresh = resolve; });
    },
    setChargeManagement(enabled) {
      preferences.chargeManagement = enabled;
      this.emit("chargePolicyChanged", true);
    },
    setChargeLimit(limit) {
      care.limit = limit;
      this.emit("chargePolicyChanged", true);
    },
    confirmChargeLimit(registered, charging) {
      care.limitRegistered = registered;
      care.pending = !registered || charging;
      this.sampleBattery(care.limit + 1, charging ? 12 : 0, charging ? 27 : 15, 15);
      this.emit("chargePolicyChanged", true);
    },
    setChargeBackend(backend, error = "") {
      care.backend = backend;
      care.conflict = !!error;
      care.error = error;
      this.emit("chargePolicyChanged", true);
    },
    setChargeHelper(status, recovery = false) {
      care.helper = status;
      care.helperRecovery = recovery;
      care.error = recovery ? "Fixture unconfirmed charge limit" : "";
      this.emit("chargePolicyChanged", true);
    },
    pendingTopUp(helper) {
      if (helper) {
        care.topUpFrom ||= care.limit;
        care.limit = 100;
      } else {
        care.limit = care.topUpFrom;
        care.topUpFrom = 0;
      }
      care.temporary = !!helper;
      care.helper = helper || "enabled";
      this.emit("chargePanelChanged", true);
    },
    powerSource(connected, mode = lowPower) {
      lowPower = mode;
      battery.externalPower = connected;
      this.sampleBattery(47, connected ? 0 : -14.2, connected ? 18 : 0, 18);
    },
    sampleBattery(percent, watts, inputWatts, systemWatts) {
      Object.assign(battery, { percent, charging: watts > 0, watts, inputWatts, systemWatts, powerTelemetry: "AppleSMC" });
      care.optimizedLimit = 80;
      this.emit("chargePanelChanged", true);
      this.sampleCPU(snapshot.cpu.usage);
    },
    emit(event, value) {
      for (const listener of listeners.get(event) ?? []) listener(structuredClone(value));
    },
    sampleCPU(usage) {
      snapshot.cpu.usage = usage;
      snapshot.sequence++;
      snapshot.updatedAt = new Date(Date.parse(snapshot.updatedAt) + 1000).toISOString();
      history.push({ ...history.at(-1), at: snapshot.updatedAt, cpu: usage });
      snapshot.latestTrend = history.at(-1);
      this.emit("metricsChanged", snapshot);
    },
  };
  const screenshot = {
    supported: machine.platform === "darwin", permission: false, registered: false, error: "",
    settings: { enabled: defaults.screenshot.enabled, shortcut: defaults.screenshot.defaultShortcut.darwin, recordingShortcut: defaults.screenshot.recording.shortcut,
      saveDir: defaults.screenshot.defaultSaveDir, format: defaults.screenshot.defaultFormat },
  };
  const handlers = {
    ScreenshotConfiguration: () => screenshot,
    RequestScreenshotPermission() { screenshot.permission = true; return screenshot; },
    SaveScreenshotSettings(next) {
      if (window.fixture.rejectScreenshot) throw new Error("Fixture shortcut conflict");
      screenshot.settings = next;
      screenshot.registered = next.enabled;
      return screenshot;
    },
    Initialize: () => ({ info, snapshot, history }),
    History: () => history,
    HistorySince: at => history.filter(sample => Date.parse(sample.at) > Date.parse(at)),
    Refresh: () => snapshot,
    SetActivePage() {},
    SetCalculatorInputActive() {},
    Preferences: () => preferences,
    SavePreferences(value) {
      if (window.fixture.rejectPreferences) throw new Error("Fixture save rejected");
      return Object.assign(preferences, value);
    },
    StartupSettings: () => ({ enabled: false, available: true, error: "" }),
    AlertError: () => "",
    MenuBarPreview: () => ({ image: "", text: "120 GB" }),
    Processes: () => ({ items, updatedAt, total: items.length, skipped: 0, error: "" }),
    Connections: () => ({
      items: [
        {
          protocol: "TCP",
          family: "IPv4",
          local: "127.0.0.1:4321",
          remote: "",
          state: "LISTEN",
          pid: 101,
          processIdentity: "fixture-0",
          process: "Atlas",
          userId: "501",
        },
      ],
      updatedAt,
      warning: "",
    }),
    FavoritePorts: () => [],
    SaveFavoritePorts: ports => ports,
    Devices: () => devices,
    RefreshDevices: () => devices,
    DisplayControls(force) {
      if (force) displays.items = [{ id: "lcd", name: "Studio Monitor", brightness: 70, volume: 42 }];
      return displays;
    },
    ScanWiFi: () => [{ ssid: "Guest WiFi", signal: -65, channel: 6, band: "2.4 GHz", secure: true }],
    BatteryCare: () => preferences.chargeManagement
      ? { ...care, managementEnabled: true }
      : { managementEnabled: false, helper: care.helper, energy: care.energy, maximumCapacity: care.maximumCapacity, levels: [], limit: 0 },
    ChargePanel: () => ({ battery, care: handlers.BatteryCare(), lowPower: battery.externalPower ? null : lowPower }),
    SetBatteryLowPower(enable) {
      if (window.fixture.connectOnWrite) {
        window.fixture.powerSource(true);
        throw new Error("Fixture power source changed");
      }
      if (battery.externalPower || window.fixture.rejectMode) throw new Error("Fixture power change denied");
      if (care.helper !== "enabled") return care.helper;
      lowPower = enable;
      return "";
    },
    ConfigureChargeHelper(enable) {
      if (enable && care.helper === "approval") return;
      if (!enable && care.helper === "enabled" && !preferences.chargeManagement) {
        if (window.fixture.rejectRemoval) throw new Error("Fixture removal denied");
        care.helper = "off";
        return;
      }
      if (!enable || !["offline", "off"].includes(care.helper)) throw new Error("Unexpected helper change");
      if (care.helper === "offline" && window.fixture.rejectRepair) throw new Error("Fixture helper unreachable");
      care.helper = "enabled";
      care.helperRecovery = false;
      care.error = "";
    },
    ControlCharge(action, limit, expected) {
      if (action === "topUp" && expected === care.limit && expected < 100 && battery.externalPower && battery.percent < 100) {
        care.original ||= care.limit;
        care.topUpFrom = care.limit;
        care.limit = 100;
        care.temporary = true;
        return;
      }
      if (action === "cancel" && expected === 100 && care.temporary && care.topUpFrom && care.helper === "enabled") {
        care.limit = care.topUpFrom;
        if (care.limit === care.original) care.original = 0;
        care.topUpFrom = 0;
        care.temporary = false;
        return;
      }
      const allowed = action === "limit" && care.helper === "enabled" || action === "authorize" && care.helper === "offline";
      if (!allowed || expected !== care.limit) throw new Error("Unexpected limit write");
      care.original = limit === care.original ? 0 : care.original || care.limit;
      care.limit = limit;
    },
    PresentChargePanel() {},
    OpenChargeSettings() {},
    OpenBatterySettings() { throw new Error("Fixture settings unavailable"); },
    MenuBarConfiguration: () => ({ settings, state }),
    SaveMenuBarSettings(next) {
      if (window.fixture.rejectMenuSave) throw new Error("Fixture menu settings rejected");
      Object.assign(settings, next);
    },
    MenuBarAction: () => state,
    MoveMenuBarItem(id, pid, section, before, beforePID) {
      if (window.fixture.rejectMenuMove) throw new Error("Fixture menu bar is full");
      const item = state.items.find(i => i.id === id && i.pid === pid);
      const rest = state.items.filter(i => i !== item);
      const index = rest.findIndex(i => i.id === before && i.pid === beforePID && i.section === section);
      if (!item || index < 0) throw new Error("Unexpected menu bar drop");
      rest.splice(index, 0, { ...item, section });
      state.items = rest;
      return state;
    },
    InstalledApps: () => items.map(({ name, app }) => ({ name, path: app })),
    ReviewAppQuick: path => ({
      app: handlers.InstalledApps().find(app => app.path === path), bundleId: "fixture.example",
      files: [{ path, reason: "应用包" }], scanIssues: [], reviewId: 1,
    }),
    ReviewApp(path, id) {
      const review = handlers.ReviewAppQuick(path);
      if (id !== review.reviewId) throw new Error("Unexpected app review ID");
      review.files.push({ path: "/demo/fixture.example", reason: "缓存" });
      return review;
    },
    ScanCleanup: () => ({
      id: 1,
      idleDays: 30,
      categories: [
        {
          name: "Fixture cache",
          mode: "cache",
          path: "/demo",
          skipped: 0,
          error: "",
          items: [{ name: "sample.log", path: "/demo/sample.log", bytes: 1024, recommended: true, directory: false }],
        },
      ],
    }),
    CleanupProgress: () => ({ completed: 1, total: 1, category: "" }),
    ClipboardHistory: query => ({ ...clipboard, items: clipboard.items.filter(item => item.title.includes(query)) }),
    LauncherSettings: () => launcher,
    SetLauncherAppearance: value => Object.assign(launcher, { appearance: value }),
    LauncherResize() {},
    LauncherPanelState: () => ({ appearance: launcher.appearance, visible: false, clipboard: false }),
    LauncherHide() {},
    LauncherOpen() {
      if (window.fixture.failLauncherOpen) {
        window.fixture.emit("launcherHidden", true);
        throw new Error("Fixture could not open file");
      }
    },
    LauncherClipboardQuery: () => ({ ...clipboard, clipboardStatus: "on" }),
    LauncherQuery: query => ({
      items: query ? window.fixture.launcherItems ?? items.map(p => ({ id: "app:" + p.app, title: p.name, subtitle: "Demo", path: p.app, kind: "app" })) : [],
    }),
    CalculatorSheet: () => ({ format: { grouping: "none", decimalPlaces: 2 }, history: [], maxDecimalPlaces: 12 }),
  };
  const namespaces = {
    ScreenshotConfiguration: "Screenshot", RequestScreenshotPermission: "Screenshot", SaveScreenshotSettings: "Screenshot",
    Initialize: "System", History: "System", HistorySince: "System", Refresh: "System",
    SetActivePage: "System", AlertError: "System", Processes: "System", Connections: "System",
    FavoritePorts: "System", SaveFavoritePorts: "System",
    Preferences: "Preferences", SavePreferences: "Preferences", StartupSettings: "Preferences", MenuBarPreview: "Preferences",
    Devices: "Devices", RefreshDevices: "Devices", DisplayControls: "Devices", ScanWiFi: "Devices",
    BatteryCare: "Battery", ChargePanel: "Battery", SetBatteryLowPower: "Battery", ConfigureChargeHelper: "Battery",
    ControlCharge: "Battery", PresentChargePanel: "Battery", OpenChargeSettings: "Battery", OpenBatterySettings: "Battery",
    MenuBarConfiguration: "MenuBar", SaveMenuBarSettings: "MenuBar", MenuBarAction: "MenuBar", MoveMenuBarItem: "MenuBar",
    InstalledApps: "Storage", ReviewAppQuick: "Storage", ReviewApp: "Storage", ScanCleanup: "Storage", CleanupProgress: "Storage",
    ClipboardHistory: "Clipboard",
    LauncherSettings: "Launcher", SetLauncherAppearance: "Launcher", LauncherResize: "Launcher",
    LauncherPanelState: "Launcher", LauncherHide: "Launcher", LauncherOpen: "Launcher",
    LauncherClipboardQuery: "Launcher", LauncherQuery: "Launcher",
    CalculatorSheet: "Calculator", SetCalculatorInputActive: "Calculator",
  };
  window.mygo = {
    locale: language,
    dir: "ltr",
    on(event, listener) {
      if (!listeners.has(event)) listeners.set(event, new Set());
      listeners.get(event).add(listener);
      return () => listeners.get(event).delete(listener);
    },
    async callWith(method, args) {
      const dot = method.indexOf(".");
      const ns = dot >= 0 ? method.slice(0, dot) : "";
      const name = dot >= 0 ? method.slice(dot + 1) : "";
      if (!Object.hasOwn(handlers, name) || namespaces[name] !== ns) {
        unexpected.push(method);
        throw new Error("Unmodeled MyGo call: " + method);
      }
      calls.push({ name, args: structuredClone(args) });
      if (name === "MenuBarAction" && window.fixture.menuGate) {
        const gate = window.fixture.menuGate;
        window.fixture.menuGate = null;
        await gate;
      }
      if (name === "LauncherQuery" && window.fixture.launcherGate) {
        await window.fixture.launcherGate;
        window.fixture.launcherGate = null;
      }
      if (name === "ReviewApp" && window.fixture.reviewGate) {
        await window.fixture.reviewGate;
        window.fixture.reviewGate = null;
      }
      if (name === "RefreshDevices" && window.fixture.deviceGate) {
        devices.sequence++;
        await window.fixture.deviceGate;
        window.fixture.deviceGate = null;
      }
      return structuredClone(handlers[name](...args));
    },
  };
}

import { describe, expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";

const jxaPath = join(import.meta.dir, "..", "internal", "battery", "limit.jxa");
const jxaSource = readFileSync(jxaPath, "utf8");

function runLimitJXA(opts: {
  argv: string[];
  initialMode: number;
  initialLimit: number;
  resumedLimit?: number;
  initialPrefs: Record<string, number>;
  onApply?: (state: {
    mode: number;
    limit: number;
    prefs: Record<string, number>;
    appliedValues: Record<string, number>;
    calls: string[];
  }) => boolean;
}) {
  const state = {
    mode: opts.initialMode,
    limit: opts.initialLimit,
    prefs: { ...opts.initialPrefs },
    calls: [] as string[],
  };

  const client = {
    isMCLSupported: true,
    isMCLCurrentlyEnabled(errRef: any[]) {
      errRef[0] = null;
      return String(state.mode);
    },
    getMCLLimitWithError(errRef: any[]) {
      errRef[0] = null;
      return state.limit;
    },
    enableMCL(errRef: any[]) {
      errRef[0] = null;
      state.calls.push("enableMCL");
      state.mode = 1;
      state.limit = opts.resumedLimit ?? 80;
      state.prefs = { MCLFeatureState: 1, mclLimitValue: state.limit };
      return true;
    },
    disableMCL(errRef: any[]) {
      errRef[0] = null;
      state.calls.push(`disableMCL(${state.limit})`);
      state.mode = 0;
      state.limit = 100;
      return true;
    },
    temporarilyDisableMCL(errRef: any[]) {
      errRef[0] = null;
      state.calls.push(`temporarilyDisableMCL(${state.limit})`);
      state.mode = 3;
      state.limit = 100;
      return true;
    },
  };

  const dollar = Object.assign((x: any) => x, {
    geteuid: () => 0,
    notify_post: () => 0,
    kCFPreferencesCurrentUser: "u",
    kCFPreferencesAnyHost: "h",
    NSProcessInfo: { processInfo: { operatingSystemVersion: { majorVersion: 27 } } },
    NSBundle: { bundleWithPath: () => ({ load: true }) },
    NSClassFromString: () => ({ alloc: { initWithClientName: () => client } }),
    NSRunningApplication: { runningApplicationsWithBundleIdentifier: () => ({ count: 0 }) },
    NSNumber: { numberWithInt: (n: number) => n },
    NSThread: { sleepForTimeInterval: () => {} },
    CFPreferencesSynchronize: () => true,
    CFPreferencesCopyMultiple: () => ({ ...state.prefs }),
    CFPreferencesSetMultiple: (values: Record<string, number>, remove: string[]) => {
      state.calls.push(`writePrefs(${JSON.stringify(values)})`);
      for (const k of remove) delete state.prefs[k];
      Object.assign(state.prefs, values);
      if (opts.onApply) {
        opts.onApply({ ...state, appliedValues: values, calls: state.calls });
        // sync back any mutations done inside onApply
      }
    },
  });

  // Wire onApply so it can mutate state directly
  dollar.CFPreferencesSetMultiple = (values: Record<string, number>, remove: string[]) => {
    state.calls.push(`writePrefs(${JSON.stringify(values)})`);
    for (const k of remove) delete state.prefs[k];
    Object.assign(state.prefs, values);
    if (opts.onApply) {
      opts.onApply({
        get mode() { return state.mode; },
        set mode(v) { state.mode = v; },
        get limit() { return state.limit; },
        set limit(v) { state.limit = v; },
        get prefs() { return state.prefs; },
        set prefs(v) { state.prefs = v; },
        appliedValues: values,
        calls: state.calls,
      });
    }
  };

  const ObjC = {
    import: () => {},
    bindFunction: () => {},
    castRefToObject: (x: any) => x,
    deepUnwrap: (x: any) => ({ ...x }),
    unwrap: (x: any) => x,
  };
  const Ref = () => [null];

  const fn = new Function("ObjC", "$", "Ref", `${jxaSource}\nreturn run;`);
  const run = fn(ObjC, dollar, Ref);
  const result = run(opts.argv);
  return { result, state };
}

test("resuming an already restored custom target does not overwrite it", () => {
  const { result, state } = runLimitJXA({
    argv: ["75", "100", "3"], initialMode: 3, initialLimit: 100,
    initialPrefs: { MCLFeatureState: 3, mclLimitValue: 75 }, resumedLimit: 75,
  });
  expect(result).toBe("ok");
  expect(state.calls).toEqual(["enableMCL"]);
});

describe("limit.jxa rollback safety (R8-P1-09)", () => {
  test("does not roll back when external tool changes saved prefs before timeout", () => {
    const { result, state } = runLimitJXA({
      argv: ["75", "100", "0"],
      initialMode: 0,
      initialLimit: 100,
      initialPrefs: {},
      onApply(s) {
        // External tool updates saved prefs to 85 while active remains 80.
        s.prefs = { MCLFeatureState: 1, mclLimitValue: 85 };
        return true;
      },
    });
    expect(result).toBe("changed");
    expect(state.calls.filter(c => c.startsWith("disableMCL"))).toEqual([]);
    expect(state.prefs.mclLimitValue).toBe(85);
  });

  test("does not roll back when external tool changes active limit to 85 while saved prefs stay 75", () => {
    const { result, state } = runLimitJXA({
      argv: ["75", "100", "0"],
      initialMode: 0,
      initialLimit: 100,
      initialPrefs: {},
      onApply(s) {
        // External tool changes live active limit to 85 while saved prefs still show 75.
        s.mode = 1;
        s.limit = 85;
        return true;
      },
    });
    expect(result).toBe("changed");
    expect(state.calls.filter(c => c.startsWith("disableMCL"))).toEqual([]);
    expect(state.mode).toBe(1);
    expect(state.limit).toBe(85);
    expect(state.calls.filter(c => c.startsWith("writePrefs")).length).toBe(1);
  });

  test("still rolls back cleanly when neither prefs nor active policy changed externally", () => {
    const { result, state } = runLimitJXA({
      argv: ["75", "100", "0"],
      initialMode: 0,
      initialLimit: 100,
      initialPrefs: {},
      onApply() {
        // PowerUI never applies 75 (active stays 80, prefs stay 75 -> both are ours).
        return true;
      },
    });
    expect(result).toBe("failed");
    expect(state.calls.filter(c => c.startsWith("disableMCL")).length).toBe(1);
    expect(state.mode).toBe(0);
    expect(state.limit).toBe(100);
  });
});

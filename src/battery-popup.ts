import { locale, onLocaleChange } from "mygo-runtime";
import { type ChargePanelState, chargeControls } from "./battery-care";
import { bindChargeControls, receiveChargePolicy, syncChargeInputs } from "./charge-controller";
import { ensureLanguage, t } from "./i18n";
import { updateLiveContent } from "./live-content";
import { Battery, events } from "./mygo";
import { singleFlight } from "./single-flight";

const root = document.getElementById("charge-panel")!;
let state: ChargePanelState | undefined;
let presented = false;

let editTimer: number | undefined;
root.addEventListener("pointerdown", event => {
  if (event.button !== 0 || (event.target as Element).closest("input, button, label, .charge-meter")) return;
  editTimer = window.setTimeout(() => {
    const limit = root.querySelector<HTMLInputElement>('[data-charge-input="text"]:enabled');
    limit?.focus();
    limit?.select();
  }, 500);
});
for (const event of ["pointerup", "pointercancel", "pointerleave"]) {
  root.addEventListener(event, () => clearTimeout(editTimer));
}

function render() {
  if (!state) return;
  if (state.careReadError) {
    root.textContent = state.careReadError;
    return;
  }
  if (!state.snapshot.battery.present || state.snapshot.battery.error) {
    root.textContent = state.snapshot.battery.error || t("未检测到内置电池");
    return;
  }
  updateLiveContent(root, chargeControls(state));
  syncChargeInputs(root);
}

root.addEventListener("click", async event => {
  const button = (event.target as Element).closest<HTMLButtonElement>("button");
  if (!state || !button || button.disabled || state.chargeBusy) return;
  const action = button.dataset.action;
  if (action === "open-power-settings") {
    try {
      await Battery.openBatterySettings();
    } catch (reason) {
      state.powerError = String(reason);
      render();
    }
    return;
  }
  state.powerError = "";
  state.powerSetup = "";
  if (action !== "toggle-battery-low-power" && action !== "enable-power-helper") return;
  const { battery, lowPower } = state.snapshot;
  if (battery.externalPower || lowPower == null) return;
  state.chargeBusy = true;
  render();
  try {
    if (action === "enable-power-helper") await Battery.configureChargeHelper(true);
    else state.powerSetup = await Battery.setBatteryLowPower(!lowPower);
  } catch (reason) {
    state.powerError = String(reason);
  }
  await read(true);
  state.chargeBusy = false;
  render();
});

const read = singleFlight(async () => {
  try {
    const snapshot = await Battery.chargePanel();
    if (!state) {
      state = { snapshot };
      bindChargeControls(root, state, render, read);
    }
    if (!state.chargeBusy && snapshot.lowPower !== state.snapshot.lowPower) {
      state.powerError = "";
      state.powerSetup = "";
    }
    if (snapshot.battery.externalPower || snapshot.care.helper === "enabled") state.powerSetup = "";
    state.snapshot = snapshot;
    receiveChargePolicy(state, snapshot.care);
    if (!state.chargeBusy) render();
  } catch (reason) {
    if (!state) { root.textContent = String(reason); return; }
    receiveChargePolicy(state, undefined, String(reason));
    render();
  }
});

async function language(tag: string) {
  if (!await ensureLanguage(tag)) return;
  document.documentElement.lang = tag;
  await read();
  if (!presented) {
    presented = true;
    await Battery.presentChargePanel(Math.ceil(root.getBoundingClientRect().height));
  }
}
events.chargePanelChanged.on(() => { if (!state?.chargeBusy) void read(); });
events.chargePolicyChanged.on(() => { if (!state?.chargeBusy) void read(true); });
onLocaleChange(tag => { void language(tag); });
void language(locale());

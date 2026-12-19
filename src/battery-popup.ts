import { locale, onLocaleChange } from "mygo-runtime";
import { type ChargePanelState, chargeControls } from "./battery-care";
import { bindChargeControls, receiveChargePolicy, syncChargeInputs } from "./charge-controller";
import { ensureLanguage, t } from "./i18n";
import { updateLiveContent } from "./live-content";
import { System, events } from "./mygo";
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
  if (!state.snapshot.battery.present || state.snapshot.battery.error) {
    root.textContent = state.snapshot.battery.error || t("未检测到内置电池");
    return;
  }
  updateLiveContent(root, chargeControls(state));
  syncChargeInputs(root);
}

const read = singleFlight(async () => {
  try {
    const snapshot = await System.chargePanel();
    if (!state) {
      state = { snapshot };
      bindChargeControls(root, state, render, read);
    }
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
    await System.presentChargePanel(Math.ceil(root.getBoundingClientRect().height));
  }
}
events.chargePanelChanged.on(() => { if (!state?.chargeBusy) void read(); });
events.chargePolicyChanged.on(() => { if (!state?.chargeBusy) void read(true); });
onLocaleChange(tag => { void language(tag); });
void language(locale());

import { type BatteryCareState, chargeTarget, needsChargeHelper } from "./battery-care";
import { t } from "./i18n";
import { type Care as BatteryCare, Battery } from "./mygo";

export function receiveChargePolicy(state: BatteryCareState, care: BatteryCare | undefined, error = "") {
  const changed = state.care?.limit !== care?.limit && care?.limit !== state.writingLimit;
  if (care?.helperRecovery) {
    if (!state.care?.helperRecovery) state.chargeError = "";
    state.applyWhenIdle = false;
    state.chargeDraft = undefined;
    state.writingLimit = undefined;
  } else if (state.chargeDraft != null && (changed || !care?.managementEnabled || care.temporary || care.conflict || !care.levels?.length)) {
    state.applyWhenIdle = false;
    state.chargeDraft = undefined;
    if (care?.managementEnabled && !care.conflict) state.chargeError = t("系统充电策略已变化，请核对后重试。");
  }
  if (state.care?.managementEnabled && care && !care.managementEnabled) state.chargeError = "";
  if (state.care?.helperRecovery && care && !care.helperRecovery) state.chargeError = "";
  if (state.care?.topUpFrom && care?.limit === state.care.topUpFrom && !care.temporary) state.chargeError = "";
  const apply = state.afterHelperApproval;
  const unchanged = state.chargeDraft != null && !state.paused && !state.chargeBusy &&
    !state.chargeError && !care?.error && state.care?.backend === care?.backend;
  if (apply && (!unchanged || care?.helper !== "approval")) {
    state.afterHelperApproval = undefined;
    if (!unchanged || care?.helper !== "enabled") state.chargeDraft = undefined;
  }
  state.care = care;
  state.careReadError = error;
  if (unchanged && care?.helper === "enabled") apply?.();
}

export function syncChargeInputs(root: HTMLElement) {
  for (const field of root.querySelectorAll<HTMLInputElement>("[data-charge-input]")) {
    if (field.value !== field.defaultValue) field.value = field.defaultValue;
  }
}

export function bindChargeControls(root: HTMLElement, state: BatteryCareState, render: () => void, read: (force: boolean) => Promise<void>) {
  async function change(action: "limit" | "authorize" | "topUp" | "cancel" | "restore" | "setup" | "remove", limit = 0) {
    if (!state.care || state.chargeBusy || (!state.care.managementEnabled && action !== "remove")) return;
    if (state.care.helperRecovery && action !== "setup") return;
    if ((state.care.conflict || state.paused) && action !== "setup" && action !== "remove") return;
    const expected = state.care.limit;
    state.afterHelperApproval = undefined;
    if (action !== "setup") state.chargeDraft = undefined;
    if (action === "limit" && limit === expected) { render(); return; }
    // Retain the submitted marker until the post-write sample is ready.
    state.writingLimit = action === "limit" || action === "authorize" ? limit : undefined;
    state.chargeBusy = true;
    state.chargeError = "";
    render();
    try {
      if (action === "setup" || action === "remove") await Battery.configureChargeHelper(action === "setup");
      else await Battery.controlCharge(action, limit, expected);
    } catch (reason) {
      state.applyWhenIdle = false;
      state.writingLimit = undefined;
      if (action !== "setup") state.chargeDraft = undefined;
      state.chargeError = reason instanceof Error ? reason.message : String(reason);
      render();
    }
    await read(true);
    state.chargeBusy = false;
    state.writingLimit = undefined;
    if (action === "setup" && !state.chargeError && state.care?.helper === "approval" && state.chargeDraft != null) {
      state.afterHelperApproval = applyDraft;
    }
    if (state.applyWhenIdle || (action === "setup" && !state.chargeError && state.care?.helper === "enabled")) {
      state.applyWhenIdle = false;
      applyDraft();
    }
    render();
  }

  function applyDraft() {
    if (!state.care || state.chargeDraft == null) return;
    const target = chargeTarget(state.care, state.chargeDraft);
    if (target == null || needsChargeHelper(state.care, target)) return;
    if (state.chargeBusy) {
      state.applyWhenIdle = true;
      return;
    }
    void change("limit", target);
  }

  root.addEventListener("input", event => {
    const field = event.target as HTMLInputElement;
    const kind = field.dataset.chargeInput;
    if (!kind || !state.care || (event as InputEvent).isComposing) return;
    state.afterHelperApproval = undefined;
    state.applyWhenIdle = false;
    state.chargeDraft = kind === "slider" && !state.care.customMin
      ? String(state.care.levels[Number(field.value)]) : field.value;
    state.chargeError = "";
    if (kind === "text") applyDraft();
    render();
  });

  // Range input previews every position. Native change commits the release or a key step.
  root.addEventListener("change", event => {
    if ((event.target as HTMLInputElement).dataset.chargeInput === "slider") applyDraft();
  });

  root.addEventListener("focusout", event => {
    if ((event.target as HTMLInputElement).dataset.chargeInput !== "text" || !state.care) return;
    if (state.chargeDraft != null && chargeTarget(state.care, state.chargeDraft) == null) {
      state.chargeDraft = undefined;
      render();
    }
  });

  root.addEventListener("click", event => {
    const button = (event.target as Element).closest("button");
    if (!button || button.disabled) return;
    const action = button.dataset.charge;
    if (action === "authorize") void change("authorize", Number(button.dataset.limit));
    if (action === "topUp" || action === "cancel" || action === "restore") void change(action);
    if (action === "limit") {
      const target = Number(button.dataset.limit);
      if (state.care && needsChargeHelper(state.care, target)) {
        state.afterHelperApproval = undefined;
        state.chargeDraft = String(target);
        state.chargeError = "";
        render();
      } else {
        void change("limit", target);
      }
    }
    const command = button.dataset.action;
    if (command === "enable-charge-helper") void change("setup");
    if (command === "remove-charge-helper") void change("remove");
    if (command === "charge-options" || command === "open-battery-settings") {
      const open = command === "charge-options" ? Battery.openChargeSettings() : Battery.openBatterySettings();
      void open.catch(reason => {
        state.chargeError = String(reason);
        render();
      });
    }
  });

  root.addEventListener("keydown", event => {
    if (event.isComposing || state.chargeDraft == null || !(event.target as HTMLElement).dataset.chargeInput) return;
    if (event.key === "Escape") {
      event.preventDefault();
      state.applyWhenIdle = false;
      state.chargeDraft = undefined;
      render();
    } else if (event.key === "Enter") {
      event.preventDefault();
      applyDraft();
    }
  });
}

import assert from "node:assert/strict";
import en from "../../internal/localization/en.json" with { type: "json" };

async function waitForCall(page, name) {
  await page.waitForFunction(key => window.fixture.calls.some(call => call.name === key), name);
  return page.evaluate(key => window.fixture.calls.findLast(call => call.name === key).args, name);
}

// Separate WebViews exercise startup orders without resetting the main scenario's IPC log.
async function checkSettingsStartup(page) {
  const modes = ["early", "charge", "retry"];
  await page.addInitScript(names => {
    if (!names.includes(window.name)) return;
    document.addEventListener("readystatechange", () => {
      if (document.readyState !== "interactive") return;
      window.fixture.setChargeManagement(true);
      window.fixture.setChargeLimit(89);
      const call = window.mygo.callWith;
      let reads = 0;
      window.mygo.callWith = async (method, ...args) => {
        if (window.name !== "retry" && method === "System.Initialize") {
          // A later native Settings command must win while bootstrap is pending.
          window.fixture.emit("chargeSettingsOpened", true);
          if (window.name === "early") window.fixture.emit("settingsOpened", true);
          await new Promise(resolve => { window.fixture.releaseInitialize = resolve; });
        }
        if (window.name === "retry" && method === "Preferences.Preferences" && ++reads <= 2) throw new Error("Fixture read rejected");
        return call(method, ...args);
      };
    });
  }, modes);
  for (const mode of modes) {
    await page.evaluate(name => {
      const frame = document.createElement("iframe");
      frame.name = name;
      frame.src = location.href;
      frame.style.cssText = "position: fixed; inset: 0; width: 100%; height: 100%; z-index: 1000";
      document.body.append(frame);
    }, mode);
    const frame = page.frameLocator(`iframe[name="${mode}"]`);
    if (mode !== "retry") {
      await frame.locator(mode === "early" ? ".settings-page" : '#navigation [data-page="energy"][aria-current="page"]').waitFor();
      await page.frame(mode).evaluate(() => window.fixture.releaseInitialize());
    } else {
      await frame.locator('.metric-card[data-page="cpu"]').waitFor();
      await frame.locator('#navigation [data-page="settings"]').click();
      await frame.locator('[data-action="load-settings"]').click();
    }
    if (mode === "charge") {
      await frame.locator("#charge-management:focus").waitFor();
      assert.equal(await frame.locator('[data-charge-input="slider"]').inputValue(), "89");
    } else {
      await frame.locator('[data-action="open-charge-settings"]').filter({ hasText: "89%" }).waitFor();
      await frame.locator(".tray-preview").filter({ hasText: "120 GB" }).waitFor();
      await frame.locator('#navigation [data-page="settings"][aria-current="page"]').waitFor();
    }
    assert.deepEqual(await page.frame(mode).evaluate(() => window.fixture.unexpected), []);
    await page.locator(`iframe[name="${mode}"]`).evaluate(node => node.remove());
  }
}

async function repairChargeHelper(page, editLimit) {
  await page.evaluate(recovery => window.fixture.setChargeHelper("offline", recovery), !editLimit);
  const repair = page.locator('[data-action="enable-charge-helper"]');
  await repair.waitFor();
  assert.match(await repair.innerText(), /Repair helper|修复助手/);
  const field = page.locator('[data-charge-input="text"]');
  if (editLimit) {
    await field.fill("75");
  } else {
    await page.getByRole("alert").filter({ hasText: "Fixture unconfirmed charge limit" }).waitFor();
    assert.ok(await field.isDisabled());
    assert.ok(await page.locator('[data-action="toggle-charge-management"]').isDisabled());
    assert.equal(await page.locator('[data-charge="authorize"], [data-action="remove-charge-helper"]').count(), 0);
    assert.ok(await repair.isEnabled());
  }
  assert.equal(await page.evaluate(() => window.fixture.calls.some(c => c.name === "ControlCharge")), false);
  await repair.click();
  await repair.waitFor({ state: "detached" });
  assert.ok(await field.isEnabled());
  assert.equal(await page.getByRole("alert").filter({ hasText: "Fixture unconfirmed charge limit" }).count(), 0);
  if (editLimit) await waitForCall(page, "ControlCharge");
  const actions = await page.evaluate(() => window.fixture.calls.filter(c => ["ConfigureChargeHelper", "ControlCharge"].includes(c.name)));
  const expected = [{ name: "ConfigureChargeHelper", args: [true] }];
  if (editLimit) expected.push({ name: "ControlCharge", args: ["limit", 75, 80] });
  assert.deepEqual(actions, expected);
}

async function checkChargeTransition(page) {
  const field = page.locator('[data-charge-input="text"]');
  const hint = page.locator('.charge-controls .charge-hint[role="status"]');
  const limit = await field.inputValue();
  const zh = "检测到其他工具暂停了充电。如使用 AlDente，请关闭「应用程序关闭时停止充电」后退出。";
  const message = await page.locator("html").getAttribute("lang") === "zh" ? zh : en[zh];
  await page.evaluate(error => {
    window.fixture.sampleBattery(70, 0, 20, 18.57);
    window.fixture.setChargeBackend("smc-inhibit", error);
  }, message);
  const conflict = page.getByRole("alert").filter({ hasText: message });
  await conflict.waitFor();
  assert.ok(await field.isDisabled());
  assert.ok(await page.locator('[data-charge="topUp"]').isDisabled());
  await page.evaluate(() => window.fixture.setChargeBackend("smc-inhibit"));
  await conflict.waitFor({ state: "detached" });
  assert.ok(await field.isEnabled());
  assert.equal(await field.inputValue(), limit);
  await page.evaluate(() => {
    window.fixture.setChargeBackend("powerui");
    window.fixture.sampleBattery(73, -21.29, 0.20, 24);
  });
  await field.fill("89");
  await hint.filter({ hasText: /等待系统恢复充电|Waiting for macOS to resume charging/ }).waitFor();
  await page.locator(".power-flow.flow-merge").waitFor();
  await page.evaluate(() => window.fixture.sampleBattery(73, 63.54, 78, 14.80));
  await page.locator('.charge-meter[data-charging=true]').waitFor();
  await page.locator(".power-flow.flow-split").waitFor();
  assert.equal(await hint.count(), 0);
  await page.evaluate(() => window.fixture.sampleBattery(80, 0, 13, 13.03));
  await hint.filter({ hasText: /80%.*89%/ }).waitFor();
  await page.locator('.charge-meter[data-charging=false]').waitFor();
  await page.locator(".power-flow.flow-single").waitFor();
  assert.equal(await field.inputValue(), "89");
  await checkLimitConfirmation(page);
}

export async function checkLimitConfirmation(page) {
  const start = await page.evaluate(() => window.fixture.calls.length);
  const zh = await page.evaluate(() => document.documentElement.lang === "zh");
  for (const [registered, charging, message] of [
    [false, true, "已保存，尚未确认系统执行此上限。"],
    [true, true, "上限已设定，电池仍在充电。"],
    [true, false, "限充已生效，电池已停止充电。"],
  ]) {
    await page.evaluate(args => window.fixture.confirmChargeLimit(...args), [registered, charging]);
    await page.waitForFunction(text => document.querySelector('.charge-controls [role="status"]')?.textContent === text, zh ? message : en[message]);
  }
  assert.deepEqual(await page.evaluate(offset => window.fixture.calls.slice(offset)
    .filter(c => ["ControlCharge", "ConfigureChargeHelper"].includes(c.name)), start), []);
}

export async function checkDelayedChargeApproval(page) {
  const start = await page.evaluate(() => {
    window.fixture.setChargeLimit(75);
    window.fixture.setChargeHelper("approval");
    return window.fixture.calls.length;
  });
  await page.waitForFunction(offset => window.fixture.calls.slice(offset).some(c => c.name === "ChargePanel"), start);
  await page.fill('[data-charge-input="text"]', "78");
  await page.waitForSelector('[data-action="enable-charge-helper"]:enabled');
  await page.click('[data-action="enable-charge-helper"]');
  await page.waitForSelector('[data-action="enable-charge-helper"]:enabled');
  await page.evaluate(() => window.fixture.setChargeHelper("enabled"));
  await page.waitForFunction(offset => window.fixture.calls.slice(offset).some(c => c.name === "ControlCharge"), start, { timeout: 3000 });
  await page.waitForSelector('[data-charge="topUp"]:enabled');
  assert.deepEqual(await page.evaluate(offset => window.fixture.calls.slice(offset)
    .filter(c => ["ControlCharge", "ConfigureChargeHelper"].includes(c.name)).map(c => [c.name, ...c.args]), start),
    [["ConfigureChargeHelper", true], ["ControlCharge", "limit", 78, 75]]);
}

export async function checkTopUpRecovery(page) {
  const start = await page.evaluate(() => {
    window.fixture.setChargeManagement(true);
    window.fixture.setChargeLimit(75);
    window.fixture.powerSource(true);
    return window.fixture.calls.length;
  });
  await page.waitForSelector('[data-charge="topUp"]:enabled');
  await page.click('[data-charge="topUp"]');
  await page.waitForSelector('[data-charge="cancel"]:enabled');
  await page.evaluate(() => {
    window.fixture.sampleBattery(100, 0, 15, 15);
    window.fixture.setChargeHelper("off");
    window.fixture.powerSource(false);
  });
  await page.waitForSelector('[data-action="toggle-battery-low-power"]');
  await page.waitForSelector('[data-action="enable-charge-helper"]:enabled');
  await page.evaluate(() => {
    window.fixture.powerSource(true);
    window.fixture.sampleBattery(77, 0, 15, 15);
  });
  await page.waitForSelector('.charge-toolbar [data-action="enable-charge-helper"]:enabled');
  await page.click('[data-action="enable-charge-helper"]');
  await page.waitForSelector('[data-charge="cancel"]:enabled');
  await page.click('[data-charge="cancel"]');
  await page.waitForSelector('[data-charge="topUp"]:enabled');
  assert.equal(await page.evaluate(() => document.querySelector('[data-charge-input="text"]').value), "75");
  assert.deepEqual(await page.evaluate(offset => window.fixture.calls.slice(offset)
    .filter(c => ["ControlCharge", "ConfigureChargeHelper"].includes(c.name)).map(c => [c.name, ...c.args]), start),
    [["ControlCharge", "topUp", 0, 75], ["ConfigureChargeHelper", true], ["ControlCharge", "cancel", 0, 100]]);
}

async function checkBatteryMode(page) {
  const mode = page.getByRole("switch", { name: /Low Power Mode|低电量模式/ });
  const topUp = page.locator('[data-charge="topUp"]');
  const input = page.locator('[data-charge-input="text"]');
  await topUp.waitFor();
  await page.evaluate(() => window.fixture.powerSource(false));
  await mode.waitFor();
  assert.equal(await topUp.count(), 0);
  assert.equal(await mode.getAttribute("aria-checked"), "false");
  assert.equal(await mode.evaluate(button => button.offsetTop === button.parentElement.firstElementChild.offsetTop), true);
  for (const [helper, action] of [["offline", "authorize"], ["enabled", "cancel"]]) {
    await page.evaluate(value => window.fixture.pendingTopUp(value), helper);
    const restore = page.locator(`.charge-actions [data-charge="${action}"]`);
    await restore.waitFor();
    assert.ok(await mode.isVisible());
    assert.ok(await restore.evaluate(button => {
      const style = getComputedStyle(button);
      return style.color !== style.backgroundColor && button.scrollWidth <= button.clientWidth;
    }));
  }
  await page.evaluate(() => window.fixture.pendingTopUp(null));
  await page.locator('[data-charge="cancel"]').waitFor({state: "detached"});
  await mode.press("Space");
  await page.locator('.charge-meter[data-low-power="true"]').waitFor();
  assert.equal(await mode.getAttribute("aria-checked"), "true");
  await page.evaluate(() => window.fixture.powerSource(true));
  await topUp.waitFor();
  assert.equal(await mode.count(), 0);
  assert.equal(await topUp.isEnabled(), true);
  await page.evaluate(() => window.fixture.powerSource(false));
  await mode.waitFor();
  assert.equal(await mode.getAttribute("aria-checked"), "true");
  await mode.click();
  await page.locator('.charge-meter[data-low-power="false"]').waitFor();
  await page.evaluate(() => {
    window.fixture.powerSource(false, true);
    window.fixture.rejectMode = true;
  });
  await page.locator('.charge-meter[data-low-power="true"]').waitFor();
  await mode.click();
  await page.getByRole("alert").filter({ hasText: "Fixture power change denied" }).waitFor();
  assert.equal(await mode.getAttribute("aria-checked"), "true");
  assert.equal(await input.inputValue(), "75");
  await page.evaluate(() => {
    window.fixture.rejectMode = false;
    window.fixture.powerSource(true, false);
  });
  await topUp.waitFor();
  assert.equal(await page.getByRole("alert").count(), 0);
  const changes = await page.evaluate(() => window.fixture.calls.filter(c => c.name === "SetBatteryLowPower"));
  assert.deepEqual(changes.map(c => c.args), [[true], [false], [false]]);

  // Approval can finish in System Settings while the panel is still open.
  await page.evaluate(() => {
    window.fixture.setChargeHelper("approval");
    window.fixture.powerSource(false, false);
  });
  await mode.click();
  const approval = page.locator('[data-action="enable-power-helper"]');
  await approval.waitFor();
  await page.evaluate(() => window.fixture.setChargeHelper("enabled"));
  await approval.waitFor({ state: "detached" });
  assert.equal(await mode.getAttribute("aria-checked"), "false");
  assert.equal(await page.evaluate(() => window.fixture.calls.filter(c => c.name === "SetBatteryLowPower").length), changes.length + 1);
  await page.evaluate(() => window.fixture.powerSource(true, false));
  await topUp.waitFor();
}

async function history(page, key) {
  await page.locator('[data-range="300"]').click();
  await page.locator('[data-range="300"][aria-pressed=true]').waitFor();
  const peak = page.locator(`[data-peak="${key}"]`).first();
  await peak.click();
  await page.locator(`[data-peak="${key}"][aria-pressed=true]`).first().waitFor();
  await page.keyboard.press("Escape");
  assert.equal(await peak.getAttribute("aria-pressed"), "false");
  const pause = page.locator('[data-action="pause"]');
  await pause.click();
  await page.locator('[data-action="pause"][aria-pressed=true]').waitFor();
  if (key === "cpu") {
    await page.evaluate(() => window.fixture.sampleCPU(73));
    assert.equal(await page.locator("#nav-cpu").innerText(), "42%");
  }
  await pause.click();
  await page.locator('[data-action="pause"][aria-pressed=false]').waitFor();
  if (key === "cpu") await page.locator("#nav-cpu").getByText("73%", { exact: true }).waitFor();
}

export const pages = {
  overview: async page => {
    const cpu = page.locator('.metric-card[data-page="cpu"]');
    assert.match(await cpu.innerText(), /42/);
    await cpu.click();
    await page.locator('#navigation [data-page="cpu"][aria-current]').waitFor();
    await page.locator('#navigation [data-page="overview"]').click();
    await cpu.waitFor();
  },
  cpu: page => history(page, "cpu"),
  memory: page => history(page, "memory"),
  gpu: page => history(page, "gpu"),
  disk: page => history(page, "diskRead"),
  network: page => history(page, "download"),
  energy: async page => {
    const toggle = page.locator('[data-action="toggle-charge-management"]');
    const field = page.locator('[data-charge-input="text"]');
    await page.getByText("Atlas", { exact: true }).first().waitFor();
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    assert.equal(await field.count(), 0);
    await toggle.press("Space");
    assert.equal(await field.inputValue(), "80");
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    await repairChargeHelper(page, false);
    await page.evaluate(() => { window.fixture.rejectPreferences = true; });
    await toggle.click();
    const error = page.getByRole("alert").filter({ hasText: "Fixture save rejected" });
    await error.waitFor();
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    assert.equal(await field.inputValue(), "80");
    await checkChargeTransition(page);
    await page.locator(".charge-policy .charge-hint").filter({ hasText: /80%.*(下次启动|resumes on launch)/ }).waitFor();
    await page.evaluate(() => { window.fixture.rejectPreferences = false; });
    await toggle.click();
    await error.waitFor({ state: "hidden" });
    await field.waitFor({ state: "detached" });
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    assert.equal(await page.locator('#charge-management [data-charge], #charge-management [data-action="enable-charge-helper"]').count(), 0);
    const remove = page.locator('[data-action="remove-charge-helper"]');
    await page.evaluate(() => { window.fixture.rejectRemoval = true; });
    await remove.click();
    await page.getByRole("alert").filter({ hasText: "Fixture removal denied" }).waitFor();
    await page.evaluate(() => { window.fixture.rejectRemoval = false; });
    await remove.click();
    await remove.waitFor({ state: "detached" });
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    assert.deepEqual(await waitForCall(page, "ConfigureChargeHelper"), [false]);
    await page.locator('#charge-management .power-flow').waitFor();
    assert.deepEqual(await page.evaluate(() => window.fixture.calls.filter(c => c.name === "SavePreferences").map(c => c.args[0].chargeManagement)), [true, false, false]);
  },
  sensors: async page => {
    const detail = page.locator('[data-sensor-detail="sources"]');
    await detail.locator("summary").click();
    assert.ok(await detail.evaluate(el => el.open));
    await page.locator('[data-range="300"]').click();
    await page.locator('[data-range="300"][aria-pressed=true]').waitFor();
    assert.ok(await detail.evaluate(el => el.open));
  },
  processes: async page => {
    await page.locator('[data-select-process="102"]').first().waitFor();
    await page.locator("#search").fill("Atlas");
    await page.locator('[data-select-process="102"]').first().waitFor({ state: "hidden" });
    await page.locator('[data-select-process="101"]').first().click();
    let dialog;
    page.once("dialog", async event => {
      dialog = event;
      await event.dismiss();
    });
    await page.locator('button[data-action="quit-process"]').click();
    assert.equal(dialog.type(), "confirm");
    assert.match(dialog.message(), /Atlas.*101/);
  },
  connections: async page => {
    await page.locator("[data-connection-mode=ports]").click();
    const star = page.locator('[data-favorite-port="4321"]');
    await star.click();
    assert.deepEqual(await waitForCall(page, "SaveFavoritePorts"), [[4321]]);
    await page.locator('[data-favorite-port="4321"][aria-pressed=true]').first().waitFor();
  },
  devices: async page => {
    await page.locator(".device-summary").getByText("Studio WiFi", { exact: true }).waitFor();
    const disclosure = page.locator(".device-scan");
    await disclosure.locator("summary").click();
    assert.ok(await disclosure.evaluate(el => el.open));
    await disclosure.locator('[data-device-action="scan"]').click();
    await disclosure.getByText("Guest WiFi", { exact: true }).waitFor();
    await page.evaluate(() => window.fixture.holdDeviceRefresh());
    await page.locator('#page-actions [data-action="refresh"]').click();
    await waitForCall(page, "RefreshDevices");
    const before = await page.evaluate(() => window.fixture.calls.length);
    await page.evaluate(() => window.fixture.sampleCPU(20));
    await page.waitForFunction(offset => window.fixture.calls.slice(offset).some(c => c.name === "DisplayControls" && !c.args[0]), before);
    await page.evaluate(() => window.fixture.releaseDeviceRefresh());
    assert.equal(await page.locator("#display-lcd-brightness").inputValue(), "70");
  },
  apps: async page => {
    await page.locator('[data-action="installed-apps"]').click();
    await waitForCall(page, "InstalledApps");
    await page.locator("#page-body").getByText("Atlas", { exact: true }).first().waitFor();
    await page.locator('[data-action="installed-apps"][aria-pressed=true]').waitFor();
    await page.evaluate(() => window.fixture.holdAppReview());
    await page.locator('[data-review-app="/Applications/Atlas.app"]').click();
    await waitForCall(page, "ReviewApp");
    await page.locator('[data-app-file="/Applications/Atlas.app"]').check();
    await page.locator('#navigation [data-page="processes"]').click();
    await page.locator('[data-select-process="102"]').first().waitFor();
    const search = page.locator("#search");
    await search.fill("At");
    await page.evaluate(async () => {
      window.fixture.releaseAppReview();
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)));
    });
    assert.deepEqual(await search.evaluate(el => [document.activeElement === el, el.selectionStart, el.value]), [true, 2, "At"]);
    await page.locator('#navigation [data-page="apps"]').click();
    await page.locator('[data-app-file="/demo/fixture.example"]').waitFor();
    await page.locator('[data-action="remove-app-files"]').click();
    const dialog = page.locator(".uninstall-confirm[open]");
    await dialog.waitFor();
    assert.deepEqual(await dialog.locator("li").allTextContents(), ["/Applications/Atlas.app"]);
    await dialog.locator(".secondary-button").click();
    await dialog.waitFor({ state: "hidden" });
  },
  cleanup: async page => {
    await page.locator(".cleanup-start .primary-button").click();
    await page.getByText("sample.log", { exact: true }).waitFor();
    await page.locator(".cleanup-footer .primary-button").click();
    const dialog = page.locator(".cleanup-dialog[open]");
    await dialog.waitFor();
    await dialog.locator(".secondary-button").click();
    await dialog.waitFor({ state: "hidden" });
    await page.getByText("sample.log", { exact: true }).waitFor();
  },
  menubar: async page => {
    const visible = page.locator('.menu-strip[data-section="visible"] button');
    const hidden = page.locator('.menu-strip[data-section="hidden"] button');
    await visible.waitFor();
    await hidden.waitFor();
    await page.locator(".menu-search input").fill("Beacon");
    await visible.waitFor({ state: "hidden" });
    assert.match(await hidden.getAttribute("aria-label"), /Beacon/);
    await page.locator(".menu-search input").clear();
    await visible.waitFor();
    const drop = () => hidden.dragTo(visible, { targetPosition: { x: 6, y: 24 } });
    await page.evaluate(() => { window.fixture.rejectMenuMove = true; });
    // Release outside the layout without an intervening pointermove.
    await hidden.scrollIntoViewIfNeeded();
    const source = await hidden.boundingBox();
    const target = await visible.boundingBox();
    await page.mouse.move(source.x + 10, source.y + 20);
    await page.mouse.down();
    await page.mouse.move(target.x + 6, target.y + 24);
    await page.locator(".menu-drag-preview").waitFor();
    await page.locator(".menu-layout").dispatchEvent("pointerup", { pointerId: 1, clientX: 1, clientY: 1 });
    await page.mouse.up();
    await page.locator(".menu-drag-preview").waitFor({ state: "detached" });
    const moves = () => page.evaluate(() => window.fixture.calls.filter(c => c.name === "MoveMenuBarItem").length);
    assert.equal(await moves(), 0, "Releasing outside the layout must cancel the move");
    await drop();
    const alert = page.locator('.menu-manager [role="alert"]');
    await alert.filter({ hasText: "Fixture menu bar is full" }).waitFor();
    assert.deepEqual(await waitForCall(page, "MoveMenuBarItem"), [2, 102, "visible", 1, 101, false]);
    await hidden.waitFor();
    const waitForPoll = async () => {
      const count = await page.evaluate(() => window.fixture.calls.length);
      await page.waitForFunction(n => window.fixture.calls.slice(n).some(c => c.name === "MenuBarAction"), count);
      await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
    };
    await waitForPoll();
    assert.ok(await alert.isVisible(), "Polling dismissed the move error");
    await page.evaluate(() => { window.fixture.rejectMenuMove = false; });
    await drop();
    await hidden.waitFor({ state: "detached" });
    await page.locator('.menu-manager[aria-busy="false"]').waitFor();
    assert.deepEqual(await visible.evaluateAll(items => items.map(item => item.dataset.menuId)), ["2", "1"]);
    assert.equal(await moves(), 2);
    assert.equal(await alert.count(), 0);
    assert.equal(await page.locator(".menu-drag-preview").count(), 0);
    const toggle = page.locator('.menu-enable [role="switch"]');
    await page.evaluate(() => { window.fixture.rejectMenuSave = true; });
    await toggle.click();
    await alert.filter({ hasText: "Fixture menu settings rejected" }).waitFor();
    await waitForPoll();
    assert.ok(await alert.isVisible(), "Polling dismissed the save error");
    assert.equal(await toggle.getAttribute("aria-checked"), "true");
    await page.evaluate(() => { window.fixture.rejectMenuSave = false; });
    await toggle.click();
    await page.locator(".menu-controls:disabled").waitFor();
    assert.equal(await page.locator(".menu-layout .menu-help, .menu-selection").count(), 0);
    await toggle.click();
    await page.locator(".menu-controls:enabled").waitFor();
    assert.equal(await page.locator(".menu-item.selected").count(), 0);
    await page.locator("#menu-tab-appearance").click();
    await page.locator('.menu-appearance [role="radiogroup"]').first().locator("label").nth(1).click();
    const color = page.locator('.menu-appearance input[type="color"]');
    await color.waitFor();
    await page.locator('.menu-manager[aria-busy="false"]').waitFor();
    await page.evaluate(() => window.fixture.holdMenuRead());
    await color.fill("#123456");
    await page.waitForFunction(() => window.fixture.menuGate === null);
    await color.fill("#654321");
    await page.evaluate(() => window.fixture.releaseMenuRead());
    await page.locator('.menu-manager[aria-busy="false"]').waitFor();
    const savedColor = await page.evaluate(() => window.fixture.calls.findLast(c => c.name === "SaveMenuBarSettings").args[0].light.color);
    assert.equal(savedColor, "#654321");
    // Reopen with the first refresh held longer than the fixture's poll interval.
    await page.locator('#navigation [data-page="overview"]').click();
    await page.locator(".menu-manager").waitFor({ state: "detached" });
    await page.clock.install();
    await page.evaluate(() => window.fixture.holdMenuRead());
    await page.locator('#navigation [data-page="menubar"]').click();
    await page.waitForFunction(() => window.fixture.menuGate === null);
    const reads = () => page.evaluate(() => window.fixture.calls.filter(c => c.name === "MenuBarAction").length);
    const initial = await reads();
    await page.clock.fastForward(1200);
    assert.equal(await reads(), initial, "Polling overlapped the initial refresh");
    await page.evaluate(() => window.fixture.releaseMenuRead());
    await page.locator(".menu-layout").waitFor();
  },
  launcher: async page => {
    await page.locator('[data-launcher-theme="obsidian"]').click();
    const [choice] = await waitForCall(page, "SetLauncherAppearance");
    assert.equal(choice.theme, "obsidian");
    await page.locator('[data-launcher-theme="obsidian"][aria-checked=true]').waitFor();
  },
  clipboard: async page => {
    const item = page.locator('[data-clipboard-id="clip-1"]');
    await item.waitFor();
    await page.locator("#search").fill("absent");
    await item.waitFor({ state: "hidden" });
    await page.locator("#search").clear();
    await item.waitFor();
  },
  calculator: async page => {
    for (const key of ["0", "7", "+", "2"]) await page.locator(`[data-key="${key}"]`).click();
    const input = page.locator(".calculator-expression-input").first();
    assert.equal((await input.innerText()).replace(/\s/g, ""), "7+2");
    await page.keyboard.press("Backspace");
    assert.equal((await input.innerText()).replace(/\s/g, ""), "7+");
  },
  about: async page => {
    const body = page.locator("#page-body");
    await body.locator(".machine-icon").waitFor();
    assert.match(await body.innerText(), /Apple M4/);
    const lang = await page.locator("html").getAttribute("lang");
    const before = await page.locator("#page-title").innerText();
    await page.evaluate(locale => window.fixture.emit("mygo:locale", { locale, dir: "ltr" }), lang === "en" ? "zh" : "en");
    await page.waitForFunction(title => document.querySelector("#page-title").innerText !== title, before);
    await body.locator(".machine-icon").waitFor();
  },
  settings: async page => {
    await page.locator(".tray-preview").filter({ hasText: "120 GB" }).waitFor();
    await checkSettingsStartup(page);
    const screenshot = page.locator('[data-action="toggle-screenshot"]');
    await screenshot.press("Space");
    await page.locator('[data-action="request-screenshot-permission"]').click();
    await page.locator('[data-action="request-screenshot-permission"]').waitFor({ state: "hidden" });
    await page.evaluate(() => { window.fixture.rejectScreenshot = true; });
    await screenshot.press("Space");
    await page.getByRole("alert").filter({ hasText: "Fixture shortcut conflict" }).waitFor();
    assert.equal(await screenshot.getAttribute("aria-checked"), "true");
    await page.evaluate(() => { window.fixture.rejectScreenshot = false; });
    await screenshot.press("Space");
    await page.locator('[data-action="toggle-screenshot"][aria-checked=false]').waitFor();
    const toggle = page.locator('[data-action="toggle-alert-cpu"]');
    await page.evaluate(() => {
      window.fixture.rejectPreferences = true;
    });
    await toggle.press("Space");
    const error = page.getByRole("alert").filter({ hasText: "Fixture save rejected" });
    await error.waitFor();
    assert.equal(await toggle.getAttribute("aria-checked"), "false");
    await page.evaluate(() => {
      window.fixture.rejectPreferences = false;
    });
    await toggle.press("Space");
    await error.waitFor({ state: "hidden" });
    const [value] = await waitForCall(page, "SavePreferences");
    assert.equal(value.alerts.cpu, true);
    assert.equal(value.alerts.disk, false);
    await page.locator('[data-action="toggle-alert-cpu"][aria-checked=true]').waitFor();
    const charge = page.locator('.settings-page [data-action="open-charge-settings"]');
    const energy = page.locator('#charge-management [data-action="toggle-charge-management"]');
    const battery = page.locator('.settings-page [data-metric="battery"]');
    assert.equal(await page.locator('[data-action="toggle-charge-management"]').count(), 0);
    assert.match(await charge.innerText(), /未开启|Off/);
    const heat = page.locator('[data-action="toggle-alert-batteryHeat"]');
    await page.evaluate(() => { window.fixture.rejectPreferences = true; });
    await heat.click();
    await error.waitFor();
    assert.equal(await heat.getAttribute("aria-checked"), "false");
    await page.evaluate(() => { window.fixture.rejectPreferences = false; });
    for (const kind of ["power", "charged", "batteryHeat"]) {
      await page.locator(`[data-action="toggle-alert-${kind}"]`).press("Space");
      await page.locator(`[data-action="toggle-alert-${kind}"][aria-checked=true]`).waitFor();
    }
    await battery.click();
    await page.locator('.settings-page [data-metric="battery"][aria-checked=false]').waitFor();
    const writes = () => page.evaluate(() => window.fixture.calls.filter(c => ["SavePreferences", "ControlCharge"].includes(c.name)).length);
    const before = await writes();
    await charge.press("Enter");
    await page.locator("#charge-management:focus").waitFor();
    assert.equal(await writes(), before);
    assert.equal(await energy.getAttribute("aria-checked"), "false");
    assert.equal(await page.locator('[data-metric="battery"], [data-action^="toggle-alert-"]').count(), 0);
    await energy.click();
    await page.locator('[data-charge-input="slider"]').waitFor();
    await page.locator('#navigation [data-page="settings"]').click();
    await charge.filter({ hasText: "80%" }).waitFor();
    await page.locator("#alert-charged-label").filter({ hasText: /达到上限|at limit/ }).waitFor();
    await page.evaluate(() => window.fixture.setChargeLimit(89));
    await charge.filter({ hasText: "89%" }).waitFor();
    await charge.click();
    await page.locator("#charge-management:focus").waitFor();
    assert.equal(await writes(), before + 1);
    assert.equal(await energy.getAttribute("aria-checked"), "true");
    assert.equal(await page.locator('[data-charge-input="text"]').inputValue(), "89");
    await energy.click();
    await page.locator('[data-charge-input="slider"]').waitFor({ state: "detached" });
    await page.locator('#navigation [data-page="settings"]').click();
    assert.match(await charge.innerText(), /未开启|Off/);
    assert.match(await page.locator("#alert-charged-label").innerText(), /充满时提醒|when fully charged/);
    assert.equal(await battery.getAttribute("aria-checked"), "false");
    const [saved] = await waitForCall(page, "SavePreferences");
    assert.equal(saved.chargeManagement, false);
    assert.deepEqual(saved.menuBarItems, ["disk"]);
    assert.deepEqual(saved.alerts, { cpu: true, disk: false, power: true, charged: true, batteryHeat: true });
  },
};

export const panels = {
  "launcher-panel": {
    file: "launcher.html",
    width: 752,
    height: 720,
    async run(page) {
      const input = page.locator("#launcher-input");
      await waitForCall(page, "LauncherPanelState");
      assert.equal(await page.evaluate(() => window.fixture.calls.some(c => c.name === "LauncherQuery" || c.name === "LauncherSettings")), false);
      await page.evaluate(() => window.fixture.emit("launcherShown", false));
      await input.fill("at");
      const selected = page.locator("#launcher-results [aria-selected=true]");
      assert.match(await selected.innerText(), /Atlas/);
      await input.press("ArrowDown");
      assert.match(await selected.innerText(), /Beacon/);
      await page.evaluate(() => {
        window.fixture.launcherItems = [
          { id: "file:/Downloads/atlas.pdf", title: "atlas.pdf", path: "/Downloads/atlas.pdf", subtitle: "~/Downloads", kind: "file" },
          { id: "app:/Applications/Atlas.app", title: "Atlas", path: "/Applications/Atlas.app", subtitle: "Demo", kind: "app" },
          { id: "app:/Applications/Beacon.app", title: "Beacon", path: "/Applications/Beacon.app", subtitle: "Demo", kind: "app" },
        ];
        window.fixture.emit("launcherFilesChanged", true);
      });
      await page.locator('#launcher-results [data-kind="file"]').filter({ hasText: "atlas.pdf" }).waitFor({ timeout: 2000 });
      assert.match(await selected.innerText(), /Beacon/);
      await page.evaluate(() => window.fixture.emit("launcherFilesChanged", false));
      assert.equal(await page.locator('#launcher-results [data-kind="file"]').count(), 0);
      assert.match(await selected.innerText(), /Beacon/, "Revoking file access keeps the selected app");
      await page.evaluate(() => {
        window.fixture.launcherItems = undefined;
        window.fixture.emit("launcherFilesChanged", true);
      });
      await page.locator('#launcher-results [data-kind="file"]').waitFor({ state: "detached" });
      assert.match(await selected.innerText(), /Beacon/);
      const unchanged = await page.evaluate(async () => {
        const queries = () => window.fixture.calls.filter(c => c.name === "LauncherQuery").length;
        const before = queries();
        let mutations = 0;
        const observer = new MutationObserver(records => { mutations += records.length; });
        observer.observe(document.querySelector("#launcher"), { attributes: true, childList: true, subtree: true });
        for (let i = 0; i < 100; i++) window.fixture.emit("launcherFilesChanged", true);
        await new Promise(requestAnimationFrame);
        observer.disconnect();
        return { queries: queries() - before, mutations };
      });
      assert.deepEqual(unchanged, { queries: 1, mutations: 0 }, "Unchanged results should leave the panel untouched");
      await page.evaluate(() => window.fixture.holdLauncherQuery());
      await input.fill("a");
      await page.evaluate(() => {
        window.fixture.emit("launcherFilesChanged", true);
        window.fixture.releaseLauncherQuery();
      });
      await selected.filter({ hasText: "Atlas" }).waitFor();
      await input.press("ArrowDown");
      assert.match(await selected.innerText(), /Beacon/);
      const restored = await page.evaluate(() => {
        window.fixture.holdLauncherQuery();
        window.fixture.emit("launcherHidden", true);
        window.fixture.emit("launcherShown", false);
        const input = document.querySelector("#launcher-input");
        const selected = document.querySelector("#launcher-results [aria-selected=true]");
        return document.activeElement === input && input.selectionStart === 0 && input.selectionEnd === input.value.length
          && selected?.textContent.includes("Atlas");
      });
      assert.ok(restored, "Reopen should restore the field and first row before search finishes");
      await input.press("ArrowDown");
      await page.evaluate(() => window.fixture.emit("launcherFilesChanged", true));
      await input.press("Enter");
      assert.equal(await page.evaluate(() => window.fixture.calls.some(c => c.name === "LauncherOpen")), false);
      await page.evaluate(() => {
        for (let i = 0; i < 100; i++) window.fixture.emit("launcherFilesChanged", true);
        window.fixture.releaseLauncherQuery();
      });
      assert.deepEqual(await waitForCall(page, "LauncherOpen"), ["app:/Applications/Beacon.app", "open"]);
      await page.evaluate(() => {
        window.fixture.holdLauncherQuery();
        window.fixture.emit("launcherHidden", true);
        window.fixture.emit("launcherShown", false);
      });
      await input.press("Enter");
      await page.evaluate(() => {
        window.fixture.launcherItems = [{ id: "file:/a.txt", title: "a.txt", subtitle: "/", path: "/a.txt", kind: "file" }];
        window.fixture.releaseLauncherQuery();
      });
      await selected.filter({ hasText: "a.txt" }).waitFor();
      const opens = () => page.evaluate(() => window.fixture.calls.filter(c => c.name === "LauncherOpen").map(c => c.args[0]));
      assert.deepEqual(await opens(), ["app:/Applications/Beacon.app"], "Enter must not open a replacement result");
      await page.evaluate(() => { window.fixture.failLauncherOpen = true; });
      await input.press("Enter");
      await page.locator("#launcher-empty").waitFor();
      assert.equal(await input.inputValue(), "a");
      await page.evaluate(() => { window.fixture.failLauncherOpen = false; });
      await input.press("Enter");
      assert.deepEqual(await opens(), ["app:/Applications/Beacon.app", "file:/a.txt", "file:/a.txt"]);
      await page.evaluate(() => {
        window.fixture.holdLauncherQuery();
        window.fixture.emit("launcherFilesChanged", true);
      });
      await selected.click();
      assert.equal((await opens()).length, 3, "Click must wait for an in-flight result refresh");
      await page.evaluate(() => window.fixture.releaseLauncherQuery());
      await page.waitForFunction(() => window.fixture.calls.filter(c => c.name === "LauncherOpen").length === 4);
      assert.equal((await opens()).at(-1), "file:/a.txt");
      await page.evaluate(() => {
        window.fixture.holdLauncherQuery();
        window.fixture.emit("launcherFilesChanged", true);
      });
      await selected.click();
      await page.evaluate(() => {
        window.fixture.launcherItems = undefined;
        window.fixture.releaseLauncherQuery();
      });
      await selected.filter({ hasText: "Atlas" }).waitFor();
      assert.equal((await opens()).length, 4, "Click must not open a replacement row");
      // A temporary download can be renamed while macOS hides the panel to
      // open it. A failed handoff restores the panel without a shown event.
      await page.evaluate(() => {
        window.fixture.launcherItems = [{ id: "file:/a.part", title: "a.part", subtitle: "/", path: "/a.part", kind: "file" }];
        window.fixture.emit("launcherFilesChanged", true);
      });
      await selected.filter({ hasText: "a.part" }).waitFor();
      await page.evaluate(() => {
        window.fixture.failLauncherOpen = true;
        window.fixture.launcherItems = [{ id: "file:/a.pdf", title: "a.pdf", subtitle: "/", path: "/a.pdf", kind: "file" }];
      });
      await input.press("Enter");
      await selected.filter({ hasText: "a.pdf" }).waitFor();
      assert.equal(await page.locator("#launcher-empty").isVisible(), true, "Keep the failed open message");
      assert.equal((await opens()).at(-1), "file:/a.part", "Never open the renamed file automatically");
      await page.evaluate(() => {
        window.fixture.holdLauncherQuery();
        window.fixture.emit("launcherFilesChanged", true);
      });
      await page.evaluate(() => {
        window.fixture.emit("launcherHidden", true);
        window.fixture.emit("launcherFilesChanged", false);
        window.fixture.releaseLauncherQuery();
      });
      await page.waitForFunction(() => !window.fixture.launcherGate);
      const reopened = await page.evaluate(() => {
        window.fixture.launcherItems = [];
        window.fixture.holdLauncherQuery();
        window.fixture.emit("launcherShown", false);
        return document.querySelector("#launcher-results").textContent;
      });
      assert.equal(reopened, "", "An old file query cannot restore a revoked filename before the new query resolves");
      await page.evaluate(() => window.fixture.releaseLauncherQuery());
      await page.evaluate(() => {
        window.fixture.failLauncherOpen = false;
        window.fixture.launcherItems = undefined;
        window.fixture.emit("launcherHidden", true);
        window.fixture.emit("launcherShown", true);
      });
      await selected.filter({ hasText: "Fixture note" }).waitFor();
      await page.evaluate(() => window.fixture.emit("launcherFilesChanged", false));
      assert.match(await selected.innerText(), /Fixture note/, "File revocation leaves Clipboard alone");
      await page.evaluate(() => window.fixture.emit("launcherHidden", true));
      assert.equal(await page.locator("#launcher-results li").count(), 0);
      await page.evaluate(() => window.fixture.emit("launcherShown", false));
      assert.equal(await input.inputValue(), "");
      await input.fill("a");
      await input.press("Escape");
      assert.equal(await input.inputValue(), "");
      await input.press("Escape");
      await waitForCall(page, "LauncherHide");
    },
  },
  "battery-panel": {
    file: "battery.html",
    width: 404,
    height: 490,
    async run(page) {
      const [height] = await waitForCall(page, "PresentChargePanel");
      assert.ok(height > 0 && height <= 490, `Battery panel height ${height}`);
      const slider = page.locator('[data-charge-input="slider"]');
      assert.equal(await slider.count(), 0);
      await page.locator(".power-flow.flow-single").waitFor();
      await page.evaluate(() => window.fixture.setChargeManagement(true));
      assert.equal(await slider.inputValue(), "80");
      await page.locator(".power-flow.flow-single").waitFor();
      assert.equal(await page.locator(".power-flow .flow-link.active").count(), 1);
      await repairChargeHelper(page, true);
      assert.equal(await slider.inputValue(), "75");
      await checkBatteryMode(page);
      await checkChargeTransition(page);
      await page.evaluate(() => {
        window.fixture.rejectRepair = true;
        window.fixture.setChargeHelper("offline");
      });
      const repair = page.locator('[data-action="enable-charge-helper"]');
      await repair.waitFor();
      await page.locator('[data-charge-input="text"]').fill("66");
      await repair.click();
      await page.getByRole("alert").filter({ hasText: "Fixture helper unreachable" }).waitFor();
      const writes = () => page.evaluate(() => window.fixture.calls.filter(c => c.name === "ControlCharge").map(c => c.args));
      assert.deepEqual(await writes(), [["limit", 75, 80], ["limit", 89, 75]]);
      await page.locator('[data-charge="authorize"][data-limit="66"]').click();
      await page.locator('[data-charge="authorize"]').waitFor({ state: "detached" });
      assert.deepEqual(await writes(), [["limit", 75, 80], ["limit", 89, 75], ["authorize", 66, 89]]);
      assert.equal(await slider.inputValue(), "66");
      assert.ok(await repair.isVisible());
      await page.locator('[data-action="charge-options"]').click();
      await waitForCall(page, "OpenChargeSettings");
      await page.evaluate(() => window.fixture.setChargeManagement(false));
      await slider.waitFor({ state: "detached" });
      assert.equal(await page.locator("[data-charge], [data-action=charge-options]").count(), 0);
      await page.locator(".charge-activity").waitFor();
      await page.evaluate(() => {
        window.fixture.setChargeHelper("off");
        window.fixture.powerSource(false, false);
      });
      const mode = page.getByRole("switch");
      await mode.click();
      const approve = page.locator('[data-action="enable-power-helper"]');
      await approve.waitFor();
      assert.equal(await mode.getAttribute("aria-checked"), "false");
      await approve.click();
      await approve.waitFor({ state: "detached" });
      assert.equal(await mode.getAttribute("aria-checked"), "false");
      await mode.click();
      await page.locator('[role=switch][aria-checked=true]').waitFor();
      assert.equal(await slider.count(), 0);
      await page.evaluate(() => { window.fixture.rejectMode = true; });
      await mode.click();
      await page.locator('[data-action="open-power-settings"]').click();
      await page.getByRole("alert").filter({ hasText: "Fixture settings unavailable" }).waitFor();
      await page.evaluate(() => { window.fixture.connectOnWrite = true; });
      await mode.click();
      await mode.waitFor({ state: "detached" });
      await page.getByRole("alert").filter({ hasText: "Fixture power source changed" }).waitFor();
      await page.evaluate(() => window.fixture.powerSource(true));
      await page.getByRole("alert").filter({ hasText: "Fixture power source changed" }).waitFor();
      await page.evaluate(() => window.fixture.powerSource(false));
      await mode.waitFor();
      assert.equal(await page.getByRole("alert").count(), 0);
      assert.deepEqual(await writes(), [["limit", 75, 80], ["limit", 89, 75], ["authorize", 66, 89]]);
      await checkTopUpRecovery(page);
      await checkDelayedChargeApproval(page);
    },
  },
};

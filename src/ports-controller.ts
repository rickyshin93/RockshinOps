import { t } from "./i18n";
import type { PageController } from "./page-controller";
import { listeningPorts, portActionKey, type PortScope } from "./ports";
import { singleFlight } from "./single-flight";
import type { ViewState } from "./views";

export interface PortsPort {
  favoritePorts(): Promise<number[]>;
  saveFavoritePorts(ports: number[]): Promise<number[]>;
  copyPortAddress(address: string): Promise<void>;
  terminatePortProcess(pid: number, identity: string, port: number): Promise<void>;
  refreshAfterTerminate(): Promise<void>;
}

export interface PortsHost {
  state: ViewState;
  render(filters?: boolean): void;
  confirm(prompt: string): boolean;
  inspectProcess(pid: number, identity: string): Promise<void>;
}

export interface PortsController extends PageController {
  loadFavorites(): Promise<void>;
  toggleFavorite(port: number): Promise<void>;
  copyAddress(address: string): Promise<void>;
  closePort(key: string): Promise<void>;
}

export function createPortsController(port: PortsPort, host: PortsHost): PortsController {
  const { state } = host;

  const loadFavorites = singleFlight(async () => {
    if (state.portsSaving) return;
    state.portsLoaded = false;
    state.portsError = "";
    try {
      state.favoritePorts = await port.favoritePorts();
      state.portsLoaded = true;
    } catch (reason) {
      state.portsError = `${t("读取端口收藏失败：")}${String(reason)}`;
    }
    host.render();
  });

  async function toggleFavorite(targetPort: number): Promise<void> {
    if (state.portsSaving || !state.portsLoaded) return;
    state.portsSaving = true;
    state.portsError = "";
    host.render();
    const favorites = state.favoritePorts || [];
    const next = favorites.includes(targetPort)
      ? favorites.filter(value => value !== targetPort)
      : [...favorites, targetPort];
    try {
      state.favoritePorts = await port.saveFavoritePorts(next);
    } catch (reason) {
      state.portsError = `${t("保存端口收藏失败：")}${String(reason)}`;
    } finally {
      state.portsSaving = false;
      host.render();
    }
  }

  async function copyAddress(address: string): Promise<void> {
    try {
      await port.copyPortAddress(address);
      state.portMessage = { text: t("已复制 {{address}}", { address }), error: false };
    } catch (reason) {
      state.portMessage = { text: `${t("复制失败：")}${String(reason)}`, error: true };
    }
    host.render();
  }

  async function closePort(key: string): Promise<void> {
    if (state.portAction?.busy) return;
    const rows = listeningPorts(state.connections?.items || [], state.processes?.items || []);
    const row = rows.find(item => portActionKey(item) === key && item.pid > 1 && item.identity && item.process);
    if (!row) {
      state.portMessage = { text: t("进程信息不可用，无法结束。"), error: true };
      host.render();
      return;
    }
    const prompt = t("强制退出 {{name}}（PID {{pid}}）以关闭端口 {{port}}？未保存的数据可能丢失。", {
      name: row.process,
      pid: row.pid,
      port: row.port,
    });
    if (!host.confirm(prompt)) return;
    state.portAction = { key, busy: true };
    host.render();
    try {
      await port.terminatePortProcess(row.pid, row.identity, row.port);
      const receipt = t("已向 {{name}} 发送强制退出请求，等待端口 {{port}} 更新。", { name: row.process, port: row.port });
      state.portMessage = { text: receipt, error: false };
      try {
        await port.refreshAfterTerminate();
      } catch (reason) {
        state.portMessage = {
          text: `${receipt} ${t("刷新失败：")}${String(reason)}`,
          error: true,
        };
      }
    } catch (reason) {
      state.portMessage = { text: `${t("关闭端口失败：")}${String(reason)}`, error: true };
    } finally {
      state.portAction = undefined;
      host.render();
    }
  }

  return {
    id: "connections",
    loadFavorites,
    toggleFavorite,
    copyAddress,
    closePort,

    onClick(button) {
      if (button.dataset.connectionMode) {
        state.connectionMode = button.dataset.connectionMode as "all" | "ports";
        state.query = "";
        state.portMessage = undefined;
        host.render(true);
        return true;
      }
      if (button.dataset.favoritePort) { void toggleFavorite(Number(button.dataset.favoritePort)); return true; }
      if (button.dataset.copyPort) { void copyAddress(button.dataset.copyPort); return true; }
      if (button.dataset.portProcess && button.dataset.identity) {
        void host.inspectProcess(Number(button.dataset.portProcess), button.dataset.identity);
        return true;
      }
      if (button.dataset.closePort) { void closePort(button.dataset.closePort); return true; }
      if (button.dataset.portScope) { state.portScope = button.dataset.portScope as PortScope; host.render(); return true; }
      if (button.dataset.portQuery) {
        state.query = `:${button.dataset.portQuery}`;
        state.portScope = "all";
        host.render(true);
        return true;
      }
      if (button.dataset.action === "load-port-favorites") { void loadFavorites(); return true; }
      if (button.dataset.action === "clear-port-filters") {
        state.query = "";
        state.portScope = "all";
        host.render(true);
        return true;
      }
      return false;
    },
  };
}

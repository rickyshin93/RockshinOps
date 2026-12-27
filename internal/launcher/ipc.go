package launcher

// IPC exposes only the frontend RPC surface for mygo.BindAs("Launcher", ...).
type IPC struct {
	svc *Service
}

func (l *Service) IPC() *IPC {
	return &IPC{svc: l}
}

func (i *IPC) LauncherSettings() LauncherSettings {
	return i.svc.LauncherSettings()
}

func (i *IPC) LauncherPanelState() LauncherPanelState {
	return i.svc.LauncherPanelState()
}

func (i *IPC) SetLauncherWeChat(enabled bool) (LauncherSettings, error) {
	return i.svc.SetLauncherWeChat(enabled)
}

func (i *IPC) SetLauncher(enabled, files bool, shortcut string) (LauncherSettings, error) {
	return i.svc.SetLauncher(enabled, files, shortcut)
}

func (i *IPC) SetLauncherAppearance(appearance LauncherAppearance) (LauncherSettings, error) {
	return i.svc.SetLauncherAppearance(appearance)
}

func (i *IPC) LauncherClipboardQuery(query string) (LauncherSearch, error) {
	return i.svc.LauncherClipboardQuery(query)
}

func (i *IPC) LauncherQuery(query string) LauncherSearch {
	return i.svc.LauncherQuery(query)
}

func (i *IPC) LauncherOpen(id, action string) error {
	return i.svc.LauncherOpen(id, action)
}

func (i *IPC) LauncherResize(height int) {
	i.svc.LauncherResize(height)
}

func (i *IPC) LauncherHide() {
	i.svc.LauncherHide()
}

func (i *IPC) OpenShortcutSettings() error {
	return i.svc.OpenShortcutSettings()
}

package prefs

// Service is the MyGo IPC adapter for application preferences and startup settings.
type Service struct {
	store *Store
}

func (s *Service) Preferences() Preferences { return s.store.Current() }

func (s *Service) SavePreferences(p Preferences) (Preferences, error) { return s.store.Save(p) }

func (s *Service) MenuBarPreview(items []string, battery BatteryIconPreferences) MenuBarPreview {
	return s.store.MenuBarPreview(items, battery)
}

func (s *Service) StartupSettings() StartupSettings { return s.store.StartupSettings() }

func (s *Service) SetOpenAtLogin(enabled bool) StartupSettings {
	return s.store.SetOpenAtLogin(enabled)
}

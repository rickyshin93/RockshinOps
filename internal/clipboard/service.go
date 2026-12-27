package clipboard

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
)

type Item struct {
	ID                 string `json:"id"`
	Kind               string `json:"kind"`
	Title              string `json:"title"`
	Subtitle           string `json:"subtitle"`
	Path               string `json:"path"`
	ClipboardImageText bool   `json:"clipboardImageText,omitempty"`
	ClipboardImage     bool   `json:"clipboardImage,omitempty"`
	ClipboardPinned    bool   `json:"clipboardPinned,omitempty"`
}

type History struct {
	Items                []Item       `json:"items"`
	PasteTarget          *PasteTarget `json:"pasteTarget,omitempty"`
	ClipboardStatus      string       `json:"clipboardStatus,omitempty"`
	ClipboardWarning     string       `json:"clipboardWarning,omitempty"`
	ClipboardCount       int          `json:"clipboardCount,omitempty"`
	ClipboardPinnedCount int          `json:"clipboardPinnedCount,omitempty"`
	ClipboardSnippets    []Item       `json:"clipboardSnippets,omitempty"`
	ClipboardBytes       int64        `json:"clipboardBytes,omitempty"`
	ClipboardLimit       int64        `json:"clipboardLimit,omitempty"`
}

type Hooks struct {
	MenuTrackingActive func() bool
	PanelVersion       func() uint64
	IsLauncherPanel    func(*mygo.Window) bool
}

// Service owns clipboard history capture, storage, preview serving, and
// version-guarded pasting into the previous foreground application.
type Service struct {
	history *clipboardHistory
	hooks   Hooks
}

func NewService(dir string, cfg Config, hooks Hooks) *Service {
	svc := &Service{hooks: hooks}
	if runtime.GOOS == "darwin" && dir != "" {
		svc.history = &clipboardHistory{
			store:              clipboardStore{dir: dir, config: cfg},
			menuTrackingActive: hooks.MenuTrackingActive,
		}
	}
	return svc
}

func (s *Service) Active() bool {
	return s != nil && s.history != nil
}

func (s *Service) Handler() http.Handler {
	if !s.Active() {
		return nil
	}
	return s.history.store
}

func (s *Service) ObservePasteTargets() {
	observePasteTargets()
}

func (s *Service) SetRecording(enabled bool) {
	if !s.Active() {
		return
	}
	s.history.setRecording(enabled)
}

func (s *Service) Query(query string, limit int, includeSnippets bool) (History, error) {
	result := History{Items: []Item{}, ClipboardStatus: "on"}
	if !s.Active() {
		return result, errors.ErrUnsupported
	}
	if strings.TrimSpace(query) == "" {
		s.history.syncNow()
	}
	mygo.RunOnMain(func() {
		if s.history.accessRequired {
			result.ClipboardStatus = "permission"
		}
		result.ClipboardWarning = s.history.warning
		result.PasteTarget = currentPasteTarget()
	})
	result.ClipboardLimit = s.history.store.config.MaxHistoryBytes
	err := s.history.store.search(query, limit, includeSnippets, &result)
	return result, err
}

func (s *Service) ClipboardHistory(query string) (History, error) {
	return s.Query(query, 0, true)
}

func (s *Service) ClearClipboardHistory() error {
	if !s.Active() {
		return errors.ErrUnsupported
	}
	mygo.RunOnMain(func() {
		if s.history.stop != nil {
			s.history.change = clipboardChangeCount()
		}
		s.history.warning = ""
	})
	err := s.history.store.clear()
	notifyClipboardHistoryChanged()
	return err
}

func (s *Service) CopyClipboardHistory(id string) error {
	if !s.Active() {
		return errors.ErrUnsupported
	}
	entry, err := s.history.store.copyEntry(id)
	if err != nil {
		return err
	}
	mygo.RunOnMain(func() { err = writeClipboardContent(entry) })
	return err
}

func (s *Service) SetClipboardPinned(id string, pinned bool) error {
	if !s.Active() {
		return errors.ErrUnsupported
	}
	if err := s.history.store.setPinned(id, pinned); err != nil {
		return err
	}
	notifyClipboardHistoryChanged()
	return nil
}

func (s *Service) SaveClipboardSnippet(id, name string) error {
	if !s.Active() {
		return errors.ErrUnsupported
	}
	if err := s.history.store.saveSnippet(id, name); err != nil {
		return err
	}
	notifyClipboardHistoryChanged()
	return nil
}

// IPC exposes only the frontend RPC surface for mygo.BindAs("Clipboard", ...).
type IPC struct {
	svc *Service
}

func (s *Service) IPC() *IPC {
	return &IPC{svc: s}
}

func (i *IPC) ClipboardHistory(query string) (History, error) {
	return i.svc.ClipboardHistory(query)
}

func (i *IPC) ClearClipboardHistory() error {
	return i.svc.ClearClipboardHistory()
}

func (i *IPC) CopyClipboardHistory(id string) error {
	return i.svc.CopyClipboardHistory(id)
}

func (i *IPC) SetClipboardPinned(id string, pinned bool) error {
	return i.svc.SetClipboardPinned(id, pinned)
}

func (i *IPC) SaveClipboardSnippet(id, name string) error {
	return i.svc.SaveClipboardSnippet(id, name)
}

func (i *IPC) PasteClipboardHistory(ctx context.Context, id string, plain bool, version int) error {
	return i.svc.PasteClipboardHistory(ctx, id, plain, version)
}

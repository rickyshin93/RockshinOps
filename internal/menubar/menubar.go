// Package menubar manages macOS status items independently of metric sampling.
package menubar

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"

	"rockshinops/internal/localjson"
)

var (
	hooksMu          sync.RWMutex
	actionHandler    func(string)
	imageBroadcastMu sync.Mutex
	imageHandler     func(ImageUpdate)
)

// SetActionHandler installs the app actions before native menu-bar management starts.
func SetActionHandler(handler func(string)) {
	hooksMu.Lock()
	actionHandler = handler
	hooksMu.Unlock()
}

// SetImageHandler installs the frontend image broadcast callback.
// The callback only enqueues a frontend event; it must not call native UI work.
// Serializing installation/removal with emitImage via imageBroadcastMu guarantees that
// once SetImageHandler(nil) returns during Stop(), zero broadcasts remain in flight.
func SetImageHandler(handler func(ImageUpdate)) {
	imageBroadcastMu.Lock()
	imageHandler = handler
	imageBroadcastMu.Unlock()
}

func emitAction(command string) {
	hooksMu.RLock()
	fn := actionHandler
	hooksMu.RUnlock()
	if fn != nil {
		fn(command)
	}
}

func emitImage(update ImageUpdate) {
	imageBroadcastMu.Lock()
	fn := imageHandler
	if fn != nil {
		fn(update)
	}
	imageBroadcastMu.Unlock()
}

type Rect struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

func (r Rect) Empty() bool   { return r.Width <= 0 || r.Height <= 0 }
func (r Rect) MinX() float64 { return r.X }
func (r Rect) MaxX() float64 { return r.X + r.Width }
func (r Rect) MidX() float64 { return r.X + r.Width/2 }
func (r Rect) MinY() float64 { return r.Y }
func (r Rect) MaxY() float64 { return r.Y + r.Height }
func (r Rect) MidY() float64 { return r.Y + r.Height/2 }

func (r Rect) ContainsPoint(p Point) bool {
	return !r.Empty() && p.X >= r.X && p.X <= r.X+r.Width && p.Y >= r.Y && p.Y <= r.Y+r.Height
}

func (r Rect) Intersects(other Rect) bool {
	if r.Empty() || other.Empty() {
		return false
	}
	return r.X < other.X+other.Width && other.X < r.X+r.Width &&
		r.Y < other.Y+other.Height && other.Y < r.Y+r.Height
}

func (r Rect) Equal(other Rect) bool {
	return r.X == other.X && r.Y == other.Y && r.Width == other.Width && r.Height == other.Height
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type ItemIdentity struct {
	ID  uint32
	PID int
}

type MoveRequest struct {
	ID        uint32 `json:"id"`
	PID       int    `json:"pid"`
	Section   string `json:"section"`
	Before    uint32 `json:"before"`
	BeforePID int    `json:"beforePID"`
	AtEnd     bool   `json:"atEnd"`
	Temporary bool   `json:"temporary,omitempty"`
}

type ImageUpdate struct {
	ID      uint32 `json:"id"`
	PID     int    `json:"pid"`
	Image   string `json:"image"`
	Version uint64 `json:"version,omitempty"`
}

type Appearance struct {
	Tint   string `json:"tint"`
	Color  string `json:"color"`
	Shadow bool   `json:"shadow"`
	Border bool   `json:"border"`
	Shape  string `json:"shape"`
}

type Settings struct {
	Enabled                bool       `json:"enabled"`
	AlwaysHidden           bool       `json:"alwaysHidden"`
	UsePanel               bool       `json:"usePanel"`
	ShowOnHover            bool       `json:"showOnHover"`
	HoverDelay             float64    `json:"hoverDelay"`
	RehideDelay            float64    `json:"rehideDelay"`
	RevealCheckInterval    float64    `json:"revealCheckInterval"`
	TemporaryRevealSeconds float64    `json:"temporaryRevealSeconds"`
	CaptureTimeoutSeconds  float64    `json:"captureTimeoutSeconds"`
	ShowAllOnDrag          bool       `json:"showAllOnDrag"`
	HideAppMenus           bool       `json:"hideAppMenus"`
	SecondaryMenu          bool       `json:"secondaryMenu"`
	Divider                string     `json:"divider"`
	Dynamic                bool       `json:"dynamic"`
	Light                  Appearance `json:"light"`
	Dark                   Appearance `json:"dark"`
	ToggleHotkey           string     `json:"toggleHotkey"`
	SearchHotkey           string     `json:"searchHotkey"`
	PanelHotkey            string     `json:"panelHotkey"`
	MenusHotkey            string     `json:"menusHotkey"`
}

type Item struct {
	ID      uint32  `json:"id"`
	PID     int     `json:"pid"`
	Name    string  `json:"name"`
	Owner   string  `json:"owner"`
	Section string  `json:"section"`
	Image   string  `json:"image"`
	X       float64 `json:"x"`
	Width   float64 `json:"width"`
	Movable bool    `json:"movable"`
	Own     bool    `json:"own,omitempty"`
	Toggle  bool    `json:"toggle,omitempty"`
	Live    bool    `json:"live,omitempty"`
}

type State struct {
	Capturing       bool   `json:"capturing"`
	Supported       bool   `json:"supported"`
	Accessibility   bool   `json:"accessibility"`
	ScreenRecording bool   `json:"screenRecording"`
	Expanded        bool   `json:"expanded"`
	PanelVisible    bool   `json:"panelVisible"`
	IceRunning      bool   `json:"iceRunning"`
	BarDark         bool   `json:"barDark"`
	AgentLayout     bool   `json:"agentLayout"`
	ImageVersion    uint64 `json:"imageVersion,omitempty"`
	Items           []Item `json:"items"`
	Error           string `json:"error"`
}

func (s Settings) Validate() error {
	if math.IsNaN(s.CaptureTimeoutSeconds) || math.IsInf(s.CaptureTimeoutSeconds, 0) || s.CaptureTimeoutSeconds <= 0 {
		return fmt.Errorf("menu bar capture timeout must be positive and finite")
	}
	if math.IsNaN(s.TemporaryRevealSeconds) || math.IsInf(s.TemporaryRevealSeconds, 0) || s.TemporaryRevealSeconds < 5 || s.TemporaryRevealSeconds > 60 {
		return fmt.Errorf("temporary menu bar reveal duration must be 5–60 seconds")
	}
	if math.IsNaN(s.RevealCheckInterval) || math.IsInf(s.RevealCheckInterval, 0) || s.RevealCheckInterval <= 0 || s.RevealCheckInterval > 5 {
		return fmt.Errorf("menu bar reveal check interval must be greater than 0 and at most 5 seconds")
	}
	if math.IsNaN(s.HoverDelay) || math.IsInf(s.HoverDelay, 0) || s.HoverDelay < 0 || s.HoverDelay > 5 || math.IsNaN(s.RehideDelay) || math.IsInf(s.RehideDelay, 0) || s.RehideDelay < 0 || s.RehideDelay > 300 {
		return fmt.Errorf("menu bar delays must be 0–5 and 0–300 seconds")
	}
	if s.Divider != "none" && s.Divider != "line" && s.Divider != "dot" {
		return fmt.Errorf("invalid divider style")
	}
	for _, a := range []Appearance{s.Light, s.Dark} {
		if a.Tint != "none" && a.Tint != "solid" && a.Tint != "gradient" {
			return fmt.Errorf("invalid menu bar tint")
		}
		if a.Shape != "none" && a.Shape != "rounded" && a.Shape != "split" {
			return fmt.Errorf("invalid menu bar shape")
		}
		if len(a.Color) != 7 || a.Color[0] != '#' || strings.IndexFunc(a.Color[1:], func(r rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", r) }) >= 0 {
			return fmt.Errorf("invalid menu bar color")
		}
	}
	keys := map[string]bool{}
	for _, k := range []string{s.ToggleHotkey, s.SearchHotkey, s.PanelHotkey, s.MenusHotkey} {
		if k != "" {
			if keys[k] {
				return fmt.Errorf("duplicate menu bar shortcut: %s", k)
			}
			keys[k] = true
		}
	}
	return nil
}

func Load(path string, defaults Settings) (Settings, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return defaults, defaults.Validate()
	}
	if err != nil {
		return Settings{}, err
	}
	if err = json.Unmarshal(data, &defaults); err != nil {
		return Settings{}, err
	}
	return defaults, defaults.Validate()
}

func stageSave(path string, s Settings) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return "", err
	}
	return localjson.Stage(path, append(data, '\n'))
}

func Save(path string, s Settings) error {
	tmpPath, err := stageSave(path, s)
	if err != nil {
		return err
	}
	return localjson.Commit(tmpPath, path)
}

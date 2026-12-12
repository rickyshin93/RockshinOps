package displays

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

type ExternalDisplay struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Brightness      *int   `json:"brightness"`
	Volume          *int   `json:"volume"`
	AudioOutput     string `json:"audioOutput"`
	BrightnessError string `json:"brightnessError"`
	VolumeError     string `json:"volumeError"`
	number          uint32
}

type DisplayControls struct {
	generation uint64
	Items      []ExternalDisplay `json:"items"`
	Access     bool              `json:"access"`
	Listening  bool              `json:"listening"`
	Error      string            `json:"error"`
}

type target struct {
	ID          string
	Name        string
	Number      uint32
	Port        uint64
	AudioOutput string
}

type driver interface {
	list() ([]target, error)
	transfer(target, []byte, []byte) error
	showLevel(byte, int)
}

type keyPress struct {
	generation uint64
	id         string
	code       byte
	steps      int
}

type Controller struct {
	driver   driver
	step     int
	interval time.Duration
	mu       sync.Mutex // Serializes hardware transfers, never taken by the event tap.
	lastRead time.Time
	state    DisplayControls
	unmute   map[string]int

	routes     atomic.Pointer[DisplayControls]
	generation atomic.Uint64
	enabled    atomic.Bool
	keys       chan keyPress
	changed    chan struct{}
	stop       chan struct{}
}

func New(step int, interval time.Duration) *Controller {
	c := &Controller{driver: native{}, step: step, interval: interval, unmute: make(map[string]int),
		keys: make(chan keyPress, 32), changed: make(chan struct{}, 1), stop: make(chan struct{})}
	go c.run()
	return c
}

func (c *Controller) Enable(on bool) {
	c.enabled.Store(on)
	listen(c, on)
	c.Invalidate()
}

func (c *Controller) Stop() {
	c.Enable(false)
	close(c.stop)
}

// Invalidate retires queued keystrokes even if a refresh finishes after a route change.
func (c *Controller) Invalidate() {
	c.generation.Add(1)
	if !c.enabled.Load() {
		return
	}
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

// The tap only handles already-probed controls. An unsupported key goes to macOS.
func (c *Controller) key(number uint32, code byte, direction int) bool {
	state := c.routes.Load()
	if state == nil || state.generation != c.generation.Load() || !c.enabled.Load() {
		return false
	}
	for _, d := range state.Items {
		if (code == brightness && d.number == number && d.Brightness != nil) ||
			(code == volume && d.AudioOutput != "" && d.Volume != nil) {
			select {
			case c.keys <- keyPress{state.generation, d.ID, code, direction}:
				return true
			default:
				return false
			}
		}
	}
	return false
}

func (c *Controller) run() {
loop:
	for {
		select {
		case <-c.stop:
			return
		case <-c.changed:
			if c.enabled.Load() {
				c.Snapshot(false)
			}
		case k := <-c.keys:
			// Combine repeats, preserving the order of different controls and mute toggles.
			for {
				select {
				case next := <-c.keys:
					if k.generation == next.generation && k.id == next.id && k.code == next.code && k.steps*next.steps > 0 {
						k.steps += next.steps
					} else {
						c.adjust(k)
						k = next
					}
				default:
					c.adjust(k)
					continue loop
				}
			}
		}
	}
}

func (c *Controller) adjust(k keyPress) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.enabled.Load() || k.generation != c.generation.Load() {
		return
	}
	value, err := c.write(k, -1)
	if err != nil {
		value = -1
	}
	if c.enabled.Load() && k.generation == c.generation.Load() {
		c.driver.showLevel(k.code, value)
	}
}

func (c *Controller) read(t target, code byte) (level, error) {
	if t.Port == 0 {
		return level{}, errUnavailable
	}
	packet := getVCP(code)
	var reply [11]byte
	if err := c.driver.transfer(t, packet, reply[:]); err != nil {
		return level{}, err
	}
	// Some DDC links repeat the three-byte Get VCP header, truncating the
	// value and checksum. Only those replies need a longer read.
	const repeated = vcpReplyHeader + vcpReplyHeader
	if string(reply[:len(repeated)]) != repeated {
		return parseVCP(code, reply[:])
	}
	var extended [len(vcpReplyHeader) + len(reply)]byte
	if err := c.driver.transfer(t, packet, extended[:]); err != nil {
		return level{}, err
	}
	if string(extended[:len(vcpReplyHeader)]) != vcpReplyHeader {
		return level{}, errUnavailable
	}
	return parseVCP(code, extended[len(vcpReplyHeader):])
}

func (d *ExternalDisplay) set(code byte, l level, err error) {
	status := ""
	if err != nil {
		status = err.Error()
	}
	if code == brightness {
		d.Brightness, d.BrightnessError = l.percent(), status
	} else {
		d.Volume, d.VolumeError = l.percent(), status
	}
}

func (c *Controller) publish() DisplayControls {
	s := c.state
	c.routes.Store(&s)
	return s
}

func (c *Controller) Snapshot(force bool) DisplayControls {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.state.Access, c.state.Listening = keyStatus(c)
	generation := c.generation.Load()
	if !force && c.state.generation == generation && time.Since(c.lastRead) < c.interval {
		return c.state
	}
	c.state.generation = generation
	list, err := c.driver.list()
	c.state.Items = make([]ExternalDisplay, 0, len(list))
	c.state.Error = ""
	if err != nil {
		c.state.Error = err.Error()
	}
	for _, t := range list {
		d := ExternalDisplay{ID: t.ID, Name: t.Name, number: t.Number, AudioOutput: t.AudioOutput}
		for _, code := range []byte{brightness, volume} {
			l, err := c.read(t, code)
			d.set(code, l, err)
		}
		c.state.Items = append(c.state.Items, d)
	}
	for id := range c.unmute {
		if !slices.ContainsFunc(list, func(t target) bool { return id == t.ID }) {
			delete(c.unmute, id)
		}
	}
	c.lastRead = time.Now()
	return c.publish()
}

func (c *Controller) Set(id, control string, percent int) (DisplayControls, error) {
	code := map[string]byte{"brightness": brightness, "volume": volume}[control]
	if code == 0 || percent < 0 || percent > 100 || id == "" {
		return DisplayControls{}, errors.New("invalid display control")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.write(keyPress{id: id, code: code}, percent)
	return c.state, err
}

// A slider specifies an absolute percentage. Media keys use a fresh native value,
// so the monitor's own buttons can be used between keystrokes.
func (c *Controller) write(k keyPress, percent int) (int, error) {
	index := slices.IndexFunc(c.state.Items, func(d ExternalDisplay) bool { return d.ID == k.id })
	if index < 0 {
		return 0, errChanged
	}
	c.state.Items = slices.Clone(c.state.Items)
	d := &c.state.Items[index]
	list, err := c.driver.list()
	i := slices.IndexFunc(list, func(t target) bool { return t.ID == k.id })
	if err != nil || i < 0 || (percent < 0 && k.code == volume && (d.AudioOutput == "" || list[i].AudioOutput != d.AudioOutput)) {
		c.Invalidate()
		return 0, errChanged
	}
	t := list[i]
	l, err := c.read(t, k.code)
	if err == nil {
		value := (percent*l.max + 50) / 100
		if percent < 0 {
			step := max(1, (c.step*l.max+50)/100)
			value = min(l.max, max(0, l.current+k.steps*step))
			if k.steps == 0 {
				value = 0
				if l.current > 0 {
					c.unmute[k.id] = l.current
				} else if previous, ok := c.unmute[k.id]; ok {
					value = min(l.max, previous)
				} else {
					value = step
				}
			}
		}
		if percent < 0 && (!c.enabled.Load() || k.generation != c.generation.Load()) {
			return 0, errChanged
		}
		if value != l.current {
			err = c.driver.transfer(t, setVCP(k.code, value), nil)
			if err == nil {
				l, err = c.read(t, k.code)
				if err == nil && l.current != value {
					err = errWrite
				}
			}
		}
	}
	if err != nil {
		l = level{}
	}
	if k.code == volume && (err != nil || percent >= 0 || l.current != 0) {
		delete(c.unmute, k.id)
	}
	d.set(k.code, l, err)
	c.publish()
	if err != nil {
		return 0, err
	}
	return *l.percent(), nil
}

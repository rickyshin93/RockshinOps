package displays

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestVCPPackets(t *testing.T) {
	if !bytes.Equal(getVCP(brightness), []byte{0x51, 0x82, 1, 0x10, 0xac}) ||
		!bytes.Equal(setVCP(volume, 0x123), []byte{0x51, 0x84, 3, 0x62, 1, 0x23, 0xf8}) {
		t.Fatalf("unexpected VCP requests %x %x", getVCP(brightness), setVCP(volume, 0x123))
	}
	good := []byte{0x6e, 0x88, 2, 0, 0x10, 0, 1, 0, 0, 128, 0}
	good[10] = checksum(0x50, good)
	l, err := parseVCP(brightness, good)
	if err != nil || *l.percent() != 50 {
		t.Fatalf("%+v %v", l, err)
	}
	for i := range good {
		bad := bytes.Clone(good)
		bad[i] ^= 1
		if _, err := parseVCP(brightness, bad); err == nil {
			t.Fatalf("corruption at %d accepted", i)
		}
	}
	for _, bad := range [][]byte{good[:10], reply(volume, 50, 100), reply(brightness, 0, 0), reply(brightness, 101, 100)} {
		if _, err := parseVCP(brightness, bad); err == nil {
			t.Fatalf("accepted %x", bad)
		}
	}
}

func reply(code byte, current, maximum int) []byte {
	data := []byte{0x6e, 0x88, 2, 0, code, 0, byte(maximum >> 8), byte(maximum), byte(current >> 8), byte(current), 0}
	if maximum < 0 {
		data[3] = 1
	}
	data[10] = checksum(0x50, data)
	return data
}

type fakeDDC struct {
	targets   []target
	levels    map[byte]level
	writes    int
	ignore    bool
	shown     chan int
	captured  []byte
	readSizes []int
}

func (f *fakeDDC) showLevel(_ byte, value int) { f.shown <- value }
func (f *fakeDDC) list() ([]target, error)     { return f.targets, nil }
func (f *fakeDDC) transfer(t target, packet, response []byte) error {
	if t.Port == 0 || checksum(0x6e, packet) != 0 {
		return errUnavailable
	}
	code := packet[3]
	l := f.levels[code]
	if response != nil {
		if f.captured != nil {
			f.readSizes = append(f.readSizes, len(response))
			copy(response, f.captured)
			return nil
		}
		copy(response, reply(code, l.current, l.max))
	} else {
		f.writes++
		if !f.ignore {
			f.levels[code] = level{int(packet[4])*256 + int(packet[5]), l.max}
		}
	}
	return nil
}

func TestReadVCPRepeatedHeader(t *testing.T) {
	// Captures from two DELL U2412M displays on Apple Silicon.
	left := []byte{0x6e, 0x88, 2, 0x6e, 0x88, 2, 0, 0x10, 0, 0, 100, 0, 75, 0x8b}
	right := []byte{0x6e, 0x88, 2, 0x6e, 0x88, 2, 0, 0x10, 0, 0, 100, 0, 85, 0x95}
	corrupt := bytes.Clone(left)
	corrupt[13] ^= 1
	for _, tc := range []struct {
		name  string
		data  []byte
		sizes []int
		want  level
		err   error
	}{
		{"standard", left[3:], []int{11}, level{75, 100}, nil},
		{"left", left, []int{11, 14}, level{75, 100}, nil},
		{"right", right, []int{11, 14}, level{85, 100}, nil},
		{"unsupported", append(bytes.Clone(left[:3]), reply(brightness, 0, -1)...), []int{11, 14}, level{}, errUnsupported},
		{"truncated", left[:11], []int{11, 14}, level{}, errUnavailable},
		{"checksum", corrupt, []int{11, 14}, level{}, errUnavailable},
		{"unexpected prefix", append([]byte{1, 2, 3}, left[3:]...), []int{11}, level{}, errUnavailable},
		{"wrong control", append(bytes.Clone(left[:3]), reply(volume, 75, 100)...), []int{11, 14}, level{}, errUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeDDC{captured: tc.data}
			c := &Controller{driver: f}
			got, err := c.read(target{Port: 1}, brightness)
			if got != tc.want || err != tc.err || !slices.Equal(f.readSizes, tc.sizes) || f.writes != 0 {
				t.Fatalf("level=%v err=%v reads=%v writes=%d", got, err, f.readSizes, f.writes)
			}
		})
	}
}

func fixture() (*Controller, *fakeDDC) {
	f := &fakeDDC{targets: []target{{ID: "first", Name: "LCD", Number: 42, Port: 101, AudioOutput: "lcd"}},
		levels: map[byte]level{brightness: {30, 60}, volume: {8, 16}}}
	c := &Controller{driver: f, step: 5, interval: time.Hour, keys: make(chan keyPress, 8), changed: make(chan struct{}, 1), unmute: make(map[string]int)}
	c.Snapshot(true)
	return c, f
}

func TestKeyRoutingAndInvalidation(t *testing.T) {
	c, f := fixture()
	if c.key(42, brightness, 1) {
		t.Fatal("disabled keys consumed")
	}
	c.enabled.Store(true)
	if c.key(11, brightness, 1) || !c.key(42, brightness, -1) || !c.key(11, volume, 1) {
		t.Fatal("key routed to wrong display")
	}
	if k := <-c.keys; k != (keyPress{0, "first", brightness, -1}) {
		t.Fatal(k)
	}
	k := <-c.keys
	f.targets[0].AudioOutput = ""
	if _, err := c.write(k, -1); !errors.Is(err, errChanged) || f.writes != 0 {
		t.Fatal("default output changed")
	}
	if c.key(42, brightness, 1) {
		t.Fatal("stale route")
	}
	c.Snapshot(true)
	if c.key(42, volume, 1) {
		t.Fatal("headphone volume intercepted")
	}
	f.levels[brightness] = level{0, -1}
	s := c.Snapshot(true)
	if s.Items[0].Brightness != nil || s.Items[0].BrightnessError != "unsupported" || c.key(42, brightness, 1) {
		t.Fatal("unsupported brightness intercepted")
	}
	f.targets[0].ID = "replacement"
	if _, err := c.Set("first", "volume", 80); !errors.Is(err, errChanged) || f.writes != 0 {
		t.Fatal("stale slider wrote to replacement")
	}
}

func TestLevelsScaleClampAndReadBack(t *testing.T) {
	c, f := fixture()
	for _, input := range []int{-1, 101} {
		if _, err := c.Set("first", "brightness", input); err == nil {
			t.Fatal("invalid percentage")
		}
	}
	if _, err := c.Set("first", "contrast", 10); err == nil || f.writes != 0 {
		t.Fatal("invalid control")
	}
	s, err := c.Set("first", "brightness", 75)
	if err != nil || *s.Items[0].Brightness != 75 || f.levels[brightness].current != 45 {
		t.Fatalf("%+v %v", s, err)
	}
	c.enabled.Store(true)
	f.levels[brightness] = level{48, 60}
	for _, step := range []struct {
		code        byte
		steps, want int
	}{
		{brightness, 2, 90}, {brightness, 8, 100}, {brightness, -30, 0},
		{volume, 0, 0}, {volume, 0, 50}, {volume, 1, 56},
	} {
		got, err := c.write(keyPress{0, "first", step.code, step.steps}, -1)
		if err != nil || got != step.want {
			t.Fatalf("%v: %d %v", step, got, err)
		}
	}
	if *s.Items[0].Brightness != 75 {
		t.Fatal("previous snapshot mutated")
	}
	f.ignore = true
	if _, err := c.Set("first", "brightness", 70); !errors.Is(err, errWrite) || c.key(42, brightness, 1) {
		t.Fatal("readback mismatch not surfaced")
	}
	if !c.key(42, volume, 1) {
		t.Fatal("brightness failure disabled volume")
	}
}

func TestSnapshotMissingIsNotZero(t *testing.T) {
	c, f := fixture()
	f.targets = append(f.targets, target{ID: "no-path", Number: 51})
	f.levels[volume] = level{0, 100}
	s := c.Snapshot(true)
	if *s.Items[0].Volume != 0 || s.Items[1].Volume != nil || s.Items[1].VolumeError != "unavailable" {
		t.Fatal(s)
	}
	f.targets = nil
	if len(c.Snapshot(true).Items) != 0 {
		t.Fatal("retained removed displays")
	}
}

func TestWakeDropsPreviouslyQueuedKeys(t *testing.T) {
	c, f := fixture()
	c.enabled.Store(true)
	if !c.key(42, brightness, 1) {
		t.Fatal("no route")
	}
	c.Invalidate()
	if c.key(42, brightness, 1) {
		t.Fatal("key captured during display change")
	}
	c.Snapshot(false)
	c.adjust(<-c.keys)
	if f.writes != 0 || !c.key(42, brightness, 1) {
		t.Fatal("queued key escaped invalidation or fresh route missing")
	}
}

func TestWorkerCoalescesRepeatsWithoutLosingMuteOrDirection(t *testing.T) {
	c, f := fixture()
	c.stop = make(chan struct{})
	f.shown = make(chan int, 4)
	c.enabled.Store(true)
	for _, step := range []int{1, 1, 1, -1} {
		if !c.key(42, brightness, step) {
			t.Fatal("key not captured")
		}
	}
	if !c.key(42, volume, 0) || !c.key(42, volume, 0) {
		t.Fatal("mute not captured")
	}
	go c.run()
	defer c.Stop()
	for _, want := range []int{65, 60, 0, 50} {
		select {
		case got := <-f.shown:
			if got != want {
				t.Fatalf("feedback %d, want %d", got, want)
			}
		case <-time.After(time.Second):
			t.Fatal("queued keys stalled")
		}
	}
	if f.writes != 4 {
		t.Fatalf("%d writes", f.writes)
	}
}

func TestMuteRestoresQuietVolumeBelowOneStep(t *testing.T) {
	c, f := fixture()
	c.enabled.Store(true)
	f.levels[volume] = level{1, 100}
	k := keyPress{id: "first", code: volume}
	for _, want := range []int{0, 1} {
		if got, err := c.write(k, -1); err != nil || got != want {
			t.Fatalf("got volume %d, want %d, err %v", got, want, err)
		}
	}
	f.levels[volume] = level{0, 100}
	if got, err := c.write(k, -1); err != nil || got != 5 {
		t.Fatalf("without a saved value got %d, %v", got, err)
	}
}

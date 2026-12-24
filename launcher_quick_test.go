package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"rockshinops/internal/devices"
	"rockshinops/internal/fileindex"
	"rockshinops/internal/metrics"
)

func TestLauncherConversions(t *testing.T) {
	now := time.UnixMilli(1700000000123).In(time.FixedZone("LOCAL", 8*3600))
	for _, tc := range []struct{ query, want string }{
		{"1700000000", "2023-11-15 06:13:20"}, {"1700000000123", "2023-11-15 06:13:20.123"}, {"now", "1700000000"},
		{"08 B to b", "64"}, {"010 B to b", "80"}, {"9007199254740993 B to b", "72057594037927944"}, {"123456789012345 B to B", "123456789012345"},
		{"0.00000000000001 C to F", "32.000000000000018"}, {"base64 decode YQ==\r\n", "a"},
		{"1 Mb to MB", "0.125"}, {"1 B to b", "8"}, {"1 GiB to MiB", "1024"}, {"1GB in MB", "1000"}, {"1h转min", "60"}, {"1.5 km to m", "1500"}, {"-40 °F to °C", "-40"}, {"32 f to c", "0"},
		{"255 to hex", "FF"}, {"hex 255", "FF"}, {"0xff", "255"}, {"0b101 to oct", "5"}, {"010 to bin", "1010"}, {"9007199254740993 to hex", "20000000000001"},
		{"base64  一 ", "IOS4gCA="}, {"base64 decode 5L2g5aW9", "你好"}, {"b64d YQ", "a"}, {"url encode a b+c/", "a%20b%2Bc%2F"}, {"url decode %E4%B8%AD%2B", "中+"},
	} {
		got, msg := launcherConversions(tc.query, now)
		if msg != "" || len(got) < 1 || got[0].Title != tc.want {
			t.Errorf("%q: got %+v %q, want %q", tc.query, got, msg, tc.want)
		}
	}
	if got, _ := launcherConversions("1 s to min", now); len(got) != 1 || !got[0].Approximate || got[0].Title != "0.016666666666667" {
		t.Errorf("recurring conversion needs an approximation indicator: %+v", got)
	}
	items, _ := launcherConversions("now", now)
	if len(items) != 2 || items[1].Title != "1700000000123" {
		t.Errorf("milliseconds: %+v", items)
	}
	for _, q := range []string{"base64 decode ???", "base64 decode \r\n", "base64 decode /w==", "urldecode %zz", "1 km to kg", "1 °km to m", "url decode"} {
		if results, msg := launcherConversions(q, now); len(results) != 0 || msg == "" {
			t.Errorf("invalid conversion %s: %+v %q", q, results, msg)
		}
	}
	for _, q := range []string{"1+2.pdf", "1234", "airpods", "some file", "now.txt", "1minute", "2minutes", "3minutemeeting"} {
		if results, msg := launcherConversions(q, now); len(results) != 0 || msg != "" {
			t.Errorf("intercepted search %q", q)
		}
	}
}

func TestLauncherUsageScopeRankingAndPersistence(t *testing.T) {
	home := t.TempDir()
	cfg := LauncherConfig{UsageLimit: 3, UsageHalfLifeDays: 7}
	l := &launcher{home: home, usage: loadLauncherUsage(t.TempDir(), cfg), fileConfig: LauncherConfig{WeChatPaths: []string{"Library/private/*/files"}}, apps: []mygo.InstalledApp{
		{Name: "Re", Path: "/Applications/Re.app"}, {Name: "Redwood", Path: "/Applications/Redwood.app"},
	}}
	for i := range 18 {
		if err := os.WriteFile(filepath.Join(home, fmt.Sprintf("re%d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	report := filepath.Join(home, "report-weekly.md")
	if err := os.WriteFile(report, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ix := fileindex.New(home, fileindex.Rules{})
	if err := ix.Build(context.Background()); err != nil {
		t.Fatal(err)
	}
	l.index.Store(ix)
	now := time.Now()
	remember := func(id string, at time.Time) {
		t.Helper()
		if err := l.usage.record(id, at); err != nil {
			t.Fatal(err)
		}
	}
	remember("app:/Applications/Re.app", now.Add(-90*24*time.Hour))
	remember("app:/Applications/Redwood.app", now)
	remember("app:/Applications/Redwood.app", now)
	if got, _ := l.query("re"); got[0].Title != "Redwood" {
		t.Fatal(got)
	}
	remember("file:"+filepath.Join(home, "remember-missing"), now)
	for range 8 {
		remember("file:"+report, now)
	}
	l.usage = loadLauncherUsage(filepath.Dir(l.usage.path), cfg)
	if len(l.usage.entries) != 3 || !l.privateFile(filepath.Join(home, "Library/private/123/files/a")) {
		t.Fatal(l.usage.entries)
	}
	for _, q := range []string{"r", "re"} {
		got, _ := l.query(q)
		if got[0].Path != report || slices.ContainsFunc(got, func(r LauncherResult) bool { return r.Title == "remember-missing" }) {
			t.Errorf("%s: %+v", q, got)
		}
	}
	cfg.UsageLimit = 1
	loaded := loadLauncherUsage(filepath.Dir(l.usage.path), cfg)
	if len(loaded.entries) != 1 || loaded.entries[0].ID != "file:"+report {
		t.Fatal(loaded.entries)
	}
	l.index.Store(nil)
	if got, _ := l.query("r"); slices.ContainsFunc(got, launcherFileResult) {
		t.Fatal(got)
	}
}

func TestLauncherActionIdentityConfirmationAndStaleResults(t *testing.T) {
	s := &System{launcher: &launcher{}}
	processes := []metrics.Process{{Name: "node", Identity: "42", PID: 1234}, {Name: "worker", PID: 4321, Identity: "98"}}
	conns := metrics.Connections{Items: []metrics.Connection{
		{Protocol: "TCP", State: "LISTEN", Local: "*:3000", PID: 1234}, {Protocol: "TCP", State: "LISTEN", Local: "[::]:3000", PID: 1234},
		{Protocol: "UDP", Local: "*:3000", PID: 4321}, {Protocol: "TCP", State: "LISTEN", Local: "*:3000", PID: 4567, Process: "unknown"},
	}}
	conns.BindListeners(metrics.ProcessList{Items: processes})
	actions := s.processActions(processes, conns.Items, "", 3000, true)
	if len(actions) != 2 {
		t.Fatal(actions)
	}
	var item launcherAction
	for _, a := range actions {
		if a.run != nil {
			item = a
		} else if a.result.Action != "" {
			t.Fatal(a.result)
		}
	}
	for _, text := range []string{"node", "1234", "3000"} {
		if !strings.Contains(item.result.Confirmation, text) {
			t.Fatal(item.result)
		}
	}
	if !strings.Contains(item.result.ID, ":42:") {
		t.Fatal(item.result)
	}
	calls := 0
	item.run = func() error { calls++; return nil }
	id := item.result.ID
	s.launcher.actions = map[string]launcherAction{id: item}
	if s.LauncherOpen(id, "open") == nil || calls != 0 {
		t.Fatal("unconfirmed quit")
	}
	if err := s.LauncherOpen(id, "confirm"); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	if s.LauncherOpen(id, "confirm") == nil || calls != 1 {
		t.Fatal("replayed quit")
	}
	items := s.LauncherQuery("now").Items
	if len(items) != 2 || items[0].Kind != "conversion" {
		t.Fatal(items)
	}
	s.LauncherQuery("another query")
	if s.LauncherOpen(items[0].ID, "copy") == nil {
		t.Fatal("copied stale conversion")
	}
}

func TestLauncherBluetoothAndProcessNames(t *testing.T) {
	s := &System{launcher: &launcher{}}
	state := devices.BluetoothState{Devices: []devices.BluetoothDevice{{ID: "A", Name: "My AirPods", Connected: true}, {ID: "B", Name: "AirPods Pro"}, {ID: "C", Name: "Keyboard"}}}
	items := s.bluetoothActions(state, "airpods")
	if len(items) != 2 || items[0].result.ID != "quick:disconnect:A" || items[1].result.ID != "quick:connect:B" {
		t.Fatal(items)
	}
	state.Devices = append(state.Devices, devices.BluetoothDevice{ID: "D", Name: "AirPods"})
	if top := s.bluetoothActions(state, "airpods")[0].result; top.ID != "quick:connect:D" {
		t.Fatalf("exact device must win: %+v", top)
	}
	p := []metrics.Process{{Name: "Node", Identity: "42", PID: 1234}}
	for _, arg := range []string{"node", "1234"} {
		items := s.processActions(p, nil, arg, 0, true)
		if len(items) != 1 || items[0].result.Confirmation == "" {
			t.Fatal(items)
		}
	}
}

func TestLauncherFindLiveListenerWhileHidden(t *testing.T) {
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	s := &System{launcher: &launcher{}, config: Config{ConnectionTimeoutSeconds: 10}}
	q := fmt.Sprintf(":%d", server.Addr().(*net.TCPAddr).Port)
	items := s.LauncherQuery(q)
	if !slices.ContainsFunc(items.Items, func(r LauncherResult) bool {
		return r.Kind == "process" && strings.Contains(r.Title, fmt.Sprintf("PID %d", os.Getpid())) && r.Action == ""
	}) {
		t.Fatalf("read-only listener missing for %s: %+v", q, items)
	}
}

func TestLauncherDeviceAndPIDPrecedence(t *testing.T) {
	if deviceNameRank("ai", "My AirPods") != 0 || deviceNameRank("airpods", "My AirPods Pro") != 1 {
		t.Fatal("device priority")
	}
	s := &System{launcher: &launcher{}}
	ps := []metrics.Process{{PID: 42, Name: "node", Identity: "9"}, {PID: 10, Name: "42", Identity: "8"}}
	items := s.processActions(ps, nil, "42", 0, true)
	if len(items) != 1 || !strings.Contains(items[0].result.Title, "PID 42") {
		t.Fatal(items)
	}
}

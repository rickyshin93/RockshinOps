//go:build darwin

package main

import (
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"syscall"
	"testing"

	"rockshinops/internal/prefs"
)

func TestMacUpdateArch(t *testing.T) {
	for _, tc := range []struct {
		name, process string
		translated    uint32
		err           error
		want          string
	}{
		{"Apple Silicon", "arm64", 0, nil, "arm64"},
		{"Rosetta", "amd64", 1, nil, "arm64"},
		{"Intel", "amd64", 0, nil, "amd64"},
		{"Intel without translation support", "amd64", 0, syscall.ENOENT, "amd64"},
		{"denied", "amd64", 0, syscall.EPERM, ""},
		{"invalid flag", "amd64", 2, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := macUpdateArch(tc.process, func(key string) (uint32, error) {
				if tc.process == "arm64" || key != "sysctl.proc_translated" {
					t.Fatalf("unexpected probe %q", key)
				}
				return tc.translated, tc.err
			})
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v, want %q", got, err, tc.want)
			}
		})
	}
}

type updateTestTransport func(*http.Request) (*http.Response, error)

func (f updateTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMacUpdateRequests(t *testing.T) {
	const releases = "https://github.com/example/project/releases/"
	const intel = releases + "latest/download/update-darwin-amd64.json?check=1"
	const arm = releases + "latest/download/update-darwin-arm64.json?check=1"
	const archive = releases + "download/v1.0.0/rockshinops-1.0.0-darwin-arm64.tar.gz"
	for _, tc := range []struct {
		name, arch, in, want string
		redirect             bool
	}{
		{"Rosetta", "arm64", intel, arm, false},
		{"native", "arm64", arm, arm, false},
		{"Intel", "amd64", intel, intel, false},
		{"archive", "arm64", archive, archive, false},
		{"wrong archive", "amd64", archive, "", false},
		{"redirect", "arm64", intel, intel, true},
		{"failed probe", "", intel, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			transport := macUpdateTransport{arch: tc.arch, base: updateTestTransport(func(req *http.Request) (*http.Response, error) {
				got = req.URL.String()
				return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
			})}
			if tc.arch == "" {
				transport.archErr = errors.New("probe failed")
			}
			req, _ := http.NewRequest("GET", tc.in, nil)
			if tc.redirect {
				req.Response = &http.Response{StatusCode: 302}
			}
			_, err := transport.RoundTrip(req)
			if got != tc.want || req.URL.String() != tc.in || (err != nil) != (tc.want == "") {
				t.Fatalf("sent %q, original %s, err %v", got, req.URL, err)
			}
		})
	}
}

func TestUpdateProxyOnlyAppliesWhenEnabled(t *testing.T) {
	service := &System{}
	service.initPrefsStore(filepath.Join(t.TempDir(), "prefs.json"), prefs.Preferences{
		Language: "system", MenuBarItems: []string{"disk"},
		BatteryIcon: prefs.BatteryIconPreferences{Style: "macos"},
	}, nil)
	calls := 0
	proxy, _ := url.Parse("http://127.0.0.1:7890")
	transport := updateTransport(service, func(_ *url.URL) (*url.URL, error) { calls++; return proxy, nil })
	if transport == http.DefaultTransport {
		t.Fatal("update client must not change the default transport")
	}
	req, _ := http.NewRequest("GET", "https://github.com/example", nil)
	req.Header.Set("User-Agent", "mygo-updater")
	if _, err := transport.Proxy(req); err != nil || calls != 0 {
		t.Fatalf("disabled: calls=%d err=%v", calls, err)
	}
	p := service.prefs.Current()
	p.UpdateUseSystemProxy = true
	if _, err := service.prefs.Save(p); err != nil {
		t.Fatal(err)
	}
	got, err := transport.Proxy(req)
	if err != nil || got != proxy || calls != 1 {
		t.Fatalf("enabled: got=%v calls=%d err=%v", got, calls, err)
	}
}

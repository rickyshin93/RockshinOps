//go:build darwin

package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"syscall"

	"github.com/egoist/mygo"
)

func configureUpdateClient(s *System) {
	arch, err := macUpdateArch(runtime.GOARCH, syscall.SysctlUint32)
	mygo.Updater.SetHTTPClient(&http.Client{Transport: macUpdateTransport{
		base: updateTransport(s, systemUpdateProxy), arch: arch, archErr: err,
	}})
}

func macUpdateArch(process string, sysctl func(string) (uint32, error)) (string, error) {
	if process != "amd64" {
		return process, nil
	}
	// Apple's Rosetta probe returns ENOENT on Macs without translation support.
	const key = "sysctl.proc_translated"
	translated, err := sysctl(key)
	switch {
	case errors.Is(err, syscall.ENOENT):
		return process, nil
	case err != nil:
		return "", fmt.Errorf("%s: %w", key, err)
	case translated == 0:
		return process, nil
	case translated == 1:
		return "arm64", nil
	default:
		return "", fmt.Errorf("%s: unexpected value %d", key, translated)
	}
}

type macUpdateTransport struct {
	base    http.RoundTripper
	arch    string
	archErr error
}

func (t macUpdateTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.archErr != nil {
		return nil, t.archErr
	}
	// MyGo embeds the build target in the manifest URL. Select the hardware's
	// manifest before GitHub redirects, leaving the signed archive URL intact.
	if req.Response == nil && req.Method == http.MethodGet && req.URL.Host == "github.com" {
		const manifest = "/releases/latest/download/update-darwin-amd64.json"
		if prefix, ok := strings.CutSuffix(req.URL.Path, manifest); ok && t.arch == "arm64" {
			req = req.Clone(req.Context())
			req.URL.Path = prefix + "/releases/latest/download/update-darwin-arm64.json"
			req.URL.RawPath = ""
		}
		if strings.HasSuffix(req.URL.Path, ".tar.gz") && !strings.HasSuffix(req.URL.Path, "-darwin-"+t.arch+".tar.gz") {
			return nil, fmt.Errorf("unexpected update archive for darwin/%s: %s", t.arch, req.URL.Path)
		}
	}
	return t.base.RoundTrip(req)
}

func updateTransport(s *System, resolve func(*url.URL) (*url.URL, error)) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = func(req *http.Request) (*url.URL, error) {
		s.mu.Lock()
		enabled := s.preferences.UpdateUseSystemProxy
		s.mu.Unlock()
		if enabled {
			return resolve(req.URL)
		}
		return http.ProxyFromEnvironment(req)
	}
	return transport
}

package battery

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"rockshinops/internal/localization"
)

// helperLink tracks registration and on-demand liveness of the privileged charge helper.
// Serialized by Controller.mu.
type helperLink struct {
	adapter       Adapter
	service       string
	health        string
	failedProbeAt time.Time
	recheck       bool
}

func (h *helperLink) status(interval, probeSeconds int) string {
	service := h.adapter.HelperRegistration(interval)
	if h.service != service {
		h.service, h.health = service, ""
		h.failedProbeAt = time.Time{}
		h.recheck = false
	}
	if service != "enabled" && service != "legacy" {
		return service
	}
	// An upgrade can race launchd's initial load. Allow one delayed probe,
	// then leave the on-demand service alone until reconnect or manual repair.
	if h.health == "" && probeSeconds > 0 {
		h.recheck = !h.probe(probeSeconds)
	} else if probeSeconds > 0 && h.recheckDue(interval) {
		h.probe(probeSeconds)
	}
	if h.health == "offline" {
		return "offline"
	}
	return "enabled"
}

func (h *helperLink) recheckDue(interval int) bool {
	return h.recheck && interval > 0 && time.Since(h.failedProbeAt) >= time.Duration(interval)*time.Second
}

func (h *helperLink) probe(timeoutSeconds int) bool {
	h.recheck = false
	if h.adapter.ProbeHelper(timeoutSeconds) {
		h.health = "enabled"
		h.failedProbeAt = time.Time{}
		return true
	}
	h.failedProbeAt = time.Now()
	h.markOffline()
	return false
}

// A failed probe can consume the whole timeout. Share it across status reads and
// background samples, but always let an explicit repair check the service now.
func (h *helperLink) drain(interval, timeout int) bool {
	h.status(interval, 0)
	if time.Since(h.failedProbeAt) < time.Duration(interval)*time.Second {
		return false
	}
	return h.probe(max(1, timeout))
}

func (h *helperLink) markOffline() {
	h.health = "offline"
}

func (h *helperLink) set(enable bool, timeout int) error {
	repair := enable && h.status(0, 0) == "offline"
	if repair {
		service := h.service
		if h.probe(timeout) {
			return nil
		}
		if h.status(0, 0) != "offline" || h.service != service {
			return errors.New(localization.T("系统充电策略已变化，请核对后重试。"))
		}
	}
	if err := h.adapter.ConfigureHelper(enable, repair); err != nil {
		return err
	}
	h.health = ""
	if enable {
		switch h.status(0, timeout) {
		case "enabled", "approval":
		default:
			return errors.New(localization.T("限充助手无法连接，请修复助手后重试。"))
		}
	}
	return nil
}

func formatHelperSetupError(err error) error {
	if err != nil && strings.Contains(err.Error(), "SMAppServiceErrorDomain Code=1") {
		return fmt.Errorf("%s (%w)", localization.T("系统拒绝启用限充助手。请检查登录项中的 RockshinOps 授权；旧版签名登记也可能导致冲突。"), err)
	}
	return err
}

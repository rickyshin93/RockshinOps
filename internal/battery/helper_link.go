package battery

import (
	"errors"
	"fmt"
	"strings"

	"rockshinops/internal/localization"
)

// helperLink tracks registration and on-demand liveness of the privileged charge helper.
// Serialized by Controller.mu.
type helperLink struct {
	adapter Adapter
	service string
	health  string
}

func (h *helperLink) status(interval, probeSeconds int) string {
	service := h.adapter.HelperRegistration(interval)
	if h.service != service {
		h.service, h.health = service, ""
	}
	if service != "enabled" && service != "legacy" {
		return service
	}
	// Only the first interactive read starts the helper. Polling and native
	// samples must let the on-demand service exit after its idle interval.
	if h.health == "" && probeSeconds > 0 {
		h.probe(probeSeconds)
	}
	if h.health == "offline" {
		return "offline"
	}
	return "enabled"
}

func (h *helperLink) probe(timeoutSeconds int) bool {
	if h.adapter.ProbeHelper(timeoutSeconds) {
		h.health = "enabled"
		return true
	}
	h.markOffline()
	return false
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

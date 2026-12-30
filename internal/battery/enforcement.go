package battery

import (
	"fmt"
	"log"
	"time"

	"rockshinops/internal/localization"
	"rockshinops/internal/metrics"
)

type limitConfirmation struct {
	since    time.Time
	reloaded bool
	err      error
}

func (v limitConfirmation) message(seconds int) string {
	if v.err != nil {
		return fmt.Sprintf(localization.T("未能刷新系统限充策略（%s）。"), v.err)
	}
	if !v.since.IsZero() && time.Since(v.since) >= time.Duration(seconds)*time.Second {
		return localization.T("限充尚未生效，请检查系统电池设置。")
	}
	return ""
}

func (c *Controller) resetConfirmationLocked() {
	c.checkedLimit = 0
	c.confirmation = limitConfirmation{}
}

func chargingAtLimit(limit int, b metrics.Battery) bool {
	return b.Percent >= float64(limit) && b.Charging
}

// A saved PowerUI preference can precede the active manual limits by minutes.
// Check from the native sampler even with both windows closed. Re-notify the
// system once per mismatch without changing any preference or repeating a write.
func (c *Controller) confirmLimitLocked(st Care, b metrics.Battery, goal int) int {
	if st.Backend != BackendPowerUI || goal >= 100 || goal != c.applied || !b.ExternalPower ||
		st.Temporary || c.topUpFrom != 0 || st.Conflict || c.partialWrite || c.uncertain != nil {
		return goal
	}
	registered, _ := c.activeLimitsLocked(goal)
	if registered && !chargingAtLimit(goal, b) {
		c.confirmation = limitConfirmation{}
		return goal
	}
	v := &c.confirmation
	if v.since.IsZero() {
		v.since = time.Now()
	} else if !v.reloaded && time.Since(v.since) >= time.Duration(c.cfg.MetricsIntervalSeconds)*time.Second {
		v.reloaded = true
		v.err = c.adapter.ReloadChargePolicy()
		if v.err != nil {
			log.Printf("reload battery limit: %v", v.err)
		}
		c.checkedLimit = 0
	}
	return 0
}

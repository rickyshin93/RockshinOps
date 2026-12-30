package battery_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"rockshinops/internal/battery"
	"rockshinops/internal/metrics"
)

func customTopUp(t *testing.T) (*battery.Controller, *fakePowerAdapter, metrics.Battery) {
	t.Helper()
	c, d := newFixture(100)
	c.LoadLimit(filepath.Join(t.TempDir(), "charge-limit.json"))
	d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 76}
	if err := c.ControlCharge("limit", 75, 100, b); err != nil {
		t.Fatal(err)
	}
	if err := c.ControlCharge("topUp", 0, 75, b); err != nil {
		t.Fatal(err)
	}
	return c, d, b
}

func TestTopUpReplug(t *testing.T) {
	for _, failure := range []string{"full-read", "unplug-read", "approval", "offline", "busy", "conflict"} {
		t.Run(failure, func(t *testing.T) {
			c, d, ac := customTopUp(t)
			end := ac
			end.ExternalPower = false
			switch failure {
			case "full-read":
				end.ExternalPower, end.Percent = true, 100
				fallthrough
			case "unplug-read":
				d.readErr = errors.New("PowerUI unavailable on wake")
			case "approval":
				d.helperReg = "approval"
			case "offline":
				d.offlineOn = true
			case "busy":
				// A refresh can land while the panel holds the controller lock.
				d.probeFn = func(int) bool { c.Sample(end, false); return true }
				c.Policy(ac, 1, nil)
			case "conflict":
				d.state.Conflict = true
			}
			if failure != "busy" {
				c.Sample(end, false)
			}
			if !d.state.Temporary {
				t.Fatal("restored without a valid policy and a working helper")
			}
			d.readErr, d.helperReg, d.offlineOn, d.state.Conflict = nil, "enabled", false, false
			if failure == "offline" {
				if err := c.ConfigureHelper(true, ac); err != nil {
					t.Fatal(err)
				}
			}
			ac.Percent = 77
			before := len(d.writes)
			if goal := c.Sample(ac, true); goal != 75 {
				t.Errorf("first AC sample returned alert threshold %d, expected 75", goal)
			}
			c.Sample(ac, false)
			st := c.Policy(ac, 1, nil)
			if st.Limit != 75 || st.Temporary || st.TopUpFrom != 0 || st.Error != "" || !slices.Equal(d.writes[before:], []int{75}) {
				t.Fatalf("replug did not resume exactly once: %+v writes=%v", st, d.writes)
			}
			if err := c.ControlCharge("topUp", 0, 75, ac); err != nil || c.Sample(ac, false) != 100 {
				t.Fatalf("old unplug affected next top-up: %v", err)
			}
		})
	}
}

func TestTopUpHelperRemoval(t *testing.T) {
	c, d, ac := customTopUp(t)
	d.configureFn = func(bool, bool) error { t.Fatal("removed the helper needed to return to 75%"); return nil }
	if err := c.ConfigureHelper(false, ac); err == nil {
		t.Fatal("allowed removal during a custom top-up")
	}
}

func TestTopUpCancelPolicyRace(t *testing.T) {
	for _, actual := range []int{75, 85, 100} {
		c, d, ac := customTopUp(t)
		d.writeFn = func(battery.Care, int, bool) error {
			d.state.Limit, d.state.Temporary = actual, actual == 100
			return battery.ErrPolicyChanged
		}
		err := c.ControlCharge("cancel", 0, 100, ac)
		st := c.Policy(ac, 1, nil)
		switch actual {
		case 75:
			if err != nil || st.Original != 100 || st.Temporary {
				t.Errorf("macOS won the race but the session was lost: %+v err=%v", st, err)
			}
		case 85:
			if err == nil || st.Original != 0 || st.Limit != 85 {
				t.Errorf("external change not respected: %+v err=%v", st, err)
			}
		case 100:
			d.writeFn = nil
			if err == nil || st.TopUpFrom != 75 || c.ControlCharge("cancel", 0, 100, ac) != nil || d.state.Limit != 75 {
				t.Errorf("manual resume locked out after rejected write: %+v err=%v", st, err)
			}
		}
	}
}

func TestTopUpRechecksOfflineHelperOnceOnReconnect(t *testing.T) {
	for _, reachable := range []bool{true, false} {
		c, d, ac := customTopUp(t)
		b := ac
		b.ExternalPower = false
		d.offlineOn = true
		c.Sample(b, false)
		d.offlineOn, d.helperReachable = false, reachable
		for range 4 {
			c.Sample(ac, false)
		}
		if d.probes != 1 || d.repairs != 0 || d.state.Temporary == reachable {
			t.Fatalf("reachable=%v probes=%d repairs=%d writes=%v", reachable, d.probes, d.repairs, d.writes)
		}
	}
}

func TestTopUpAlreadyResumedBeforeClick(t *testing.T) {
	c, d, ac := customTopUp(t)
	d.state.Temporary, d.state.Limit = false, 75
	if err := c.ControlCharge("cancel", 0, 100, ac); err != nil || len(d.writes) != 2 || c.Policy(ac, 1, nil).Original != 100 {
		t.Fatalf("already resumed limit should not need a write: err=%v writes=%v", err, d.writes)
	}
}

func TestChargeStartupResumesAfterHelperApproval(t *testing.T) {
	for _, external := range []int{0, 75, 85} {
		c, d := newFixture(100)
		d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
		ac := metrics.Battery{Present: true, ExternalPower: true, Percent: 77}
		path := filepath.Join(t.TempDir(), "charge-limit.json")
		c.LoadLimit(path)
		if err := c.ControlCharge("limit", 75, 100, ac); err != nil {
			t.Fatal(err)
		}
		if err := c.Finish(nil); err != nil {
			t.Fatal(err)
		}
		next := battery.NewController(d, battery.Config{CustomMin: 20}, true)
		next.LoadLimit(path)
		d.helperReg, d.writes = "approval", nil
		next.Sample(ac, false)
		if len(d.writes) != 0 || d.state.Limit != 100 {
			t.Fatal("wrote without approval")
		}
		if external != 0 {
			d.state.Limit = external
		}
		d.helperReg = "enabled"
		next.Sample(ac, false)
		next.Sample(ac, false)
		st := next.Policy(ac, 1, nil)
		if external != 0 && (len(d.writes) != 0 || st.Limit != external || st.Original != 0 || st.Error != "") {
			t.Fatalf("incorrect state after external limit on helper approval: %+v", st)
		}
		if external == 0 && (!slices.Equal(d.writes, []int{75}) || st.Limit != 75 || st.Error != "") {
			t.Fatalf("missed helper approval: %+v writes=%v", st, d.writes)
		}
	}
}

func TestTopUpReplugAfterTimeoutDoesNotResubmit(t *testing.T) {
	c, d, ac := customTopUp(t)
	b := ac
	b.ExternalPower = false
	d.writeErr = errors.Join(battery.ErrHelperOffline, battery.ErrWriteInFlight, battery.ErrWriteUncertain)
	c.Sample(b, false)
	d.writeErr = nil
	c.Sample(ac, false)
	c.Sample(ac, false)
	st := c.Policy(ac, 1, nil)
	if !st.Temporary || st.TopUpFrom != 75 || st.HelperRecovery || len(d.writes) != 3 {
		t.Fatalf("unconfirmed request replayed without an explicit retry: %+v writes=%v", st, d.writes)
	}
	if err := c.ControlCharge("cancel", 0, 100, ac); err != nil || d.state.Limit != 75 {
		t.Fatalf("explicit retry: %v writes=%v", err, d.writes)
	}
	if err := c.ControlCharge("cancel", 0, 100, ac); err == nil || len(d.writes) != 4 {
		t.Fatal("second click repeated a confirmed write")
	}
}

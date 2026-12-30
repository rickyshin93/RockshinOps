package battery_test

import (
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"rockshinops/internal/battery"
	"rockshinops/internal/metrics"
)

type policyAdapter struct {
	*fakePowerAdapter
	active, checks, reloads int
	reloadErr               error
}

func (d *policyAdapter) ReadActiveLimits(limit, timeout int) (bool, int) {
	d.checks++
	return d.active == limit, 0
}

func (d *policyAdapter) ReloadChargePolicy() error {
	d.reloads++
	return d.reloadErr
}

func pendingPolicy(t *testing.T) (*battery.Controller, *policyAdapter, metrics.Battery) {
	t.Helper()
	d := &policyAdapter{fakePowerAdapter: newFakeAdapter(76), active: 76}
	d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
	b := metrics.Battery{Present: true, ExternalPower: true, Percent: 75, Charging: true}
	c := battery.NewController(d, battery.Config{CustomMin: 20, MachineInfoTimeoutSeconds: 1}, true)
	if err := c.ControlCharge("limit", 75, 76, b); err != nil {
		t.Fatal(err)
	}
	return c, d, b
}

func TestPowerUIEnforcementWithoutWindow(t *testing.T) {
	c, d, b := pendingPolicy(t)
	for range 3 {
		c.Sample(b, false)
	}
	if d.checks == 0 || d.reloads != 1 || !slices.Equal(d.writes, []int{75}) {
		t.Fatalf("no window: checks=%d reloads=%d writes=%v", d.checks, d.reloads, d.writes)
	}
	if !c.Policy(b, 1, nil).Pending {
		t.Fatal("saved 75, active 76 reported as applied")
	}
	b.Charging = false
	if goal := c.Sample(b, true); goal != 0 {
		t.Fatalf("stale policy triggered goal %d", goal)
	}
	d.active, b.Charging = 75, true
	c.Sample(b, false)
	if !c.Policy(b, 1, nil).Pending {
		t.Fatal("charging at target should wait for actual cutoff")
	}
	b.Charging = false
	if goal := c.Sample(b, true); goal != 75 {
		t.Fatalf("confirmed target = %d", goal)
	}
	if st := c.Policy(b, 1, nil); st.Pending || st.Error != "" || d.reloads != 1 {
		t.Fatalf("not recovered: %+v, reloads=%d", st, d.reloads)
	}
}

func TestPowerUIEnforcementStopsOnExternalChange(t *testing.T) {
	for _, reason := range []string{"unplug", "conflict", "changed", "read failure", "top-up", "disabled"} {
		t.Run(reason, func(t *testing.T) {
			c, d, b := pendingPolicy(t)
			switch reason {
			case "unplug":
				b.ExternalPower = false
			case "conflict":
				d.state.Conflict = true
			case "changed":
				d.state.Limit = 87
			case "read failure":
				d.readErr = errors.New("read failed")
			case "top-up":
				if err := c.ControlCharge("topUp", 0, 75, b); err != nil {
					t.Fatal(err)
				}
			case "disabled":
				c.SetEnabled(false)
			}
			for range 3 {
				c.Sample(b, false)
			}
			if d.reloads != 0 {
				t.Fatal("reloaded policy after", reason)
			}
		})
	}
}

func TestPowerUIReloadFailureVisibleUntilConfirmed(t *testing.T) {
	c, d, b := pendingPolicy(t)
	d.reloadErr = errors.New("notify status 7")
	c.Sample(b, false)
	c.Sample(b, false)
	if st := c.Policy(b, 1, nil); !st.Pending || st.Error == "" {
		t.Fatalf("reload error missing: %+v", st)
	}
	d.active, b.Charging = 75, false
	c.Sample(b, false)
	if st := c.Policy(b, 1, nil); st.Pending || st.Error != "" {
		t.Fatalf("stale reload error: %+v", st)
	}
}

func TestChargeUpdateProbeAndConvergence(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		d := &policyAdapter{fakePowerAdapter: newFakeAdapter(75), active: 76}
		d.state.Backend, d.state.CustomMin = battery.BackendPowerUI, 20
		d.helperReachable = false
		b := metrics.Battery{Present: true, ExternalPower: true, Percent: 76, Charging: true}
		cfg := battery.Config{CustomMin: 20, MachineInfoTimeoutSeconds: 5, MetricsIntervalSeconds: 2, HelperCheckSeconds: 10, ConfirmationSeconds: 90}
		c := battery.NewController(d, cfg, true)
		if !c.ResumeHandoff(battery.Handoff{Original: 100, Applied: 75, Backend: battery.BackendPowerUI}, nil) {
			t.Fatal("handoff")
		}
		c.Sample(b, true)
		if d.probes != 1 || d.reloads != 0 || d.checks != 1 {
			t.Fatalf("initial check probes=%d reloads=%d checks=%d", d.probes, d.reloads, d.checks)
		}
		d.helperReachable = true
		for range 45 {
			time.Sleep(2 * time.Second)
			c.Sample(b, true)
		}
		if d.probes != 2 || d.repairs != 0 || d.reloads != 1 || len(d.writes) != 0 {
			t.Fatalf("handoff repeated a write or failed to reconnect: probes=%d repairs=%d reloads=%d writes=%v", d.probes, d.repairs, d.reloads, d.writes)
		}
		st := c.Policy(b, 1, nil)
		if st.Error == "" || !st.Pending || st.Helper != "enabled" {
			t.Fatalf("missing delayed confirmation alert: %+v", st)
		}
		d.active = 75
		time.Sleep(2 * time.Second)
		c.Sample(b, true)
		if st := c.Policy(b, 1, nil); !st.LimitRegistered || !st.Pending {
			t.Fatalf("policy received without cutoff: %+v", st)
		}
		b.Charging = false
		time.Sleep(2 * time.Second)
		if goal := c.Sample(b, true); goal != 75 {
			t.Fatalf("confirmed goal %d", goal)
		}
		if st := c.Policy(b, 1, nil); st.Error != "" || st.Pending || !st.LimitRegistered {
			t.Fatalf("still pending %+v", st)
		}
		b.ExternalPower = false
		c.Sample(b, false)
		b.ExternalPower = true
		d.active = 76
		if goal := c.Sample(b, true); goal != 0 {
			t.Fatalf("replug reused cached policy: %d", goal)
		}
	})
}

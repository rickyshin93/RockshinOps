package main

import (
	"encoding/json"
	"testing"
)

func TestConfigRequiresExplicitPositiveRefreshInterval(t *testing.T) {
	for _, input := range []string{`{}`, `{"sampleIntervalSeconds":0}`, `{"sampleIntervalSeconds":-1}`, `invalid`} {
		if _, err := parseConfig([]byte(input)); err == nil {
			t.Errorf("accepted invalid config: %s", input)
		}
	}
	c, err := parseConfig(configJSON)
	if err != nil {
		t.Fatal(err)
	}
	if c.SampleIntervalSeconds != 30 {
		t.Fatalf("expected documented refresh interval, got %d", c.SampleIntervalSeconds)
	}
}

func TestConfigRequiresUpdateInterval(t *testing.T) {
	var values map[string]any
	if err := json.Unmarshal(configJSON, &values); err != nil {
		t.Fatal(err)
	}
	for _, interval := range []any{nil, 0, -1} {
		values["updateIntervalSeconds"] = interval
		input, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseConfig(input); err == nil {
			t.Fatalf("accepted update interval %v", interval)
		}
	}
}

func TestConfigRequiresPowerAssertionInterval(t *testing.T) {
	var values map[string]any
	if err := json.Unmarshal(configJSON, &values); err != nil {
		t.Fatal(err)
	}
	for _, interval := range []any{nil, 0, -1} {
		values["powerAssertionIntervalSeconds"] = interval
		input, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseConfig(input); err == nil {
			t.Fatalf("accepted power assertion interval %v", interval)
		}
	}
}

func TestConnectionSampleIntervalFitsTimeout(t *testing.T) {
	var values map[string]any
	if err := json.Unmarshal(configJSON, &values); err != nil {
		t.Fatal(err)
	}
	for _, interval := range []any{nil, 0, -1, values["connectionTimeoutSeconds"]} {
		values["connectionSampleIntervalSeconds"] = interval
		input, err := json.Marshal(values)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseConfig(input); err == nil {
			t.Fatalf("accepted connection sample interval %v", interval)
		}
	}
}

func TestDisplayKeyDefaultsAndStep(t *testing.T) {
	cfg, err := parseConfig(configJSON)
	if err != nil || cfg.defaultPreferences().DisplayKeys || cfg.DisplayStepPercent != 5 {
		t.Fatalf("display defaults: keys=%v step=%d err=%v", cfg.DefaultDisplayKeys, cfg.DisplayStepPercent, err)
	}
	var config map[string]any
	if err := json.Unmarshal(configJSON, &config); err != nil {
		t.Fatal(err)
	}
	for _, step := range []int{-1, 0, 101} {
		config["displayStepPercent"] = step
		data, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseConfig(data); err == nil {
			t.Fatalf("accepted step %d", step)
		}
	}
}

func TestLauncherFileWatchConfig(t *testing.T) {
	var values map[string]any
	if err := json.Unmarshal(configJSON, &values); err != nil {
		t.Fatal(err)
	}
	launcher := values["launcher"].(map[string]any)
	for key, cases := range map[string][]any{
		"fileWatchRetrySeconds": {nil, []int{0}, []int{10, 1}},
		"fileResumePaths":       {[]string{"../external"}, []string{"."}},
	} {
		initial := launcher[key]
		for _, value := range cases {
			launcher[key] = value
			data, err := json.Marshal(values)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parseConfig(data); err == nil {
				t.Errorf("accepted %s=%v", key, value)
			}
		}
		launcher[key] = initial
	}
}

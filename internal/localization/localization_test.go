package localization

import (
	"encoding/json"
	"maps"
	"os"
	"testing"
)

func TestCatalogsMatchSourceJSON(t *testing.T) {
	var en, zh map[string]string
	for name, target := range map[string]*map[string]string{"en.json": &en, "zh.json": &zh} {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := json.Unmarshal(data, target); err != nil {
			t.Fatalf("unmarshal %s: %v", name, err)
		}
	}
	zhDiff := make(map[string]string)
	for k, v := range zh {
		if k != v {
			zhDiff[k] = v
		}
	}
	if !maps.Equal(english, en) || !maps.Equal(chinese, zhDiff) {
		t.Fatal("embedded catalogs.json.gz is out of sync with en.json/zh.json; run: sh scripts/go.sh generate ./internal/localization")
	}
	SetLanguage("en")
	defer SetLanguage("en")
	for k, want := range en {
		if got := T(k); got != want {
			t.Fatalf("en T(%q) = %q, want %q", k, got, want)
		}
	}
	SetLanguage("zh")
	for k, want := range zh {
		if got := T(k); got != want {
			t.Fatalf("zh T(%q) = %q, want %q", k, got, want)
		}
	}
}

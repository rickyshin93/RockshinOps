package localization

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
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

func TestAllGoLocalizationKeysRegisteredInBothCatalogs(t *testing.T) {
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
	re := regexp.MustCompile(`(?:localization\.T|e\.msg(?:Locked)?)\(("([^"\\]|\\.)*")\)`)
	repoRoot := filepath.Join("..", "..")
	var missing []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == ".tools" || name == ".logs" || name == "dist" || name == "build" || name == "website" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range re.FindAllSubmatch(raw, -1) {
			key, err := strconv.Unquote(string(m[1]))
			if err != nil {
				continue
			}
			if _, ok := en[key]; !ok {
				missing = append(missing, path+": missing in en.json: "+key)
			}
			if _, ok := zh[key]; !ok {
				missing = append(missing, path+": missing in zh.json: "+key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) > 0 {
		t.Fatalf("unregistered localization keys:\n%s", strings.Join(missing, "\n"))
	}
}

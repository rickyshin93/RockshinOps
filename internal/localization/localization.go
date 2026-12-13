// Package localization shares the app's English and Chinese catalogs with the frontend.
package localization

//go:generate go run gen_catalogs.go

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"strings"
	"sync/atomic"
)

//go:embed catalogs.json.gz
var catalogsGZ []byte
var english, chinese map[string]string
var language atomic.Pointer[string]

func init() {
	gr, err := gzip.NewReader(bytes.NewReader(catalogsGZ))
	if err != nil {
		panic(err)
	}
	var bundle struct {
		En map[string]string `json:"en"`
		Zh map[string]string `json:"zh"`
	}
	if err = json.NewDecoder(gr).Decode(&bundle); err != nil {
		_ = gr.Close()
		panic(err)
	}
	if err = gr.Close(); err != nil {
		panic(err)
	}
	english, chinese = bundle.En, bundle.Zh
	SetLanguage("en")
}

func SetLanguage(tag string) {
	lang := "en"
	if strings.HasPrefix(strings.ToLower(tag), "zh") {
		lang = "zh"
	}
	language.Store(&lang)
}

func T(key string) string {
	catalog := english
	if *language.Load() == "zh" {
		catalog = chinese
	}
	if value, ok := catalog[key]; ok {
		return value
	}
	return key
}

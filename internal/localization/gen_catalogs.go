//go:build ignore

package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
)

type bundle struct {
	En map[string]string `json:"en"`
	Zh map[string]string `json:"zh"`
}

func main() {
	var en, zh map[string]string
	for name, target := range map[string]*map[string]string{"en.json": &en, "zh.json": &zh} {
		data, err := os.ReadFile(name)
		if err != nil {
			panic(err)
		}
		if err := json.Unmarshal(data, target); err != nil {
			panic(err)
		}
	}
	zhDiff := make(map[string]string)
	for k, v := range zh {
		if k != v {
			zhDiff[k] = v
		}
	}
	raw, err := json.Marshal(bundle{En: en, Zh: zhDiff})
	if err != nil {
		panic(err)
	}
	var gz bytes.Buffer
	w, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		panic(err)
	}
	if _, err := w.Write(raw); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	if err := os.WriteFile("catalogs.json.gz", gz.Bytes(), 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("Generated catalogs.json.gz: %d B (en=%d, zh_diff=%d)\n", gz.Len(), len(en), len(zhDiff))
}

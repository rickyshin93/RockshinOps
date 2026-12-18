package trayimage

import (
	"bytes"
	"image"
	"image/png"
	"strconv"
	"testing"
)

func TestRenderDrawsRetinaStatusItemHeight(t *testing.T) {
	data, err := Render([]Item{{Symbol: "internaldrive", Text: "412.3 GB"}, {Symbol: "cpu", Text: "23%"}, {Symbol: "battery.0percent", Text: "86%"}})
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dy() != 36 || b.Dx() < 200 {
		t.Fatalf("bounds %v", b)
	}
	if _, err := Render([]Item{{Symbol: "not.a.symbol", Text: "1"}}); err == nil {
		t.Fatal("unknown symbol rendered")
	}
}

func TestBatteryGaugeFollowsReadingOnRight(t *testing.T) {
	var previous int
	for _, level := range []int{10, 75, 80, 99} {
		value := strconv.Itoa(level) + "%"
		data, err := Render([]Item{{Symbol: "battery.0percent", Text: value}})
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		b := img.Bounds()
		// Measure opaque fill only, excluding the translucent shell and percentage.
		fill := 0
		for x := b.Max.X - 55; x < b.Max.X-10; x++ {
			_, _, _, a := img.At(x, b.Dy()/2).RGBA()
			if a > 0xd000 {
				fill++
			}
		}
		if fill <= previous || fill < 34*level/100-1 || fill > 38*level/100+1 {
			t.Fatalf("%s has %d filled pixels, previous %d", value, fill, previous)
		}
		previous = fill
	}
	if _, err := Render([]Item{{Symbol: "battery.100percent.bolt", Text: "42%"}}); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkRepeatedTrayImage(b *testing.B) {
	items := []Item{{Symbol: "internaldrive", Text: "412.3 GB"}, {Symbol: "cpu", Text: "23%"}}
	for i := 0; i < b.N; i++ {
		if _, err := Render(items); err != nil {
			b.Fatal(err)
		}
	}
}

func TestBatteryStyleRendering(t *testing.T) {
	render := func(icon Battery, value string, charging bool) []byte {
		t.Helper()
		symbol := "battery.0percent"
		if charging {
			symbol = "battery.100percent.bolt"
		}
		data, err := Render([]Item{{Symbol: symbol, Text: value, Battery: icon}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	decode := func(data []byte) image.Image {
		t.Helper()
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil || img.Bounds().Dy() != 36 {
			t.Fatalf("bad status image: %v", err)
		}
		return img
	}
	distinct := map[string]string{}
	for _, style := range []string{"none", "rockshin", "status", "macos", "color", "ios"} {
		icon := Battery{Style: style, Plugged: true}
		png := render(icon, "80%", false)
		decode(png)
		if previous := distinct[string(png)]; previous != "" {
			t.Fatalf("%s matches %s", style, previous)
		}
		distinct[string(png)] = style
		if icon.Template() != (style != "color") {
			t.Fatalf("template mode %s", style)
		}
	}
	plain := Battery{Style: "macos", HidePercent: true}
	base := render(plain, "80%", false)
	if bytes.Equal(base, render(plain, "45%", false)) {
		t.Fatal("hiding percent froze the gauge")
	}
	if decode(base).Bounds().Dx() >= decode(render(Battery{Style: "macos"}, "80%", false)).Bounds().Dx() {
		t.Fatal("percent left an empty gap")
	}
	plug := plain
	plug.Plugged = true
	connected := render(plug, "80%", false)
	bolt := render(plain, "80%", true)
	if bytes.Equal(base, connected) || bytes.Equal(connected, bolt) || bytes.Equal(base, bolt) {
		t.Fatal("power transition reused stale image")
	}
	// Bitmap rows run down from the top, opposite AppKit's drawing coordinates.
	plugImage := decode(connected)
	for _, point := range []image.Point{{X: 24, Y: 6}, {X: 31, Y: 6}, {X: 28, Y: 29}} {
		if _, _, _, a := plugImage.At(point.X, point.Y).RGBA(); a < 0xd000 {
			t.Fatalf("plug missing at %v", point)
		}
	}
	yellow := Battery{Style: "macos", LowPower: true, HidePercent: true}
	if yellow.Template() {
		t.Fatal("macOS would discard the low power color")
	}
	r, g, b, a := decode(render(yellow, "80%", false)).At(16, 18).RGBA()
	if r <= b || g <= b || a == 0 {
		t.Fatal("expected a yellow fill")
	}
	if bytes.Equal(render(Battery{Style: "ios"}, "80%", false), render(Battery{Style: "ios", HidePercent: true}, "80%", false)) {
		t.Fatal("inset percentage did not change")
	}
}

package metrics

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func BenchmarkParseConnections(b *testing.B) {
	data := []byte(strings.Repeat("p123\x00cProcess\x00u501\x00f10\x00tIPv4\x00PTCP\x00n127.0.0.1:3456->127.0.0.1:443\x00TST=ESTABLISHED\x00\n", 1500))
	b.ResetTimer()
	for b.Loop() {
		rows, err := parseConnections(data)
		if err != nil || len(rows) != 1500 {
			b.Fatalf("parse: %v / %d rows", err, len(rows))
		}
	}
}

func BenchmarkParseAndAttachConnectionMetrics(b *testing.B) {
	var frame1, frame2 strings.Builder
	frame1.WriteString("time,,bytes_in,bytes_out,rtt_avg,\n12:00:00.123456,App.42,,,,\n")
	frame2.WriteString("time,,bytes_in,bytes_out,rtt_avg,\n12:00:01.123456,App.42,,,,\n")
	items := make([]Connection, 0, 500)
	for i := range 500 {
		port := 10000 + i
		if i%5 == 0 {
			fmt.Fprintf(&frame1, "12:00:00.123456,tcp6 fe80::1%%en0.%d<->fe80::2%%en0.443,%d,%d,6.75 ms,\n", port, i*100, i*50)
			fmt.Fprintf(&frame2, "12:00:01.123456,tcp6 fe80::1%%en0.%d<->fe80::2%%en0.443,%d,%d,7.25 ms,\n", port, i*100+400, i*50+200)
			items = append(items, Connection{
				PID: 42, Protocol: "TCP",
				Local:  fmt.Sprintf("[fe80:e::1]:%d", port),
				Remote: "[fe80:e::2]:443", State: "ESTABLISHED",
			})
		} else {
			fmt.Fprintf(&frame1, "12:00:00.123456,tcp4 127.0.0.1:%d<->127.0.0.1:443,%d,%d,6.75 ms,\n", port, i*100, i*50)
			fmt.Fprintf(&frame2, "12:00:01.123456,tcp4 127.0.0.1:%d<->127.0.0.1:443,%d,%d,7.25 ms,\n", port, i*100+400, i*50+200)
			items = append(items, Connection{
				PID: 42, Protocol: "TCP",
				Local:  fmt.Sprintf("127.0.0.1:%d", port),
				Remote: "127.0.0.1:443", State: "ESTABLISHED",
			})
		}
	}
	input := frame1.String() + frame2.String()
	b.ResetTimer()
	for b.Loop() {
		samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
		if err != nil {
			b.Fatal(err)
		}
		if len(samples.frame1) != 500 {
			b.Fatalf("got %d sockets", len(samples.frame1))
		}
		samples.attachAndRelease(items)
	}
}

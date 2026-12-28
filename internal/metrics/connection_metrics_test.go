package metrics

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

const trafficHeader = "time,,bytes_in,bytes_out,rtt_avg,\n"

func TestConnectionMetricsRTTFormats(t *testing.T) {
	for _, test := range []struct {
		text  string
		want  float64
		valid bool
	}{
		{"6.75 ms", 6.75, true},
		{"999.99 ms", 999.99, true},
		{"1000.00 m", 1000, true},
		{"1019.84 m", 1019.84, true},
		{"9999.99 m", 9999.99, true},
		{"6.75 m", 0, false},
		{"1019.84 s", 0, false},
		{"1019.84", 0, false},
		{"NaN ms", 0, false},
		{"+Inf ms", 0, false},
		{"-1.00 ms", 0, false},
	} {
		t.Run(test.text, func(t *testing.T) {
			row := "tcp4 127.0.0.1:5010<->127.0.0.1:80,"
			input := trafficHeader + "12:00:00.0,App.42,,,,\n12:00:00.0," + row + "100,50,6.75 ms,\n" +
				trafficHeader + "12:00:01.0,App.42,,,,\n12:00:01.0," + row + "300,100," + test.text + ",\n"
			samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
			if !test.valid {
				if err == nil {
					t.Fatal("accepted invalid RTT")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			items := []Connection{{PID: 42, Protocol: "TCP", Local: "127.0.0.1:5010", Remote: "127.0.0.1:80", State: "ESTABLISHED"}}
			attachConnectionMetrics(items, samples.frame1)
			m := items[0].Metrics
			if m == nil || m.RTT == nil || *m.RTT != test.want || m.Download == nil || *m.Download != 200 || m.Upload == nil || *m.Upload != 50 {
				t.Fatalf("RTT or traffic lost: %+v", m)
			}
		})
	}
}

func TestConnectionMetricsSkipsQUICFlowRows(t *testing.T) {
	// macOS 15 CI exposes QUIC flows alongside TCP/UDP sockets. They cannot
	// be matched to the lsof TCP/UDP rows, but must not discard other metrics.
	for _, flow := range []string{
		"quic4 192.168.64.19:50488<->17.248.192.28:443",
		"quic6 fe80::1%en0.50488<->fe80::2%en0.443",
	} {
		t.Run(flow[:5], func(t *testing.T) {
			input := trafficHeader + "12:00:00.0,App.42,9999,9999,,\n" +
				"12:00:00.0," + flow + ",9000,9000,5.00 ms,\n" +
				"12:00:00.0,tcp4 127.0.0.1:5010<->127.0.0.1:80,100,50,5.00 ms,\n" +
				trafficHeader + "12:00:01.0,App.42,9999,9999,,\n" +
				"12:00:01.0," + flow + ",9500,9500,6.00 ms,\n" +
				"12:00:01.0,tcp4 127.0.0.1:5010<->127.0.0.1:80,300,100,6.00 ms,\n"
			samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			key := connectionKey{42, "TCP", "127.0.0.1:5010", "127.0.0.1:80"}
			metrics, ok := samples.frame1[key]
			if !ok || len(samples.frame1) != 1 || metrics.Download == nil || *metrics.Download != 200 || metrics.Upload == nil || *metrics.Upload != 50 {
				t.Fatalf("QUIC flow changed TCP ownership or counters: %+v", samples.frame1)
			}
		})
	}
}

func TestConnectionMetricsSkipsUnresolvedUDPPlaceholder(t *testing.T) {
	frame := func(at, counters string) string {
		return trafficHeader + at + ",App.42,,,,\n" +
			at + ",udp? ?<->?,,,,\n" +
			at + ",udp4 *:5353<->*:*," + counters + ",,\n"
	}
	input := frame("12:00:00.0", "100,50") + frame("12:00:01.0", "300,100")
	samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	m := samples.frame1[connectionKey{42, "UDP", "*:5353", ""}]
	if len(samples.frame1) != 1 || m.Download == nil || *m.Download != 200 || m.Upload == nil || *m.Upload != 50 {
		t.Fatalf("lost UDP ownership or counters: %+v", samples.frame1)
	}
	bad := strings.ReplaceAll(input, "udp? ?<->?", "udp? malformed")
	if _, err := parseConnectionMetrics(strings.NewReader(bad), 10*time.Second); err == nil {
		t.Fatal("accepted a malformed label as a placeholder")
	}
}

func TestConnectionMetricsRatesAndOwnership(t *testing.T) {
	input := trafficHeader + "12:00:00.0,App.Helper.42,9999999,8888888,,\n" +
		"12:00:00.0,tcp4 127.0.0.1:5010<->127.0.0.1:80,100,50,5.25 ms,\n" +
		"12:00:00.0,udp4 *:5353<->*:*,0,0,,\n" + trafficHeader +
		"12:00:02.0,App.Helper.42,9999999,8888888,,\n" +
		"12:00:02.0,tcp4 127.0.0.1:5010<->127.0.0.1:80,500,150,6.75 ms,\n" +
		"12:00:02.0,udp4 *:5353<->*:*,0,0,,\n"
	samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	items := []Connection{
		{PID: 42, Protocol: "TCP", Local: "127.0.0.1:5010", Remote: "127.0.0.1:80", State: "ESTABLISHED"},
		{PID: 42, Protocol: "UDP", Local: "*:5353"},
		{PID: 99, Protocol: "TCP", Local: "127.0.0.1:5010", Remote: "127.0.0.1:80"},
		{PID: 42, Protocol: "TCP", Local: "*:80", State: "LISTEN"},
	}
	attachConnectionMetrics(items, samples.frame1)
	m := items[0].Metrics
	if m == nil || *m.Received != 500 || *m.Sent != 150 || *m.Download != 200 || *m.Upload != 50 || *m.RTT != 6.75 {
		t.Fatalf("wrong socket counters: %+v", m)
	}
	u := items[1].Metrics
	if u == nil || *u.Download != 0 || *u.Received != 0 || u.RTT != nil {
		t.Fatalf("zero is a measurement, UDP RTT is not: %+v", u)
	}
	if items[2].Metrics != nil || items[3].Metrics != nil {
		t.Fatal("attached traffic to another PID or listener")
	}
}

func TestConnectionMetricsBaselineResetAndMissing(t *testing.T) {
	for _, test := range []struct{ name, before, after string }{
		{"new socket", "", "100,200,0.00 ms,"},
		{"counter reset", "100,200,0.00 ms,", "1,2,0.00 ms,"},
		{"unavailable", ",,,", ",,,"},
	} {
		t.Run(test.name, func(t *testing.T) {
			row := "tcp4 127.0.0.1:5010<->127.0.0.1:80,"
			input := trafficHeader + "12:00:00.0,App.42,,,,\n"
			if test.before != "" {
				input += "12:00:00.0," + row + test.before + "\n"
			}
			input += trafficHeader + "12:00:01.0,App.42,,,,\n12:00:01.0," + row + test.after + "\n"
			samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
			if err != nil {
				t.Fatal(err)
			}
			for _, m := range samples.frame1 {
				if m.Download != nil || m.Upload != nil || m.RTT != nil {
					t.Fatalf("invented rates/RTT: %+v", m)
				}
			}
		})
	}
}

func TestConnectionMetricsIPv6AndMidnight(t *testing.T) {
	row := "tcp6 fe80::1%en0.5010<->fe80::2%en0.80,"
	input := trafficHeader + "23:59:59.5,App.42,,,,\n23:59:59.5," + row + "100,100,2.00 ms,\n" + trafficHeader + "00:00:00.5,App.42,,,,\n00:00:00.5," + row + "200,300,2.00 ms,\n"
	samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	items := []Connection{{PID: 42, Protocol: "TCP", Local: "[fe80:e::1]:5010", Remote: "[fe80:e::2]:80", State: "ESTABLISHED"}}
	attachConnectionMetrics(items, samples.frame1)
	if m := items[0].Metrics; m == nil || *m.Download != 100 || *m.Upload != 200 {
		t.Fatalf("IPv6/time rollover: %+v", m)
	}
	duplicates := append(items, items[0])
	duplicates[0].Metrics = nil
	duplicates[1].Metrics = nil
	attachConnectionMetrics(duplicates, samples.frame1)
	if duplicates[0].Metrics != nil || duplicates[1].Metrics != nil {
		t.Fatal("ambiguous lsof tuple was assigned traffic")
	}
	input = strings.ReplaceAll(input, row+"200,300,2.00 ms,\n", row+"200,300,2.00 ms,\n00:00:00.5,"+row+"200,300,2.00 ms,\n")
	samples, err = parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
	if err != nil || len(samples.frame1) != 0 {
		t.Fatalf("ambiguous nettop tuple: %+v %v", samples, err)
	}
}

func TestConnectionMetricsIPv6DuplicatesDoNotSuppressOtherSockets(t *testing.T) {
	// Alternate ambiguous and unique sockets across multiple map growths.
	var items []Connection
	samples := make(map[connectionKey]ConnectionMetrics)
	for port := 10000; port < 11000; port++ {
		c := Connection{PID: 42, Protocol: "TCP", Local: "[fe80:e::1]:" + strconv.Itoa(port), Remote: "[fe80:e::2]:80"}
		samples[keyForConnection(c)] = ConnectionMetrics{}
		items = append(items, c)
		if port%2 == 0 {
			items = append(items, c)
		}
	}
	attachConnectionMetrics(items, samples)
	for i, c := range items {
		if (c.Metrics != nil) != (i%3 == 2) {
			t.Fatalf("socket %s at index %d has metrics: %t", c.Local, i, c.Metrics != nil)
		}
	}
}

func TestConnectionMetricsRejectMalformedOutput(t *testing.T) {
	for _, input := range []string{"", trafficHeader, "time,,bytes_in,\n", trafficHeader + "bad,App.42,,,,\nbad,tcp4 x<->y,1,2,3 ms,\n", trafficHeader + "12:00:00.0,App.42,,,,\n12:00:00.0,tcp4 x<->y,-1,2,3 ms,\n"} {
		if _, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second); err == nil {
			t.Fatalf("accepted invalid CSV: %q", input)
		}
	}
}

func TestConnectionMetricsIndependentRatesAndClockChanges(t *testing.T) {
	frame := func(at, counters string) string {
		return trafficHeader + at + ",App.42,,,,\n" + at + ",tcp4 127.0.0.1:5010<->127.0.0.1:80," + counters + ",6.75 ms,\n"
	}
	for _, tc := range []struct {
		at, counters     string
		download, upload bool
	}{
		{"12:00:01.0", "300,", true, false},
		{"12:00:01.0", ",300", false, true},
		{"11:00:01.0", "300,300", false, false},
		{"13:00:01.0", "300,300", false, false},
	} {
		input := frame("12:00:00.0", "100,100") + frame(tc.at, tc.counters)
		samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		m := samples.frame1[connectionKey{42, "TCP", "127.0.0.1:5010", "127.0.0.1:80"}]
		if m.RTT == nil || (m.Download != nil) != tc.download || (m.Upload != nil) != tc.upload ||
			(m.Download != nil && *m.Download != 200) || (m.Upload != nil && *m.Upload != 200) {
			t.Errorf("wrong rate availability for %+v: %+v", tc, m)
		}
	}
}

func TestConnectionEndpointAndTimeFastPaths(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"127.0.0.1:443", "127.0.0.1:443"},
		{"0.0.0.0:0", "0.0.0.0:0"},
		{"255.255.255.255:65535", "255.255.255.255:65535"},
		{"*:5353", "*:5353"},
		{"[*]:5353", "*:5353"},
		{"*:*", ""},
		{"", ""},
		{"[::1]:443", "[::1]:443"},
		{"[fe80:e::1]:5010", "[fe80::1]:5010"},
	} {
		if got := connectionEndpoint(tc.in); got != tc.want {
			t.Errorf("connectionEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, in := range []string{
		"00:00:00",
		"12:34:56",
		"23:59:59.5",
		"12:00:00.123456",
		"12:00:00.1234567",
		"24:00:00",
		"12:60:00",
		"12:00:00.",
		"12:00:00.12x",
		"bad",
	} {
		got, err := parseNettopTime(in)
		ref, refErr := time.Parse("15:04:05.999999", in)
		if (err == nil) != (refErr == nil) {
			t.Errorf("parseNettopTime(%q) err=%v, time.Parse err=%v", in, err, refErr)
		} else if err == nil {
			want := time.Duration(ref.Hour())*time.Hour + time.Duration(ref.Minute())*time.Minute + time.Duration(ref.Second())*time.Second + time.Duration(ref.Nanosecond())
			if got != want {
				t.Errorf("parseNettopTime(%q) = %v, want %v", in, got, want)
			}
		}
	}
}

func TestConnectionMetricsPoolChecksBothFramesBeforeClearing(t *testing.T) {
	frame := trafficHeader + "12:00:00.0,App.42,,,,\n"
	var sockets strings.Builder
	for i := 0; i <= maxPooledSockets; i++ {
		sockets.WriteString("12:00:00.0,tcp4 127.0.0.1:" + strconv.Itoa(10000+i) + "<->127.0.0.1:443,100,50,4.0 ms,\n")
	}
	// The duplicate brings the remaining unique map back down to the pool limit.
	large := frame + sockets.String() + "12:00:00.0,tcp4 127.0.0.1:10000<->127.0.0.1:443,100,50,4.0 ms,\n"
	for _, tc := range []struct {
		input string
		reuse bool
	}{
		{frame + frame, true},
		{large + frame, false},
		{frame + large, false},
	} {
		samples, err := parseConnectionMetrics(strings.NewReader(tc.input), 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if samples.reusable() != tc.reuse {
			t.Fatalf("first frame %d, second frame %d, duplicates %d, want reuse %t",
				samples.firstCount, len(samples.frame1), len(samples.duplicates), tc.reuse)
		}
		samples.attachAndRelease(nil)
	}
}

func TestConnectionMetricsRowsSurviveLookupReuse(t *testing.T) {
	frame := func(at, n string) string {
		return trafficHeader + at + ",App.42,,,,\n" +
			at + ",tcp6 fe80::1%en0.5010<->fe80::2%en0.80," + n + ",50,5.50 ms,\n"
	}
	read := func(n string) *ConnectionMetrics {
		t.Helper()
		input := frame("12:00:00.0", "100") + frame("12:00:01.0", n)
		samples, err := parseConnectionMetrics(strings.NewReader(input), 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		rows := []Connection{{PID: 42, Protocol: "TCP", Local: "[fe80:e::1]:5010", Remote: "[fe80:e::2]:80", State: "ESTABLISHED"}}
		samples.attachAndRelease(rows)
		return rows[0].Metrics
	}
	first := read("150")
	second := read("300")
	if first == nil || first.Download == nil || *first.Download != 50 ||
		second == nil || second.Download == nil || *second.Download != 200 {
		t.Fatalf("recycled lookup leaked or overwrote a sample: first=%+v second=%+v", first, second)
	}
}

func TestConnectionMetricsPoolIsolationAndMultiFrame(t *testing.T) {
	firstInput := trafficHeader + "12:00:00.0,AppA.10,,,,\n" +
		"12:00:00.0,tcp4 10.0.0.1:5000<->10.0.0.2:443,100,200,4.50 ms,\n" +
		"12:00:00.0,tcp6 fe80::1%en0.5001<->fe80::2%en0.443,50,60,3.25 ms,\n" +
		trafficHeader + "12:00:01.0,AppA.10,,,,\n" +
		"12:00:01.0,tcp4 10.0.0.1:5000<->10.0.0.2:443,400,500,5.50 ms,\n" +
		"12:00:01.0,tcp6 fe80::1%en0.5001<->fe80::2%en0.443,150,260,6.25 ms,\n"
	secondInput := trafficHeader + "12:00:02.0,AppB.99,,,,\n" +
		"12:00:02.0,tcp4 192.168.1.9:6000<->192.168.1.1:80,999,888,9.99 ms,\n" +
		"12:00:02.0,tcp6 2001:db8::9.6001<->2001:db8::1.80,777,666,8.88 ms,\n" +
		trafficHeader + "12:00:03.0,AppB.99,,,,\n" +
		"12:00:03.0,tcp4 192.168.1.9:6000<->192.168.1.1:80,1999,1888,1.11 ms,\n" +
		"12:00:03.0,tcp6 2001:db8::9.6001<->2001:db8::1.80,1777,1666,2.22 ms,\n"

	first, err := parseConnectionMetrics(strings.NewReader(firstInput), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	firstItems := []Connection{
		{PID: 10, Protocol: "TCP", Local: "10.0.0.1:5000", Remote: "10.0.0.2:443", State: "ESTABLISHED"},
		{PID: 10, Protocol: "TCP", Local: "[fe80:e::1]:5001", Remote: "[fe80:e::2]:443", State: "ESTABLISHED"},
	}
	attachConnectionMetrics(firstItems, first.frame1)

	second, err := parseConnectionMetrics(strings.NewReader(secondInput), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	secondItems := []Connection{
		{PID: 99, Protocol: "TCP", Local: "192.168.1.9:6000", Remote: "192.168.1.1:80", State: "ESTABLISHED"},
		{PID: 99, Protocol: "TCP", Local: "[2001:db8::9]:6001", Remote: "[2001:db8::1]:80", State: "ESTABLISHED"},
	}
	attachConnectionMetrics(secondItems, second.frame1)

	// Reusing scratch buffers for the second call must never corrupt the first result or its keys.
	k4 := connectionKey{10, "TCP", "10.0.0.1:5000", "10.0.0.2:443"}
	k6 := connectionKey{10, "TCP", "[fe80::1]:5001", "[fe80::2]:443"}
	if m, ok := first.frame1[k4]; !ok || m.Download == nil || *m.Download != 300 || m.Upload == nil || *m.Upload != 300 || m.RTT == nil || *m.RTT != 5.5 {
		t.Fatalf("first IPv4 map entry corrupted after second parse: ok=%v m=%+v", ok, m)
	}
	if m, ok := first.frame1[k6]; !ok || m.Download == nil || *m.Download != 100 || m.Upload == nil || *m.Upload != 200 || m.RTT == nil || *m.RTT != 6.25 {
		t.Fatalf("first IPv6 map entry corrupted after second parse: ok=%v m=%+v", ok, m)
	}
	if firstItems[0].Metrics == nil || *firstItems[0].Metrics.Download != 300 || firstItems[1].Metrics == nil || *firstItems[1].Metrics.Upload != 200 {
		t.Fatalf("first attached metrics corrupted: %+v %+v", firstItems[0].Metrics, firstItems[1].Metrics)
	}
	if secondItems[0].Metrics == nil || *secondItems[0].Metrics.Download != 1000 || secondItems[1].Metrics == nil || *secondItems[1].Metrics.RTT != 2.22 {
		t.Fatalf("second attached metrics wrong: %+v %+v", secondItems[0].Metrics, secondItems[1].Metrics)
	}

	// Frame-1 duplicate discards baseline rates while preserving unique frame-2 totals and RTT.
	dupFrame1 := trafficHeader + "12:00:00.0,AppA.10,,,,\n" +
		"12:00:00.0,tcp4 10.0.0.1:5000<->10.0.0.2:443,100,200,4.50 ms,\n" +
		"12:00:00.0,tcp4 10.0.0.1:5000<->10.0.0.2:443,100,200,4.50 ms,\n" +
		trafficHeader + "12:00:01.0,AppA.10,,,,\n" +
		"12:00:01.0,tcp4 10.0.0.1:5000<->10.0.0.2:443,400,500,5.50 ms,\n"
	dupSamples, err := parseConnectionMetrics(strings.NewReader(dupFrame1), 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := dupSamples.frame1[k4]; !ok || m.Received == nil || *m.Received != 400 || m.Download != nil || m.Upload != nil || m.RTT == nil || *m.RTT != 5.5 {
		t.Fatalf("frame-1 duplicate should drop rates while keeping totals/RTT: ok=%v m=%+v", ok, m)
	}

	// Three snapshots must be rejected.
	threeFrames := firstInput + trafficHeader + "12:00:02.0,AppA.10,,,,\n12:00:02.0,tcp4 10.0.0.1:5000<->10.0.0.2:443,700,800,5.50 ms,\n"
	if _, err := parseConnectionMetrics(strings.NewReader(threeFrames), 10*time.Second); err == nil {
		t.Fatal("accepted three nettop snapshots")
	}
}

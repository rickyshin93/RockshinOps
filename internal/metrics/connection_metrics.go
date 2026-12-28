package metrics

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"
)

type connectionKey struct {
	pid                     int
	protocol, local, remote string
}

type connectionSample struct {
	received, sent       uint64
	hasReceived, hasSent bool
	rtt                  float64
	hasRTT               bool
	at                   time.Duration
}

type connectionMetricBacking struct {
	received, sent     uint64
	download, upload   float64
	rtt                float64
}

func isCanonicalIPv4(s string) bool {
	if len(s) < 7 || len(s) > 15 {
		return false
	}
	dots := 0
	partLen := 0
	val := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '.' {
			if partLen == 0 || dots == 3 {
				return false
			}
			dots++
			partLen = 0
			val = 0
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
		if partLen == 1 && val == 0 {
			return false
		}
		val = val*10 + int(c-'0')
		partLen++
		if val > 255 {
			return false
		}
	}
	return dots == 3 && partLen > 0
}

// lsof exposes KAME's embedded IPv6 scope, while nettop uses a zone name.
// Drop the scope for matching; duplicate tuples are excluded rather than guessed.
func connectionEndpoint(endpoint string) string {
	host, port, found := strings.Cut(endpoint, "]:")
	if found {
		host = strings.TrimPrefix(host, "[")
	} else {
		i := strings.LastIndexByte(endpoint, ':')
		if i < 0 {
			return endpoint
		}
		host, port = endpoint[:i], endpoint[i+1:]
		if host == "*" {
			if port == "*" {
				return ""
			}
			return endpoint
		}
		if isCanonicalIPv4(host) {
			return endpoint
		}
	}
	return connectionEndpointHostPort(host, port)
}

func appendEndpointHostPort(buf []byte, host, port string) ([]byte, string, bool) {
	if host == "*" && port == "*" {
		return buf, "", true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.WithZone("")
		if addr.Is6() {
			if addr.IsLinkLocalUnicast() {
				bytes := addr.As16()
				bytes[2], bytes[3] = 0, 0
				addr = netip.AddrFrom16(bytes)
			}
			buf = append(buf, '[')
			buf = addr.AppendTo(buf)
			buf = append(buf, ']', ':')
			buf = append(buf, port...)
			return buf, "", false
		}
		buf = addr.AppendTo(buf)
		buf = append(buf, ':')
		buf = append(buf, port...)
		return buf, "", false
	}
	return buf, net.JoinHostPort(host, port), true
}

func connectionEndpointHostPort(host, port string) string {
	var stack [96]byte
	buf, exact, ok := appendEndpointHostPort(stack[:0], host, port)
	if ok {
		return exact
	}
	return string(buf)
}

func connectionEndpointWithBuf(endpoint string, buf []byte) (string, []byte, bool) {
	host, port, found := strings.Cut(endpoint, "]:")
	if found {
		host = strings.TrimPrefix(host, "[")
	} else {
		i := strings.LastIndexByte(endpoint, ':')
		if i < 0 {
			return endpoint, buf, true
		}
		host, port = endpoint[:i], endpoint[i+1:]
		if host == "*" {
			if port == "*" {
				return "", buf, true
			}
			return endpoint, buf, true
		}
		if isCanonicalIPv4(host) {
			return endpoint, buf, true
		}
	}
	out, exact, ok := appendEndpointHostPort(buf[:0], host, port)
	if ok {
		return exact, out, true
	}
	return "", out, false
}

func parseASCIIUint(s string) (uint64, bool) {
	if len(s) == 0 || len(s) > 20 {
		return 0, false
	}
	var n uint64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		d := uint64(c - '0')
		if n > (math.MaxUint64-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

func parseNettopPID(s string) (int, bool) {
	if len(s) == 0 || len(s) > 10 {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

func trimASCII(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

func splitCSVLineFast(line string, fields []string) ([]string, error) {
	if strings.IndexByte(line, '"') >= 0 {
		r := csv.NewReader(strings.NewReader(line))
		r.FieldsPerRecord = -1
		return r.Read()
	}
	out := fields[:0]
	for {
		idx := strings.IndexByte(line, ',')
		if idx < 0 {
			out = append(out, line)
			return out, nil
		}
		out = append(out, line[:idx])
		line = line[idx+1:]
	}
}

func parse2Digits(a, b byte) (int, bool) {
	if a < '0' || a > '9' || b < '0' || b > '9' {
		return 0, false
	}
	return int(a-'0')*10 + int(b-'0'), true
}

func parseNettopTime(s string) (time.Duration, error) {
	if len(s) >= 8 && s[2] == ':' && s[5] == ':' {
		h, ok1 := parse2Digits(s[0], s[1])
		m, ok2 := parse2Digits(s[3], s[4])
		sec, ok3 := parse2Digits(s[6], s[7])
		if ok1 && ok2 && ok3 && h < 24 && m < 60 && sec < 60 {
			base := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec)*time.Second
			if len(s) == 8 {
				return base, nil
			}
			if s[8] == '.' && len(s) >= 10 && len(s) <= 15 {
				var frac int64
				scale := int64(time.Second)
				ok := true
				for i := 9; i < len(s); i++ {
					c := s[i]
					if c < '0' || c > '9' {
						ok = false
						break
					}
					scale /= 10
					frac += int64(c-'0') * scale
				}
				if ok {
					return base + time.Duration(frac), nil
				}
			}
		}
	}
	t, err := time.Parse("15:04:05.999999", s)
	if err != nil {
		return 0, err
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond()), nil
}

func keyForConnection(c Connection) connectionKey {
	return connectionKey{c.PID, c.Protocol, connectionEndpoint(c.Local), connectionEndpoint(c.Remote)}
}

type nettopParseScratch struct {
	buf        bytes.Buffer
	frame0     map[connectionKey]connectionSample
	frame1     map[connectionKey]ConnectionMetrics
	firstCount int
	duplicates map[connectionKey]bool
	arena      []byte
}

var nettopParsePool = sync.Pool{
	New: func() any {
		return &nettopParseScratch{
			frame0: make(map[connectionKey]connectionSample, 128),
		}
	},
}

type attachScratch struct {
	matched map[connectionKey]int
	arena   []byte
	hitItem []int
}

var attachScratchPool = sync.Pool{
	New: func() any {
		return &attachScratch{
			matched: make(map[connectionKey]int, 128),
		}
	},
}

// allocArenaString appends s into an immutable chunked arena without ever
// invalidating strings sliced from earlier chunks.
func allocArenaString(arena *[]byte, s string, chunkCap int) string {
	if len(s) == 0 {
		return ""
	}
	b := *arena
	if len(b)+len(s) > cap(b) {
		nextCap := max(chunkCap, len(s))
		b = make([]byte, 0, nextCap)
	}
	start := len(b)
	b = append(b, s...)
	*arena = b
	return unsafe.String(&b[start], len(s))
}

func allocMetricBacking(chunk *[]connectionMetricBacking, chunkCap int) *connectionMetricBacking {
	c := *chunk
	if len(c) == cap(c) {
		c = make([]connectionMetricBacking, 0, max(chunkCap, 64))
	}
	c = c[:len(c)+1]
	*chunk = c
	return &c[len(c)-1]
}

const maxPooledSockets = 16384

func (s *nettopParseScratch) reusable() bool {
	// Duplicate sockets are removed from their frame but still occupy map capacity.
	return s.buf.Cap() <= 4<<20 && s.firstCount <= maxPooledSockets && len(s.frame1)+len(s.duplicates) <= maxPooledSockets
}

func (s *nettopParseScratch) attachAndRelease(items []Connection) {
	attachConnectionMetrics(items, s.frame1)
	if !s.reusable() {
		return
	}
	// Attached rows own their metrics. Reuse only the two lookup tables and parser buffers.
	clear(s.frame0)
	clear(s.frame1)
	clear(s.duplicates)
	s.buf.Reset()
	s.arena = s.arena[:0]
	if cap(s.arena) > 1<<20 {
		s.arena = nil
	}
	nettopParsePool.Put(s)
}

func parseConnectionMetrics(reader io.Reader, timeout time.Duration) (*nettopParseScratch, error) {
	scratch := nettopParsePool.Get().(*nettopParseScratch)
	if _, err := scratch.buf.ReadFrom(reader); err != nil {
		return nil, err
	}
	data := scratch.buf.Bytes()
	text := unsafe.String(unsafe.SliceData(data), len(data))

	frameCount := 0
	var result map[connectionKey]ConnectionMetrics
	var resultArena []byte
	var backingChunk []connectionMetricBacking
	resultChunkCap := 64
	frame0 := scratch.frame0
	var duplicates map[connectionKey]bool
	timeCol, inCol, outCol, rttCol := -1, -1, -1, -1
	maxCol := -1
	pid := 0
	var fieldBuf [16]string
	var localBuf [96]byte
	var remoteBuf [96]byte
	// Avoid reading empty trailing lines, matching encoding/csv semantics.
	for len(text) > 0 {
		nl := strings.IndexByte(text, '\n')
		var line string
		if nl < 0 {
			line = text
			text = ""
		} else {
			line = text[:nl]
			text = text[nl+1:]
		}
		if len(line) > 0 && line[len(line)-1] == '\r' {
			line = line[:len(line)-1]
		}
		if len(line) == 0 {
			continue
		}
		row, err := splitCSVLineFast(line, fieldBuf[:0])
		if err != nil {
			return nil, err
		}
		if len(row) == 0 {
			continue
		}
		if row[0] == "time" {
			timeCol, inCol, outCol, rttCol = -1, -1, -1, -1
			for i, name := range row {
				switch name {
				case "time":
					timeCol = i
				case "bytes_in":
					inCol = i
				case "bytes_out":
					outCol = i
				case "rtt_avg":
					rttCol = i
				}
			}
			for _, col := range []struct {
				name string
				idx  int
			}{{"time", timeCol}, {"bytes_in", inCol}, {"bytes_out", outCol}, {"rtt_avg", rttCol}} {
				if col.idx < 0 {
					return nil, fmt.Errorf("nettop: missing column %s", col.name)
				}
			}
			if len(row) < 2 || row[1] != "" {
				return nil, fmt.Errorf("nettop: missing socket column")
			}
			maxCol = max(timeCol, max(inCol, max(outCol, rttCol)))
			frameCount++
			if frameCount == 2 {
				scratch.firstCount = len(frame0) + len(duplicates)
				clear(duplicates)
				capHint := max(len(frame0), 64)
				if scratch.frame1 == nil {
					scratch.frame1 = make(map[connectionKey]ConnectionMetrics, capHint)
				}
				result = scratch.frame1
				resultChunkCap = capHint + 16
				resultArena = make([]byte, 0, capHint*40)
				backingChunk = make([]connectionMetricBacking, 0, resultChunkCap)
			}
			pid = 0
			continue
		}
		if frameCount == 0 || len(row) < 2 {
			return nil, fmt.Errorf("nettop: missing header or socket")
		}
		label := row[1]
		kind, endpoints, socket := strings.Cut(label, " ")
		// QUIC flows and macOS 15's unresolved UDP placeholder have no matching lsof socket.
		if kind == "quic4" || kind == "quic6" || label == "udp? ?<->?" {
			continue
		}
		if !socket || (kind != "tcp4" && kind != "tcp6" && kind != "udp4" && kind != "udp6") {
			i := strings.LastIndexByte(label, '.')
			if i < 0 {
				return nil, fmt.Errorf("nettop: invalid process %q", label)
			}
			if parsed, ok := parseNettopPID(label[i+1:]); ok {
				pid = parsed
			} else {
				pid, err = strconv.Atoi(label[i+1:])
				if err != nil {
					return nil, fmt.Errorf("nettop: invalid process label %q: %w", label, err)
				}
			}
			continue // Never apply per-process totals to individual sockets.
		}
		if pid <= 0 {
			return nil, fmt.Errorf("nettop: socket without process")
		}
		if frameCount > 2 {
			continue
		}
		local, remote, ok := strings.Cut(endpoints, "<->")
		if !ok {
			return nil, fmt.Errorf("nettop: invalid endpoints %q", endpoints)
		}
		var normLocal, normRemote string
		var localFromBuf, remoteFromBuf bool
		if kind[len(kind)-1] == '6' {
			li := strings.LastIndexByte(local, '.')
			if li < 0 {
				return nil, fmt.Errorf("nettop: invalid IPv6 endpoint %q", local)
			}
			ri := strings.LastIndexByte(remote, '.')
			if ri < 0 {
				return nil, fmt.Errorf("nettop: invalid IPv6 endpoint %q", remote)
			}
			lb, exactL, okL := appendEndpointHostPort(localBuf[:0], local[:li], local[li+1:])
			if okL {
				normLocal = exactL
			} else {
				normLocal = unsafe.String(unsafe.SliceData(lb), len(lb))
				localFromBuf = true
			}
			rb, exactR, okR := appendEndpointHostPort(remoteBuf[:0], remote[:ri], remote[ri+1:])
			if okR {
				normRemote = exactR
			} else {
				normRemote = unsafe.String(unsafe.SliceData(rb), len(rb))
				remoteFromBuf = true
			}
		} else {
			if exactL, lb, okL := connectionEndpointWithBuf(local, localBuf[:0]); okL {
				normLocal = exactL
			} else {
				normLocal = unsafe.String(unsafe.SliceData(lb), len(lb))
				localFromBuf = true
			}
			if exactR, rb, okR := connectionEndpointWithBuf(remote, remoteBuf[:0]); okR {
				normRemote = exactR
			} else {
				normRemote = unsafe.String(unsafe.SliceData(rb), len(rb))
				remoteFromBuf = true
			}
		}
		proto := "TCP"
		if kind[0] == 'u' {
			proto = "UDP"
		}
		probeKey := connectionKey{pid, proto, normLocal, normRemote}
		if duplicates != nil && duplicates[probeKey] {
			continue
		}
		if frameCount == 1 {
			if _, exists := frame0[probeKey]; exists {
				delete(frame0, probeKey)
				if duplicates == nil {
					if scratch.duplicates == nil {
						scratch.duplicates = make(map[connectionKey]bool, 8)
					}
					duplicates = scratch.duplicates
				}
				dupKey := probeKey
				if localFromBuf {
					dupKey.local = allocArenaString(&scratch.arena, normLocal, 4096)
				}
				if remoteFromBuf {
					dupKey.remote = allocArenaString(&scratch.arena, normRemote, 4096)
				}
				duplicates[dupKey] = true
				continue
			}
		} else {
			if _, exists := result[probeKey]; exists {
				delete(result, probeKey)
				if duplicates == nil {
					if scratch.duplicates == nil {
						scratch.duplicates = make(map[connectionKey]bool, 8)
					}
					duplicates = scratch.duplicates
				}
				dupKey := probeKey
				if localFromBuf {
					dupKey.local = allocArenaString(&scratch.arena, normLocal, 4096)
				}
				if remoteFromBuf {
					dupKey.remote = allocArenaString(&scratch.arena, normRemote, 4096)
				}
				duplicates[dupKey] = true
				continue
			}
		}
		if maxCol >= len(row) {
			return nil, fmt.Errorf("nettop: truncated row")
		}
		var sample connectionSample
		stamp := trimASCII(row[timeCol])
		if sample.at, err = parseNettopTime(stamp); err != nil {
			return nil, err
		}
		if field := trimASCII(row[inCol]); field != "" {
			n, ok := parseASCIIUint(field)
			if !ok {
				n, err = strconv.ParseUint(field, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("nettop: invalid bytes_in: %w", err)
				}
			}
			sample.received, sample.hasReceived = n, true
		}
		if field := trimASCII(row[outCol]); field != "" {
			n, ok := parseASCIIUint(field)
			if !ok {
				n, err = strconv.ParseUint(field, 10, 64)
				if err != nil {
					return nil, fmt.Errorf("nettop: invalid bytes_out: %w", err)
				}
			}
			sample.sent, sample.hasSent = n, true
		}
		if field := trimASCII(row[rttCol]); field != "" {
			number, unitOK := strings.CutSuffix(field, " ms")
			// nettop truncates the RTT field to nine characters, even in CSV mode.
			if !unitOK && len(field) == 9 {
				number, unitOK = strings.CutSuffix(field, " m")
			}
			ms, err := strconv.ParseFloat(number, 64)
			if !unitOK || err != nil || math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 {
				return nil, fmt.Errorf("nettop: invalid RTT %q", field)
			}
			// A zero RTT can mean no RTT sample in this interval.
			if ms > 0 && proto == "TCP" && normRemote != "" {
				sample.rtt, sample.hasRTT = ms, true
			}
		}
		if frameCount == 1 {
			key := probeKey
			if localFromBuf {
				key.local = allocArenaString(&scratch.arena, normLocal, 4096)
			}
			if remoteFromBuf {
				key.remote = allocArenaString(&scratch.arena, normRemote, 4096)
			}
			frame0[key] = sample
			continue
		}
		b := allocMetricBacking(&backingChunk, resultChunkCap)
		var metrics ConnectionMetrics
		if sample.hasReceived {
			b.received = sample.received
			metrics.Received = &b.received
		}
		if sample.hasSent {
			b.sent = sample.sent
			metrics.Sent = &b.sent
		}
		if sample.hasRTT {
			b.rtt = sample.rtt
			metrics.RTT = &b.rtt
		}
		if previous, ok := frame0[probeKey]; ok {
			elapsed := sample.at - previous.at
			if elapsed < 0 {
				elapsed += 24 * time.Hour
			}
			// A wall-clock jump can look like a midnight rollover. The two
			// snapshots cannot be farther apart than the command timeout.
			if elapsed > 0 && elapsed <= timeout {
				secs := elapsed.Seconds()
				if previous.hasReceived && sample.hasReceived && sample.received >= previous.received {
					b.download = float64(sample.received-previous.received) / secs
					metrics.Download = &b.download
				}
				if previous.hasSent && sample.hasSent && sample.sent >= previous.sent {
					b.upload = float64(sample.sent-previous.sent) / secs
					metrics.Upload = &b.upload
				}
			}
		}
		ownedKey := connectionKey{
			pid:      pid,
			protocol: proto,
			local:    allocArenaString(&resultArena, normLocal, resultChunkCap*40),
			remote:   allocArenaString(&resultArena, normRemote, resultChunkCap*40),
		}
		result[ownedKey] = metrics
	}
	if frameCount != 2 {
		return nil, fmt.Errorf("nettop: expected two snapshots, got %d", frameCount)
	}
	return scratch, nil
}

func attachConnectionMetrics(items []Connection, samples map[connectionKey]ConnectionMetrics) {
	if len(samples) == 0 || len(items) == 0 {
		return
	}
	scratch := attachScratchPool.Get().(*attachScratch)
	clear(scratch.matched)
	scratch.arena = scratch.arena[:0]
	scratch.hitItem = scratch.hitItem[:0]
	defer func() {
		clear(scratch.matched)
		scratch.arena = scratch.arena[:0]
		scratch.hitItem = scratch.hitItem[:0]
		if cap(scratch.arena) <= 1<<20 && cap(scratch.hitItem) <= maxPooledSockets {
			attachScratchPool.Put(scratch)
		}
	}()

	matched := scratch.matched
	attached := make([]ConnectionMetrics, 0, min(len(items), len(samples)))
	hitItem := scratch.hitItem
	var localBuf [96]byte
	var remoteBuf [96]byte
	for i := range items {
		c := &items[i]
		local, lb, okL := connectionEndpointWithBuf(c.Local, localBuf[:0])
		if !okL {
			local = unsafe.String(unsafe.SliceData(lb), len(lb))
		}
		remote, rb, okR := connectionEndpointWithBuf(c.Remote, remoteBuf[:0])
		if !okR {
			remote = unsafe.String(unsafe.SliceData(rb), len(rb))
		}
		probeKey := connectionKey{c.PID, c.Protocol, local, remote}
		m, ok := samples[probeKey]
		if !ok {
			continue
		}
		if prevHit, dup := matched[probeKey]; dup {
			// Keep the owned key. Assigning probeKey would retain mutable IPv6 buffers.
			hitItem[prevHit] = -1
			continue
		}
		key := probeKey
		if !okL {
			key.local = allocArenaString(&scratch.arena, local, 4096)
		}
		if !okR {
			key.remote = allocArenaString(&scratch.arena, remote, 4096)
		}
		if c.State != "ESTABLISHED" {
			m.RTT = nil
		}
		matched[key] = len(attached)
		attached = append(attached, m)
		hitItem = append(hitItem, i)
	}
	scratch.hitItem = hitItem
	for k, idx := range hitItem {
		if idx >= 0 {
			items[idx].Metrics = &attached[k]
		}
	}
}

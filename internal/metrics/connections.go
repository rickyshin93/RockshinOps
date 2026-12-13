package metrics

import (
	"context"
	"fmt"
	"strings"
	"time"

	"rockshinops/internal/localization"
)

type ConnectionMetrics struct {
	Received *uint64  `json:"received"`
	Sent     *uint64  `json:"sent"`
	Download *float64 `json:"download"`
	Upload   *float64 `json:"upload"`
	RTT      *float64 `json:"rtt"`
}

type Connection struct {
	Metrics         *ConnectionMetrics `json:"metrics,omitempty"`
	PID             int                `json:"pid"`
	Process         string             `json:"process"`
	ProcessIdentity string             `json:"processIdentity,omitempty"`
	UserID          string             `json:"userId"`
	Protocol        string             `json:"protocol"`
	Family          string             `json:"family"`
	Local           string             `json:"local"`
	Remote          string             `json:"remote"`
	State           string             `json:"state"`
}

type Connections struct {
	Items     []Connection `json:"items"`
	UpdatedAt time.Time    `json:"updatedAt"`
	Warning   string       `json:"warning"`
}

func ReadConnections(ctx context.Context, timeout, interval time.Duration) (Connections, error) {
	return readConnections(ctx, timeout, interval)
}

// BindProcesses keeps each socket tied to its sampled owner across process
// refreshes. Closing a port separately requires a verified TCP listener.
func (c Connections) BindProcesses(before ProcessList) {
	c.bindProcesses(before, false)
}

// BindListeners restricts launcher actions to listening TCP sockets.
func (c Connections) BindListeners(before ProcessList) {
	c.bindProcesses(before, true)
}

func (c Connections) bindProcesses(before ProcessList, listenersOnly bool) {
	if before.Error != "" {
		return
	}
	identities := make(map[int]string, len(before.Items))
	for _, process := range before.Items {
		if process.Identity != "0" {
			identities[process.PID] = process.Identity
		}
	}
	for i := range c.Items {
		if !listenersOnly || (c.Items[i].Protocol == "TCP" && c.Items[i].State == "LISTEN") {
			c.Items[i].ProcessIdentity = identities[c.Items[i].PID]
		}
	}
}

func parseConnections(data []byte) ([]Connection, error) {
	items := make([]Connection, 0, len(data)/64)
	var process, file Connection
	hasFile := false
	flush := func() {
		if hasFile && file.Protocol != "" && file.Local != "" {
			items = append(items, file)
		}
		hasFile = false
	}
	rest := string(data)
	for len(rest) > 0 {
		var field string
		if sep := strings.IndexByte(rest, 0); sep >= 0 {
			field = rest[:sep]
			rest = rest[sep+1:]
		} else {
			field = rest
			rest = ""
		}
		for len(field) > 0 && field[0] == '\n' {
			field = field[1:]
		}
		if len(field) < 1 {
			continue
		}
		raw := field[1:]
		switch field[0] {
		case 'p':
			flush()
			pid, ok := parseASCIIInt(raw)
			if !ok {
				return nil, fmt.Errorf(localization.T("lsof 返回了无效 PID：%q"), raw)
			}
			process = Connection{PID: pid}
		case 'c':
			process.Process = raw
		case 'u':
			process.UserID = internCommonUserID(raw)
		case 'f':
			flush()
			file = process
			hasFile = true
		case 't':
			file.Family = internFamily(raw)
		case 'P':
			file.Protocol = internProtocol(raw)
		case 'n':
			if local, remote, ok := strings.Cut(raw, "->"); ok {
				file.Local = local
				file.Remote = remote
			} else {
				file.Local = raw
				file.Remote = ""
			}
		case 'T':
			if len(raw) > 3 && raw[0] == 'S' && raw[1] == 'T' && raw[2] == '=' {
				file.State = internState(raw[3:])
			}
		}
	}
	flush()
	return items, nil
}

func parseASCIIInt(s string) (int, bool) {
	if len(s) == 0 {
		return 0, false
	}
	neg := false
	if s[0] == '-' {
		neg = true
		s = s[1:]
		if len(s) == 0 {
			return 0, false
		}
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if neg {
		n = -n
	}
	return n, true
}

func internProtocol(s string) string {
	switch s {
	case "TCP":
		return "TCP"
	case "UDP":
		return "UDP"
	default:
		return s
	}
}

func internFamily(s string) string {
	switch s {
	case "IPv4":
		return "IPv4"
	case "IPv6":
		return "IPv6"
	default:
		return s
	}
}

func internState(s string) string {
	switch s {
	case "ESTABLISHED":
		return "ESTABLISHED"
	case "LISTEN":
		return "LISTEN"
	case "CLOSE_WAIT":
		return "CLOSE_WAIT"
	case "TIME_WAIT":
		return "TIME_WAIT"
	case "SYN_SENT":
		return "SYN_SENT"
	case "SYN_RCVD":
		return "SYN_RCVD"
	case "FIN_WAIT_1":
		return "FIN_WAIT_1"
	case "FIN_WAIT_2":
		return "FIN_WAIT_2"
	case "CLOSED":
		return "CLOSED"
	case "CLOSING":
		return "CLOSING"
	case "LAST_ACK":
		return "LAST_ACK"
	default:
		return s
	}
}

func internCommonUserID(s string) string {
	switch s {
	case "0":
		return "0"
	case "501":
		return "501"
	case "502":
		return "502"
	default:
		return s
	}
}

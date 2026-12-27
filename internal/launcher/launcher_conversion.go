package launcher

import (
	"encoding/base64"
	"fmt"
	"math"
	"math/big"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"rockshinops/internal/localization"
)

var (
	unixInput  = regexp.MustCompile(`^-?([0-9]{10}|[0-9]{13})$`)
	radixInput = regexp.MustCompile(`(?i)^([+-]?(?:0[xob])?[0-9a-f]+)\s*(?:to|in|->|转)\s*(bin|oct|dec|hex|2|8|10|16)$`)
	unitInput  = regexp.MustCompile(`(?i)^([+-]?(?:[0-9]*\.)?[0-9]+)\s*([a-z°]+)(\s*(?:to|in|->|转)\s*)([a-z°]+)$`)
)

var radices = map[string]int{"bin": 2, "oct": 8, "dec": 10, "hex": 16, "2": 2, "8": 8, "10": 10, "16": 16}

type conversionUnit struct {
	family string
	scale  float64
}

var conversionUnits = map[string]conversionUnit{
	"mm": {"length", .001}, "cm": {"length", .01}, "m": {"length", 1}, "km": {"length", 1000},
	"in": {"length", .0254}, "ft": {"length", .3048}, "yd": {"length", .9144}, "mi": {"length", 1609.344},
	"mg": {"mass", .001}, "g": {"mass", 1}, "kg": {"mass", 1000}, "lb": {"mass", 453.59237}, "oz": {"mass", 28.349523125},
	"ns": {"time", 1e-9}, "us": {"time", 1e-6}, "ms": {"time", .001}, "s": {"time", 1}, "min": {"time", 60}, "h": {"time", 3600}, "d": {"time", 86400},
	"b": {"bytes", 1}, "kb": {"bytes", 1e3}, "mb": {"bytes", 1e6}, "gb": {"bytes", 1e9}, "tb": {"bytes", 1e12},
	"kib": {"bytes", 1 << 10}, "mib": {"bytes", 1 << 20}, "gib": {"bytes", 1 << 30}, "tib": {"bytes", 1 << 40},
	"c": {"temp", 1}, "f": {"temp", 1},
}

func conversion(value, label string) LauncherResult {
	return LauncherResult{Kind: "conversion", Title: value, Subtitle: label}
}

// Conversion titles are the exact clipboard values. Keep units and zones in the label.
func launcherConversions(input string, now time.Time) ([]LauncherResult, string) {
	t := localization.T
	q := strings.TrimSpace(input)
	lower := strings.ToLower(q)
	if lower == "now" || q == "现在" {
		return []LauncherResult{
			conversion(strconv.FormatInt(now.Unix(), 10), t("Unix 时间戳（秒）")),
			conversion(strconv.FormatInt(now.UnixMilli(), 10), t("Unix 时间戳（毫秒）")),
		}, ""
	}
	if unixInput.MatchString(q) {
		n, _ := strconv.ParseInt(q, 10, 64)
		instant, layout := time.Unix(n, 0), "2006-01-02 15:04:05"
		if len(strings.TrimPrefix(q, "-")) == 13 {
			instant, layout = time.UnixMilli(n), layout+".000"
		}
		local := instant.In(now.Location())
		return []LauncherResult{conversion(local.Format(layout), t("本地时间")+" · "+local.Format("MST -07:00")),
			conversion(instant.UTC().Format(layout), "UTC")}, ""
	}
	if cmd, payload, ok := strings.Cut(strings.TrimLeft(input, " \t"), " "); ok {
		cmd = strings.ToLower(cmd)
		switch cmd {
		case "base64", "b64", "base64encode", "base64decode", "unbase64", "b64d", "url", "urlencode", "urldecode", "unurl":
			isURL := strings.Contains(cmd, "url")
			decode := strings.HasPrefix(cmd, "un") || strings.HasSuffix(cmd, "decode") || cmd == "b64d"
			if cmd == "base64" || cmd == "b64" || cmd == "url" {
				verb, rest, _ := strings.Cut(payload, " ")
				switch strings.ToLower(verb) {
				case "encode", "编码":
					payload = rest
				case "decode", "解码":
					payload, decode = rest, true
				}
			}
			if decode && !isURL {
				payload = strings.TrimRight(payload, "\r\n")
			}
			if payload == "" {
				return nil, t("请输入要转换的内容。")
			}
			var value, label string
			var err error
			switch {
			case isURL && decode:
				label = t("URL 解码")
				value, err = url.QueryUnescape(payload)
			case isURL:
				label = t("URL 编码")
				value = strings.ReplaceAll(url.QueryEscape(payload), "+", "%20")
			case decode:
				label = t("Base64 解码")
				encoding := base64.StdEncoding
				if !strings.HasSuffix(payload, "=") {
					encoding = base64.RawStdEncoding
				}
				var data []byte
				data, err = encoding.Strict().DecodeString(payload)
				value = string(data)
			default:
				label = t("Base64 编码")
				value = base64.StdEncoding.EncodeToString([]byte(payload))
			}
			if err != nil || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
				return nil, t("无法解码，请检查编码和 UTF-8 文本。")
			}
			return []LauncherResult{conversion(value, label)}, ""
		}
	}
	source, base := lower, 0
	if m := radixInput.FindStringSubmatch(lower); m != nil {
		source, base = m[1], radices[m[2]]
	} else if cmd, n, ok := strings.Cut(lower, " "); ok && (cmd == "hex" || cmd == "bin" || cmd == "oct" || cmd == "dec") {
		source, base = strings.TrimSpace(n), radices[cmd]
	}
	unsigned := strings.TrimLeft(source, "+-")
	prefixed := strings.HasPrefix(unsigned, "0x") || strings.HasPrefix(unsigned, "0b") || strings.HasPrefix(unsigned, "0o")
	if base != 0 || prefixed {
		from := 10
		if prefixed {
			from = 0
		}
		number, ok := new(big.Int).SetString(source, from)
		if ok {
			var out []LauncherResult
			for _, b := range []int{10, 16, 2, 8} {
				if base != 0 && b != base {
					continue
				}
				value := number.Text(b)
				if b == 16 {
					value = strings.ToUpper(value)
				}
				out = append(out, conversion(value, fmt.Sprintf(t("%d 进制"), b)))
			}
			return out, ""
		}
	}
	if m := unitInput.FindStringSubmatch(q); m != nil {
		from, a := parseUnit(m[2])
		to, b := parseUnit(m[4])
		// An embedded "in" or "to" in a search term like "1minute" is
		// only an operator when both adjacent units are recognized.
		if (a.family == "" && b.family == "") || ((a.family == "" || b.family == "") && (strings.EqualFold(m[3], "in") || strings.EqualFold(m[3], "to"))) {
			return nil, ""
		}
		if a.family != b.family {
			return nil, t("请使用同一类型的单位。")
		}
		v, _ := new(big.Rat).SetString(m[1])
		if a.family == "temp" && from != to {
			offset := big.NewRat(32, 1)
			if from == "c" {
				v.Mul(v, big.NewRat(9, 5)).Add(v, offset)
			} else {
				v.Sub(v, offset).Mul(v, big.NewRat(5, 9))
			}
		} else {
			v.Mul(v, a.factor()).Quo(v, b.factor())
		}
		result := conversion("", m[1]+" "+m[2]+" → "+m[4])
		if digits, exact := v.FloatPrec(); exact {
			result.Title = v.FloatString(digits)
		} else {
			rounded, _ := v.Float64()
			if math.IsInf(rounded, 0) || rounded == 0 {
				return nil, t("数值超出范围。")
			}
			result.Title = strconv.FormatFloat(rounded, 'g', 14, 64)
			result.Approximate = true
		}
		return []LauncherResult{result}, ""
	}
	return nil, ""
}

func (u conversionUnit) factor() *big.Rat {
	// Use the decimal definition of each unit, without the binary float tail.
	value, _ := new(big.Rat).SetString(strconv.FormatFloat(u.scale, 'f', -1, 64))
	return value
}

func parseUnit(raw string) (string, conversionUnit) {
	name := strings.ToLower(strings.TrimPrefix(raw, "°"))
	unit := conversionUnits[name]
	if strings.HasPrefix(raw, "°") && unit.family != "temp" {
		return "", conversionUnit{}
	}
	if unit.family == "bytes" && strings.HasSuffix(raw, "b") {
		unit.scale /= 8
	}
	return name, unit
}

package launcher

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"rockshinops/internal/fileindex"
	"rockshinops/internal/localjson"
)

type usageEntry struct {
	ID     string    `json:"id"`
	Weight float64   `json:"weight"`
	At     time.Time `json:"at"`
}

type launcherUsage struct {
	mu            sync.Mutex
	path          string
	limit         int
	halfLifeHours float64
	entries       []usageEntry
}

func loadLauncherUsage(dir string, cfg Config) *launcherUsage {
	u := &launcherUsage{path: filepath.Join(dir, "launcher-usage.json"), limit: cfg.UsageLimit, halfLifeHours: float64(cfg.UsageHalfLifeDays) * 24}
	data, err := os.ReadFile(u.path)
	if errors.Is(err, os.ErrNotExist) {
		return u
	}
	if err == nil {
		err = json.Unmarshal(data, &u.entries)
	}
	if err != nil {
		log.Printf("launcher usage unavailable: %v", err)
		return nil
	}
	u.entries = u.entries[max(0, len(u.entries)-u.limit):]
	return u
}

func (u *launcherUsage) weight(e usageEntry, now time.Time) float64 {
	return e.Weight * math.Exp2(-max(0, now.Sub(e.At).Hours())/u.halfLifeHours)
}

func (u *launcherUsage) record(id string, now time.Time) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	next := usageEntry{ID: id, Weight: 1, At: now}
	if i := slices.IndexFunc(u.entries, func(e usageEntry) bool { return e.ID == id }); i >= 0 {
		next.Weight += u.weight(u.entries[i], now)
		u.entries = slices.Delete(u.entries, i, i+1)
	}
	u.entries = append(u.entries, next)
	u.entries = u.entries[max(0, len(u.entries)-u.limit):]
	return localjson.Write(u.path, u.entries)
}

func (u *launcherUsage) weights(now time.Time) map[string]int {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	weights := make(map[string]int, len(u.entries))
	for _, e := range u.entries {
		// Logarithmic growth keeps a substring below a much better name match.
		if boost := int(min(400, 160*math.Log2(1+u.weight(e, now)))); boost > 0 {
			weights[e.ID] = boost
		}
	}
	return weights
}

func (l *Service) privateFile(path string) bool {
	for _, pattern := range l.fileConfig.WeChatPaths {
		root, _, _ := strings.Cut(pattern, "*")
		if strings.HasPrefix(path, filepath.Join(l.home, filepath.FromSlash(root))+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func (l *Service) fileMatches(ix *fileindex.Index, q string, weights map[string]int) []fileindex.Match {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	var matches []fileindex.Match
	if utf8.RuneCountInString(q) >= 2 {
		matches = ix.Search(q, launcherResults)
	}
	if len(weights) == 0 || len(strings.Fields(q)) != 1 {
		return matches
	}
	// Search only the bounded usage list for extra candidates, including single letters.
	var extra []fileindex.Match
	for id := range weights {
		path, file := strings.CutPrefix(id, "file:")
		if !file || slices.ContainsFunc(matches, func(m fileindex.Match) bool { return m.Path == path }) {
			continue
		}
		name := filepath.Base(path)
		score := fileindex.ScoreText([]byte(q), name)
		if score == 0 {
			continue
		}
		if dir, ok := ix.Indexed(path); ok {
			extra = append(extra, fileindex.Match{Path: path, Name: name, Dir: dir, Score: score})
		}
	}
	slices.SortFunc(extra, func(a, b fileindex.Match) int { return cmp.Compare(a.Path, b.Path) })
	return append(matches, extra...)
}

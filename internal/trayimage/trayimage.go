// Package trayimage draws menu bar readings as a status item image.
package trayimage

import (
	"slices"
	"sync"
)

// Battery holds only the appearance inputs that can change without a new reading.
type Battery struct {
	Style                                string
	HidePercent, Plugged, LowPower, Dark bool
}

func (b Battery) Template() bool {
	return !b.LowPower && b.Style != "color"
}

// Item is an SF Symbol and its reading. The battery percentage precedes its symbol.
type Item struct {
	Symbol  string
	Text    string
	Battery Battery
}

var rendered imageCache

// Render reuses cached PNG bytes when symbols and displayed values have not
// changed. A small bounded LRU avoids thrashing between the primary status
// item, companion battery item, and Settings previews.
func Render(items []Item) ([]byte, error) { return rendered.get(items, renderNative) }

const imageCacheSlots = 8

type imageCacheEntry struct {
	items []Item
	image []byte
}

type imageCache struct {
	mu      sync.Mutex
	entries [imageCacheSlots]imageCacheEntry
	count   int
}

func (c *imageCache) get(items []Item, draw func([]Item) ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := 0; i < c.count; i++ {
		if slices.Equal(c.entries[i].items, items) {
			hit := c.entries[i]
			if i > 0 {
				copy(c.entries[1:i+1], c.entries[0:i])
				c.entries[0] = hit
			}
			return hit.image, nil
		}
	}
	image, err := draw(items)
	if err != nil {
		return nil, err
	}
	if c.count < imageCacheSlots {
		c.count++
	}
	if c.count > 1 {
		copy(c.entries[1:c.count], c.entries[0:c.count-1])
	}
	c.entries[0] = imageCacheEntry{items: slices.Clone(items), image: image}
	return image, nil
}

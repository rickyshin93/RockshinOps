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

// Render reuses the last PNG when its symbols and displayed values
// have not changed. The cache is bounded to one image and shared with previews.
func Render(items []Item) ([]byte, error) { return rendered.get(items, renderNative) }

type imageCache struct {
	mu    sync.Mutex
	items []Item
	image []byte
}

func (c *imageCache) get(items []Item, draw func([]Item) ([]byte, error)) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.image != nil && slices.Equal(c.items, items) {
		return c.image, nil
	}
	image, err := draw(items)
	if err != nil {
		return nil, err
	}
	c.items, c.image = slices.Clone(items), image
	return image, nil
}

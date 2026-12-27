//go:build !darwin

package main

import (
	"context"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type updateProgressWindow struct {
	mu       sync.Mutex
	title    string
	message  string
	progress float64
	cancel   context.CancelFunc
	win      *mygo.Window
	finished bool
}

func newUpdateProgressWindow(title string, cancel context.CancelFunc) updateProgressUI {
	p := &updateProgressWindow{title: title, progress: -1, cancel: cancel}
	p.win = mygo.NewWindow(mygo.WindowOptions{
		Title:             title,
		Width:             420,
		Height:            148,
		UseContentSize:    true,
		DisableResize:     true,
		DisableMaximize:   true,
		DisableFullScreen: true,
		Content:           ui.View(p.view),
	})
	p.win.OnClosed(func() {
		p.mu.Lock()
		finished := p.finished
		p.mu.Unlock()
		if !finished {
			cancel()
		}
	})
	p.win.Focus()
	return p
}

func (p *updateProgressWindow) Set(title, message string, progress float64) {
	p.mu.Lock()
	p.title, p.message, p.progress = title, message, progress
	p.mu.Unlock()
	if p.win != nil {
		p.win.Invalidate()
	}
}

func (p *updateProgressWindow) Close() {
	p.mu.Lock()
	p.finished = true
	p.mu.Unlock()
	if p.win != nil {
		p.win.Close()
	}
}

func (p *updateProgressWindow) view(c *ui.Context) {
	p.mu.Lock()
	title, message, progress := p.title, p.message, p.progress
	p.mu.Unlock()
	theme := c.Theme()
	ui.Column(c).Fill().Background(theme.Background).Padding(18, 20, 20).Gap(12).Children(func() {
		ui.Text(c, title).Bold()
		if message != "" {
			ui.Text(c, message).FontSize(12).TextColor(theme.TextMuted)
		}
		ui.Progress(c, progress).FillWidth()
		ui.Row(c).FillWidth().Children(func() {
			ui.Spacer(c)
			if ui.Button(c, updateText().Cancel).Clicked() {
				p.win.Close()
			}
		})
	})
}

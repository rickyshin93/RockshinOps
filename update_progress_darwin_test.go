package main

import (
	"fmt"
	"sync"
	"testing"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

func TestNativeUpdateProgress(t *testing.T) {
	checkAppKitChild(t, "--verify-update-progress")
}

func runUpdateProgressVerification() {
	mygo.App.SetName("RockshinOps Update Progress Test")
	mygo.App.Dock.Hide()
	mygo.App.OnWindowAllClosed(func() {})
	updateLocale = func() string { return "zh-Hans" }
	sel := objc.RegisterName
	canceled := 0
	hidden := func() (*updateProgressWindow, objc.ID) {
		p := &updateProgressWindow{cancel: func() { canceled++ }}
		p.create(updateText().Checking)
		win := objc.ID(p.window)
		requireNative(win != 0 && !objc.Send[bool](win, sel("isVisible")) && !objc.Send[bool](win, sel("isKeyWindow")), "progress test window must stay hidden")
		return p, win
	}
	mygo.App.WhenReady(func() {
		p, win := hidden()
		bar := func() objc.ID { return win.Send(sel("indicator")) }
		checking := bar()
		requireNative(nativeText(win, "title") == updateText().Checking && objc.Send[bool](bar(), sel("isIndeterminate")), "checking state")
		p.Set(updateText().Downloading, updateProgressMessage(3e6, 12e6), 0.25)
		requireNative(nativeText(win.Send(sel("headline")), "stringValue") == updateText().Downloading && nativeText(win.Send(sel("detail")), "stringValue") == updateProgressMessage(3e6, 12e6), "download status text")
		// Reusing the animated control on macOS 27 updates doubleValue but leaves its old fill.
		requireNative(bar() != checking && !objc.Send[bool](bar(), sel("isIndeterminate")) && objc.Send[float64](bar(), sel("doubleValue")) == 0.25, "incorrect progress")
		p.Set(updateText().Downloading, updateProgressMessage(9e6, 12e6), 0.75)
		requireNative(objc.Send[float64](bar(), sel("doubleValue")) == 0.75 && objc.Send[float64](bar(), sel("maxValue")) == 1, "changed progress")
		p.Set(updateText().Installing, "", -1)
		requireNative(objc.Send[bool](bar(), sel("isIndeterminate")) && nativeText(win.Send(sel("detail")), "stringValue") == "", "installing state")
		p.Close()
		p.Close()
		p.Set("late", "", 1)
		requireNative(p.window == 0 && canceled == 0, "completion canceled an update")

		p, win = hidden()
		button := win.Send(sel("cancelButton"))
		requireNative(nativeText(button, "title") == updateText().Cancel, "wrong cancel label")
		button.Send(sel("performClick:"), 0)
		requireNative(p.window == 0 && canceled == 1, "cancel button did not cancel once")
		requireNative(p.cancel == nil && p.offQuit == nil, "closed progress retained callbacks")
		p.Close()
		p, win = hidden()
		win.Send(sel("standardWindowButton:"), 0).Send(sel("performClick:"), 0)
		p.Close()
		requireNative(p.window == 0 && canceled == 2, "close button did not cancel once")
		p, win = hidden()
		win.Send(sel("performClose:"), 0) // MyGo's Close Window menu action.
		p.Close()
		requireNative(p.window == 0 && canceled == 3, "window close did not cancel once")
		p, _ = hidden()
		go func() {
			var workers sync.WaitGroup
			for i := range 32 {
				workers.Go(func() { p.Set(updateText().Downloading, "", float64(i)/32) })
			}
			p.Close()
			workers.Wait()
			mygo.RunOnMain(func() {
				requireNative(p.window == 0 && canceled == 3, "concurrent close canceled the update")
				hidden()
				mygo.App.Quit()
			})
		}()
	})
	err := mygo.App.Run()
	requireNative(err == nil && canceled == 4, "quit with progress open: %v, cancellations=%d", err, canceled)
	fmt.Println("native: hidden update progress, cancel, window close, concurrent completion and quit passed")
	fmt.Println("native: explicit quit complete")
}

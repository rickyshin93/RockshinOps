package main

import (
	"testing"

	"github.com/ebitengine/purego/objc"
)

func postMenuNotification(name string) {
	postMenuNotificationObject(name, 0)
}

func postMenuNotificationObject(name string, obj objc.ID) {
	nsString := objc.ID(objc.GetClass("NSString"))
	n := objc.Send[objc.ID](nsString, objc.RegisterName("stringWithUTF8String:"), name)
	center := objc.Send[objc.ID](objc.ID(objc.GetClass("NSNotificationCenter")), objc.RegisterName("defaultCenter"))
	objc.Send[uintptr](center, objc.RegisterName("postNotificationName:object:"), n, obj)
}

func TestMenuTrackingNotificationsTrackNestedDepth(t *testing.T) {
	observeMenuTracking(nil)
	if menuTracking() || menuTrackingActive() {
		t.Fatal("menuTracking should start false")
	}
	postMenuNotification("NSMenuDidBeginTrackingNotification")
	if !menuTracking() || !menuTrackingActive() {
		t.Fatal("menuTracking should become true after begin notification")
	}
	postMenuNotification("NSMenuDidBeginTrackingNotification")
	postMenuNotification("NSMenuDidEndTrackingNotification")
	if !menuTracking() || !menuTrackingActive() {
		t.Fatal("menuTracking should stay true while nested tracking remains open")
	}
	postMenuNotification("NSMenuDidEndTrackingNotification")
	if menuTracking() || menuTrackingActive() {
		t.Fatal("menuTracking should become false after matching end notification")
	}
	postMenuNotification("NSMenuDidEndTrackingNotification")
	if menuTracking() || menuTrackingActive() {
		t.Fatal("extra end notification must not underflow tracking depth")
	}
}

func TestMenuTrackingDisablesKeepOpenBackdropImplicitAnimations(t *testing.T) {
	observeMenuTracking(nil)
	nsString := objc.ID(objc.GetClass("NSString"))
	str := func(s string) objc.ID {
		return objc.Send[objc.ID](nsString, objc.RegisterName("stringWithUTF8String:"), s)
	}
	menu := objc.Send[objc.ID](objc.Send[objc.ID](objc.ID(objc.GetClass("NSMenu")), objc.RegisterName("alloc")), objc.RegisterName("initWithTitle:"), str("Keep Awake"))
	item := objc.Send[objc.ID](objc.Send[objc.ID](objc.ID(objc.GetClass("NSMenuItem")), objc.RegisterName("alloc")), objc.RegisterName("initWithTitle:action:keyEquivalent:"), str("Keep Display Awake"), objc.SEL(0), str(""))
	view := objc.Send[objc.ID](objc.Send[objc.ID](objc.ID(objc.GetClass("NSView")), objc.RegisterName("alloc")), objc.RegisterName("init"))
	objc.Send[uintptr](view, objc.RegisterName("setWantsLayer:"), uintptr(1))
	layer := objc.Send[objc.ID](view, objc.RegisterName("layer"))
	backdrop := objc.Send[objc.ID](objc.Send[objc.ID](objc.ID(objc.GetClass("CALayer")), objc.RegisterName("alloc")), objc.RegisterName("init"))
	objc.Send[uintptr](layer, objc.RegisterName("addSublayer:"), backdrop)
	objc.Send[uintptr](item, objc.RegisterName("setView:"), view)
	objc.Send[uintptr](menu, objc.RegisterName("addItem:"), item)

	if actions := objc.Send[objc.ID](backdrop, objc.RegisterName("actions")); actions != 0 {
		t.Fatal("fresh standalone CALayer should not have custom actions before tracking")
	}
	postMenuNotificationObject("NSMenuDidBeginTrackingNotification", menu)
	t.Cleanup(func() { postMenuNotificationObject("NSMenuDidEndTrackingNotification", menu) })

	actions := objc.Send[objc.ID](backdrop, objc.RegisterName("actions"))
	if actions == 0 {
		t.Fatal("menu tracking begin must install null actions on KeepOpen backdrop layer")
	}
	nsNull := objc.Send[objc.ID](objc.ID(objc.GetClass("NSNull")), objc.RegisterName("null"))
	for _, key := range []string{"hidden", "backgroundColor", "onOrderIn", "onOrderOut"} {
		got := objc.Send[objc.ID](actions, objc.RegisterName("objectForKey:"), str(key))
		if got != nsNull {
			t.Fatalf("backdrop actions[%q] = %#x, want NSNull (%#x)", key, got, nsNull)
		}
	}
}

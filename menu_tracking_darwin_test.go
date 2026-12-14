package main

import (
	"testing"

	"github.com/ebitengine/purego/objc"
)

func postMenuNotification(name string) {
	nsString := objc.ID(objc.GetClass("NSString"))
	n := objc.Send[objc.ID](nsString, objc.RegisterName("stringWithUTF8String:"), name)
	center := objc.Send[objc.ID](objc.ID(objc.GetClass("NSNotificationCenter")), objc.RegisterName("defaultCenter"))
	objc.Send[uintptr](center, objc.RegisterName("postNotificationName:object:"), n, objc.ID(0))
}

func TestMenuTrackingNotificationsTrackNestedDepth(t *testing.T) {
	observeMenuTracking(nil)
	if menuTracking() {
		t.Fatal("menuTracking should start false")
	}
	postMenuNotification("NSMenuDidBeginTrackingNotification")
	if !menuTracking() {
		t.Fatal("menuTracking should become true after begin notification")
	}
	postMenuNotification("NSMenuDidBeginTrackingNotification")
	postMenuNotification("NSMenuDidEndTrackingNotification")
	if !menuTracking() {
		t.Fatal("menuTracking should stay true while nested tracking remains open")
	}
	postMenuNotification("NSMenuDidEndTrackingNotification")
	if menuTracking() {
		t.Fatal("menuTracking should become false after matching end notification")
	}
	postMenuNotification("NSMenuDidEndTrackingNotification")
	if menuTracking() {
		t.Fatal("extra end notification must not underflow tracking depth")
	}
}

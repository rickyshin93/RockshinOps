package prefs

// #include <CoreServices/CoreServices.h>
import "C"

import "github.com/ebitengine/purego/objc"

// MyGo 0.10 checks at willFinishLaunching, when the event can still be nil.
// Read it synchronously in WhenReady, inside didFinishLaunching.
func HasLoginLaunchEvent() bool {
	manager := objc.ID(objc.GetClass("NSAppleEventManager")).Send(objc.RegisterName("sharedAppleEventManager"))
	event := manager.Send(objc.RegisterName("currentAppleEvent"))
	return isLoginLaunchEvent(event)
}

func isLoginLaunchEvent(event objc.ID) bool {
	if objc.Send[uint32](event, objc.RegisterName("eventID")) != C.kAEOpenApplication {
		return false
	}
	prop := event.Send(objc.RegisterName("paramDescriptorForKeyword:"), uint32(C.keyAEPropData))
	return objc.Send[uint32](prop, objc.RegisterName("enumCodeValue")) == C.keyAELaunchedAsLogInItem
}

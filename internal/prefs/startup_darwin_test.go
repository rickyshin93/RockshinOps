package prefs

import (
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/ebitengine/purego/objc"
)

func TestLoginLaunchEvent(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))

	code := func(s string) uint32 { return binary.BigEndian.Uint32([]byte(s)) }
	descriptor := objc.ID(objc.GetClass("NSAppleEventDescriptor"))
	for _, tc := range []struct {
		name, event, property string
		login                 bool
	}{
		{"manual launch", "oapp", "", false},
		{"login item", "oapp", "lgit", true},
		{"service", "oapp", "svit", false},
		{"reopen", "rapp", "lgit", false},
	} {
		event := descriptor.Send(objc.RegisterName("appleEventWithEventClass:eventID:targetDescriptor:returnID:transactionID:"),
			code("aevt"), code(tc.event), objc.ID(0), int16(-1), int32(0))
		if tc.property != "" {
			prop := descriptor.Send(objc.RegisterName("descriptorWithEnumCode:"), code(tc.property))
			event.Send(objc.RegisterName("setParamDescriptor:forKeyword:"), prop, code("prdt"))
		}
		if got := isLoginLaunchEvent(event); got != tc.login {
			t.Errorf("%s: login = %t, want %t", tc.name, got, tc.login)
		}
	}
}

//go:build windows

package environment

import (
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Initial notification asks each native API to invoke the production Go
// callback on registration without changing any adapter or route.
func TestHostedIPHelperInitialNotifications(t *testing.T) {
	for _, item := range []struct {
		name     string
		register func(uint16, uintptr, unsafe.Pointer, bool, *windows.Handle) error
	}{
		{"interface", windows.NotifyIpInterfaceChange},
		{"unicast", windows.NotifyUnicastIpAddressChange},
		{"route", windows.NotifyRouteChange2},
	} {
		t.Run(item.name, func(t *testing.T) {
			key := new(byte)
			pin := new(runtime.Pinner)
			pin.Pin(key)
			changed := make(chan struct{}, 1)
			windowsNetworkCallbacks.Store(key, changed)
			var handle windows.Handle
			registered := false
			t.Cleanup(func() {
				windowsNetworkCallbacks.Delete(key)
				if registered {
					if err := windows.CancelMibChangeNotify2(handle); err != nil {
						windowsNetworkCallbacks.Store(key, pin)
						t.Errorf("cancel native notification: %v", err)
						return
					}
				}
				pin.Unpin()
			})
			if err := item.register(windows.AF_INET, windowsNetworkCallback, unsafe.Pointer(key), true, &handle); err != nil {
				t.Fatalf("register initial native notification: %v", err)
			}
			registered = true
			select {
			case <-changed:
			case <-time.After(5 * time.Second):
				t.Fatal("initial notification did not call the production Go callback")
			}
		})
	}
}

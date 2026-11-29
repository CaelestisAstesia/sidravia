//go:build windows

package environment

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	windowsNetworkCallbacks sync.Map
	windowsNetworkCallback  = windows.NewCallback(onWindowsNetworkChange)
)

func onWindowsNetworkChange(key *byte, _ uintptr, _ uint32) uintptr {
	if value, ok := windowsNetworkCallbacks.Load(key); ok {
		if changed, ok := value.(chan struct{}); ok {
			signalNetworkChange(changed)
		}
	}
	return 0
}

func subscribeWindowsNetworkChanges(context.Context) (networkChanges, error) {
	type registerFunc func(uint16, uintptr, unsafe.Pointer, bool, *windows.Handle) error
	registrations := [...]struct {
		name     string
		register registerFunc
	}{
		{"NotifyIpInterfaceChange", windows.NotifyIpInterfaceChange},
		{"NotifyUnicastIpAddressChange", windows.NotifyUnicastIpAddressChange},
		{"NotifyRouteChange2", windows.NotifyRouteChange2},
	}

	// IP Helper retains the opaque context pointer through cancellation.
	// Pin only pointer-free memory. Go owns the channel, keyed by that token.
	key := new(byte)
	pin := new(runtime.Pinner)
	pin.Pin(key)
	changed := make(chan struct{}, 1)
	windowsNetworkCallbacks.Store(key, changed)

	var handles [len(registrations)]windows.Handle
	var registered int
	source := networkChanges{changed: changed, stop: func() error {
		// Callbacks never block and never call CancelMibChangeNotify2.
		// Removing the channel first also disables any late callback.
		windowsNetworkCallbacks.Delete(key)
		var result error
		for _, handle := range handles[:registered] {
			if err := windows.CancelMibChangeNotify2(handle); err != nil {
				result = errors.Join(result, fmt.Errorf("CancelMibChangeNotify2: %w", err))
			}
		}
		if result != nil {
			// A failed cancellation may leave the native caller holding this
			// address. Reserve it, with delivery disabled, until process exit.
			windowsNetworkCallbacks.Store(key, pin)
			return result
		}
		pin.Unpin()
		return nil
	}}
	for index, registration := range registrations {
		err := registration.register(windows.AF_INET, windowsNetworkCallback, unsafe.Pointer(key), false, &handles[index])
		if err != nil {
			return source, fmt.Errorf("%s: %w", registration.name, err)
		}
		registered++
	}
	return source, nil
}

//go:build linux

package environment

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	linuxSystemBusSocket = "/var/run/dbus/system_bus_socket"
	logindName           = "org.freedesktop.login1"
	logindManager        = logindName + ".Manager"
	logindPath           = "/org/freedesktop/login1"
	dbusName             = "org.freedesktop.DBus"
	dbusPath             = "/org/freedesktop/DBus"
	logindSetupTimeout   = time.Second
)

var errLogindOwnerChanged = errors.New("logind owner changed")

func subscribeLogindResume(ctx context.Context) (networkChanges, error) {
	// Use the system socket, independent of the caller's session or bus
	// address environment. This client does not request service activation.
	return subscribeLogindAt(ctx, linuxSystemBusSocket)
}

func subscribeLogindAt(ctx context.Context, socket string) (networkChanges, error) {
	setup, cancel := context.WithTimeout(ctx, logindSetupTimeout)
	defer cancel()
	raw, err := (&net.Dialer{}).DialContext(setup, "unix", socket)
	if err != nil {
		return networkChanges{}, fmt.Errorf("connect to logind system bus: %w", err)
	}
	// Auth itself has no per-call context in godbus. A socket deadline
	// bounds both handshake I/O and setup writes. NewConn uses the generic
	// transport and therefore does not negotiate Unix FD passing.
	source := networkChanges{stop: raw.Close}
	deadline, _ := setup.Deadline()
	if err := raw.SetDeadline(deadline); err != nil {
		return source, fmt.Errorf("set logind setup deadline: %w", err)
	}

	handler := &logindResumeSignals{
		changed: make(chan struct{}, 1),
		failed:  make(chan error, 1),
	}
	conn, err := dbus.NewConn(raw, dbus.WithContext(ctx), dbus.WithSignalHandler(handler))
	if err != nil {
		return source, fmt.Errorf("initialize logind bus connection: %w", err)
	}
	// The bus drops all matches on this private connection when it closes.
	source = networkChanges{changed: handler.changed, failed: handler.failed,
		disconnected: conn.Context().Done(), stop: conn.Close}
	if err := conn.Auth([]dbus.Auth{dbus.AuthExternal(strconv.Itoa(os.Geteuid()))}); err != nil {
		return source, fmt.Errorf("authenticate logind bus connection: %w", err)
	}
	if err := conn.Hello(); err != nil {
		return source, fmt.Errorf("register logind bus connection: %w", err)
	}
	bus := conn.BusObject()
	// Watch name changes before resolving the owner. If logind changes
	// during setup, this entire subscription is invalid and will be retried.
	if err := conn.AddMatchSignalContext(setup, dbus.WithMatchSender(dbusName),
		dbus.WithMatchObjectPath(dbusPath), dbus.WithMatchInterface(dbusName),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, logindName)); err != nil {
		return source, fmt.Errorf("watch logind ownership: %w", err)
	}
	var owner string
	if err := bus.CallWithContext(setup, dbusName+".GetNameOwner", 0, logindName).Store(&owner); err != nil {
		return source, fmt.Errorf("resolve logind owner: %w", err)
	}
	if !strings.HasPrefix(owner, ":") {
		return source, errors.New("logind bus owner is not a unique name")
	}
	var uid uint32
	if err := bus.CallWithContext(setup, dbusName+".GetConnectionUnixUser", 0, owner).Store(&uid); err != nil {
		return source, fmt.Errorf("verify logind owner: %w", err)
	}
	if uid != 0 {
		return source, errors.New("logind bus owner does not run as root")
	}
	handler.owner.Store(&owner)
	if err := conn.AddMatchSignalContext(setup, dbus.WithMatchSender(owner),
		dbus.WithMatchObjectPath(logindPath), dbus.WithMatchInterface(logindManager),
		dbus.WithMatchMember("PrepareForSleep")); err != nil {
		return source, fmt.Errorf("watch logind resume: %w", err)
	}
	if handler.invalidated.Load() {
		return source, errLogindOwnerChanged
	}
	if err := raw.SetDeadline(time.Time{}); err != nil {
		return source, fmt.Errorf("clear logind setup deadline: %w", err)
	}
	return source, nil
}

type logindResumeSignals struct {
	owner       atomic.Pointer[string]
	invalidated atomic.Bool
	changed     chan struct{}
	failed      chan error
}

// DeliverSignal runs on the bus reader. Filtering before the nonblocking
// channel send keeps unrelated or directed signals out of the snapshot loop.
func (signals *logindResumeSignals) DeliverSignal(_ string, _ string, signal *dbus.Signal) {
	switch signal.Name {
	case dbusName + ".NameOwnerChanged":
		if signal.Sender != dbusName || signal.Path != dbusPath || len(signal.Body) != 3 || signal.Body[0] != logindName {
			return
		}
		if !signals.invalidated.Swap(true) {
			signals.failed <- errLogindOwnerChanged
		}
	case logindManager + ".PrepareForSleep":
		owner := signals.owner.Load()
		if owner == nil || signal.Sender != *owner || signals.invalidated.Load() ||
			signal.Path != logindPath || len(signal.Body) != 1 {
			return
		}
		if sleeping, ok := signal.Body[0].(bool); ok && !sleeping {
			signalNetworkChange(signals.changed)
		}
	}
}

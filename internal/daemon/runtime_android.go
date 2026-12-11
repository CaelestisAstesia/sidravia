package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"time"

	launchcontract "sidravia/internal/background/launch"
	"sidravia/internal/connection/environment"
	host "sidravia/internal/daemon/internal/endpoint"
	"sidravia/internal/document/securefile"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/ipc/server"
	"sidravia/internal/ipc/transport"
)

// AndroidOptions carries only the fixture's Android-owned private app data
// directory and the Wi-Fi interface facts selected by the foreground Service.
type AndroidOptions struct {
	Directory string
	Interface string
	Address   netip.Prefix
	Version   string
	BuildID   string
}

// AndroidReady gives the Service one local admission point owned by the
// same runtime as the compatibility WebSocket endpoint.
type AndroidReady struct {
	Bootstrap  string
	Generation string
	localIPC   *server.Server
}

func (ready AndroidReady) ServeLocal(ctx context.Context, conn transport.Connection) {
	ready.localIPC.ServeLocal(ctx, conn)
}

type androidObserver struct {
	wifi environment.NetworkInterface
}

func (observer androidObserver) Observe(ctx context.Context, snapshots chan<- environment.Snapshot) error {
	select {
	case snapshots <- environment.NewSnapshot(1, time.Now(), []environment.NetworkInterface{observer.wifi}):
	case <-ctx.Done():
		return nil
	}
	<-ctx.Done()
	return nil
}

// RunAndroid embeds the shared application runtime in one Android Service.
// Bootstrap is delivered only to that in-process caller and never persisted.
func RunAndroid(ctx context.Context, options AndroidOptions, ready chan<- AndroidReady) error {
	if !filepath.IsAbs(options.Directory) || options.Interface == "" || !options.Address.IsValid() || !options.Address.Addr().Is4() {
		return errors.New("invalid Android Core fixture options")
	}
	store, err := securefile.NewSecureStore(securefile.SecureStoreOptions{})
	if err != nil {
		return err
	}
	wifi, err := environment.NewNetworkInterface(environment.NetworkInterfaceFacts{
		InterfaceID: environment.InterfaceID(options.Interface), DisplayName: "Wi-Fi",
		OperationalState: environment.OperationalStateUp, PhysicalMedium: environment.PhysicalMediumWireless,
		AddressAssignmentMethod: environment.AddressAssignmentUnknown,
		IPv4AddressAssignments: []environment.IPv4AddressAssignment{{
			Address: options.Address.Addr(), PrefixLength: uint8(options.Address.Bits()),
		}},
	})
	if err != nil {
		return err
	}
	token, err := host.GenerateToken()
	if err != nil {
		return err
	}
	paths := defaultPaths{
		profiles:       filepath.Join(options.Directory, "institution-profiles"),
		configurations: filepath.Join(options.Directory, productlayout.ConfigurationsFileName),
		runtimeInfo:    filepath.Join(options.Directory, "runtime.json"),
	}
	logFile, err := os.OpenFile(filepath.Join(options.Directory, "core.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	logger := slog.New(slog.NewTextHandler(logFile, &slog.HandlerOptions{Level: slog.LevelDebug}))
	launch := launchcontract.Headless()
	launch.SkipAutoLogin = true
	launch.LogLevel = "debug"
	hostFacts := environment.SystemHostInformation{
		HostName: "android-fixture", OperatingSystemFamily: "Android",
	}
	var localIPC *server.Server
	runtime, err := composeObjectGraphWithLaunchOptions(
		ctx, store, paths, hostFacts, androidObserver{wifi},
		func(ctx context.Context, cfg host.Config) error { return androidEndpoint(ctx, cfg, localIPC, ready) },
		token, options.Version, options.BuildID, logger, launch, nil,
	)
	if err != nil {
		return err
	}
	// The shared composition creates one dispatcher and one IPC lifecycle.
	localIPC, ok := runtime.ipcShutdown.(*server.Server)
	if !ok {
		return runtime.closeAndWait(errors.New("Android local IPC unavailable"))
	}
	return runtime.run(ctx)
}

func androidEndpoint(ctx context.Context, cfg host.Config, localIPC *server.Server, ready chan<- AndroidReady) error {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	info, err := json.Marshal(map[string]any{
		"schemaVersion": 1, "endpoint": fmt.Sprintf("ws://%s/ipc", listener.Addr()),
		"token": cfg.Token, "productVersion": cfg.ProductVersion, "buildId": cfg.BuildID,
		"daemonPid": os.Getpid(), "mode": "headless",
	})
	if err != nil {
		return err
	}
	server := &http.Server{Handler: cfg.Handler, ReadHeaderTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	cfg.OnReady()
	joined := false
	defer func() {
		_ = server.Close()
		if !joined {
			<-served
		}
	}()
	select {
	case ready <- AndroidReady{Bootstrap: string(info), Generation: cfg.Token, localIPC: localIPC}:
	case <-ctx.Done():
		return nil
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-served:
		joined = true
		return err
	}
}

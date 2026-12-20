//go:build !windows

package serviceswitch

import (
	"context"

	"sidravia/internal/background/daemonctl"
	productlayout "sidravia/internal/installation/layout"
	"sidravia/internal/installation/userservice"
)

func platformServiceOperation(ctx context.Context, identity daemonctl.Identity, action string, ns productlayout.Namespace) (userservice.ServiceState, error) {
	layout, err := productlayout.ResolveNamespace(ns)
	if err != nil {
		return userservice.ServiceState{}, err
	}
	if action == "replace" {
		return replaceService(ctx, identity, layout)
	}
	var readyPID int
	state, err := userservice.Service(ctx, action, layout, func(ctx context.Context, target productlayout.Layout) error {
		probe, err := daemonctl.WaitForRegisteredService(ctx, identity, target)
		readyPID = probe.Info.PID
		return err
	})
	if action == "start" && err == nil && !matchesReadyService(state, readyPID) {
		return state, userservice.ErrServiceConflict
	}
	return state, err
}

func matchesReadyService(state userservice.ServiceState, readyPID int) bool {
	return state.Running && readyPID > 0 && state.MainPID == readyPID
}

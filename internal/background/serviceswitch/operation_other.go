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
	return userservice.Service(ctx, action, layout, func(ctx context.Context, target productlayout.Layout) error {
		return daemonctl.WaitForService(ctx, identity, target)
	})
}

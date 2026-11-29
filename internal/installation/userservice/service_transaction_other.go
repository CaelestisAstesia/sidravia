//go:build !linux

package userservice

import (
	"context"

	productlayout "sidravia/internal/installation/layout"
)

type serviceLease struct{}

func WithServiceSwitch(context.Context, func(*SwitchLease) error) error {
	return ErrServiceUnavailable
}

func (*serviceLease) service(context.Context, string, productlayout.Layout, serviceReadiness, func(context.Context) error) (ServiceState, error) {
	return ServiceState{}, ErrLeaseClosed
}

func (*serviceLease) switchJournal(context.Context, *ServiceSwitch) error { return ErrLeaseClosed }
func (*serviceLease) reload(context.Context) error                        { return ErrLeaseClosed }

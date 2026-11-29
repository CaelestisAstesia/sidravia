//go:build !windows

package msi

import (
	"context"
	"errors"
)

func ReadStatus(context.Context, string, string) (any, string, error) { return nil, "", nil }

func Recover(context.Context, string) (any, error) {
	return nil, errors.New("Windows Installer unavailable")
}

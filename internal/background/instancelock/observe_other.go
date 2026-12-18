//go:build !linux && !windows

package instancelock

import productlayout "sidravia/internal/installation/layout"

func Busy(productlayout.Namespace, string) (bool, error) { return false, nil }

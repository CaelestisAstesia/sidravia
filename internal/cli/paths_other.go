//go:build !windows

package cli

import "sidravia/internal/installation/layout"

func serviceLocations(l layout.Layout) layout.Layout { return l }

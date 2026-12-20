// Package sidravia owns the product version shared by all executables.
package sidravia

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var sourceVersion string

// ProductVersion is stamped in distribution builds and synthetic upgrade fixtures.
var ProductVersion string

func init() {
	if ProductVersion == "" {
		ProductVersion = strings.TrimSuffix(sourceVersion, "\n")
	}
}

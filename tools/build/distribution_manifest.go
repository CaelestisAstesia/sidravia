package main

import (
	"fmt"
	"strings"

	"sidravia/internal/installation/layout"
	packagefiles "sidravia/internal/release/files"
)

const buildInfoName = "BUILD-INFO.txt"

// distributionPayload derives provenance and ownership from one payload's
// selected files. The installer and portable archive each call it separately.
func distributionPayload(common, binaries []archiveEntry, owned packagefiles.Manifest, description string) ([]archiveEntry, error) {
	entries := make([]archiveEntry, 0, len(common)+len(binaries)+3)
	entries = append(entries, common...)
	entries = append(entries, binaries...)

	var buildInfo strings.Builder
	fmt.Fprintf(&buildInfo, "ProductVersion: %s\nBuildID: %s\nTarget: %s-%s\nArtifactKind: distribution\n",
		owned.Version, owned.BuildID, owned.OS, owned.Arch)
	for _, binary := range binaries {
		fmt.Fprintf(&buildInfo, "BinarySHA256: %s  %s\n", sha256Hex(binary.data), binary.name)
	}
	entries = append(entries,
		archiveEntry{buildInfoName, []byte(buildInfo.String()), 0644},
		archiveEntry{layout.DescriptionName, []byte(description), 0644},
	)

	for _, entry := range entries {
		mode := uint32(entry.mode.Perm())
		if owned.OS == "windows" {
			mode = 0644 // Windows ignores Unix executable bits.
		}
		owned.Files = append(owned.Files, packagefiles.File{Path: entry.name, Size: int64(len(entry.data)), SHA256: sha256Hex(entry.data), Mode: mode})
	}
	raw, err := packagefiles.Encode(owned)
	if err != nil {
		return nil, fmt.Errorf("encode product file ownership: %w", err)
	}
	return append(entries, archiveEntry{packagefiles.Name, raw, 0644}), nil
}

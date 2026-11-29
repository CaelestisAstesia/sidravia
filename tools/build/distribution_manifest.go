package main

import (
	"sidravia/internal/installation/layout"
	packagefiles "sidravia/internal/release/files"
)

func portablePayload(entries []archiveEntry, owned packagefiles.Manifest) ([]archiveEntry, error) {
	var result []archiveEntry
	for _, entry := range entries {
		if entry.name != "sidraviaupdater.exe" && entry.name != packagefiles.Name && entry.name != layout.DescriptionName {
			result = append(result, entry)
		}
	}
	portableOwned := owned
	portableOwned.Files, portableOwned.DesktopFiles = nil, nil
	for _, file := range owned.Files {
		if file.Path != "sidraviaupdater.exe" && file.Path != layout.DescriptionName {
			portableOwned.Files = append(portableOwned.Files, file)
		}
	}
	description := layout.PortableCoreDescription
	if owned.PayloadKind == "gui" {
		description = layout.PortableGUIDescription
	}
	data := []byte(description)
	portableOwned.Files = append(portableOwned.Files, packagefiles.File{
		Path: layout.DescriptionName, Size: int64(len(data)), SHA256: sha256Hex(data), Mode: 0644,
	})
	raw, err := packagefiles.Encode(portableOwned)
	if err != nil {
		return nil, err
	}
	return append(result, archiveEntry{packagefiles.Name, raw, 0644}, archiveEntry{layout.DescriptionName, data, 0644}), nil
}

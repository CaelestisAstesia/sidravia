package main

import (
	"archive/tar"
	"io"
	"sort"
)

func writeTarContents(writer io.Writer, root string, entries []archiveEntry) error {
	tw := tar.NewWriter(writer)
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	for _, entry := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: root + "/" + entry.name, Mode: int64(entry.mode.Perm()), Size: int64(len(entry.data)), ModTime: archiveModTime}); err != nil {
			return err
		}
		if _, err := tw.Write(entry.data); err != nil {
			return err
		}
	}
	return tw.Close()
}

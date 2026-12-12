//go:build !windows

package main

func runWindowsService([]string) (int, bool) { return 0, false }

func runServiceStream() int { return 2 }

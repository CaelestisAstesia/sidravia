//go:build !windows

package main

func runWindowsService([]string) (int, bool) { return 0, false }

func runServiceStream(string) int { return 2 }

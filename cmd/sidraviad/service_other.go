//go:build !windows

package main

func runWindowsService([]string) (int, bool) { return 0, false }

func runPipeStream(string, string) int { return 2 }

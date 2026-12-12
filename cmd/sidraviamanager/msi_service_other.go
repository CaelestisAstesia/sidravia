//go:build !windows

package main

func checkMSIService(string, string, bool) int { return 2 }

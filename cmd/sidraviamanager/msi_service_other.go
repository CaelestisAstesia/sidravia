//go:build !windows

package main

func checkMSIService(string, string, string) int { return 2 }

func checkMachinePackage(string, string, string, string, string) int { return 2 }

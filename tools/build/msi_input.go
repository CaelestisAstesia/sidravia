package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MSI compares three unsigned fields of 8, 8, and 16 bits. Pack the
// patch and prerelease rank into the last field. The same rank is the
// fourth Win32 file version field supplied to the native Flutter build.
func windowsInstallerVersion(version string) (string, int, error) {
	if err := validateProductVersion(version); err != nil {
		return "", 0, err
	}
	numeric, prerelease, _ := strings.Cut(version, "-")
	fields := strings.Split(numeric, ".")
	patch, err := strconv.ParseUint(fields[2], 10, 8)
	if err != nil {
		return "", 0, errors.New("Windows installer major, minor and patch must be in 0–255")
	}
	for _, field := range fields[:2] {
		if _, err := strconv.ParseUint(field, 10, 8); err != nil {
			return "", 0, errors.New("Windows installer major, minor and patch must be in 0–255")
		}
	}
	rank := 255
	if prerelease != "" {
		phase, number, _ := strings.Cut(prerelease, ".")
		if phase == "dev" {
			var lane string
			lane, number, _ = strings.Cut(number, ".")
			phase += "." + lane
		}
		base := map[string]int{"alpha": 1, "beta": 65, "dev.msi": 129, "rc": 193}[phase]
		sequence, err := strconv.Atoi(number)
		if base == 0 || err != nil || sequence < 0 || sequence > 61 || strconv.Itoa(sequence) != number {
			return "", 0, errors.New("Windows installer prereleases require alpha.N, beta.N, dev.msi.N, or rc.N with N in 0–61")
		}
		rank = base + sequence
	}
	return fmt.Sprintf("%s.%s.%d", fields[0], fields[1], patch*256+uint64(rank)), rank, nil
}

const msiIntegration = "msiintegration.exe"
const msiServiceCheck = "msiservicecheck.exe"

func writeMSIInput(directory string, cfg config, entries []archiveEntry, stage string) error {
	version, fileBuild, err := windowsInstallerVersion(cfg.version)
	if err != nil {
		return err
	}
	input := struct {
		Version            string `json:"version"`
		ProductVersion     string `json:"productVersion"`
		FileBuild          int    `json:"fileBuild"`
		Target             string `json:"target"`
		IntegrationSHA256  string `json:"integrationSha256"`
		ServiceCheckSHA256 string `json:"serviceCheckSha256"`
	}{Version: cfg.version, ProductVersion: version, FileBuild: fileBuild, Target: cfg.target}
	for _, entry := range entries {
		path := filepath.Join(directory, "payload", filepath.FromSlash(entry.name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, entry.data, entry.mode); err != nil {
			return err
		}
	}
	// Keep embedded actions out of the shared application cabinet.
	for name, hash := range map[string]*string{msiIntegration: &input.IntegrationSHA256, msiServiceCheck: &input.ServiceCheckSHA256} {
		binary, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil {
			return err
		}
		if len(binary) == 0 {
			return fmt.Errorf("empty MSI action %s", name)
		}
		if err := os.WriteFile(filepath.Join(directory, name), binary, 0755); err != nil {
			return err
		}
		*hash = sha256Hex(binary)
	}
	data, err := json.Marshal(input)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "installer.json"), append(data, '\n'), 0644)
}

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"sidravia/internal/installation/layout"
	packagefiles "sidravia/internal/release/files"
)

func (t *tool) executeDistribution(stdout, stderr io.Writer) error {
	if err := verifyRepoInputs(t.repoRoot); err != nil {
		return err
	}
	profiles, err := loadOfficialProfileEntries(t.repoRoot)
	if err != nil {
		return fmt.Errorf("load official institution profiles: %w", err)
	}
	var entries []archiveEntry
	for _, name := range []string{"LICENSE", "THIRD-PARTY-NOTICES.txt"} {
		data, err := os.ReadFile(filepath.Join(t.repoRoot, name))
		if err != nil {
			return err
		}
		entries = append(entries, archiveEntry{name, data, 0644})
	}
	entries = append(entries, profiles...)
	targetOS, arch, _ := strings.Cut(t.cfg.target, "-")
	var gui []archiveEntry
	if targetOS == "linux" {
		gui, err = readLinuxGUI(t.cfg.guiDirectory, entries, arch)
	} else {
		gui, err = readGUI(t.cfg.guiDirectory, entries, arch)
	}
	if err != nil {
		return err
	}
	if targetOS == "linux" && len(gui) > 0 {
		var version map[string]interface{}
		for _, entry := range gui {
			if entry.name == "data/flutter_assets/version.json" {
				err = json.Unmarshal(entry.data, &version)
				if err != nil {
					return fmt.Errorf("invalid Linux GUI version: %w", err)
				}
			}
		}
		if version["version"] != t.cfg.version || version["app_name"] != "sidravia_gui" {
			return fmt.Errorf("Linux GUI version does not match distribution")
		}
	}
	common := entries
	entries = append(entries, gui...)
	out, err := filepath.Abs(t.cfg.output)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(out); !os.IsNotExist(err) {
		return fmt.Errorf("output must not exist: %s", out)
	}
	stage, err := os.MkdirTemp(filepath.Dir(out), ".sidravia-distribution-")
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(stage)
		}
	}()
	env := buildEnv(os.Environ())
	for i, value := range env {
		if strings.HasPrefix(value, "GOOS=") {
			env[i] = "GOOS=" + targetOS
		}
		if strings.HasPrefix(value, "GOARCH=") {
			env[i] = "GOARCH=" + arch
		}
	}
	if arch == "arm64" {
		env = append(env, "GOARM64=v8.0")
	}
	suffix := ".exe"
	if targetOS == "linux" {
		suffix = ""
	}
	programs := []string{"sidraviactl", "sidraviad", "sidraviamanager"}
	if t.cfg.desktopOnly {
		programs = programs[1:]
	}
	targets := programs
	if t.cfg.installer {
		targets = append(targets, "sidraviaupdater", "msiservicecheck")
	}
	fmt.Fprintln(stderr, "building", strings.Join(targets, ", "))
	if err := t.build(env, buildArgv(t.cfg.goBin, stage, t.cfg.version, t.cfg.buildID, targets)); err != nil {
		return err
	}
	var binaries []archiveEntry
	for _, program := range programs {
		name := program + suffix
		data, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil {
			return err
		}
		binaries = append(binaries, archiveEntry{name, data, 0755})
	}
	if targetOS == "linux" {
		fmt.Fprintln(stderr, "building", linuxCredentialHelper)
		data, err := t.buildCredentialHelper(t.repoRoot, filepath.Join(stage, filepath.Base(linuxCredentialHelper)), arch)
		if err != nil {
			return err
		}
		binaries = append(binaries, archiveEntry{linuxCredentialHelper, data, 0755})
	}

	payloadKind := "core"
	portableLayout := layout.PortableCoreDescription
	if len(gui) > 0 {
		payloadKind = "gui"
		portableLayout = layout.PortableGUIDescription
	}
	identity := packagefiles.Manifest{SchemaVersion: 1, Version: t.cfg.version, BuildID: t.cfg.buildID, OS: targetOS, Arch: arch, PayloadKind: payloadKind}
	portable, err := distributionPayload(entries, binaries, identity, portableLayout)
	if err != nil {
		return err
	}
	var installer []archiveEntry
	if t.cfg.installer {
		const name = "sidraviaupdater.exe"
		data, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil {
			return err
		}
		installed := identity
		for _, entry := range gui {
			installed.DesktopFiles = append(installed.DesktopFiles, entry.name)
		}
		installer, err = distributionPayload(entries, append(binaries, archiveEntry{name, data, 0755}), installed, layout.InstalledDescription)
		if err != nil {
			return err
		}
	}
	base := "sidravia-v" + t.cfg.version + "-" + t.cfg.target
	kind := "core-portable"
	if len(gui) > 0 {
		kind = "gui-portable"
	}
	if t.cfg.desktopOnly {
		kind = "desktop-portable"
	}
	final := filepath.Join(stage, "output")
	portableDirectory := final
	if t.cfg.installer || t.cfg.withCore {
		if err := os.Mkdir(final, 0755); err != nil {
			return err
		}
		portableDirectory = filepath.Join(final, "portable")
	}
	sums, err := writePortable(stage, portableDirectory, base, kind, targetOS, portable)
	if err != nil {
		return err
	}
	if t.cfg.withCore {
		identity.PayloadKind = "core"
		core, err := distributionPayload(common, binaries, identity, layout.PortableCoreDescription)
		if err != nil {
			return err
		}
		coreSums, err := writePortable(stage, filepath.Join(final, "core"), base, "core-portable", targetOS, core)
		if err != nil {
			return err
		}
		sums += coreSums
	}
	if t.cfg.installer {
		serviceCheck, err := os.ReadFile(filepath.Join(stage, msiServiceCheck))
		if err != nil {
			return err
		}
		if err := writeMSIInput(filepath.Join(final, "msi-input"), t.cfg, installer, serviceCheck); err != nil {
			return err
		}
	}
	if err := t.publish(final, out); err != nil {
		return fmt.Errorf("publish distribution to %s: %w", out, err)
	}
	published = true
	// Stage is owned by this invocation and contains only generated build files.
	if err := os.RemoveAll(stage); err != nil {
		return fmt.Errorf("distribution published at %s; remove staging directory %s: %w", out, stage, err)
	}
	if _, err := io.WriteString(stdout, sums); err != nil {
		return fmt.Errorf("distribution published at %s; write checksum summary: %w", out, err)
	}
	return nil
}

func writePortable(stage, directory, base, kind, targetOS string, payload []archiveEntry) (string, error) {
	name := base + "-" + kind + ".zip"
	if targetOS == "linux" {
		name = base + "-" + kind + ".tar.xz"
		if err := writeTarXZ(filepath.Join(stage, name), base, payload); err != nil {
			return "", err
		}
	} else if err := writeZip(filepath.Join(stage, name), payload); err != nil {
		return "", err
	}
	if err := os.Mkdir(directory, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(stage, name)
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sums := fmt.Sprintf("%s  %s\n", sha256Hex(data), name)
	if err := os.Rename(path, filepath.Join(directory, name)); err != nil {
		return "", err
	}
	return sums, os.WriteFile(filepath.Join(directory, "SHA256SUMS.txt"), []byte(sums), 0644)
}

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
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
	var binaries []archiveEntry
	for _, program := range []string{"sidraviactl", "sidraviad", "sidraviamanager"} {
		if t.cfg.desktopOnly && program == "sidraviactl" {
			continue
		}
		name := program + suffix
		fmt.Fprintln(stderr, "building", name)
		data, err := t.build(env, buildArgv(t.cfg.goBin, filepath.Join(stage, name), "./cmd/"+program, t.cfg.version, t.cfg.buildID))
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
		fmt.Fprintln(stderr, "building", name)
		data, err := t.build(env, buildArgv(t.cfg.goBin, filepath.Join(stage, name), "./cmd/sidraviaupdater", t.cfg.version, t.cfg.buildID))
		if err != nil {
			return err
		}
		for _, entry := range gui {
			identity.DesktopFiles = append(identity.DesktopFiles, entry.name)
		}
		installer, err = distributionPayload(entries, append(binaries, archiveEntry{name, data, 0755}), identity, layout.InstalledDescription)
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
	archive := base + "-" + kind + ".zip"
	if targetOS == "linux" {
		archive = base + "-" + kind + ".tar.gz"
		if t.cfg.compression == "xz" {
			archive = base + "-" + kind + ".tar.xz"
		}
		write := writeTar
		if t.cfg.compression == "xz" {
			write = writeTarXZ
		}
		if err := write(filepath.Join(stage, archive), base, portable); err != nil {
			return err
		}
	} else if err := writeZip(filepath.Join(stage, archive), portable); err != nil {
		return err
	}
	outputs := []string{archive}
	final := filepath.Join(stage, "output")
	portableDirectory := final
	if t.cfg.installer {
		if err := os.Mkdir(final, 0755); err != nil {
			return err
		}
		portableDirectory = filepath.Join(final, "portable")
	}
	sums, err := writeDistributionFiles(stage, portableDirectory, outputs)
	if err != nil {
		return err
	}
	if t.cfg.installer {
		var serviceCheck []byte
		if t.cfg.target == "windows-amd64" {
			fmt.Fprintln(stderr, "building", msiServiceCheck)
			serviceCheck, err = t.build(env, buildArgv(t.cfg.goBin, filepath.Join(stage, msiServiceCheck), "./cmd/msiservicecheck", t.cfg.version, t.cfg.buildID))
			if err != nil {
				return err
			}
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

func writeDistributionFiles(stage, directory string, outputs []string) (string, error) {
	if err := os.Mkdir(directory, 0755); err != nil {
		return "", err
	}
	sort.Strings(outputs)
	var sums strings.Builder
	for _, name := range outputs {
		data, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&sums, "%s  %s\n", sha256Hex(data), name)
		if err := os.Rename(filepath.Join(stage, name), filepath.Join(directory, name)); err != nil {
			return "", err
		}
	}
	return sums.String(), os.WriteFile(filepath.Join(directory, "SHA256SUMS.txt"), []byte(sums.String()), 0644)
}

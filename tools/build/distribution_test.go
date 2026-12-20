package main

import (
	"archive/tar"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"sidravia/internal/installation/layout"
	packagefiles "sidravia/internal/release/files"
)

type closedOutput struct{}

func (closedOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestThirdPartyNoticesCoverPinnedGoDependencies(t *testing.T) {
	root := filepath.Join("..", "..")
	notices, err := os.ReadFile(filepath.Join(root, "THIRD-PARTY-NOTICES.txt"))
	if err != nil {
		t.Fatal(err)
	}
	sections := strings.Split(strings.ReplaceAll(string(notices), "\r\n", "\n"), "\n===============================================================================\n")
	if !strings.Contains(sections[0], "\nGo "+requiredGoVersion+"\n") {
		t.Fatalf("third-party notices do not identify the standard library for %s", requiredGoVersion)
	}
	byModule := map[string]string{}
	for _, section := range sections[1:] {
		for _, line := range strings.Split(section, "\n") {
			if identity, ok := strings.CutPrefix(line, "Module: "); ok {
				if _, exists := byModule[identity]; exists {
					t.Fatalf("duplicate notice for %s", identity)
				}
				byModule[identity] = section
			}
		}
	}

	modules := map[string]string{}
	for _, osName := range []string{"linux", "windows"} {
		programs := []string{"./cmd/sidraviactl", "./cmd/sidraviad", "./cmd/sidraviamanager"}
		for _, arch := range []string{"amd64", "arm64"} {
			args := []string{"list", "-mod=readonly", "-deps", "-f",
				"{{with .Module}}{{if .Version}}{{.Path}}@{{.Version}}\t{{.Dir}}{{end}}{{end}}",
			}
			cmd := exec.Command("go", append(args, programs...)...)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GOOS="+osName, "GOARCH="+arch, "CGO_ENABLED=0")
			output, err := cmd.Output()
			if err != nil {
				t.Fatalf("list dependencies for %s/%s: %v", osName, arch, err)
			}
			for _, line := range strings.Split(strings.ReplaceAll(string(output), "\r\n", "\n"), "\n") {
				if identity, dir, ok := strings.Cut(line, "\t"); ok {
					if !filepath.IsAbs(dir) {
						t.Fatalf("module %s has no resolved source directory", identity)
					}
					modules[identity] = dir
				}
			}
		}
	}
	want := slices.Sorted(maps.Keys(modules))
	got := slices.Sorted(maps.Keys(byModule))
	if !slices.Equal(want, got) {
		t.Fatalf("third-party notice modules differ from the release dependencies\nwant: %v\ngot:  %v", want, got)
	}
	for identity, dir := range modules {
		verifyNoticeTexts(t, identity, dir, byModule[identity])
	}
	// Check the standard library's license and patent grant.
	for _, name := range []string{"LICENSE", "PATENTS"} {
		verifyNoticeText(t, requiredGoVersion, runtime.GOROOT(), name, sections[0])
	}
}

func verifyNoticeTexts(t *testing.T, identity, dir, section string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		name := file.Name()
		if !file.IsDir() && (strings.HasPrefix(name, "LICENSE") || strings.HasPrefix(name, "NOTICE") ||
			strings.HasPrefix(name, "PATENTS") || strings.HasPrefix(name, "COPYING")) {
			verifyNoticeText(t, identity, dir, name, section)
		}
	}
}

func verifyNoticeText(t *testing.T, identity, dir, name, section string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(section, "\n--- "+name+" ---\n\n"+strings.ReplaceAll(string(data), "\r\n", "\n")) {
		t.Errorf("%s notice is missing or differs from source: %s", identity, name)
	}
}

func TestDistributionReportsPublishedOutputWhenChecksumSummaryFails(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	cfg := config{version: "0.3.0-alpha.1", buildID: "test", goBin: "go", target: "windows-amd64", output: out}
	err := newFakeTool(cfg, setupRepoRoot(t), &fakeBuilder{}).execute(closedOutput{}, io.Discard)
	if !errors.Is(err, io.ErrClosedPipe) || !strings.Contains(err.Error(), "distribution published at "+out) {
		t.Fatalf("expected error identifying the published distribution, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "SHA256SUMS.txt")); err != nil {
		t.Fatalf("published checksum file missing: %v", err)
	}
}

func TestDistributionPreservesAnEmptyDestinationCreatedDuringBuild(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	cfg := config{version: "0.3.0-alpha.1", buildID: "test", goBin: "go", target: "windows-amd64", output: out}
	distribution := newFakeTool(cfg, setupRepoRoot(t), &fakeBuilder{})
	distribution.publish = func(stage, destination string) error {
		if err := os.Mkdir(destination, 0o755); err != nil {
			t.Fatal(err)
		}
		return publishDirectory(stage, destination)
	}
	if err := distribution.execute(io.Discard, io.Discard); err == nil {
		t.Fatal("replaced an empty output created by another caller")
	}
	entries, err := os.ReadDir(out)
	if err != nil || len(entries) != 0 {
		t.Fatalf("contending directory did not remain intact: %v, %v", entries, err)
	}
}

func TestDistributionFlags(t *testing.T) {
	base := []string{"--version", "0.3.0-alpha.1", "--build-id", "test", "--output", "out"}
	for _, target := range []string{"windows-amd64", "linux-amd64", "windows-arm64", "linux-arm64"} {
		tail := []string{"--artifact", "distribution", "--target", target, "--gui-directory", "gui", "--with-core", "true"}
		if _, err := parseFlags(append(append([]string(nil), base...), tail...)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tail := range [][]string{{"--target", "linux-amd64", "--with-core", "true"}, {"--target", "linux-amd64", "--with-core", "true", "--gui-directory", "gui", "--desktop-only", "true"}, {"--target", "unsupported"}, {"--artifact", "distribution"}, {"--artifact", "distribution", "--target", "linux-arm64", "--installer-input", "msi"}} {
		if _, err := parseFlags(append(append([]string(nil), base...), tail...)); err == nil {
			t.Fatal("accepted invalid target combination")
		}
	}
}
func TestDistributionContents(t *testing.T) {
	t.Setenv("GOARM64", "v9.0,lse,crypto")
	for _, target := range []string{"windows-amd64", "linux-amd64", "windows-arm64", "linux-arm64"} {
		t.Run(target, func(t *testing.T) {
			if strings.HasPrefix(target, "linux-") {
				requireXZ(t)
			}
			root := setupRepoRoot(t)
			fb := &fakeBuilder{}
			out := filepath.Join(t.TempDir(), "dist")
			cfg := config{version: "0.3.0-alpha.1", buildID: "test", goBin: "go", target: target, output: out}
			if err := newFakeTool(cfg, root, fb).execute(io.Discard, io.Discard); err != nil {
				t.Fatal(err)
			}
			if len(fb.calls) != 1 {
				t.Fatalf("builds=%d", len(fb.calls))
			}
			for _, env := range fb.envs {
				if strings.HasSuffix(target, "-arm64") && !strings.Contains(strings.Join(env, "\n"), "GOARM64=v8.0") {
					t.Fatal("ARM baseline was not fixed")
				}
				if !strings.Contains(strings.Join(env, "\n"), "GOOS="+strings.Split(target, "-")[0]) || !strings.Contains(strings.Join(env, "\n"), "GOARCH="+strings.Split(target, "-")[1]) {
					t.Fatal("wrong target env")
				}
			}
			contents := map[string]bool{}
			bytesByName := map[string][]byte{}
			if strings.HasPrefix(target, "windows-") {
				bytesByName = readZipContents(t, filepath.Join(out, "sidravia-v0.3.0-alpha.1-"+target+"-core-portable.zip"))
				for name := range bytesByName {
					contents[name] = true
				}
				if !contents["sidraviamanager.exe"] || contents["sidraviaupdater.exe"] || !contents["sidraviactl.exe"] || !contents["sidraviad.exe"] || contents["app_icon.ico"] || contents[linuxCredentialHelper] {
					t.Fatal("missing manager or core")
				}
			} else {
				archive := filepath.Join(out, "sidravia-v0.3.0-alpha.1-"+target+"-core-portable.tar.xz")
				data, err := xzCommand("-dc", "--", archive).Output()
				if err != nil {
					t.Fatal(err)
				}
				tr := tar.NewReader(bytes.NewReader(data))
				for {
					h, err := tr.Next()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					name := strings.TrimPrefix(h.Name, "sidravia-v0.3.0-alpha.1-"+target+"/")
					contents[name] = true
					data, err := io.ReadAll(tr)
					if err != nil {
						t.Fatal(err)
					}
					bytesByName[name] = data
					if name == "sidraviactl" || name == "sidraviad" || name == "sidraviamanager" || name == linuxCredentialHelper {
						if h.Mode != 0755 {
							t.Fatal("lost executable mode")
						}
					}
				}
				if !contents["sidraviactl"] || !contents["sidraviad"] || !contents["sidraviamanager"] || !contents[linuxCredentialHelper] || contents["sidraviaupdater"] || contents["Sidravia.exe"] {
					t.Fatal("Linux program set")
				}
			}
			if !contents["sidravia.layout"] || !contents["institution-profiles/jlu.json"] || contents["scripts/install.ps1"] {
				t.Fatal("distribution content boundary")
			}
			if string(bytesByName["THIRD-PARTY-NOTICES.txt"]) != "third-party notices\n" {
				t.Fatal("distribution is missing its source third-party notices")
			}
			info := "ProductVersion: " + cfg.version + "\nBuildID: " + cfg.buildID + "\nTarget: " + target + "\nArtifactKind: distribution\n"
			names := []string{"sidraviactl", "sidraviad", "sidraviamanager", linuxCredentialHelper}
			if strings.HasPrefix(target, "windows-") {
				names = []string{"sidraviactl.exe", "sidraviad.exe", "sidraviamanager.exe"}
			}
			for _, name := range names {
				info += "BinarySHA256: " + sha256Hex(bytesByName[name]) + "  " + name + "\n"
			}
			if string(bytesByName["BUILD-INFO.txt"]) != info {
				t.Fatal("binary provenance does not match actual archive bytes")
			}
			ownership, err := packagefiles.Decode(bytesByName[packagefiles.Name])
			if err != nil || ownership.Version != cfg.version || ownership.BuildID != cfg.buildID || len(ownership.Files) != len(bytesByName)-1 {
				t.Fatalf("ownership does not cover exact product bytes: %+v %v", ownership, err)
			}
			for _, file := range ownership.Files {
				data, found := bytesByName[file.Path]
				if !found || int64(len(data)) != file.Size || sha256Hex(data) != file.SHA256 {
					t.Fatal("ownership hash/size mismatch", file.Path)
				}
			}
			if _, err := os.Stat(filepath.Join(out, "SHA256SUMS.txt")); err != nil {
				t.Fatal(err)
			}
			if err := newFakeTool(cfg, root, fb).execute(io.Discard, io.Discard); err == nil {
				t.Fatal("overwrote output")
			}
		})
	}
}
func TestGUIPayloadRejectsLinksAndCollisions(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "Sidravia.exe"), testPE(0x8664))
	writeTestFile(t, filepath.Join(root, "flutter_windows.dll"), testPE(0x8664))
	for _, name := range []string{"msvcp140.dll", "vcruntime140.dll", "vcruntime140_1.dll"} {
		writeTestFile(t, filepath.Join(root, name), testPE(0x8664))
	}
	for _, name := range []string{"data/icudtl.dat", "data/flutter_assets/AssetManifest.bin", "data/flutter_assets/NOTICES.Z"} {
		writeTestFile(t, filepath.Join(root, name), "runtime")
	}
	writeTestFile(t, filepath.Join(root, "data/app.so"), testELF(62))
	writeTestFile(t, filepath.Join(root, "data/flutter_assets/FontManifest.json"), "[]")
	gui, err := readGUI(root, nil, "amd64")
	if err != nil || len(gui) != 10 {
		t.Fatal(err)
	}
	if _, err := readGUI(root, nil, "arm64"); err == nil {
		t.Fatal("accepted x64 GUI in an ARM64 distribution")
	}
	writeTestFile(t, filepath.Join(root, "Sidravia.exe"), testPE(0xaa64))
	writeTestFile(t, filepath.Join(root, "flutter_windows.dll"), testPE(0xaa64))
	for _, name := range []string{"msvcp140.dll", "vcruntime140.dll", "vcruntime140_1.dll"} {
		writeTestFile(t, filepath.Join(root, name), testPE(0xaa64))
	}
	writeTestFile(t, filepath.Join(root, "data/app.so"), testELF(183))
	if _, err := readGUI(root, nil, "arm64"); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, "vcruntime140_1.dll"), testPE(0x8664))
	if _, err := readGUI(root, nil, "arm64"); err == nil {
		t.Fatal("accepted x64 VC++ runtime in an ARM64 distribution")
	}
	if err := os.Remove(filepath.Join(root, "vcruntime140_1.dll")); err != nil {
		t.Fatal(err)
	}
	if _, err := readGUI(root, nil, "arm64"); err != nil {
		t.Fatalf("ARM64 does not require the x64-compatible exception DLL: %v", err)
	}
	for _, name := range []string{"msvcp140.dll", "vcruntime140.dll"} {
		writeTestFile(t, filepath.Join(root, name), testPE(0x8664))
	}
	writeTestFile(t, filepath.Join(root, "Sidravia.exe"), testPE(0x8664))
	writeTestFile(t, filepath.Join(root, "flutter_windows.dll"), testPE(0x8664))
	writeTestFile(t, filepath.Join(root, "data/app.so"), testELF(62))
	if _, err := readGUI(root, nil, "amd64"); err == nil {
		t.Fatal("accepted a missing x64 VC++ exception runtime")
	}
	writeTestFile(t, filepath.Join(root, "vcruntime140_1.dll"), testPE(0x8664))
	writeTestFile(t, filepath.Join(root, "sidraviactl.exe"), "collision")
	if _, err := readGUI(root, nil, "amd64"); err == nil {
		t.Fatal("accepted collision")
	}
	if err := os.Remove(filepath.Join(root, "sidraviactl.exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "Sidravia.exe"), filepath.Join(root, "link.exe")); err == nil {
		if _, err := readGUI(root, nil, "amd64"); err == nil {
			t.Fatal("accepted link")
		}
	}
}

func TestDistributionDoesNotDependOnLegacyWindowsScripts(t *testing.T) {
	root := setupRepoRoot(t)
	for _, name := range []string{"scripts", "docs"} {
		if err := os.RemoveAll(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	fb := &fakeBuilder{}
	cfg := config{version: "0.3.0-alpha.1", buildID: "test", goBin: "go", target: "windows-amd64", output: filepath.Join(t.TempDir(), "out")}
	if err := newFakeTool(cfg, root, fb).execute(io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(fb.calls) != 1 {
		t.Fatalf("core builds = %d", len(fb.calls))
	}
}

func TestGUIPayloadRejectsUnusedBuildAndWebContent(t *testing.T) {
	missingFont := []archiveEntry{{name: "data/flutter_assets/FontManifest.json", data: []byte(`[{"fonts":[{"asset":"assets/fonts/missing.otf"}]}]`)}}
	if err := checkGUIRuntime(missingFont, true); err == nil {
		t.Fatal("accepted missing declared font")
	}
	for _, windows := range []bool{false, true} {
		for _, name := range []string{"debug.pdb", "data/build.log", "data/flutter_assets/AssetManifest.bin.json", "data/flutter_assets/NOTICES", "data/flutter_assets/assets/old.ttf", "licenses/.DS_Store", "lib/notes.txt", "libdartjni.dll", "lib/libdartjni.so"} {
			t.Run(fmt.Sprintf("windows=%t/%s", windows, name), func(t *testing.T) {
				entries := []archiveEntry{{name: "data/flutter_assets/FontManifest.json", data: []byte("[]")}, {name: name, data: []byte("unused")}}
				if err := checkGUIRuntime(entries, windows); err == nil {
					t.Fatalf("accepted non-runtime input: %s", name)
				}
			})
		}
	}
	for _, windows := range []bool{false, true} {
		library := "lib/plugin.so"
		if windows {
			library = "plugin.dll"
		}
		entries := []archiveEntry{
			{name: library},
			{name: "licenses/plugin/LICENSE.txt"},
			{name: "data/flutter_assets/FontManifest.json", data: []byte(`[{"fonts":[{"asset":"assets/fonts/code.otf"}]}]`)},
			{name: "data/flutter_assets/assets/fonts/code.otf"},
		}
		if err := checkGUIRuntime(entries, windows); err != nil {
			t.Fatal(err)
		}
	}
}

func testPE(machine uint16) string {
	header := make([]byte, 90)
	copy(header, "MZ")
	header[60] = 64
	copy(header[64:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(header[68:], machine)
	binary.LittleEndian.PutUint16(header[88:], 0x20b)
	return string(header)
}

func testELF(machine uint16) string {
	header := make([]byte, 20)
	copy(header, []byte{0x7f, 'E', 'L', 'F', 2, 1})
	binary.LittleEndian.PutUint16(header[18:], machine)
	return string(header)
}

func linuxGUIFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"sidravia_gui", "lib/libflutter_linux_gtk.so", "lib/libapp.so", "lib/libsidravia_announcement.so", "data/icudtl.dat", "data/flutter_assets/NOTICES.Z", "data/flutter_assets/version.json", "data/icons/sidravia.png", "FLUTTER-LICENSE"} {
		data := name
		if name == "sidravia_gui" || strings.HasSuffix(name, ".so") {
			data = testELF(62)
		}
		writeTestFile(t, filepath.Join(root, name), data)
	}
	return root
}

func TestPairedLinuxArchivesMatchStandalone(t *testing.T) {
	requireXZ(t)
	root, gui := setupRepoRoot(t), linuxGUIFixture(t)
	writeTestFile(t, filepath.Join(gui, "data/flutter_assets/version.json"), `{"version":"0.8.0-alpha.1","app_name":"sidravia_gui"}`)
	cfg := config{version: "0.8.0-alpha.1", buildID: "test", goBin: "go", target: "linux-amd64", guiDirectory: gui, withCore: true, output: filepath.Join(t.TempDir(), "pair")}
	fb := &fakeBuilder{}
	paired := newFakeTool(cfg, root, fb)
	helpers := 0
	compile := paired.buildCredentialHelper
	paired.buildCredentialHelper = func(root, output, arch string) ([]byte, error) { helpers++; return compile(root, output, arch) }
	if err := paired.execute(io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(fb.calls) != 1 || helpers != 1 {
		t.Fatalf("Go runs %d, helper builds %d", len(fb.calls), helpers)
	}
	for _, kind := range []string{"gui", "core"} {
		single := cfg
		single.withCore = false
		single.output = filepath.Join(t.TempDir(), "single")
		folder := "portable"
		if kind == "core" {
			single.guiDirectory = ""
			folder = "core"
		}
		if err := newFakeTool(single, root, &fakeBuilder{}).execute(io.Discard, io.Discard); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"SHA256SUMS.txt", "sidravia-v" + cfg.version + "-" + cfg.target + "-" + kind + "-portable.tar.xz"} {
			want, err := os.ReadFile(filepath.Join(single.output, name))
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(cfg.output, folder, name))
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("paired %s differs: %v", name, err)
			}
		}
	}
	// Fail only the second archive. Neither package may escape staging.
	parent := t.TempDir()
	cfg.output = filepath.Join(parent, "failed")
	broken := newFakeTool(cfg, root, &fakeBuilder{})
	build := broken.build
	broken.build = func(env, argv []string) error {
		if err := build(env, argv); err != nil {
			return err
		}
		return os.Mkdir(filepath.Join(argv[slices.Index(argv, "-o")+1], "sidravia-v"+cfg.version+"-"+cfg.target+"-core-portable.tar.xz"), 0755)
	}
	if err := broken.execute(io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "core-portable.tar.xz") {
		t.Fatalf("expected second archive failure, got %v", err)
	}
	assertOutputAbsentAndParentEmpty(t, cfg.output)
}

func TestLinuxGUIBoundary(t *testing.T) {
	root := linuxGUIFixture(t)
	entries, err := readLinuxGUI(root, nil, "amd64")
	if err != nil {
		t.Fatal(err)
	}
	runner := slices.IndexFunc(entries, func(e archiveEntry) bool { return e.name == "sidravia_gui" })
	if runner < 0 || entries[runner].mode != 0755 {
		t.Fatal("missing executable Runner at the public path")
	}
	if _, err := readLinuxGUI(root, nil, "arm64"); err == nil {
		t.Fatal("accepted x64 ELF runner in ARM64 distribution")
	}
	armPaths := []string{"sidravia_gui", "lib/libflutter_linux_gtk.so", "lib/libapp.so", "lib/libsidravia_announcement.so"}
	for _, name := range armPaths {
		writeTestFile(t, filepath.Join(root, name), testELF(183))
	}
	if _, err := readLinuxGUI(root, nil, "arm64"); err != nil {
		t.Fatal(err)
	}
	for _, name := range armPaths {
		writeTestFile(t, filepath.Join(root, name), testELF(62))
	}
	writeTestFile(t, filepath.Join(root, "config/configurations.json"), "private")
	if _, err := readLinuxGUI(root, nil, "amd64"); err == nil {
		t.Fatal("accepted user state")
	}
	if err := os.RemoveAll(filepath.Join(root, "config")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"lib/libapp.so", "lib/libsidravia_announcement.so"} {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
		if _, err := readLinuxGUI(root, nil, "amd64"); err == nil {
			t.Errorf("accepted Linux GUI release without %s", name)
		}
		writeTestFile(t, filepath.Join(root, name), testELF(62))
	}
}

func TestWindowsCombinedDistributionBuildInfo(t *testing.T) {
	for _, target := range []struct {
		arch string
		pe   uint16
		elf  uint16
	}{
		{arch: "amd64", pe: 0x8664, elf: 62},
		{arch: "arm64", pe: 0xaa64, elf: 183},
	} {
		t.Run(target.arch, func(t *testing.T) {
			gui := t.TempDir()
			dlls := []string{"flutter_windows.dll", "msvcp140.dll", "vcruntime140.dll"}
			if target.arch == "amd64" {
				dlls = append(dlls, "vcruntime140_1.dll")
			}
			for _, name := range append(dlls, "Sidravia.exe") {
				writeTestFile(t, filepath.Join(gui, name), testPE(target.pe))
			}
			for _, name := range []string{"data/icudtl.dat", "data/flutter_assets/AssetManifest.bin", "data/flutter_assets/NOTICES.Z"} {
				writeTestFile(t, filepath.Join(gui, name), "runtime")
			}
			writeTestFile(t, filepath.Join(gui, "data/app.so"), testELF(target.elf))
			writeTestFile(t, filepath.Join(gui, "data/flutter_assets/FontManifest.json"), "[]")

			cfg := config{
				version: "0.6.0-alpha.1", buildID: "test", goBin: "go",
				target: "windows-" + target.arch, output: filepath.Join(t.TempDir(), "dist"),
				guiDirectory: gui, installer: true, withCore: true,
			}
			builder := &fakeBuilder{}
			if err := newFakeTool(cfg, setupRepoRoot(t), builder).execute(io.Discard, io.Discard); err != nil {
				t.Fatal(err)
			}
			inputDir := filepath.Join(cfg.output, "msi-input")
			metadata, err := os.ReadFile(filepath.Join(inputDir, "installer.json"))
			if err != nil {
				t.Fatal(err)
			}
			var input struct {
				Integration string `json:"integrationSha256"`
				Hash        string `json:"serviceCheckSha256"`
			}
			if err := json.Unmarshal(metadata, &input); err != nil {
				t.Fatal(err)
			}
			check, err := os.ReadFile(filepath.Join(inputDir, "msiservicecheck.exe"))
			if err != nil || string(check) != "FAKE-BINARY-./cmd/msiservicecheck" || input.Hash != sha256Hex(check) {
				t.Fatalf("incorrect machine MSI checker or digest: %v", err)
			}
			helper, err := os.ReadFile(filepath.Join(inputDir, msiIntegration))
			if err != nil || string(helper) != "FAKE-BINARY-./cmd/msiintegration" || input.Integration != sha256Hex(helper) {
				t.Fatalf("incorrect integration action or digest: %v", err)
			}
			if len(builder.calls) != 1 {
				t.Fatalf("combined distribution used %d builds, want one", len(builder.calls))
			}

			if !slices.ContainsFunc(builder.calls[0], func(arg string) bool {
				return strings.HasPrefix(arg, "-ldflags=sidravia/cmd/msiintegration=") && strings.HasSuffix(arg, " -H=windowsgui")
			}) {
				t.Fatal("MSI integration must link without a console")
			}

			portableName := "sidravia-v" + cfg.version + "-" + cfg.target + "-gui-portable.zip"
			portable := readZipContents(t, filepath.Join(cfg.output, "portable", portableName))
			installer := map[string][]byte{}
			payload := filepath.Join(cfg.output, "msi-input", "payload")
			err = filepath.WalkDir(payload, func(path string, info fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if info.IsDir() {
					return nil
				}
				name, err := filepath.Rel(payload, path)
				if err != nil {
					return err
				}
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				installer[filepath.ToSlash(name)] = data
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}

			names := []string{"sidraviactl.exe", "sidraviad.exe", "sidraviamanager.exe"}
			if portable[msiIntegration] != nil || installer[msiIntegration] != nil || portable[msiServiceCheck] != nil || installer[msiServiceCheck] != nil {
				t.Fatal("MSI action leaked into a distribution payload")
			}
			core := readZipContents(t, filepath.Join(cfg.output, "core", strings.Replace(portableName, "-gui-", "-core-", 1)))
			coreInventory := assertWindowsDistributionInventory(t, cfg, core, names)
			if coreInventory.PayloadKind != "core" || len(coreInventory.DesktopFiles) != 0 || string(core[layout.DescriptionName]) != layout.PortableCoreDescription || core["Sidravia.exe"] != nil || core[msiIntegration] != nil || core[msiServiceCheck] != nil || core["sidraviaupdater.exe"] != nil {
				t.Fatal("wrong Core payload")
			}
			for _, name := range names {
				if !bytes.Equal(core[name], portable[name]) || !bytes.Equal(core[name], installer[name]) {
					t.Fatal("program differs across packages", name)
				}
			}
			portableInventory := assertWindowsDistributionInventory(t, cfg, portable, names)
			installerInventory := assertWindowsDistributionInventory(t, cfg, installer, append(names, "sidraviaupdater.exe"))
			if _, present := portable["sidraviaupdater.exe"]; present {
				t.Fatal("portable ZIP contains the MSI updater")
			}
			if string(portable[layout.DescriptionName]) != layout.PortableGUIDescription ||
				string(installer[layout.DescriptionName]) != layout.InstalledDescription {
				t.Fatal("incorrect distribution layout")
			}
			if len(portableInventory.DesktopFiles) != 0 || !slices.Contains(installerInventory.DesktopFiles, "Sidravia.exe") {
				t.Fatal("incorrect desktop ownership")
			}
		})
	}
}

func assertWindowsDistributionInventory(t *testing.T, cfg config, entries map[string][]byte, names []string) packagefiles.Manifest {
	t.Helper()
	info := "ProductVersion: " + cfg.version + "\nBuildID: " + cfg.buildID + "\nTarget: " + cfg.target + "\nArtifactKind: distribution\n"
	for _, name := range names {
		data, present := entries[name]
		if !present {
			t.Fatal("missing program", name)
		}
		info += "BinarySHA256: " + sha256Hex(data) + "  " + name + "\n"
	}
	if got := string(entries["BUILD-INFO.txt"]); got != info {
		t.Fatalf("binary provenance does not match payload: got %q, want %q", got, info)
	}
	inventory, err := packagefiles.Decode(entries[packagefiles.Name])
	if err != nil || len(inventory.Files) != len(entries)-1 {
		t.Fatalf("ownership does not cover exact payload: %+v %v", inventory, err)
	}
	for _, f := range inventory.Files {
		data, present := entries[f.Path]
		if !present || sha256Hex(data) != f.SHA256 || f.Size != int64(len(data)) || f.Mode != 0644 {
			t.Fatal("ownership hash, size or mode mismatch", f.Path)
		}
	}
	return inventory
}

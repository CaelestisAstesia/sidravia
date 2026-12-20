# Development commands

Run from the repository root with Python 3 and the Go version pinned in `go.mod` on PATH. For GUI commands, pass the pinned Flutter executable with `--flutter /absolute/path/to/flutter` unless you have already configured the local default. Edit only the root `VERSION` to change the product version (one line, no leading `v`). Go embeds it. The build commands pass it to Flutter and derive Windows build numbers from it. For source builds, optional `--version` checks the expected value and cannot override it.
`dev.py` uses the existing verifier and distribution producer/consumer. It does
not install, authenticate, sign, upload or publish. `release download` makes only
the explicitly requested public HTTPS reads. Only explicit development
preview/integration modes start their own GUI or isolated fixture processes.

Choose one existing entry for the scenario; there is no new mandatory sequence:

| Scenario | Entry | Result to inspect |
| --- | --- | --- |
| Choose checks for a change | `check --recommend --base main` | Reasons, argv plan, manual gaps; nothing runs |
| Run selected daily checks | `check --scope … --format json` | Stage/source status, exact report path |
| Diagnose an existing run | `report <run> --format json` | Bounded failures, execution/evidence/cleanup |
| Windows execution | `vm --request … --format json` | Ordinary-user task, collected logs, task cleanup |
| Native acceptance | Existing platform fixture + `report --kind …` / `--native …` | Actual recorded checks; unrecorded cleanup and manual items |
| Distribution artifacts | [`task accept:distribution`](#distribution-acceptance) | Artifact receipts and pytest report |
| GUI regression | `visual capture` / `visual compare` | Matching environment and changed-case index |
| Local release candidate | `release prepare` / `release verify` | Exact local payload and signature checks |
| Public asset verification | `release download` | Explicit URL bytes, signature scope and unsigned extras |

For a local Go source run without an assembled bundle, use
`SIDRAVIA_DEVELOPMENT=1 go run ./cmd/sidraviactl ...` and select an isolated
`SIDRAVIA_NAMESPACE` for private test data. Assembled Linux development GUI
bundles carry a development description and build the private helper using
the same libsecret development headers as packaging. The environment shortcut is disabled
in distribution binaries, and a development layout provides no release update
candidate.

## Codex and other MCP clients

Use `dev_mcp.py` as a local stdio server for a **trusted POSIX checkout**.
It executes this checkout's `dev.py` and inherits the developer's permissions.
Tests, compilers, dependency resolution and request files can execute code or
follow external references. Review inputs and use client approval controls.
The adapter does not provide a sandbox or grant additional authorization.

For Codex, configure the server in the trusted project's local configuration.
Replace the example paths. Use the pinned Go on PATH and set
`SIDRAVIA_DEV_FLUTTER` to the pinned SDK if `.local/bin/flutter` is absent.
Set `SIDRAVIA_DEV_PYTHON` in the server environment to the absolute path of
the CLI Python if its packages (such as Pillow for visual checks) differ
from the MCP environment. Keep native dependencies consistent with the CLI.

```toml
[mcp_servers.sidravia-dev]
command = "/absolute/path/to/mcp-environment/bin/python"
args = ["/absolute/path/to/sidravia/tools/developer/dev_mcp.py"]
tool_timeout_sec = 3620
```

The optional server environment needs Python 3.11+ and `mcp==1.30.0`. The
script also declares its dependency for `uv run --script`. No SDK is needed
for the CLI. Run the protocol tests with the server interpreter from the root
using `python -m unittest tools/developer/tests/test_dev_mcp.py`.

Use `tools/list` for the live schemas. For example, call `check` with
`{"action":"recommend","base":"HEAD"}`, then
`{"scope":["python"],"python_test":["test_dev.py"]}` to plan. Add
`"action":"run"` to execute. Go package selectors start with `./`.
Call `report` with `{"path":"<returned report>"}` for stage or native
receipt inspection. Other tools are `visual`, `verify`, `benchmark`,
`manifest`, `package` (Core), `linux` (packaging), `preview` (check only)
and `release` (local metadata preparation or verification).
Use new output paths below `.local/`. Direct input file parameters accept
`.local/` or `.project/evidence/`, relative to the repository or absolute.
The CLI retains explicit control over VM requests, native integration,
Windows builds and MSI authoring, interactive preview and public downloads.

Read `structuredContent` schema version 1. `exit_code` belongs to the CLI,
while `status` describes the operation or recorded result. Reading a failed
receipt can yield exit code zero with status `failed`. Inspect `details` for
stage results, source validity and acceptance gaps. `report` and `output`
point to available receipts or requested products. Raw logs and environment
values stay out of the response. `error_code` identifies invalid input,
CLI failure, invalid result or the one-hour command timeout. After cancellation
inspect retained receipts before retrying. A failed run can leave outputs.

For new operations keep execution in the CLI, expose typed inputs and a
machine-readable receipt, then register the approved request in `dev_mcp.py`
and exercise the normal CLI parser and stdio client in the adapter tests.
Do not expose free-form commands, environment overrides or toolchain paths.

## GitHub workflow checks

Run [actionlint](https://github.com/rhysd/actionlint) from the repository root
after changing `.github/workflows/`. Verify uses the same Go/Python verifier
as `dev.py verify`; its Windows GUI job runs native CMake policy tests, Flutter
analysis and tests, then builds the runner.
For workflow-only edits, `dev.py check --recommend` points to actionlint and
the affected hosted steps. Other changed files still select their own local
product checks. A local suite does not exercise the hosted runner or artifact
handoff.

Package validates the shared version with the Go distribution producer before
starting the build matrix. The preflight emits the Windows PE build number used
by both Windows architectures and exercises the combined Windows ZIP and MSI
input producer with fixtures before any Flutter build. Native Windows payload
construction, portable archive acceptance, Wixl setup, MSI authoring, and Linux
portable and system packaging each have their own step results. Package reads `VERSION` from the selected commit.

When a change affects the shared payload, its manifests, or release-input
handoff, exercise Package on the candidate commit and
inspect the affected archives and receipts. Verify covers source tests and
compilation. Native installer acceptance covers the installed form and its
lifecycle.

For a transient job failure with unchanged inputs, rerun only failed jobs
from the existing run. If a native acceptance fixture changed after packages
were built, verify the intended source, architecture, and hashes of the
retained packages and run only the affected scenarios. Rebuild the component
whose source or build inputs changed.

## Windows desktop IPC acceptance

`tools/developer/windows_gui_ipc_acceptance.ps1 -OwnedRoot <prepared-sandbox>`
runs Release GUI/backend IPC smoke, native close-to-tray and explicit exit, and
the Flutter Windows integration test. `-Stage Smoke|Exit|Integration` selects
one phase. Use a native Flutter SDK and matching binaries in a separate sandbox
for each x86_64 or ARM64 host. Include the source commit’s `VERSION` next to `gui/`. Smoke checks the GUI relay process and the
legacy WebSocket snapshot separately. Integration exercises real pipe traffic,
stale generation rejection and idle reuse. The default All builds the production Release bundle. Running Smoke
or Exit alone requires an existing Release bundle from a prior build. The harness uses the existing sandbox ownership marker and loopback
profile. The Flutter test stays under `gui/integration_test/`; the native exit
harness stays under `gui/tool/` so Flutter can build its alternate entry point.

## Offline interactive GUI preview

```bash
python3 tools/developer/dev.py preview --flutter /absolute/path/to/flutter
python3 tools/developer/dev.py preview --check --flutter /absolute/path/to/flutter
```

The first command serves the existing Flutter offline demo at
`http://127.0.0.1:7357`; `--port` changes the loopback port. `--flutter` selects
the pinned SDK executable (default `.local/bin/flutter`). The version must
match `gui/.flutter-version`; dependencies use `--enforce-lockfile`.
`--check` runs analysis, the offline demo/layout tests, and its Web build.
Both modes use local CanvasKit resources rather than a rendering CDN.
CanvasKit cannot discover desktop fonts. The helper temporarily copies a
Chinese-capable host font into an ignored, owned `gui/web/assets/preview-font-*`
directory and loads it only in the demo. Linux selects it through Fontconfig;
Windows uses Microsoft YaHei. `--font /path/to/font.ttf` overrides the choice.
The temporary source copy is removed on exit; the checked Web build retains its
copy for local viewing. Native product bundles do not contain this preview font.
Invoking Flutter's demo target directly without this define may fetch fallback
fonts from the network.

Widget capture modes require `--dart-define=SYSTEM_FONT_MANIFEST=/absolute/path.json`.
The JSON maps platform font family names to lists of installed font file paths;
it supplies real fonts to the test runner, whose system font discovery is disabled.
Ordinary widget tests still run without this capture-only input.

The demo reuses production pages with fictional in-memory clients and settings.
It does not launch the daemon, read production credentials, contact the school,
or register PATH/autostart. Browser refresh resets the demo. Press `r` for hot
reload, `R` for hot restart, and `q` or Ctrl+C to stop the foreground server;
refresh the browser if it has not picked up an update. A Web hot restart produced
a `disposed EngineFlutterView` assertion during acceptance; its cause is not yet
established. Refresh recovered the page, and ordinary hot reload plus subsequent
interaction produced no new errors. Prefer `r` and refresh after `R`.
Native tray, notifications,
window controls and announcement hosting still require desktop verification.

```bash
python3 tools/developer/dev.py verify --scope go --go-checks native
python3 tools/developer/dev.py verify --scope go --go-checks cross
python3 tools/developer/dev.py verify --scope all
python3 tools/developer/dev.py benchmark --scope go --go-checks full --runs 3 --cache cold-warm
```

Use `--go /absolute/path/to/go` when the pinned Go is not on PATH. Normal runs
preserve Go's configured/default compile cache; do not allocate a new cache per
task. Tests still use `-count=1`, which reruns tests without discarding compiled
objects. `--jobs 2` bounds independent cross-compilation commands (1–4 supported);
Go retains its own compiler scheduling. All existing cross targets are checked.
Native tests and vet retain their order. For a small code change, use ordinary
`go test -count=1 ./affected/package/...` rather than requiring a full matrix.

Verification, benchmark and core packaging invocations write a unique report and complete logs under
`.project/evidence/build-efficiency/` by default (`--reports` overrides it).
Reports contain source commit, dirty status, byte fingerprint, tool/cache/host
metadata, command exits and timings. Failed checks return nonzero; source changes
during measurement invalidate the result. `cold-warm` uses one temporary empty
Go compile cache for the first run and reuses it for subsequent runs, then removes
it. Module/download and OS caches are not cleared. Compare repeated runs with the
same flags and uncontended host; the first existing-cache run has unknown warmth.

## Incremental Windows GUI and distribution

Run from Windows or WSL with Windows PowerShell interop:

```bash
python3 tools/developer/dev.py windows
python3 tools/developer/dev.py windows --check-gui
python3 tools/developer/dev.py windows --package --windows-python 'C:\Python314\python.exe'
```

The Python path is an example. Supply your installed native executable. Defaults are `D:\Tools\Flutter\3.47.0\flutter\bin\flutter.bat`,
`C:\Program Files\Go\bin\go.exe`, and workspace
`D:\Tools\Sidravia\build-workspace`. Override with `--flutter`, `--windows-go`,
`--workspace`, and `--version`. No tool is downloaded or installed automatically.

The helper accepts only a new empty directory or its own marked workspace and
holds an exclusive lock. It synchronizes tracked source by SHA256, retains
unchanged file timestamps, removes only previously owned stale source files, and
keeps Flutter/CMake and Go caches on the native Windows filesystem. Interrupted
syncs retain ownership of partly copied files for the next run. Source must have
no untracked, nonignored files; build-only runs may be dirty and say so.

Every GUI request first matches the SDK's framework version against
`gui/.flutter-version`, then executes locked dependency resolution and incremental Release
compilation; there is no routine `flutter clean`, fresh source copy, or skip based
on EXE existence. `--check-gui` additionally runs analyze and GUI tests, stopping
on failure. Plain build-only success is not test acceptance. The package path
requires a clean commit, rechecks staged source bytes after compilation, invokes
`tools/build`, then `verify_distribution.py --smoke`. It also produces and verifies
a separate Windows core portable archive without GUI or an installer. The
report records `distribution` (containing `portable`, `core` and `msi-input`) and `core_distribution` (the Core directory). Smoke invokes only allowed
help commands, never the installer or GUI. Reports/logs/artifacts are in the
workspace's unique `runs/` directory. Each stage streams stdout and stderr to
separate files. The helper bounds stage execution to 900 seconds and output
drain to 5 seconds; direct PowerShell callers can override `-StageTimeoutSeconds`.
On failure it saves the report, then exits. A Windows job contains this dedicated
PowerShell process and its descendants, so exit also terminates its owned tools.
Invoke the helper as a separate process (`-File`), never dot-source it.

Successful native compilation does not prove
GUI interaction, installation, notification delivery or campus behavior.

### Author Windows Installer packages locally

On Linux use a clean checkout of the exact native build commit. Copy the
`msi-input` directory from the Windows distribution above, preserving its
`installer.json`, `payload/` and two architecture-matched embedded actions. Both MSIs use `msiintegration.exe` for optional first-install login tasks and user PATH changes without opening a console. Only the machine MSI embeds `msiservicecheck.exe`, a read-only, no-argument deferred action. Neither executable belongs in the installed files or portable archives. Reuse the pinned toolchain from
`bash packaging/windows/msi/build-toolchain.sh /path/to/msi-tools`.

```bash
python3 tools/developer/dev.py msi --input /path/to/msi-input \
  --toolchain /path/to/msi-tools --output /path/to/new-msi-pair \
  --build-id "$(git rev-parse HEAD)"
```

Choose a new directory outside the input and the tracked source tree.
The existing MSI author verifies each package against the native payload.
The command checks both receipts against the same native file manifest
before exposing the per-user `-setup.msi` and system `-system-setup.msi`
alongside their `.msi.json` receipts. A failed run may leave an empty
directory. The default target is `windows-amd64`. Use `--target windows-arm64`
to build both ARM64 packages. Both architectures check the input against
the root `VERSION`.

The Package workflow uses this same command. Its separate
`sidravia-vVERSION-windows-ARCH-system` artifacts contain the unsigned
machine MSI and receipt for each architecture (`amd64` and `arm64`). Release
staging checks that each pair shares its payload and product version and
lists all four packages in `SHA256SUMS.txt`. Only per-user packages enter the MSI update manifest.
System installations use the system MSI for manual upgrades.
These unsigned local packages still need isolated native
installation and upgrade acceptance. This command does not publish them.

### Verify Windows service replacement

Use a disposable Windows x64 guest and two distinct, receipt-verified MSI
versions built with the same service component identity. Keep the user and
machine scopes separate. The shared payload does not imply shared privileges.

1. Install the older machine package and grant the interactive local administrator
   access. Stop the service. Record the installed product, daemon hash, service
   start type and equality checks for the operator, service DACL and registry
   permissions. Keep identities and raw security descriptors out of reports.
2. Start the newer MSI from the filtered desktop. Check cancellation first,
   then approve UAC. Verify both the new install and nested old removal.
   In the verbose Installer log, check actual execution of both deferred
   `CheckServiceIntegrity` actions, not only the scheduling return codes.
   Neither transaction should reinstall the service. Repeat with automatic
   and manual startup and confirm ordinary start and stop still work.
3. In separate negative runs, use another local administrator and alter the
   service DACL. Expect rejection before replacement. In a disposable unsigned
   test copy with its own package code, inject a failing Type 19 action between
   RemoveExistingProducts and InstallFinalize. Verify restoration against the
   original snapshot, then retry with the unchanged new package.
4. Confirm a per-user MSI cannot take over the machine installation. Restore
   manual startup before revocation, revoke and uninstall. Verify the service,
   registration and product are absent. Install, upgrade and uninstall the user
   pair without elevation.

Exit codes 41–43 identify the invoking account, ownership checks and operator
registration respectively. The deferred checker uses 44–47 for SCM access,
stopped state and descriptor retrieval, 48–52 for protected registration and
ACL checks, and 53 for the execution context. A final 1603 alone cannot
identify the rejected check.

## Core distributions

The supported delivery matrix is smaller than the Cartesian product of UI,
OS, architecture and package format:

| Target | Graphical program | Complete headless program |
| --- | --- | --- |
| Windows x64 and ARM64 | Architecture-specific MSI and GUI portable ZIP | Core portable ZIP or Core selection in the same MSI |
| Linux amd64 and arm64 | GUI portable tar, Fedora RPM, Debian DEB | Core portable tar, Fedora core RPM, Debian core DEB |

The packaging workflow produces Windows MSI packages, portable archives and Linux system packages. Windows ARM64 uses a native ARM64 payload and Windows Installer. The artifact receipt identifies the OS and architecture. Native lifecycle acceptance and formal signing are separate steps.

Distribution archives use `-gui-portable` or `-core-portable` before the extension. The release stages Windows ZIP and Linux XZ for both payload kinds. Linux builds require XZ Utils 5.8.3.

From a clean Linux amd64 checkout, choose an absent output directory whose parent
exists (the repository's ignored `dist/` path is suitable):

```bash
python3 tools/developer/dev.py package --output dist/linux-amd64
python3 tools/developer/dev.py package --target linux-arm64 --output dist/linux-arm64
python3 tools/developer/dev.py package --target windows-arm64 --output dist/windows-arm64
python3 tools/developer/dev.py package --target windows-amd64 --output dist/windows-amd64-core
```

The Go core producer omits CGO and uses an ARMv8.0 baseline on ARM64. Linux
distributions also build the private `libexec/sidravia-credential-helper` using
a target C compiler (`CC` or `cc`) and `pkg-config libsecret-1`. Install
`libsecret-devel` on Fedora or `libsecret-1-dev` on Debian to produce the
portable archive. RPM and DEB install the helper relative to the real daemon
with the system libsecret runtime dependency. Linux portable users need
`libsecret-1.so.0` from their distribution.
The verifier checks archive contents and Go binary metadata for every target,
and runs help smoke for a matching native Linux architecture. Cross-build
receipts cover file contents only. GUI distribution builds use the native
target Flutter engine and plugins.

The full commit is passed as build-id; producer and consumer remain the existing
implementations. Windows GUI distribution must use `windows --package`, which builds
the GUI from synchronized source. A generic existing GUI directory is not accepted
as proof of current source. Go `trimpath`'s `embedded_identity=not_recorded`
limitation remains; source/build receipts and byte hashes are not independent
runtime identity proof.
The `package` entry is always headless, including Windows x86_64: it has no GUI or
installer input. It builds without Flutter or a Windows graphics toolchain.

Keep the latest useful build and evidence; do not automatically retain every log
or create new task caches. Remove only a helper-owned inactive run directory when
its result is no longer needed. Preserve the shared cache and active candidate.

## Updater commands

`sidraviactl update check` reads release metadata directly. For portable
installations it offers the matching release for a manual replacement.
Linux RPM and DEB follow their system package managers.

Windows MSI includes `sidraviaupdater` with Core. Run `update download
--candidate ID`, `update apply --candidate ID --confirm`, and `update status`.
The MSI's installed features determine whether the existing installation has
Core only or both Core and Desktop. The updater authenticates the signed
release manifest and whole package, coordinates application exit, and resumes
the accepted installation after Windows Installer finishes. If the new MSI
commits and the old product stays registered, `update recover --confirm`
retries cleanup. The install gate protects startup during the transaction.

## Native Linux desktop development

Use the pinned Go and Flutter SDKs. On Fedora install native RPM build/runtime
headers: `clang gtk3-devel libayatana-appindicator-gtk3-devel webkit2gtk4.1-devel wayland-devel`
(CMake, Ninja, pkg-config and C++ standard-library development files are also
required). The integration fixture also uses system Python GObject bindings
(Fedora `python3-gobject-base`) and the current Wayland/session D-Bus. Ayatana supplies the StatusNotifier tray menu; WebKitGTK supplies an
in-app, ephemeral announcement view. No custom window positioning is promised
under Wayland: the compositor controls placement and focus.

```bash
python3 tools/developer/dev.py linux --check-gui
python3 tools/developer/dev.py linux --integration
```

The first command checks shared native frame geometry and builds a development bundle with exact sibling CTL/daemon
binaries; it does not start or install it. The second runs the isolated synthetic
fixture under the current desktop session, with its own namespace and XDG roots;
it never loads production accounts or sends campus authentication traffic. Tests
may briefly show windows. Neither command registers user autostart. They do not
produce RPM/DEB/Flatpak packages or establish Windows native acceptance.

Set `SIDRAVIA_GUI_TEST_OPEN_DESKTOP=1` for the additional native browser/folder
dispatch checks; regular frame/lifecycle regression does not repeatedly open
external desktop windows.

The GTK3 runner explicitly announces client-side decoration on Wayland. Where
`xdg_toplevel_icon_manager_v1` is advertised it submits immutable icon pixels;
this does not install a desktop entry. The owned Release fixture retains a short
Wayland trace and checks the KWin client-decoration acknowledgement and icon
submission/commit; client-area screenshots alone cannot prove those boundaries.

### Linux GUI portable candidate

From a clean isolated candidate on Fedora 45 x86_64:

```sh
python3 tools/developer/dev.py linux --check-gui
mkdir -p .local
python3 tools/developer/dev.py linux --package --output .local/linux-portable-output
```

The fixed Flutter SDK builds the GUI with the name from `VERSION`. The existing
Go distribution producer rebuilds version-bound sibling tools and owns public
profiles/portable marker; the consumer verifies exact bytes and executable modes.
Formal packaging skips development CTL/daemon builds. Desktop path_provider does
not use JNI; its Android-side native plugin must not compile or enter either
desktop GUI payload. Native CMake installs binary AssetManifest.bin rather than
the web-only JSON wrapper. Producer and consumer reject build/debug artifacts,
unsupported Java libraries and fonts outside the declared font manifest; every
declared font must also be present. Runtime data and license directories still
follow Flutter/plugin contracts rather than an exhaustive product allowlist.
Source identity is checked across compilation and consumption. Flutter 3.47 Linux
forwards the compiled Dart build name but omits it from asset assembly; packaging
stamps version.json and both producer/consumer check its actual version. For
`--output <directory>`, the sibling `<directory>.producer/` retains `gui/`
(the exact release request `guiDirectory`) and `receipt.json`. Keep this evidence
with its candidate locally. Upload only the distribution assets. No installation, account autostart,
release upload or signing is performed. Runtime requirements and movement rules
are shipped in `data/linux-portable.md` from `docs/linux-portable.md`.
Supplemental links in that copy point to the exact producer revision and need network access. The copy keeps first connection, data migration, and service recovery steps readable offline. Update the docs source for future packages. Published package bytes retain the documentation from their build revision.

After producing the archive, accept that exact clean-source package on the
current KDE/Wayland desktop with:

```sh
python3 tools/developer/dev.py linux --verify-package .local/linux-portable-output/sidravia-v$(cat VERSION)-linux-amd64-gui-portable.tar.xz
```

This checks the local producer receipt before extracting into an owned directory
with spaces. It launches only a synthetic namespace, exercises configuration and
three core restarts through production typed desktop IPC; packaged CTL uses its GUI restart contract, exits through the real tray, moves the
entire directory, then checks crashed-owner cleanup. It does not perform campus
authentication or register the current account for autostart.

### Linux announcement native acceptance

`python3 tools/developer/dev.py linux --announcement-integration` builds the real GTK/WebKit
announcement adapter and runs it against an owned loopback HTTP server. It checks
redirects/anchors/script navigation, engine-marked gesture dispatch to an isolated
XDG URI handler, close/reopen generations, network/download/process failures and
the actual 30-second deadline. It does not contact school pages or modify the real
account's URI handlers. Physical mouse clicks and the real default browser remain
separate desktop acceptance. Both native URL adapters use the shared navigation
intent policy; Windows keeps its existing IUri parsing and test cases.

Linux system integration acceptance uses private HOME/XDG roots in the portable
fixture. It registers and removes command links, starts the GUI through its link,
moves the package after deregistering, launches the generated GUI/background XDG
entries, checks repeated background launch keeps its generation, and stops it
through PATH-resolved CTL. Registration changes are checked not to adopt/stop the
running owner. No real account autostart/PATH/shell profile is modified. Unit
boundary tests also cover old GUI entry migration, conflicts, quoting, missing
PATH/shadowed commands, Fedora public skeleton shell lookup, namespace isolation
and nonblocking interprocess maintenance locking.

### Local unsigned Fedora RPM (x86_64 and aarch64)

RPM tools are system RPMs (`rpm-build`, `desktop-file-utils`, `bubblewrap`), not
project-downloaded replacements. Build the verified clean-source GUI portable
first, then wrap that exact payload. The RPM replaces the portable layout description with the installed declaration and excludes the portable file inventory. CTL checks GitHub Releases metadata and reports package-manager ownership for downloads and installation. The RPM uses `/usr/lib64/sidravia` plus package-owned `/usr/bin` links, desktop entry,
and icon. Reviewed Python pre/preun scriptlets coordinate only this installation;
no account scan or automatic autostart registration is performed. Initial support
and user-data/upgrade rules: [linux-rpm.md](../../docs/linux-rpm.md).

```sh
mkdir -p .local
python3 tools/developer/dev.py linux --package --output .local/rpm-portable-input
python3 tools/developer/dev.py linux --rpm .local/rpm-portable-input/sidravia-v$(cat VERSION)-linux-amd64-gui-portable.tar.xz --rpm-release 1 --output .local/rpm-r1
python3 tools/developer/dev.py linux --rpm .local/rpm-portable-input/sidravia-v$(cat VERSION)-linux-amd64-gui-portable.tar.xz --rpm-release 2 --output .local/rpm-r2
python3 tools/developer/dev.py linux --verify-rpm-upgrade .local/rpm-r1/sidravia-0.5.0~alpha.1-1.x86_64.rpm .local/rpm-r2/sidravia-0.5.0~alpha.1-2.x86_64.rpm --flutter /absolute/path/to/flutter
```

Every RPM has a sibling `.rpm.json` producer/consumer receipt binding source,
input SHA256, output SHA256, exact file digests/modes/links and dependencies.
The producer assembles the RPM, receipt and checksum before publishing the
directory. An interrupted destination reservation is empty and remains
reserved. Retry with a new output directory.
Wrapping an already verified portable payload does not probe or build Flutter.
Prereleases map to RPM `~`, sorting before the final version. No signing or
repository upload is performed. The candidate is an upstream binary package;
private Flutter runtime and font licensing prevent assuming Fedora repository
eligibility. Full bundled notices remain in the payload.

GUI acceptance requires user namespaces, a KDE/Wayland session, and the pinned
Flutter SDK. Core acceptance does not use Flutter or Wayland. The fixture snapshots the
host RPM SQLite inventory read-only, installs/updates/erases in a newly owned
private root, with dependency checks enabled. If the host already has a
Sidravia RPM, the fixture checks ownership, omits the application paths from
the borrowed filesystem and excludes that RPM only from the cloned database
without running scripts or triggers. The receipt lists excluded packages.
Unmanaged or ambiguous installations fail before the transaction.
Installed binaries run through
Bubblewrap over read-only host libraries and private HOME/XDG/namespace. A
common private user/PID namespace and private session bus give the maintenance
root a real process view without access to host production processes. Only the
Wayland socket is shared; this fixture does not re-accept KDE tray delivery. It
checks live GUI upgrade/removal, live headless removal, refusal of an unresponsive
GUI, startup gate recovery, preserved/inactive TryExec entries and an independent
portable daemon. It also checks installed IPC/configuration/preferences/core restart, update
ownership refusal, and persistence across upgrade/removal. No host RPM install,
real autostart registration or campus request is involved. This is not a clean
Fedora dependency-solving/install-image test. Receipts/logs stay in the owned
`.local/linux-rpm-fixture-*` until reviewed and explicitly cleaned.

### Core-only Fedora RPM

The `sidravia-core` package includes CTL, daemon and institution profiles without
GUI libraries or desktop integration. It conflicts with
the full `sidravia` package because both own the same installation paths.
Use the exact verified core portable archive from the current clean source:

```bash
python3 tools/developer/dev.py linux --rpm-core dist/linux-amd64/sidravia-v$(cat VERSION)-linux-amd64-core-portable.tar.xz --output dist/rpm-core
```

Use an absent output directory with an existing parent. Core RPM lifecycle
acceptance uses the existing `linux --verify-rpm-upgrade OLD_RPM NEW_RPM` entry.
Use the matching native Fedora architecture for the RPM producer.

### Debian packages

Use Debian 13 on the target architecture. Install the build dependencies in the Debian control file and the native Linux GUI build dependencies for a desktop payload. Build the matching portable payload from a clean checkout using the commands above. The Debian producer invokes debhelper and dpkg-buildpackage; GUI shared-library dependencies are calculated by Debian tools. Core and GUI package names are mutually exclusive. The Debian upstream version encodes a prerelease with a tilde; the packaging revision is controlled by `--deb-revision`.

```sh
python3 tools/developer/dev.py linux --deb "$GUI_PORTABLE" --output "$NEW_GUI_DEB_OUTPUT"
python3 tools/developer/dev.py linux --deb-core "$CORE_PORTABLE" --output "$NEW_CORE_DEB_OUTPUT"
```

The repository keeps the Debian recipe in `packaging/linux/debian/`. The
producer copies it to `debian/` in the temporary source tree used by
`dpkg-buildpackage`. Each package's maintainer scripts embed the shared Linux
maintenance operations alongside its own transaction callbacks.

Use APT to install the selected local DEB. See [Debian installation and removal](../../docs/linux-deb.md).


## Isolated account-business fixture

Run this command from the worktree root in a Linux Wayland session with the
pinned Go and Flutter SDKs, the native desktop build dependencies above,
`libsecret-devel` (Fedora) or `libsecret-1-dev` (Debian), and `dbus-run-session`.

```bash
python3 tools/developer/dev.py linux --business-integration --flutter /path/to/flutter/bin/flutter
```

The command may briefly show a real Flutter window. The test fills the account
and password fields, saves, then uses the home controls to connect, disconnect,
and repeat the cycle. It checks the rendered balance and notice, the same
Session's read-only CTL status and watch events, and login, keepalive and logout
counts from the synthetic loopback peer. It also checks that saving alone
starts no session and that stopped business data is retained across the stop.

The fixture uses a temporary HOME, XDG directories, namespace and private
session bus. Closing the window runs the application's shutdown path and
checks that the daemon and its runtime file disappear. The integration binding
acknowledges the final GTK quit request so Flutter can report the test result
before the harness closes its window.

Use the printed `result.json` path for the source and artifact hashes, phase
timings, observed state categories, Flutter exit status and cleanup outcome.
The final packet counts include any traffic during shutdown. The test checks
the packet counts for each action before moving on. The fixture verifies that
the UDP port can be rebound and removes the temporary data and logs.
UI waits are capped at 20 seconds, each CTL query at 10 seconds, and the Flutter
build and test command at 240 seconds. This scenario covers a native Linux
development build and synthetic credentials. Release packages, compositor
input delivery, system wallet prompts and campus authentication require their
own tests.


## Fedora → Windows VM execution and evidence

`dev.py vm` connects the existing QEMU guest agent to existing Windows commands.
It neither logs in a user nor changes VM accounts, permissions, networking or
production installations. The requested test user must already have a loaded
interactive desktop. Test processes run with its limited InteractiveToken;
QGA's SYSTEM token is used only for transport, scoped setup and task management.

```bash
python3 tools/developer/dev.py vm --request tools/developer/requests/windows-native.json --domain sidravia-test \
  --guest-root 'C:\Users\testuser\dv' \
  --guest-user testuser --windows-python 'C:\DevTools\Python\python.exe'
```

Supply the identity and paths of an authorized isolated VM and its ordinary-user desktop.
Keep the dedicated root short because some Windows file APIs retain MAX_PATH limits. No machine-wide long-path
policy is changed by this tool.
`--domain` names the authorized VM. `--uri` defaults to `qemu:///session`.
The sample request invokes the command-runner contracts, existing Windows builder
safety tests. Its Go and Python paths must already exist. The MSI lifecycle runs separately with a fixture built for the target architecture.

For a UAC preflight on the same authorized disposable VM, substitute
`--request tools/developer/requests/windows-uac.json`. The probe reuses the interpreter selected by `--windows-python`. The usual VM snapshot
and limited task still apply. For a read-only check from an existing guest
shell, run `python -B tools/developer/windows_uac.py` directly. The probe
reports EnableLUA, the current session and token facts as JSON on stdout
(`windows-uac.stdout.log` in the VM run). Only an active medium-integrity
limited token with a deny-only Administrators group and EnableLUA set passes.
SYSTEM or an elevated shell cannot prove the daily-user context. The probe
checks neither live account eligibility nor linked-token access, and cannot
replace service acceptance.

The root must be an empty/new dedicated directory below that user's profile or
already carry this tool's ownership marker. Runs are unique, source is copied
from an exact SHA256 manifest, and a local VM lock is shared across worktrees.
A small temporary task starts a dedicated kill-on-close Job wrapper. Each
Windows command gets a dedicated Python worker and nested Job so even a parent which exits first cannot
leave children between stages. Timeouts stop the sequence; final cleanup stops
only this UUID task and removes its registration. No process-name kill, password,
automatic login, HTTP server or global `safe.directory` exception is used.
Source ZIPs and failed fixtures remain under the owned run, not in user data.
Shared Go/Pub caches and the existing Windows builder workspace are retained.

Requests are UTF-8 JSON (UTF-8 BOM is accepted), schema 1:

```json
{
  "schema": 1,
  "environment": {"PYTHONUTF8": "1"},
  "stages": [
    {
      "name": "example",
      "argv": ["C:\\DevTools\\Python\\python.exe", "-c", "print('中文 空格')"],
      "cwd": ".",
      "timeout_seconds": 30
    }
  ]
}
```

`argv` is an array, not a shell string. Shells are used only when explicitly named
as the executable. VM cwd is relative to the source snapshot. Literal tokens
`{source}`, `{run}`, `{workspace}` expand in argv and environment values; other
braces are unchanged. Environment entries may also be set per stage. Do not put
credentials in requests, argv or logs. Unknown keys, duplicate stage names,
case-ambiguous environment keys and escaping cwd/source paths are rejected.
Stages have a 900-second default timeout (maximum 3600); `--timeout` bounds the VM
task (default 1800, maximum 21600). A failure leaves later stages `not_run`.

Default stdout is a short stage summary with a bounded failure excerpt.
`--format json` emits one JSON result on stdout, with progress on stderr. Complete
UTF-8 reports, exact request/source manifest and separate raw stdout/stderr logs
are under the selected `--reports` directory. Even a timeout/interruption attempts
to stop the owned task and collect the partial report/logs. Execution, evidence
collection and cleanup errors remain distinct; uncertain cleanup is a failure.
Host and guest source changes both invalidate acceptance. Snapshots carry host
source identity; their temporary Git index is not a new claimed source commit.

For a Windows GUI build, use the same request schema to invoke existing
`build_windows.ps1` with `-SourceRoot {source}`, `-ManifestPath {run}\manifest.json`
and `-Workspace {workspace}`, plus the existing pinned SDK arguments. That helper
continues to own incremental source sync, caches, compiler logs and packaging
receipts; its report location appears in the captured command log. VM execution
itself does not imply that optional GUI/package checks were requested or passed.

## Combined local checks and formatted results

Use `dev check` for daily verification. Existing `verify`, `benchmark`, platform
builders and distribution receipts remain supported; this entry composes them
with the same schema-1 stage runner and text/JSON formatter used by `vm`.

```bash
# Default: Go native + Python. Cross builds and GUI are explicit selections.
python3 tools/developer/dev.py check
# A local change: rerun only selected packages / developer-tool test files.
python3 tools/developer/dev.py check --scope go --go-package ./internal/update/...
python3 tools/developer/dev.py check --scope python --python-test test_validation_run.py
# Shared GUI checks once, with an optional offline Web and/or Linux build.
python3 tools/developer/dev.py check --scope gui --preview-build --linux-build
python3 tools/developer/dev.py check --scope gui --gui-test test/preview/offline_demo_test.dart
# Combine scopes, inspect a machine-readable plan, or request one JSON result.
python3 tools/developer/dev.py check --scope go --scope python --scope gui --plan
python3 tools/developer/dev.py check --scope python --format json
```

Scopes and explicit test selections are deduplicated. `--go-checks` defaults to
`native`; `cross` or `full` use the existing verifier's bounded `--jobs` scheduling.
Targeted Go packages run `go test -count=1`, vet and diff checks; they do not claim
full repository/cross verification. Selected Python filename patterns are below
`tools/developer/tests`; omitting them runs the existing Python scope, including
mock-server and acceptance-tool tests. Omitting GUI test selections runs the
complete Flutter suite. No dependency resolution, analysis or GUI test stage is
repeated merely because both build outputs are selected. The existing Linux
builder still revalidates its dependencies and owns sibling binary generation;
`--linux-build` is build evidence, not native policy/integration/RPM acceptance.
Continue using the existing explicit Linux acceptance modes for those tasks.

`--plan` writes only a UTF-8 JSON argv/cwd/timeout plan to stdout, without executing checks/builds
or creating an evidence directory (Git/source identity is still read). Execution writes exact `request.json`, atomic
`report.json` and raw per-stage stdout/stderr logs to one unique evidence folder.
Human output lists status/name/time, a bounded failure excerpt and report path.
`--format json` produces one JSON object, never compiler output mixed into JSON;
progress goes to stderr. Child commands keep their native log bytes (the tool's
own JSON is UTF-8); non-UTF-8 diagnostics use replacement characters only in the
human excerpt, preserving the original log for diagnosis.

Stages stop on failure, launch error or timeout; remaining stages are `not_run`.
The report uses `passed`, `failed`, `timed_out`, `not_run` and interruption states
rather than treating an absent command as success. Both command argv and cwd are
recorded; environment overrides are in the request, not echoed in the summary.
Source commit/status/byte fingerprint before and after prevent concurrent edits
from producing a false acceptance. Run GUI checks, `preview`, visual capture and
Flutter operations under `linux` one at a time in a worktree. They share a lock and
report contention before using the same generated state. Go-only and Python-only
checks can still run during a preview. With `check --linux-build`, the final Linux
build acquires the lock after the preceding checks release it. Use
separate worktrees for parallel Flutter development, including direct Flutter
commands or older developer tools. Go/Flutter/Pub caches stay at their existing
locations. There is no automatic
package build, installer execution, test retry, Git commit or release operation.

## Recommend checks from a Git diff

```bash
# Staged + unstaged + nonignored untracked changes against HEAD.
python3 tools/developer/dev.py check --recommend
# Include committed branch changes as well as current local edits.
python3 tools/developer/dev.py check --recommend --base main
```

This is a read-only JSON recommendation, built by the existing `check` planner.
It never runs tests/builds, resolves dependencies, acquires locks or writes
evidence. Output contains the exact resolved base commit, source identity,
per-path reasons/scopes/manual requirements, a schema-1 command plan, an argv
array for ordinary `check`, and explicit `not_covered` boundaries. Like `--plan`,
it emits JSON even when `--format` defaults to text. `--format` selects the format
of the suggested execution command. Inspect/customize that command before use;
there is no automatic execution or claim of acceptance. Run it in `command_cwd`
with the usual pinned-tool environment; argv is an array, not a shell string.

`--base` compares that exact commit tree with the worktree, **not a merge base**.
Renames include old and new paths, deletions remain visible, and NUL-delimited
Git output preserves spaces/Unicode/newlines. Ignored local/private files are
excluded. Invalid bases and source changes during planning fail explicitly.
Do not combine recommendation with explicit scope/test/build selections;
ordinary `check` still accepts them unchanged. `--base` is recommendation-only.

Rules deliberately select existing whole scopes rather than guessing an import
graph: Go changes use native repository checks to include reverse dependents;
platform-specific Go filenames and module changes additionally recommend the
existing cross-compile contracts. GUI changes select shared analysis/tests,
with affected-page visual or native acceptance called out separately. Developer
Python/mock/acceptance-tool changes select the existing Python suite. Delivery
scripts/CI and unknown paths conservatively select all three scopes and require
manual review. Documentation/metadata-only or clean diffs produce no executable
check command, never the default Go/Python selection. No recommendation certifies
native behavior on other platforms, installation/update, campus or release state.

## Inspect an existing check or VM receipt

```bash
python3 tools/developer/dev.py report /absolute/path/to/run-directory
python3 tools/developer/dev.py report /absolute/path/to/report.json --format json
python3 tools/developer/dev.py report /absolute/path/to/run-directory --stage gui-tests --tail-bytes 4000
```

This read-only command consumes existing schema-1 `check`, `vm`, command-sequence
and `visual capture` stage reports. It does not run tools, contact a VM, take a
lock, create evidence or change the receipt. Use the original command's output
to select the exact run; there is no implicit "latest" selection across sources.
Other receipt types (including visual comparisons and release inventories) keep
their existing readers and are rejected explicitly here, except for the native
formats explicitly selected below.

The compact result includes original status, stage counts/status/exit/timing,
source identity and recorded source-stability, evidence and cleanup facts.
Unknown/unrecorded facts remain absent; they are not inferred as successful.
Large source/image inventories, argv and environment are omitted. By default,
only failed, timed-out or interrupted stages include raw log tails. `--stage`
selects one exact stage and includes its logs even after success; `--tail-bytes 0`
disables log reads. Each stream is bounded to 2000 bytes by default (maximum
16384), with missing/truncated state explicit. Invalid UTF-8 is replaced in the
excerpt only; original bytes remain unchanged. Collected logs must be ordinary
sibling stdout/stderr files, with no traversal or symlink references.

`--format json` emits one UTF-8 object; text output strips terminal controls.
Exit 0 means the receipt was read successfully, **not that its checks passed**:
consume `status`, stage coverage, errors and source/evidence/cleanup facts.
Malformed/unsupported receipts or an unknown stage return exit 1, with a JSON
error when requested. Reading a report does not revalidate product/artifact bytes
or certify native, campus or release acceptance.

### VM and native acceptance summary

```bash
# Attach archived Windows Inno acceptance snapshots to an exact VM run.
python3 tools/developer/dev.py report /absolute/path/to/vm-run --native windows-field=/absolute/path/to/Installed.json --format json
# Existing Linux fixtures can be read directly, or attached in the same manner.
python3 tools/developer/dev.py report /absolute/path/to/linux-desktop-fixture/result.json --kind linux-desktop --format json
python3 tools/developer/dev.py report /absolute/path/to/vm-run --native linux-rpm=/absolute/path/to/rpm-result.json
```

`--kind` selects `stage` (default), `linux-desktop` (including business/portable
fixtures), `linux-announcement`, `linux-rpm` (GUI/core), or `windows-field`
(archived Inno receipts). Native directories resolve to `result.json`; Windows
snapshots use an explicit file. `--native KIND=PATH` is repeatable and attaches
only explicitly selected receipts. Unknown kinds, malformed receipts, duplicate
inputs and native `--stage` filtering fail rather than guessing a schema.
Standalone Windows build reports and other integration tools' free-form logs
are not native acceptance receipts; supply the existing VM stage report for
execution evidence. Keep the native MSI console logs and per-scenario results
with the exact MSI and source identity.

Use `--kind windows-msi-scope` with `--expected-sha` for the fixture directory
or add `--artifact-digest` for its original ZIP. The eleven cases run only
AppSearch and LaunchConditions with inert files and injected properties.
For a machine package, `SIDRAVIA_REPLACED_PRODUCTS` allows a same-scope
predecessor but cannot bypass a visible user installation.
`SIDRAVIA_MACHINE_PRODUCTS` blocks an equal or newer product even without
visible files. Actual product detection, replacement and rollback require
separate installation evidence.

For a Windows service ZIP, supply `--expected-sha`, the independent author
job's `--expected-machine-sha256` and the original `--artifact-digest`.
Both scopes require a fresh installation with no service, explicit operator
enrollment, and a return to application management after revocation. A
setup that pre-registers the service cannot certify this lifecycle.
Use `--kind windows-service-setup` for elevated installation, service profile
and an empty protected configuration list with IPC shutdown denied. Older
setup receipts expecting list denial cannot certify this behavior. The
`filtered_token_verified` flag is always
false. Daily operation requires a separate `--kind windows-service` receipt
from a runner with a linked UAC token. Each verifier rejects the other scope.

Text and JSON now include an `acceptance` section. Each receipt has independent
`execution`, `evidence`, `cleanup`, source identity, errors and `not_covered`
fields. VM stage outcome is separate from the overall reported status, so passed
commands cannot hide collection or cleanup failures. `task_removed` covers only
the runner's owned scheduled task, not cleanup of the product it invoked. Local
receipt availability does not prove all raw logs were collected or revalidated.

Legacy Linux result files can be written before final `finally` cleanup. Their
cleanup is therefore `not_recorded`, even when `passed` is true. The reader does
not infer cleanup from a command exit, event name, absent process or retained
evidence folder, and never deletes evidence. Windows `FAIL`/`BLOCK` remain failures;
`SKIP`/`MANUAL` and missing/empty checks remain incomplete. One Before/Installed/
AfterKeep/AfterDelete checkpoint does not prove the full installer cycle. Full
PATH, user/file inventories and raw check details are omitted from the summary.

Attached receipts retain their own sources/candidate build IDs. Source comparison
reports `different_commits`, `same_commit_only` or `unknown`; equal commit IDs do
not bind dirty bytes, artifact hashes, fixture instances or separate checkpoints.
The summary never combines independent receipts into an overall acceptance PASS.
Its `review_status` is `attention_required` for recorded failures, source
conflicts or uncertain VM cleanup; `incomplete` for missing/partial facts; or
`recorded_checks_only` when supplied VM facts are complete. None is full product
acceptance. The top-level `status` still describes the primary receipt alone.
Campus/long-term, real-account autostart, native GUI delivery/DPI and release
boundaries stay explicit, along with isolated RPM host/plugin/tray limits. Exit 0
still means successful reading, even if a supplied receipt reports failure.

## Prepare and verify public release metadata

`dev.py release prepare/verify` reuses the existing distribution consumer and offline signing
tool. It does not generate/unlock/store a key, sign, start a product, install,
change trust roots, tag, upload or publish. The source must be clean and the
request `buildId` must equal that exact Git commit. This is a preparation and
validation tool, not a new build or publication workflow.

Keep the public request and results outside distribution output directories
(e.g. in ignored `.local/release/`). Each distribution directory must remain the
unchanged producer output, with its own SHA256SUMS.txt. Paths in the request are
relative to the request file, or absolute. Specify every intended upload asset
in `expectedAssets`; missing, extra and duplicate assets fail explicitly.

```json
{
  "schemaVersion": 1,
  "version": "1.2.3-preview.1",
  "buildId": "0123456789abcdef0123456789abcdef01234567",
  "expectedAssets": [
    "sidravia-v1.2.3-preview.1-windows-amd64-core-portable.zip"
  ],
  "distributions": [
    {"target": "windows-amd64", "directory": "windows-core"}
  ]
}
```

Add distribution groups for the selected targets. GUI groups also require
`guiDirectory` naming the exact bundle supplied to the producer. The Windows GUI portable group supplies the ZIP.
The MSI producer uses separate installer inputs. Check both installation scopes
on the target architecture before release.

Use the pinned Go toolchain for the public structure/signature verifier:

```sh
python3 tools/developer/dev.py release prepare --request .local/release/request.json --public-key .local/release/publisher-public.txt --output .local/release/sidravia-release.json --go /absolute/path/to/pinned/go --format json
python3 tools/developer/dev.py release verify --request .local/release/request.json --public-key .local/release/publisher-public.txt --manifest .local/release/sidravia-release.json --signature .local/release/sidravia-release.sig --go /absolute/path/to/pinned/go --format json
```

`prepare` creates a new unsigned manifest exclusively; it never overwrites one.
It independently checks archives, source-owned resources, payload version/build,
all product-file hashes and asset hashes. It sorts the public asset list and
uses the same v2 manifest validator as the updater. `verify` reconsumes the
current artifact bytes, requires the signed manifest to match that inventory,
and verifies its exact bytes with the supplied public key. It never regenerates
or rewrites signed metadata. JSON and the normal report directory preserve
source identity, each distribution receipt, and explicit `not_run` native,
public-download and publication boundaries. The existing trimpath embedded-Go
identity limitation remains visible in each consumer receipt.
If the source changes after unsigned manifest publication, the failure report
identifies the retained file.

Private key custody and manual signing remain separate authorized operations.
For this development round, A/B packages are local acceptance fixtures only;
one final public version will be selected after the other packaging/size work
and final workspace integration finish. Existing historical releases/proofs are
retained. Local source simulation does not certify the public GitHub channel.


### Verify explicitly selected public downloads

```bash
python3 tools/developer/dev.py release download --request .local/public-release-request.json --public-key .local/publisher-public.txt --output .project/evidence/public-download/new-run --format json
python3 tools/developer/dev.py report .project/evidence/public-download/new-run --format json
```

Create the output's parent directory first; the output itself must not exist.
The existing shared runner owns the worker, its subprocess tree, logs and the
whole-operation deadline (`--stage-timeout`, default 900 seconds, maximum 3600).
Individual HTTPS operations have a 30-second socket timeout. No automatic retry,
cache purge, Git operation, package extraction/execution, installation, signing
or publication occurs. Downloads and partial failure evidence remain owned by
the new run directory; a later attempt must use a different one.

The UTF-8 request has exactly `schemaVersion: 1`, `version`, `manifest`,
`signature`, and `assets`. Each asset has exactly `name`, `url`, `size`, `sha256`.
For example (replace **all** example byte counts and zero hashes with reviewed
expected values, and add every intended asset including RPM/checksum files):

```json
{
  "schemaVersion": 1,
  "version": "1.0.0",
  "manifest": "sidravia-release.json",
  "signature": "sidravia-release.sig",
  "assets": [
    {"name":"sidravia-v1.0.0-windows-amd64-core-portable.zip","url":"https://example.invalid/releases/package.zip","size":42,"sha256":"0000000000000000000000000000000000000000000000000000000000000000"},
    {"name":"sidravia-release.json","url":"https://example.invalid/releases/sidravia-release.json","size":512,"sha256":"0000000000000000000000000000000000000000000000000000000000000000"},
    {"name":"sidravia-release.sig","url":"https://example.invalid/releases/sidravia-release.sig","size":64,"sha256":"0000000000000000000000000000000000000000000000000000000000000000"}
  ]
}
```

Use trusted, independently reviewed public inventory and publisher-key bytes.
TLS and matching a supplied hash do not establish that the inventory itself is
trusted. Initial URLs must be public HTTPS without credentials, query parameters
or fragments. CDN HTTPS redirects may contain queries, which are never copied to
reports; HTTP downgrade and credential-bearing redirects are rejected. Up to
32 unique portable filenames, 2 GiB per asset and 8 GiB total are supported.
All intended public files are downloaded anonymously and checked for exact size
and SHA256; final files are rehashed after signature verification. No archive is
unpacked, and no downloaded code is run.

The existing Go verifier checks the exact signed manifest bytes against the
supplied public key. Every signed package must occur in the request with matching
size/hash and the requested version. `signedAssets` lists those packages;
`verifiedMetadata` lists manifest/signature; `hashOnlyAssets` lists extra files
such as RPM/checksum assets outside that signature's package list. Their trust
comes from the supplied inventory, never an invented signature guarantee.

The complete `report.json` keeps the request, stage/raw logs, per-file receipts,
source stability and explicit `not_covered` boundaries. JSON stdout is compact.
Input/source changes invalidate the result; no clean current product commit is
required to read an older public release. This tests the explicit URLs only, not
GitHub asset discovery/listing completeness, payload ownership, native upgrade,
GUI/campus or final release acceptance. Existing exact-payload `prepare/verify`
checks retain their clean-source requirements.

## Deterministic GUI capture and visual triage

The legacy HTML/Flutter home comparison writes new output to
`gui/build/home-comparison/` when run from `gui/`. The Flutter widget test
opts in with `--dart-define=GENERATE_HOME_CANDIDATE=true` and the font manifest
described under [preview](#offline-interactive-gui-preview). The reference capture
and comparison scripts use the same output directory by default. The committed
files under `gui/test/candidates/` preserve the historical comparison.

Use `dev visual` for repeated captures of the production pages/controls through
the existing offline demo. It does not launch the production installation, read
accounts, authenticate or alter a running preview. The previously local 27-step
capture entry is `gui/test/visual/gui_capture_test.dart`; existing HTML-reference and
home-layout scripts remain available for their original purposes.

```bash
python3 tools/developer/dev.py visual capture --font-manifest .local/system-fonts.json --output .project/evidence/visual/before
# Repeat on the candidate with the same inputs/environment.
python3 tools/developer/dev.py visual capture --font-manifest .local/system-fonts.json --output .project/evidence/visual/after
python3 tools/developer/dev.py visual compare --baseline .project/evidence/visual/before --candidate .project/evidence/visual/after --output .project/evidence/visual/review --format json
```

Pillow is required for PNG inspection/comparison (Fedora `python3-pillow`). No
library is installed automatically. Use the pinned Flutter SDK and explicit
system font files, as for existing widget captures. The font JSON maps platform
font-family aliases to absolute installed font paths, for example on Linux:

```json
{
  "Roboto": ["/usr/share/fonts/abattis-cantarell-vf-fonts/Cantarell-VF.otf"],
  "Arial": ["/absolute/path/to/NotoSansCJK-SC.ttf"]
}
```

Adapt paths/families to the selected theme. This explicitly binds Flutter widget
tests to real glyphs; it does not claim native desktop font discovery. Capture
rejects missing ordinary-family mappings or a profile without Chinese glyphs in
its actually selected families, rather than accepting Ahem/tofu. Source Code Pro
and real license entries are loaded unchanged from existing assets/SDK. Nothing
is copied into native product font resources. Font bytes and the SDK license are
checked before/after the run; input changes invalidate the capture.

The default matrix is 400×800 and 960×700, each light/dark at text scale 1 and
DPR 1: 128 actual page/control screenshots. `--request` accepts this optional
UTF-8 JSON matrix (unknown fields/duplicate frame ids are rejected):

```json
{
  "schema": 1,
  "fixedTime": "2026-01-02T12:34:56.000Z",
  "platform": "linux",
  "frames": [
    {"id": "large-light", "width": 400, "height": 1100, "scale": 1.6, "dark": false}
  ]
}
```

Captures use production shadow blur. Compare with other scenario version 4 captures.
Each frame captures the same 32 states, including idle, authentication, retry, multiple configurations, messages, announcement,
configuration/editing/confirmation, settings and notification choices, licenses/search and diagnostics.
Choose relevant frames without duplicating the page implementation. Width and
height are 280..1600, text scale .8..3, at most 16 frames. The fixed timestamp
requires a timezone and is normalized to UTC. Capture verifies actual local-time
conversion is UTC; setting `TZ=UTC` alone is not assumed to configure every OS.
`platform` selects a Linux, Windows, Android or iOS target in a widget test,
not native platform acceptance. The renderer, actual host, Flutter engine, fonts, fixed time and
scenario contract are recorded, so mismatched environments cannot silently pass.

The demo freezes its existing in-memory data and display clock. Default product
and ordinary interactive-demo clocks remain live. Runtime snapshots use that
same existing presentation clock; explicit snapshot timestamp overrides remain
supported. No timestamp masks, guessed dynamic areas or pixel tolerances are
used. License entries are materialized outside widget FakeAsync without editing
their content, avoiding cross-test asset-future noise.

Capture writes a new directory containing `report.json`, exact request/font/input
receipts, stage stdout/stderr and the PNG inventory. The existing shared runner
owns deadlines and the worktree lock. GUI checks bind the fixed SDK bin/Dart PATH
from the validated SDK metadata before running dependent subprocess tests; its
precheck logs remain in the same report. No baseline is overwritten or approved
automatically. A failed, incomplete, non-UTC or source-changing run cannot be
used as a comparison input; partial files/logs remain for diagnosis.

Comparison validates receipt/image identities, compares decoded RGBA pixels,
and produces `report.json`, red difference masks and `index.html`. The HTML lists
only cases requiring review, with before/after/mask links and exact changed-pixel
counts/bounding boxes; unchanged names are collapsed. Encoding-only PNG metadata
is ignored when pixels match; rendering metadata such as gamma/ICC is not.
Alpha changes, even one-pixel text changes, size changes, added/removed cases and
changed frame inputs remain visible. Added/removed cases describe capture
coverage, not proof that a product feature was added/deleted. Keep both source
capture folders: the local HTML links to those unchanged original images.

Exit codes: `0` means all cases match; `1` means changes need human review (or an
input/execution error, distinguished by JSON status); `2` means capture inputs or
rendering environments are incompatible. Check the structured status, not only
the exit code. Neither a change nor incompatibility should trigger a blind retry
or automatic baseline update. `--format json` keeps stdout compact; complete case
inventories stay in the report. Normal output gives the summary and review index.

Widget screenshots establish this deterministic rendering contract, not native
window/tray/DPI behavior, installation, campus or release acceptance.

## Linux XZ portable archives

For a paired build, use `dev.py linux --package --with-core --output OUTPUT` with the pinned Flutter SDK.
The GUI and Core archives are in `OUTPUT/portable` and `OUTPUT/core`. Both verification receipts and
the Flutter input are in `OUTPUT/portable.producer`. Each archive has its own inventory and checksums.
Linux and Windows package jobs batch the Go commands and reuse the resulting binaries within
one target environment. The Windows MSI updater and service checker stay out of both portable archives.

To build Core alone, run the following command.

```bash
python3 tools/developer/dev.py package --target linux-amd64 --output OUTPUT_XZ
```

Encoding requires the verified build-only XZ Utils **5.8.3**, using four threads,
CRC64 and an 8 MiB LZMA2 dictionary. `XZ_OPT` and `XZ_DEFAULTS` are ignored.
The verifier checks archive contents, permissions, ownership index, hashes and target.
The RPM and DEB jobs each consume their own verified XZ. The RPM job also supplies the
portable download. Staging compares each package receipt with its input digest and
checks that the RPM input is the published archive.

### Publisher metadata

See the [signing guide](../signrelease/README.md#signing-an-exact-release-manifest).
Prepare the Windows ZIP primary manifest first and keep it beside the XZ manifest.
Both must agree on version, build, key and protocol.

### Explicit isolated Windows updater acceptance

The default VM wrapper and every command worker keep their original
kill-on-close Jobs and prohibit breakaway. This correctly rejects a production
updater's attempt to outlive its caller; that environment is not equivalent to
an ordinary interactive update.

For an explicitly authorized **dedicated test VM**, `dev vm
--native-update-fixtures` additionally enables `BREAKAWAY_OK` in both owned
Jobs. It does not change production admission or the default runner. Normal
children remain contained; only processes requesting explicit breakaway can
leave. Never use this mode for untrusted requests or a production VM/session.

The controller creates a fresh short fixture directory under its owned guest
root, binds it with a per-run ownership marker, and supplies that directory
for the native breakaway probe and portable fixture. After task removal it
checks all remaining executable images in that exact tree. Cleanup opens the
actual process handle, verifies its image path and token SID, records its
creation time and stops only that owned test process. A leaked process makes
the acceptance **fail**, even if it was successfully stopped. Unknown cleanup
remains a failure. Fixture files/logs remain as evidence; no process-name kill,
account change, production integration or global Job-policy change is made.

Start with `test_native_breakaway.py` as a harmless probe: the stage remains in
both named owned Jobs, an explicit child leaves those Jobs, and SID/session/medium
integrity must remain identical. An ancestor such as Task Scheduler may retain
its own Job; this mode does not change that ancestor. Run `test_validation_run.py` to prove that default Jobs still reject
breakaway and retain existing descendant cleanup. Only then run the existing
setup/portable native fixtures with synthetic keys. Use `go test -p 1` (or
separate serial stages): setup, portable, portable/internal/filetxn and installation/startgate
intentionally share the current user's installation mutex and are not independent parallel
acceptance jobs. Restore a VM started exclusively for acceptance to its prior
state after evidence and cleanup have been checked.

`test_native_breakaway.py --leak-probe` is an explicit negative cleanup test. It
builds a harmless sleeping executable inside the controller-owned fixture root
and leaves it running with explicit breakaway. The stage succeeds, but the VM
receipt must **fail** with one exact owned process stopped and zero remaining.
Preserve this expected-failure receipt; do not report it as product acceptance.

## Distribution acceptance

The Windows packaging workflow and local developers use the same
`accept:distribution` Task. It runs pytest in a locked uv environment and
uses the distribution verifier for product-specific assertions. Use Task
3.54.0, uv 0.13.7, Python 3.14, and the candidate's Go toolchain.

From the repository root, pass the producer's release version and full source
commit, the target, and the directory containing the candidate and its checksums.

```sh
task --exit-code accept:distribution -- --core-directory dist-core --target linux-amd64 --product-version "$VERSION" --build-id "$BUILD_ID" --receipt-dir .local/acceptance/core --native-help --junitxml .local/acceptance/core/junit.xml
```

Supply `--gui-directory` and `--gui-input` together for GUI acceptance. Add
`-n 2` to verify Core and GUI independently in the same run. You can use
pytest's `--collect-only`, `-k`, and `--lf` switches to discover, select, or
rerun cases. Use a fresh receipt directory for a new run. Use `--source-repo`
when consuming a package produced from a separate checkout. Cross-platform
inspection can omit `--native-help`. Native help only runs on the matching OS
and CPU. Installation, desktop, and service lifecycle acceptance still use
their platform fixtures.

Successful profiles write the staging receipts `core-verification.json`
and `verification.json`. The JUnit report records each profile independently,
including a failed profile when it cannot produce a successful receipt.


## Assembling a local release candidate

Download the exact Package workflow artifact `release-inputs-v<VERSION>` from the
desired build and unpack its lanes under `$CANDIDATE/inputs/`. Keep the per-user
MSI and JSON receipt in each Windows lane's `msi/` directory. Keep each system MSI and receipt directly under
`inputs/sidravia-v<VERSION>-windows-<ARCH>-system/` for both `amd64` and `arm64`.

```sh
python3 tools/developer/stage_release.py --directory "$CANDIDATE" --build-id "$BUILD_ID" --publisher-key "$PUBLIC_KEY"
```

Staging verifies the package inventory, build identity and artifact hashes.
Linux portable downloads are staged as `.tar.xz` for both payloads and architectures.
It writes verified assets and `SHA256SUMS.txt` under `assets/` and the unsigned
manifest material under `requests/`. The MSI request is
`sidravia-release-msi.json`. Formal signing and publication take place separately.

## Campus field acceptance

Use the exact Windows MSI or portable candidate in an authorized test session.
Record the artifact SHA-256, the build ID, the architecture, and the installed
component profile. Start with the candidate's own GUI or CTL.

- Confirm one-time authentication, the selected network binding, successful
  keepalives, disconnect, and session removal. Use the existing CTL
  [authentication commands](../../docs/advance.md) for a Core-only test.
- If the test session is authorized to save credentials, check automatic
  authentication after restarting the background process with a protected
  test configuration.
- Where the environment permits it, check continuity across a Wi-Fi hotspot
  change, and disconnect and reconnect the campus interface to check recovery.
- Record which checks ran and collect `sidraviactl diagnostics export` when
  needed. Review exported information before sharing. Use the application's
  status and logs to distinguish a failed check from an unavailable network.

The old interactive field harness belonged to the historical CLI archive.
The native MSI lifecycle uses isolated data.

## Windows MSI lifecycle acceptance

Use a disposable ordinary-user Windows desktop for each architecture. Before
building or transferring two versions, run a harmless command via the same
process launcher and desktop account planned for acceptance. Check the
effective user, session, architecture and writable temporary directory. If
the runner's per-user MSI policy is uncertain, first try the exact install
and cleanup on that account. The policy can apply without a registry value.

Use the existing VM entry and JSON argv stages for test programs. On hosted
Windows, pass native test parameters as an argv array through Python
subprocess. Check that the selected Go test actually ran. Before a two-version
update, verify the package registration tables, architecture, exact file
digests and increasing Windows file versions. Record the exact source,
composition and package hashes. Use a test publisher and an isolated feed.
Cover the following user-visible results.

- First install offers GUI plus Core by default and a Core-only selection.
- A confirmed update preserves composition. With the application running,
  record backend and GUI recovery separately. One GUI scenario should start
  from the actual update confirmation.
- Inject a precommit installer failure and verify the old application recovers.
  Inject predecessor removal failure after the new version commits and verify
  repeated recovery finishes with one registered product and the right files.
- Final uninstall removes owned files, shortcuts, PATH and autostart, and
  preserves user data and unrelated entries. Keep the MSI logs and a structured
  case result. Native updates and campus connectivity have distinct evidence.

The Windows updater embeds `cmd/sidraviaupdater/updater.manifest` to declare
current-user execution. If it changes, regenerate the two architecture
resource objects from `cmd/sidraviaupdater` with the pinned Go toolchain.

```sh
go run github.com/tc-hib/go-winres@v0.3.3 make --in winres.json --arch amd64,arm64 --out updater
```

"""Run two real releases through the product CTL with each MSI feature selection."""
import hashlib
import ctypes
from ctypes.wintypes import LPCWSTR
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import threading
import time
import winreg

from native import Installer
from windows_msi_prototype import Fixture, BEFORE, AFTER, read_json

SYNCHRONIZE = 0x100000


class FeatureFixture(Fixture):
    def __init__(self, root, evidence, composition, metadata, scenario):
        super().__init__(root, evidence)
        self.installation = Path(os.environ["LOCALAPPDATA"]) / "Programs/Sidravia"
        self.ctl = self.installation / "sidraviactl.exe"
        self.mgr = self.installation / "sidraviamanager.exe"
        self.start_menu = Path(os.environ["APPDATA"]) / "Microsoft/Windows/Start Menu/Programs/Sidravia/Sidravia.lnk"
        self.composition = composition
        self.metadata = metadata
        self.scenario = scenario
        self.direct = scenario == "direct"
        self.owns_installation = False
        self.installer = Installer(evidence)
        self.installer.api.MsiQueryFeatureStateW.argtypes = LPCWSTR, LPCWSTR
        self.installer.api.MsiQueryFeatureStateW.restype = ctypes.c_int

    def inspect(self, stage, expected, predecessor=False):
        snapshot = self.installer.snapshot(self.metadata, self.installation)
        codes = {key: info["productCode"] for key, info in self.metadata["packages"].items()}
        for label, code in codes.items():
            needed = label == expected or (predecessor and label == "old")
            instances = snapshot["products"][code]["instances"]
            assert len(instances) == int(needed), (stage, label, snapshot["products"][code])
            if needed:
                assert instances[0]["contextId"] == 2 and instances[0]["sid"], (stage, label, instances)
                location = instances[0]["details"]["InstallLocation"]
                assert location["code"] == 0 and Path(location["value"] or "") == self.installation, location
            features = {name: self.installer.api.MsiQueryFeatureStateW(code, name)
                        for name in ("Core", "Desktop")}
            snapshot["products"][code]["features"] = features
            if needed:
                assert features["Core"] == 3, features
                assert features["Desktop"] == (3 if self.composition == "gui" else 2), features
        desired = self.metadata["fileHashes"].get(expected, {})
        snapshot["versionedFiles"] = {}
        installed = set()
        for rel, actual in snapshot["files"].items():
            if rel == self.metadata["unowned"]:
                continue
            digest = desired.get(rel) if self.composition == "gui" or rel in self.metadata["core"] else None
            assert actual == digest, (stage, rel, actual, digest)
            clients = snapshot["components"][rel]["clients"]
            assert {row["productCode"] for row in clients} == (({codes[expected], codes["old"]} if predecessor else {codes[expected]}) if digest else set()), (stage, rel, clients)
            if digest:
                installed.add(rel)
        if expected:
            inputs = next(details for relative, details in self.metadata["inputs"].items()
                          if details.get("productCode") == codes[expected])
            for rel, declared in inputs["versionedFiles"].items():
                if rel not in installed:
                    continue
                actual = self.installer.file_version(self.installation / rel)
                snapshot["versionedFiles"][rel] = actual
                assert actual == declared, (stage, rel, actual, declared)
        if stage != "clean":
            assert snapshot["files"][self.metadata["unowned"]], stage
        (self.evidence / f"{stage}.json").write_text(json.dumps(snapshot, indent=2), encoding="utf-8")
        print(json.dumps({"composition": self.composition, "stage": stage, "ownedFiles": len(installed)}), flush=True)

    def upgrade(self, profile, prior, expected_version, expected_code, expected_state):
        self.set_feed(profile)
        args = self.arm_update(profile)
        download = self.update(profile + "-download", "download", *args)["result"]["downloaded"]
        self.downloaded = Path(download)
        cache = self.update_cache(download)
        old_status = self.update(profile + "-predecessor-status", "status", "--channel", "preview")
        previous = (old_status["result"].get("installation") or {}).get("startedAt")
        previous_workers = set(cache.glob("msi-apply-*"))
        assert self.wait_runtime(BEFORE)["pid"] == prior["pid"]
        exit_time = []
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel.OpenProcess.restype = ctypes.c_void_p
        kernel.WaitForSingleObject.argtypes = [ctypes.c_void_p, ctypes.c_uint32]
        kernel.CloseHandle.argtypes = [ctypes.c_void_p]
        handle = kernel.OpenProcess(SYNCHRONIZE, False, prior["pid"])
        assert handle, ctypes.WinError(ctypes.get_last_error())

        def observe():
            try:
                if kernel.WaitForSingleObject(handle, 45000) == 0:
                    exit_time.append(time.monotonic())
            finally:
                kernel.CloseHandle(handle)

        observer = threading.Thread(target=observe, daemon=True)
        observer.start()
        stop_collecting = threading.Event()
        early_log = self.evidence / f"{profile}-worker-preflight.log"

        def collect_worker_preflight():
            # The authorized product revision removes this directory when
            # handoff fails, so collect the bounded worker log while it exists.
            while not stop_collecting.wait(.025):
                for directory in set(cache.glob("msi-apply-*")) - previous_workers:
                    try:
                        with (directory / "worker.log").open("rb") as source:
                            data = source.read(16 << 10)
                    except OSError:
                        continue
                    if data:
                        early_log.write_bytes(data)

        collector = threading.Thread(target=collect_worker_preflight, daemon=True)
        collector.start()
        try:
            assert self.update(profile + "-apply", "apply", *args, "--confirm")["code"] == "handed_over"
        finally:
            stop_collecting.set()
            collector.join(timeout=2)
        observer.join(timeout=12)
        assert exit_time, "previous daemon did not exit"
        try:
            after = self.wait_runtime(expected_version, different_from=prior["pid"])
            ready = time.monotonic()
            desktop = self.window(profile + "-auto-reopened") if self.composition == "gui" else None
            visible = time.monotonic()
            deadline = time.monotonic() + 15
            while time.monotonic() < deadline:
                status = self.update(profile + "-status", "status", "--channel", "preview")
                report = status["result"].get("installation")
                if report and report["startedAt"] != previous and report.get("applicationRecovery") in ("confirmed", "requested"):
                    break
                time.sleep(.125)
            else:
                raise AssertionError("worker did not persist restart result")
        except AssertionError:
            snapshot = self.installer.snapshot(self.metadata, self.installation)
            (self.evidence / f"{profile}-failed-snapshot.json").write_text(json.dumps(snapshot, indent=2), encoding="utf-8")
            if self.ctl.is_file():
                self.command(profile + "-failure-status", self.ctl, "update", "status", "--channel", "preview", expected=None)
            raise
        finally:
            workers = set(cache.glob("msi-apply-*")) - previous_workers
            if len(workers) == 1:
                child = workers.pop()
                for name in ("worker.log", "installation.log", "cleanup.log"):
                    log = child / name
                    if log.is_file():
                        shutil.copyfile(log, self.evidence / f"{profile}-{name}")
        assert report["exitCode"] == expected_code, report
        assert report["state"] == expected_state, report
        allowed_recovery = {"confirmed"} if self.composition == "core" else {"requested", "confirmed"}
        assert report["applicationRecovery"] in allowed_recovery, report
        report.update(daemonUnavailableSeconds=round(ready-exit_time[0], 3))
        if self.composition == "gui":
            if report["applicationRecovery"] == "requested":
                assert report["restartPid"] == desktop, (report, desktop)
            report.update(visibleAfterExitSeconds=round(visible-exit_time[0], 3), desktopPID=desktop)
        report.update(oldPID=prior["pid"], newPID=after["pid"], observedVersion=after["productVersion"])
        (self.evidence / f"{profile}-timings.json").write_text(json.dumps(report), encoding="utf-8")
        print(json.dumps({"composition": self.composition, "profile": profile, **report}), flush=True)
        return after

    def run(self):
        assert not self.installation.exists() and not self.feed.exists()
        self.inspect("clean", None)
        self.state.mkdir(parents=True)
        self.installed = True
        package = self.package("good", BEFORE)
        if self.direct:
            self.installation.mkdir(parents=True)
            self.ctl.write_bytes(b"synthetic previous installation")
            try:
                self.command("old-install-refusal", self.msiexec, "/i", package, "/qn", "/norestart",
                             "/L*V", self.evidence / "old-install-refusal.msi.log", expected=1603)
                assert self.ctl.read_bytes() == b"synthetic previous installation"
            finally:
                self.ctl.unlink()
                self.installation.rmdir()
            self.command("feature-override-refusal", self.msiexec, "/i", package, "/qn", "/norestart",
                         "/L*V", self.evidence / "feature-override-refusal.msi.log",
                         "ADDLOCAL=Core", "REMOVE=Desktop", expected=1603)
        self.install_dialog("fresh-install", package)
        if not self.ctl.is_file():
            raise RuntimeError("MSI did not create the owned installation")
        self.owns_installation = True
        (self.installation / self.metadata["unowned"]).write_bytes(b"unowned fixture")
        sentinel = self.state / "sentinel.txt"
        sentinel.write_bytes(b"configuration fixture")
        self.inspect("fresh", "old")
        assert self.start_menu.is_file() == (self.composition == "gui")
        assert not self.user_path()
        self.command("enable-path", self.mgr, "path", "enable")
        assert self.user_path()
        self.command("enable-autostart", self.mgr, "autostart", "set", "daemon")
        assert self.autostart("confirm-autostart") == "daemon"
        status = self.command("manager-layout", self.mgr, "status", "--layout")
        assert json.loads(status.stdout)["ok"] is True
        if self.composition == "gui":
            subprocess.Popen([self.installation / "Sidravia.exe", "--skip-auto-login", "--start-visible"],
                             cwd=self.installation, env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        else:
            self.command("initial-daemon", self.ctl, "daemon", "start")
        prior = self.wait_runtime(BEFORE)
        if self.composition == "gui":
            self.window("initial-window")
        if self.scenario == "reinstall":
            prior = self.reinstall_after_rollback(prior, sentinel)
        if self.scenario == "recovery":
            prior = self.interrupt_handoff(prior)
            prior = self.upgrade("rollback", prior, BEFORE, 1603, "not_committed")
            self.inspect("rolled-back", "old")
            mark = r"Software\SidraviaMsiGateFixture"
            with winreg.CreateKey(winreg.HKEY_CURRENT_USER, mark) as key:
                winreg.SetValueEx(key, "BlockRemove", 0, winreg.REG_SZ, "test fixture")
            try:
                new = self.upgrade("good", prior, AFTER, 1603, "cleanup_pending")
                self.inspect("cleanup-pending", "good", predecessor=True)
            finally:
                winreg.DeleteKey(winreg.HKEY_CURRENT_USER, mark)
            for _ in range(40):
                try:
                    self.downloaded.rename(self.evidence / "evicted-candidate.msi")
                    break
                except PermissionError:
                    time.sleep(.1)
            else:
                raise AssertionError("candidate remained locked after worker completion")
            for attempt in (1, 2):
                result = self.update(f"recover-{attempt}", "recover", "--confirm")
                assert result["result"]["state"] == "completed", result
                assert self.wait_runtime(AFTER)["pid"] == new["pid"]
                self.inspect(f"recovered-{attempt}", "good")
        else:
            self.upgrade("good", prior, AFTER, 0, "completed")
        self.inspect("updated", "good")
        assert self.start_menu.is_file() == (self.composition == "gui")
        assert self.user_path()
        assert self.autostart("updated-autostart") == "daemon"
        assert sentinel.read_bytes() == b"configuration fixture"
        self.close()
        assert sentinel.read_bytes() == b"configuration fixture"
        self.inspect("uninstalled", None)
        assert not self.start_menu.exists() and not self.user_path()
        assert (self.installation / self.metadata["unowned"]).read_bytes() == b"unowned fixture"
        if self.direct:
            self.composition = "core" if self.composition == "gui" else "gui"
            self.installed = True
            self.install_dialog("reinstall-changed-profile", self.package("good", AFTER))
            self.inspect("reinstalled-changed-profile", "good")
            assert self.autostart("reinstalled-autostart") == "disabled"
            receipt = self.update("reinstalled-recovery", "recover", "--confirm")
            assert receipt["result"]["state"] == "completed", receipt
            assert receipt["result"]["applicationRecovery"] == "not_requested", receipt
            self.close()
            self.inspect("reinstalled-then-uninstalled", None)
            assert sentinel.read_bytes() == b"configuration fixture"

    def install_dialog(self, label, package):
        alternate = self.installation.with_name(self.namespace + "-wrong-root")
        with subprocess.Popen([self.msiexec, "/i", package, "/qf", "/norestart",
                               "/L*V", self.evidence / (label + ".msi.log"), f"INSTALLFOLDER={alternate}"], cwd=self.evidence,
                              env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as installation:
            try:
                self.command(label + "-choice", self.powershell, "-NoProfile", "-NonInteractive",
                             "-ExecutionPolicy", "Bypass", "-File",
                             Path(__file__).with_name("install-choice.ps1"), self.composition,
                             self.evidence / (label + "-choice.json"))
                assert installation.wait(45) == 0
            except BaseException:
                installation.kill()
                installation.wait(10)
                raise
        assert not alternate.exists(), "the MSI installed at the passed override rather than the registered root"

    def edge_cases(self):
        assert not self.installation.exists() and not self.feed.exists()
        self.state.mkdir(parents=True)
        sentinel = self.state / "sentinel.txt"
        sentinel.write_bytes(b"owned test data")
        self.installed = True
        self.install_dialog("edge-initial-install", self.package("good", BEFORE))
        self.owns_installation = True
        (self.installation / self.metadata["unowned"]).write_bytes(b"unowned fixture")
        self.inspect("edge-initial-state", "old")
        self.command("edge-enable-path", self.mgr, "path", "enable")
        self.command("edge-enable-autostart", self.mgr, "autostart", "set", "daemon")
        cache = Path(os.environ["LOCALAPPDATA"]) / "Sidravia/updates"
        self.command("edge-start-old-process", self.ctl, "daemon", "start")
        self.upgrade("good", self.wait_runtime(BEFORE), AFTER, 0, "completed")
        self.inspect("edge-update-completed", "good")
        assert self.autostart("edge-updated-autostart") == "daemon" and self.user_path()

        receipt = cache / "msi-outcome.json"
        tx = read_json(receipt)
        assert tx["RestartMode"] == "headless"
        targetcode = self.metadata["packages"]["good"]["productCode"]
        generation_key = r"Software\Sidravia\Installer\Products"
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, generation_key) as key:
            assert winreg.QueryValueEx(key, targetcode)[0] == tx["token"]
        # Save the genuine publisher-verified outcome with a simulated pending
        # restart. This isolates the stale intent without killing a worker
        # at a timing-sensitive instruction boundary.
        tx["outcome"]["applicationRecovery"] = "retry_required"
        receipt.write_text(json.dumps(tx), encoding="utf-8")
        self.command("edge-stop-current-process", self.ctl, "daemon", "stop")
        self.close()
        self.inspect("edge-after-full-uninstall", None)
        assert not self.user_path() and sentinel.read_bytes() == b"owned test data"
        try:
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, generation_key) as key:
                winreg.QueryValueEx(key, targetcode)
        except FileNotFoundError:
            pass
        else:
            raise AssertionError("uninstall retained the prior generation")
        self.installed = True
        self.install_dialog("edge-same-shape-reinstall", self.package("good", AFTER))
        self.inspect("edge-same-shape-registration", "good")
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, generation_key) as key:
            assert winreg.QueryValueEx(key, targetcode)[0] == "manual"
        recovered = self.update("edge-stale-recovery", "recover", "--confirm")["result"]
        assert recovered["state"] == "completed" and recovered["installationReplaced"], recovered
        assert recovered["applicationRecovery"] == "not_requested" and not recovered.get("restartPid"), recovered
        assert not self.runtime.exists(), "a stale recovery started the freshly reinstalled daemon"
        assert self.autostart("edge-same-shape-autostart") == "disabled"
        assert sentinel.read_bytes() == b"owned test data"
        self.close()
        self.inspect("edge-final-uninstall", None)

    def baseline_rollback(self):
        msi, = (self.root / "rollback-control").glob("*.msi")
        expected = read_json(msi.with_suffix(".json"))
        assert expected["noManagerAction"] and hashlib.sha256(msi.read_bytes()).hexdigest() == expected["sha256"]
        self.installed = True
        self.install_dialog("baseline-initial-install", msi)
        self.owns_installation = True
        (self.installation / self.metadata["unowned"]).write_bytes(b"control sentinel")
        self.inspect("baseline-initial-state", "old")
        code = self.metadata["packages"]["old"]["productCode"]
        state = r"Software\SidraviaMsiGateFixture"
        with winreg.CreateKey(winreg.HKEY_CURRENT_USER, state) as key:
            winreg.SetValueEx(key, "BlockRemoveLate", 0, winreg.REG_SZ, "control without manager")
        try:
            log = self.evidence / "baseline-uninstall-failure.msi.log"
            self.command("baseline-uninstall-failure", self.msiexec, "/x", code, "/qn", "/norestart",
                         "/L*V", log, expected=1603)
        finally:
            winreg.DeleteKey(winreg.HKEY_CURRENT_USER, state)
        raw = log.read_text(encoding="utf-16")
        assert "CustomAction FixtureLateRemovalFailure returned actual error code 91" in raw
        assert "Action=RemoveUserIntegration" not in raw and "Action=RestoreUserIntegration" not in raw
        result = self.command("baseline-post-rollback-layout", self.mgr, "status", "--layout", expected=None)
        intact = result.returncode == 0
        diagnostics = dict(layoutIntact=intact, ctlPresent=self.ctl.is_file(), injectedExit=91,
                           rollbackSkipped=raw.count("Error in rollback skipped"),
                           registry1401=raw.count("Info 1401."), registry1406=raw.count("Info 1406."))
        (self.evidence / "baseline-rollback.json").write_text(json.dumps(diagnostics), encoding="utf-8")
        print(json.dumps(diagnostics), flush=True)
        if intact:
            self.inspect("baseline-post-rollback-state", "old")
            self.close()
        else:
            # The ephemeral ordinary-user test did not acquire write/elevation
            # rights for the machine Installer registry; preserve actual state.
            self.installed = False
            self.owns_installation = False

    def committed_cleanup(self):
        base = self.installation.parent.parent
        diagnostic = base / "Sidravia/logs/msi-uninstall.json"
        code_old = self.metadata["packages"]["old"]["productCode"]
        code_new = self.metadata["packages"]["good"]["productCode"]
        paired = self.scenario == "cleanup-pair"
        fault = self.scenario == "cleanup-msi-fault"
        conflict = self.scenario == "cleanup-conflict"
        path_error = self.scenario == "cleanup-path-error"
        first = "fault" if fault else "single"
        owner_key = r"Software\CaelestisAstesia\Sidravia\PathOwnership"
        access = winreg.KEY_QUERY_VALUE | winreg.KEY_SET_VALUE
        self.installed = True
        self.install_dialog("cleanup-initial-install", self.root / (first + ".msi"))
        self.owns_installation = True
        sentinel = self.installation / self.metadata["unowned"]
        sentinel.write_bytes(b"retained fixture")
        self.inspect("cleanup-initial-state", "old")
        self.command("cleanup-enable-path", self.mgr, "path", "enable")
        self.command("cleanup-enable-autostart", self.mgr, "autostart", "set", "daemon")
        if self.scenario == "cleanup-single":
            sentinel.unlink()
        if paired:
            self.command("cleanup-create-dual-registration", self.msiexec, "/i", self.root / "paired_new.msi",
                         "/qn", "/norestart", "/L*V", self.evidence / "cleanup-create-dual-registration.msi.log")
            self.inspect("cleanup-dual-state", "good", predecessor=True)
        if conflict or path_error:
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, owner_key, 0, access) as key:
                original_owner, original_kind = winreg.QueryValueEx(key, str(self.installation))
                if conflict:
                    winreg.DeleteValue(key, str(self.installation))
                else:
                    winreg.SetValueEx(key, str(self.installation), 0, winreg.REG_SZ, "fixture-invalid-ownership")
        task = "Get-ScheduledTask -TaskName SidraviaDaemon -TaskPath '\\'"
        if conflict:
            self.command("cleanup-install-conflicting-task", self.powershell, "-NoProfile", "-NonInteractive", "-Command",
                         "$ErrorActionPreference='Stop'; Set-ScheduledTask -TaskName SidraviaDaemon -TaskPath '\\' -Action "
                         r"(New-ScheduledTaskAction -Execute (Join-Path $env:SystemRoot 'System32\cmd.exe') -Argument '/c exit 0')")

        def remove(label, code, expected=0):
            diagnostic.unlink(missing_ok=True)
            log = self.evidence / (label + ".msi.log")
            self.command(label, self.msiexec, "/x", code, "/qn", "/norestart", "/L*V", log, expected=expected)
            if diagnostic.is_file():
                shutil.copyfile(diagnostic, self.evidence / (label + ".json"))
                result = read_json(diagnostic)
                assert result["productCode"] == code, result
                return result
            return None

        result = remove("cleanup-uninstall-old", code_old, 1603 if fault else 0)
        if fault:
            self.installed = False
            self.owns_installation = False
            raw = (self.evidence / "cleanup-uninstall-old.msi.log").read_text(encoding="utf-16")
            assert "CustomAction ProbeFail returned actual error code 91" in raw
            assert result is None and self.user_path()
            self.command("cleanup-task-survived-msi-rollback", self.powershell, "-NoProfile", "-NonInteractive",
                         "-Command", f"$ErrorActionPreference='Stop'; {task}")
            return
        if paired:
            assert result and result["code"] == "msi_user_integration_retained", result
            self.inspect("cleanup-new-still-registered", "good")
            assert self.autostart("cleanup-new-autostart") == "daemon" and self.user_path()
            result = remove("cleanup-uninstall-new", code_new)

        self.installed = False
        if self.scenario == "cleanup-single":
            self.inspect("clean", None)
        else:
            self.inspect("cleanup-uninstalled", None)
            assert sentinel.read_bytes() == b"retained fixture"
        if path_error:
            assert result and result["code"] == result["path"] == "path_read_failed", result
            assert result["autostart"] == "ok" and self.user_path()
            with winreg.OpenKey(winreg.HKEY_CURRENT_USER, owner_key, 0, access) as key:
                winreg.SetValueEx(key, str(self.installation), 0, original_kind, original_owner)
            self.installed = True
            self.install_dialog("cleanup-reinstall-for-retry", self.root / "single.msi")
            result = remove("cleanup-retry-uninstall", code_old)
            assert result and result["code"] == "ok" and not self.user_path(), result
            self.inspect("cleanup-retry-uninstalled", None)
            self.installed = False
        elif conflict:
            assert result and result["code"] == "ok", result
            assert result["path"] == "path_entry_not_owned" and result["autostart"] == "scheduled_task_conflict", result
            assert self.user_path()
            self.command("cleanup-foreign-task-still-registered", self.powershell, "-NoProfile", "-NonInteractive",
                         "-Command", f"$ErrorActionPreference='Stop'; {task} | ForEach-Object {{ "
                         "if ($_.Actions[0].Arguments -ne '/c exit 0') { throw 'conflicting registration changed' } }")
            self.command("cleanup-explicitly-remove-conflicting-fixture-task", self.powershell, "-NoProfile",
                         "-NonInteractive", "-Command", "$ErrorActionPreference='Stop'; "
                         "Unregister-ScheduledTask -TaskName SidraviaDaemon -TaskPath '\\' -Confirm:$false")
        else:
            assert result and (result["code"], result["path"], result["autostart"]) == ("ok", "ok", "ok"), result
            assert not self.user_path()
            self.command("cleanup-owned-task-removed", self.powershell, "-NoProfile", "-NonInteractive",
                         "-Command", f"if ({task} -ErrorAction SilentlyContinue) {{ exit 1 }}")

    def reinstall_after_rollback(self, prior, sentinel):
        assert self.composition == "core"
        self.upgrade("rollback", prior, BEFORE, 1603, "not_committed")
        self.inspect("reinstall-before-rollback-state", "old")
        self.close()
        self.inspect("reinstall-before-new-profile", None)
        self.composition = "gui"
        self.installed = True
        self.install_dialog("reinstall-old-as-gui", self.package("good", BEFORE))
        self.inspect("reinstall-old-as-gui", "old")
        for number in (1, 2):
            outcome = self.update(f"reinstall-old-recover-{number}", "recover", "--confirm")["result"]
            assert (outcome["state"], outcome["applicationRecovery"]) == ("not_committed", "not_requested"), outcome
        assert sentinel.read_bytes() == b"configuration fixture"
        self.command("reinstall-old-enable-path", self.mgr, "path", "enable")
        self.command("reinstall-old-enable-autostart", self.mgr, "autostart", "set", "daemon")
        subprocess.Popen([self.installation / "Sidravia.exe", "--skip-auto-login", "--start-visible"],
                         cwd=self.installation, env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        prior = self.wait_runtime(BEFORE)
        self.window("reinstall-old-window")
        return prior

    def run_official(self):
        path, = sorted((self.root / "official").glob("*-rc.1-*-setup.msi"))
        self.installed = True
        self.install_dialog("official-first-install", path)
        self.owns_installation = True
        official = dict(self.metadata, fileHashes=dict(self.metadata["fileHashes"]))
        report = read_json(path.with_name(path.name + ".json"))
        assert hashlib.sha256(path.read_bytes()).hexdigest() == report["sha256"]
        # Compare the exact signed-feature inventory in the production package
        # receipt without enabling or consulting the synthetic package feed.
        index = (self.installation / "sidravia-files.json").read_bytes()
        assert hashlib.sha256(index).hexdigest() == report["filesSha256"]
        inventory = json.loads(index)
        official["fileHashes"]["old"] = {row["path"]: row["sha256"] for row in inventory["files"]}
        official["fileHashes"]["old"]["sidravia-files.json"] = report["filesSha256"]
        self.metadata = official
        (self.installation / official["unowned"]).write_bytes(b"unowned fixture")
        self.inspect("official-installed", "old")
        self.close()
        self.inspect("official-uninstalled", None)

    def interrupt_handoff(self, prior):
        self.set_feed("good")
        args = self.arm_update("handoff-interrupted")
        download = self.update("handoff-interrupted-download", "download", *args)["result"]["downloaded"]
        cache = self.update_cache(download)
        existing = set(cache.glob("msi-apply-*"))
        self.env["SIDRAVIA_MSI_TEST_BREAK_HANDOFF"] = "1"
        try:
            result = self.update("handoff-interrupted-apply", "apply", *args, "--confirm", expected=1)
            assert result["ok"] is False, result
        finally:
            del self.env["SIDRAVIA_MSI_TEST_BREAK_HANDOFF"]
        previous = self.wait_runtime(BEFORE, different_from=prior["pid"])
        if self.composition == "gui":
            self.window("handoff-interrupted-window")
        deadline = time.monotonic() + 12
        while time.monotonic() < deadline:
            status = self.update("handoff-interrupted-status", "status", "--channel", "preview")
            outcome = status["result"].get("installation") or {}
            if outcome.get("state") == "not_committed" and outcome.get("applicationRecovery") in ("requested", "confirmed"):
                break
            time.sleep(.1)
        else:
            raise AssertionError("interrupted handoff did not record and recover the previous application")
        (worker,) = set(cache.glob("msi-apply-*")) - existing
        assert not (worker / "installation.log").exists()
        self.inspect("handoff-interrupted", "old")
        return previous

    def close(self):
        if not self.installed:
            return
        self.installed = False
        escaped = str(self.installation).replace("'", "''")
        script = (
            "$ErrorActionPreference='Stop'; Get-Process Sidravia,sidraviad -ErrorAction SilentlyContinue "
            f"| Where-Object {{ $_.Path -and [IO.Path]::GetDirectoryName($_.Path) -ieq '{escaped}' }} "
            "| Stop-Process -PassThru -ErrorAction Stop | Wait-Process -Timeout 12 -ErrorAction SilentlyContinue; exit 0"
        )
        self.command("stop-owned-fixture", self.powershell, "-NoProfile", "-NonInteractive", "-Command", script)
        products = self.installer.snapshot(self.metadata, self.installation)["products"]
        for variant, package in self.metadata["packages"].items():
            code = package["productCode"]
            if products[code]["instances"]:
                label = "uninstall-" + variant
                occurrence = len(list(self.evidence.glob(f"{label}-*.msi.log"))) + 1
                self.command(f"{label}-{occurrence}", self.msiexec, "/x", code, "/qn", "/norestart",
                             "/L*V", self.evidence / f"{label}-{occurrence}.msi.log")
        if self.feed.exists():
            shutil.move(self.feed, self.evidence / "preserved-feed")
        if self.state.exists():
            shutil.copytree(self.state, self.evidence / "preserved-state", dirs_exist_ok=True)


def native_go_tests(fixtures, evidence):
    for executable, name in (
        ("msi-lock.test.exe", "TestMSIReceiptWaitDoesNotBlockApplicationStartup"),
        ("msi-handoff.test.exe", "TestMSIWorkerDecision"),
    ):
        invocation = [str(fixtures / executable), f"-test.run=^{name}$", "-test.v"]
        actual = subprocess.run(invocation, capture_output=True, timeout=25)
        (evidence / f"{name}.log").write_bytes(actual.stdout + actual.stderr)
        assert actual.returncode == 0 and f"--- PASS: {name}".encode() in actual.stdout, (
            executable, actual.returncode, actual.stdout, actual.stderr
        )


if __name__ == "__main__":
    assert os.name == "nt" and os.environ.get("SIDRAVIA_MSI_ISOLATED") == "1"
    root, evidence = (Path(value).resolve() for value in sys.argv[1:3])
    composition = sys.argv[3]
    assert composition in ("gui", "core")
    evidence = evidence / composition
    evidence.mkdir()
    metadata = read_json(root / "formal-gate-metadata.json")
    if metadata["source"] != "2802921409f292f139ede37427fe1370d7835fca":
        raise ValueError("MSI source does not match the authorized candidate")
    if metadata["arch"] != {"AMD64": "amd64", "ARM64": "arm64"}[os.environ["PROCESSOR_ARCHITECTURE"]]:
        raise ValueError("MSI runtime architecture differs from the actual process")
    for file, proof in metadata["inputs"].items():
        if hashlib.sha256((root / file).read_bytes()).hexdigest() != proof["sha256"]:
            raise ValueError(f"MSI fixture has changed: {file}")
    scenario = sys.argv[4] if len(sys.argv) > 4 else "recovery"
    assert scenario in ("cleanup-single", "cleanup-pair", "cleanup-conflict", "cleanup-path-error", "cleanup-msi-fault")
    if composition == "gui" and scenario == "recovery":
        native_go_tests(root, evidence)
    fixture = FeatureFixture(root, evidence, composition, metadata, scenario)
    try:
        fixture.committed_cleanup()
    finally:
        fixture.close()
        if fixture.owns_installation and fixture.installation.exists():
            expected = set(fixture.metadata["components"]) | {fixture.metadata["unowned"]}
            assert all(path.relative_to(fixture.installation).as_posix() in expected
                       for path in fixture.installation.rglob("*") if path.is_file())
            shutil.move(fixture.installation, evidence / "preserved-installation")

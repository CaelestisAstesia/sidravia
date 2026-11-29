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
    def __init__(self, root, evidence, composition, metadata, direct):
        super().__init__(root, evidence)
        self.composition = composition
        self.metadata = metadata
        self.direct = direct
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
                          if relative.startswith("good/") and details["productCode"] == codes[expected])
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
        selection = ("ADDLOCAL=Core", "REMOVE=Desktop") if self.composition == "core" else ()
        self.command("fresh-install", self.msiexec, "/i", self.package("good", BEFORE),
                     "/qn", "/norestart", "/L*V", self.evidence / "fresh-install.msi.log", *selection)
        if not self.ctl.is_file():
            raise RuntimeError("MSI did not create the owned installation")
        self.owns_installation = True
        (self.installation / self.metadata["unowned"]).write_bytes(b"unowned fixture")
        sentinel = self.state / "sentinel.txt"
        sentinel.write_bytes(b"configuration fixture")
        self.inspect("fresh", "old")
        if self.composition == "gui":
            subprocess.Popen([self.installation / "Sidravia.exe", "--skip-auto-login", "--start-visible"],
                             cwd=self.installation, env=self.env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        else:
            self.command("initial-daemon", self.ctl, "daemon", "start")
        prior = self.wait_runtime(BEFORE)
        if self.composition == "gui":
            self.window("initial-window")
        if not self.direct:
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
        assert sentinel.read_bytes() == b"configuration fixture"
        self.close()
        assert sentinel.read_bytes() == b"configuration fixture"
        self.inspect("uninstalled", None)
        assert (self.installation / self.metadata["unowned"]).read_bytes() == b"unowned fixture"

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
                self.command("uninstall-" + variant, self.msiexec, "/x", code, "/qn", "/norestart",
                             "/L*V", self.evidence / f"uninstall-{variant}.msi.log")
        if self.feed.exists():
            shutil.move(self.feed, self.evidence / "preserved-feed")
        if self.state.exists():
            shutil.copytree(self.state, self.evidence / "preserved-state")


if __name__ == "__main__":
    assert os.name == "nt" and os.environ.get("SIDRAVIA_MSI_ISOLATED") == "1"
    root, evidence = (Path(value).resolve() for value in sys.argv[1:3])
    composition = sys.argv[3]
    assert composition in ("gui", "core")
    evidence = evidence / composition
    evidence.mkdir()
    metadata = read_json(root / "formal-gate-metadata.json")
    if metadata["source"] != "f67902bf3809a4250c469488aacabcb54f857f42":
        raise ValueError("MSI source does not match the authorized candidate")
    if metadata["arch"] != {"AMD64": "amd64", "ARM64": "arm64"}[os.environ["PROCESSOR_ARCHITECTURE"]]:
        raise ValueError("MSI runtime architecture differs from the actual process")
    for file, proof in metadata["inputs"].items():
        if hashlib.sha256((root / file).read_bytes()).hexdigest() != proof["sha256"]:
            raise ValueError(f"MSI fixture has changed: {file}")
    fixture = FeatureFixture(root, evidence, composition, metadata,
                             sys.argv[4:] == ["direct"])
    try:
        fixture.run()
    finally:
        fixture.close()
        if fixture.owns_installation and fixture.installation.exists():
            expected = set(fixture.metadata["components"]) | {fixture.metadata["unowned"]}
            assert all(path.relative_to(fixture.installation).as_posix() in expected
                       for path in fixture.installation.rglob("*") if path.is_file())
            shutil.move(fixture.installation, evidence / "preserved-installation")

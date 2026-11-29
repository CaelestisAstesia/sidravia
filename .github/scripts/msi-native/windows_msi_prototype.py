"""Isolated Windows end-to-end MSI proof using the GUI's product CTL entry points."""

import ctypes
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import sys
import threading
import time
from urllib.parse import urlparse
from uuid import uuid4
import winreg

BEFORE = "0.6.0-rc.1"
AFTER = "0.6.0"


def read_json(path):
    return json.loads(path.read_bytes())


class Fixture:
    def __init__(self, root, evidence):
        self.root = root
        self.evidence = evidence
        self.feed = root / "feed"
        self.installation = Path(os.environ["LOCALAPPDATA"]) / "Programs/Sidravia-MSI-PoC"
        self.namespace = "msi-accept-" + uuid4().hex
        self.state = Path(os.environ["APPDATA"]) / "Sidravia/namespaces" / self.namespace
        self.runtime = self.state / "runtime.json"
        self.ctl = self.installation / "sidraviactl.exe"
        self.mgr = self.installation / "sidraviamgr.exe"
        self.env = dict(os.environ, SIDRAVIA_NAMESPACE=self.namespace)
        self.msiexec = Path(os.environ["SystemRoot"]) / "System32/msiexec.exe"
        self.powershell = Path(os.environ["SystemRoot"]) / "System32/WindowsPowerShell/v1.0/powershell.exe"
        self.path_owned = False
        self.autostart_owned = False
        self.installed = False

    def package(self, variant, version):
        return next((self.root / variant / version).glob("*.msi"))

    def command(self, label, *args, expected=0):
        outcome = subprocess.run(args, env=self.env, cwd=self.evidence, capture_output=True, timeout=75)
        (self.evidence / (label + ".stdout")).write_bytes(outcome.stdout)
        (self.evidence / (label + ".stderr")).write_bytes(outcome.stderr)
        if expected is not None and outcome.returncode != expected:
            raise AssertionError(f"{label}: {outcome.returncode} {outcome.stdout[-1600:]!r} {outcome.stderr[-1600:]!r}")
        return outcome

    def update(self, label, *args, expected=0):
        return json.loads(self.command(label, self.ctl, "update", *args, expected=expected).stdout)

    def set_feed(self, variant, *, corrupt=False):
        source = self.root / variant / AFTER
        target = self.feed / AFTER
        target.mkdir(parents=True, exist_ok=True)
        for file in source.iterdir():
            shutil.copyfile(file, (self.feed if file.name == "api.json" else target) / file.name)
        if corrupt:
            package = next(target.glob("*.msi"))
            with package.open("r+b") as data:
                first = data.read(1)
                data.seek(0)
                data.write(bytes([first[0] ^ 1]))

    def wait_runtime(self, version, different_from=None):
        deadline = time.monotonic() + 35
        while time.monotonic() < deadline:
            try:
                info = read_json(self.runtime)
                if info["productVersion"] == version and info["pid"] != different_from:
                    endpoint = urlparse(info["endpoint"])
                    assert endpoint.hostname == "127.0.0.1"
                    with socket.create_connection((endpoint.hostname, endpoint.port), timeout=.1):
                        return info
            except (OSError, ValueError):
                pass
            time.sleep(.05)
        raise AssertionError(f"daemon {version} never became reachable")

    def window(self, label):
        escaped = str(self.installation / "Sidravia.exe").replace("'", "''")
        script = (
            "$ErrorActionPreference='Stop'; $end=[DateTime]::UtcNow.AddSeconds(20); do {"
            "$g=Get-Process Sidravia -ErrorAction SilentlyContinue | "
            f"Where-Object {{ $_.Path -ieq '{escaped}' -and $_.MainWindowHandle -ne 0 }};"
            "if($g){$g | Select-Object -First 1 -ExpandProperty Id; exit 0};"
            "Start-Sleep -Milliseconds 50}while([DateTime]::UtcNow -lt $end);exit 1"
        )
        return int(self.command(label, self.powershell, "-NoProfile", "-NonInteractive", "-Command", script).stdout)

    def update_cache(self, path):
        root = Path(os.environ["LOCALAPPDATA"]) / "Sidravia/updates"
        cache = Path(path).parent.parent
        assert cache.is_relative_to(root)
        return cache

    def user_path(self):
        with winreg.OpenKey(winreg.HKEY_CURRENT_USER, "Environment") as key:
            try:
                path = winreg.QueryValueEx(key, "Path")[0]
            except FileNotFoundError:
                return False
        return str(self.installation).casefold() in {part.rstrip("\\").casefold() for part in path.split(";")}

    def autostart(self, label):
        return read_json_output(self.command(label, self.mgr, "status"))["autostart"]

    def arm_update(self, label):
        check = self.update(label + "-check", "check")["result"]["check"]
        candidate = check["candidate"]
        assert check["state"] == "available" and candidate["canApply"], check
        return ["--candidate", candidate["id"]]

    def corrupt_download(self, prior):
        self.set_feed("good", corrupt=True)
        args = self.arm_update("corrupt")
        result = self.update("corrupt-download", "download", *args, expected=1)
        assert result["ok"] is False, result
        assert self.wait_runtime(BEFORE)["pid"] == prior["pid"]
        return result["code"]

    def upgrade(self, profile, prior, expected_version, expected_code):
        self.set_feed(profile)
        args = self.arm_update(profile)
        download = self.update(profile + "-download", "download", *args)["result"]["downloaded"]
        cache = self.update_cache(download)
        outcome = cache / "msi-outcome.json"
        if outcome.exists():
            outcome.rename(self.evidence / (profile + "-previous-worker-outcome.json"))
        assert self.wait_runtime(BEFORE)["pid"] == prior["pid"]
        ended = []
        failure = []

        def observe():
            api = ctypes.WinDLL("kernel32", use_last_error=True)
            api.OpenProcess.restype = ctypes.c_void_p
            api.WaitForSingleObject.argtypes = [ctypes.c_void_p, ctypes.c_uint32]
            api.CloseHandle.argtypes = [ctypes.c_void_p]
            handle = api.OpenProcess(0x100000, False, prior["pid"])
            if not handle:
                failure.append("failed to open old daemon process")
                return
            try:
                if api.WaitForSingleObject(handle, 70000) == 0:
                    ended.append(time.monotonic())
                else:
                    failure.append("old daemon did not exit")
            finally:
                api.CloseHandle(handle)

        observer = threading.Thread(target=observe, daemon=True)
        observer.start()
        assert self.update(profile + "-apply", "apply", *args, "--confirm")["code"] == "handed_over"
        observer.join(timeout=15)
        assert ended and not failure, failure
        after = self.wait_runtime(expected_version, different_from=prior["pid"])
        ready = time.monotonic()
        desktop = self.window(profile + "-auto-reopened")
        visible = time.monotonic()
        deadline = time.monotonic() + 10
        while not outcome.exists() and time.monotonic() < deadline:
            time.sleep(.05)
        report = read_json(outcome)
        status = self.update(profile + "-status", "status", "--channel", "preview")
        assert status["result"]["installation"]["exitCode"] == expected_code, status
        assert report["exitCode"] == expected_code, report
        assert report["restartRequestedAt"].startswith("20"), report
        report.update(daemonUnavailableSeconds=round(ready-ended[0], 3),
                      visibleAfterExitSeconds=round(visible-ended[0], 3),
                      observedVersion=after["productVersion"], oldPID=prior["pid"], newPID=after["pid"],
                      desktopPID=desktop)
        for i, child in enumerate(sorted(cache.glob("msi-apply-*"), key=lambda item: item.stat().st_mtime)):
            for name in ("worker.log", "installation.log"):
                if (child / name).is_file():
                    shutil.copyfile(child / name, self.evidence / f"{profile}-{i}-{name}")
        (self.evidence / f"{profile}-timings.json").write_text(json.dumps(report), encoding="utf-8")
        print(json.dumps(report), flush=True)
        return after

    def run(self):
        if self.installation.exists() or self.feed.exists():
            raise RuntimeError("the transient prototype installation/feed already exists")
        self.state.mkdir(parents=True)
        self.installed = True
        self.command("fresh-install", self.msiexec, "/i", self.package("good", BEFORE),
                     "/qn", "/norestart", "/L*V", self.evidence / "fresh-install-msi.log")
        assert self.ctl.is_file()
        assert not self.user_path()
        self.command("enable-path", self.mgr, "path", "enable")
        self.path_owned = True
        assert self.user_path()
        if self.autostart("initial-autostart") == "disabled":
            self.command("enable-autostart", self.mgr, "autostart", "set", "daemon")
            self.autostart_owned = True
            assert self.autostart("autostart-enabled") == "daemon"
        sentinel = self.state / "msi-user-test.txt"
        sentinel.write_bytes(b"fixture user data")
        with (self.evidence / "initial-gui.log").open("wb") as log:
            subprocess.Popen([self.installation / "Sidravia.exe", "--skip-auto-login", "--start-visible"],
                             cwd=self.installation, env=self.env, stdout=log, stderr=subprocess.STDOUT)
        old = self.wait_runtime(BEFORE)
        self.window("initial-window")
        corrupt = self.corrupt_download(old)
        old = self.upgrade("rollback", old, BEFORE, 1603)
        self.upgrade("good", old, AFTER, 0)
        assert sentinel.read_bytes() == b"fixture user data"
        assert self.user_path()
        if self.autostart_owned:
            assert self.autostart("autostart-preserved") == "daemon"
        print(json.dumps({"corruptDownload": corrupt, "configurationSentinel": "preserved",
                          "userPath": "preserved", "autostart": "preserved" if self.autostart_owned else "not_owned"}), flush=True)

    def close(self):
        if not self.installed:
            return
        escaped = str(self.installation).replace("'", "''")
        script = (
            "$ErrorActionPreference='Stop'; Get-Process Sidravia,sidraviad -ErrorAction SilentlyContinue "
            f"| Where-Object {{ $_.Path -and [IO.Path]::GetDirectoryName($_.Path) -ieq '{escaped}' }} "
            "| Stop-Process -PassThru -ErrorAction Stop | Wait-Process -Timeout 12 -ErrorAction SilentlyContinue"
        )
        self.command("stop-owned-fixture", self.powershell, "-NoProfile", "-NonInteractive", "-Command", script)
        if self.mgr.exists():
            if self.autostart_owned:
                self.command("disable-owned-autostart", self.mgr, "autostart", "disable")
            if self.path_owned:
                self.command("disable-owned-path", self.mgr, "path", "disable")
        for version in (AFTER, BEFORE):
            outcome = self.command("uninstall-" + version, self.msiexec, "/x", self.package("good", version),
                                   "/qn", "/norestart", "/L*V", self.evidence / ("uninstall-" + version + ".msi.log"), expected=None)
            assert outcome.returncode in (0, 1605), outcome.returncode
        assert not self.ctl.exists()
        assert not self.user_path()
        shutil.rmtree(self.feed, ignore_errors=True)
        shutil.rmtree(self.state, ignore_errors=True)


def read_json_output(result):
    return json.loads(result.stdout)


if __name__ == "__main__":
    if os.name != "nt" or os.environ.get("SIDRAVIA_MSI_ISOLATED") != "1":
        raise RuntimeError("requires the isolated ordinary-user Windows acceptance domain")
    fixture = Fixture(*(Path(arg).resolve() for arg in sys.argv[1:]))
    try:
        fixture.run()
    finally:
        fixture.close()

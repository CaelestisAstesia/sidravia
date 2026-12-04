"""Native package-manager receipts from private, network-disabled Linux containers."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import uuid


SERVICE_ACTIONS = ("status", "register", "enable", "start", "restart", "stop", "disable", "unregister")
SERVICE_COMMANDS = {
    "sidraviactl.integration.service": ("sidraviactl", "integration", "service"),
    "sidraviamanager.service": ("sidraviamanager", "service"),
}
MANAGERS = {
    "dnf": ("dnf.install", "dnf.downgrade", "dnf.upgrade", "dnf.remove"),
    "apt": ("apt.install", "apt.remove", "dpkg.configure-pending", "apt.purge"),
    "systemd": tuple(f"{prefix}.{action}" for prefix in SERVICE_COMMANDS for action in SERVICE_ACTIONS),
}
MOUNT = Path("/fixture")
PACKAGE = "sidravia-core"
OWNER = "io.sidravia.acceptance.owner"


class PackageCheck(Exception):
    pass


def require(condition, reason):
    if not condition:
        raise PackageCheck(reason)


def sha256(path):
    with path.open("rb") as source:
        return hashlib.file_digest(source, "sha256").hexdigest()


def run_guest(family):
    manifest = json.loads((MOUNT / "artifacts.json").read_bytes())
    require(all(sha256(MOUNT / name) == digest for name, digest in manifest.items()), "guest_artifact_hash_mismatch")
    selection = json.loads((MOUNT / "selected.json").read_bytes())
    selected = set(selection["cases"] if isinstance(selection, dict) else selection)
    legacy_upgrade = isinstance(selection, dict) and selection.get("flow") == "legacy-upgrade"
    os.environ.update(LC_ALL="C", DEBIAN_FRONTEND="noninteractive")
    if family == "systemd":
        return run_service_guest(selected)
    actions = ("dnf.install", "dnf.upgrade", "dnf.remove") if legacy_upgrade and family == "dnf" else MANAGERS[family]
    last = max(index for index, action in enumerate(actions)
               if any(key.startswith(f"cli.{action}/") for key in selected))
    sentinel = Path.home() / ".config/Sidravia/fixture-user-data.txt"
    sentinel.parent.mkdir(parents=True, exist_ok=True)
    sentinel.write_bytes(b"owned synthetic configuration sentinel\n")
    data = sentinel.read_bytes()
    cases = {}
    setup = []
    observations = []

    def command(argv, *, expect=0):
        process = subprocess.run(argv, capture_output=True, encoding="utf-8", errors="replace", timeout=45)
        observations.append({"program": argv[0], "exitCode": process.returncode,
                             "stdoutPresent": bool(process.stdout), "stderrPresent": bool(process.stderr)})
        if expect is not None:
            reason = ("container_process_visibility_restricted" if
                      "process visibility is restricted" in process.stdout + process.stderr
                      else "native_command_exit_mismatch")
            require(process.returncode == expect, reason)
        return process

    def rpm_state():
        out = command(["rpm", "-q", "--qf", "%{NAME} %{VERSION}-%{RELEASE}", PACKAGE], expect=None)
        require(out.returncode in (0, 1), "native_index_query_failed")
        return out.stdout if out.returncode == 0 else None

    def dpkg_state():
        out = command(["dpkg-query", "-W", "-f=${db:Status-Abbrev} ${Version}", PACKAGE], expect=None)
        require(out.returncode in (0, 1), "native_index_query_failed")
        return out.stdout if out.returncode == 0 else None

    index = rpm_state if family == "dnf" else dpkg_state
    require(index() is None, "initial_package_index_not_empty")
    require(not Path("/usr/bin/sidraviactl").exists(), "initial_ctl_already_present")
    require(command(["runuser", "-u", "nobody", "--", "id", "-u"]).stdout.strip() not in ("", "0"),
            "unprivileged_guest_account_missing")
    for name in manifest:
        command(["runuser", "-u", "nobody", "--", "test", "-r", str(MOUNT / name)])

    def preserve_user_data():
        require(sentinel.read_bytes() == data, "package_operation_changed_user_data")

    def cli_available():
        output = command(["runuser", "-u", "nobody", "--", "sidraviactl", "update", "version"]).stdout
        version = json.loads(output)
        require(version["ok"] is True and version["result"]["buildId"], "installed_ctl_version_failed")
        return {"buildId": version["result"]["buildId"], "version": version["result"]["productVersion"]}

    def run_case(action, argv, expected, *, present=None, verify_extra=None):
        position = actions.index(action)
        if position > last:
            return
        observations.clear()
        before = index()
        key = "cli." + action + "/"
        rejection = key + "rejected-or-unavailable"
        if rejection in selected:
            denied = command(["runuser", "-u", "nobody", "--", *argv], expect=None)
            diagnostic = (denied.stderr + denied.stdout).lower()
            require(denied.returncode != 0 and any(word in diagnostic for word in ("permission denied", "superuser", "are you root")),
                    "unprivileged_package_operation_not_rejected")
            require(index() == before, "rejected_package_operation_changed_index")
            preserve_user_data()
            cases[rejection] = {
                "status": "passed", "commands": list(observations),
                "packageIndexBefore": before, "packageIndexAfter": before, "userDataPreserved": True,
            }
        normal = key + "normal"
        if position == last and normal not in selected:
            return
        observations.clear()
        try:
            command(argv)
            after = index()
            require(expected(after), "native_package_index_unexpected")
            installed = None
            if present is True:
                installed = cli_available()
            elif present is False:
                require(not Path("/usr/bin/sidraviactl").exists(), "removed_package_left_ctl")
            preserve_user_data()
            extra = verify_extra() if verify_extra else {}
            outcome = {"status": "passed", "packageIndexBefore": before, "packageIndexAfter": after,
                       "userDataPreserved": True, "installedCtlObserved": present, **extra}
            if installed:
                outcome["installedCtlIdentity"] = installed
        except (PackageCheck, OSError, ValueError, KeyError, subprocess.TimeoutExpired) as error:
            reason = str(error) if isinstance(error, PackageCheck) else type(error).__name__
            outcome = {"status": "blocked" if reason == "container_process_visibility_restricted" else "failed",
                       "reason": reason}
        observed = {**outcome, "commands": list(observations)}
        if normal in selected:
            cases[normal] = observed
        else:
            setup.append({"case": normal, **observed})
        require(outcome["status"] == "passed", "dependent_native_package_stage_failed")

    try:
        if family == "dnf":
            old_package, new_package = (str(MOUNT / name) for name in ("old.rpm", "new.rpm"))
            old_version, new_version = (
                command(["rpm", "-qp", "--qf", "%{NAME} %{VERSION}-%{RELEASE}", path]).stdout
                for path in (old_package, new_package)
            )
            require(old_version.startswith(PACKAGE + " ") and new_version.startswith(PACKAGE + " ")
                    and old_version != new_version, "candidate_rpm_pair_invalid")
            dnf = ["dnf", "-y", "--disable-repo=*", "--setopt=install_weak_deps=False", "--nogpgcheck"]
            initial_file, initial_version = (old_package, old_version) if legacy_upgrade else (new_package, new_version)
            run_case("dnf.install", [*dnf, "install", initial_file], lambda value: value == initial_version, present=True)
            if not legacy_upgrade:
                run_case("dnf.downgrade", [*dnf, "downgrade", old_package], lambda value: value == old_version, present=True)
            if any(key.startswith("cli.dnf.upgrade/") for key in selected):
                run_case("dnf.upgrade", [*dnf, "upgrade", new_package], lambda value: value == new_version, present=True)
            if last == actions.index("dnf.remove"):
                observations.clear()
                account = provision_service_user("packageuser", lambda args: command(args).stdout)
                unit = Path("/home/packageuser/.config/systemd/user/sidravia.service")
                ctl_args = [*account, "sidraviactl", "integration", "service"]
                command([*ctl_args, "register"])
                require(unit.is_file(), "rpm_erase_registration_precondition_missing")
                setup.append({"action": "register package-owned user unit before erase", "commands": list(observations)})
                def verify_erased_registration():
                    deadline = time.monotonic() + 10
                    while unit.exists() and time.monotonic() < deadline:
                        time.sleep(.1)
                    require(not unit.exists(), "rpm_erase_left_user_service_registration")
                    native = command([*account, "systemctl", "--user", "show", "sidravia.service",
                                      "-p", "LoadState", "--value"]).stdout.strip()
                    require(native == "not-found", "rpm_erase_left_loaded_unit")
                    return {"registeredBeforeErase": True, "systemdRegistrationRemoved": True}

                run_case("dnf.remove", [*dnf, "remove", PACKAGE], lambda value: value is None,
                         present=False, verify_extra=verify_erased_registration)
        else:
            package = str(MOUNT / "candidate.deb")
            require(command(["dpkg-deb", "-f", package, "Package"]).stdout.strip() == PACKAGE,
                    "candidate_deb_identity_invalid")
            version = command(["dpkg-deb", "-f", package, "Version"]).stdout.strip()
            installed = lambda value: value == f"ii  {version}"
            absent = lambda value: value is None or value.startswith("rc ")
            apt = ["apt", "-y", "-o", "Acquire::Retries=0", "-o", "Acquire::http::Timeout=3",
                   "-o", "Acquire::https::Timeout=3"]
            run_case("apt.install", [*apt, "install", package], installed, present=True)
            run_case("apt.remove", [*apt, "remove", PACKAGE], absent, present=False)
            if last >= actions.index("dpkg.configure-pending"):
                unpacked = command(["dpkg", "--unpack", package])
                require(index() == f"iU  {version}", "deb_unpacked_state_missing")
                setup.append({"action": "dpkg --unpack", "exitCode": unpacked.returncode})
                run_case("dpkg.configure-pending", ["dpkg", "--configure", "-a"], installed, present=True)
            def verify_purge():
                paths = (Path("/usr/lib/sidravia"), Path("/var/lib/sidravia/deb-maintenance"))
                require(all(not path.exists() for path in paths), "deb_purge_left_system_maintenance_state")
                return {"installationAndMaintenanceStateRemoved": True}

            run_case("apt.purge", [*apt, "purge", PACKAGE], lambda value: value is None, present=False,
                     verify_extra=verify_purge)
    except (PackageCheck, OSError, ValueError, KeyError, subprocess.TimeoutExpired) as error:
        return {"cases": cases, "setup": setup,
                "suiteFailure": str(error) if isinstance(error, PackageCheck) else type(error).__name__}
    return {"cases": cases, "setup": setup}


def provision_service_user(user, call):
    call(["useradd", "-m", user])
    uid = call(["id", "-u", user]).strip()
    require(uid.isdigit() and int(uid) != 0, "service_guest_user_not_ordinary")
    call(["loginctl", "enable-linger", user])
    call(["systemctl", "start", f"user@{uid}.service"])
    return ["runuser", "-u", user, "--", "env", f"XDG_RUNTIME_DIR=/run/user/{uid}", "SIDRAVIA_NAMESPACE="]


def run_service_guest(selected):
    cases = {}
    setup = []
    commands = []

    def call(argv, *, expect=0):
        result = subprocess.run(argv, capture_output=True, encoding="utf-8", errors="replace", timeout=60)
        commands.append({"program": argv[0], "exitCode": result.returncode, "stdoutPresent": bool(result.stdout),
                         "stderrPresent": bool(result.stderr)})
        require(result.returncode == expect, "native_service_command_failed")
        if expect:
            require(bool(result.stderr or result.stdout), "service_rejection_without_diagnostic")
        return result.stdout

    try:
        package = str(MOUNT / "new.rpm")
        require(call(["rpm", "-qp", "--qf", "%{NAME}", package]) == PACKAGE,
                "native_service_container_package_identity_wrong")
        call(["dnf", "-y", "--disable-repo=*", "--nogpgcheck", "install", package])
        for number, (prefix, entry) in enumerate(SERVICE_COMMANDS.items()):
            matches = [index for index, action in enumerate(SERVICE_ACTIONS)
                       if any(f"cli.{prefix}.{action}/{branch}" in selected
                              for branch in ("normal", "rejected-or-unavailable"))]
            if not matches:
                continue
            user = f"acceptance{number}"
            commands.clear()
            account = provision_service_user(user, call)
            setup.append({"action": "start isolated user manager", "commands": list(commands)})
            unit_path = Path("/home", user, ".config/systemd/user/sidravia.service")
            def native_unit():
                return dict(line.split("=", 1) for line in call([
                    *account, "systemctl", "--user", "show", "sidravia.service",
                    "-p", "LoadState", "-p", "UnitFileState", "-p", "ActiveState", "-p", "MainPID",
                ]).splitlines())

            def unit_bytes():
                return unit_path.read_bytes() if unit_path.is_file() else None

            previous_pid = 0
            for position, action in enumerate(SERVICE_ACTIONS[:max(matches) + 1]):
                key = f"cli.{prefix}.{action}/normal"
                rejected = f"cli.{prefix}.{action}/rejected-or-unavailable"
                current_case = rejected if rejected in selected else key
                commands.clear()
                try:
                    if rejected in selected:
                        before = native_unit()
                        before_unit = unit_bytes()
                        isolation = [*account[:-1], "SIDRAVIA_NAMESPACE=unavailable-service-owner"]
                        denied = json.loads(call([*isolation, *entry, action], expect=1))
                        if prefix == "sidraviamanager.service":
                            require(denied["version"] == 1 and denied["ok"] is False
                                    and denied["code"] == "service_unavailable", "manager_did_not_reject_service_namespace")
                        else:
                            require(denied["supported"] is False, "ctl_did_not_reject_service_namespace")
                        require(native_unit() == before and unit_bytes() == before_unit,
                                "rejected_namespace_changed_real_user_service")
                        cases[rejected] = {"status": "passed", "commands": list(commands), "nativeUnit": before,
                                           "realUserServicePreserved": True}
                    if position == max(matches) and key not in selected:
                        continue
                    current_case = key
                    commands.clear()
                    raw = json.loads(call([*account, *entry, action]))
                    if prefix == "sidraviamanager.service":
                        require(raw["version"] == 1 and raw["ok"] is True and raw["code"] == "ok",
                                "native_manager_service_receipt_invalid")
                        state = raw["userService"]
                    else:
                        state = raw
                    facts = native_unit()
                    registered = action not in {"status", "unregister"}
                    enabled = action in {"enable", "start", "restart", "stop"}
                    running = action in {"start", "restart"}
                    linger = call(["loginctl", "show-user", user, "-p", "Linger", "--value"]).strip()
                    require(state["registrationKnown"] is True and state["registered"] is registered
                            and state["enabled"] is enabled and state["running"] is running
                            and state["linger"] is (linger == "yes"), "product_service_snapshot_mismatch")
                    recovery_file = unit_path.parent / ".sidravia-switch.json"
                    require(not recovery_file.exists() and not state.get("recoveryPending")
                            and not state.get("recoveryBlocked"), "unexpected_service_recovery_state")
                    require(unit_path.is_file() is registered and
                            facts["LoadState"] == ("loaded" if registered else "not-found"),
                            "systemd_unit_registration_mismatch")
                    if registered:
                        unit = unit_path.read_text(encoding="utf-8")
                        require("ExecStart=" in unit and "/usr/lib64/sidravia/sidraviad" in unit,
                                "systemd_unit_target_mismatch")
                        require(facts["UnitFileState"] == ("enabled" if enabled else "disabled"),
                                "systemd_unit_enablement_mismatch")
                    native_pid = int(facts["MainPID"])
                    if running:
                        require(facts["ActiveState"] == "active" and native_pid > 0, "systemd_daemon_process_mismatch")
                        executable = call([*account, "readlink", f"/proc/{native_pid}/exe"]).strip()
                        require(executable == "/usr/lib64/sidravia/sidraviad", "systemd_daemon_executable_mismatch")
                        status = call([*account, "sidraviactl", "daemon", "status"])
                        require(f"PID：{native_pid}" in status, "service_daemon_ipc_generation_mismatch")
                        if action == "restart":
                            require(native_pid != previous_pid and not Path(f"/proc/{previous_pid}").exists(),
                                    "systemd_restart_did_not_replace_daemon")
                    else:
                        require(native_pid == 0 and facts["ActiveState"] == "inactive",
                                "systemd_service_should_be_inactive")
                        if action == "stop":
                            require(not Path(f"/proc/{previous_pid}").exists(), "systemd_stop_left_daemon")
                    previous_pid = native_pid
                    receipt = {"status": "passed", "commands": list(commands), "nativeUnit": facts,
                               "ordinaryUserObserved": True, "lingerObserved": linger == "yes",
                               "recoveryJournalAbsent": True}
                    if key in selected:
                        cases[key] = receipt
                    else:
                        setup.append({"case": key, **receipt})
                except (PackageCheck, OSError, ValueError, KeyError, subprocess.TimeoutExpired) as error:
                    receipt = {"status": "failed", "reason": str(error) if isinstance(error, PackageCheck)
                               else type(error).__name__, "commands": list(commands)}
                    if current_case in selected:
                        cases[current_case] = receipt
                    else:
                        setup.append({"case": current_case, **receipt})
                    raise
    except (PackageCheck, OSError, ValueError, KeyError, subprocess.TimeoutExpired) as error:
        return {"cases": cases, "setup": setup,
                "suiteFailure": str(error) if isinstance(error, PackageCheck) else type(error).__name__}
    return {"cases": cases, "setup": setup}


def run(root, args, family, selected):
    if family == "apt":
        image = args.debian_image
        artifacts = {"candidate.deb": args.deb_package}
    else:
        image = args.fedora_image
        artifacts = {"new.rpm": args.rpm_new}
        if family == "dnf":
            artifacts["old.rpm"] = args.rpm_old
    if not image or any(path is None or not path.is_file() for path in artifacts.values()):
        return {}, {"status": "blocked", "reason": "container_image_and_candidate_packages_required"}
    if not shutil.which("podman") or not hasattr(os, "geteuid") or os.geteuid() == 0:
        return {}, {"status": "blocked", "reason": "rootless_podman_required"}
    engine = ["podman", "--remote=false"]
    try:
        rootless = subprocess.run([*engine, "info", "--format", "{{.Host.Security.Rootless}}"],
                                  capture_output=True, text=True, timeout=12)
    except (OSError, subprocess.TimeoutExpired):
        return {}, {"status": "blocked", "reason": "local_rootless_podman_unavailable"}
    if rootless.returncode or rootless.stdout.strip() != "true":
        return {}, {"status": "blocked", "reason": "local_rootless_podman_unavailable"}
    try:
        image_query = subprocess.run([*engine, "image", "inspect", "--format", "{{.Id}} {{.Architecture}}", "--", image],
                                     capture_output=True, text=True, timeout=10)
    except (OSError, subprocess.TimeoutExpired):
        return {}, {"status": "blocked", "reason": "local_container_image_inspection_unavailable"}
    info = image_query.stdout.split()
    if image_query.returncode or len(info) != 2 or not re.fullmatch(r"(sha256:)?[0-9a-f]{64}", info[0]):
        return {}, {"status": "blocked", "reason": "local_container_image_missing"}
    image_id, image_arch = info
    if getattr(args, "native_architecture", image_arch) != image_arch:
        return {}, {"status": "blocked", "reason": "local_container_image_architecture_mismatch",
                    "imageId": image_id, "imageArchitecture": image_arch}
    owner = "sidravia-functional-" + uuid.uuid4().hex
    with tempfile.TemporaryDirectory(dir=args.output, prefix=f"{family}-input-") as directory:
        stage = Path(directory)
        stage.chmod(0o755)
        hashes = {}
        for name, source in artifacts.items():
            shutil.copyfile(source, stage / name)
            hashes[name] = sha256(stage / name)
        (stage / "artifacts.json").write_text(json.dumps(hashes), encoding="utf-8")
        (stage / "selected.json").write_text(json.dumps({"cases": selected, "flow": getattr(args, "package_flow", "standard")}), encoding="utf-8")
        shutil.copyfile(root / "tools/developer/functional_linux_packages.py", stage / "case.py")
        launch = [*engine, "run", "--rm", "--pull", "never", "--network", "none", "--pid", "private",
                  "--cgroupns", "private", "--label", f"{OWNER}={owner}", "--name", owner,
                  "-v", f"{stage.resolve()}:{MOUNT}:ro,Z"]
        if family in {"apt", "dnf"}:
            # Match package-maintenance process visibility within the private PID and user namespaces.
            launch.extend(["--cap-add", "SYS_PTRACE"])
        guest_command = ["python3", str(MOUNT / "case.py"), family]
        raw = {}
        status = None
        try:
            if family in {"systemd", "dnf"}:
                launched = subprocess.run([*launch, "--detach", "--systemd=always", image_id, "/usr/lib/systemd/systemd"],
                                          capture_output=True, text=True, timeout=30)
                if launched.returncode:
                    status = {"status": "blocked", "reason": "isolated_systemd_container_unavailable"}
                    process = None
                else:
                    process = subprocess.run([*engine, "exec", owner, *guest_command], capture_output=True,
                                             text=True, timeout=300)
            else:
                process = subprocess.run([*launch, image_id, *guest_command], capture_output=True, text=True, timeout=240)
            if process is not None and process.returncode:
                status = {"status": "blocked" if process.returncode == 125 else "failed",
                          "reason": "native_package_guest_did_not_produce_receipt"}
            elif process is not None:
                raw = json.loads(process.stdout)
        except KeyboardInterrupt:
            status = {"status": "interrupted", "reason": "user_interrupt"}
        except (OSError, ValueError, subprocess.TimeoutExpired):
            status = {"status": "failed", "reason": "native_package_receipt_unavailable"}
        finally:
            cleanup_interrupted = False

            def defer_interrupt(_signum, _frame):
                nonlocal cleanup_interrupted
                cleanup_interrupted = True

            previous = {sig: signal.signal(sig, defer_interrupt) for sig in (signal.SIGTERM, signal.SIGINT)}
            try:
                probe = subprocess.run([*engine, "container", "exists", owner], capture_output=True, timeout=12)
                if probe.returncode == 0:
                    label = subprocess.run([*engine, "container", "inspect", "--format",
                                            f'{{{{index .Config.Labels "{OWNER}"}}}}', owner],
                                           capture_output=True, text=True, timeout=12)
                    if label.returncode == 0 and label.stdout.strip() == owner:
                        # With --rm, stopping the exact labelled container removes its private state.
                        subprocess.run([*engine, "stop", "-t", "2", owner], capture_output=True, timeout=25)
                        probe = subprocess.run([*engine, "container", "exists", owner], capture_output=True, timeout=12)
                cleanup = "passed" if probe.returncode == 1 else "not_confirmed"
            except (OSError, subprocess.TimeoutExpired):
                cleanup = "not_confirmed"
            finally:
                for sig, handler in previous.items():
                    signal.signal(sig, handler)
    if cleanup_interrupted and cleanup == "passed":
        status = {"status": "interrupted", "reason": "user_interrupt"}
        raw = {}
    if cleanup != "passed":
        status = {"status": "failed", "reason": "native_package_guest_cleanup_unconfirmed"}
        raw = {}
    if status is None:
        reason = raw.get("suiteFailure", "native_package_stage_missing")
        status = {"status": "blocked" if raw.get("cases") else "failed", "reason": reason}
    provenance = {"evidenceHost": "rootless-linux-container", "imageId": image_id, "artifactSha256": hashes,
                  "containerOwner": owner, "imageArchitecture": image_arch, "localRootlessEngineVerified": True,
                  "isolatedNetwork": True, "cleanup": cleanup,
                  "setupStages": raw.get("setup", [])}
    return {key: {**receipt, **provenance} for key, receipt in raw.get("cases", {}).items()}, {**status, **provenance}


if __name__ == "__main__":
    print(json.dumps(run_guest(sys.argv[1])))

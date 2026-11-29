"""Check native Desktop bytes before rebuilding the deliberately changed Go sources."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile

from fixture_source import stage

REPO = Path(__file__).resolve().parents[3]
OLD = "b8747a3de45093ea9e46e307dbc3a24ceab473cd"
CANDIDATE = os.environ["MSI_CANDIDATE"]
VERSIONS = ("0.6.0-rc.1", "0.6.0")


def run(*args, **kwargs):
    return subprocess.run(args, check=True, **kwargs)


def rebuild(native, result, arch):
    if (native / "source-commit.txt").read_text().strip() != OLD:
        raise ValueError("native desktop provenance does not match the authorized source")
    # This case never launches the separate GUI. Check all reviewed Runner
    # and package settings, and use the exact original native GUI bytes only
    # to build an otherwise real single Core/Desktop MSI.
    run("git", "diff", "--exit-code", OLD, CANDIDATE, "--", "gui/windows", "gui/native", "gui/pubspec.lock")
    run("git", "diff", "--exit-code", "139bc71", CANDIDATE, "--", "gui")
    target = f"windows-{arch}"
    result.mkdir()
    with tempfile.TemporaryDirectory(prefix="msi-reuse-") as scratch:
        work = Path(scratch)
        fixture = work / "fixture"
        fixture.mkdir()
        archive = work / "candidate.tar"
        run("git", "archive", "--output", archive, CANDIDATE, cwd=REPO)
        run("tar", "-xf", archive, "-C", fixture)
        stage(fixture, bytes.fromhex(os.environ["FIXTURE_PUBLIC_KEY"]))
        for lane in ("official", "fixture"):
            (result / lane).mkdir()
        for version in VERSIONS:
            payload = native / "official" / version / "msi-input/payload"
            manifest = json.loads((payload / "sidravia-files.json").read_bytes())
            if (manifest["version"], manifest["buildId"], manifest["os"], manifest["arch"]) != (version, OLD, "windows", arch):
                raise ValueError("native file manifest identity mismatch")
            files = {record["path"]: record for record in manifest["files"]}
            desktop = work / version
            for relative in manifest["desktopFiles"]:
                part = Path(relative)
                if part.is_absolute() or ".." in part.parts:
                    raise ValueError("invalid native desktop member")
                source = payload / part
                with source.open("rb") as stream:
                    digest = hashlib.file_digest(stream, "sha256").hexdigest()
                if digest != files[relative]["sha256"] or source.stat().st_size != files[relative]["size"]:
                    raise ValueError(f"native GUI artifact changed: {relative}")
                leaf = desktop / part
                leaf.parent.mkdir(parents=True, exist_ok=True)
                shutil.copyfile(source, leaf)
            for lane, project in (("official", REPO), ("fixture", fixture)):
                output = result / lane / version
                run("go", "run", "-mod=readonly", "./tools/build", "--version", version, "--build-id", CANDIDATE,
                    "--target", target, "--installer-input", "msi", "--gui-directory", desktop, "--output", output,
                    cwd=project, env=dict(os.environ, GOTOOLCHAIN="local"))
        env = dict(os.environ, GOOS="windows", GOARCH=arch, CGO_ENABLED="0", GOTOOLCHAIN="local")
        run("go", "test", "-c", "-o", result / "msi-lock.test.exe", "./internal/update/internal/msi", cwd=REPO, env=env)
        run("go", "test", "-c", "-o", result / "msi-shell.test.exe", "./internal/installation/shellintegration", cwd=REPO, env=env)
    (result / "source-commit.txt").write_text(CANDIDATE + "\n", encoding="ascii")


if __name__ == "__main__":
    source, output = (Path(value).resolve() for value in sys.argv[1:3])
    rebuild(source, output, sys.argv[3])

"""Re-author the directly installed MSI, keeping both signed update inputs unchanged."""

from argparse import ArgumentParser
import json
from pathlib import Path
import shutil
import tempfile

from prepare import (CANDIDATE, check_removal_fault, digest, dump, installer,
                     msi_table, run, versioned_files)


def rebuild(source, out):
    filename = "formal-gate-metadata.json"
    metadata = json.loads((source / filename).read_text(encoding="utf-8"))
    arch = metadata["arch"]
    if metadata["source"] != CANDIDATE or arch != "arm64":
        raise ValueError("fixture artifact does not match the authorized ARM64 product")
    for relative, proof in metadata["inputs"].items():
        if digest(source / relative) != proof["sha256"]:
            raise ValueError(f"fixture artifact changed: {relative}")

    previous = next(path for path, proof in metadata["inputs"].items()
                    if proof["productCode"] == metadata["packages"]["old"]["productCode"])
    for profile in ("good", "rollback"):
        shutil.copytree(source / profile / "0.6.0", out / profile / "0.6.0")
    rebundled = out / previous
    rebundled.parent.mkdir(parents=True)
    old_files = metadata["fileHashes"]["old"]
    with tempfile.TemporaryDirectory(prefix="msi-predecessor-") as temp:
        work = Path(temp)
        run("msiextract", "--directory", work, source / previous, capture=True)
        payload, = [marker.parent for marker in work.rglob("sidravia-msi-poc")]
        extracted = {path.relative_to(payload).as_posix(): digest(path)
                     for path in payload.rglob("*") if path.is_file()}
        if extracted != old_files:
            raise ValueError("predecessor CAB differs from the previously verified file inventory")
        installer(payload, rebundled, arch, metadata["packages"]["old"]["version"], work, fail_removal=True)
    check_removal_fault(rebundled)
    if versioned_files(rebundled, old_files, "0.6.0.1") != metadata["inputs"][previous]["versionedFiles"]:
        raise ValueError("predecessor file versions changed")
    before = metadata["inputs"][previous]
    product = {row["Property"]: row["Value"] for row in msi_table(rebundled, "Property")}
    if product["ProductCode"] != before["productCode"] or "Arm64;1033" not in run(
            "msiinfo", "suminfo", rebundled, capture=True).decode():
        raise ValueError("predecessor MSI identity changed")
    metadata["predecessorOriginalSha256"] = before["sha256"]
    before["sha256"] = digest(rebundled)
    dump(out / filename, metadata)


if __name__ == "__main__":
    parser = ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("out", type=Path)
    args = parser.parse_args()
    source, out = args.source.resolve(), args.out.resolve()
    out.mkdir()
    rebuild(source, out)

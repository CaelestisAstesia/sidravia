# /// script
# requires-python = ">=3.11"
# dependencies = ["mcp==1.30.0"]
# ///
"""Local, trusted-checkout MCP adapter. dev.py owns execution and receipts."""
from __future__ import annotations

import asyncio
import json
import os
from pathlib import Path
import signal
import sys
from typing import Literal

import anyio
from mcp import types
from mcp.server import Server
from mcp.server.stdio import stdio_server
from pydantic import BaseModel, ConfigDict, Field

ROOT = Path(__file__).resolve().parents[2]
server = Server("sidravia-dev")


class Request(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, str_min_length=1, str_max_length=4096)


class Check(Request):
    """Plan (default), recommend from a Git base, or explicitly run selected repository checks."""
    action: Literal["plan", "recommend", "run"] = "plan"
    base: str | None = None
    scope: list[Literal["go", "python", "gui"]] | None = Field(None, min_length=1)
    go_checks: Literal["native", "cross", "full"] = "native"
    go_package: list[str] | None = Field(None, min_length=1)
    python_test: list[str] | None = Field(None, min_length=1)
    gui_test: list[str] | None = Field(None, min_length=1)
    jobs: int = Field(2, ge=1, le=4)
    stage_timeout: int = Field(900, ge=1, le=3600)
    preview_build: bool = False
    linux_build: bool = False


class Report(Request):
    """Inspect a recorded stage or native receipt under .project/evidence or .local. No raw log tails."""
    path: str
    kind: str = "stage"
    stage: str | None = None
    artifact_digest: str | None = None
    expected_sha: str | None = None
    expected_machine_sha256: str | None = None


class Visual(Request):
    """Capture GUI cases with a font_manifest or compare baseline and candidate. Use new .local output."""
    mode: Literal["capture", "compare"]
    output: str
    font_manifest: str | None = None
    request: str | None = None
    baseline: str | None = None
    candidate: str | None = None
    stage_timeout: int = Field(900, ge=1, le=3600)


class Verify(Request):
    """Run the repository Go/Python verifier. Prefer check for scoped work."""
    scope: Literal["go", "python", "all"] = "all"
    go_checks: Literal["native", "cross", "full"] = "full"
    jobs: int = Field(2, ge=1, le=4)


class Benchmark(Verify):
    """Measure repeated verifier runs using existing or disposable Go cache."""
    runs: int = Field(3, ge=2, le=20)
    cache: Literal["existing", "cold-warm"] = "existing"


class Manifest(Request):
    """Write a source manifest to a new .local file."""
    output: str
    require_clean: bool = False


class Package(Request):
    """Build and verify a Core archive on Linux from clean source. Use new .local output."""
    version: str | None = None
    output: str
    target: Literal["linux-amd64", "linux-arm64", "windows-amd64", "windows-arm64"]


class Linux(Request):
    """Build a Linux GUI archive or wrap an existing portable as RPM/DEB. Use new .local output."""
    artifact: Literal["package", "rpm", "rpm-core", "deb", "deb-core"]
    output: str
    version: str | None = None
    archive: str | None = None
    with_core: bool = False
    desktop_only: bool = False


class Release(Request):
    """Prepare unsigned metadata or verify existing metadata locally. No signing, downloads or publishing."""
    mode: Literal["prepare", "verify"]
    request: str
    public_key: str
    output: str | None = None
    manifest: str | None = None
    signature: str | None = None


class Preview(Request):
    """Check and build the offline web demo without starting a web server."""


TOOLS = {model.__name__.lower(): model for model in
         (Check, Report, Visual, Verify, Benchmark, Manifest, Package, Linux, Release, Preview)}


class Result(BaseModel):
    schema_version: Literal[1] = 1
    status: str
    exit_code: int | None = None
    error_code: str | None = None
    report: str | None = None
    output: str | None = None
    details: dict = Field(default_factory=dict)


def local_path(value, *, output=False):
    path = ROOT / value
    if path.is_symlink():
        raise ValueError
    resolved = path.resolve()
    roots = (ROOT / ".local",) if output else (ROOT / ".local", ROOT / ".project/evidence")
    if not any(root in resolved.parents for root in roots):
        raise ValueError
    return str(resolved)


def build_args(name, request):
    options = request.model_dump(exclude_none=True)
    for key in ("path", "baseline", "candidate", "font_manifest", "archive", "output",
                "request", "public_key", "manifest", "signature"):
        if key in options:
            options[key] = local_path(options[key], output=key == "output")
    args = [name]
    if name == "check":
        if any(not pkg.startswith("./") or ".." in Path(pkg).parts for pkg in request.go_package or []):
            raise ValueError
        action = options.pop("action")
        if action != "run":
            args.append("--" + action)
    elif name == "report":
        args.extend([options.pop("path"), "--tail-bytes=0"])
    elif name in ("visual", "release"):
        args.append(options.pop("mode"))
    elif name == "preview":
        args.append("--check")
    elif name == "linux":
        artifact = options.pop("artifact")
        archive = options.pop("archive", None)
        if artifact == "package":
            if archive:
                raise ValueError
            args.append("--package")
        elif archive and not request.desktop_only and not request.with_core:
            args.append("--" + artifact + "=" + archive)
        else:
            raise ValueError
    if name not in ("manifest", "linux", "preview"):
        args.append("--format=json")
    if name in ("check", "linux", "visual", "preview"):
        options["flutter"] = os.environ.get("SIDRAVIA_DEV_FLUTTER", ".local/bin/flutter")
    for key, value in options.items():
        flag = "--" + key.replace("_", "-")
        if isinstance(value, bool):
            if value:
                args.append(flag)
        else:
            for item in value if isinstance(value, list) else [value]:
                args.append(f"{flag}={item}")
    if any("\0" in arg for arg in args):
        raise ValueError
    return args


async def execute(args):
    # Keep protocol streams separate. SIGINT lets dev.py reap its own stage sessions.
    json_output = "--format=json" in args
    proc = await asyncio.create_subprocess_exec(
        os.environ.get("SIDRAVIA_DEV_PYTHON", sys.executable), str(ROOT / "tools/developer/dev.py"), *args,
        cwd=ROOT, start_new_session=True, stdin=asyncio.subprocess.DEVNULL,
        stdout=asyncio.subprocess.PIPE if json_output else asyncio.subprocess.DEVNULL,
        stderr=asyncio.subprocess.DEVNULL)
    try:
        async with asyncio.timeout(3600):
            raw, _ = await proc.communicate()
    finally:
        if proc.returncode is None:
            with anyio.CancelScope(shield=True):
                try:
                    os.killpg(proc.pid, signal.SIGINT)
                    await asyncio.wait_for(proc.communicate(), timeout=10)
                except (ProcessLookupError, TimeoutError):
                    try:
                        os.killpg(proc.pid, signal.SIGKILL)
                    except ProcessLookupError:
                        pass
                    await proc.communicate()
    if json_output and proc.returncode == 0 and not raw:
        raise ValueError
    return proc.returncode, json.loads(raw) if raw else {}


def summary(request, code, data):
    planned = isinstance(request, Check) and request.action != "run"
    status = data.get("status", "failed" if code else "planned" if planned else "passed")
    # Keep execution separate from reported acceptance. No command logs, env or raw errors.
    keys = ("kind", "scopes", "base_commit", "not_covered", "source_unchanged", "counts",
            "duration_seconds", "summary", "index", "repeat_seconds", "needs_review",
            "signature", "assets", "unsigned_manifest_published")
    details = {key: data[key] for key in keys if key in data}
    source = data.get("source") or {}
    details.update({key: source[key] for key in ("commit", "source_fingerprint") if key in source})
    if "source_unchanged" in data.get("facts", {}):
        details["source_unchanged"] = data["facts"]["source_unchanged"]
    if "acceptance" in data:
        acceptance = data["acceptance"]
        details.update({k: acceptance[k] for k in ("review_status", "source_comparison", "not_covered")})
    if "changes" in data:
        details["changes"] = data["changes"][:40]
        details["change_count"] = len(data["changes"])
    fields = ("name", "status", "exit_code", "duration_seconds", "timeout_seconds")
    stages = data.get("request", data).get("stages", [])
    if stages:
        details["stages"] = [{k: stage[k] for k in fields if k in stage} for stage in stages]
    review = isinstance(request, Visual) and request.mode == "compare" and code == 1 and status == "changes"
    return Result(status=status, exit_code=code, error_code="dev_failed" if code and not review else None,
                  report=data.get("report"), output=None if code else getattr(request, "output", None),
                  details=details)


@server.list_tools()
async def list_tools():
    return [types.Tool(name=name, description=model.__doc__, inputSchema=model.model_json_schema(),
                       outputSchema=Result.model_json_schema()) for name, model in TOOLS.items()]


@server.call_tool(validate_input=False)
async def call_tool(name, arguments):
    try:
        request = TOOLS[name].model_validate(arguments)
        args = build_args(name, request)
    except (KeyError, ValueError, OSError):
        return Result(status="failed", error_code="invalid_input").model_dump()
    try:
        code, data = await execute(args)
        return summary(request, code, data).model_dump()
    except TimeoutError:
        return Result(status="failed", error_code="timeout").model_dump()
    except (OSError, ValueError, KeyError, TypeError, AttributeError):
        return Result(status="failed", error_code="invalid_result").model_dump()


async def main():
    if os.name != "posix":
        raise SystemExit("The developer MCP server currently requires a POSIX host.")
    async with stdio_server() as (reader, writer):
        await server.run(reader, writer, server.create_initialization_options())


if __name__ == "__main__":
    asyncio.run(main())

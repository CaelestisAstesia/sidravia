"""Run with the optional MCP environment. Ordinary CLI CI has no SDK dependency."""
import importlib.util
import json
import os
from pathlib import Path
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parents[1]
ROOT = HERE.parents[1]
HAS_MCP = os.name == "posix" and importlib.util.find_spec("mcp") is not None


@unittest.skipUnless(HAS_MCP, "requires POSIX and the developer MCP SDK")
class DeveloperMCP(unittest.IsolatedAsyncioTestCase):
    async def test_stdio(self):
        from mcp import ClientSession, StdioServerParameters
        from mcp.client.stdio import stdio_client

        server = StdioServerParameters(command=sys.executable, args=[str(HERE / "dev_mcp.py")])
        (ROOT / ".local").mkdir(exist_ok=True)
        with tempfile.TemporaryDirectory(dir=ROOT / ".local") as directory:
            receipt = Path(directory) / "report.json"
            receipt.write_text(json.dumps({
                "schema": 1, "kind": "verification", "status": "failed",
                "stages": [{"name": "example", "status": "failed", "exit_code": 1,
                            "stderr": "example.stderr.log", "error": "secret-value"}],
            }))
            (receipt.parent / "example.stderr.log").write_text("secret-value")
            async with stdio_client(server) as (reader, writer), ClientSession(reader, writer) as client:
                await client.initialize()
                tools = (await client.list_tools()).tools
                self.assertTrue(all(t.outputSchema and not t.inputSchema["additionalProperties"] for t in tools))
                self.assertIn("check", {t.name for t in tools})

                async def call(name, args):
                    result = await client.call_tool(name, args)
                    self.assertFalse(result.isError, result)
                    self.assertNotIn("secret-value", str(result))
                    return result.structuredContent

                plan = await call("check", {"scope": ["python"], "python_test": ["test_dev.py"]})
                self.assertEqual(plan["status"], "planned")
                self.assertEqual(plan["details"]["stages"][0]["name"], "python-1")
                self.assertEqual((await call("check", {"action": "recommend"}))["status"], "planned")
                inspect = await call("report", {"path": directory})
                self.assertEqual(inspect["exit_code"], 0)
                self.assertEqual(inspect["status"], "failed")
                self.assertEqual(inspect["details"]["stages"][0]["exit_code"], 1)
                invalid = await call("check", {"scope": ["go"], "go_package": ["--help"]})
                self.assertEqual(invalid["error_code"], "invalid_input")
                for name, args in [
                    ("check", {"flutter": "/bin/sh"}),
                    ("check", {"action": "run", "jobs": True}),
                    ("check", {"scope": []}),
                    ("report", {"path": "../secret-value"}),
                    ("manifest", {"output": ".local/../README.md"}),
                    ("release", {"mode": "download", "request": "r", "public_key": "k"}),
                    ("linux", {"artifact": "integration", "version": "1", "output": ".local/a"}),
                ]:
                    self.assertEqual((await call(name, args))["error_code"], "invalid_input")
                before = receipt.read_bytes()
                self.assertEqual((await call("manifest", {"output": str(receipt)}))["status"], "failed")
                self.assertEqual(receipt.read_bytes(), before)

    async def test_all_commands_parse_and_do_not_take_executable_overrides(self):
        sys.path.insert(0, str(HERE))
        self.addCleanup(sys.path.remove, str(HERE))
        import dev
        import dev_mcp as adapter
        samples = {
            "check": {"action": "run", "scope": ["python"]},
            "verify": {}, "benchmark": {}, "report": {"path": ".local/run"},
            "manifest": {"output": ".local/manifest"},
            "visual": {"mode": "compare", "baseline": ".local/b", "candidate": ".local/c", "output": ".local/v"},
            "linux": {"artifact": "package", "version": "1", "output": ".local/l", "with_core": True},
            "package": {"target": "windows-arm64", "version": "1", "output": ".local/p"},
            "preview": {},
            "release": {"mode": "prepare", "request": ".local/r", "public_key": ".local/k", "output": ".local/o"},
        }
        comparison = adapter.Visual(**samples["visual"])
        review = adapter.summary(comparison, 1, {"status": "changes"})
        self.assertIsNone(review.error_code)
        self.assertEqual(review.status, "changes")
        self.assertEqual(adapter.summary(comparison, 2, {"status": "incompatible"}).error_code, "dev_failed")
        self.assertEqual(samples.keys(), adapter.TOOLS.keys())
        for name, params in samples.items():
            with self.subTest(name=name):
                model = adapter.TOOLS[name]
                self.assertFalse({"go", "flutter", "python", "argv", "env"} & model.model_fields.keys())
                args = dev.parse_args(adapter.build_args(name, model(**params)))
                self.assertEqual(args.command, name)

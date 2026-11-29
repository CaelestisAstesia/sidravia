"""Stage the immutable candidate with only a synthetic publisher and local update responses."""
import argparse
from pathlib import Path
import re
import sys


def rewrite(path, change):
    original = path.read_text(encoding="utf-8")
    replacement = change(original)
    if original == replacement:
        raise RuntimeError(f"fixture source patch failed: {path.name}")
    path.write_text(replacement, encoding="utf-8")


def stage(root, public):
    trust = root / "internal/release/trust.go"
    value = "".join(f"\\x{byte:02x}" for byte in public)
    rewrite(trust, lambda content: re.sub(r'const publisherPublicKey = "[^"]+"',
                                         lambda _: f'const publisherPublicKey = "{value}"', content, count=1))
    github = root / "internal/update/internal/github/github.go"
    adapter = (root / "internal/update/internal/testfixture/overlay_windows.go").read_text(encoding="utf-8")
    request = adapter.split('s + fmt.Sprintf(`', 1)[1].split('`, strconv.Quote(source))', 1)[0]
    feed = r'"C:\\Users\\Public\\SidraviaMSI\\fixtures\\feed"'
    rewrite(github, lambda content: content.replace('"context"', '"context"\n"os"\n"bytes"\n"path/filepath"', 1)
            + request.replace("%s", feed))
    hook = '\tif err := windows.SetEvent(proceed); err != nil {'
    rewrite(root / "internal/update/msi_windows.go", lambda content: content.replace(hook,
            '\tif os.Getenv("SIDRAVIA_MSI_TEST_BREAK_HANDOFF") == "1" {\n'
            '\t\treturn nil, errors.New("synthetic handoff interruption")\n\t}\n' + hook, 1))

    manager = root / "cmd/sidraviamanager/main.go"
    marker = "return run(args, os.Stdout, os.Executable,"
    trace = r'''output := io.Writer(os.Stdout)
	if len(args) == 2 && (args[1] == "disable" || args[1] == "uninstall-integration") {
		if logfile, err := os.OpenFile(`C:\Users\Public\SidraviaMSI\tests\manager-native.jsonl`, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600); err == nil {
			defer logfile.Close()
			output = io.MultiWriter(os.Stdout, logfile)
		}
	}
	return run(args, output, os.Executable,'''
    rewrite(manager, lambda content: content.replace(marker, trace, 1))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--root", type=Path, required=True)
    parser.add_argument("--test-public-key", required=True)
    args = parser.parse_args()
    public = bytes.fromhex(args.test_public_key)
    if len(public) != 32:
        sys.exit("expected a 32-byte synthetic public key")
    stage(args.root, public)

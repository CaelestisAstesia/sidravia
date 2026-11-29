"""Fetch exactly one artifact from the earlier publicly authorized native build."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import sys
import tempfile
import urllib.parse
import urllib.request
import zipfile


REPO = "CaelestisAstesia/sidravia"
RUN = 46248097542
COMMIT = "00dbaf46ce520ba332b8ffcacf346fea8bc9cff6"
BASE = f"https://api.github.com/repos/{REPO}/actions"
HEADERS = {"Authorization": "Bearer " + os.environ["GH_TOKEN"], "Accept": "application/vnd.github+json"}


def query(path):
    request = urllib.request.Request(BASE + path, headers=HEADERS)
    with urllib.request.urlopen(request, timeout=45) as handle:
        return json.load(handle)


def get(arch, output):
    assert os.environ["GITHUB_REPOSITORY"] == REPO and arch in ("amd64", "arm64")
    run = query(f"/runs/{RUN}")
    assert (run["repository"]["full_name"], run["head_sha"], run["run_attempt"]) == (REPO, COMMIT, 1), run["head_sha"]
    payload, = (item for item in query(f"/runs/{RUN}/artifacts?per_page=100")["artifacts"]
                if item["name"] == f"msi-input-{arch}" and not item["expired"])
    url = urllib.parse.urlparse(payload["archive_download_url"])
    assert (url.scheme, url.netloc, url.path) == ("https", "api.github.com",
                                                f"/repos/{REPO}/actions/artifacts/{payload['id']}/zip")
    output.mkdir()
    with tempfile.TemporaryDirectory(prefix="native-desktop-archive-") as directory:
        snapshot = Path(directory) / "native.zip"
        request = urllib.request.Request(url.geturl(), headers=HEADERS)
        # Keep the GitHub bearer token on its own host. The ZIP arrives via a
        # short-lived pre-authorized object-store URL instead.
        class GitHubRedirect(urllib.request.HTTPRedirectHandler):
            def redirect_request(self, req, fp, code, msg, headers, newurl):
                if urllib.parse.urlparse(newurl).scheme != "https":
                    raise ValueError("insecure artifact redirect")
                next_request = super().redirect_request(req, fp, code, msg, headers, newurl)
                if urllib.parse.urlparse(newurl).netloc != "api.github.com":
                    next_request.remove_header("Authorization")
                return next_request

        with urllib.request.build_opener(GitHubRedirect()).open(request, timeout=60) as response, snapshot.open("wb") as data:
            shutil.copyfileobj(response, data)
        with snapshot.open("rb") as data:
            assert "sha256:" + hashlib.file_digest(data, "sha256").hexdigest() == payload["digest"]
        with zipfile.ZipFile(snapshot) as archive:
            names = set(archive.namelist())
            assert "source-commit.txt" in names
            for member in sorted(names):
                if member == "source-commit.txt" or member.startswith("official/"):
                    path = Path(member)
                    assert not path.is_absolute() and ".." not in path.parts
                    archive.extract(member, output)
    print(f"Verified run {RUN}, artifact {payload['id']}, {payload['digest']}", flush=True)


if __name__ == "__main__":
    get(sys.argv[1], Path(sys.argv[2]))

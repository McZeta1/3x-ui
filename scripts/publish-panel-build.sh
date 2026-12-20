#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."

if [[ -n "$(git status --porcelain)" ]]; then
  echo "working tree is not clean; commit the source first" >&2
  exit 1
fi

branch="$(git branch --show-current)"
if [[ -z "$branch" ]]; then
  echo "not on a branch" >&2
  exit 1
fi
if [[ "$branch" != "test" ]]; then
  echo "panel builds may only be published from the test branch (current: $branch)" >&2
  exit 1
fi

source_commit="$(git rev-parse HEAD)"
version="$(tr -d '[:space:]' < internal/config/version)"
go_bin="${GO_BIN:-go}"
tmp="updates/.x-ui-build"
archive="updates/x-ui-linux-amd64.gz"

cleanup() { rm -f "$tmp"; }
trap cleanup EXIT

echo "building frontend bundle"
(cd frontend && npm run build)

echo "building $version from $branch@${source_commit:0:7}"
CGO_ENABLED=1 "$go_bin" build -buildvcs=true -trimpath \
  -ldflags "-s -w -X github.com/mhsanaei/3x-ui/v3/internal/config.buildBranch=$branch -X github.com/mhsanaei/3x-ui/v3/internal/config.buildCustomCommit=$source_commit" \
  -o "$tmp" .
gzip -9 -n -c "$tmp" > "$archive"
sha="$(sha256sum "$archive" | awk '{print $1}')"
size="$(stat -c%s "$archive")"

git add "$archive"
git commit -m "build(panel): $branch @ ${source_commit:0:7}"
build_commit="$(git rev-parse HEAD)"

python3 - "$branch" "$source_commit" "$build_commit" "$version" "$archive" "$sha" "$size" <<'PY'
import json
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

branch, source_commit, build_commit, version, archive, sha, size = sys.argv[1:]
path = Path("updates/index.json")
if path.exists():
    data = json.loads(path.read_text())
else:
    data = {"schema": 1, "branch": branch, "builds": []}
if data.get("branch") != branch:
    data = {"schema": 1, "branch": branch, "builds": []}
message = subprocess.check_output(
    ["git", "log", "-1", "--format=%s", source_commit], text=True
).strip()
build = {
    "commit": build_commit,
    "sourceCommit": source_commit,
    "version": version,
    "message": message,
    "builtAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
    "archive": archive,
    "sha256": sha,
    "size": int(size),
}
builds = [b for b in data.get("builds", []) if b.get("commit") != build_commit]
data["builds"] = [build, *builds][:20]
path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
PY

git add updates/index.json
git commit -m "chore(panel): publish $branch @ ${source_commit:0:7}"
echo "published $build_commit ($sha)"

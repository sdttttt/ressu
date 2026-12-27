#!/usr/bin/env python3
# Release build wrapper for ressu.
#
# mygo creates the DMG staging directory inside the `-o` output directory,
# and hdiutil refuses to open a mountpoint on external volumes mounted with
# `noowners` (e.g. this project on the "oldman" volume). Staging must
# therefore happen in a temp dir on the internal disk; the finished
# artifacts are copied back into the project so they land in the default
# layout (build/darwin-arm64/), identical to a plain `mygo build` on CI.
import glob
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

REPO_ROOT = Path(__file__).resolve().parent.parent


def main():
    # Work from the repository root so the script runs from any cwd, just
    # like `cd "$(dirname "$0")/.."` in the shell original.
    os.chdir(REPO_ROOT)

    # TemporaryDirectory lives under $TMPDIR on the internal disk (same
    # semantics as mktemp -d) and is removed on exit, like the shell trap.
    with tempfile.TemporaryDirectory(prefix="ressu-release-") as staging:
        dist = os.path.join(staging, "dist")
        result = subprocess.run(["mygo", "build", "-o", dist])
        if result.returncode != 0:
            print(f"mygo build failed with exit code {result.returncode}", file=sys.stderr)
            sys.exit(result.returncode)

        os.makedirs("build", exist_ok=True)
        # shutil.copytree places the source tree *at* build/darwin-arm64;
        # the rmtree first guards against BSD cp -R's nested-directory
        # behavior when a previous build directory is still present.
        target = os.path.join("build", "darwin-arm64")
        if os.path.exists(target):
            shutil.rmtree(target)
        shutil.copytree(os.path.join(dist, "darwin-arm64"), target)

        print("Release artifacts:")
        print("  build/darwin-arm64/Ressu.app")
        for dmg in sorted(glob.glob(os.path.join("build", "darwin-arm64", "*.dmg"))):
            print(f"  {dmg}")


if __name__ == "__main__":
    main()

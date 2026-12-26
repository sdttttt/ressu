#!/bin/sh
# Release build wrapper for ressu.
#
# mygo creates the DMG staging directory inside the `-o` output directory,
# and hdiutil refuses to open a mountpoint on external volumes mounted with
# `noowners` (e.g. this project on the "oldman" volume). Staging must
# therefore happen in a temp dir on the internal disk; the finished
# artifacts are copied back into the project so they land in the default
# layout (build/darwin-arm64/), identical to a plain `mygo build` on CI.
set -e

cd "$(dirname "$0")/.."

staging="$(mktemp -d)"
trap 'rm -rf "$staging"' EXIT

mygo build -o "$staging/dist"

mkdir -p build
rm -rf build/darwin-arm64
cp -R "$staging/dist/darwin-arm64" build/

echo "Release artifacts:"
echo "  build/darwin-arm64/Ressu.app"
for dmg in build/darwin-arm64/*.dmg; do
    echo "  $dmg"
done

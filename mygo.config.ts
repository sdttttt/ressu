import { defineConfig } from "mygo-cli";

import pkg from "./package.json";

export default defineConfig({
  name: "Ressu",
  slug: "ressu",
  identifier: "com.sdttttt.ressu",
  version: pkg.version,
  copyright: "© 2026 sdttttt",
  bindings: "webview/src/mygo.ts",
  frontendDist: "webview/dist",
  devUrl: "http://localhost:1886",
  devCommand: "bun run dev:web",
  buildCommand: "bun run build:web",
  // `bun run build:release` stages the DMG in a temp dir on the internal disk
  // (scripts/build-release.py): mygo creates the DMG staging directory inside
  // the `-o` output directory, and hdiutil refuses mountpoints on external
  // volumes mounted with `noowners` (e.g. this project on "oldman"). The
  // script copies the artifacts back to build/darwin-arm64/, so the final
  // layout matches the default. Plain `mygo build` is unaffected on CI.
  out: "build",
  // mygo skips bundle signing unless told otherwise and only warns "Not
  // signing"; an unsigned .app is rejected by macOS Gatekeeper. rcodesign
  // without a certificate produces an ad-hoc signature (equivalent to
  // `codesign --sign -`), so darwin/universal can be packaged on any host,
  // including the CI ubuntu runner.
  macos: {
    signCommand: "scripts/sign-macos.sh %1",
  },
});

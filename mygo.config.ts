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
});

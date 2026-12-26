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
  // The DMG staging directory is created inside the output directory, and its
  // hdiutil mountpoint is rejected on external volumes mounted with noowners
  // (e.g. this project on "oldman"). Release builds must override `out` to an
  // internal-disk path via `bun run build:release`; the default is fine on CI.
  out: "build",
});

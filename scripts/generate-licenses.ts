// Generates mygoui/about/licenses.json: the license records of every
// dependency distributed with the built application. Go third-party modules
// (statically linked into the binary) and frontend production packages
// (bundled into the shipped JavaScript) are both included; dev-only
// tooling is not.
//
// The output is committed to the repository as a go:embed input. CI
// re-runs this script and fails when the committed file drifts.
//
// Note: `go list -deps` reports the module set for the current GOOS. The
// generated file has been verified identical across darwin/linux/windows;
// if a platform-gated dependency is ever added, the Linux-only CI check may
// not catch a Windows-only delta.
import { execFileSync } from "node:child_process";
import { existsSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = fileURLToPath(new URL("..", import.meta.url));

// LicenseEntry is one dependency's license record in licenses.json.
interface LicenseEntry {
  kind: "go" | "frontend";
  name: string;
  version: string;
  license: string;
  url: string;
  text: string;
}

// goListTemplate makes go list emit "path|version|dir" per package; main
// workspace modules appear with an empty version and are filtered out.
const goListTemplate =
  "{{if .Module}}{{.Module.Path}}|{{.Module.Version}}|{{.Module.Dir}}{{end}}";

// licenseFileCandidates are the file names probed for license texts, in
// preference order (matched case-insensitively).
const licenseFileCandidates = [
  "license",
  "license.md",
  "license.txt",
  "licence",
  "licence.md",
  "licence.txt",
  "copying",
  "copying.md",
  "copying.txt",
];

// normalizeText collapses whitespace runs to single spaces, trims, and
// lowercases, so license signature matching survives formatting differences.
export function normalizeText(text: string): string {
  return text.replace(/\s+/g, " ").trim().toLowerCase();
}

// detectSpdx classifies a license text as an SPDX identifier. An explicit
// SPDX-License-Identifier line wins; otherwise well-known signatures are
// matched, most specific first; otherwise the caller's fallback is returned.
export function detectSpdx(text: string, fallback: string): string {
  for (const line of text.split("\n", 10)) {
    const match = line.match(/SPDX-License-Identifier:\s*(.+)/);
    if (match) {
      return match[1].trim();
    }
  }

  const normalized = normalizeText(text);
  const has = (needle: string) => normalized.includes(needle);
  if (has("apache license") && has("version 2.0, january 2004")) {
    return "Apache-2.0";
  }
  if (has("mozilla public license") && has("2.0")) {
    return "MPL-2.0";
  }
  if (has("the author disclaims all warranties") || has("bsd zero clause")) {
    return "0BSD";
  }
  if (has("the unlicense") || has("anyone is free to copy, modify, publish")) {
    return "Unlicense";
  }
  if (
    has("and isc disclaims all warranties") ||
    has(
      "permission to use, copy, modify, and/or distribute this software for any purpose with or without fee",
    )
  ) {
    return "ISC";
  }
  if (has("permission is hereby granted, free of charge")) {
    return "MIT";
  }
  if (has("redistribution and use in source and binary forms")) {
    return has("may be used to endorse or promote")
      ? "BSD-3-Clause"
      : "BSD-2-Clause";
  }
  return fallback;
}

// compareEntries orders entries by kind (Go modules first), then name, then
// version. Plain code-point comparisons keep the output deterministic across
// platforms; never switch to localeCompare.
export function compareEntries(a: LicenseEntry, b: LicenseEntry): number {
  const kinds = ["go", "frontend"];
  if (a.kind !== b.kind) {
    return kinds.indexOf(a.kind) - kinds.indexOf(b.kind);
  }
  if (a.name !== b.name) {
    return a.name < b.name ? -1 : 1;
  }
  if (a.version !== b.version) {
    return a.version < b.version ? -1 : 1;
  }
  return 0;
}

// findLicenseFile returns the path of the license file inside dir, probing
// the candidate names case-insensitively; it throws when none is found.
function findLicenseFile(dir: string): string {
  const present = readdirSync(dir);
  for (const candidate of licenseFileCandidates) {
    const actual = present.find((name) => name.toLowerCase() === candidate);
    if (actual) {
      return path.join(dir, actual);
    }
  }
  throw new Error(`no license file found in ${dir}`);
}

// collectGoModules lists every third-party Go module linked into the binary
// from the workspace root, with its license text from the module cache.
function collectGoModules(): LicenseEntry[] {
  const output = execFileSync(
    "go",
    ["list", "-deps", "-f", goListTemplate, "all"],
    { cwd: repoRoot, encoding: "utf8", maxBuffer: 64 * 1024 * 1024 },
  );

  const entries = new Map<string, LicenseEntry>();
  for (const line of output.split("\n")) {
    if (!line) {
      continue;
    }
    const parts = line.split("|");
    if (parts.length !== 3) {
      throw new Error(`unexpected go list line: ${line}`);
    }
    const [modulePath, version, dir] = parts;
    // Main workspace modules carry an empty version; first-party paths are
    // skipped defensively even though the version rule already excludes them.
    if (!version || modulePath.startsWith("github.com/sdttttt/ressu")) {
      continue;
    }
    const text = readFileSync(findLicenseFile(dir), "utf8");
    entries.set(modulePath, {
      kind: "go",
      name: modulePath,
      version,
      license: detectSpdx(text, "Unknown"),
      url: `https://pkg.go.dev/${modulePath}@${version}`,
      text: text.replace(/\r\n?/g, "\n"),
    });
  }
  return [...entries.values()];
}

// resolvePackage finds the installed directory of a package name, walking up
// through node_modules levels from fromDir; it returns null when the package
// is not installed (optional for peerDependencies edges).
function resolvePackage(fromDir: string, name: string): string | null {
  let current = fromDir;
  while (true) {
    const candidate = path.join(current, "node_modules", name);
    if (existsSync(candidate)) {
      return candidate;
    }
    const parent = path.dirname(current);
    if (parent === current || !current.startsWith(repoRoot)) {
      return null;
    }
    current = parent;
  }
}

// packageLicenseField extracts the license declaration of an npm package;
// missing or placeholder declarations abort the generation.
function packageLicenseField(manifest: Record<string, unknown>, name: string): string {
  const raw = manifest.license;
  const value = typeof raw === "string" ? raw : String(raw?.type ?? "");
  const normalized = value.replace(/[()]/g, "").trim();
  if (!normalized || normalized.toUpperCase() === "UNLICENSED") {
    throw new Error(`package ${name} declares no license`);
  }
  return normalized;
}

// packageRepositoryUrl derives a browsable URL from an npm package manifest.
function packageRepositoryUrl(
  manifest: Record<string, unknown>,
  name: string,
): string {
  const repository = manifest.repository;
  let url =
    typeof repository === "string"
      ? repository
      : String(repository?.url ?? "");
  url = url
    .replace(/^git\+/, "")
    .replace(/^github:/, "https://github.com/")
    .replace(/^git:\/\//, "https://")
    .replace(/\.git$/, "");
  if (!url.startsWith("http")) {
    url = `https://www.npmjs.com/package/${name}`;
  }
  return url;
}

// collectFrontendPackages walks the production dependency graph of the root
// package.json (dependencies plus resolvable peerDependencies) and records
// each package's license text from node_modules.
function collectFrontendPackages(): LicenseEntry[] {
  const rootManifest = JSON.parse(
    readFileSync(path.join(repoRoot, "package.json"), "utf8"),
  );
  const queue: Array<{ name: string; fromDir: string }> = Object.keys(
    rootManifest.dependencies ?? {},
  )
    .sort()
    .map((name) => ({ name, fromDir: repoRoot }));

  const entries: LicenseEntry[] = [];
  const resolved = new Map<string, string>();
  while (queue.length > 0) {
    const { name, fromDir } = queue.shift()!;
    const dir = resolvePackage(fromDir, name);
    if (!dir) {
      throw new Error(`cannot resolve package ${name} from ${fromDir}`);
    }
    const manifest = JSON.parse(
      readFileSync(path.join(dir, "package.json"), "utf8"),
    );
    const version = String(manifest.version ?? "");
    const key = `${name}@${version}`;
    const seen = resolved.get(key);
    if (seen) {
      // Diamond dependencies are normal; a conflicting directory for the
      // same name@version is a resolution error.
      if (seen !== dir) {
        throw new Error(`package ${key} resolves to conflicting directories`);
      }
      continue;
    }
    resolved.set(key, dir);

    const text = readFileSync(findLicenseFile(dir), "utf8");
    entries.push({
      kind: "frontend",
      name,
      version,
      license: detectSpdx(text, packageLicenseField(manifest, name)),
      url: packageRepositoryUrl(manifest, name),
      text: text.replace(/\r\n?/g, "\n"),
    });

    for (const edge of ["dependencies", "peerDependencies"] as const) {
      for (const dependency of Object.keys(manifest[edge] ?? {}).sort()) {
        // Mandatory edges must resolve; a peer edge is followed only when
        // the peer is actually installed.
        if (edge === "peerDependencies" && !resolvePackage(dir, dependency)) {
          continue;
        }
        queue.push({
          name: dependency,
          fromDir: path.dirname(path.join(dir, "package.json")),
        });
      }
    }
  }
  return entries;
}

// main collects both sides, validates the result, and writes the embed file.
function main(): void {
  const entries = [...collectGoModules(), ...collectFrontendPackages()];

  const problems: string[] = [];
  const seen = new Set<string>();
  for (const entry of entries) {
    if (!entry.name || !entry.version || !entry.license || !entry.url || !entry.text.trim()) {
      problems.push(`entry ${entry.name} has an empty required field`);
    }
    if (entry.kind !== "go" && entry.kind !== "frontend") {
      problems.push(`entry ${entry.name} has unknown kind ${entry.kind}`);
    }
    const key = `${entry.name}@${entry.version}`;
    if (seen.has(key)) {
      problems.push(`duplicate entry ${key}`);
    }
    seen.add(key);
  }
  if (problems.length > 0) {
    for (const problem of problems) {
      console.error(problem);
    }
    process.exit(1);
  }

  entries.sort(compareEntries);
  const output = path.join(repoRoot, "mygoui", "about", "licenses.json");
  writeFileSync(output, JSON.stringify({ version: 1, entries }, null, 2) + "\n");
  console.log(`wrote ${entries.length} license entries to ${path.relative(repoRoot, output)}`);
}

try {
  main();
} catch (error) {
  console.error(error instanceof Error ? error.message : error);
  process.exit(1);
}

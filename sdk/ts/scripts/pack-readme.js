// The README a packed package carries.
//
// README.md links the repository's documentation by relative path, which a
// checkout and GitHub resolve. A registry's page for the package resolves
// them against its own address, where they name nothing. So the packed
// README names each target absolutely, at the release's tag: the pages a
// reader reaches describe the version they installed.
//
//   node scripts/pack-readme.js stage     prepack: rewrite README.md, keeping the original aside
//   node scripts/pack-readme.js restore   postpack: put the original back
//
// Nothing here writes to stdout. `pnpm pack --json` prints a lifecycle
// script's stdout ahead of its own document, and the publication reads that
// output as JSON.

import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath, URL } from "node:url";

const SCHEME = /^[a-z][a-z0-9+.-]*:/i;
const IMAGE = /\.(?:avif|gif|jpe?g|png|svg|webp)$/i;
const FENCE = /^ {0,3}(`{3,}|~{3,})/;
// A link's or an image's destination, with the title a destination may carry.
const INLINE = /(\]\(\s*<?)([^)\s<>]+)(>?(?:\s+(?:"[^"]*"|'[^']*'))?\s*\))/g;
// A reference definition's destination.
const DEFINITION = /^( {0,3}\[[^\]]+\]:\s*<?)([^\s<>]+)/;
// The address an HTML element in the text names.
const ATTRIBUTE = /(\b(?:href|src)=")([^"]+)(")/g;

/**
 * Where a package's repository serves its files, read from the repository
 * field of its package.json.
 *
 * @param {{ repository?: { url?: string, directory?: string } }} pkg
 * @returns {{ web: string, raw: string, directory: string }}
 */
export function repositoryOf(pkg) {
  const url = pkg.repository?.url ?? "";
  const directory = pkg.repository?.directory ?? "";
  const github = /^git\+https:\/\/github\.com\/([^/]+)\/([^/]+?)\.git$/.exec(url);
  if (github === null || directory === "") {
    const found = JSON.stringify(pkg.repository);
    throw new Error(`package.json: repository names a GitHub repository and the package's directory in it; it is ${found}`);
  }
  const owner = github[1];
  const name = github[2];
  return {
    web: `https://github.com/${owner}/${name}`,
    raw: `https://raw.githubusercontent.com/${owner}/${name}`,
    directory,
  };
}

/**
 * markdown with every relative address in it named absolutely: a file at
 * the repository's page for it at ref, a directory at its listing, an image
 * at its bytes. An address with a scheme, a fragment of the page itself and
 * the text of code are left as they are.
 *
 * @param {string} markdown
 * @param {object} target
 * @param {string} target.web the repository's pages
 * @param {string} target.raw the repository's file contents
 * @param {string} target.directory the markdown file's directory in the repository
 * @param {string} target.ref the tag the addresses name
 * @param {(file: string) => "file" | "directory" | undefined} target.kindOf what the repository holds at a path
 * @returns {{ text: string, count: number }} the text, and how many addresses changed
 * @throws {Error} naming every address that names nothing in the repository
 */
export function absoluteLinks(markdown, target) {
  const problems = [];
  let count = 0;

  /** @param {string} address */
  const absolute = (address) => {
    if (SCHEME.test(address) || address.startsWith("#") || address.startsWith("//")) {
      return address;
    }
    const hash = address.indexOf("#");
    const file = hash === -1 ? address : address.slice(0, hash);
    const fragment = hash === -1 ? "" : address.slice(hash);
    if (file.startsWith("/")) {
      problems.push(`${address}: a path from the repository's root, which GitHub and a registry read differently; write it relative to this file`);
      return address;
    }
    const joined = path.posix.normalize(path.posix.join(target.directory, file));
    if (joined === ".." || joined.startsWith("../")) {
      problems.push(`${address}: leaves the repository`);
      return address;
    }
    const inRepository = joined.replace(/\/$/, "");
    let onDisk;
    try {
      onDisk = decodeURI(inRepository);
    } catch {
      problems.push(`${address}: is not a URL path`);
      return address;
    }
    const kind = target.kindOf(onDisk);
    if (kind === undefined) {
      problems.push(`${address}: names nothing in the repository`);
      return address;
    }
    count += 1;
    const suffix = inRepository === "." ? "" : `/${inRepository}`;
    if (kind === "directory") {
      return `${target.web}/tree/${target.ref}${suffix}${fragment}`;
    }
    if (IMAGE.test(inRepository)) {
      return `${target.raw}/${target.ref}${suffix}`;
    }
    return `${target.web}/blob/${target.ref}${suffix}${fragment}`;
  };

  /** @param {string} text */
  const rewritten = (text) => {
    const inline = text.replace(INLINE, (_, open, address, close) => open + absolute(address) + close);
    const elements = inline.replace(ATTRIBUTE, (_, open, address, close) => open + absolute(address) + close);
    return elements;
  };

  let fence = "";
  const lines = markdown.split("\n").map((line) => {
    const mark = FENCE.exec(line);
    if (fence !== "") {
      const closes = mark !== null && mark[1].startsWith(fence) && line.trim() === mark[1];
      if (closes) {
        fence = "";
      }
      return line;
    }
    if (mark !== null) {
      fence = mark[1];
      return line;
    }
    const definition = DEFINITION.exec(line);
    if (definition !== null) {
      const rest = line.slice(definition[0].length);
      return definition[1] + absolute(definition[2]) + rest;
    }
    return outsideCodeSpans(line, rewritten);
  });

  if (problems.length > 0) {
    throw new Error(`README.md links what a packed README cannot name:\n  ${problems.join("\n  ")}`);
  }
  return { text: lines.join("\n"), count };
}

/**
 * line with rewrite applied to its text and not to its code spans: a run
 * of backticks opens a span, and the next run of the same length closes it.
 *
 * @param {string} line
 * @param {(text: string) => string} rewrite
 */
function outsideCodeSpans(line, rewrite) {
  let out = "";
  let text = 0;
  let at = 0;
  while (at < line.length) {
    if (line[at] !== "`") {
      at += 1;
      continue;
    }
    const opened = runOfBackticks(line, at);
    const closing = closingRun(line, at + opened, opened);
    if (closing === -1) {
      at += opened;
      continue;
    }
    const end = closing + opened;
    out += rewrite(line.slice(text, at)) + line.slice(at, end);
    text = end;
    at = end;
  }
  out += rewrite(line.slice(text));
  return out;
}

/**
 * @param {string} line
 * @param {number} at
 */
function runOfBackticks(line, at) {
  let length = 0;
  while (line[at + length] === "`") {
    length += 1;
  }
  return length;
}

/**
 * Where the run of exactly length backticks at or after from starts, or -1.
 *
 * @param {string} line
 * @param {number} from
 * @param {number} length
 */
function closingRun(line, from, length) {
  let at = from;
  while (at < line.length) {
    if (line[at] !== "`") {
      at += 1;
      continue;
    }
    const run = runOfBackticks(line, at);
    if (run === length) {
      return at;
    }
    at += run;
  }
  return -1;
}

/**
 * Where stage keeps the README it rewrote: under node_modules, which no
 * checkout tracks and no package carries.
 *
 * @param {string} packageDir
 */
function asideOf(packageDir) {
  const aside = path.join(packageDir, "node_modules", ".cache", "pack-readme", "README.md");
  return aside;
}

/**
 * Rewrites packageDir's README.md for packing (absoluteLinks), at the tag
 * of the version its package.json states, and keeps the original aside for
 * restore. A README that links something the repository lacks is left as it
 * is, and the error names each such link.
 *
 * @param {string} packageDir
 * @returns {{ count: number, web: string, ref: string }} what the links now name
 */
export function stage(packageDir) {
  // A pack that never reached postpack left the original aside.
  restore(packageDir);
  const manifest = fs.readFileSync(path.join(packageDir, "package.json"), "utf8");
  const pkg = JSON.parse(manifest);
  const repository = repositoryOf(pkg);
  const up = repository.directory.split("/").map(() => "..");
  const root = path.resolve(packageDir, ...up);
  if (path.resolve(root, repository.directory) !== path.resolve(packageDir)) {
    throw new Error(`package.json: repository.directory is ${repository.directory}, which is not where this package is`);
  }
  /** @param {string} file */
  const kindOf = (file) => {
    const stat = fs.statSync(path.join(root, file), { throwIfNoEntry: false });
    if (stat === undefined) {
      return undefined;
    }
    if (stat.isDirectory()) {
      return "directory";
    }
    return "file";
  };
  // The repository tags a release vX.Y.Z, the version the package states.
  const ref = `v${pkg.version}`;
  const readme = path.join(packageDir, "README.md");
  const original = fs.readFileSync(readme, "utf8");
  const packed = absoluteLinks(original, { ...repository, ref, kindOf });
  const aside = asideOf(packageDir);
  fs.mkdirSync(path.dirname(aside), { recursive: true });
  fs.writeFileSync(aside, original);
  fs.writeFileSync(readme, packed.text);
  return { count: packed.count, web: repository.web, ref };
}

/**
 * Puts back the README stage kept aside, when there is one.
 *
 * @param {string} packageDir
 * @returns {boolean} whether there was one
 */
export function restore(packageDir) {
  const aside = asideOf(packageDir);
  if (!fs.existsSync(aside)) {
    return false;
  }
  fs.renameSync(aside, path.join(packageDir, "README.md"));
  return true;
}

/** @param {string[]} args */
function main(args) {
  const packageDir = fileURLToPath(new URL("..", import.meta.url));
  const command = args[0];
  if (args.length === 1 && command === "stage") {
    let staged;
    try {
      staged = stage(packageDir);
    } catch (err) {
      const reason = err instanceof Error ? err.message : String(err);
      process.stderr.write(`pack-readme: ${reason}\n`);
      return 1;
    }
    process.stderr.write(`pack-readme: ${staged.count} links name ${staged.web} at ${staged.ref}\n`);
    return 0;
  }
  if (args.length === 1 && command === "restore") {
    restore(packageDir);
    return 0;
  }
  process.stderr.write("usage: pack-readme.js stage | restore\n");
  return 2;
}

// Node names the script it runs by the path it was given, and a module by
// the file that path resolves to: compare the two as files.
const script = process.argv[1];
if (script !== undefined && fs.realpathSync(script) === fileURLToPath(import.meta.url)) {
  process.exitCode = main(process.argv.slice(2));
}

// The packed README's links (pack-readme.js): what each form of address
// becomes, what is left alone, and that this package's own README packs.

import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, URL } from "node:url";
import { afterEach, describe, expect, it } from "vitest";
import { absoluteLinks, repositoryOf, restore, stage } from "./pack-readme.js";

const packageDir = fileURLToPath(new URL("..", import.meta.url));
const web = "https://github.com/example/widgets";
const raw = "https://raw.githubusercontent.com/example/widgets";

/** What a repository of these files and directories holds at a path. */
function holding(files, directories) {
  return (file) => {
    if (files.includes(file)) {
      return "file";
    }
    if (directories.includes(file)) {
      return "directory";
    }
    return undefined;
  };
}

const target = {
  web,
  raw,
  directory: "sdk/ts",
  ref: "v1.2.3",
  kindOf: holding(["docs/guide.md", "docs/logo.svg", "docs/a b.md", "sdk/ts/LICENSE"], [".", "examples/server", "docs"]),
};

/** Every address the text names outside fenced code, read loosely. */
function addresses(text) {
  const prose = text.replace(/^ {0,3}(`{3,}|~{3,})[\s\S]*?^ {0,3}\1[^\n]*$/gm, "");
  const found = [...prose.matchAll(/\]\(\s*<?([^)\s<>]+)/g), ...prose.matchAll(/\b(?:href|src)="([^"]+)"/g)];
  return found.map((match) => match[1]);
}

describe("repositoryOf", () => {
  it("reads this package's repository and its directory in it", () => {
    const pkg = JSON.parse(fs.readFileSync(path.join(packageDir, "package.json"), "utf8"));
    expect(repositoryOf(pkg)).toEqual({
      web: "https://github.com/ashtonian/quarry",
      raw: "https://raw.githubusercontent.com/ashtonian/quarry",
      directory: "sdk/ts",
    });
  });

  it.each([
    ["no repository", {}],
    ["no directory", { repository: { url: "git+https://github.com/example/widgets.git" } }],
    ["another host", { repository: { url: "git+https://example.com/example/widgets.git", directory: "sdk/ts" } }],
  ])("refuses %s", (_, pkg) => {
    expect(() => repositoryOf(pkg)).toThrow(/repository names a GitHub repository/);
  });
});

describe("absoluteLinks", () => {
  it.each([
    ["a file", "[guide](../../docs/guide.md)", `[guide](${web}/blob/v1.2.3/docs/guide.md)`],
    ["a file's heading", "[guide](../../docs/guide.md#install)", `[guide](${web}/blob/v1.2.3/docs/guide.md#install)`],
    ["a file of the package", "[licence](LICENSE)", `[licence](${web}/blob/v1.2.3/sdk/ts/LICENSE)`],
    ["a directory", "[server](../../examples/server/)", `[server](${web}/tree/v1.2.3/examples/server)`],
    ["a directory named without its slash", "[docs](../../docs)", `[docs](${web}/tree/v1.2.3/docs)`],
    ["the repository itself", "[root](../..)", `[root](${web}/tree/v1.2.3)`],
    ["an image", "![logo](../../docs/logo.svg)", `![logo](${raw}/v1.2.3/docs/logo.svg)`],
    ["an image that links", "[![logo](../../docs/logo.svg)](../../docs/guide.md)", `[![logo](${raw}/v1.2.3/docs/logo.svg)](${web}/blob/v1.2.3/docs/guide.md)`],
    ["a title", '[guide](../../docs/guide.md "The guide")', `[guide](${web}/blob/v1.2.3/docs/guide.md "The guide")`],
    ["angle brackets", "[guide](<../../docs/guide.md>)", `[guide](<${web}/blob/v1.2.3/docs/guide.md>)`],
    ["an encoded path", "[page](../../docs/a%20b.md)", `[page](${web}/blob/v1.2.3/docs/a%20b.md)`],
    ["a reference definition", '[guide]: ../../docs/guide.md "The guide"', `[guide]: ${web}/blob/v1.2.3/docs/guide.md "The guide"`],
    ["an element's address", '<a href="../../docs/guide.md"><img src="../../docs/logo.svg" width="80"></a>', `<a href="${web}/blob/v1.2.3/docs/guide.md"><img src="${raw}/v1.2.3/docs/logo.svg" width="80"></a>`],
    ["two on a line", "[a](../../docs/guide.md) and [b](LICENSE)", `[a](${web}/blob/v1.2.3/docs/guide.md) and [b](${web}/blob/v1.2.3/sdk/ts/LICENSE)`],
  ])("names %s absolutely", (_, markdown, want) => {
    expect(absoluteLinks(markdown, target).text).toBe(want);
  });

  it.each([
    ["an address with a scheme", "[rfc](https://www.rfc-editor.org/rfc/rfc9110.html) [mail](mailto:a@example.com)"],
    ["a heading of the page", "[configuration](#configuration)"],
    ["a protocol-relative address", "[cdn](//cdn.example.com/x.js)"],
    ["a code span", "Write `[guide](../../docs/guide.md)` for a link."],
    ["a code span that holds a backtick", "Write ``a ` [guide](../../docs/missing.md)`` so."],
    ["a fenced block", "```md\n[guide](../../docs/missing.md)\n```"],
    ["a fenced block that holds a shorter fence", "````md\n```\n[guide](../../docs/missing.md)\n```\n````"],
    ["a tilde fence", "~~~\n[guide](../../docs/missing.md)\n~~~"],
  ])("leaves %s as it is", (_, markdown) => {
    expect(absoluteLinks(markdown, target)).toEqual({ text: markdown, count: 0 });
  });

  it("rewrites the text around code and after a fence closes", () => {
    const markdown = ["`a` [guide](../../docs/guide.md) `b`", "```", "[x](../../docs/missing.md)", "```", "[licence](LICENSE)"].join("\n");
    const packed = absoluteLinks(markdown, target);
    expect(packed.count).toBe(2);
    expect(packed.text.split("\n")).toEqual([
      `\`a\` [guide](${web}/blob/v1.2.3/docs/guide.md) \`b\``,
      "```",
      "[x](../../docs/missing.md)",
      "```",
      `[licence](${web}/blob/v1.2.3/sdk/ts/LICENSE)`,
    ]);
  });

  it("refuses every address it cannot name, in one error", () => {
    const markdown = ["[gone](../../docs/gone.md)", "[out](../../../other/README.md)", "[rooted](/docs/guide.md)", "[bad](../../docs/%E0%A4%A.md)"].join("\n");
    let message = "";
    try {
      absoluteLinks(markdown, target);
    } catch (err) {
      message = err.message;
    }
    expect(message.split("\n").slice(1)).toEqual([
      "  ../../docs/gone.md: names nothing in the repository",
      "  ../../../other/README.md: leaves the repository",
      "  /docs/guide.md: a path from the repository's root, which GitHub and a registry read differently; write it relative to this file",
      "  ../../docs/%E0%A4%A.md: is not a URL path",
    ]);
  });
});

describe("this package's README", () => {
  it("packs: every relative address in it names something the repository holds", () => {
    const pkg = JSON.parse(fs.readFileSync(path.join(packageDir, "package.json"), "utf8"));
    const repository = repositoryOf(pkg);
    const root = path.resolve(packageDir, "../..");
    const kindOf = (file) => {
      const stat = fs.statSync(path.join(root, file), { throwIfNoEntry: false });
      if (stat === undefined) {
        return undefined;
      }
      return stat.isDirectory() ? "directory" : "file";
    };
    const isRelative = (address) => !/^[a-z][a-z0-9+.-]*:|^#/i.test(address);
    const readme = fs.readFileSync(path.join(packageDir, "README.md"), "utf8");
    const packed = absoluteLinks(readme, { ...repository, ref: "v0.0.0", kindOf });
    expect(packed.count).toBe(addresses(readme).filter(isRelative).length);
    expect(addresses(packed.text).filter(isRelative)).toEqual([]);
  });
});

describe("stage and restore", () => {
  /** @type {string[]} */
  const made = [];
  afterEach(() => {
    for (const dir of made.splice(0)) {
      fs.rmSync(dir, { recursive: true, force: true });
    }
  });

  /** A repository on disk whose package at sdk/ts has this README. */
  function repositoryWith(readme) {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), "pack-readme-"));
    made.push(root);
    const dir = path.join(root, "sdk", "ts");
    fs.mkdirSync(dir, { recursive: true });
    fs.mkdirSync(path.join(root, "docs"));
    fs.writeFileSync(path.join(root, "docs", "guide.md"), "# Guide\n");
    const pkg = { name: "widgets", version: "1.2.3", repository: { type: "git", url: "git+https://github.com/example/widgets.git", directory: "sdk/ts" } };
    fs.writeFileSync(path.join(dir, "package.json"), JSON.stringify(pkg));
    fs.writeFileSync(path.join(dir, "README.md"), readme);
    return dir;
  }

  const original = "# Widgets\n\nRead the [guide](../../docs/guide.md).\n";
  const packed = `# Widgets\n\nRead the [guide](${web}/blob/v1.2.3/docs/guide.md).\n`;

  it("rewrites the README at the version's tag, then puts the original back", () => {
    const dir = repositoryWith(original);
    expect(stage(dir)).toEqual({ count: 1, web, ref: "v1.2.3" });
    expect(fs.readFileSync(path.join(dir, "README.md"), "utf8")).toBe(packed);
    expect(restore(dir)).toBe(true);
    expect(fs.readFileSync(path.join(dir, "README.md"), "utf8")).toBe(original);
    expect(restore(dir)).toBe(false);
  });

  it("starts from the original after a pack that never restored it", () => {
    const dir = repositoryWith(original);
    stage(dir);
    expect(stage(dir)).toEqual({ count: 1, web, ref: "v1.2.3" });
    expect(fs.readFileSync(path.join(dir, "README.md"), "utf8")).toBe(packed);
    restore(dir);
    expect(fs.readFileSync(path.join(dir, "README.md"), "utf8")).toBe(original);
  });

  it("leaves a README it cannot pack as it is", () => {
    const broken = "Read the [guide](../../docs/gone.md).\n";
    const dir = repositoryWith(broken);
    expect(() => stage(dir)).toThrow(/names nothing in the repository/);
    expect(fs.readFileSync(path.join(dir, "README.md"), "utf8")).toBe(broken);
    expect(restore(dir)).toBe(false);
  });

  it("refuses a directory the package is not at", () => {
    const dir = repositoryWith(original);
    const pkg = JSON.parse(fs.readFileSync(path.join(dir, "package.json"), "utf8"));
    pkg.repository.directory = "sdk/js";
    fs.writeFileSync(path.join(dir, "package.json"), JSON.stringify(pkg));
    expect(() => stage(dir)).toThrow(/repository.directory is sdk\/js, which is not where this package is/);
    expect(fs.readFileSync(path.join(dir, "README.md"), "utf8")).toBe(original);
  });
});

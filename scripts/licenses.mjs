// Prints the licenses of everything that ends up in the mocker binary.
import { execFileSync } from "node:child_process";
import { existsSync, readdirSync, readFileSync } from "node:fs";
import { basename, join, relative } from "node:path";

const run = (cmd, args, env) => execFileSync(cmd, args, { encoding: "utf8", env: { ...process.env, ...env }, maxBuffer: 1 << 26 }).trim();
const found = new Map(); // name -> text

function add(name, dir) {
  const files = readdirSync(dir).filter((f) => /^(licen[cs]e|copying|notice|ofl)/i.test(f) && !/\.(go|js|ts)$/.test(f)).sort();
  if (files.length) return found.set(name, files.map((f) => readFileSync(join(dir, f), "utf8").trim()).join("\n\n"));
  const pkg = join(dir, "package.json");
  if (!existsSync(pkg)) throw new Error(`${name} has no license file`);
  const { license, author } = JSON.parse(readFileSync(pkg, "utf8"));
  if (!license) throw new Error(`${name} names no license`);
  console.error(`note: ${name} ships no license text, only "${license}"`);
  found.set(name, `License: ${license}\nAuthor: ${author?.name ?? author ?? "see the package"}`);
}

const goroot = run("go", ["env", "GOROOT"]);
// Homebrew keeps the license one folder up.
add("Go standard library", existsSync(join(goroot, "LICENSE")) ? goroot : join(goroot, ".."));
for (const GOOS of ["linux", "darwin", "windows"]) {
  const format = "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}";
  for (const line of new Set(run("go", ["list", "-deps", "-f", format, "."], { GOOS, CGO_ENABLED: "0" }).split("\n"))) {
    if (line) add(...line.split("\t"));
  }
}

const ui = "ui/node_modules";
const packages = run("npm", ["--prefix", "ui", "ls", "--omit=dev", "--all", "--parseable"]).split("\n").slice(1);
packages.push(join(process.cwd(), ui, "tailwindcss")); // its base styles are in the CSS
for (const dir of packages) {
  if (basename(dir) === "ui" || dir.includes("/@types/") || !existsSync(join(dir, "package.json"))) continue;
  const { name, version } = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
  if (relative(ui, dir) && name) add(`${name} ${version}`, dir);
}

const line = "=".repeat(78);
console.log("Mocker includes the software below. Each part is under its own license.\n");
for (const [name, text] of [...found].sort(([a], [b]) => (a < b ? -1 : 1))) console.log(`${line}\n${name}\n${line}\n\n${text}\n`);

// Build the deployed launcher from source into launcher-dist. Wrangler runs
// this before every upload, so the Worker is never published without the
// launcher or with a stale one.
import {execFileSync} from "node:child_process";
import {rm} from "node:fs/promises";
import {dirname, join, resolve} from "node:path";
import {fileURLToPath} from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../../..");
const run = (command, ...args) => execFileSync(command, args, {cwd: root, stdio: "inherit"});
const npm = (...args) => execFileSync("npm", args, {cwd: root, stdio: "inherit", shell: process.platform === "win32"});
const out = join(here, "../launcher-dist");
npm("--prefix", "ui/react", "ci", "--ignore-scripts", "--no-audit", "--no-fund");
npm("--prefix", "ui/react", "run", "build:launcher");
await rm(out, {recursive: true, force: true});
run(process.execPath, join(here, "package-launcher.mjs"), out, join(here, "nexus-connect.json"), join(root, "ui/react/dist/launcher.js"));

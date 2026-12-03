// Package immutable launcher assets for an explicitly configured deployment.
// No cloud calls, credentials, test fixtures or consumer repository changes.
import {mkdir, cp, writeFile, readFile, readdir, stat} from "node:fs/promises";
import {resolve, dirname, join, basename} from "node:path";
import {fileURLToPath} from "node:url";
import {createHash} from "node:crypto";
import {execFileSync} from "node:child_process";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "../../..");
const [outArg, configArg, bundleArg] = process.argv.slice(2);
if (!outArg || !configArg || !bundleArg) throw Error("usage: node package-launcher.mjs OUTPUT CONFIG_JSON BUNDLED_LAUNCHER_JS");
const out = resolve(outArg);
const config = JSON.parse(await readFile(configArg,"utf8"));
if (!config || Object.keys(config).sort().join(",") !== "origin,productName,themeColor" || typeof config.origin !== "string" || !/^https:\/\/[a-z0-9.-]+$/.test(config.origin) ||
    new URL(config.origin).origin !== config.origin || typeof config.productName !== "string" ||
    !/^[A-Za-z0-9][A-Za-z0-9 ._-]{0,47}$/.test(config.productName) ||
    typeof config.themeColor !== "string" || !/^#[0-9a-fA-F]{6}$/.test(config.themeColor)) throw Error("invalid launcher configuration");
const assets = join(out,"assets");
// Fail rather than accidentally retaining an old entrypoint, worker or credential.
await mkdir(out,{recursive:true});
if ((await readdir(out)).length !== 0) throw Error("output must be empty");
await mkdir(assets);
const bundle = await readFile(bundleArg);
if (!bundle.length || bundle.length > 4*1024*1024 || !basename(bundleArg).endsWith(".js")) throw Error("invalid launcher bundle");

const wasm = join(assets,"remote-connect.wasm");
const goroot = execFileSync("go",["env","GOROOT"],{cwd:root,encoding:"utf8"}).trim();
execFileSync("go",["build","-trimpath","-ldflags=-s -w","-o",wasm,"./remoteconnect/cmd/remoteconnect-wasm"],
  {cwd:root,env:{...process.env,GOOS:"js",GOARCH:"wasm",CGO_ENABLED:"0"},stdio:"inherit"});
await cp(join(goroot,"misc/wasm/wasm_exec.js"),join(assets,"wasm_exec.js"));
await writeFile(join(assets,"launcher.js"),bundle);
for(const file of await readdir(join(here,"../client"))) {
  if (/^[a-z0-9-]+\.mjs$/.test(file)) await cp(join(here,"../client",file),join(assets,file));
}
const title = config.productName;
await writeFile(join(out,"index.html"),'<!doctype html>\n<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="referrer" content="no-referrer"><meta name="theme-color" content="'+config.themeColor+'"><title>'+title+'</title><link rel="manifest" href="/manifest.webmanifest"><link rel="icon" href="/assets/icon.svg" type="image/svg+xml"><link rel="stylesheet" href="/assets/launcher.css"></head><body><div id="root"></div><noscript>JavaScript is required for Remote Connect.</noscript><script type="module" src="/assets/bootstrap.mjs"></script></body></html>\n');
await cp(join(here,"bootstrap.mjs"),join(assets,"bootstrap.mjs"));
await writeFile(join(assets,"config.mjs"),"export default Object.freeze("+JSON.stringify(config)+");\n");
await writeFile(join(assets,"icon.svg"),'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" rx="96" fill="'+config.themeColor+'"/><g stroke="#fff" stroke-width="24" fill="none" stroke-linecap="round" stroke-linejoin="round"><rect x="92" y="122" width="240" height="168" rx="20"/><path d="M150 342h126M212 290v52"/><rect x="290" y="235" width="130" height="192" rx="18"/><path d="M338 394h34"/></g></svg>\n');
await writeFile(join(out,"manifest.webmanifest"),JSON.stringify({id:"/",name:title,short_name:title.slice(0,24),start_url:"/",scope:"/",display:"standalone",theme_color:config.themeColor,background_color:"#ffffff",icons:[{src:"/assets/icon.svg",sizes:"any",type:"image/svg+xml",purpose:"any"}]},null,2)+"\n");
await cp(join(here,"launcher.css"),join(assets,"launcher.css"));
// No service worker: never cache discovery responses, keys, sessions, offers
// or product data. Installation support is browser-dependent and needs testing.
// Static headers are a deployment contract, not a guarantee of Worker behavior.
const csp = "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self'; connect-src 'self' wss://*.trycloudflare.com; manifest-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; object-src 'none'; worker-src 'none'";
await writeFile(join(out,"_headers"),"/*\n  Content-Security-Policy: "+csp+"\n  Referrer-Policy: no-referrer\n  X-Content-Type-Options: nosniff\n  X-Frame-Options: DENY\n  Permissions-Policy: camera=(), microphone=(), geolocation=()\n  Cache-Control: no-store\n\n/assets/remote-connect.wasm\n  Content-Type: application/wasm\n");
const files = ["index.html","manifest.webmanifest","_headers",...(await readdir(assets)).sort().map(x=>"assets/"+x)];
const inventory = {};
for(const file of files) {
  const body = await readFile(join(out,file));
  inventory[file] = {bytes:body.length,sha256:createHash("sha256").update(body).digest("hex")};
}
await writeFile(join(out,"build-inventory.json"),JSON.stringify({version:1,origin:config.origin,files:inventory},null,2)+"\n");
console.log("Launcher assets built:",Object.keys(inventory).length,"WASM bytes:",(await stat(wasm)).size);

// Package immutable launcher assets for an explicitly configured deployment.
// No cloud calls, credentials, test fixtures or consumer repository changes.
import {mkdir, cp, writeFile, readFile, readdir, stat} from "node:fs/promises";
import {resolve, dirname, join, basename} from "node:path";
import {fileURLToPath} from "node:url";
import {createHash} from "node:crypto";
import {execFileSync} from "node:child_process";
import {existsSync} from "node:fs";
import {launcherIcon} from "./icon.mjs";
import {launcherHeaders} from "../src/index.mjs";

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
execFileSync("go",["build","-buildvcs=false","-trimpath","-ldflags=-s -w","-o",wasm,"./remoteconnect/cmd/remoteconnect-wasm"],
  {cwd:root,env:{...process.env,GOOS:"js",GOARCH:"wasm",CGO_ENABLED:"0"},stdio:"inherit"});
// Go 1.24 moved the runtime glue from misc/wasm to lib/wasm.
const glue = ["lib/wasm/wasm_exec.js","misc/wasm/wasm_exec.js"].map(path=>join(goroot,path)).find(existsSync);
if (!glue) throw Error("Go WebAssembly runtime not found");
await cp(glue,join(assets,"wasm_exec.js"));
await writeFile(join(assets,"launcher.js"),bundle);
for(const file of await readdir(join(here,"../client"))) {
  if (/^[a-z0-9-]+\.mjs$/.test(file)) await cp(join(here,"../client",file),join(assets,file));
}
const title = config.productName;
await writeFile(join(out,"index.html"),'<!doctype html>\n<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover"><meta name="referrer" content="no-referrer"><meta name="theme-color" content="'+config.themeColor+'"><title>'+title+'</title><link rel="manifest" href="/manifest.webmanifest"><link rel="icon" href="/assets/icon.svg" type="image/svg+xml"><link rel="apple-touch-icon" href="/assets/icon-180.png"><meta name="apple-mobile-web-app-title" content="'+title+'"><link rel="stylesheet" href="/assets/launcher.css"></head><body><div id="root"></div><noscript>JavaScript is required for Remote Connect.</noscript><script type="module" src="/assets/bootstrap.mjs"></script></body></html>\n');
await cp(join(here,"bootstrap.mjs"),join(assets,"bootstrap.mjs"));
await writeFile(join(assets,"config.mjs"),"export default Object.freeze("+JSON.stringify(config)+");\n");
await writeFile(join(assets,"icon.svg"),'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512" fill="none"><defs><linearGradient id="bg" x1="64" y1="32" x2="448" y2="480" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#142240"/><stop offset="100%" stop-color="'+config.themeColor+'"/></linearGradient><linearGradient id="deck" x1="146" y1="164" x2="394" y2="306" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#4f8ef7"/><stop offset="100%" stop-color="#2563eb"/></linearGradient><linearGradient id="term" x1="148" y1="214" x2="420" y2="378" gradientUnits="userSpaceOnUse"><stop offset="0%" stop-color="#142036"/><stop offset="100%" stop-color="#0a1120"/></linearGradient></defs><rect width="512" height="512" rx="112" fill="url(#bg)"/><rect x="1.5" y="1.5" width="509" height="509" rx="110.5" stroke="#93c5fd" stroke-opacity="0.28" stroke-width="3"/><path d="M104 196V228C104 240 114 248 126 248H154M104 268H154M104 268V316C104 328 114 336 126 336H154" stroke="#3b82f6" stroke-width="9" stroke-linecap="round" stroke-linejoin="round"/><circle cx="104" cy="182" r="20" fill="#93c5fd"/><circle cx="104" cy="268" r="20" fill="#3b82f6"/><circle cx="104" cy="336" r="18" fill="#1e3a8a" stroke="#3b82f6" stroke-width="4"/><rect x="188" y="130" width="180" height="44" rx="14" fill="#60a5fa"/><rect x="148" y="166" width="246" height="148" rx="20" fill="url(#deck)"/><rect x="150" y="214" width="272" height="162" rx="24" fill="url(#term)" stroke="#38bdf8" stroke-opacity="0.3" stroke-width="2.5"/><path d="M198 260L238 296L198 332" stroke="#f8fafc" stroke-width="18" stroke-linecap="round" stroke-linejoin="round"/><line x1="262" y1="332" x2="320" y2="332" stroke="#38bdf8" stroke-width="18" stroke-linecap="round"/></svg>\n');
await writeFile(join(out,"manifest.webmanifest"),JSON.stringify({id:"/",name:title,short_name:title.slice(0,24),start_url:"/",scope:"/",display:"standalone",theme_color:config.themeColor,background_color:config.themeColor,icons:[{src:"/assets/icon-192.png",sizes:"192x192",type:"image/png",purpose:"any"},{src:"/assets/icon-512.png",sizes:"512x512",type:"image/png",purpose:"any"},{src:"/assets/icon-maskable-512.png",sizes:"512x512",type:"image/png",purpose:"maskable"},{src:"/assets/icon.svg",sizes:"any",type:"image/svg+xml",purpose:"any"}]},null,2)+"\n");
for (const [name,size,maskable] of [["icon-180",180,true],["icon-192",192,false],["icon-512",512,false],["icon-maskable-512",512,true]]) {
  await writeFile(join(assets,name+".png"),launcherIcon(size,config.themeColor,maskable));
}
await cp(join(here,"launcher.css"),join(assets,"launcher.css"));
// The only service worker shows notifications. It has no fetch handler, so
// discovery responses, keys, sessions, offers and product data are never
// cached. It sits at the root because its registrations use /m/<machine>/.
await cp(join(here,"notifications.js"),join(out,"notifications.js"));
// Installation support is browser-dependent and needs testing.
// The Worker enforces the same headers; the file documents the contract for
// other static hosts.
await writeFile(join(out,"_headers"),"/*\n"+Object.entries(launcherHeaders).map(([name,value])=>"  "+name+": "+value+"\n").join("")+"\n/assets/remote-connect.wasm\n  Content-Type: application/wasm\n");
const files = ["index.html","manifest.webmanifest","notifications.js","_headers",...(await readdir(assets)).sort().map(x=>"assets/"+x)];
const inventory = {};
for(const file of files) {
  const body = await readFile(join(out,file));
  inventory[file] = {bytes:body.length,sha256:createHash("sha256").update(body).digest("hex")};
}
await writeFile(join(out,"build-inventory.json"),JSON.stringify({version:1,origin:config.origin,files:inventory},null,2)+"\n");
console.log("Launcher assets built:",Object.keys(inventory).length,"WASM bytes:",(await stat(wasm)).size);

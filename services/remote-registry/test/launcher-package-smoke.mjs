import assert from "node:assert/strict";
import {readFile,readdir} from "node:fs/promises";
import {join} from "node:path";
import {createHash} from "node:crypto";
const root=process.argv[2];
assert.ok(root);
const inventory=JSON.parse(await readFile(join(root,"build-inventory.json"),"utf8"));
assert.equal(inventory.origin,"https://remoteconnect.test");
for(const [file,meta] of Object.entries(inventory.files)){
  const body=await readFile(join(root,file));
  assert.equal(meta.bytes,body.length);
  assert.equal(meta.sha256,createHash("sha256").update(body).digest("hex"));
}
for(const file of ["assets/launcher.js","assets/bootstrap.mjs","assets/mobile-launcher.mjs","assets/remote-connect.wasm","assets/wasm_exec.js","manifest.webmanifest","index.html","_headers"]){
  assert.ok(inventory.files[file],file+" missing");
}
const html=await readFile(join(root,"index.html"),"utf8");
assert.match(html,/\/assets\/bootstrap.mjs/);
assert.doesNotMatch(html,/src="https?:/);
const header=await readFile(join(root,"_headers"),"utf8");
assert.match(header,/frame-ancestors 'none'/);
assert.match(header,/Cache-Control: no-store/);
assert.match(header,/application\/wasm/);
const manifest=JSON.parse(await readFile(join(root,"manifest.webmanifest"),"utf8"));
assert.equal(manifest.start_url,"/");
assert.equal(manifest.display,"standalone");
const wasm=await readFile(join(root,"assets/remote-connect.wasm"));
assert.deepEqual([...wasm.subarray(0,4)],[0,97,115,109]);
assert.ok((await readdir(join(root,"assets"))).every(name=>!name.includes("test")&&!name.includes("fixture")));
console.log("Integrated launcher fixture inventory, headers and WASM verified");

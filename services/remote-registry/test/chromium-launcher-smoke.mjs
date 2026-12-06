// Isolated real Chromium conformance test. No production origins, credentials
// or tunnel traffic. The fixture only models an authorized offline registry.
import assert from "node:assert/strict";
import {createServer} from "node:https";
import {createHash, X509Certificate} from "node:crypto";
import {execFileSync, spawn} from "node:child_process";
import {lstat, mkdtemp, readFile, readdir, rm} from "node:fs/promises";
import {tmpdir} from "node:os";
import {dirname, extname, join} from "node:path";
import {fileURLToPath} from "node:url";
import {setTimeout as sleep} from "node:timers/promises";

const chrome=process.env.CHROME_BIN??"google-chrome";
const origin="https://remoteconnect.test";
const here=dirname(fileURLToPath(import.meta.url));
const root=join(here,"..",".chromium-launcher-fixture");
let server, processChrome, ws;
const requests={wasm:0,presence:0};
const mime={".js":"text/javascript",".mjs":"text/javascript",".html":"text/html; charset=utf-8",
  ".css":"text/css",".svg":"image/svg+xml",".wasm":"application/wasm",".webmanifest":"application/manifest+json"};
const csp="default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self'; connect-src 'self' wss://*.trycloudflare.com; manifest-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; object-src 'none'; worker-src 'none'";

// Read a bounded, fixed local build before the server accepts any requests.
// Filesystem paths are constructed here from verified fixture entries, never
// from URLs, and no generated response may follow a symbolic link.
async function loadFixtureResponses(){
  const assets=join(root,"assets");
  for(const dir of [root,assets])assert.ok((await lstat(dir)).isDirectory(),"invalid fixture directory");
  const readRegular=async (file,max)=>{
    const info=await lstat(file);
    assert.ok(info.isFile()&&info.size<=max,"invalid fixture file");
    return readFile(file);
  };
  const inventory=JSON.parse(await readRegular(join(root,"build-inventory.json"),65536));
  assert.equal(inventory.version,1);
  assert.equal(inventory.origin,origin);
  const responses=new Map();
  let remainingBytes=32*1024*1024;
  const add=async (route,dir,name,key,aliases=[])=>{
    const type=mime[extname(name)];
    const entry=inventory.files[key];
    assert.ok(type&&entry,"fixture inventory entry missing");
    const body=await readRegular(join(dir,name),Math.min(remainingBytes,16*1024*1024));
    remainingBytes-=body.length;
    assert.equal(body.length,entry.bytes,"fixture size mismatch");
    assert.equal(createHash("sha256").update(body).digest("hex"),entry.sha256,"fixture digest mismatch");
    const response={body,type,policy:csp};
    for(const url of [route,...aliases])responses.set(url,response);
  };
  await add("/",root,"index.html","index.html");
  await add("/manifest.webmanifest",root,"manifest.webmanifest","manifest.webmanifest");
  const entries=await readdir(assets,{withFileTypes:true});
  assert.ok(entries.length<=64,"too many fixture assets");
  const allowedExtensions=new Set([".js",".mjs",".css",".svg",".wasm"]);
  for(const entry of entries){
    const name=entry.name;
    const ext=extname(name);
    const segments=name.slice(0,name.length-ext.length).split(".");
    const validStem=segments.every(part=>part.length>0&&!/[^a-z0-9_-]/.test(part));
    assert.ok(entry.isFile()&&allowedExtensions.has(ext)&&validStem,"invalid fixture asset");
    await add("/assets/"+name,assets,name,"assets/"+name,/^[a-z0-9-]+\.mjs$/.test(name)?["/client/"+name]:[]);
  }
  assert.equal(Object.keys(inventory.files).length,entries.length+3,"unexpected fixture inventory");
  for(const path of ["/assets/launcher.js","/assets/remote-connect.wasm","/assets/wasm_exec.js","/assets/bootstrap.mjs"]){
    assert.ok(responses.has(path),"required fixture asset missing");
  }
  responses.set("/test/browser/identity-store.html",{
    body:await readRegular(join(here,"browser","identity-store.html"),65536),
    type:mime[".html"],policy:"default-src 'none'; script-src 'self' 'unsafe-inline'; base-uri 'none'",
  });
  responses.set("/test/browser/runtime-smoke.mjs",{
    body:`import "/assets/wasm_exec.js"; import {loadRemoteWasm} from "/assets/wasm-loader.mjs"; try { const api=await loadRemoteWasm({origin:location.origin}); document.documentElement.dataset.runtimeSmoke=typeof api.start; } catch(error) { document.documentElement.dataset.runtimeSmoke="FAIL: "+error.message; }`,
    type:mime[".mjs"],policy:csp,
  });
  return responses;
}
const responses=await loadFixtureResponses();
const temp=await mkdtemp(join(tmpdir(),"iapro-browser-"));

async function until(fn, label, ms=30000){
  const deadline=Date.now()+ms;
  while(Date.now()<deadline){
    const value=await fn();
    if(value)return value;
    await sleep(100);
  }
  throw Error(label);
}

try {
  execFileSync("openssl",["req","-x509","-newkey","rsa:2048","-nodes","-keyout",join(temp,"key.pem"),
    "-out",join(temp,"cert.pem"),"-days","1","-subj","/CN=remoteconnect.test","-addext","subjectAltName=DNS:remoteconnect.test"],{stdio:"ignore"});
  const cert=await readFile(join(temp,"cert.pem"));
  const spki=createHash("sha256").update(new X509Certificate(cert).publicKey.export({type:"spki",format:"der"})).digest("base64");
  server=createServer({key:await readFile(join(temp,"key.pem")),cert},(req,res)=>{
    try{
      const path=req.url;
      if(req.method!=="GET" || !path || path.includes("?")){res.writeHead(404).end();return;}
      res.setHeader("Cache-Control","no-store");
      res.setHeader("Referrer-Policy","no-referrer");
      res.setHeader("X-Content-Type-Options","nosniff");
      if(/^\/v1\/presence\/[A-Za-z0-9_-]{43}$/.test(path)){
        requests.presence++;
        // Synthetic fixture only; never output the credential.
        res.writeHead(/^Bearer [A-Za-z0-9_-]{43}$/.test(req.headers.authorization??"")?204:401).end();
        return;
      }
      const fixture=responses.get(path);
      if(!fixture){res.writeHead(404).end();return;}
      if(path==="/assets/remote-connect.wasm")requests.wasm++;
      res.setHeader("Content-Security-Policy",fixture.policy);
      res.setHeader("Content-Type",fixture.type);
      res.end(fixture.body);
    }catch{if(!res.headersSent)res.writeHead(404);res.end();}
  });
  await new Promise((ok,fail)=>{server.once("error",fail);server.listen(0,"127.0.0.1",ok);});
  const port=server.address().port;
  processChrome=spawn(chrome,["--headless=new","--no-sandbox","--disable-dev-shm-usage","--disable-background-networking",
    "--disable-sync","--no-first-run","--no-proxy-server","--remote-debugging-port=0",
    "--user-data-dir="+join(temp,"profile"),"--host-resolver-rules=MAP remoteconnect.test 127.0.0.1:"+port+",MAP * ~NOTFOUND,EXCLUDE localhost",
    "--ignore-certificate-errors-spki-list="+spki,"about:blank"],{stdio:"ignore"});
  let spawnError;
  processChrome.once("error",err=>{spawnError=err;});
  const debugPort=await until(async()=>{
    if(spawnError||processChrome.exitCode!==null)throw Error("Chromium could not start");
    try{return Number((await readFile(join(temp,"profile/DevToolsActivePort"),"utf8")).split("\n")[0]);}catch{return 0;}
  },"Chromium debug endpoint unavailable");
  const targets=await (await fetch("http://127.0.0.1:"+debugPort+"/json/list")).json();
  const target=targets.find(t=>t.type==="page");
  assert.ok(target?.webSocketDebuggerUrl,"missing browser page");
  ws=new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((ok,fail)=>{ws.addEventListener("open",ok,{once:true});ws.addEventListener("error",fail,{once:true});});
  let next=0;
  const pending=new Map();
  ws.addEventListener("message",event=>{
    const msg=JSON.parse(event.data);
    const p=pending.get(msg.id);
    if(!p)return;
    pending.delete(msg.id);
    clearTimeout(p.timer);
    if(msg.error)p.fail(Error("CDP operation failed"));
    else p.ok(msg.result);
  });
  function cdp(method,params={}){
    return new Promise((ok,fail)=>{
      const id=++next;
      const timer=setTimeout(()=>{pending.delete(id);fail(Error("CDP timeout: "+method));},20000);
      pending.set(id,{ok,fail,timer});
      ws.send(JSON.stringify({id,method,params}));
    });
  }
  async function evaluate(expression){
    const r=await cdp("Runtime.evaluate",{expression,returnByValue:true,awaitPromise:true});
    if(r.exceptionDetails)throw Error("browser evaluation failed: "+(r.exceptionDetails.exception?.description??r.exceptionDetails.text));
    return r.result.value;
  }
  async function waitEval(expression,label){
    return until(async()=>{try{return await evaluate(expression);}catch{return false;}},label);
  }
  async function navigate(path){
    const r=await cdp("Page.navigate",{url:origin+path});
    assert.ok(!r.errorText,"navigation failed");
  }
  await cdp("Page.enable");
  await navigate("/test/browser/identity-store.html");
  await waitEval("location.origin === "+JSON.stringify(origin)+" && isSecureContext && document.readyState === 'complete' && !!document.querySelector('#run')","isolated HTTPS origin not ready");
  await evaluate("document.querySelector('#run').click()");
  const status=await waitEval("document.querySelector('#result')?.textContent.match(/^(PASS|FAIL):/) && document.querySelector('#result').textContent","IndexedDB harness did not finish");
  assert.match(status,/^PASS:/,"native IndexedDB harness failed");
  console.log("Chromium: native IndexedDB, nonextractable keys, credential and sequence persistence passed");

  await navigate("/#rc1=malformed");
  await waitEval("location.pathname === '/' && document.querySelector('h1')?.textContent === 'SDK Fixture Connect'","launcher not mounted");
  assert.equal(await evaluate("location.hash"),"");
  assert.equal(await evaluate(`fetch("/assets/nonexistent-fixture.js").then(r=>r.status)`),404);
  assert.equal(requests.wasm,0,"WASM loaded before user intent");
  assert.equal(requests.presence,0,"discovery before user intent");
  await waitEval("document.body.innerText.includes('Remote Connect unavailable.')","malformed fragment was not rejected");
  await cdp("Page.reload");
  await waitEval("document.body.innerText.includes('Choose an authorized machine to connect.') && [...document.querySelectorAll('button')].some(b=>b.textContent==='Select')","persisted machine not visible");
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Select').click()");
  await waitEval("[...document.querySelectorAll('button')].some(b=>b.textContent==='Connect'&&!b.disabled)","machine not selected");
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Connect').click()");
  await waitEval("document.body.innerText.includes('The authorized machine is offline.')","offline discovery not rendered");
  assert.equal(requests.wasm,0,"offline discovery must not fetch WASM");
  assert.equal(requests.presence,1,"expected one explicit discovery");
  // Explicit fixture-only runtime smoke under the actual launcher CSP.
  assert.equal(await evaluate(`fetch("/assets/wasm_exec.js",{cache:"no-store"}).then(r=>r.status)`),200,"Go runtime asset must be served");
  await evaluate(`(()=>{const script=document.createElement("script");script.type="module";script.src="/test/browser/runtime-smoke.mjs";script.onerror=()=>{document.documentElement.dataset.runtimeSmoke="FAIL: module load";};document.head.append(script);return true;})()`);
  const runtimeStatus=await waitEval("document.documentElement.dataset.runtimeSmoke","browser runtime did not initialize");
  assert.equal(runtimeStatus,"function");
  assert.equal(requests.wasm,1,"expected one explicit runtime smoke fetch");
  assert.equal(await evaluate("navigator.serviceWorker?.controller === null"),true);
  console.log("Chromium: packaged React UI, fragment clearing, offline discovery without WASM, and explicit browser WASM smoke passed");
}finally{
  ws?.close();
  if(processChrome && processChrome.exitCode===null){
    processChrome.kill("SIGTERM");
    await Promise.race([new Promise(ok=>processChrome.once("exit",ok)),sleep(3000)]);
    if(processChrome.exitCode===null)processChrome.kill("SIGKILL");
  }
  if(server){server.closeAllConnections();await new Promise(ok=>server.close(ok));}
  await rm(temp,{recursive:true,force:true,maxRetries:3,retryDelay:100});
}

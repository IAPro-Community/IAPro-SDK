// Isolated real Chromium conformance test. No production origins, credentials
// or tunnel traffic. The fixture only models an authorized offline registry.
import assert from "node:assert/strict";
import {createServer} from "node:https";
import {createHash, X509Certificate} from "node:crypto";
import {execFileSync, spawn} from "node:child_process";
import {mkdtemp, readFile, rm} from "node:fs/promises";
import {tmpdir} from "node:os";
import {join, resolve, dirname} from "node:path";
import {fileURLToPath} from "node:url";
import {setTimeout as sleep} from "node:timers/promises";

const root=resolve(process.argv[2]??"");
const chrome=process.env.CHROME_BIN??"google-chrome";
const origin="https://remoteconnect.test";
const temp=await mkdtemp(join(tmpdir(),"iapro-browser-"));
const here=dirname(fileURLToPath(import.meta.url));
let server, processChrome, ws;
const requests={wasm:0,presence:0};
const mime={".js":"text/javascript",".mjs":"text/javascript",".html":"text/html; charset=utf-8",
  ".css":"text/css",".svg":"image/svg+xml",".wasm":"application/wasm",".webmanifest":"application/manifest+json"};
const csp="default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self'; connect-src 'self' wss://*.trycloudflare.com; manifest-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'; object-src 'none'; worker-src 'none'";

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
  server=createServer({key:await readFile(join(temp,"key.pem")),cert},async(req,res)=>{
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
      let file, fixture=false;
      if(path==="/test/browser/runtime-smoke.mjs"){
        res.setHeader("Content-Type","text/javascript");
        res.end(`import "/assets/wasm_exec.js"; import {loadRemoteWasm} from "/assets/wasm-loader.mjs"; try { const api=await loadRemoteWasm({origin:location.origin}); document.documentElement.dataset.runtimeSmoke=typeof api.start; } catch(error) { document.documentElement.dataset.runtimeSmoke="FAIL: "+error.message; }`);
        return;
      }
      if(path==="/test/browser/identity-store.html"){
        file=join(here,"browser/identity-store.html");fixture=true;
      }else if(/^\/client\/[a-z0-9-]+\.mjs$/.test(path)){
        file=join(root,"assets",path.split("/").pop());
      }else if(path==="/")file=join(root,"index.html");
      else if(path==="/manifest.webmanifest")file=join(root,"manifest.webmanifest");
      else if(path==="/assets/wasm_exec.js" || /^\/assets\/[a-z0-9.-]+$/.test(path))file=join(root,"assets",path.split("/").pop());
      else {res.writeHead(404).end();return;}
      if(path==="/assets/remote-connect.wasm")requests.wasm++;
      const ext=file.slice(file.lastIndexOf("."));
      if(!mime[ext]){res.writeHead(404).end();return;}
      // Only the existing test-only HTML harness needs inline script.
      res.setHeader("Content-Security-Policy",fixture?"default-src 'none'; script-src 'self' 'unsafe-inline'; base-uri 'none'":csp);
      res.setHeader("Content-Type",mime[ext]);
      res.end(await readFile(file));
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

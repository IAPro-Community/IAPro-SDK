// Isolated real Chromium conformance and native host interoperability.
// No production origins, credentials or Cloudflare traffic. The fixture
// registry emulates scoped discovery; WebSocket, WASM and inner TLS are real.
import assert from "node:assert/strict";
import {createServer} from "node:https";
import {createHash, X509Certificate} from "node:crypto";
import {execFileSync, spawn} from "node:child_process";
import {lstat, mkdtemp, readFile, readdir, rm} from "node:fs/promises";
import {tmpdir} from "node:os";
import {dirname, extname, join} from "node:path";
import {fileURLToPath} from "node:url";
import {setTimeout as sleep} from "node:timers/promises";
import {createInterface} from "node:readline";
import {launcherHeaders} from "../src/index.mjs";

const chrome=process.env.CHROME_BIN??"google-chrome";
const origin="https://remoteconnect.test";
const here=dirname(fileURLToPath(import.meta.url));
const root=join(here,"..",".chromium-launcher-fixture");
let server, processChrome, nativeHost, ws;
let nativeReady, nativeEndpoint, nativeReaderHash;
const nativeEvents=[];
const requests={wasm:0,presence:0};
const mime={".js":"text/javascript",".mjs":"text/javascript",".html":"text/html; charset=utf-8",
  ".css":"text/css",".png":"image/png",".svg":"image/svg+xml",".wasm":"application/wasm",".webmanifest":"application/manifest+json"};
const csp=launcherHeaders["Content-Security-Policy"];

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
  await add("/notifications.js",root,"notifications.js","notifications.js");
  const entries=await readdir(assets,{withFileTypes:true});
  assert.ok(entries.length<=64,"too many fixture assets");
  const allowedExtensions=new Set([".js",".mjs",".css",".svg",".png",".wasm"]);
  for(const entry of entries){
    const name=entry.name;
    const ext=extname(name);
    const segments=name.slice(0,name.length-ext.length).split(".");
    const validStem=segments.every(part=>part.length>0&&!/[^a-z0-9_-]/.test(part));
    assert.ok(entry.isFile()&&allowedExtensions.has(ext)&&validStem,"invalid fixture asset");
    await add("/assets/"+name,assets,name,"assets/"+name,/^[a-z0-9-]+\.mjs$/.test(name)?["/client/"+name]:[]);
  }
  assert.equal(Object.keys(inventory.files).length,entries.length+4,"unexpected fixture inventory");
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
    "-out",join(temp,"cert.pem"),"-days","1","-subj","/CN=remoteconnect.test","-addext","subjectAltName=DNS:remoteconnect.test,DNS:fixture.trycloudflare.com,DNS:rotated.trycloudflare.com"],{stdio:"ignore"});
  const cert=await readFile(join(temp,"cert.pem"));
  const spki=createHash("sha256").update(new X509Certificate(cert).publicKey.export({type:"spki",format:"der"})).digest("base64");
  const binary=join(temp,"native-host");
  execFileSync("go",["build","-tags","remoteconnect_native_host","-buildvcs=false","-o",binary,"./services/remote-registry/test/native-host"],
    {cwd:join(here,"../../.."),stdio:"inherit"});
  nativeHost=spawn(binary,[join(temp,"cert.pem"),join(temp,"key.pem")],{stdio:["pipe","pipe","inherit"]});
  const events=createInterface({input:nativeHost.stdout,crlfDelay:Infinity});
  let nativeError;
  nativeHost.once("error",()=>{nativeError=true;});
  events.on("line",line=>{
    try {nativeEvents.push(JSON.parse(line));} catch {nativeError=true;}
  });
  async function nativeEvent(type){
    return until(()=>{
      if(nativeError || nativeHost.exitCode!==null || nativeEvents.some(e=>e.type==="failure"))
        throw Error("native host fixture failed");
      const index=nativeEvents.findIndex(e=>e.type===type);
      if(index<0)return false;
      return nativeEvents.splice(index,1)[0];
    },"native event unavailable: "+type);
  }
  function command(value){nativeHost.stdin.write(value+"\n");}
  nativeReady=await nativeEvent("ready");
  nativeEndpoint=nativeReady.endpoint;
  server=createServer({key:await readFile(join(temp,"key.pem")),cert},(req,res)=>{
    try{
      const path=req.url;
      if(req.method!=="GET" || !path || path.includes("?")){res.writeHead(404).end();return;}
      res.setHeader("Cache-Control","no-store");
      res.setHeader("Referrer-Policy","no-referrer");
      res.setHeader("X-Content-Type-Options","nosniff");
      if(/^\/v1\/presence\/[A-Za-z0-9_-]{43}$/.test(path)){
        requests.presence++;
        // Preserve the old offline smoke; scope the live fixture by digest.
        if(path==="/v1/presence/"+nativeEndpoint.host_id){
          const auth=req.headers.authorization??"";
          const hash=/^Bearer [A-Za-z0-9_-]{43}$/.test(auth)
            ?createHash("sha256").update(Buffer.from(auth.slice(7),"base64url")).digest("base64url"):null;
          if(!nativeReaderHash||hash!==nativeReaderHash){res.writeHead(404).end();return;}
          res.writeHead(200,{"Content-Type":"application/json"}).end(JSON.stringify(nativeEndpoint));
          return;
        }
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
    "--disable-sync","--lang=en-US","--accept-lang=en-US","--no-first-run","--no-proxy-server","--remote-debugging-port=0",
    "--user-data-dir="+join(temp,"profile"),"--host-resolver-rules=MAP remoteconnect.test 127.0.0.1:"+port+",MAP fixture.trycloudflare.com 127.0.0.1:"+nativeReady.port+
      ",MAP rotated.trycloudflare.com 127.0.0.1:"+nativeReady.port+",MAP * ~NOTFOUND,EXCLUDE localhost",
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
  await waitEval("document.body.innerText.includes('not a valid pairing code')","malformed fragment was not rejected");
  await cdp("Page.reload");
  await waitEval("!!document.querySelector('.iapro-remote-machine') && [...document.querySelectorAll('button')].some(b=>b.textContent==='Open'&&!b.disabled)","persisted machine not visible");
  await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent==='Open').click()");
  await waitEval("document.body.innerText.includes('The computer did not answer.')","offline discovery not rendered");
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

  // Real WebCrypto, IndexedDB, WSS, WASM and inner TLS. The synthetic owner
  // compares both independent channel codes before approving.
  const initializePeer=`async()=>{
    const {openRemoteIdentityStore}=await import("/assets/identity-store.mjs");
    const {createDiscoveryClient}=await import("/assets/discovery.mjs");
    const {createBrowserPeerClient}=await import("/assets/browser-peer.mjs");
    const {loadRemoteWasm}=await import("/assets/wasm-loader.mjs");
    await import("/assets/wasm_exec.js");
    const store=await openRemoteIdentityStore(location.origin);
    const peer=createBrowserPeerClient({origin:location.origin,store,
      discovery:createDiscoveryClient({expectedOrigin:location.origin,identityStore:store}),
      loadRuntime:()=>loadRemoteWasm({origin:location.origin})});
    globalThis.__nativeFixture={store,peer};
    return true;
  }`;
  assert.equal(await evaluate("("+initializePeer+")()"),true);
  await evaluate(`(async()=>{
    const {parsePairingFragment}=await import("/assets/pairing-offer.mjs");
    const offer=await parsePairingFragment(${JSON.stringify(nativeReady.fragment)},location.origin,Math.floor(Date.now()/1000));
    globalThis.__nativeFixture.peer.pair(offer,{confirmed:true,onCode:code=>{globalThis.__nativeFixture.code=code;}})
      .then(result=>{globalThis.__nativeFixture.pairStatus=result.status;});
    return true;
  })()`);
  const localApproval=await nativeEvent("approval");
  const clientCode=await waitEval("globalThis.__nativeFixture?.code","browser comparison code unavailable");
  assert.equal(clientCode,localApproval.code,"inner TLS comparison mismatch");
  command("approve "+clientCode);
  const enrolled=await nativeEvent("enrolled");
  nativeReaderHash=enrolled.reader_hash;
  assert.equal(await waitEval("globalThis.__nativeFixture?.pairStatus","pairing did not settle"),"LOCAL_APPROVED");
  const deviceKey=await evaluate(`globalThis.__nativeFixture.store.load(${JSON.stringify(nativeReady.host_key)}).then(r=>r.device_public_key)`);
  await evaluate("globalThis.__nativeFixture.peer.close();globalThis.__nativeFixture.store.close();true");

  command("rotate");
  nativeEndpoint=(await nativeEvent("rotated")).endpoint;
  await cdp("Page.reload");
  await waitEval("document.readyState==='complete' && !!document.querySelector('h1')","launcher reload unavailable");
  assert.equal(await evaluate("("+initializePeer+")()"),true);
  const result=await evaluate(`(async()=>{
    const {store,peer}=globalThis.__nativeFixture;
    const pin=${JSON.stringify(nativeReady.host_key)};
    const row=await store.load(pin);
    if(!row||row.device_public_key!==${JSON.stringify(deviceKey)})return {status:"IDENTITY_MISMATCH"};
    const admitted=await peer.resume(pin);
    if(admitted.status!=="ADMITTED")return admitted;
    const allowed=await peer.request("fixture.read");
    const denied=await peer.request("fixture.write");
    const accepted=await store.load(pin);
    return {status:admitted.status,sequence:accepted.sequence,allowed,denied};
  })()`);
  assert.deepEqual(result,{status:"ADMITTED",sequence:2,allowed:{status:"ok",payload:{value:"native-host"}},
    denied:{status:"denied",payload:null}});
  assert.ok(!nativeEvents.some(e=>e.type==="unexpected-write"),"unauthorized native effect executed");

  // Stale discovery cannot override immediate host revocation.
  command("revoke");
  await nativeEvent("revoked");
  await waitEval("!globalThis.__nativeFixture.peer.active()","revocation did not close browser channel");
  assert.equal(await evaluate(`globalThis.__nativeFixture.peer.resume(${JSON.stringify(nativeReady.host_key)}).then(r=>r.status)`),"SECURITY_ERROR");
  await evaluate("globalThis.__nativeFixture.peer.close();globalThis.__nativeFixture.store.close();true");
  console.log("Chromium: real WSS/WASM/TLS pairing, persisted identity, endpoint rotation, authorized operation, scope denial and host revocation passed");

  // The same journey through the packaged phone interface: forget the revoked
  // machine, paste a new link, compare the code and land on the host page.
  const click=label=>evaluate(`[...document.querySelectorAll('button')].find(b=>b.textContent===${JSON.stringify(label)}&&!b.disabled).click()`);
  const shows=text=>`document.body.innerText.includes(${JSON.stringify(text)})`;
  await cdp("Page.reload");
  await waitEval("document.readyState==='complete' && "+shows("Add another computer"),"launcher reload unavailable");
  const nativeRow=`[...document.querySelectorAll('.iapro-remote-machine')].find(li=>li.textContent.includes(${JSON.stringify(nativeEndpoint.host_id.slice(0,12))}))`;
  nativeReaderHash=undefined;
  // One tap on the machine opens it.
  await evaluate(nativeRow+".querySelector('button').click()");
  await waitEval(shows("not authorized on the computer"),"revoked device not explained");
  await click("Forget");
  await click("Yes, forget");
  await waitEval("!"+nativeRow,"machine was not forgotten");
  command("offer");
  const {link}=await nativeEvent("offer");
  await evaluate(`(()=>{const input=document.querySelector('input[type=url]');
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype,"value").set.call(input,${JSON.stringify(link)});
    input.dispatchEvent(new Event("input",{bubbles:true}));return true;})()`);
  await waitEval("[...document.querySelectorAll('button')].some(b=>b.textContent==='Use link'&&!b.disabled)","link not accepted by the form");
  await click("Use link");
  await waitEval("[...document.querySelectorAll('button')].some(b=>b.textContent==='Confirm and pair')","offer not shown");
  await click("Confirm and pair");
  const second=await nativeEvent("approval");
  await waitEval(shows(second.code),"comparison code not shown");
  command("approve "+second.code);
  const again=await nativeEvent("enrolled");
  // The registry learns about the device a moment later than the host.
  await waitEval(shows("Waiting for the connection to be ready"),"pending discovery not explained");
  nativeReaderHash=again.reader_hash;
  await waitEval("document.title==='host interface'","host interface did not open");
  assert.equal(await evaluate("location.origin+location.hash"),nativeEndpoint.url+"#session=fixture");
  await navigate("/");
  await waitEval(shows("Fixture computer"),"machine name not remembered");
  console.log("Chromium: phone interface recovered from revocation, paired by link and opened the host interface");

  // A push reaches the machine's own worker under the enforced policy, and
  // tapping it leads to the route on the current address of that machine.
  const machine=nativeEndpoint.host_id;
  await cdp("Browser.grantPermissions",{origin,permissions:["notifications"]});
  let registrationId;
  ws.addEventListener("message",({data})=>{
    const {method,params}=JSON.parse(data);
    if(method==="ServiceWorker.workerRegistrationUpdated")registrationId=params.registrations.find(r=>r.scopeURL===origin+"/m/"+machine+"/")?.registrationId??registrationId;
  });
  await cdp("ServiceWorker.enable");
  await evaluate(`navigator.serviceWorker.register("/notifications.js",{scope:"/m/${machine}/"}).then(r=>{globalThis.__worker=r;return true;})`);
  await waitEval("globalThis.__worker.active?.state==='activated'","notification worker not activated");
  for(let i=0;i<50&&!registrationId;i++)await sleep(100);
  assert.ok(registrationId,"notification worker not reported");
  await cdp("ServiceWorker.deliverPushMessage",{origin,registrationId,
    data:JSON.stringify({title:"Agent",body:"Project",url:"/p/a/terminals/b",tag:"t",group:"g"})});
  await waitEval("globalThis.__worker.getNotifications().then(l=>l.length===1&&l[0].title==='Agent'&&l[0].data.route==='/p/a/terminals/b')","push was not shown");
  assert.equal(await evaluate("navigator.serviceWorker.controller === null"),true,"the launcher must stay outside the worker");
  await navigate("/#open="+machine+"&route="+encodeURIComponent("/p/a/terminals/b"));
  await waitEval("document.title==='host interface'","notification did not open its machine");
  assert.equal(await evaluate("location.origin+location.hash"),nativeEndpoint.url+"#session=fixture/p/a/terminals/b");
  console.log("Chromium: push shown by the machine's worker and opened at its route");

  // A host that allows it is shown inside the launcher: the address stays, the
  // frame loads under the launcher's policy and its note is heard.
  await navigate("/");
  await navigate("/#open="+machine+"&route=%2Fframed");
  await waitEval("document.querySelector('.iapro-remote-view[data-ready=true] iframe')!==null","framed host interface did not report itself");
  assert.equal(await evaluate("location.origin"),origin);
  assert.equal(await evaluate("new URL(document.querySelector('.iapro-remote-view iframe').src).origin"),nativeEndpoint.url);
  await evaluate("document.querySelector('.iapro-remote-view-bar button').click()");
  await waitEval("!document.querySelector('.iapro-remote-view') && "+shows("Fixture computer"),"leaving the computer did not return home");
  console.log("Chromium: host interface shown inside the launcher and left again");
}finally{
  ws?.close();
  if(processChrome && processChrome.exitCode===null){
    processChrome.kill("SIGTERM");
    await Promise.race([new Promise(ok=>processChrome.once("exit",ok)),sleep(3000)]);
    if(processChrome.exitCode===null)processChrome.kill("SIGKILL");
  }
  if(nativeHost && nativeHost.exitCode===null){
    try{nativeHost.stdin.end("stop\n");}catch{/* fixture cleanup */}
    await Promise.race([new Promise(ok=>nativeHost.once("exit",ok)),sleep(3000)]);
    if(nativeHost.exitCode===null)nativeHost.kill("SIGKILL");
  }
  if(server){server.closeAllConnections();await new Promise(ok=>server.close(ok));}
  await rm(temp,{recursive:true,force:true,maxRetries:3,retryDelay:100});
}

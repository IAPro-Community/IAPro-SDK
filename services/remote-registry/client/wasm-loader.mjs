// Load only the version-matched Go runtime and WASM from the trusted launcher
// origin. wasm_exec.js must already be loaded from the same build. No CDN,
// cross-origin fallback, session credentials or dynamic code from the tunnel.
let loading;
export function loadRemoteWasm({ origin, GoRuntime = globalThis.Go, fetchAsset = globalThis.fetch } = {}) {
  if (origin !== globalThis.location?.origin || typeof origin !== "string" ||
      !origin.startsWith("https://") || new URL(origin).origin !== origin ||
      typeof GoRuntime !== "function" || typeof fetchAsset !== "function") return Promise.reject(Error("remote runtime unavailable"));
  if (loading) return loading;
  loading = (async () => {
    const url = origin + "/assets/remote-connect.wasm";
    const response = await fetchAsset(url, {mode:"same-origin", credentials:"omit", redirect:"error", cache:"no-store", referrerPolicy:"no-referrer"});
    if (!response.ok || response.redirected || response.url !== url ||
        response.headers.get("content-type")?.split(";")[0].trim() !== "application/wasm") throw Error("remote runtime unavailable");
    const go = new GoRuntime();
    const {instance} = await WebAssembly.instantiateStreaming(response, go.importObject);
    const running = go.run(instance);
    // An unexpectedly terminated Go runtime cannot be reused. Require reload
    // rather than replacing an active runtime and losing its channel ownership.
    running.catch(() => {});
    const runtime = globalThis.iaproRemoteConnectV1;
    if (!runtime || !["start","close","active","request"].every(name => typeof runtime[name] === "function")) throw Error("remote runtime unavailable");
    let alive = true;
    running.then(() => {alive = false;}, () => {alive = false;});
    return Object.freeze({
      start(input) { if (!alive) return Promise.reject(Error("remote runtime unavailable")); return runtime.start(input); },
      close(id) { if (alive) runtime.close(id); },
      active(id) { return alive && runtime.active(id); },
      request(id, name, payload) {
        if (!alive) return Promise.reject(Error("remote runtime unavailable"));
        return runtime.request(id, name, payload);
      },
    });
  })();
  return loading;
}

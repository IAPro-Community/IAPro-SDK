// No analytics, dynamic third-party resources or automatic pairing.
import config from "./config.mjs";
import {takePairingFragment} from "./pairing-offer.mjs";

try {
  // Synchronous removal before loading the application bundle or WASM.
  const fragment = takePairingFragment(config.origin);
  const {mount} = await import("./launcher.js");
  if (typeof mount !== "function") throw Error("invalid launcher");
  let runtimePromise;
  const loadRuntime = () => runtimePromise ??= (async () => {
    await import("./wasm_exec.js");
    const {loadRemoteWasm} = await import("./wasm-loader.mjs");
    return loadRemoteWasm({origin:config.origin});
  })();
  await mount({config, fragment, loadRuntime});
} catch {
  const root = document.getElementById("root");
  if (root) root.textContent = "Remote Connect unavailable. Reload the official launcher.";
}

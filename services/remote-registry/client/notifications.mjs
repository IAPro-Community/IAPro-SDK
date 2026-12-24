// Notifications at the fixed launcher address, so they survive a new tunnel
// address. Each machine has its own worker registration, and therefore its own
// subscription and server key. The subscription is handed to the machine over
// the admitted channel only; the registry never sees it.
const machineID = /^[A-Za-z0-9_-]{43}$/;
const workerPath = "/notifications.js";
export const notificationScope = id => {
  if (!machineID.test(id)) throw Error("invalid machine");
  return "/m/" + id + "/";
};

function keyBytes(value) {
  const raw = atob(value.replaceAll("-", "+").replaceAll("_", "/"));
  const bytes = Uint8Array.from(raw, c => c.charCodeAt(0));
  if (bytes.length !== 65 || bytes[0] !== 4) throw Error("invalid server key");
  return bytes;
}
const sameKey = (current, key) => {
  if (!current) return true; // not exposed by every browser
  const bytes = new Uint8Array(current);
  return bytes.length === key.length && bytes.every((value, index) => value === key[index]);
};

async function active(registration) {
  if (registration.active) return registration;
  const worker = registration.installing ?? registration.waiting;
  await new Promise((resolve, reject) => {
    const check = () => {
      if (worker.state === "activated") resolve();
      else if (worker.state === "redundant") reject(Error("worker unavailable"));
    };
    worker.addEventListener("statechange", check);
    check();
  });
  return registration;
}

export function createNotifications({language = "", scope = globalThis} = {}) {
  const workers = scope.navigator?.serviceWorker;
  const supported = Boolean(workers && scope.PushManager && scope.Notification);
  const find = async id => {
    if (!supported) return undefined;
    const path = notificationScope(id);
    const all = await workers.getRegistrations();
    return all.find(entry => new URL(entry.scope).pathname === path);
  };
  return Object.freeze({
    supported,
    // Browsers require this inside the tap, before anything is awaited.
    permit: async () => supported && await scope.Notification.requestPermission() === "granted",
    async enabled(id) {
      try {return Boolean(await (await find(id))?.pushManager.getSubscription());}
      catch {return false;}
    },
    async subscribe(id, publicKey) {
      const key = keyBytes(publicKey);
      const registration = await active(await workers.register(workerPath, {scope: notificationScope(id)}));
      let subscription = await registration.pushManager.getSubscription();
      if (subscription && !sameKey(subscription.options?.applicationServerKey, key)) {
        await subscription.unsubscribe();
        subscription = null;
      }
      subscription ??= await registration.pushManager.subscribe({userVisibleOnly: true, applicationServerKey: key});
      const {p256dh, auth} = subscription.toJSON().keys ?? {};
      if (!p256dh || !auth) throw Error("incomplete subscription");
      return Object.freeze({endpoint: subscription.endpoint, p256dh, auth, language, include_question: false});
    },
    async remove(id) {
      const registration = await find(id);
      if (!registration) return;
      await (await registration.pushManager.getSubscription())?.unsubscribe();
      await registration.unregister();
    },
  });
}

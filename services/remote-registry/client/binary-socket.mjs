// SPDX-License-Identifier: MIT
// Browser transport for inner TLS ciphertext. No authorization is granted by
// opening a WebSocket. The host must enforce Origin and choose its peer pin
// from an approved grant or restricted pairing intent before TLS admission.
import { verifyEndpoint } from "./peer.mjs";

export const MAX_BINARY_FRAME = 16 * 1024;
const MAX_QUEUED_FRAMES = 8;
const MAX_BUFFERED = MAX_BINARY_FRAME * MAX_QUEUED_FRAMES;
const PROTOCOL = "iapro-remoteconnect-v1";
const OPEN_TIMEOUT = 10000;
const WRITE_TIMEOUT = 10000;
const failure = () => new Error("remote binary transport unavailable");

export async function openBinaryWebSocket({
  endpoint, pinnedHostKey, minSequence, expectedOrigin,
  currentOrigin = globalThis.location?.origin,
  signal, now = () => Math.floor(Date.now() / 1000),
  socketFactory = (url, protocol) => new WebSocket(url, protocol),
}) {
  if (typeof expectedOrigin !== "string" || currentOrigin !== expectedOrigin ||
      new URL(expectedOrigin).origin !== expectedOrigin || !expectedOrigin.startsWith("https://") ||
      signal?.aborted) throw failure();
  const record = Object.freeze({ ...endpoint });
  // Caller must already have durably accepted this signed record. Recheck
  // its signature and high-water floor before creating any socket.
  await verifyEndpoint(record, pinnedHostKey, minSequence, now());
  if (signal?.aborted) throw failure();
  const url = "wss://" + new URL(record.url).host + "/remote-connect/v1/stream";
  const socket = socketFactory(url, PROTOCOL);
  socket.binaryType = "arraybuffer";
  let closed = false, opened = false, readPending, writing = false;
  const queue = [];
  let resolveOpen, rejectOpen;
  const ready = new Promise((resolve, reject) => { resolveOpen = resolve; rejectOpen = reject; });
  const openTimer = setTimeout(() => close(), OPEN_TIMEOUT);

  function close() {
    if (closed) return;
    closed = true;
    clearTimeout(openTimer);
    signal?.removeEventListener("abort", close);
    for (const [type, fn] of listeners) socket.removeEventListener(type, fn);
    queue.length = 0;
    rejectOpen(failure());
    if (readPending) {
      const pending = readPending;
      readPending = undefined;
      pending.reject(failure());
    }
    try { socket.close(); } catch { /* no raw transport error */ }
  }

  function onOpen() {
    if (closed || socket.protocol !== PROTOCOL || socket.extensions !== "" || socket.readyState !== 1) {
      close();
      return;
    }
    opened = true;
    clearTimeout(openTimer);
    resolveOpen();
  }
  function onMessage(event) {
    if (closed) return;
    if (!opened || !(event.data instanceof ArrayBuffer) || event.data.byteLength === 0 ||
        event.data.byteLength > MAX_BINARY_FRAME) {
      close();
      return;
    }
    if (readPending) {
      const pending = readPending;
      if (event.data.byteLength > pending.maxBytes) {
        close();
        return;
      }
      readPending = undefined;
      pending.resolve(new Uint8Array(event.data));
    } else if (queue.length >= MAX_QUEUED_FRAMES) {
      close();
    } else {
      queue.push(new Uint8Array(event.data));
    }
  }
  const listeners = [["open", onOpen], ["message", onMessage], ["error", close], ["close", close]];
  for (const [type, fn] of listeners) socket.addEventListener(type, fn);
  signal?.addEventListener("abort", close, { once: true });
  if (signal?.aborted) close();
  await ready;

  return Object.freeze({
    async readFrame(maxBytes) {
      if (closed || readPending || !Number.isInteger(maxBytes) || maxBytes <= 0 ||
          maxBytes > MAX_BINARY_FRAME) throw failure();
      if (queue.length) {
        const frame = queue.shift();
        if (frame.byteLength > maxBytes) {
          close();
          throw failure();
        }
        return frame;
      }
      return new Promise((resolve, reject) => { readPending = { resolve, reject, maxBytes }; });
    },
    async writeFrame(frame) {
      if (closed || writing || !(frame instanceof Uint8Array) || frame.byteLength === 0 ||
          frame.byteLength > MAX_BINARY_FRAME) throw failure();
      writing = true;
      const bytes = frame.slice();
      const deadline = performance.now() + WRITE_TIMEOUT;
      try {
        while (!closed && socket.readyState === 1 &&
            socket.bufferedAmount + bytes.byteLength > MAX_BUFFERED) {
          if (performance.now() >= deadline) throw failure();
          await new Promise(resolve => setTimeout(resolve, 20));
        }
        if (closed || socket.readyState !== 1 || !Number.isFinite(socket.bufferedAmount) ||
            socket.bufferedAmount < 0 || socket.bufferedAmount + bytes.byteLength > MAX_BUFFERED) throw failure();
        socket.send(bytes);
      } catch {
        close();
        throw failure();
      } finally {
        writing = false;
      }
    },
    close,
  });
}

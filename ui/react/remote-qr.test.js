import test from "node:test";
import assert from "node:assert/strict";
import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { RemotePairingQRCode } from "./index.js";

const props = { offerURL: "https://connect.example.org/#offer=synthetic-fixture",
  expectedOrigin: "https://connect.example.org", now: 1800000000, expiresAt: 1800000300 };
const render = patch => renderToStaticMarkup(h(RemotePairingQRCode, { ...props, ...patch }));

test("local QR uses accessible SVG, quiet zone and no raw offer or external URL", () => {
  const html = render({});
  assert.match(html, /<svg/);
  assert.match(html, /role="img"/);
  assert.match(html, /aria-label="Scan to pair a device"/);
  assert.match(html, /<rect/);
  assert.match(html, /<path d="M4 4h1v1h-1z/);
  assert.doesNotMatch(html, /synthetic-fixture|https:|<image|<a /);
});

test("rejects expired, excessive lifetime, query secrets and wrong origins", () => {
  for (const patch of [
    { now: props.expiresAt }, { expiresAt: props.now + 301 },
    { offerURL: "https://evil.example/#offer=fixture" },
    { offerURL: "https://connect.example.org/?token=fixture#offer=fixture" },
    { offerURL: "https://connect.example.org/other#offer=fixture" },
    { offerURL: "https://connect.example.org/" },
    { offerURL: "https://connect.example.org/#" },
    { offerURL: "https://user@connect.example.org/#offer=fixture" },
    { expectedOrigin: "http://connect.example.org" },
  ]) {
    const html = render(patch);
    assert.match(html, /Pairing code unavailable/);
    assert.doesNotMatch(html, /<svg|fixture/);
  }
});

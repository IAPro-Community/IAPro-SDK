import {test} from "node:test";
import assert from "node:assert/strict";
import {createElement as h} from "react";
import {renderToStaticMarkup} from "react-dom/server";
import {RemoteSession} from "./remote-session.js";
import {fromFrame} from "./remote-session-hooks.js";
import {mobileLocales} from "./remote-mobile-locales.js";

const view={id:"m",label:"Escritório",url:"https://box.example.test/#boot=1&embed=1",generation:1,ready:true,lost:false};
const render=patch=>renderToStaticMarkup(h(RemoteSession,{controller:{},view:{...view,...patch.view},
  status:patch.status??"VIEWING",pending:patch.pending??false,text:mobileLocales.pt.copy}));

test("the computer fills the screen under a bar that names it and gets back",()=>{
  const html=render({view:{}});
  assert.match(html,/<iframe src="https:\/\/box\.example\.test\/#boot=1&amp;embed=1" title="Escritório" referrerPolicy="no-referrer" allow="clipboard-read; clipboard-write; microphone; fullscreen"/);
  assert.match(html,/<h1>Escritório<\/h1>/);
  for(const label of ["Voltar aos seus computadores","Reconectar","Abrir em página inteira"])assert.ok(html.includes(`aria-label="${label}"`),label);
  assert.match(html,/role="status" aria-live="polite"><\/p>/);
});

test("a lost or failed connection says so and offers to reconnect",()=>{
  assert.match(render({view:{lost:true}}),/A conexão com o computador terminou[^<]*<\/p><button type="button">Reconectar/);
  assert.match(render({view:{},status:"OFFLINE"}),/O computador não respondeu[^<]*<\/p><button type="button">Reconectar/);
  assert.match(render({view:{},status:"CONNECTING",pending:true}),/Localizando e verificando o computador/);
});

test("only the frame on screen, on the computer's address, is heard",()=>{
  const frame={},other={};
  const origin="https://box.example.test";
  assert.ok(fromFrame({source:frame,origin},frame,view.url));
  assert.ok(!fromFrame({source:other,origin},frame,view.url));
  assert.ok(!fromFrame({source:frame,origin:"https://evil.example"},frame,view.url));
  assert.ok(!fromFrame({source:undefined,origin},undefined,view.url));
});

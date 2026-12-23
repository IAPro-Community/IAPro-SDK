// SPDX-License-Identifier: MIT
import {createElement as h, useState, useSyncExternalStore} from "react";
import {RemoteMachinePicker, RemotePairingPanel} from "./remote-connect.js";
import {RemoteScanner} from "./remote-scanner.js";
import {defaultCopy} from "./remote-mobile-locales.js";

const empty=Object.freeze({status:"READY",machines:Object.freeze([]),offer:null,code:null,selected:null,pending:false});
const serverSnapshot=()=>empty;
// States that may mean this device is no longer known by the machine.
const lost=new Set(["ALREADY_PAIRED","NOT_DISCOVERABLE","RECONCILIATION_REQUIRED","IDENTITY_LOST","SECURITY_ERROR"]);

function AddMachine({controller,text,disabled}) {
  const [scanning,setScanning]=useState(false);
  const [link,setLink]=useState("");
  async function read(value) {
    const accepted=await controller.readLink(value);
    if(accepted){setScanning(false);setLink("");}
    return accepted;
  }
  return h("section",{"aria-label":text.addMachine},
    h("h2",null,text.addMachine),
    h("p",null,text.addMachineHelp),
    scanning
      ? h(RemoteScanner,{text,onText:read,onClose:()=>setScanning(false)})
      : h("button",{type:"button",disabled,onClick:()=>setScanning(true)},text.scan),
    h("form",{onSubmit:event=>{event.preventDefault();void read(link);}},
      h("label",null,text.linkLabel,
        h("input",{type:"url",value:link,autoComplete:"off",autoCapitalize:"off",spellCheck:false,
          disabled,onChange:event=>setLink(event.target.value)})),
      h("button",{type:"submit",disabled:disabled||!link.trim()},text.useLink)));
}

function ForgetMachines({controller,machines,text,disabled}) {
  const [confirming,setConfirming]=useState(null);
  return h("section",{"aria-label":text.forgetTitle},
    h("h2",null,text.forgetTitle),
    h("p",null,text.forgetHelp),
    h("ul",null,machines.map(machine=>h("li",{key:machine.id},
      h("span",null,machine.label," "),
      confirming===machine.id
        ? h("span",null,
          h("button",{type:"button",disabled,onClick:()=>{setConfirming(null);void controller.forget(machine.id);}},text.forgetConfirm),
          h("button",{type:"button",onClick:()=>setConfirming(null)},text.cancel))
        : h("button",{type:"button",disabled,"aria-label":text.forget+" — "+machine.label,
          onClick:()=>setConfirming(machine.id)},text.forget)))));
}

// Client presentation reuses the shared picker and comparison panel. The
// controller owns the credential lifecycle and never passes secrets to React.
export function RemoteMobileLauncher({controller,productName,labels,copy={},standalone=false}) {
  const state=useSyncExternalStore(controller.subscribe,controller.getSnapshot,serverSnapshot);
  const admitted=state.status==="ADMITTED";
  const waiting=state.pending;
  const text={...defaultCopy,...copy};
  const approved=state.machines.filter(m=>m.enrollment==="LOCAL_APPROVED");
  const rows=approved.map(m=>({
    id:m.id,label:m.label,presence:"UNKNOWN",allowed_actions:!waiting&&!admitted&&!state.offer?["SELECT_MACHINE"]:[],
  }));
  const forgettable=state.machines.filter(m=>m.enrollment==="PENDING"||(lost.has(state.status)&&m.id===state.selected));
  const idle=!waiting&&!admitted&&!state.offer;
  const button=(label,onClick,disabled=false,primary=false)=>h("button",{type:"button",onClick,disabled,
    className:primary?"iapro-remote-primary":undefined},label);
  // The first visit has nothing to choose from; explain how to start instead.
  const status=state.status==="READY"&&approved.length===0?text.FIRST_RUN:text[state.status]??text.ERROR;
  return h("main",{className:"iapro-remote-launcher","aria-busy":waiting},
    h("header",null,h("h1",null,productName)),
    h("p",{role:"status","aria-live":"polite"},status),
    standalone||waiting?null:h("p",{className:"iapro-remote-hint"},text.installHint),
    state.offer?h(RemotePairingPanel,{labels,pairing:{id:"mobile-offer",phase:"OFFER",allowed_actions:[]},
      pairingContent:h("div",null,
        h("p",null,text.fingerprint,": ",h("code",null,state.offer.hostID.slice(0,16))),
        h("p",null,text.access,": ",text["scope."+state.offer.scope]??state.offer.scope),
        button(text.confirmPair,()=>void controller.pair(),waiting,true),
        button(text.cancel,()=>controller.cancel()))}):null,
    state.status==="AWAITING_APPROVAL"&&state.code?h(RemotePairingPanel,{labels,
      pairing:{id:"mobile-comparison",phase:"APPROVAL",verification_code:state.code,allowed_actions:[]}}):null,
    h(RemoteMachinePicker,{labels,machines:rows,available:true,selectedMachineId:state.selected,pending:waiting,
      onAction:action=>{if(action.kind==="SELECT_MACHINE")controller.select(action.machine_id);}}),
    h("div",{className:"iapro-remote-actions"},
      idle&&approved.length>0?button(text.connect,()=>void controller.resume(),!state.selected,true):null,
      waiting||admitted?button(waiting?text.cancel:text.disconnect,()=>controller.cancel()):null),
    idle?h(AddMachine,{controller,text,disabled:waiting}):null,
    idle&&forgettable.length>0?h(ForgetMachines,{controller,machines:forgettable,text,disabled:waiting}):null);
}

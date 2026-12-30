// SPDX-License-Identifier: MIT
import {createElement as h,useRef} from "react";
import {useBackToLeave,useFrameMessages,useSlowFrame,useViewportBox,useWakeLock} from "./remote-session-hooks.js";

const icons=Object.freeze({
  back:"M15 18l-6-6 6-6",
  reload:"M21 12a9 9 0 1 1-2.6-6.4M21 4v5h-5",
  fullscreen:"M8 3H4v5M16 3h4v5M4 16v5h4M20 16v5h-4",
  page:"M14 4h6v6M20 4l-9 9M19 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V6a1 1 0 0 1 1-1h5",
});
const tool=(icon,label,onClick,disabled=false)=>h("button",{type:"button",onClick,disabled,"aria-label":label,title:label},
  h("svg",{viewBox:"0 0 24 24","aria-hidden":true},h("path",{d:icons[icon]})));
const fullscreen=()=>{
  const action=document.fullscreenElement?document.exitFullscreen():document.documentElement.requestFullscreen();
  action?.catch(()=>{});
};

// The computer's own interface inside the launcher: the address the person
// installed stays, and a slim bar gets them back.
export function RemoteSession({controller,view,status,pending,text}) {
  const box=useRef(null),frame=useRef(null);
  useFrameMessages(frame,view.url,controller);
  useViewportBox(box);
  useWakeLock();
  useBackToLeave(controller);
  const slow=useSlowFrame(view.generation,view.ready);
  let note="",action=null;
  if(pending)note=text[status]??text.CONNECTING;
  else if(view.lost){note=text.viewLost;action=[text.viewReload,()=>void controller.reloadView()];}
  else if(status!=="VIEWING"){note=text[status]??text.ERROR;action=[text.viewReload,()=>void controller.reloadView()];}
  else if(slow){note=text.viewSlow;action=[text.viewFullPage,()=>void controller.openFullPage()];}
  const canFill=typeof document!=="undefined" && document.fullscreenEnabled;
  return h("main",{className:"iapro-remote-view",ref:box,"aria-busy":pending,"data-ready":view.ready},
    h("header",{className:"iapro-remote-view-bar"},
      tool("back",text.viewLeave,()=>controller.leaveView()),
      h("h1",null,view.label),
      tool("reload",text.viewReload,()=>void controller.reloadView(),pending),
      canFill?tool("fullscreen",text.viewFullscreen,fullscreen):null,
      tool("page",text.viewFullPage,()=>void controller.openFullPage(),pending)),
    h("div",{className:"iapro-remote-view-note"},
      h("p",{role:"status","aria-live":"polite"},note),
      action?h("button",{type:"button",onClick:action[1]},action[0]):null),
    h("iframe",{key:view.generation,ref:frame,src:view.url,title:view.label,referrerPolicy:"no-referrer",
      allow:"clipboard-read; clipboard-write; microphone; fullscreen"}));
}

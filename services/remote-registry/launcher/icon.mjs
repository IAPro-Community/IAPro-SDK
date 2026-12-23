// Render the launcher icon as PNG without an image dependency. Phones need
// raster icons to install the launcher; the shapes match assets/icon.svg.
import {deflateSync, crc32} from "node:zlib";

const roundedRect = (x,y,w,h,r) => (px,py) => {
  const dx = Math.abs(px-x-w/2)-w/2+r, dy = Math.abs(py-y-h/2)-h/2+r;
  return Math.hypot(Math.max(dx,0),Math.max(dy,0))+Math.min(Math.max(dx,dy),0)-r;
};
const line = (x1,y1,x2,y2) => (px,py) => {
  const dx = x2-x1, dy = y2-y1;
  const t = Math.max(0,Math.min(1,((px-x1)*dx+(py-y1)*dy)/(dx*dx+dy*dy)));
  return Math.hypot(px-x1-t*dx,py-y1-t*dy);
};
const screen = roundedRect(92,122,240,168,20), phone = roundedRect(290,235,130,192,18);
const strokes = [line(150,342,276,342),line(212,290,212,342),line(338,394,372,394)];
const cover = distance => Math.max(0,Math.min(1,0.5-distance));

function chunk(type,data) {
  const body = Buffer.concat([Buffer.from(type,"latin1"),data]);
  const out = Buffer.alloc(body.length+8);
  out.writeUInt32BE(data.length,0);
  body.copy(out,4);
  out.writeUInt32BE(crc32(body),body.length+4);
  return out;
}

// A maskable icon bleeds to the edges and keeps the drawing in the safe zone.
export function launcherIcon(size,themeColor,maskable = false) {
  const base = [1,3,5].map(i=>parseInt(themeColor.slice(i,i+2),16));
  const scale = 512/size, zoom = maskable ? 1.25 : 1;
  const background = roundedRect(0,0,512,512,maskable ? 0 : 96);
  const raw = Buffer.alloc(size*(size*4+1));
  for (let y=0,offset=0; y<size; y++) {
    raw[offset++] = 0;
    for (let x=0; x<size; x++) {
      const px = (x+0.5)*scale, py = (y+0.5)*scale;
      const ix = (px-256)*zoom+256, iy = (py-256)*zoom+256;
      const at = distance => cover(distance/(scale*zoom));
      // The phone sits in front of the screen, as in the SVG.
      const inPhone = phone(ix,iy);
      const outline = Math.max(at(Math.abs(inPhone)-12),
        Math.max(at(Math.abs(screen(ix,iy))-12),...strokes.map(shape=>at(shape(ix,iy)-12))));
      for (const channel of base) raw[offset++] = Math.round(channel+(255-channel)*outline);
      raw[offset++] = maskable ? 255 : Math.round(255*cover(background(px,py)/scale));
    }
  }
  const header = Buffer.alloc(13);
  header.writeUInt32BE(size,0); header.writeUInt32BE(size,4);
  header.set([8,6,0,0,0],8);
  return Buffer.concat([Buffer.from([137,80,78,71,13,10,26,10]),chunk("IHDR",header),
    chunk("IDAT",deflateSync(raw,{level:9})),chunk("IEND",Buffer.alloc(0))]);
}

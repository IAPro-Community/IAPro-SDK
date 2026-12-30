// Render the IAPro Nexus launcher icon as PNG without an image dependency.
// Phones need raster icons to install the launcher; the SDF geometry matches
// assets/icon.svg and the main Nexus PWA mark.
import { crc32, deflateSync } from "node:zlib";

const clamp01 = (v) => Math.max(0, Math.min(1, v));
const mix = (a, b, t) => a + (b - a) * clamp01(t);
const mixRgb = (c1, c2, t) => [mix(c1[0], c2[0], t), mix(c1[1], c2[1], t), mix(c1[2], c2[2], t)];
const blendOver = (dst, src, a) => {
  const alpha = clamp01(a);
  return [mix(dst[0], src[0], alpha), mix(dst[1], src[1], alpha), mix(dst[2], src[2], alpha)];
};
const hexRgb = (hex) => [1, 3, 5].map((i) => parseInt(hex.slice(i, i + 2), 16));

const sdRoundedRect = (x, y, w, h, r) => (px, py) => {
  const dx = Math.abs(px - x - w / 2) - w / 2 + r;
  const dy = Math.abs(py - y - h / 2) - h / 2 + r;
  return Math.hypot(Math.max(dx, 0), Math.max(dy, 0)) + Math.min(Math.max(dx, dy), 0) - r;
};
const sdCircle = (cx, cy, r) => (px, py) => Math.hypot(px - cx, py - cy) - r;
const sdSegment = (x1, y1, x2, y2) => (px, py) => {
  const dx = x2 - x1;
  const dy = y2 - y1;
  const t = clamp01(((px - x1) * dx + (py - y1) * dy) / (dx * dx + dy * dy));
  return Math.hypot(px - x1 - t * dx, py - y1 - t * dy);
};
const sdArc = (cx, cy, r, a0, a1) => (px, py) => {
  let ang = Math.atan2(py - cy, px - cx);
  if (ang < a0) return Math.min(Math.hypot(px - (cx + r * Math.cos(a0)), py - (cy + r * Math.sin(a0))), Math.hypot(px - (cx + r * Math.cos(a1)), py - (cy + r * Math.sin(a1))));
  if (ang > a1) return Math.min(Math.hypot(px - (cx + r * Math.cos(a0)), py - (cy + r * Math.sin(a0))), Math.hypot(px - (cx + r * Math.cos(a1)), py - (cy + r * Math.sin(a1))));
  return Math.abs(Math.hypot(px - cx, py - cy) - r);
};

// Nexus mark geometry inside 512x512 canvas (80% safe-zone: x 84..428, y 128..384)
const traceTopV = sdSegment(104, 196, 104, 228);
const traceTopArc = sdArc(124, 228, 20, Math.PI / 2, Math.PI);
const traceTopH = sdSegment(124, 248, 154, 248);
const traceMidH = sdSegment(104, 268, 154, 268);
const traceBotV = sdSegment(104, 268, 104, 316);
const traceBotArc = sdArc(124, 316, 20, Math.PI / 2, Math.PI);
const traceBotH = sdSegment(124, 336, 154, 336);

const nodeTop = sdCircle(104, 182, 20);
const nodeTopCore = sdCircle(104, 182, 7);
const nodeMid = sdCircle(104, 268, 20);
const nodeMidCore = sdCircle(104, 268, 7);
const nodeBot = sdCircle(104, 336, 18);

const tabTop = sdRoundedRect(188, 130, 180, 44, 14);
const deck = sdRoundedRect(148, 166, 246, 148, 20);
const termCard = sdRoundedRect(150, 214, 272, 162, 24);
const termShadow = sdRoundedRect(150, 224, 272, 162, 24);

const chevTop = sdSegment(198, 260, 238, 296);
const chevBot = sdSegment(238, 296, 198, 332);
const cursorBar = sdSegment(262, 332, 320, 332);

const cover = (d, aa) => clamp01(0.5 - d / aa);

function chunk(type, data) {
  const body = Buffer.concat([Buffer.from(type, "latin1"), data]);
  const out = Buffer.alloc(body.length + 8);
  out.writeUInt32BE(data.length, 0);
  body.copy(out, 4);
  out.writeUInt32BE(crc32(body), body.length + 4);
  return out;
}

// A maskable icon bleeds to the edges and keeps the drawing safely centered.
export function launcherIcon(size, themeColor, maskable = false) {
  const baseDark = hexRgb(themeColor);
  const bgTop = mixRgb(baseDark, [24, 42, 76], 0.72);
  const bgBot = baseDark;
  const glowRgb = [56, 189, 248];
  const cobaltTop = [79, 142, 247];
  const cobaltBot = [37, 99, 235];
  const tabLeft = [147, 197, 253];
  const tabRight = [96, 165, 250];
  const termTop = [20, 32, 54];
  const termBot = [10, 17, 32];
  const white = [248, 250, 252];
  const sky = [56, 189, 248];

  const scale = 512 / size;
  const zoom = maskable ? 1.18 : 1;
  const aa = scale * zoom;
  const squircle = sdRoundedRect(0, 0, 512, 512, maskable ? 0 : 112);

  const raw = Buffer.alloc(size * (size * 4 + 1));
  for (let y = 0, offset = 0; y < size; y++) {
    raw[offset++] = 0;
    for (let x = 0; x < size; x++) {
      const px = (x + 0.5) * scale;
      const py = (y + 0.5) * scale;
      const ix = (px - 256) * zoom + 256;
      const iy = (py - 256) * zoom + 256;

      // Background obsidian gradient + soft top-left cyan ambient glow
      const diagT = (px * 0.68 + py * 0.88) / 790;
      let col = mixRgb(bgTop, bgBot, diagT);
      const glowD = Math.hypot((px - 196) / 330, (py - 122) / 330);
      col = blendOver(col, glowRgb, Math.pow(clamp01(1 - glowD), 2) * 0.22);

      // Subtle squircle rim stroke for non-maskable icons
      if (!maskable) {
        const outerD = squircle(px, py);
        const rim = cover(Math.abs(outerD + 1.5) - 1.5, scale);
        col = blendOver(col, [147, 197, 253], rim * 0.24);
      }

      // Circuit traces
      const topTrace = Math.min(traceTopV(ix, iy), traceTopArc(ix, iy), traceTopH(ix, iy));
      col = blendOver(col, [96, 165, 250], cover(topTrace - 4.5, aa));
      col = blendOver(col, [59, 130, 246], cover(traceMidH(ix, iy) - 4.5, aa));
      const botTrace = Math.min(traceBotV(ix, iy), traceBotArc(ix, iy), traceBotH(ix, iy));
      col = blendOver(col, [37, 99, 235], cover(botTrace - 4.5, aa));

      // Circuit nodes
      col = blendOver(col, [147, 197, 253], cover(nodeTop(ix, iy), aa));
      col = blendOver(col, [239, 246, 255], cover(nodeTopCore(ix, iy), aa) * 0.9);
      col = blendOver(col, [59, 130, 246], cover(nodeMid(ix, iy), aa));
      col = blendOver(col, [219, 234, 254], cover(nodeMidCore(ix, iy), aa) * 0.78);
      col = blendOver(col, [30, 58, 138], cover(nodeBot(ix, iy), aa));
      col = blendOver(col, [59, 130, 246], cover(Math.abs(nodeBot(ix, iy) + 2) - 2, aa));

      // Stacked window tab + cobalt deck
      col = blendOver(col, mixRgb(tabLeft, tabRight, (ix - 188) / 180), cover(tabTop(ix, iy), aa));
      col = blendOver(col, mixRgb(cobaltTop, cobaltBot, (iy - 166) / 148), cover(deck(ix, iy), aa));

      // Soft drop shadow behind foreground terminal card
      const shD = termShadow(ix, iy);
      if (shD < 26) col = blendOver(col, [2, 5, 12], Math.pow(clamp01(1 - (shD + 4) / 30), 2) * 0.58);

      // Foreground terminal card
      const tcD = termCard(ix, iy);
      const tcFill = cover(tcD, aa);
      if (tcFill > 0) {
        const cardCol = mixRgb(termTop, termBot, (iy - 214) / 162);
        col = blendOver(col, cardCol, tcFill);
      }
      col = blendOver(col, sky, cover(Math.abs(tcD + 1.25) - 1.25, aa) * 0.3);

      // Crisp > chevron
      const chevD = Math.min(chevTop(ix, iy), chevBot(ix, iy));
      col = blendOver(col, white, cover(chevD - 9, aa));

      // Luminous sky-blue cursor bar _
      const curD = cursorBar(ix, iy);
      if (curD < 24) col = blendOver(col, sky, Math.pow(clamp01(1 - curD / 24), 2) * 0.34);
      col = blendOver(col, mixRgb([125, 211, 252], sky, (ix - 262) / 58), cover(curD - 9, aa));

      const outA = maskable ? 255 : Math.round(255 * cover(squircle(px, py), scale));
      raw[offset++] = Math.round(Math.max(0, Math.min(255, col[0])));
      raw[offset++] = Math.round(Math.max(0, Math.min(255, col[1])));
      raw[offset++] = Math.round(Math.max(0, Math.min(255, col[2])));
      raw[offset++] = outA;
    }
  }
  const header = Buffer.alloc(13);
  header.writeUInt32BE(size, 0);
  header.writeUInt32BE(size, 4);
  header.set([8, 6, 0, 0, 0], 8);
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    chunk("IHDR", header),
    chunk("IDAT", deflateSync(raw, { level: 9 })),
    chunk("IEND", Buffer.alloc(0)),
  ]);
}

// Media fixtures made at test time (no binaries in the repo, no ffmpeg): a PNG built with node:zlib, an
// animated GIF from a tiny LZW writer, a WAV tone and a text file. The WebM is recorded in the page itself
// (MediaRecorder on a canvas), see recordWebm.
import { crc32, deflateSync } from "node:zlib";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";

function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const td = Buffer.concat([Buffer.from(type, "ascii"), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(td) >>> 0);
  return Buffer.concat([len, td, crc]);
}

/** An RGB PNG, w x h, painted by px(x, y) -> [r, g, b]. */
export function png(w, h, px) {
  const raw = Buffer.alloc((w * 3 + 1) * h);
  for (let y = 0; y < h; y++) {
    const row = y * (w * 3 + 1);
    raw[row] = 0; // filter: none
    for (let x = 0; x < w; x++) {
      const [r, g, b] = px(x, y);
      raw[row + 1 + x * 3] = r;
      raw[row + 2 + x * 3] = g;
      raw[row + 3 + x * 3] = b;
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 2; // RGB
  return Buffer.concat([Buffer.from("\x89PNG\r\n\x1a\n", "latin1"), chunk("IHDR", ihdr), chunk("IDAT", deflateSync(raw)), chunk("IEND", Buffer.alloc(0))]);
}

/** A soft dusk gradient with a low sun: something pleasant to look at in screenshots. */
export function landscapePng(w = 640, h = 400) {
  const mix = (a, b, t) => Math.round(a + (b - a) * t);
  return png(w, h, (x, y) => {
    const t = y / h;
    let c = [mix(242, 196, t), mix(214, 120, t), mix(170, 110, t)];
    const dx = x - w * 0.68, dy = y - h * 0.58;
    if (dx * dx + dy * dy < (h * 0.13) ** 2) c = [250, 236, 200];
    const hill = h * (0.72 + 0.06 * Math.sin(x / 47) + 0.03 * Math.sin(x / 13));
    if (y > hill) c = [mix(92, 60, (y - hill) / (h - hill)), mix(104, 72, (y - hill) / (h - hill)), mix(86, 64, (y - hill) / (h - hill))];
    return c;
  });
}

/**
 * A deliberately busy picture for caption legibility: a bright, near-white sky with hard dark branches, a mid band of
 * saturated stripes, and dark ground speckled with highlights. Text has to read over every part of it.
 */
export function busyPng(w = 640, h = 420) {
  return png(w, h, (x, y) => {
    const t = y / h;
    const n = Math.sin(x * 0.21 + Math.sin(y * 0.07) * 3) * Math.sin(y * 0.17 + x * 0.013);
    if (t < 0.38) {
      // sky: white with thin black branches
      const branch = Math.abs(Math.sin(x * 0.045 + y * 0.09) * 40 - (y - 40)) < 2.2 || Math.abs(((x * 0.7 + y * 1.3) % 97) - 48) < 1.4;
      return branch ? [24, 22, 26] : [250 - Math.round(t * 30), 248 - Math.round(t * 20), 240];
    }
    if (t < 0.7) {
      const s = Math.floor(x / 9 + Math.sin(y / 11) * 2) % 4;
      return [[240, 200, 40], [30, 90, 200], [250, 250, 250], [200, 40, 60]][(s + 4) % 4];
    }
    return n > 0.82 ? [255, 255, 240] : [Math.round(30 + 20 * n), Math.round(40 + 18 * n), 34];
  });
}

/**
 * An animated GIF: `frames` frames of w x h with a 4-colour palette, painted by px(x, y, f) -> index 0..3.
 * The LZW stream emits a clear code every two pixels, so every code stays 3 bits wide: valid, just not small.
 */
export function gif(w, h, frames, px, palette = [[38, 36, 33], [236, 226, 204], [196, 98, 64], [92, 132, 118]]) {
  const out = [];
  const u16 = (n) => out.push(n & 255, (n >> 8) & 255);
  out.push(...Buffer.from("GIF89a", "ascii"));
  u16(w);
  u16(h);
  out.push(0xf1, 0, 0); // global colour table, 4 entries
  for (const [r, g, b] of palette) out.push(r, g, b);
  out.push(0x21, 0xff, 11, ...Buffer.from("NETSCAPE2.0", "ascii"), 3, 1, 0, 0, 0); // loop forever
  for (let f = 0; f < frames; f++) {
    out.push(0x21, 0xf9, 4, 0, 12, 0, 0, 0); // 120 ms per frame
    out.push(0x2c);
    u16(0);
    u16(0);
    u16(w);
    u16(h);
    out.push(0);
    out.push(2); // LZW minimum code size
    const codes = [];
    let n = 0;
    for (let y = 0; y < h; y++)
      for (let x = 0; x < w; x++) {
        if (n++ % 2 === 0) codes.push(4); // clear
        codes.push(px(x, y, f) & 3);
      }
    codes.push(5); // end of information
    const bytes = [];
    let acc = 0, bits = 0;
    for (const c of codes) {
      acc |= c << bits;
      bits += 3;
      while (bits >= 8) {
        bytes.push(acc & 255);
        acc >>= 8;
        bits -= 8;
      }
    }
    if (bits) bytes.push(acc & 255);
    for (let i = 0; i < bytes.length; i += 255) {
      const sub = bytes.slice(i, i + 255);
      out.push(sub.length, ...sub);
    }
    out.push(0);
  }
  out.push(0x3b);
  return Buffer.from(out);
}

export function stripesGif() {
  return gif(160, 120, 6, (x, y, f) => ((Math.floor((x + y + f * 8) / 16) % 3) + 1) % 4);
}

/** Mono 8-bit WAV of a soft tone. */
export function wav(seconds = 1.5, hz = 330, rate = 8000) {
  const n = Math.round(seconds * rate);
  const b = Buffer.alloc(44 + n);
  b.write("RIFF", 0);
  b.writeUInt32LE(36 + n, 4);
  b.write("WAVEfmt ", 8);
  b.writeUInt32LE(16, 16);
  b.writeUInt16LE(1, 20);
  b.writeUInt16LE(1, 22);
  b.writeUInt32LE(rate, 24);
  b.writeUInt32LE(rate, 28);
  b.writeUInt16LE(1, 32);
  b.writeUInt16LE(8, 34);
  b.write("data", 36);
  b.writeUInt32LE(n, 40);
  for (let i = 0; i < n; i++) b[44 + i] = 128 + Math.round(40 * Math.sin((2 * Math.PI * hz * i) / rate) * Math.min(1, (n - i) / 800));
  return b;
}

/** Writes the fixtures to a fresh temp dir and returns their paths. */
export function writeFixtures() {
  const dir = mkdtempSync(path.join(tmpdir(), "loom-media-"));
  const files = {
    png: ["dusk.png", landscapePng()],
    gif: ["stripes.gif", stripesGif()],
    wav: ["field-tone.wav", wav()],
    txt: ["reading-list.txt", Buffer.from("Moodboard references\n- light through linen\n- salt-glazed stoneware\n")],
  };
  const out = { dir };
  for (const [k, [name, data]] of Object.entries(files)) {
    out[k] = path.join(dir, name);
    writeFileSync(out[k], data);
  }
  return out;
}

/** Records a short WebM in the page (MediaRecorder on an animated canvas) and returns its bytes. */
export async function recordWebm(page, ms = 1600) {
  const b64 = await page.evaluate(async (ms) => {
    const c = document.createElement("canvas");
    c.width = 320;
    c.height = 180;
    const g = c.getContext("2d");
    const stream = c.captureStream(24);
    const rec = new MediaRecorder(stream, { mimeType: "video/webm" });
    const parts = [];
    rec.ondataavailable = (e) => e.data.size && parts.push(e.data);
    const stopped = new Promise((r) => (rec.onstop = r));
    const t0 = performance.now();
    const draw = () => {
      const t = (performance.now() - t0) / 1000;
      g.fillStyle = "#2b3a36";
      g.fillRect(0, 0, 320, 180);
      g.fillStyle = "#e9c46a";
      g.beginPath();
      g.arc(60 + ((t * 120) % 200), 90 + 30 * Math.sin(t * 4), 22, 0, Math.PI * 2);
      g.fill();
    };
    draw();
    rec.start(200);
    const timer = setInterval(draw, 40);
    await new Promise((r) => setTimeout(r, ms));
    clearInterval(timer);
    rec.stop();
    await stopped;
    const buf = new Uint8Array(await new Blob(parts, { type: "video/webm" }).arrayBuffer());
    let s = "";
    for (let i = 0; i < buf.length; i += 0x8000) s += String.fromCharCode(...buf.subarray(i, i + 0x8000));
    return btoa(s);
  }, ms);
  return Buffer.from(b64, "base64");
}

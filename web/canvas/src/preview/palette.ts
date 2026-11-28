// The live board's colours and fonts, resolved for a 2D canvas (which cannot read var() or color-mix()). Hidden
// probes inside the viewport take the board's classes, so every theme, background and light/dark setting resolves
// exactly as the board draws it. The probes are canvas-owned DOM, styled through CSSOM only.
import { edgeColor, PAPER_NAMES } from "../render/themes.ts";
import { noteColor } from "../nodes/note.tsx";

export interface Palette {
  ground: string;
  dot: string;
  pattern: "dots" | "grid" | "lines" | "plain";
  shadow: string;
  noteInk: string;
  /** Themes that draw notes as outlines (blueprint) give them a border and no shadow. */
  noteBorder: number;
  noteShadow: boolean;
  /** Media and link cards without an image. */
  surface: string;
  surfaceInk: string;
  /** Video cards. */
  night: string;
  fonts: Record<string, string>;
  paper(name: unknown): string;
  paperBorder(name: unknown): string;
  edgeInk(name: unknown): string;
}

const FONTS = ["serif", "sans", "mono", "hand"] as const;
const INKS = ["ink", "red", "blue", "mint", "yellow", "slate"] as const;

/** Reads the palette from the board's viewport element (`.lc-viewport`). */
export function readPalette(viewport: HTMLElement): Palette {
  const doc = viewport.ownerDocument;
  const box = doc.createElement("div");
  box.style.display = "none";
  viewport.appendChild(box);
  try {
    const colorOf = (value: string) => {
      const s = doc.createElement("span");
      s.style.color = value;
      box.appendChild(s);
      return getComputedStyle(s).color;
    };
    const papers: Record<string, string> = {};
    const borders: Record<string, string> = {};
    let noteInk = "";
    let noteBorder = 0;
    let noteShadow = true;
    for (const name of PAPER_NAMES) {
      const n = doc.createElement("div");
      n.className = `lc-note lc-paper--${name}`;
      box.appendChild(n);
      const cs = getComputedStyle(n);
      papers[name] = cs.backgroundColor;
      borders[name] = cs.borderTopColor;
      if (name === "paper") {
        noteInk = cs.color;
        noteBorder = parseFloat(cs.borderTopWidth) || 0;
        noteShadow = cs.boxShadow !== "none";
      }
    }
    const fonts: Record<string, string> = {};
    for (const f of FONTS) {
      const n = doc.createElement("div");
      n.className = "lc-note";
      n.dataset.font = f;
      const t = doc.createElement("div");
      t.className = "lc-note__text";
      n.appendChild(t);
      box.appendChild(n);
      fonts[f] = getComputedStyle(t).fontFamily || "serif";
    }
    const inks: Record<string, string> = {};
    for (const i of INKS) inks[i] = colorOf(`var(--lc-ink-${i})`);
    const vs = getComputedStyle(viewport);
    const pat = viewport.dataset.pattern;
    return {
      ground: vs.backgroundColor,
      dot: colorOf("var(--lc-dot)"),
      pattern: pat === "grid" || pat === "lines" || pat === "plain" ? pat : "dots",
      shadow: colorOf("color-mix(in oklab, var(--ink) 22%, transparent)"),
      noteInk,
      noteBorder,
      noteShadow,
      surface: colorOf("var(--surface)"),
      surfaceInk: colorOf("var(--ink)"),
      night: colorOf("var(--night, #1d1b18)"),
      fonts,
      paper: (name) => papers[noteColor(name)] ?? papers.paper,
      paperBorder: (name) => borders[noteColor(name)] ?? borders.paper,
      edgeInk: (name) => inks[edgeColor(name)] ?? inks.ink,
    };
  } finally {
    box.remove();
  }
}

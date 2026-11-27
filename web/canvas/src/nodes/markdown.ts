// Markdown-lite for notes that are not being edited: # headings (1-3), **bold**, *italic*, `code`, - and 1. lists,
// [links](https://…) and bare http(s) URLs. Everything else is text.
//
// parseMarkdown is pure and builds a small tree; buildMarkdown turns it into DOM with createElement/createTextNode
// only (never innerHTML), so any markup in the note is shown as the characters it is. Links allow http, https and
// mailto, and open in a new tab with rel=noopener.

export type Inline =
  | string
  | { t: "strong" | "em" | "code"; c: Inline[] }
  | { t: "a"; href: string; c: Inline[] }
  | { t: "br" };

export type Block = { t: "h1" | "h2" | "h3" | "p"; c: Inline[] } | { t: "ul" | "ol"; items: Inline[][] };

const MAX_DEPTH = 6;
const MAX_LEN = 20_000;

/** The href to use for a link target, or null when its scheme is not allowed. */
export function safeHref(raw: string): string | null {
  const s = raw.trim();
  if (!/^(https?:\/\/|mailto:)/i.test(s)) return null;
  try {
    const u = new URL(s);
    return u.protocol === "http:" || u.protocol === "https:" || u.protocol === "mailto:" ? u.href : null;
  } catch {
    return null;
  }
}

const ESCAPABLE = /[\\`*_[\]()#+\-.!>]/;
const WORD = /[\p{L}\p{N}]/u;

export function parseInline(s: string, depth = 0): Inline[] {
  const out: Inline[] = [];
  let buf = "";
  const flush = () => {
    if (buf) out.push(buf);
    buf = "";
  };
  const nest = (src: string) => (depth >= MAX_DEPTH ? [src] : parseInline(src, depth + 1));
  let i = 0;
  while (i < s.length) {
    const ch = s[i];
    if (ch === "\\" && i + 1 < s.length && ESCAPABLE.test(s[i + 1])) {
      buf += s[i + 1];
      i += 2;
      continue;
    }
    if (ch === "`") {
      const j = s.indexOf("`", i + 1);
      if (j > i + 1) {
        flush();
        out.push({ t: "code", c: [s.slice(i + 1, j)] });
        i = j + 1;
        continue;
      }
    }
    if ((ch === "*" || ch === "_") && s[i + 1] === ch) {
      const mark = ch + ch;
      const j = s.indexOf(mark, i + 2);
      if (j > i + 2 && s[i + 2] !== " ") {
        flush();
        out.push({ t: "strong", c: nest(s.slice(i + 2, j)) });
        i = j + 2;
        continue;
      }
    }
    if (ch === "*" || ch === "_") {
      const prev = i > 0 ? s[i - 1] : "";
      const j = s.indexOf(ch, i + 1);
      const okStart = s[i + 1] && s[i + 1] !== " " && s[i + 1] !== ch && !(ch === "_" && prev && WORD.test(prev));
      const okEnd = j > i + 1 && s[j - 1] !== " " && !(ch === "_" && j + 1 < s.length && WORD.test(s[j + 1]));
      if (okStart && okEnd) {
        flush();
        out.push({ t: "em", c: nest(s.slice(i + 1, j)) });
        i = j + 1;
        continue;
      }
    }
    if (ch === "[") {
      const m = /^\[([^\]\n]*)\]\(([^)\s]+)\)/.exec(s.slice(i));
      const href = m && safeHref(m[2]);
      if (m && href) {
        flush();
        out.push({ t: "a", href, c: m[1] ? nest(m[1]) : [m[2]] });
        i += m[0].length;
        continue;
      }
    }
    if ((ch === "h" || ch === "H") && (i === 0 || /[\s(]/.test(s[i - 1]))) {
      const m = /^https?:\/\/[^\s<>"]+/i.exec(s.slice(i));
      if (m) {
        let url = m[0].replace(/[.,;:!?)\]'"]+$/, "");
        const href = safeHref(url);
        if (href) {
          flush();
          out.push({ t: "a", href, c: [url] });
          i += url.length;
          continue;
        }
      }
    }
    buf += ch;
    i++;
  }
  flush();
  return out;
}

const HEADING = /^(#{1,3})\s+(.*)$/;
const UL = /^\s*[-*+]\s+(.*)$/;
const OL = /^\s*\d{1,3}[.)]\s+(.*)$/;

export function parseMarkdown(src: string): Block[] {
  const lines = src.slice(0, MAX_LEN).replace(/\r\n?/g, "\n").split("\n");
  const out: Block[] = [];
  let para: string[] = [];
  let list: { t: "ul" | "ol"; items: Inline[][] } | null = null;
  const endPara = () => {
    if (!para.length) return;
    const c: Inline[] = [];
    para.forEach((l, i) => {
      if (i) c.push({ t: "br" });
      c.push(...parseInline(l));
    });
    out.push({ t: "p", c });
    para = [];
  };
  const endList = () => {
    if (list) out.push(list);
    list = null;
  };
  for (const line of lines) {
    let m: RegExpExecArray | null;
    if (!line.trim()) {
      endPara();
      endList();
    } else if ((m = HEADING.exec(line))) {
      endPara();
      endList();
      out.push({ t: (["h1", "h2", "h3"] as const)[m[1].length - 1], c: parseInline(m[2]) });
    } else if ((m = UL.exec(line)) || (m = OL.exec(line))) {
      const t = UL.test(line) ? "ul" : "ol";
      endPara();
      if (list && list.t !== t) endList();
      if (!list) list = { t, items: [] };
      list.items.push(parseInline(m[1]));
    } else {
      endList();
      para.push(line);
    }
  }
  endPara();
  endList();
  return out;
}

/** The parts of Document the builder uses (tests pass a fake). */
export interface DocLike {
  createElement(tag: string): ElementLike;
  createTextNode(text: string): unknown;
}
export interface ElementLike {
  appendChild(n: unknown): unknown;
  setAttribute(name: string, value: string): void;
}

function inlineInto(doc: DocLike, parent: ElementLike, list: Inline[]) {
  for (const n of list) {
    if (typeof n === "string") parent.appendChild(doc.createTextNode(n));
    else if (n.t === "br") parent.appendChild(doc.createElement("br"));
    else {
      const el = doc.createElement(n.t);
      if (n.t === "a") {
        el.setAttribute("href", n.href);
        el.setAttribute("target", "_blank");
        el.setAttribute("rel", "noopener noreferrer");
      }
      inlineInto(doc, el, n.c);
      parent.appendChild(el);
    }
  }
}

/** DOM nodes for `src`, in order. */
export function buildMarkdown(doc: DocLike, src: string): ElementLike[] {
  return parseMarkdown(src).map((b) => {
    const el = doc.createElement(b.t);
    if ("items" in b)
      for (const item of b.items) {
        const li = doc.createElement("li");
        inlineInto(doc, li, item);
        el.appendChild(li);
      }
    else inlineInto(doc, el, b.c);
    return el;
  });
}

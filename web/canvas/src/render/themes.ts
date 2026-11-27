// Board themes (meta.theme, synced) and edge ink names. Pure: no CSS or kit imports, so node:test can load it.
//
// A theme is a set of custom properties on .lc-board[data-theme=<id>] in canvas.css: the board ground and pattern
// colours, the paper of each note colour name, the note ink, and the edge inks. Notes and edges keep their colour
// *names* in the doc; each theme maps every name to its own palette, so switching themes never rewrites a node.
// test/themes.test.ts checks that canvas.css defines every name for every theme.

export const THEMES = [
  { id: "paper", label: "Paper", hint: "Warm paper on a pinboard" },
  { id: "darkroom", label: "Darkroom", hint: "Charcoal board, warm paper" },
  { id: "blueprint", label: "Blueprint", hint: "Indigo and cyan line work" },
  { id: "riso", label: "Riso", hint: "Two inks on off-white" },
] as const;
export type ThemeId = (typeof THEMES)[number]["id"];

export const boardTheme = (v: unknown): ThemeId => (THEMES.some((t) => t.id === v) ? (v as ThemeId) : "paper");

/** Note colour names (kept in step with NOTE_COLORS in nodes/note.tsx; the theme test checks both). */
export const PAPER_NAMES = ["paper", "yellow", "mint", "red", "blue", "slate"] as const;

/** Ink names an edge can take. "ink" is the theme's default line colour. */
export const EDGE_COLORS = ["ink", "red", "blue", "mint", "yellow", "slate"] as const;
export type EdgeColor = (typeof EDGE_COLORS)[number];
export const edgeColor = (c: unknown): EdgeColor => (EDGE_COLORS.includes(c as EdgeColor) ? (c as EdgeColor) : "ink");

/** The custom property a theme sets for a note colour name, and for an edge ink name. */
export const paperVar = (name: string) => `--lc-paper-${name}`;
export const inkVar = (name: string) => `--lc-ink-${name}`;

/**
 * Background patterns each theme draws for a meta.bg value. Paper draws them all as chosen. The other themes bring
 * their own ground, so the two colour presets fold into patterns: "paper" is plain, "slate" is dots. Blueprint is
 * line work: dots become its grid.
 */
export function themePattern(theme: ThemeId, bg: string): "dots" | "grid" | "lines" | "plain" {
  const base = bg === "grid" || bg === "lines" ? bg : bg === "paper" ? "plain" : "dots";
  if (theme === "paper") return base;
  if (theme === "blueprint" && base === "dots") return "grid";
  return base;
}

// The keyboard shortcuts the canvas binds (interact/controller.ts), as shown in the ? sheet. Keep the two in step.
// "Mod" is rendered as ⌘ on Apple platforms and Ctrl elsewhere.

export interface ShortcutRow {
  /** Alternatives; each is a list of keys pressed together. */
  keys: string[][];
  desc: string;
  editorsOnly?: boolean;
}

export interface ShortcutGroup {
  title: string;
  rows: ShortcutRow[];
}

export const SHORTCUTS: ShortcutGroup[] = [
  {
    title: "Board",
    rows: [
      { keys: [["Space", "drag"], ["Middle drag"]], desc: "Pan" },
      { keys: [["Wheel"], ["Mod", "wheel"]], desc: "Zoom at the pointer" },
      { keys: [["Shift", "1"]], desc: "Zoom to fit" },
      { keys: [["Shift", "2"]], desc: "Zoom to selection" },
      { keys: [["Mod", "0"]], desc: "Zoom to 100%" },
      { keys: [["V"]], desc: "Select tool" },
      { keys: [["H"]], desc: "Pan tool" },
      { keys: [["A"]], desc: "Arrow tool", editorsOnly: true },
      { keys: [["?"]], desc: "This sheet" },
    ],
  },
  {
    title: "Selection",
    rows: [
      { keys: [["Shift", "click"], ["Mod", "click"]], desc: "Add or remove" },
      { keys: [["Drag on the board"]], desc: "Select an area" },
      { keys: [["Mod", "A"]], desc: "Select all" },
      { keys: [["Esc"]], desc: "Clear the selection" },
      { keys: [["←", "↑", "→", "↓"]], desc: "Nudge 1 px (Shift: 10 px)", editorsOnly: true },
    ],
  },
  {
    title: "Edit",
    rows: [
      { keys: [["N"], ["Double-click"]], desc: "New note", editorsOnly: true },
      { keys: [["Enter"]], desc: "Edit the note", editorsOnly: true },
      { keys: [["Mod", "C"], ["Mod", "X"], ["Mod", "V"]], desc: "Copy, cut, paste", editorsOnly: true },
      { keys: [["Mod", "D"]], desc: "Duplicate", editorsOnly: true },
      { keys: [["]"], ["["]], desc: "Bring to front, send to back", editorsOnly: true },
      { keys: [["Mod", "Shift", "L"]], desc: "Lock or unlock", editorsOnly: true },
      { keys: [["Delete"]], desc: "Delete", editorsOnly: true },
      { keys: [["Mod", "Z"], ["Mod", "Shift", "Z"]], desc: "Undo, redo", editorsOnly: true },
    ],
  },
  {
    title: "Resize and rotate",
    rows: [
      { keys: [["Shift", "drag"]], desc: "Toggle the aspect lock", editorsOnly: true },
      { keys: [["Alt", "drag"]], desc: "Resize from the centre (and without snapping)", editorsOnly: true },
      { keys: [["Drag the knob above"]], desc: "Rotate the selection", editorsOnly: true },
      { keys: [["Shift", "rotate"]], desc: "Snap to 15°", editorsOnly: true },
      { keys: [["Mod", "]"], ["Mod", "["]], desc: "Rotate 15° clockwise, anticlockwise", editorsOnly: true },
      { keys: [["Alt", "drag"]], desc: "Move or resize without snapping", editorsOnly: true },
    ],
  },
  {
    title: "Arrows",
    rows: [
      { keys: [["Drag a side dot"]], desc: "Connect to another note, or make a new one", editorsOnly: true },
      { keys: [["Click an arrow"]], desc: "Select it", editorsOnly: true },
      { keys: [["Enter"], ["Double-click"]], desc: "Edit the arrow label", editorsOnly: true },
      { keys: [["Drag an end"]], desc: "Reattach it", editorsOnly: true },
      { keys: [["Delete"]], desc: "Delete the arrow", editorsOnly: true },
    ],
  },
];

export const isApple = () => typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

export const keyLabel = (k: string) => (k === "Mod" ? (isApple() ? "⌘" : "Ctrl") : k === "Alt" && isApple() ? "⌥" : k === "Shift" && isApple() ? "⇧" : k);

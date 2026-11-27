// Types for the parts of the Patchbay kit the canvas uses. Mapped from the kit's absolute URL in tsconfig.json
// ("paths"); esbuild leaves the import external.
export interface PbToastOptions {
  title?: string;
  body?: string | Node;
  status?: "ok" | "warn" | "down" | "info" | "busy";
  timeout?: number;
  ink?: boolean;
}
export interface PbToastElement extends HTMLElement {
  update(o: PbToastOptions): void;
  close(): void;
}
export function pbToast(o: PbToastOptions): PbToastElement;

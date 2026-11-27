// JSON-lines logging. Callers pass structured fields; never pass a ticket,
// a secret, a bearer or a raw request URL (the WebSocket URL carries `?t=`).

export type Level = "debug" | "info" | "warn" | "error";

const ORDER: Record<Level, number> = { debug: 10, info: 20, warn: 30, error: 40 };

let threshold: number = ORDER[(process.env.SYNC_LOG_LEVEL as Level) ?? "info"] ?? ORDER.info;
let sink: (line: string) => void = (line) => process.stdout.write(line + "\n");

/** Fields that must never reach the log, whatever a caller passes. */
const REDACT = new Set(["ticket", "t", "secret", "authorization", "bearer", "url"]);

export function setLogLevel(level: Level | "silent"): void {
  threshold = level === "silent" ? Infinity : ORDER[level];
}

export function setLogSink(fn: (line: string) => void): void {
  sink = fn;
}

function emit(level: Level, msg: string, fields?: Record<string, unknown>): void {
  if (ORDER[level] < threshold) return;
  const rec: Record<string, unknown> = { t: new Date().toISOString(), level, msg };
  if (fields) {
    for (const [k, v] of Object.entries(fields)) {
      if (REDACT.has(k.toLowerCase())) continue;
      rec[k] = v instanceof Error ? v.message : v;
    }
  }
  sink(JSON.stringify(rec));
}

export const log = {
  debug: (msg: string, f?: Record<string, unknown>) => emit("debug", msg, f),
  info: (msg: string, f?: Record<string, unknown>) => emit("info", msg, f),
  warn: (msg: string, f?: Record<string, unknown>) => emit("warn", msg, f),
  error: (msg: string, f?: Record<string, unknown>) => emit("error", msg, f),
};

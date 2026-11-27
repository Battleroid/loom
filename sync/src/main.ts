// Entry point: bundled into dist/server.mjs.
import { configFromEnv, createSyncServer } from "./server.ts";
import { log } from "./log.ts";

async function main(): Promise<void> {
  let cfg;
  try {
    cfg = configFromEnv(process.env);
  } catch (err) {
    log.error("invalid configuration", { err });
    process.exit(2);
  }
  const server = createSyncServer(cfg);
  await server.listen();

  let stopping = false;
  const stop = (signal: string) => {
    if (stopping) return;
    stopping = true;
    log.info("shutting down", { signal });
    server.shutdown().then(
      () => process.exit(0),
      (err) => {
        log.error("shutdown failed", { err });
        process.exit(1);
      },
    );
  };
  process.on("SIGTERM", () => stop("SIGTERM"));
  process.on("SIGINT", () => stop("SIGINT"));
}

main().catch((err) => {
  log.error("fatal", { err });
  process.exit(1);
});

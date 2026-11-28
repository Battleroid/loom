# loom sync sidecar.
#
# The build context is the REPOSITORY ROOT, not sync/, because the bundle
# inlines packages/docschema, which lives outside sync/:
#
#   docker build -f sync/Dockerfile -t loom-sync:dev .
#
# sync/Dockerfile.dockerignore (picked up by BuildKit next to this file) keeps
# host node_modules and dist/ out of the context.
#
# The runtime image holds only the esbuild bundle: yjs, y-protocols, lib0, ws
# and docschema are all inlined, so there is no node_modules. It runs as uid
# 10001, writes nothing to disk, and works with `read_only: true`.

# Pinned to the same node image as the main Dockerfile's web stage.
FROM node:24.22.3-alpine3.24 AS build
WORKDIR /src/sync
COPY sync/package.json sync/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY packages/docschema /src/packages/docschema
COPY sync/build.mjs sync/tsconfig.json ./
COPY sync/src ./src
RUN node build.mjs

FROM node:24.22.3-alpine3.24
WORKDIR /app
COPY --from=build /src/sync/dist/server.mjs /src/sync/dist/server.mjs.map /src/sync/dist/healthcheck.mjs ./
ENV NODE_ENV=production \
    SYNC_LISTEN=:1234 \
    SYNC_INTERNAL_LISTEN=:1235
USER 10001:10001
EXPOSE 1234 1235
HEALTHCHECK --interval=15s --timeout=5s --start-period=5s --retries=3 \
  CMD ["node", "/app/healthcheck.mjs"]
CMD ["node", "--enable-source-maps", "/app/server.mjs"]

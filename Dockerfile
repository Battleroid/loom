# Runtime image: loom-server with the canvas bundle embedded.
# The sync sidecar has its own image (sync/Dockerfile).

# Stage 1: the canvas bundle. packages/docschema is a source dependency of the
# canvas, so it sits at the same relative path as in the repo.
FROM node:24.22.3-alpine3.24 AS web
WORKDIR /src
COPY packages ./packages
WORKDIR /src/web/canvas
COPY web/canvas/package.json web/canvas/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/canvas ./
# build.mjs writes ../../internal/web/static/canvas/.
RUN node build.mjs

# Stage 2: the Go binary. Static files are embedded, so CGO stays off.
FROM golang:1.27.4-alpine3.24 AS build
ARG VERSION=dev
ARG COMMIT=unknown
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-buildvcs=false
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/internal/web/static/canvas ./internal/web/static/canvas
RUN --mount=type=cache,target=/root/.cache/go-build --mount=type=cache,target=/go/pkg/mod \
    go build -trimpath -ldflags "-s -w -X github.com/Battleroid/loom/internal/version.Version=${VERSION} -X github.com/Battleroid/loom/internal/version.Commit=${COMMIT}" -o /out/loom-server ./cmd/loom-server

FROM alpine:3.24.4
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -S -g 10001 loom && adduser -S -D -H -u 10001 -G loom loom \
 && mkdir /data && chown 10001:10001 /data
COPY --from=build /out/loom-server /usr/local/bin/loom-server
ENV LOOM_DATA_DIR=/data LOOM_LISTEN=:8080 LOOM_INTERNAL_LISTEN=:8081
USER 10001:10001
VOLUME /data
EXPOSE 8080 8081
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s CMD ["loom-server","healthcheck"]
ENTRYPOINT ["loom-server"]
CMD ["serve"]

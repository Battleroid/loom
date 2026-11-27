# Toolchain image for make test-go/fmt/tidy/go. Not the runtime image (see /Dockerfile).
# build-base gives cgo, which `go test -race` needs.
FROM golang:1.27.4-alpine3.24
RUN apk add --no-cache build-base git
ENV CGO_ENABLED=1 GOTOOLCHAIN=local

# One image for every Pulse service: the container's command picks the program.
FROM golang:1.27.1-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -o /out/ \
    -ldflags "-s -w -X github.com/dev-marker/pulse/internal/platform/telemetry.Version=${VERSION}" \
    ./cmd/...

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ /usr/local/bin/
# The nonroot user, by its number, so Kubernetes can tell it isn't root.
USER 65532:65532

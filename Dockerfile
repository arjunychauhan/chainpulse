# syntax=docker/dockerfile:1

# Build on the host's platform and cross-compile, which is much faster than
# emulating the target.
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

ARG TARGETOS TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build \
    -trimpath \
    -ldflags="-s -w -X main.version=${VERSION}" \
    -o /out/chainpulse ./cmd/chainpulse

# distroless/static has CA certificates for HTTPS endpoints and no shell. The
# nonroot tag runs as UID 65532.
FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /out/chainpulse /usr/local/bin/chainpulse

# watch listens here when given --metrics-addr :9184.
EXPOSE 9184

ENTRYPOINT ["/usr/local/bin/chainpulse"]
CMD ["--help"]

# syntax=docker/dockerfile:1.7

# Build stage runs on the native build platform; GOOS/GOARCH come from buildx,
# so one Dockerfile produces linux/amd64 and linux/arm64 without emulation.
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH}
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/pxeboot ./cmd/pxeboot

FROM alpine:3.21
LABEL org.opencontainers.image.title="pxeboot" \
      org.opencontainers.image.description="Self-hosted PXE boot server for Linux and Windows, with a web console" \
      org.opencontainers.image.source="https://github.com/jas0n0ss/pxeboot" \
      org.opencontainers.image.licenses="MIT"
RUN apk add --no-cache ca-certificates tzdata wget
COPY --from=build /out/pxeboot /usr/local/bin/pxeboot
WORKDIR /data
COPY configs/pxeboot.yaml /data/pxeboot.yaml
RUN mkdir -p /data/data /data/assets
# Ports 67/69 are privileged. In host-network mode the container needs to keep
# root (or CAP_NET_BIND_SERVICE) to receive PXE broadcasts.
EXPOSE 8080 67/udp 69/udp
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/api/status >/dev/null || exit 1
ENTRYPOINT ["pxeboot"]
CMD ["serve", "--config", "/data/pxeboot.yaml"]

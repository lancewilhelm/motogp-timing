# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27

# -------------------------------
# Stage 1: Compile a static Go binary with the web UI embedded
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH
ARG APP_VERSION=dev
WORKDIR /src

RUN apk add --no-cache ca-certificates

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags="-s -w -X main.version=${APP_VERSION}" \
    -o /out/motogp-timing ./cmd/motogp-timing

RUN mkdir -p /rootfs/data /rootfs/tmp && chmod 1777 /rootfs/tmp

# -------------------------------
# Stage 2: Minimal scratch runtime
FROM scratch

LABEL org.opencontainers.image.title="MotoGP Timing" \
      org.opencontainers.image.description="Self-hosted MotoGP lap time and session analysis dashboard" \
      org.opencontainers.image.source="https://github.com/lancewilhelm/motogp-timing" \
      org.opencontainers.image.licenses="MIT"

COPY --from=go-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=go-builder /rootfs/data /data
COPY --from=go-builder /rootfs/tmp /tmp
COPY --from=go-builder /out/motogp-timing /usr/local/bin/motogp-timing

# GOGC trades memory for less garbage collection. Go's own default is 100.
ENV MOTOGP_TIMING_BIND=0.0.0.0:8787 \
    MOTOGP_TIMING_DATA_DIR=/data \
    GOGC=400

VOLUME ["/data"]
EXPOSE 8787

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD ["/usr/local/bin/motogp-timing", "healthcheck"]

ENTRYPOINT ["/usr/local/bin/motogp-timing"]
CMD ["serve"]

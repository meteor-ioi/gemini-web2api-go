# ─── Build stage ─────────────────────────────────────────────────────────────
FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

ARG TARGETARCH

RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH:-amd64} go build \
    -ldflags="-s -w" \
    -trimpath \
    -o /out/mcp-sidecar ./mcp-sidecar

# ─── Runtime stage ───────────────────────────────────────────────────────────
FROM --platform=$BUILDPLATFORM alpine:3.20 AS prepare
RUN mkdir -p /out/media_cache && chown -R 65532:65532 /out/media_cache

FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=prepare --chown=65532:65532 /out/media_cache /media_cache
WORKDIR /app
COPY --from=builder /out/mcp-sidecar /app/mcp-sidecar

USER nonroot:nonroot

EXPOSE 8084

ENTRYPOINT ["/app/mcp-sidecar"]
CMD ["-port", "8084", "-upstream", "http://gemini-web2api:8083", "-media-dir", "/media_cache"]

# syntax=docker/dockerfile:1

# ---- build ----
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
# modernc.org/sqlite is pure Go, so the binary is fully static.
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath \
      -ldflags="-s -w -X circuitwb/internal/server.Version=${VERSION}" \
      -o /out/circuitwb ./cmd/circuitwb
# Data directory owned by the distroless "nonroot" user (65532) so a fresh
# named volume mounted at /data is writable.
RUN mkdir -p /out/data && chown 65532:65532 /out/data

# ---- runtime ----
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/circuitwb /circuitwb
COPY --from=build --chown=65532:65532 /out/data /data
ENV CIRCUITWB_ADDR=:8080 \
    CIRCUITWB_DATA_DIR=/data \
    CIRCUITWB_TRUST_PROXY=true \
    CIRCUITWB_LOG_LEVEL=info
USER 65532:65532
VOLUME ["/data"]
EXPOSE 8080
# No shell in the image: the binary checks /readyz itself.
HEALTHCHECK --interval=15s --timeout=4s --start-period=5s --retries=3 CMD ["/circuitwb", "healthcheck"]
ENTRYPOINT ["/circuitwb"]
CMD ["serve"]

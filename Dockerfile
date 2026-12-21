# Build: static binary (pure-Go SQLite, no CGO), embedded web UI.
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/hop ./cmd/hop

FROM alpine:3.22
# Fixed non-root uid so host ./data volume permissions stay predictable across upgrades.
RUN adduser -D -H -u 10001 hop && mkdir /data && chown hop /data
COPY --from=build /out/hop /usr/local/bin/hop
USER hop
ENV HOP_DATA_DIR=/data HOP_ADDR=:3008
EXPOSE 3008
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:3008/healthz || exit 1
CMD ["hop"]

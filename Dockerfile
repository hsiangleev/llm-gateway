# syntax=docker/dockerfile:1

FROM node:24-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM golang:1.26.12-alpine AS go-builder
WORKDIR /src
ENV CGO_ENABLED=0
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web-builder /src/web/dist ./web/dist
ARG VERSION=dev
RUN go build -trimpath -ldflags="-s -w -X llm-gateway/internal/server.Version=${VERSION}" -o /out/gateway ./cmd/gateway

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata wget \
    && addgroup -g 10001 -S app \
    && adduser -u 10001 -S app -G app
WORKDIR /app
COPY --from=go-builder /out/gateway /app/gateway
RUN mkdir -p /data && chown -R app:app /app /data
USER app
ENV DATA_DIR=/data \
    LISTEN_ADDR=:3000 \
    TZ=Asia/Shanghai \
    COOKIE_SECURE=true
EXPOSE 3000
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=3s --start-period=15s --retries=3 \
    CMD wget -qO- http://127.0.0.1:3000/healthz >/dev/null || exit 1
ENTRYPOINT ["/app/gateway"]

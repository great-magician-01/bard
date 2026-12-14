# syntax=docker/dockerfile:1

# ---- 1. 前端构建 ----
FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

# ---- 2. 后端构建（嵌入 web/dist）----
FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/bard-server ./cmd/server \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/bard ./cmd/bard

# ---- 3. 运行镜像 ----
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata \
 && addgroup -g 10001 -S bard \
 && adduser -u 10001 -S -G bard -h /app bard
WORKDIR /app
COPY --from=build /out/bard-server /app/bard-server
COPY --from=build /out/bard /app/bard
RUN mkdir -p /app/data/uploads /app/data/logs && chown -R 10001:10001 /app/data
ENV TZ=Asia/Shanghai \
    APP_HOST=0.0.0.0 \
    APP_PORT=16892 \
    UPLOAD_DIR=/app/data/uploads \
    LOG_DIR=/app/data/logs
EXPOSE 16892
USER 10001
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 \
  CMD wget -qO- "http://127.0.0.1:${APP_PORT}/api/v1/health" || exit 1
ENTRYPOINT ["/app/bard-server"]

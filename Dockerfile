# syntax=docker/dockerfile:1

FROM node:22.23.3-alpine3.24 AS web
WORKDIR /src/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY frontend/ ./
RUN npm run build

FROM golang:1.27.2-alpine3.24 AS build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/readio ./cmd/server

FROM alpine:3.24.2
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S -g 10001 readio \
    && adduser -S -u 10001 -G readio -h /app readio \
    && mkdir -p /data /app/web \
    && chown -R readio:readio /data /app
WORKDIR /app
COPY --from=build /out/readio /app/readio
COPY --from=web /src/frontend/dist/ /app/web/
ENV HTTP_ADDR=:8080 \
    STATIC_DIR=/app/web \
    SQLITE_PATH=/data/readio.db
EXPOSE 8080
USER readio
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8080/api/ready || exit 1
ENTRYPOINT ["/app/readio"]

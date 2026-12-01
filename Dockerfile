FROM node:24-alpine AS frontend

WORKDIR /web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ .
RUN npm run build

FROM golang:1.26-alpine AS builder

ARG TARGETARCH
ARG VERSION=dev

WORKDIR /app
COPY src/go.mod src/go.sum ./
RUN go mod download

COPY src/ .
COPY --from=frontend /src/dist ./dist

RUN CGO_ENABLED=0 GOOS=linux GOARCH=${TARGETARCH} go build -ldflags="-s -w -X main.Version=${VERSION}" -trimpath -o hubproxy .

FROM alpine

RUN adduser -D -H -u 10001 hubproxy

WORKDIR /app

COPY --from=builder /app/hubproxy .
COPY --from=builder /app/config.toml .

USER hubproxy

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:5000/ready || exit 1

CMD ["./hubproxy"]

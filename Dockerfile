# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder

ARG TARGETARCH
ARG TAILWIND_VERSION=v4.1.4

RUN apk add --no-cache curl ca-certificates libstdc++ libgcc

WORKDIR /app

COPY go.mod go.sum ./
RUN go mod download

# Download Tailwind CSS standalone CLI for the target architecture (no Node.js)
RUN case "${TARGETARCH}" in \
      "arm64") TW_ARCH="arm64" ;; \
      *) TW_ARCH="x64" ;; \
    esac && \
    curl -fsSL "https://github.com/tailwindlabs/tailwindcss/releases/download/${TAILWIND_VERSION}/tailwindcss-linux-${TW_ARCH}-musl" -o /usr/local/bin/tailwindcss && \
    chmod +x /usr/local/bin/tailwindcss

COPY . .

RUN tailwindcss -i web/static/css/input.css -o web/static/css/output.css --minify
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/gohunt ./cmd/gohunt

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -u 10001 appuser

WORKDIR /app

COPY --from=builder /out/gohunt /app/gohunt
COPY --from=builder /app/web/static /app/web/static

USER appuser

EXPOSE 8080

ENTRYPOINT ["/app/gohunt"]

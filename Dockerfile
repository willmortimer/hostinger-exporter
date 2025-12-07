# Build stage
FROM golang:1.25-alpine AS build

WORKDIR /src

# Arguments for version info (can be passed via --build-arg)
ARG VERSION=dev
ARG COMMIT=none
ARG DATE=unknown

# Pre-cache Go modules
COPY go.mod go.sum ./
RUN go mod download

# Copy source
COPY . .

# Build static-ish binary
# -trimpath: remove file system paths from executable
# -s -w: strip symbol table and debug info (smaller binary)
# -X ...: inject version info
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
  -o hostinger-vps-exporter .

# Runtime stage
FROM alpine:3.20

# Install CA certificates for HTTPS to Hostinger API
RUN apk add --no-cache ca-certificates && update-ca-certificates

# Non-root user
RUN adduser -D -g '' exporter

USER exporter

WORKDIR /app

COPY --from=build /src/hostinger-vps-exporter .

EXPOSE 9100

# Optional: healthcheck
HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
  CMD wget -qO- http://localhost:9100/metrics || exit 1

ENTRYPOINT ["./hostinger-vps-exporter"]

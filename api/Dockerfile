# API Dockerfile for CallSign
FROM golang:alpine AS builder

# Install build dependencies
RUN apk add --no-cache git gcc musl-dev

WORKDIR /app

# Copy go mod files
COPY go.mod go.sum ./
RUN go mod download

# Copy source code
COPY . .

# Build the application
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o callsign-api .

# -----------------------------------
# Runtime image
# -----------------------------------
# 3.19 reached end of life in Nov 2025; 3.22 is supported until May 2027
FROM alpine:3.22

# Install runtime dependencies
# nftables/ipset/iptables: the IP sentry programs the host firewall
# (needs cap_add: NET_ADMIN and SENTRY_BACKEND=nft or ipset)
# ghostscript (+ fonts): renders documents into faxes and their previews
# ffmpeg: turns uploaded music, recordings and prompts into what calls play
# postgresql17-client: pg_dump for system backups (dumps older servers too)
RUN apk add --no-cache ca-certificates tzdata wget nftables ipset iptables ip6tables \
    ghostscript ghostscript-fonts ffmpeg postgresql17-client

WORKDIR /app

# Copy binary from builder
COPY --from=builder /app/callsign-api .

# Create directories for storage
RUN mkdir -p /var/lib/callsign/recordings \
    /var/lib/callsign/voicemail \
    /var/lib/callsign/fax \
    /var/lib/callsign/audio \
    /var/lib/callsign/backups

# Expose API port
EXPOSE 8080

# Health check
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget --no-verbose --tries=1 --spider "http://127.0.0.1:8080/api/health?waiting=ok" || exit 1

# Run the API
CMD ["./callsign-api"]

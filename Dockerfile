# Build container
FROM golang:1.26 AS builder

WORKDIR /build
COPY go.mod go.sum ./

RUN go mod download && go mod verify

COPY . .

RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    go build \
    -ldflags="-w -s" \
    -trimpath \
    -o patreon-proxy cmd/patreon-proxy/main.go

# Production container
FROM alpine:3.25

RUN apk --no-cache upgrade

WORKDIR /app

COPY --from=builder /build/patreon-proxy /app/patreon-proxy

RUN adduser -D -u 1000 appuser
USER 1000

EXPOSE 8080

CMD ["/app/patreon-proxy"]

# Build container
FROM golang:1.25.3 AS builder

RUN apt-get update && apt-get upgrade -y && apt-get install -y ca-certificates git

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
FROM alpine:latest

RUN apk --no-cache add ca-certificates

WORKDIR /app

COPY --from=builder /build/patreon-proxy /app/patreon-proxy

RUN adduser -D -u 1000 appuser
USER appuser

EXPOSE 8080

CMD ["/app/patreon-proxy"]

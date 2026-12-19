# Stage 1: Build do binário Go puro (sem CGO)
FROM golang:1.24-alpine AS builder

WORKDIR /app
COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /cosmic-post-hub ./cmd/server

# Stage 2: Imagem final ultraleve (~25 MB)
FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app

COPY --from=builder /cosmic-post-hub /app/cosmic-post-hub
RUN mkdir -p /data/media

EXPOSE 8080
ENTRYPOINT ["/app/cosmic-post-hub"]

# Build stage
FROM golang:1.25.5-alpine AS builder

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o api ./cmd/api

# Runtime stage
FROM alpine:3.20

WORKDIR /app
COPY --from=builder /app/api .

# env for DB etc will come from docker-compose
EXPOSE 8080

CMD ["./api"]

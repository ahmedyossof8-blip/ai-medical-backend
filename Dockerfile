FROM golang:alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/medical-ai-api ./cmd/api

FROM alpine:3.21

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S appgroup \
    && adduser -S appuser -G appgroup

WORKDIR /app

COPY --from=builder /out/medical-ai-api /app/medical-ai-api
RUN mkdir -p /app/uploads /tmp/uploads && chown -R appuser:appgroup /app /tmp/uploads

USER appuser

EXPOSE 8080

CMD ["/app/medical-ai-api"]

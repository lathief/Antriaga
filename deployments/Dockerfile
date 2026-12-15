# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder
WORKDIR /src

RUN apk add --no-cache ca-certificates tzdata

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/admin ./cmd/admin \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/maintenance ./cmd/maintenance \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mock-mailer ./examples/mock-mailer \
    && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/mock-webhook ./examples/mock-webhook

FROM migrate/migrate:v4.18.2 AS migrator
COPY migrations /migrations
ENTRYPOINT ["/bin/sh", "-ec", "if [ -z \"$MYSQL_MIGRATION_URL\" ]; then echo 'MYSQL_MIGRATION_URL is required' >&2; exit 1; fi; exec /migrate -path /migrations -database \"$MYSQL_MIGRATION_URL\" \"$@\"", "--"]
CMD ["up"]

FROM alpine:3.21 AS runtime
RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S antriaga \
    && adduser -S -G antriaga antriaga

WORKDIR /app
COPY --from=builder /out/api /app/api
COPY --from=builder /out/admin /app/admin
COPY --from=builder /out/worker /app/worker
COPY --from=builder /out/maintenance /app/maintenance
COPY --from=builder /out/mock-mailer /app/mock-mailer
COPY --from=builder /out/mock-webhook /app/mock-webhook

USER antriaga
EXPOSE 8080
CMD ["/app/api"]

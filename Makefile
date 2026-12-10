.PHONY: fmt vet test test-race test-integration build check up down logs migrate-up migrate-down seed

COMPOSE := docker compose -f deployments/docker-compose.yml

fmt:
	gofmt -s -w .

vet:
	go vet ./...

test:
	go test ./... -count=1

test-race:
	go test -race ./... -count=1

test-integration:
	go test -tags=integration ./tests/integration/... -v -count=1

build:
	go build -trimpath -o bin/api ./cmd/api
	go build -trimpath -o bin/admin ./cmd/admin

check: vet test test-race build

up:
	$(COMPOSE) up -d --build

down:
	$(COMPOSE) down

logs:
	$(COMPOSE) logs -f

migrate-up:
	$(COMPOSE) run --rm migrate up

migrate-down:
	$(COMPOSE) run --rm migrate down 1

seed:
	$(COMPOSE) run --rm api /app/admin seed

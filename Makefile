.PHONY: fmt vet test test-race test-integration swagger swag-check build check up down logs migrate-up migrate-down seed demo-crash bench backup-restore-test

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

swagger:
	go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g cmd/api/main.go -d ./ --parseInternal -o ./docs

swag-check: swagger
	git diff --exit-code docs/docs.go docs/swagger.json docs/swagger.yaml

build:
	go build -trimpath -o bin/api ./cmd/api
	go build -trimpath -o bin/admin ./cmd/admin
	go build -trimpath -o bin/worker ./cmd/worker
	go build -trimpath -o bin/maintenance ./cmd/maintenance
	go build -trimpath -o bin/mock-mailer ./examples/mock-mailer
	go build -trimpath -o bin/mock-webhook ./examples/mock-webhook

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
	$(COMPOSE) run --rm --no-deps api /app/admin seed

demo-crash:
	powershell -ExecutionPolicy Bypass -File scripts/demo-crash.ps1 -Teardown

bench:
	powershell -ExecutionPolicy Bypass -File scripts/bench.ps1 -Teardown

backup-restore-test:
	powershell -ExecutionPolicy Bypass -File scripts/backup-restore-test.ps1

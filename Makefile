.PHONY: fmt vet test test-race build check

fmt:
	gofmt -s -w .

vet:
	go vet ./...

test:
	go test ./... -count=1

test-race:
	go test -race ./... -count=1

build:
	go build -trimpath -o bin/api ./cmd/api

check: vet test test-race build

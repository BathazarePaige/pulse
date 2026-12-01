.PHONY: up down proto test test-race

up:
	docker compose up -d --wait

down:
	docker compose down -v

proto:
	buf lint
	buf generate

run-%:
	go build -o bin/$* ./cmd/$*
	exec bin/$*

test:
	go test ./...

test-race:
	go test -race ./...

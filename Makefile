.PHONY: up down proto sqlc migrate test test-race

up:
	docker compose up -d --wait

down:
	docker compose down -v

proto:
	buf lint
	buf generate

sqlc:
	sqlc generate

migrate:
	go run ./cmd/migrate identity notify monitor billing entitlements metering

as ?= app

psql-%:
	docker compose exec postgres psql -U $*_$(as) -d $* $(if $(sql),-c "$(sql)")

run-%:
	go build -o bin/$* ./cmd/$*
	exec bin/$*

test:
	go test ./...

test-race:
	go test -race ./...

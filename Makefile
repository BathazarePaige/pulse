.PHONY: up down proto sqlc openapi migrate test test-race load

up:
	docker compose up -d --wait

down:
	docker compose down -v

proto:
	buf lint
	buf generate

sqlc:
	sqlc generate

openapi:
	oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml
	oapi-codegen -config api/client.yaml api/openapi.yaml

migrate:
	go run ./cmd/migrate identity notify monitor billing entitlements metering audit analytics admin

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

# The load test, in k6's own container: RATES=100,200 HOLD=30 NOISY=20 make load
load:
	@echo "load: steps of $${RATES:-100} a second, $${HOLD:-30} seconds each"
	@docker compose --progress quiet run --rm -e RATES -e HOLD -e NOISY k6 run -q --log-output none pulse.js

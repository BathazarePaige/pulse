.PHONY: up down proto sqlc openapi migrate test test-race load image cluster deploy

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

# One image for every service, tagged with the release: make image VERSION=v2
image:
	$(if $(VERSION),,$(error VERSION is the release, as in VERSION=v2))
	docker build -q --build-arg VERSION=$(VERSION) -t pulse:$(VERSION) .

# A cluster on this laptop, on the same Docker network as the stores.
cluster:
	kind create cluster --config deploy/cluster/kind.yaml
	docker network connect pulse_default pulse-control-plane

# The release at a version: its image handed to the cluster, then every service.
deploy:
	$(if $(VERSION),,$(error VERSION is the release, as in VERSION=v2))
	kind load docker-image pulse:$(VERSION) --name pulse
	helm upgrade --install pulse deploy/pulse -f deploy/pulse/values-dev.yaml --set image.tag=$(VERSION)

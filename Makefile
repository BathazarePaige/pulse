.PHONY: up down proto sqlc openapi migrate test test-race load image cluster deploy \
	backup restore drill ci lint breaking generated contract chart flags vet vulns tools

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
	go run ./cmd/migrate identity notify monitor billing entitlements metering audit analytics admin \
		identity_keys notify_keys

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

# Every Postgres database, the keys apart, into tmp/backups/<time>/.
backup:
	@sh ops/backup.sh

# Every database back from a backup: the newest, or at=<its name>.
restore:
	@sh ops/restore.sh $(at)

# The newest backup restored into a Postgres of its own, and checked.
drill:
	@sh ops/drill.sh

# The release a change is compared with. Here, each episode's branch is one.
# In a real repository it's the newest release tag.
RELEASED ?= ep33

# What a pull request must pass, the same here and on GitHub.
ci:
	@sh ops/ci.sh

lint:
	buf lint

breaking:
	buf breaking --against '.git#ref=$(RELEASED)'

generated:
	sh ops/generated.sh

contract:
	@mkdir -p tmp
	git show $(RELEASED):api/openapi.yaml > tmp/released.yaml
	go run ./tools/compat tmp/released.yaml api/openapi.yaml

chart:
	helm lint --quiet deploy/pulse -f deploy/pulse/values-dev.yaml --set image.tag=ci
	helm template pulse deploy/pulse -f deploy/pulse/values-dev.yaml --set image.tag=ci > /dev/null

flags:
	sh ops/flags.sh

vet:
	go vet ./...

# Known vulnerabilities in what we call, from Go's database: it needs the internet.
vulns:
	govulncheck ./...

# The tools CI needs, at the versions this repository is made with.
PROTOBUF = $(shell go list -m -f '{{.Version}}' google.golang.org/protobuf | tr -d v)
tools:
	go install github.com/bufbuild/buf/cmd/buf@v1.75.0
	go install google.golang.org/protobuf/cmd/protoc-gen-go@v$(PROTOBUF)
	go install connectrpc.com/connect/cmd/protoc-gen-connect-go@v1.21.1
	go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1
	go install github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0
	go install golang.org/x/vuln/cmd/govulncheck@v1.10.0

.PHONY: up up-dev up-obs down down-dev logs test test-integration lint loadtest build migrate migrate-status migrate-down seed mock-keys up-mock up-dev-mock down-mock simulator perf perf-soak

up:
	docker compose up -d --build

up-dev:
	docker compose -f docker-compose.yml -f docker-compose.dev.yml up -d --build

up-obs:
	docker compose --profile observability up -d --build

down:
	docker compose --profile observability --profile loadtest down -v

down-dev:
	docker compose -f docker-compose.yml -f docker-compose.dev.yml down -v

logs:
	docker compose logs -f api worker

# Leak, latency and spike check on a throwaway stack (test/perf/perf_check.sh).
perf:
	test/perf/perf_check.sh

# Slow leaks: make perf-soak MINUTES=30
perf-soak:
	test/perf/perf_check.sh soak $(or $(MINUTES),10)

build:
	go build ./...

test:
	go test -race -coverprofile=coverage.out ./internal/...

test-integration:
	go test -v -tags=integration ./test/integration/...

lint:
	golangci-lint run ./...

loadtest:
	docker compose --profile loadtest run --rm k6

# Database. `up` also runs migrate automatically before api and worker start.
# --build: the migrations are baked into the image, so an old image misses new files.
migrate:
	docker compose run --build --rm migrate up

migrate-status:
	docker compose run --build --rm migrate status

migrate-down:
	docker compose run --build --rm migrate down

seed:
	docker compose --profile seed run --build --rm seed

# Throwaway RSA pair for the DOKU mock. World-readable because the containers
# run as another user; never use these keys with the real DOKU.
mock-keys: .mock/doku/doku_qris_public.pem

.mock/doku/doku_qris_public.pem:
	mkdir -p .mock/doku
	openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:2048 -out .mock/doku/doku_qris_private.pem
	openssl pkey -in .mock/doku/doku_qris_private.pem -pubout -out $@
	chmod 644 .mock/doku/*.pem

up-mock: mock-keys
	docker compose -f docker-compose.yml -f docker-compose.mock.yml up -d --build

# Live reload against the DOKU mock: no real vendor credentials needed.
up-dev-mock: mock-keys
	docker compose -f docker-compose.yml -f docker-compose.dev.yml -f docker-compose.mock.yml up -d --build

down-mock:
	docker compose -f docker-compose.yml -f docker-compose.mock.yml down

# Prints the QRIS simulator URLs of the local DOKU mock (make up-mock first).
simulator:
	@echo "Simulator mandiri: http://127.0.0.1:$${MOCK_DOKU_HOST_PORT:-8090}/__mock/simulator"
	@echo "Dashboard:         http://localhost:$${API_HOST_PORT:-8080}/dashboard (menu Simulator QRIS)"

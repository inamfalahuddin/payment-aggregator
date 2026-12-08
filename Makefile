.PHONY: up up-dev up-obs down down-dev logs test test-integration lint loadtest build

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

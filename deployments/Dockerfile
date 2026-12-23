# syntax=docker/dockerfile:1.7
FROM golang:1.23-alpine AS builder
RUN apk add --no-cache git ca-certificates
WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
# -gcflags on api/worker: no inlining for iasm only (sonic's JIT assembler). Its huge
# generated tables otherwise add ~10 MB per binary; JSON speed is unchanged.
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -gcflags="github.com/cloudwego/iasm/...=-l" -o /out/api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -gcflags="github.com/cloudwego/iasm/...=-l" -o /out/worker ./cmd/worker
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/seed ./cmd/seed
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/mock-doku ./cmd/mock-doku

FROM golang:1.23-alpine AS dev
RUN apk add --no-cache git ca-certificates tzdata \
 && go install github.com/air-verse/air@v1.61.7
WORKDIR /src

FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=builder /out/api /usr/local/bin/api
COPY --from=builder /src/.config.toml /etc/payment-aggregator/config.toml
ENV CONFIG_FILE=/etc/payment-aggregator/config.toml
USER nonroot:nonroot
EXPOSE 8080 6060
ENTRYPOINT ["/usr/local/bin/api"]

FROM gcr.io/distroless/static-debian12:nonroot AS worker
COPY --from=builder /out/worker /usr/local/bin/worker
COPY --from=builder /src/.config.toml /etc/payment-aggregator/config.toml
ENV CONFIG_FILE=/etc/payment-aggregator/config.toml
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/worker"]

# Database tools: migrate (runs migrations/) and seed (dev merchant). Run with docker compose.
FROM gcr.io/distroless/static-debian12:nonroot AS tools
COPY --from=builder /out/migrate /usr/local/bin/migrate
COPY --from=builder /out/seed /usr/local/bin/seed
COPY --from=builder /src/migrations /etc/payment-aggregator/migrations
ENV MIGRATIONS_DIR=/etc/payment-aggregator/migrations
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/migrate"]

# DOKU QRIS mock for local development (docker-compose.mock.yml).
FROM gcr.io/distroless/static-debian12:nonroot AS mock-doku
COPY --from=builder /out/mock-doku /usr/local/bin/mock-doku
USER nonroot:nonroot
EXPOSE 8090
ENTRYPOINT ["/usr/local/bin/mock-doku"]

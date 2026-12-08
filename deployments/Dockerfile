# syntax=docker/dockerfile:1.7
FROM golang:1.23-alpine AS builder
RUN apk add --no-cache git ca-certificates tzdata
WORKDIR /src

COPY go.mod go.sum* ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker

FROM golang:1.23-alpine AS dev
RUN apk add --no-cache git ca-certificates tzdata \
 && go install github.com/air-verse/air@v1.61.7
WORKDIR /src

FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /out/api /usr/local/bin/api
COPY --from=builder /src/.config.toml /etc/payment-aggregator/config.toml
ENV CONFIG_FILE=/etc/payment-aggregator/config.toml
USER nonroot:nonroot
EXPOSE 8080 6060
ENTRYPOINT ["/usr/local/bin/api"]

FROM gcr.io/distroless/static-debian12:nonroot AS worker
COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /out/worker /usr/local/bin/worker
COPY --from=builder /src/.config.toml /etc/payment-aggregator/config.toml
ENV CONFIG_FILE=/etc/payment-aggregator/config.toml
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/worker"]

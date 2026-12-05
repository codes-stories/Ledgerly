.PHONY: up down logs migrate-up migrate-down migrate-version api test tidy

up:
	docker compose up --build

down:
	docker compose down

logs:
	docker compose logs -f api postgres

migrate-up:
	docker compose run --rm migrate

migrate-down:
	docker compose run --rm migrate -path=/migrations -database="postgres://ledgerly:ledgerly_dev_only@postgres:5432/ledgerly?sslmode=disable" down 1

tidy:
	go mod tidy

test:
	go test ./...

api:
	go run ./cmd/api

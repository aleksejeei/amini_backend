.PHONY: run build db-up db-down docker-up docker-down docker-logs tidy

run:
	go run ./cmd/app

build:
	go build -o bin/amini-server ./cmd/app

db-up:
	docker compose up -d postgres

db-down:
	docker compose down

docker-up:
	docker compose up --build -d

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f app

tidy:
	go mod tidy

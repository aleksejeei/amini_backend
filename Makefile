.PHONY: run build db-up db-down tidy

run:
	go run ./cmd/app

build:
	go build -o bin/amini-server ./cmd/app

db-up:
	docker compose up -d postgres

db-down:
	docker compose down

tidy:
	go mod tidy

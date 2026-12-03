.PHONY: run build db-up db-down tidy

run:
	go run ./cmd/amini-server

build:
	go build -o bin/amini-server ./cmd/amini-server

db-up:
	docker compose up -d postgres

db-down:
	docker compose down

tidy:
	go mod tidy

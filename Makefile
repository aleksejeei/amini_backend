.PHONY: run build db-up db-down docker-up docker-up-tls docker-down docker-logs tidy backup restore-test smoke test-integration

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

docker-up-tls:
	docker compose --profile tls up --build -d

docker-down:
	docker compose down

docker-logs:
	docker compose logs -f app

tidy:
	go mod tidy

backup:
	./scripts/backup.sh

restore-test:
	@test -n "$(BACKUP_FILE)" || (echo "Usage: make restore-test BACKUP_FILE=backups/amini-<timestamp>.dump.enc [RESTORE_DB=name]"; exit 2)
	./scripts/restore.sh "$(BACKUP_FILE)" $(if $(RESTORE_DB),"$(RESTORE_DB)",)

smoke:
	./scripts/smoke.sh

test-integration:
	@test -n "$(AMINI_TEST_DATABASE_URL)" || (echo "Set AMINI_TEST_DATABASE_URL to a disposable database whose name contains 'test'"; exit 2)
	go test ./internal/adapters/outbound/postgresstore -run Integration -v

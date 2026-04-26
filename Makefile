-include .env
export

MIGRATIONS_DIR := migrations

.PHONY: dev migrate migrate-down test create-migration

dev:
	go run cmd/gateway/main.go

migrate:
	migrate -path $(MIGRATIONS_DIR) -database "$(DATABASE_URL)" up

migrate-down:
	migrate -path $(MIGRATIONS_DIR) -database "$(DATABASE_URL)" down 1

test:
	go test ./...

create-migration:
	@test -n "$(name)" || (echo "usage: make create-migration name=create_table_name" && exit 1)
	migrate create -ext sql -dir $(MIGRATIONS_DIR) -seq $(name)

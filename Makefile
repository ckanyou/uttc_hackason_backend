.PHONY: run run-mem test test-integration lint db-up

# メモリモード（DB不要・デモデータ入り）で起動
run-mem:
	go run ./cmd/server

# .env を読み込んで起動
run:
	set -a && . ./.env && set +a && go run ./cmd/server

test:
	go vet ./...
	go test -race ./...

db-up:
	docker compose up -d --wait db

test-integration: db-up
	TEST_MYSQL_DSN='root:root@tcp(127.0.0.1:3306)/uttc?parseTime=true&loc=UTC' go test -race -tags integration ./internal/store/mysql/

lint:
	golangci-lint run

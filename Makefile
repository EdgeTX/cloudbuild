.PHONY: test test-postgres lint lint-fix build-server build-worker edgetx-build edgetx-build-install

test:
	go test -v ./...

# Deletes all data in the database POSTGRES_DSN
test-postgres:
	EBUILD_TEST_POSTGRES_DSN="$(POSTGRES_DSN)" go test -v -count=1 -p 1 ./artifactory ./database ./usage

migrate:
	go run cmd/db/main.go -migrate

lint:
	golangci-lint run ./...

lint-fix:
	go mod tidy
	golangci-lint run --fix ./...

build:
	rm -rf ./bin/ebuild
	go build -o ./bin/ebuild -trimpath ./cmd/ebuild

edgetx-build:
	rm -rf ./bin/edgetx-build
	go build -o ./bin/edgetx-build -trimpath ./cmd/edgetx-build/main.go

edgetx-build-install:
	go install -trimpath ./cmd/edgetx-build/main.go

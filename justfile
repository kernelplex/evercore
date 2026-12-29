all: integration-test-setup test

tool:
    go build -o build/evercoregen ./cmd/evercoregen/

sqlc-gen:
    @echo "Generating SQL code..."
    go tool sqlc -f ./sqlite3.yaml generate
    go tool sqlc -f ./postgres.yaml generate

scratch:
    go run scratch/main.go

test:
    go test -count=1 -race -coverprofile=coverage.out ./...

test-cover: test
    go tool cover -html=coverage.out

integration-test-cover: integration-test
    mkdir -p tmp
    go tool cover -html=integration-test-profile.out -o ./tmp/integration-test-coverage.html

integration-test-setup: tool
    build/evercoregen -output-dir=integrationtests/generated/ -output-pkg=generated

integration-test-sqlite: integration-test-setup
    go test -count=1 -race -tags=integration ./evercoresqlite

integration-test-postgres: integration-test-setup
    go test -count=1 -race -tags=integration ./evercorepostgres

integration-test: integration-test-setup
    go test -count=1 -race -tags=integration -coverprofile=integration-test-profile.out ./...

clean:
    rm -f coverage.out

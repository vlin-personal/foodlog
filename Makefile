.PHONY: test run

test:
	go vet ./... && go test ./...

run:
	go run ./cmd/foodlog

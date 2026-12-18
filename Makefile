.PHONY: test run

test:
	go vet ./... && go test -count=1 ./...

run:
	go run ./cmd/foodlog

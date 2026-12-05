GO  ?= go
BIN := bin/bondpricer

# GOAMD64=v1 stops the compiler from fusing x*y+z into FMA instructions, so
# results are bit-identical between this laptop and the container.
export GOAMD64 := v1

.PHONY: run build test bench docker clean

build:
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN) ./cmd/bondpricer

run: build
	./$(BIN) version

# The race detector needs cgo, so tests run with CGO_ENABLED=1.
test:
	@unformatted="$$(gofmt -l cmd src)"; \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	$(GO) vet ./...
	CGO_ENABLED=1 $(GO) test -race ./...

bench:
	$(GO) test ./... -run='^$$' -bench=. -benchmem -count=10 -cpu=1,2,4 | tee bench.txt

docker:
	docker build -t bondpricer:dev .
	docker run --rm bondpricer:dev

clean:
	rm -rf bin

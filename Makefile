GO  ?= go
BIN := bin/bondpricer

# GOAMD64=v1 stops the compiler from fusing x*y+z into FMA instructions, so
# results are bit-identical between this laptop and the container.
export GOAMD64 := v1

.PHONY: run build test bench docker clean ui

build:
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN) ./cmd/bondpricer

# Prices the sample bonds in data/bonds, then exits.
run: build
	./$(BIN) price -bond data/bonds/rbi-gsec-8.83-2023.json -settle 2014-01-30 -clean 100.50
	./$(BIN) price -bond data/bonds/sebi-ncs-example.json -settle 2023-06-15 -yield 8.95
	./$(BIN) price -bond data/bonds/sebi-2016-semiannual.json -settle 2017-03-15 -clean 99.00
	./$(BIN) price -bond data/bonds/sample-amortising.json -settle 2026-03-02 -yield 9.50
	./$(BIN) price -bond data/bonds/sample-callable.json -settle 2025-03-03 -clean 103.25
	./$(BIN) risk -bond data/bonds/sample-callable.json -settle 2025-03-03 -clean 103.25
	./$(BIN) price -bond data/bonds/sebi-ncs-example.json -settle 2025-03-03 -curve data/curves/sample-inr-zero.json
	./$(BIN) explain -bond data/bonds/sebi-ncs-example.json -settle 2024-12-05 -yield 8.12
	./$(BIN) batch -in data/batch/sample-portfolio.csv
	./$(BIN) elasticity -data data/demand/synthetic-demand.json

# The race detector needs cgo, so tests run with CGO_ENABLED=1.
test:
	@unformatted="$$(gofmt -l cmd src)"; \
	if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	$(GO) vet ./...
	CGO_ENABLED=1 $(GO) test -race ./...

# benchstat (pinned; fetched and checksum-verified by the go command, not a
# dependency of this module) turns the 10 runs into medians with 95% intervals.
BENCHSTAT := golang.org/x/perf/cmd/benchstat@v0.0.0-20261117185222-4febdb082b2c

bench:
	$(GO) test ./... -run='^$$' -bench=. -benchmem -count=10 -cpu=1,2,4 | tee bench.txt
	$(GO) run $(BENCHSTAT) bench.txt | tee benchstat.txt

# Builds the image (UI included) and prices the sample portfolio in it.
docker:
	docker build -t bondpricer:dev .
	docker run --rm bondpricer:dev

# Builds the Svelte page into the binary (needs Node/npm) and serves the UI
# on http://127.0.0.1:8080. The CLI and tests never need this.
ui:
	cd ui && npm ci --no-audit --no-fund && npm run build
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BIN) ./cmd/bondpricer
	./$(BIN) serve

clean:
	rm -rf bin src/server/static/app

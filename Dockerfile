# Stage 1: build the Svelte page (ui/) with pinned Node; Vite writes it to
# /src/server/static/app (its outDir is ../src/server/static/app).
FROM node:24.22.2-trixie-slim@sha256:0820eaa85e07d0490446dd01d14707e17e6108a36988cf374899cd057eb3812d AS ui
WORKDIR /ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY ui/ ./
RUN npm run build

# Stage 2: build the static Go binary with the page embedded. Alpine image
# (71 MiB compressed vs 301 MiB for Debian): the binary is static (no cgo),
# so the C library does not matter, and the smaller pull keeps a cold build
# under 3 minutes.
FROM golang:1.27.4-alpine3.24@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY src ./src
COPY --from=ui /src/server/static/app ./src/server/static/app
RUN CGO_ENABLED=0 GOAMD64=v1 go build -trimpath -o /out/bondpricer ./cmd/bondpricer

# Stage 3: just the binary and the data files.
FROM scratch
COPY --from=build /out/bondpricer /bondpricer
COPY data /data
ENTRYPOINT ["/bondpricer"]
# Default: price the sample portfolio and exit. For the UI:
#   docker run --rm -p 8080:8080 bondpricer serve -addr 0.0.0.0:8080 -data /data
CMD ["batch", "-in", "/data/batch/sample-portfolio.csv", "-calendars", "/data/calendars"]

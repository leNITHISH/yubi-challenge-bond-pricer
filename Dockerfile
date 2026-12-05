# Stage 1: build the Svelte page (ui/) with pinned Node; Vite writes it to
# /src/server/static/app (its outDir is ../src/server/static/app).
FROM node:24.22.2-trixie-slim@sha256:0820eaa85e07d0490446dd01d14707e17e6108a36988cf374899cd057eb3812d AS ui
WORKDIR /ui
COPY ui/package.json ui/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY ui/ ./
RUN npm run build

# Stage 2: build the static Go binary with the page embedded.
FROM golang:1.27.4-trixie@sha256:0265811751813d84b20ece57dc7af6c2f9832595c5e8dc3d138f05aca9f9bf28 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY src ./src
COPY --from=ui /src/server/static/app ./src/server/static/app
ENV CGO_ENABLED=0 GOAMD64=v1
RUN go build -trimpath -o /out/bondpricer ./cmd/bondpricer

# Stage 3: just the binary and the data files.
FROM scratch
COPY --from=build /out/bondpricer /bondpricer
COPY data /data
ENTRYPOINT ["/bondpricer"]
# Default: price the sample portfolio and exit. For the UI:
#   docker run --rm -p 8080:8080 bondpricer serve -addr 0.0.0.0:8080 -data /data
CMD ["batch", "-in", "/data/batch/sample-portfolio.csv", "-calendars", "/data/calendars"]

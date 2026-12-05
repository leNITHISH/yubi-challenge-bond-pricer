FROM golang:1.27.4-trixie@sha256:0265811751813d84b20ece57dc7af6c2f9832595c5e8dc3d138f05aca9f9bf28 AS build
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY src ./src
ENV CGO_ENABLED=0 GOAMD64=v1
RUN go build -trimpath -o /out/bondpricer ./cmd/bondpricer

FROM scratch
COPY --from=build /out/bondpricer /bondpricer
ENTRYPOINT ["/bondpricer"]
CMD ["version"]

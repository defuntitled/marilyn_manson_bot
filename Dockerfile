FROM golang:1.24-alpine AS goose-builder
RUN CGO_ENABLED=0 go install -tags='no_clickhouse no_libsql no_mssql no_mysql no_sqlite3 no_vertica no_ydb' github.com/pressly/goose/v3/cmd/goose@v3.24.1

FROM scratch AS migrator
COPY --from=goose-builder /go/bin/goose /goose
COPY --from=goose-builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY migrations/goose/ /migrations/
ENTRYPOINT ["/goose"]

FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY config/*.go ./config/
COPY internal ./internal
COPY pkg ./pkg
RUN CGO_ENABLED=0 go build -o /bin/app ./cmd

FROM scratch AS bot
COPY --from=builder /bin/app /app
COPY config/config.yaml /config.yaml
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
ENTRYPOINT ["/app"]

# Raider

- Before finishing, run:
  - `go test -race ./...`
  - `go vet ./...`
  - `test -z "$(gofmt -l .)"`
  - `go build ./...`
- Do not call external APIs in automated tests or log credentials.

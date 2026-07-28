.PHONY: test build-linux build-windows build-all

test:
	go test ./...

build-linux:
	GOOS=linux GOARCH=amd64 go build -o dist/lvtrans-linux-amd64 ./cmd/lvtrans

build-windows:
	GOOS=windows GOARCH=amd64 go build -o dist/lvtrans-windows-amd64.exe ./cmd/lvtrans

build-all: build-linux build-windows

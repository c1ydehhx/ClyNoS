.PHONY: test build generate

test:
	go test -race -cover ./...
	go vet ./...

build:
	mkdir -p bin
	go build -trimpath -o ./bin/ ./cmd/...

generate:
	mkdir -p .tools/bin
	GOBIN="$(CURDIR)/.tools/bin" go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
	GOBIN="$(CURDIR)/.tools/bin" go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.6.2
	PATH="$(CURDIR)/.tools/bin:$$PATH" protoc -I . --go_out=. --go_opt=module=clynos --go-grpc_out=. --go-grpc_opt=module=clynos api/state/v1/state.proto api/link/v1/link.proto

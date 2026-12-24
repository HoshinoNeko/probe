.PHONY: proto web build-server build-agent build test clean

proto:
	mkdir -p gen
	protoc -I proto --go_out=gen --go_opt=paths=source_relative \
		--go-grpc_out=gen --go-grpc_opt=paths=source_relative \
		proto/probe/v1/probe.proto

web:
	cd web && npm run build
	rm -rf internal/webui/dist
	cp -r web/dist internal/webui/dist

build-server: web
	CGO_ENABLED=0 go build -trimpath -o bin/probe-server ./cmd/server

build-agent:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o bin/probe-agent-linux-amd64 ./cmd/agent
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -o bin/probe-agent-linux-arm64 ./cmd/agent

build: build-server build-agent

test:
	go test -race -v ./...

clean:
	rm -rf bin web/dist

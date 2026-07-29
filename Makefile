.PHONY: proto proto-protoc tidy run build docker-up docker-down podman-up podman-down podman-build quadlet-install quadlet-build quadlet-enable

# Preferred: generate gRPC/protobuf Go code with buf (https://buf.build).
proto:
	buf generate

# Fallback: generate with local protoc + protoc-gen-go + protoc-gen-go-grpc.
proto-protoc:
	protoc \
		--go_out=gen --go_opt=paths=source_relative \
		--go-grpc_out=gen --go-grpc_opt=paths=source_relative,require_unimplemented_servers=false \
		-I proto proto/tsx/v1/history.proto

tidy:
	go mod tidy

build: proto
	go build -o bin/tsx-history ./cmd/server

run: proto
	go run ./cmd/server

docker-up:
	docker compose up --build

docker-down:
	docker compose down -v

podman-up:
	podman-compose -f podman-compose.yml up -d

podman-down:
	podman-compose -f podman-compose.yml down

podman-build:
	podman-compose -v=podman-compose.yml build

quadlet-install:
	mkdir -p ~/.config/containers/systemd
	mkdir -p ~/.config/tsx-history
	cp deploy/quadlet/tsx-history-rootless.container ~/.config/containers/systemd/tsx-history.container
	cp -n .env.podman ~/.config/tsx-history/.env.podman 2>/dev/null || true
	chmod 600 ~/.config/tsx-history/.env.podman
	systemctl --user daemon-reload

quadlet-build:
	podman build --no-cache -f Containerfile -t localhost/tsx-history:latest .

quadlet-enable: quadlet-build
	systemctl --user daemon-reload
	systemctl --user start tsx-history.service


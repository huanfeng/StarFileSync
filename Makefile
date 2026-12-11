.PHONY: test it web build docker tray

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)

test:
	go test ./...

# 集成测试：需要 docker（minio / webdav / samba）
it:
	@set -e; eval "$$(scripts/it-env.sh up)"; \
	trap 'scripts/it-env.sh down' EXIT; \
	go test -tags integration -count=1 ./internal/endpoint/...

web:
	cd web && pnpm install && pnpm build
	find internal/webui/dist -mindepth 1 ! -name .keep -exec rm -rf {} +
	cp -r web/dist/. internal/webui/dist/

build: web
	go build -ldflags "-X main.version=$(VERSION)" -o bin/wfs ./cmd/wfs

docker:
	docker build --build-arg VERSION=$(VERSION) --build-arg HTTP_PROXY --build-arg HTTPS_PROXY --build-arg NO_PROXY -t wind-filesync:dev .

# 桌面托盘（需要 Rust 工具链）；产物 bin/wfs-tray，与 bin/wfs 放同一目录即可
tray:
	cd tray && cargo build --release
	mkdir -p bin
	cp tray/target/release/wfs-tray bin/wfs-tray

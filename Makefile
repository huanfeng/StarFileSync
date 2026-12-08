.PHONY: test it web build docker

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
	go build -o bin/wfs ./cmd/wfs

docker:
	docker build --build-arg HTTP_PROXY --build-arg HTTPS_PROXY --build-arg NO_PROXY -t wind-filesync:dev .

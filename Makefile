.PHONY: test it web build

test:
	go test ./...

# 集成测试：需要 docker（minio / webdav / samba）
it:
	@set -e; eval "$$(scripts/it-env.sh up)"; \
	trap 'scripts/it-env.sh down' EXIT; \
	go test -tags integration -count=1 ./internal/endpoint/...

web:
	cd web && pnpm install && pnpm build
	rm -rf internal/webui/dist/assets
	cp -r web/dist/. internal/webui/dist/

build: web
	go build -o bin/wfs ./cmd/wfs

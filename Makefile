.PHONY: test web build

test:
	go test ./...

web:
	cd web && pnpm install && pnpm build
	rm -rf internal/webui/dist/assets
	cp -r web/dist/. internal/webui/dist/

build: web
	go build -o bin/wfs ./cmd/wfs

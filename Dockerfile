# 前端与程序都在构建机的架构上交叉编译，最终镜像没有 RUN，构建 arm64 无需 QEMU
FROM --platform=$BUILDPLATFORM node:22-alpine AS web
WORKDIR /src/web
# @star/ui 以 git 依赖的形式安装，需要 git
RUN apk add --no-cache git && npm i -g pnpm@10
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build
ARG VERSION=dev
ARG TARGETOS TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 用刚构建的前端替换嵌入目录内容（保留 .keep）
RUN find internal/webui/dist -mindepth 1 ! -name .keep -exec rm -rf {} +
COPY --from=web /src/web/dist/ internal/webui/dist/
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/starfilesync ./cmd/starfilesync && mkdir /out/data

FROM alpine:3.21
# 时区数据已内嵌在程序里；CA 证书由基础镜像自带
COPY --from=build /out/starfilesync /usr/local/bin/starfilesync
COPY --from=build --chown=10001:10001 /out/data /data
ENV STARFILESYNC_IN_DOCKER=1
USER 10001
EXPOSE 8730
VOLUME /data
ENTRYPOINT ["/usr/local/bin/starfilesync"]

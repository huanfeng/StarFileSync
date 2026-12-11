FROM node:22-alpine AS web
WORKDIR /src/web
RUN npm i -g pnpm@10
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm build

FROM golang:1.26-alpine AS build
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
# 用刚构建的前端替换嵌入目录内容（保留 .keep）
RUN find internal/webui/dist -mindepth 1 ! -name .keep -exec rm -rf {} +
COPY --from=web /src/web/dist/ internal/webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/wfs ./cmd/wfs

FROM alpine:3.21
RUN apk add --no-cache tzdata && adduser -D -u 10001 wfs && mkdir /data && chown wfs:wfs /data
COPY --from=build /out/wfs /usr/local/bin/wfs
ENV WFS_IN_DOCKER=1
USER 10001
EXPOSE 8730
VOLUME /data
ENTRYPOINT ["/usr/local/bin/wfs"]

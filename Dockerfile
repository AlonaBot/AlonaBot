# 源码构建使用 Go，组件归档从公开 Release 获取。
FROM --platform=$BUILDPLATFORM golang:1.27 AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG VERSION
RUN : "${VERSION:?VERSION is required}" && \
    go run ./scripts/dist --bundle --version "$VERSION" --out /dist --platforms "$TARGETOS/$TARGETARCH" && \
    mkdir /image && \
    tar -xzf "/dist/alonabot-$VERSION-$TARGETOS-$TARGETARCH.tar.gz" -C /image --strip-components=1

# 运行用户没有 root 权限，无法再装系统包，所以 Agent 的 Shell、技能脚本和 MCP 常用的程序在此预装。
# pip、npm 和 uv 装到 /data/.local，升级镜像后仍保留。
FROM node:26-slim AS runtime
COPY --from=ghcr.io/astral-sh/uv:0.14 /uv /uvx /usr/local/bin/
RUN apt-get update && \
    apt-get install -y --no-install-recommends \
        7zip ca-certificates curl file git iputils-ping jq \
        openssh-client procps python-is-python3 python3-pip python3-venv \
        ripgrep sqlite3 tmux tzdata unzip wget xz-utils zip && \
    rm -rf /var/lib/apt/lists/* /usr/lib/python3*/EXTERNALLY-MANAGED && \
    echo 'prefix=/data/.local' >> /usr/local/lib/node_modules/npm/npmrc && \
    useradd --uid 10001 --user-group --home-dir /data --no-create-home --shell /bin/bash alonabot && \
    install -d -o 10001 -g 10001 /data && \
    ln -s /opt/alonabot/alonabot /usr/local/bin/alonabot
ENV ALONABOT_CONTAINER=1 HOME=/data LANG=C.UTF-8 PATH=$PATH:/data/.local/bin
USER 10001:10001
VOLUME /data
ENTRYPOINT ["/opt/alonabot/alonabot"]
CMD ["run", "--data-dir", "/data"]

# published 消费已验收的发行归档，发布两架构时复用同一批产物。
FROM runtime AS published
COPY --from=distribution /alonabot /opt/alonabot/alonabot
COPY --from=distribution /packages/ /opt/alonabot/packages/
COPY --from=distribution /LICENSE /opt/alonabot/LICENSE
COPY --from=distribution /source.json /opt/alonabot/source.json

FROM runtime AS source
COPY --from=build /image/alonabot /opt/alonabot/alonabot
COPY --from=build /image/packages/ /opt/alonabot/packages/
COPY --from=build /image/LICENSE /opt/alonabot/LICENSE
COPY --from=build /image/source.json /opt/alonabot/source.json

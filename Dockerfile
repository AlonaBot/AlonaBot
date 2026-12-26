# 源码构建使用 Go，组件归档从公开 Release 获取。
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
ENV CGO_ENABLED=0
COPY . .
ARG TARGETOS
ARG TARGETARCH
ARG VERSION
RUN : "${VERSION:?VERSION is required}" && \
    go run ./scripts/dist --bundle --version "$VERSION" --out /dist --platforms "$TARGETOS/$TARGETARCH" && \
    mkdir /image && \
    tar -xzf "/dist/alonabot-$VERSION-$TARGETOS-$TARGETARCH.tar.gz" -C /image --strip-components=1 && \
    mkdir /image/data

# 运行用户没有 root 权限，无法再装系统包，所以 Agent 的 Shell、技能脚本和 MCP 常用的程序在此预装。
# pip、npm 和 uv 装到 /data/.local，升级镜像后仍保留。
FROM node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS runtime
COPY --from=ghcr.io/astral-sh/uv:0.14.0 /uv /uvx /usr/local/bin/
RUN apt-get update && \
    apt-get install -y --no-install-recommends \
        7zip ca-certificates curl ffmpeg file fonts-wqy-microhei g++ gcc git iputils-ping jq make \
        openssh-client poppler-utils procps python-is-python3 python3-dev python3-pip python3-venv \
        ripgrep sqlite3 tmux tzdata unzip wget xz-utils zip && \
    rm -rf /var/lib/apt/lists/* /usr/lib/python3*/EXTERNALLY-MANAGED && \
    echo 'prefix=/data/.local' >> /usr/local/lib/node_modules/npm/npmrc && \
    useradd --uid 10001 --user-group --home-dir /data --no-create-home --shell /bin/bash alonabot
ENV ALONABOT_CONTAINER=1 HOME=/data LANG=C.UTF-8 PATH=$PATH:/data/.local/bin:/
USER 10001:10001
VOLUME /data
ENTRYPOINT ["/alonabot"]
CMD ["run", "--data-dir", "/data"]

# published 消费已验收的发行归档，发布两架构时复用同一批产物。
FROM runtime AS published
COPY --from=distribution /alonabot /alonabot
COPY --from=distribution /packages/ /packages/
COPY --from=distribution /LICENSE /LICENSE
COPY --from=distribution /source.json /source.json
COPY --from=distribution --chown=10001:10001 /data/ /data/

FROM runtime AS source
COPY --from=build /image/alonabot /alonabot
COPY --from=build /image/packages/ /packages/
COPY --from=build --chown=10001:10001 /image/data/ /data/
COPY --from=build /image/LICENSE /LICENSE
COPY --from=build /image/source.json /source.json

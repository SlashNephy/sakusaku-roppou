# syntax=docker/dockerfile:1

# さくさく六法のコンテナイメージ。
# docker buildx build --platform linux/amd64,linux/arm64 --build-arg VERSION=v1.0.0 . のようにビルドする。
# Go のビルドはビルドするマシンのアーキテクチャ ($BUILDPLATFORM) で行い、対象のアーキテクチャへクロスコンパイルする。

FROM --platform=$BUILDPLATFORM golang:1.27.4@sha256:6c84d962396dfb090cedb41e7ec9e9f979888641bb159a317a2bcb11c4f99bd5 AS build
ARG TARGETOS
ARG TARGETARCH
ARG VERSION="(devel)"
WORKDIR /src

# 依存のダウンロードを、ソースの変更とは別のレイヤーにしてキャッシュする。
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY cmd/ cmd/
COPY internal/ internal/
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/sakusaku-roppou ./cmd/sakusaku-roppou

# 実行に要るのは、静的にリンクしたバイナリと CA 証明書 (e-Gov への HTTPS) だけである。
FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/sakusaku-roppou /usr/local/bin/sakusaku-roppou
USER 65532:65532
# MCP (/mcp) と生存確認・準備確認 (/healthz、/readyz)
EXPOSE 8080
# Prometheus のメトリクス (/metrics)
EXPOSE 9090
ENTRYPOINT ["/usr/local/bin/sakusaku-roppou"]

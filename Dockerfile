# syntax=docker/dockerfile:1
FROM node:22-bookworm-slim AS frontend
WORKDIR /src
COPY package.json package-lock.json ./
RUN --mount=type=secret,id=extra_ca,target=/run/secrets/extra_ca \
    if [ -s /run/secrets/extra_ca ]; then NODE_EXTRA_CA_CERTS=/run/secrets/extra_ca npm ci --no-audit --no-fund; else npm ci --no-audit --no-fund; fi
COPY app.js editor.js cm.js md.js frontend_test.mjs ./
RUN node frontend_test.mjs && node_modules/.bin/esbuild app.js --bundle --minify --splitting --format=esm --chunk-names=chunk-[hash] --entry-names=[name] --define:__VUE_OPTIONS_API__=true --define:__VUE_PROD_DEVTOOLS__=false --define:__VUE_PROD_HYDRATION_MISMATCH_DETAILS__=false --outdir=/out

FROM golang:1.27.5-trixie AS build
WORKDIR /src
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates python3 curl libstdc++6 && update-ca-certificates && rm -rf /var/lib/apt/lists/*
ENV SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt
RUN --mount=type=secret,id=extra_ca,target=/run/secrets/extra_ca \
    set -eu; \
    trap 'rm -f /tmp/build-ca.crt /tmp/hugo.tgz' EXIT; \
    CA_FILE="$SSL_CERT_FILE"; \
    if [ -s /run/secrets/extra_ca ]; then \
      cat "$SSL_CERT_FILE" /run/secrets/extra_ca > /tmp/build-ca.crt; \
      CA_FILE=/tmp/build-ca.crt; \
    fi; \
    mkdir -p tools && \
    curl --cacert "$CA_FILE" -fLSs --retry 3 https://github.com/gohugoio/hugo/releases/download/v0.169.0/hugo_extended_0.169.0_linux-amd64.tar.gz -o /tmp/hugo.tgz && \
    echo 'c41672a0725d307758a132bc94a962e59760eb33f9ba08c991b81f9881d6fa7d  /tmp/hugo.tgz' | sha256sum -c - && \
    tar -xzf /tmp/hugo.tgz -C tools hugo && \
    tools/hugo version
COPY go.mod go.sum ./
RUN --mount=type=secret,id=extra_ca,target=/run/secrets/extra_ca \
    set -eu; \
    trap 'rm -f /tmp/build-ca.crt' EXIT; \
    CA_FILE="$SSL_CERT_FILE"; \
    if [ -s /run/secrets/extra_ca ]; then \
      cat "$SSL_CERT_FILE" /run/secrets/extra_ca > /tmp/build-ca.crt; \
      CA_FILE=/tmp/build-ca.crt; \
    fi; \
    SSL_CERT_FILE="$CA_FILE" go mod download && SSL_CERT_FILE="$CA_FILE" go mod verify
COPY *.go *.py ./
COPY web/index.html web/style.css ./web/
COPY --from=frontend /out/ ./web/
COPY testdata ./testdata
ARG VERSION=dev
RUN CGO_ENABLED=0 go test -mod=readonly ./... && CGO_ENABLED=0 go build -mod=readonly -trimpath -ldflags "-X main.buildVersion=${VERSION}" -o wish . && python3 session_test.py && python3 smoke.py

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata libstdc++6 wget && update-ca-certificates && rm -rf /var/lib/apt/lists/* && install -d -m 755 -o 1000 -g 1000 /state
COPY --from=build /src/wish /src/tools/hugo /usr/local/bin/
COPY --from=build /src/testdata/site /opt/sample
COPY --chmod=755 entrypoint.sh /usr/local/bin/
WORKDIR /state
ENV HOME=/tmp HUGO_CACHEDIR=/tmp/hugo-cache SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt SITE_DIR=/state/site DATA_DIR=/state/data PUBLIC_DIR=/state/public RELEASES_DIR=/state/releases HUGO_BINARY=/usr/local/bin/hugo WISH_BIND=0.0.0.0 COOKIE_SECURE=false TRUST_PROXY=false TZ=Asia/Shanghai
USER 1000:1000
EXPOSE 55530
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD wget -qO- http://127.0.0.1:55530/api/health || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]

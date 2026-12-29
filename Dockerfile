FROM node:22-bookworm-slim AS frontend
WORKDIR /src
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY app.js ./
RUN node_modules/.bin/esbuild app.js --bundle --minify --outfile=/out/app.js

FROM golang:1.27.5-trixie AS build
WORKDIR /src
RUN apt-get update && apt-get install -y --no-install-recommends python3 curl libstdc++6 && rm -rf /var/lib/apt/lists/*
RUN mkdir tools && curl -fLSs --retry 3 https://github.com/gohugoio/hugo/releases/download/v0.169.0/hugo_extended_0.169.0_linux-amd64.tar.gz -o /tmp/hugo.tgz && \
    echo 'c41672a0725d307758a132bc94a962e59760eb33f9ba08c991b81f9881d6fa7d  /tmp/hugo.tgz' | sha256sum -c - && \
    tar -xzf /tmp/hugo.tgz -C tools hugo && tools/hugo version
COPY go.mod go.sum ./
RUN go mod download && go mod verify
COPY *.go *.py ./
COPY web/index.html web/style.css ./web/
COPY --from=frontend /out/app.js ./web/app.js
COPY testdata ./testdata
RUN CGO_ENABLED=0 go build -mod=readonly -trimpath -o wish . && python3 session_test.py && python3 smoke.py

FROM debian:trixie-slim
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates tzdata libstdc++6 wget && rm -rf /var/lib/apt/lists/* && install -d -o 1000 -g 1000 /state
COPY --from=build /src/wish /src/tools/hugo /usr/local/bin/
COPY --from=build /src/testdata/site /opt/sample
COPY --chmod=755 entrypoint.sh /usr/local/bin/
WORKDIR /state
ENV HOME=/tmp HUGO_CACHEDIR=/tmp/hugo-cache HUGO_BINARY=/usr/local/bin/hugo WISH_BIND=0.0.0.0 TZ=Asia/Shanghai
USER 1000:1000
EXPOSE 55530
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD wget -qO- http://127.0.0.1:55530/api/health || exit 1
ENTRYPOINT ["/usr/local/bin/entrypoint.sh"]

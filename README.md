# 아기고양이

面向个人 Hugo 博客的 Markdown 编辑器（HugoPanel），使用 Go、Vue、CodeMirror、SQLite 和 Hugo Extended 0.169.0。支持文章暂存、标签、预览、原子版本发布、30 天登录会话，以及本地开发、SSH 隧道和 HTTPS 反向代理部署。

## 环境变量

复制 `.env.example` 为 `.env` 后按环境修改（切勿提交 `.env`、密码、Token、私钥或真实数据库）：

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `PUBLIC_URL` | 空 | 面板对外访问地址（如 `https://panel.example.com`），不含路径/查询参数/锚点。设置后自动加入允许域名。 |
| `COOKIE_SECURE` | `PUBLIC_URL` 为 `https` 时 `true`，否则 `false` | 会话 Cookie 是否设置 `Secure` 属性。HTTPS 反向代理必须设为 `true`；本地 HTTP/SSH 隧道设为 `false`。 |
| `TRUST_PROXY` | `false` | 是否信任反向代理传入的 `X-Forwarded-Host` 与 `X-Forwarded-Proto`。仅当面板仅监听回环或内网并位于可信反代之后时设为 `true`。 |
| `ALLOWED_HOSTS` | 空（回退为本地和 `55531` 隧道地址） | 逗号分隔的允许 `Host` 列表（如 `panel.example.com` 或 `127.0.0.1:55531`）。未匹配返回 `403`。 |
| `SITE_DIR` | `<工作目录>/site` | Hugo 源站目录（容器默认 `/state/site`），启动时校验存在且包含 `content/blog`，并拒绝越界和符号链接逃逸。 |
| `DATA_DIR` | `<工作目录>/data` | SQLite 数据库与会话目录（容器默认 `/state/data`），目录权限 `0700`，数据库文件 `0600`。 |
| `PUBLIC_DIR` | `<工作目录>/public` | 对外静态站点软链入口（容器默认 `/state/public`），发布时原子指向 `RELEASES_DIR/current`。 |
| `RELEASES_DIR` | `<工作目录>/releases` | 版本化发布目录（容器默认 `/state/releases`），保存 `release-<时间戳>/` 与原子软链 `current`。 |
| `HUGO_BINARY` | `tools/hugo` 或 `PATH` 中的 `hugo` | Hugo 可执行文件路径（容器默认 `/usr/local/bin/hugo`），启动时会校验可执行性并运行 `version`。 |
| `WISH_BIND` | `127.0.0.1` | 服务监听地址；Docker 容器内设为 `0.0.0.0`，宿主机端口映射仍建议绑定 `127.0.0.1:55530`。 |

> **安全约束**：所有写接口保留 CSRF 校验（`X-CSRF` 不匹配返回 `401`），并且强制验证请求 `Host`（启用 `TRUST_PROXY=true` 时结合 `X-Forwarded-Host` 和 `X-Forwarded-Proto`）与 `Origin` 完全一致，未允许或协议/主机不匹配返回 `403`。

## 首次启动

### 方式一：本地 / SSH 隧道

下载本仓库的 `compose.yaml`（和可选 `.env.example`），需要 Docker Compose v2：

```sh
sudo install -d -m 755 -o 1000 -g 1000 state
docker compose pull
docker compose up -d --wait
```

从电脑建立隧道 `ssh -N -L 127.0.0.1:55531:127.0.0.1:55530 user@server`，打开 `http://127.0.0.1:55531` 并初始化管理员密码。请勿将初始化入口暴露在公网。

### 方式二：HTTPS 反向代理（Nginx / Caddy）

在 `.env` 中配置：

```env
PUBLIC_URL=https://panel.example.com
COOKIE_SECURE=true
TRUST_PROXY=true
ALLOWED_HOSTS=panel.example.com
```

反向代理需正确转发 `Host`、`X-Forwarded-Host` 和 `X-Forwarded-Proto: https`（Caddy 默认转发这些头；Nginx 示例：`proxy_set_header Host $host; proxy_set_header X-Forwarded-Host $host; proxy_set_header X-Forwarded-Proto $scheme;`）。面板端口建议仅绑定宿主机回环 `127.0.0.1:55530`。

## 版本发布与回滚

每次发布采用原子版本目录，**不会**直接 `rename` 正在被静态 Web 服务读取的 `public` 目录：

```text
RELEASES_DIR/
├── release-20261229-140000-000000001/
├── release-20261229-141000-000000002/
├── release-20261229-142000-000000003/
└── current -> release-20261229-142000-000000003
```

1. 在 `RELEASES_DIR/.stage-*` 临时目录构建 Hugo。
2. 构建成功后校验目标页面 `index.html`。
3. 将完整产物复制到新的 `release-<时间戳>/` 目录（目录 `0755`、文件 `0644`）。
4. 原子更新 `RELEASES_DIR/current` 符号链接（以及 `PUBLIC_DIR` 软链）。
5. 构建或发布失败时自动保留/恢复旧的 `current` 与源 Markdown 文件。
6. 每次成功发布后自动保留最近 **3** 个版本，且永远不会删除当前 `current` 指向的版本。

## 权限策略

- 静态站点与发布目录（`RELEASES_DIR`、`release-*`）：目录 `0755`，普通文件 `0644`，适合只读挂载给 Nginx / Caddy 等 Web 服务。
- 敏感数据目录（`DATA_DIR`）：目录 `0700`，SQLite 数据库（`wish.db` 及其 `-wal`/`-shm`/`-journal`）、会话数据及敏感配置保持 `0600`。
- 切勿将 `DATA_DIR` 或 `.env` 挂载给静态 Web 服务。

## 更新

```sh
docker compose pull && docker compose up -d --wait
```

每次推送到 `main`，GitHub Actions 构建并测试镜像，通过后推送 `latest` 和完整提交 SHA。更新前备份 `state`。回退镜像时设置 `WISH_TAG` 为旧提交完整 SHA 再执行更新命令。

## 开发与验证

```sh
# 语法与配置校验
docker compose config -q
node --test frontend_test.mjs
go vet -mod=readonly ./...
CGO_ENABLED=0 go test -v -mod=readonly ./...

# 完整镜像构建与集成测试（包含 frontend_test.mjs、go test、session_test.py、smoke.py）
docker build -t hugopanel:test .

# 若构建环境位于带自签根证书的 HTTPS 代理后，可通过 BuildKit secret 临时传入根证书（不关闭 TLS 校验，也不会写入最终镜像）：
# docker build --secret id=extra_ca,src=/path/to/root-ca.crt -t hugopanel:test .
```

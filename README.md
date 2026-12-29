# HugoPanel · Wish

面向个人 Hugo 博客的 Markdown 编辑器，使用 Go、Vue、CodeMirror、SQLite 和 Hugo Extended 0.169.0。支持文章暂存、标签、预览、构建和 30 天登录会话。当前版本用于 Linux amd64 测试环境，仅支持回环地址和 SSH 隧道。

## 首次启动

下载本仓库的 compose.yaml，放在独立目录。需要 Docker Compose v2。镜像为 ghcr.io/shannoncheu/hugopanel。若包仍为私有，先通过 docker login ghcr.io 使用具有 read:packages 权限的凭据登录。

```sh
sudo install -d -m 700 -o 1000 -g 1000 state
docker compose pull
docker compose up -d --wait
```

从电脑运行 `ssh -N -L 127.0.0.1:55531:127.0.0.1:55530 user@server`，打开 http://127.0.0.1:55531 并设置管理员密码。请勿将初始化入口暴露在公网。

## 更新

```sh
docker compose pull && docker compose up -d --wait
```

每次推送到 main，GitHub Actions 构建并测试镜像，通过后推送 latest 和完整提交 SHA。更新前备份 state。回退时设置 WISH_TAG 为旧提交的完整 SHA，再执行更新命令。涉及不兼容的数据库变更时还需恢复匹配的备份。

## 数据

- state/data/wish.db 存放账号、会话、草稿及构建记录。
- state/site 为 Hugo 源站。文章目录为 content/blog，文章 URL 为 /p/数字/。
- state/public 为构建结果。三个目录应在同一个可写文件系统，保持上层 state 整体挂载。
- 全新目录会初始化模拟站点。迁移已有 Wish 实例时，先停止旧服务，复制 data、site 和已有的 public，并保持 UID/GID 1000 可写。禁止两个实例同时写入同一份数据。
- 本项目与 Kaiyuan/hugo-panel 数据库不同，不要直接挂载其他面板的生产目录。

## 开发验证

在仓库根目录执行 `docker build -t hugopanel:test .`。构建时使用模拟数据验证会话持久化、文章预览、短链分配、冲突检测和构建失败回退。

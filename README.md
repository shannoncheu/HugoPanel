# 아기고양이 · HugoPanel

<p align="center">
  <img src="docs/desktop.gif" alt="HugoPanel desktop" width="760">
</p>
<p align="center">
  <img src="docs/mobile.gif" alt="HugoPanel mobile" width="260">
</p>

## 这是什么

HugoPanel（界面上叫「아기고양이」）是我给自己的 Hugo 博客写的在线编辑后台。起因很简单：每次想改一个错别字都要打开电脑、拉仓库、改 Markdown、跑 `hugo`、再同步到服务器，太麻烦了。现在打开浏览器（手机也行），改完点「发布」，几秒后线上就是新的。

它不是通用 CMS，只管一件事：**编辑 `content/blog` 里的文章，然后安全地发布成静态站点。** 后端是一个 Go 程序加一个 SQLite 文件，前端是 Vue + CodeMirror，打包进一个 Docker 镜像，内置 Hugo Extended 0.169.0。

界面风格参考了 Notion 的排版和 Obsidian 的深色配色，尽量做得安静、干净。

## 能做什么

**写作**
- CodeMirror 编辑器，Markdown 语法高亮，工具栏覆盖标题、加粗、斜体、删除线、代码、链接、图片、列表、任务、引用、代码块、表格、分割线。
- 标题直接在文章顶部改，不用去翻 front matter；「设为现在」一键把日期改成当前时间。
- 分栏预览：左边写，右边实时渲染。
- 「Hugo 预览」：用真实的 Hugo 和你的主题渲染一遍，看到的就是上线后的样子。
- 专注模式：隐藏侧边栏，只留正文。
- 底部实时显示字数和大概的阅读时间。
- 深色 / 浅色主题，切换时颜色会柔和过渡。

**图片**
- 三种方式插入：工具栏图片按钮、直接粘贴截图、把图片拖进编辑区。
- 支持 PNG、JPEG、GIF、WebP，单张不超过 10 MiB。服务端会检查文件头，扩展名对不上的一律拒绝。
- 图片存到 `SITE_DIR/static/images/年/月/`，文件名随机生成，Markdown 里写的是 `/images/...`，发布后 Hugo 会原样带到线上。
- 面板里预览图片需要登录，未登录访问 `/images/` 返回 401。

**暂存与发布**
- 「暂存」只把内容存进 SQLite 草稿表，不碰磁盘上的 `.md` 文件，也不会触发构建。停止输入 1.7 秒后会自动暂存。
- 「发布」才会写入 Markdown、跑 Hugo、切换线上版本。构建失败时源文件和线上站点都保持原样。
- 多端同时编辑同一篇文章时有版本校验，内容被别处改过会提示冲突，不会静默覆盖。
- 「放弃草稿」恢复到磁盘上的版本；「删除文章」会删除 Markdown 并重新构建，原来的短链编号不会再分配给新文章。

**标签**
- 侧边栏统一管理：新增、重命名、删除。重命名和删除会同步修改所有用到这个标签的文章（包括未发布的草稿），然后整体重建一次，要么全部成功，要么全部回滚。
- 文章里用小弹窗选标签，输入不存在的名字可以直接新建。
- 标签按大小写不敏感去重。

**短链**
- 新建文章时自动分配 `/p/<编号>/`，点一下即可复制。设置了 `PUBLIC_URL` 时，已发布文章旁边会出现「在新窗口打开」的链接。

**版本与回滚**
- 每次发布都会生成一个独立的 `release-<时间戳>/` 目录，默认保留最近 3 个。
- 「构建记录」页可以看到所有构建历史和保留的版本，点「回滚」就能把线上切回去。
- 注意：回滚只切换线上页面，**不会改动文章源文件**。之后再发布任何文章，站点会按当前的源文件重新构建。

**面板自身的在线更新**
- 侧边栏显示面板版本，有新版本时会提示，点开能看到更新了哪些提交，一键更新，失败自动回滚。需要在服务器上装一次更新助手，见下方「[在线更新](#在线更新在面板里点一下)」。

**快捷键**

| 按键 | 作用 |
| --- | --- |
| `Ctrl/⌘ + K` | 打开 / 关闭快速跳转（搜文章、标签、常用操作） |
| `Ctrl/⌘ + S` | 暂存 |
| `Ctrl/⌘ + B` / `I` | 加粗 / 斜体（光标在编辑器里时） |
| `Esc` | 关闭弹窗、菜单、快速跳转 |

**手机端**
- 抽屉式侧边栏，按钮的点击区域都放大过。
- 输入框字号统一 16px，iOS 上点输入框不会自动放大页面。
- 适配刘海屏和底部安全区。

## 快速开始

需要 Docker 和 Docker Compose v2。

```sh
mkdir hugopanel && cd hugopanel
curl -fsSLO https://raw.githubusercontent.com/shannoncheu/HugoPanel/main/compose.yaml
curl -fsSL https://raw.githubusercontent.com/shannoncheu/HugoPanel/main/.env.example -o .env
sudo install -d -m 755 -o 1000 -g 1000 state
docker compose pull
docker compose up -d --wait
```

第一次启动时，如果 `state/` 是空的，容器会放一个示例站点进去（`state/site`）。换成你自己的站点：停掉容器，把 Hugo 站点目录放到 `state/site`（必须有 `content/blog`），再启动。

**方式一：SSH 隧道（推荐先这样用）**

面板默认只监听服务器的 `127.0.0.1:55530`，不对公网开放。在自己电脑上执行：

```sh
ssh -N -L 127.0.0.1:55531:127.0.0.1:55530 user@your-server
```

然后浏览器打开 `http://127.0.0.1:55531`，第一次进入会让你设置管理员密码（至少 12 个字符）。初始化页面不要暴露在公网上。

**方式二：HTTPS 反向代理（Nginx / Caddy）**

`.env` 里改成：

```env
PUBLIC_URL=https://panel.example.com
COOKIE_SECURE=true
TRUST_PROXY=true
ALLOWED_HOSTS=panel.example.com
```

反代需要把 `Host`、`X-Forwarded-Host`、`X-Forwarded-Proto` 传过来。Caddy 默认就会传；Nginx 参考：

```nginx
location / {
    proxy_pass http://127.0.0.1:55530;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    client_max_body_size 12m;   # 图片上传上限 10 MiB
}
```

**静态站点怎么对外**

博客本身由你的 Web 服务器直接提供，指向 `state/releases/current`（或 `state/public`），只读挂载即可。**不要**把 `state/data` 暴露出去，那里面是数据库和会话。

## 环境变量

| 变量 | 默认值 | 说明 |
| --- | --- | --- |
| `PUBLIC_URL` | 空 | 面板的外部地址，例如 `https://panel.example.com`，不能带路径。设置后会自动加入允许的域名。 |
| `COOKIE_SECURE` | `PUBLIC_URL` 是 https 时为 `true` | Cookie 是否带 `Secure`。走 HTTPS 反代必须是 `true`，本地 / SSH 隧道用 `false`。 |
| `TRUST_PROXY` | `false` | 是否信任 `X-Forwarded-Host` / `X-Forwarded-Proto`。只有面板只监听回环或内网、前面确实有可信反代时才打开。 |
| `ALLOWED_HOSTS` | 空（回退到本地和 55531 隧道地址） | 逗号分隔的允许 `Host`，不匹配返回 403。 |
| `SITE_DIR` | `/state/site` | Hugo 源站目录，必须包含 `content/blog`。 |
| `DATA_DIR` | `/state/data` | SQLite 数据库目录，权限 `0700`，数据库文件 `0600`。 |
| `PUBLIC_DIR` | `/state/public` | 指向当前版本的软链入口。 |
| `RELEASES_DIR` | `/state/releases` | 版本目录，里面是 `release-*` 和 `current`。 |
| `HUGO_BINARY` | `/usr/local/bin/hugo` | Hugo 可执行文件，启动时会检查能不能跑。 |
| `WISH_BIND` | 容器内 `0.0.0.0` | 监听地址。宿主机端口映射仍建议绑 `127.0.0.1`。 |
| `WISH_TAG` | `latest` | 镜像标签，回退时填旧提交的完整 SHA。在线更新会自动改写 `.env` 里的这一行。 |
| `UPDATE_REPO` | `shannoncheu/HugoPanel` | 在线更新去哪个 GitHub 仓库查新版本。设成空字符串就关闭在线更新。 |

## 发布是怎么做的

发布从不直接改正在被 Web 服务读取的目录：

```text
state/releases/
├── release-20261229-140000-000000001/
├── release-20261229-141000-000000002/
├── release-20261229-142000-000000003/
└── current -> release-20261229-142000-000000003
```

1. 把站点复制到临时目录 `.stage-*`（尽量用硬链接，很快），把这次改动的文章写进去。
2. 在临时目录里跑 Hugo，检查生成了 `index.html`。
3. 产物放进新的 `release-<时间戳>/`。
4. 原子地把 `current`（和 `PUBLIC_DIR`）指过去。访问者不会看到半成品。
5. 然后才写回源 Markdown 和数据库。任何一步失败，全部还原。
6. 只保留最近 3 个版本，当前正在用的那个永远不删。

同一时间只会有一个构建在跑，Hugo 构建有超时限制。

## 安全

- 单管理员，密码用 bcrypt 保存。连续输错 5 次锁 1 分钟。
- 登录会话保存在 SQLite，有效期 30 天，Cookie 为 `HttpOnly` + `SameSite=Strict`。
- 所有写操作都要校验 CSRF Token（不对返回 401），并且 `Host` 和 `Origin` 必须匹配允许列表（不对返回 403）。
- 所有文件路径都会检查，拒绝 `..` 和指向站点外的符号链接。
- 预览内容会做清理，不会执行文章里的脚本。

## 备份

需要备份的只有 `state/`：`state/site` 是文章和图片，`state/data` 是数据库。

## 更新

每次推送到 `main`，GitHub Actions 会构建镜像并跑完整的集成测试，通过后推送 `latest` 和对应的提交 SHA 标签。服务器上有两种更新方式。

### 在线更新（在面板里点一下）

侧边栏底部显示当前版本号。有新版本时旁边会出现「新版本」标记，点开能看到这次要更新的提交列表，确认后点「立即更新」，面板会显示进度，重启完成后页面自动刷新。

![在线更新](docs/update.gif)

面板容器本身**拿不到** Docker 权限，它只会在 `state/update/request` 里写一行目标版本号。真正干活的是宿主机上的一个小助手，需要在服务器上装一次：

```sh
cd /opt/hugopanel   # 换成 compose.yaml 所在目录
curl -fsSL https://raw.githubusercontent.com/shannoncheu/HugoPanel/main/updater/install.sh -o hugopanel-update.sh
sudo bash hugopanel-update.sh "$PWD"
```

安装脚本会做这些事：

- 把更新脚本放到 `/usr/local/lib/hugopanel/update.sh`，配置写在 `/etc/hugopanel-update.env`。
- 注册 `hugopanel-update.path` 和 `hugopanel-update.service` 两个 systemd 单元。path 单元靠内核文件通知监听请求文件，平时不占 CPU，也不轮询。
- 在 `state/update/` 里写一个 `agent.json`，面板据此判断助手已经装好。

点「立即更新」之后的流程：

1. 面板确认目标版本就是 GitHub 上最近一次构建成功的提交，并且当前没有正在进行的发布，然后写入请求文件。
2. 助手读到请求后立刻删除它，拉取 `ghcr.io/shannoncheu/hugopanel:<完整 SHA>`，并核对镜像里记录的提交号。
3. 备份 `.env` 为 `.env.update-bak`，把 `WISH_TAG` 改成新 SHA，执行 `docker compose up -d --wait`。
4. 新容器通过健康检查就算成功；没通过会自动恢复 `.env` 并启动原来的版本，面板里会提示「已回滚到原版本」。
5. 只保留最近 3 个按 SHA 打标签的镜像，旧的自动清理。

几点说明：

- **性能**：面板只在登录几秒后查一次 GitHub，结果在服务端缓存 10 分钟，没有后台定时任务；更新过程中的进度轮询只读本地文件。整个更新期间面板不可用的时间一般是十几秒，线上博客不受影响。
- **安全**：助手对 `state/` 目录的读写都降权成面板的用户身份执行，不会以 root 跟随面板可以控制的符号链接；请求内容只接受 40 位十六进制的提交号。
- 只有 GitHub Actions 发布的镜像才带版本号。本地自己 `docker build` 的镜像显示为「开发版本」，不能在线更新。
- 第一次使用前，先用下面的手动方式更新到包含在线更新功能的版本，再安装助手。
- 助手脚本本身有改动时，重新执行一遍安装命令即可，已有配置会被覆盖。

排查问题：

```sh
systemctl status hugopanel-update.path   # 助手是否在监听
journalctl -u hugopanel-update -e        # 最近一次更新的详细日志
```

卸载：`sudo bash hugopanel-update.sh --uninstall /opt/hugopanel`。

### 手动更新

```sh
docker compose pull && docker compose up -d --wait
```

用过在线更新之后，`.env` 里的 `WISH_TAG` 会是某个具体的 SHA，手动更新前先改回 `latest`。新版本有问题的话，把 `WISH_TAG` 改成上一个提交的完整 SHA（在线更新前的值保存在 `.env.update-bak` 里），再执行一次上面的命令。

## 开发

```sh
npm ci
node --test frontend_test.mjs
go vet -mod=readonly ./...
CGO_ENABLED=0 go test -mod=readonly ./...
docker compose config -q

# 完整镜像构建（会在构建过程中跑前端测试、Go 测试、session_test.py 和 smoke.py）
docker build -t hugopanel:test .

# 如果构建环境在带自签根证书的 HTTPS 代理后面，用 BuildKit secret 临时传入证书。
# 不会关闭 TLS 校验，证书也不会留在最终镜像里。
docker build --secret id=extra_ca,src=/path/to/root-ca.crt -t hugopanel:test .
```

前端代码在 `app.js`、`editor.js`，CodeMirror 和 markdown-it 分别拆到 `cm.js`、`md.js` 按需加载；样式在 `web/style.css`。

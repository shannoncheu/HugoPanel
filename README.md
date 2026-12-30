# 아기고양이 · HugoPanel

[中文](#中文) · [English](#english) · [한국어](#한국어)

<p align="center">
  <img src="docs/desktop.gif" alt="HugoPanel desktop" width="760">
</p>
<p align="center">
  <img src="docs/mobile.gif" alt="HugoPanel mobile" width="260">
</p>

---

## 中文

### 这是什么

HugoPanel（界面上叫「아기고양이」）是我给自己的 Hugo 博客写的在线编辑后台。起因很简单：每次想改一个错别字都要打开电脑、拉仓库、改 Markdown、跑 `hugo`、再同步到服务器，太麻烦了。现在打开浏览器（手机也行），改完点「发布」，几秒后线上就是新的。

它不是通用 CMS，只管一件事：**编辑 `content/blog` 里的文章，然后安全地发布成静态站点。** 后端是一个 Go 程序加一个 SQLite 文件，前端是 Vue + CodeMirror，打包进一个 Docker 镜像，内置 Hugo Extended 0.169.0。

界面风格参考了 Notion 的排版和 Obsidian 的深色配色，尽量做得安静、干净。

### 能做什么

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

### 快速开始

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

### 环境变量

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
| `WISH_TAG` | `latest` | 镜像标签，回退时填旧提交的完整 SHA。 |

### 发布是怎么做的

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

### 安全

- 单管理员，密码用 bcrypt 保存。连续输错 5 次锁 1 分钟。
- 登录会话保存在 SQLite，有效期 30 天，Cookie 为 `HttpOnly` + `SameSite=Strict`。
- 所有写操作都要校验 CSRF Token（不对返回 401），并且 `Host` 和 `Origin` 必须匹配允许列表（不对返回 403）。
- 所有文件路径都会检查，拒绝 `..` 和指向站点外的符号链接。
- 预览内容会做清理，不会执行文章里的脚本。

### 备份与更新

需要备份的只有 `state/`：`state/site` 是文章和图片，`state/data` 是数据库。

```sh
docker compose pull && docker compose up -d --wait
```

每次推送到 `main`，GitHub Actions 会构建镜像并跑完整的集成测试，通过后推送 `latest` 和对应的提交 SHA 标签。新版本有问题的话，在 `.env` 里把 `WISH_TAG` 改成上一个提交的完整 SHA，再执行一次上面的命令。

### 开发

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

---

## English

### What it is

HugoPanel (the UI calls itself "아기고양이", Korean for "kitten") is the web editor I built for my own Hugo blog. Fixing a single typo used to mean: open the laptop, pull the repo, edit Markdown, run `hugo`, sync to the server. Now I open a browser — phone works too — make the change, hit **Publish**, and the live site updates a few seconds later.

It isn't a general-purpose CMS. It does one thing: **edit the posts in `content/blog` and publish them to a static site safely.** The backend is a single Go binary plus one SQLite file, the frontend is Vue + CodeMirror, and everything ships in one Docker image with Hugo Extended 0.169.0 built in.

The look borrows Notion's typography and Obsidian's dark palette. The goal was quiet and uncluttered.

### Features

**Writing**
- CodeMirror editor with Markdown highlighting. The toolbar covers headings, bold, italic, strikethrough, inline code, links, images, bullet / numbered / task lists, quotes, code blocks, tables and dividers.
- Edit the title right at the top of the post without touching front matter. "Set to now" bumps the date to the current time in one click.
- Split view: write on the left, rendered preview on the right.
- "Hugo preview" renders the page with the real Hugo binary and your theme, so you see exactly what will go live.
- Focus mode hides the sidebar and leaves just the text.
- Live word count and estimated reading time in the footer.
- Light and dark themes, with a soft color fade when switching.

**Images**
- Three ways in: the toolbar button, pasting a screenshot, or dragging a file onto the editor.
- PNG, JPEG, GIF and WebP up to 10 MiB. The server checks the file's magic bytes, not just the extension.
- Files land in `SITE_DIR/static/images/YYYY/MM/` with random names. The Markdown points to `/images/...`, and Hugo copies them to the live site on publish.
- Image previews inside the panel require a session; anonymous requests to `/images/` get a 401.

**Drafts and publishing**
- **Save** only writes to a drafts table in SQLite. The `.md` file on disk is untouched and nothing gets built. Autosave kicks in 1.7 s after you stop typing.
- **Publish** writes the Markdown, runs Hugo and switches the live release. If the build fails, both the source file and the live site stay as they were.
- Editing the same post from two devices is guarded by revision checks. If the content changed elsewhere you get a conflict notice instead of a silent overwrite.
- **Discard draft** goes back to the version on disk. **Delete post** removes the Markdown and rebuilds; its shortlink number is never handed out again.

**Tags**
- Managed from the sidebar: add, rename, delete. Rename and delete rewrite every post that uses the tag (unpublished drafts included) and rebuild once. Either everything succeeds or everything rolls back.
- Inside a post, pick tags from a small popover; typing a new name creates it.
- Tags are de-duplicated case-insensitively.

**Shortlinks**
- New posts get `/p/<number>/` automatically; click to copy. With `PUBLIC_URL` set, published posts also get an "open in new tab" link.

**Releases and rollback**
- Every publish produces its own `release-<timestamp>/` directory. The latest 3 are kept.
- The **Build log** page lists build history and retained releases. Click **Roll back** to point the live site at an older one.
- Heads-up: rollback only switches what's served. **It does not touch your source files.** The next time you publish anything, the site is rebuilt from the current sources.

**Keyboard shortcuts**

| Keys | Action |
| --- | --- |
| `Ctrl/⌘ + K` | Open / close the quick switcher (posts, tags, common actions) |
| `Ctrl/⌘ + S` | Save draft |
| `Ctrl/⌘ + B` / `I` | Bold / italic (when the cursor is in the editor) |
| `Esc` | Close dialogs, menus and the quick switcher |

**On phones**
- Drawer-style sidebar and larger tap targets.
- All inputs use 16px text, so iOS doesn't zoom in when you tap a field.
- Respects notches and the home-indicator safe area.

### Getting started

You need Docker and Docker Compose v2.

```sh
mkdir hugopanel && cd hugopanel
curl -fsSLO https://raw.githubusercontent.com/shannoncheu/HugoPanel/main/compose.yaml
curl -fsSL https://raw.githubusercontent.com/shannoncheu/HugoPanel/main/.env.example -o .env
sudo install -d -m 755 -o 1000 -g 1000 state
docker compose pull
docker compose up -d --wait
```

On first start with an empty `state/`, the container drops a sample site into `state/site`. To use your own: stop the container, put your Hugo site in `state/site` (it must contain `content/blog`), and start it again.

**Option 1: SSH tunnel (start here)**

The panel listens on the server's `127.0.0.1:55530` only. From your own machine:

```sh
ssh -N -L 127.0.0.1:55531:127.0.0.1:55530 user@your-server
```

Open `http://127.0.0.1:55531`. The first visit asks you to set the admin password (12 characters minimum). Don't expose the setup page to the internet.

**Option 2: HTTPS reverse proxy (Nginx / Caddy)**

In `.env`:

```env
PUBLIC_URL=https://panel.example.com
COOKIE_SECURE=true
TRUST_PROXY=true
ALLOWED_HOSTS=panel.example.com
```

The proxy has to forward `Host`, `X-Forwarded-Host` and `X-Forwarded-Proto`. Caddy does this out of the box. For Nginx:

```nginx
location / {
    proxy_pass http://127.0.0.1:55530;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    client_max_body_size 12m;   # uploads are capped at 10 MiB
}
```

**Serving the blog itself**

Point your web server at `state/releases/current` (or `state/public`), mounted read-only. **Never** expose `state/data` — that's where the database and sessions live.

### Environment variables

| Variable | Default | Notes |
| --- | --- | --- |
| `PUBLIC_URL` | empty | Public address of the panel, e.g. `https://panel.example.com`, no path. Added to the allowed hosts automatically. |
| `COOKIE_SECURE` | `true` when `PUBLIC_URL` is https | Whether the session cookie is `Secure`. Must be `true` behind HTTPS, `false` for local / SSH tunnel. |
| `TRUST_PROXY` | `false` | Trust `X-Forwarded-Host` / `X-Forwarded-Proto`. Only enable when the panel listens on loopback or a private network behind a proxy you control. |
| `ALLOWED_HOSTS` | empty (falls back to local and port-55531 tunnel addresses) | Comma-separated `Host` allow-list. Anything else gets a 403. |
| `SITE_DIR` | `/state/site` | Hugo source directory, must contain `content/blog`. |
| `DATA_DIR` | `/state/data` | SQLite directory. Mode `0700`, database files `0600`. |
| `PUBLIC_DIR` | `/state/public` | Symlink to the current release. |
| `RELEASES_DIR` | `/state/releases` | Holds `release-*` directories and `current`. |
| `HUGO_BINARY` | `/usr/local/bin/hugo` | Hugo executable, checked at startup. |
| `WISH_BIND` | `0.0.0.0` in the container | Listen address. Keep the host port bound to `127.0.0.1`. |
| `WISH_TAG` | `latest` | Image tag. Set to an older commit's full SHA to roll back. |

### How publishing works

Publishing never edits the directory your web server is reading from:

```text
state/releases/
├── release-20261229-140000-000000001/
├── release-20261229-141000-000000002/
├── release-20261229-142000-000000003/
└── current -> release-20261229-142000-000000003
```

1. Copy the site into a temporary `.stage-*` directory (hard links where possible, so it's fast) and write the changed post into it.
2. Run Hugo there and make sure `index.html` was produced.
3. Move the output into a fresh `release-<timestamp>/`.
4. Atomically repoint `current` (and `PUBLIC_DIR`). Visitors never see a half-built site.
5. Only then write the source Markdown and the database. If any step fails, everything is restored.
6. Keep the latest 3 releases. The one currently live is never deleted.

Only one build runs at a time, and Hugo builds have a timeout.

### Security

- Single admin account, password hashed with bcrypt. Five wrong attempts lock login for a minute.
- Sessions live in SQLite for 30 days. The cookie is `HttpOnly` and `SameSite=Strict`.
- Every write needs a valid CSRF token (401 otherwise), and `Host` / `Origin` must match the allow-list (403 otherwise).
- All file paths are validated. `..` and symlinks that escape the site directory are rejected.
- Previews are sanitized, so scripts inside a post never run in the panel.

### Backups and updates

The only thing to back up is `state/`. `state/site` holds posts and images, and `state/data` holds the database.

```sh
docker compose pull && docker compose up -d --wait
```

Every push to `main` triggers GitHub Actions to build the image and run the full integration suite. If it passes, `latest` and the commit SHA tag are pushed. If a new version misbehaves, set `WISH_TAG` in `.env` to the previous commit's full SHA and run the command again.

### Development

```sh
npm ci
node --test frontend_test.mjs
go vet -mod=readonly ./...
CGO_ENABLED=0 go test -mod=readonly ./...
docker compose config -q

# Full image build (runs the frontend tests, Go tests, session_test.py and smoke.py during the build)
docker build -t hugopanel:test .

# Behind an HTTPS proxy with a self-signed root CA? Pass it as a BuildKit secret.
# TLS verification stays on, and the certificate never ends up in the final image.
docker build --secret id=extra_ca,src=/path/to/root-ca.crt -t hugopanel:test .
```

Frontend logic is in `app.js` and `editor.js`. CodeMirror and markdown-it are split into `cm.js` and `md.js` and loaded on demand. Styles live in `web/style.css`.

---

## 한국어

### 소개

HugoPanel(화면에서는 "아기고양이"라고 나옵니다)은 제 Hugo 블로그를 위해 만든 웹 에디터입니다. 예전에는 오타 하나 고치려고 노트북을 켜고, 저장소를 받고, Markdown을 고치고, `hugo`를 돌리고, 서버에 다시 올려야 했습니다. 지금은 브라우저(휴대폰도 됩니다)에서 고치고 **발행**을 누르면 몇 초 뒤 사이트에 반영됩니다.

범용 CMS는 아닙니다. 하는 일은 딱 하나, **`content/blog` 안의 글을 편집하고 정적 사이트로 안전하게 발행하는 것**입니다. 백엔드는 Go 바이너리 하나와 SQLite 파일 하나, 프론트엔드는 Vue + CodeMirror이고, Hugo Extended 0.169.0이 들어 있는 Docker 이미지 하나로 배포됩니다.

디자인은 Notion의 타이포그래피와 Obsidian의 다크 테마를 참고했습니다. 조용하고 깔끔한 느낌을 목표로 했습니다.

### 기능

**글쓰기**
- Markdown 문법 강조가 되는 CodeMirror 에디터. 툴바에서 제목, 굵게, 기울임, 취소선, 코드, 링크, 이미지, 목록, 체크리스트, 인용, 코드 블록, 표, 구분선을 넣을 수 있습니다.
- 제목은 글 맨 위에서 바로 고칩니다. front matter를 직접 건드릴 필요가 없습니다. "지금으로"를 누르면 날짜가 현재 시각으로 바뀝니다.
- 분할 보기: 왼쪽에서 쓰고 오른쪽에서 바로 렌더링된 결과를 봅니다.
- "Hugo 미리보기"는 실제 Hugo와 사용 중인 테마로 렌더링하기 때문에 발행 후 모습 그대로 확인할 수 있습니다.
- 집중 모드에서는 사이드바를 숨기고 본문만 남깁니다.
- 하단에 글자 수와 예상 읽기 시간이 실시간으로 표시됩니다.
- 라이트 / 다크 테마, 전환할 때 색이 부드럽게 바뀝니다.

**이미지**
- 넣는 방법은 세 가지입니다: 툴바 버튼, 스크린샷 붙여넣기, 에디터로 파일 끌어다 놓기.
- PNG, JPEG, GIF, WebP, 장당 10 MiB까지. 서버에서 확장자뿐 아니라 파일 헤더도 확인합니다.
- 파일은 `SITE_DIR/static/images/연/월/`에 무작위 이름으로 저장되고, Markdown에는 `/images/...` 경로가 들어갑니다. 발행하면 Hugo가 그대로 사이트에 복사합니다.
- 패널 안에서 이미지를 보려면 로그인이 필요합니다. 로그인하지 않고 `/images/`에 접근하면 401이 반환됩니다.

**임시 저장과 발행**
- **임시 저장**은 SQLite의 초안 테이블에만 저장합니다. 디스크의 `.md` 파일은 그대로이고 빌드도 하지 않습니다. 입력을 멈추고 1.7초가 지나면 자동으로 저장됩니다.
- **발행**을 눌러야 Markdown을 쓰고, Hugo를 돌리고, 사이트 버전을 바꿉니다. 빌드가 실패하면 원본 파일과 사이트 모두 이전 상태로 남습니다.
- 여러 기기에서 같은 글을 고치면 버전을 비교합니다. 다른 곳에서 내용이 바뀌었으면 조용히 덮어쓰지 않고 충돌을 알려 줍니다.
- **초안 버리기**는 디스크에 있는 버전으로 되돌립니다. **글 삭제**는 Markdown을 지우고 다시 빌드하며, 그 글의 짧은 링크 번호는 다시 쓰이지 않습니다.

**태그**
- 사이드바에서 추가, 이름 변경, 삭제를 합니다. 이름 변경과 삭제는 그 태그를 쓰는 모든 글(발행 전 초안 포함)을 함께 고치고 한 번에 다시 빌드합니다. 전부 성공하거나 전부 되돌려집니다.
- 글 안에서는 작은 팝오버로 태그를 고르고, 없는 이름을 입력하면 바로 새로 만들어집니다.
- 대소문자만 다른 태그는 하나로 취급합니다.

**짧은 링크**
- 새 글에는 `/p/<번호>/`가 자동으로 붙고, 누르면 복사됩니다. `PUBLIC_URL`을 설정해 두면 발행된 글 옆에 "새 창에서 열기" 링크도 나옵니다.

**버전과 롤백**
- 발행할 때마다 `release-<타임스탬프>/` 디렉터리가 따로 만들어지고, 최근 3개를 보관합니다.
- **빌드 기록** 페이지에서 빌드 이력과 보관 중인 버전을 볼 수 있고, **롤백**을 누르면 사이트를 이전 버전으로 되돌립니다.
- 주의: 롤백은 사이트에 보이는 버전만 바꾸고 **원본 파일은 건드리지 않습니다.** 이후에 어떤 글이든 다시 발행하면 현재 원본을 기준으로 다시 빌드됩니다.

**단축키**

| 키 | 동작 |
| --- | --- |
| `Ctrl/⌘ + K` | 빠른 이동 열기 / 닫기 (글, 태그, 자주 쓰는 동작) |
| `Ctrl/⌘ + S` | 임시 저장 |
| `Ctrl/⌘ + B` / `I` | 굵게 / 기울임 (커서가 에디터에 있을 때) |
| `Esc` | 대화상자, 메뉴, 빠른 이동 닫기 |

**휴대폰에서**
- 서랍식 사이드바, 버튼 터치 영역을 넓혔습니다.
- 입력창 글자 크기를 모두 16px로 맞춰서 iOS에서 입력창을 눌러도 화면이 확대되지 않습니다.
- 노치와 하단 안전 영역을 고려했습니다.

### 시작하기

Docker와 Docker Compose v2가 필요합니다.

```sh
mkdir hugopanel && cd hugopanel
curl -fsSLO https://raw.githubusercontent.com/shannoncheu/HugoPanel/main/compose.yaml
curl -fsSL https://raw.githubusercontent.com/shannoncheu/HugoPanel/main/.env.example -o .env
sudo install -d -m 755 -o 1000 -g 1000 state
docker compose pull
docker compose up -d --wait
```

처음 실행할 때 `state/`가 비어 있으면 컨테이너가 예제 사이트를 `state/site`에 넣어 둡니다. 본인 사이트를 쓰려면 컨테이너를 멈추고 Hugo 사이트를 `state/site`에 넣은 뒤(`content/blog`가 있어야 합니다) 다시 시작하세요.

**방법 1: SSH 터널 (처음에는 이걸 권장)**

패널은 서버의 `127.0.0.1:55530`에서만 열려 있습니다. 내 컴퓨터에서:

```sh
ssh -N -L 127.0.0.1:55531:127.0.0.1:55530 user@your-server
```

`http://127.0.0.1:55531`을 열면 처음에 관리자 비밀번호(12자 이상)를 정하라고 나옵니다. 초기 설정 화면을 인터넷에 노출하지 마세요.

**방법 2: HTTPS 리버스 프록시 (Nginx / Caddy)**

`.env`를 이렇게 바꿉니다:

```env
PUBLIC_URL=https://panel.example.com
COOKIE_SECURE=true
TRUST_PROXY=true
ALLOWED_HOSTS=panel.example.com
```

프록시가 `Host`, `X-Forwarded-Host`, `X-Forwarded-Proto`를 넘겨 줘야 합니다. Caddy는 기본으로 넘깁니다. Nginx 예시:

```nginx
location / {
    proxy_pass http://127.0.0.1:55530;
    proxy_set_header Host $host;
    proxy_set_header X-Forwarded-Host $host;
    proxy_set_header X-Forwarded-Proto $scheme;
    client_max_body_size 12m;   # 이미지 업로드 상한 10 MiB
}
```

**블로그 자체는 어떻게 서비스하나요**

웹 서버가 `state/releases/current`(또는 `state/public`)를 읽기 전용으로 바라보게 하면 됩니다. `state/data`는 데이터베이스와 세션이 들어 있으니 **절대** 외부에 노출하지 마세요.

### 환경 변수

| 변수 | 기본값 | 설명 |
| --- | --- | --- |
| `PUBLIC_URL` | 비어 있음 | 패널의 외부 주소. 예: `https://panel.example.com`, 경로는 넣지 않습니다. 설정하면 허용 호스트에 자동으로 추가됩니다. |
| `COOKIE_SECURE` | `PUBLIC_URL`이 https면 `true` | 세션 쿠키에 `Secure`를 붙일지 여부. HTTPS 프록시 뒤에서는 반드시 `true`, 로컬 / SSH 터널은 `false`. |
| `TRUST_PROXY` | `false` | `X-Forwarded-Host` / `X-Forwarded-Proto`를 믿을지 여부. 패널이 루프백이나 내부망에서만 열려 있고 앞에 믿을 수 있는 프록시가 있을 때만 켜세요. |
| `ALLOWED_HOSTS` | 비어 있음 (로컬과 55531 터널 주소로 대체) | 쉼표로 구분한 허용 `Host` 목록. 맞지 않으면 403. |
| `SITE_DIR` | `/state/site` | Hugo 원본 디렉터리. `content/blog`가 있어야 합니다. |
| `DATA_DIR` | `/state/data` | SQLite 디렉터리. 권한 `0700`, DB 파일 `0600`. |
| `PUBLIC_DIR` | `/state/public` | 현재 버전을 가리키는 심볼릭 링크. |
| `RELEASES_DIR` | `/state/releases` | `release-*` 디렉터리와 `current`가 있는 곳. |
| `HUGO_BINARY` | `/usr/local/bin/hugo` | Hugo 실행 파일. 시작할 때 실행 가능한지 확인합니다. |
| `WISH_BIND` | 컨테이너 안에서 `0.0.0.0` | 수신 주소. 호스트 포트는 계속 `127.0.0.1`에 묶어 두는 것을 권장합니다. |
| `WISH_TAG` | `latest` | 이미지 태그. 되돌릴 때는 이전 커밋의 전체 SHA를 넣습니다. |

### 발행 과정

발행은 웹 서버가 읽고 있는 디렉터리를 직접 고치지 않습니다:

```text
state/releases/
├── release-20261229-140000-000000001/
├── release-20261229-141000-000000002/
├── release-20261229-142000-000000003/
└── current -> release-20261229-142000-000000003
```

1. 사이트를 임시 디렉터리 `.stage-*`로 복사하고(가능하면 하드 링크라서 빠릅니다) 바뀐 글을 써 넣습니다.
2. 거기서 Hugo를 돌리고 `index.html`이 만들어졌는지 확인합니다.
3. 결과물을 새 `release-<타임스탬프>/`로 옮깁니다.
4. `current`(와 `PUBLIC_DIR`)를 원자적으로 새 버전에 연결합니다. 방문자는 만들다 만 사이트를 보지 않습니다.
5. 그다음에야 원본 Markdown과 데이터베이스를 씁니다. 어느 단계든 실패하면 전부 원래대로 돌립니다.
6. 최근 3개 버전만 남기고, 지금 서비스 중인 버전은 절대 지우지 않습니다.

빌드는 한 번에 하나만 돌고, Hugo 빌드에는 시간 제한이 있습니다.

### 보안

- 관리자 계정은 하나이고 비밀번호는 bcrypt로 저장합니다. 5번 틀리면 1분 동안 로그인이 막힙니다.
- 세션은 SQLite에 30일 동안 저장되고, 쿠키는 `HttpOnly` + `SameSite=Strict`입니다.
- 모든 쓰기 요청은 CSRF 토큰을 확인하고(틀리면 401), `Host`와 `Origin`이 허용 목록과 맞아야 합니다(아니면 403).
- 모든 파일 경로를 검사해서 `..`이나 사이트 밖을 가리키는 심볼릭 링크는 거부합니다.
- 미리보기 내용은 정리(sanitize)되기 때문에 글 안의 스크립트가 패널에서 실행되지 않습니다.

### 백업과 업데이트

백업할 것은 `state/` 하나입니다. `state/site`에는 글과 이미지, `state/data`에는 데이터베이스가 있습니다.

```sh
docker compose pull && docker compose up -d --wait
```

`main`에 푸시할 때마다 GitHub Actions가 이미지를 빌드하고 통합 테스트를 전부 돌립니다. 통과하면 `latest`와 커밋 SHA 태그가 올라갑니다. 새 버전에 문제가 있으면 `.env`의 `WISH_TAG`를 이전 커밋의 전체 SHA로 바꾸고 위 명령을 다시 실행하세요.

### 개발

```sh
npm ci
node --test frontend_test.mjs
go vet -mod=readonly ./...
CGO_ENABLED=0 go test -mod=readonly ./...
docker compose config -q

# 전체 이미지 빌드 (빌드 중에 프론트엔드 테스트, Go 테스트, session_test.py, smoke.py를 실행)
docker build -t hugopanel:test .

# 자체 서명 루트 인증서를 쓰는 HTTPS 프록시 뒤라면 BuildKit secret으로 넘기세요.
# TLS 검증은 그대로 켜져 있고, 인증서는 최종 이미지에 남지 않습니다.
docker build --secret id=extra_ca,src=/path/to/root-ca.crt -t hugopanel:test .
```

프론트엔드 로직은 `app.js`와 `editor.js`에 있고, CodeMirror와 markdown-it은 `cm.js`, `md.js`로 나눠서 필요할 때 불러옵니다. 스타일은 `web/style.css`에 있습니다.

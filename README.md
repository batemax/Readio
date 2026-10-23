# Readio

可自部署的 Podcast RSS/XML 合并与管理软件，采用 Go 后端和 Vue 3 前端。

当前阶段：RSS 合并 MVP 已实现，并完成 SQLite/PostgreSQL、浏览器与容器验收。提供单用户密码管理、多来源订阅、定时与手动刷新、GUID/链接去重、稳定排序、令牌化公开 RSS、条目预览与音频播放、中英文界面。

## 功能

- 多个合并订阅，每个订阅独立配置标题、说明、刷新间隔（5–10080 分钟）和保留条数（1–5000）。
- 支持 RSS 2.0、Atom 1.0 和常见播客 RSS；保留 enclosure 与 iTunes 常用字段。
- 默认 30 分钟刷新、500 条缓存；支持 ETag/Last-Modified，失败保留旧输出。
- 同源 GUID 优先去重，无 GUID 使用规范化链接，再退回内容摘要；按发布时间倒序稳定输出。
- 单用户密码登录、24 小时 HttpOnly 会话、登录限速、严格同源 Origin 校验。
- 每个订阅一个 32 字节随机令牌；公开 RSS 支持 ETag/304，旧令牌重置后立即 404。
- 抓取仅允许公网 HTTP(S) 标准端口；拒绝 userinfo、回环、私有、链路本地、保留地址和云元数据地址，逐次重定向复检并固定已验证 IP。
- 摘要按允许列表清洗；管理界面支持桌面与移动端、键盘导航、音频预览和 zh-CN/en 切换。
- SQLite 默认、PostgreSQL 可选；Goose SQL 迁移；单应用 Docker 部署。

首期不包含多用户、多实例调度、OPML、全文抓取、自定义过滤、私有请求头、内网源、音频代理和跨数据库自动迁移。

## 目录

```text
backend/           Go 服务、领域逻辑、存储、迁移与测试
frontend/          Vue 3 + TypeScript + Vite + vue-i18n
docs/              产品、架构、设计、接口和开发规范
deploy/            部署与备份说明
.ai/               AI 上下文、记忆、决策与操作日志
scripts/           本地检查脚本
Dockerfile         多阶段生产镜像
compose.yaml       默认 SQLite 部署
compose.postgres.yaml  PostgreSQL 覆盖文件
```

## 本地开发

需要 Go 1.26+、Node.js 22.12+ 和 npm。已锁定：Go 1.26 基线（Docker 构建使用 Go 1.27.2）、Goose 3.29.0、modernc SQLite 1.60.1、pgx 5.11.0、Vue 3.5.44、vue-i18n 11.4.16、Vite 7.3.7。

```sh
export PUBLIC_BASE_URL=http://localhost:8080
export ADMIN_PASSWORD='change-this-to-at-least-12-chars'
export APP_SECRET="$(openssl rand -base64 32)"
make backend
```

另开终端：

```sh
cd frontend
npm install
npm run dev
```

后端默认 http://localhost:8080，前端默认 http://localhost:5173；Vite 将 `/api` 和 `/rss` 代理到后端。打开前端地址登录。后端不会自动加载 `.env`，本地开发必须导出环境变量；Docker Compose 会读取部署目录的 `.env`。

`STATIC_DIR` 指向已构建前端时，Go 服务会直接提供 SPA 和 `/rss`：

```sh
cd frontend && npm ci && npm run build
cd ../backend && STATIC_DIR=../frontend/dist go run ./cmd/server
```

## 配置

| 变量 | 默认/要求 | 作用 |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | HTTP 监听地址 |
| `PUBLIC_BASE_URL` | 必填 | 外部访问的 http(s) 根地址，无路径、凭据、查询或 fragment；生成订阅链接、Secure Cookie 与 Origin 校验 |
| `ADMIN_PASSWORD` | 必填，至少 12 字符 | 管理员密码；只在内存中保存 bcrypt 哈希 |
| `APP_SECRET` | 必填，base64 编码的 32 字节 | AES-256-GCM 加密订阅令牌；必须随数据安全备份 |
| `DB_DRIVER` | `sqlite` | `sqlite` 或 `postgres` |
| `SQLITE_PATH` | `data/readio.db` | SQLite 文件路径；容器中为 `/data/readio.db` |
| `DATABASE_URL` | postgres 必填 | PostgreSQL DSN；密码不得写入日志或提交 |
| `DEFAULT_FETCH_INTERVAL_MINUTES` | `30` | 新建订阅默认刷新间隔，5–10080 |
| `DEFAULT_MAX_ITEMS` | `500` | 新建订阅默认缓存条数，1–5000 |
| `TRUSTED_PROXY_CIDRS` | 空 | 可信反向代理 CIDR；只有这些来源的 `X-Forwarded-For`/`X-Real-IP` 生效 |
| `STATIC_DIR` | `web` | 构建后的前端目录；容器中为 `/app/web` |

启动顺序为配置校验 → 数据库连接 → Goose 迁移 → 恢复中断任务并清空旧会话 → 调度器与 HTTP。迁移或连接失败时 `/api/ready` 不会就绪且进程退出。同一个数据库只能运行一个应用实例。

## Docker 部署

```sh
cp .env.example .env
# 编辑 .env：PUBLIC_BASE_URL、ADMIN_PASSWORD、APP_SECRET
docker compose up -d --build
```

默认 SQLite，数据保存在 `readio-data` 卷，服务监听 8080，健康检查访问 `/api/ready`。PostgreSQL：

```sh
# 在 .env 设置 POSTGRES_PASSWORD
docker compose -f compose.yaml -f compose.postgres.yaml up -d --build
```

PostgreSQL 使用固定镜像 `postgres:17.11-alpine3.24`，数据在 `pgdata` 卷，数据库端口不对宿主暴露。Compose 网络内使用 `sslmode=disable`；连接远端数据库时应使用验证证书的 TLS。

生产环境应由反向代理提供 HTTPS，并将 `PUBLIC_BASE_URL` 设置为实际外部地址；只有明确配置 `TRUSTED_PROXY_CIDRS` 时才信任代理头。镜像以 uid 10001 非 root 运行，Compose 使用只读根文件系统，仅 `/data` 卷与 `/tmp` 可写。

### 备份与恢复

SQLite 需先停止应用，避免复制活跃 WAL：

```sh
docker compose stop readio
docker run --rm -v readio_readio-data:/data -v "$PWD":/backup alpine:3.24.2 \
  tar czf /backup/readio-sqlite.tgz -C /data .
docker compose start readio
```

PostgreSQL 使用一致性逻辑备份：

```sh
docker compose -f compose.yaml -f compose.postgres.yaml exec -T db \
  pg_dump -U readio -d readio > readio.sql
cat readio.sql | docker compose -f compose.yaml -f compose.postgres.yaml \
  exec -T db psql -U readio -d readio
```

升级前同时备份 `APP_SECRET`、部署配置和数据库凭据；`APP_SECRET` 变更后无法恢复已有订阅原链接，需要为每个订阅重置令牌。升级先备份，在副本执行迁移并验证，再切换应用；迁移失败使用备份和旧镜像恢复，不自动执行 Down。

## 验证

```sh
# Go 格式、静态检查、SQLite 契约与 API 测试
cd backend
gofmt -l .
go vet ./...
go test ./... -count=1

# PostgreSQL：使用独立测试库，串行执行避免共享库互相清理
TEST_POSTGRES_DSN='postgres://user:pass@127.0.0.1:5432/readio_test?sslmode=disable' \
  go test -p 1 ./... -count=1

# 前端类型检查与生产构建
cd ../frontend
npm ci
npm run build
```

`scripts/check.sh` 汇总 Go 与前端构建检查。测试覆盖解析/清洗/合并、SSRF 校验、条件请求与超时、SQLite/PostgreSQL 迁移与存储契约、鉴权、限速、配置竞争、删除竞争、快照分页与令牌重置。浏览器验收覆盖登录、新建/编辑、表单错误聚焦、预览、重置弹窗、中英文切换、移动端 375px 和水平溢出。容器验收覆盖两种数据库的建表、创建订阅→抓取→RSS、重启保留数据和旧会话失效。

## 接口与设计

- [RSS 合并设计](docs/design/rss-merge-mvp.md)
- [API 契约](docs/api/rss-merge-mvp.md)
- [数据模型与迁移](docs/architecture/data-model.md)
- [管理界面与 i18n](docs/design/ui/rss-merge-mvp.md)
- [Docker 与双数据库部署](deploy/design.md)

`GET /api/health` 仅表示进程存活；`GET /api/ready` 检查数据库与调度器就绪。公开订阅地址为 `/rss/{token}.xml`，管理 API 前缀 `/api`。

开发前阅读 [AGENTS.md](AGENTS.md)、[当前上下文](.ai/CONTEXT.md) 和 [开发规范](docs/development/standards.md)。

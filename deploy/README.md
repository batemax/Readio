# 自部署

Readio 以单个 Go 进程提供管理界面、API、定时抓取和公开 RSS。支持 SQLite（默认）和 PostgreSQL，单个数据库只允许一个应用实例。

- [Docker 与双数据库部署设计](design.md)
- 仓库根目录 `Dockerfile`、`compose.yaml`、`compose.postgres.yaml`
- 示例配置：根目录 `.env.example`

## 镜像

多阶段构建固定以下基础镜像：

- 前端：`node:22.23.3-alpine3.24`，`npm ci` 后执行类型检查和 Vite 构建。
- 后端：`golang:1.27.2-alpine3.24`，`CGO_ENABLED=0` 构建静态二进制。
- 运行：`alpine:3.24.2`，安装 CA 证书和时区数据，以 uid/gid 10001 的 `readio` 用户运行，监听 8080。
- PostgreSQL：`postgres:17.11-alpine3.24`。

运行镜像只包含二进制、前端静态文件和必要证书；Compose 默认使用只读根文件系统，仅 `/data` 卷和 `/tmp` tmpfs 可写。健康检查访问 `/api/ready`，它会检查数据库连通性和调度器启动状态。

```sh
docker build -t readio:local .
```

## SQLite 部署

```sh
cp .env.example .env
# 编辑 PUBLIC_BASE_URL、ADMIN_PASSWORD、APP_SECRET
docker compose up -d --build
curl -fsS http://127.0.0.1:8080/api/ready
```

数据保存在 `readio-data` 卷的 `/data/readio.db`。SQLite 使用 WAL、外键和单写入连接；备份前必须停止应用。

## PostgreSQL 部署

```sh
# 在 .env 中设置 POSTGRES_PASSWORD
docker compose -f compose.yaml -f compose.postgres.yaml up -d --build
```

PostgreSQL 数据在 `pgdata` 卷；数据库端口不映射到宿主公网。Compose 内网 DSN 使用 `sslmode=disable`，连接外部数据库时应启用证书验证。

## 配置要点

| 变量 | 要求 |
| --- | --- |
| `PUBLIC_BASE_URL` | 对外访问的 http(s) 根地址，必须与浏览器地址、Cookie、Origin 校验一致；不支持子路径 |
| `ADMIN_PASSWORD` | 至少 12 字符；修改后重启，启动时清空旧会话 |
| `APP_SECRET` | 标准 base64 编码的 32 字节；必须单独安全备份，变更后需重置每个订阅令牌 |
| `DB_DRIVER` | `sqlite` 或 `postgres` |
| `SQLITE_PATH` | SQLite 文件路径 |
| `DATABASE_URL` | PostgreSQL DSN |
| `DEFAULT_FETCH_INTERVAL_MINUTES` | 5–10080，默认 30 |
| `DEFAULT_MAX_ITEMS` | 1–5000，默认 500 |
| `TRUSTED_PROXY_CIDRS` | 仅当 Readio 位于可信反向代理之后时设置，否则不信任转发头 |

示例 `.env.example` 只含占位值。不要提交真实密码、`APP_SECRET`、数据库凭据或数据文件。

## 反向代理

生产环境应由反向代理提供 HTTPS。Caddy 示例：

```caddyfile
readio.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

Caddy 默认会传递 `X-Forwarded-For` 和 `X-Forwarded-Proto`。若使用 Docker 网络内的代理，将代理的实际来源网段加入 `TRUSTED_PROXY_CIDRS`；不要设置为 `0.0.0.0/0`。`PUBLIC_BASE_URL` 必须是 `https://readio.example.com`，此时会设置 Secure Cookie。

Nginx 示例需要 `proxy_set_header Host $host;`、`X-Forwarded-For`、`X-Forwarded-Proto`，并把请求体限制保持在 1 MiB 左右。`/api` 与 `/rss` 不得回退为 SPA HTML。

## 备份与恢复

### SQLite

```sh
docker compose stop readio
docker run --rm -v readio_readio-data:/data -v "$PWD":/backup alpine:3.24.2 \
  tar czf /backup/readio-sqlite-$(date +%F).tgz -C /data .
docker compose start readio
```

恢复时停止应用，清空数据卷后解包备份，再启动并检查 `/api/ready`、订阅列表和 RSS。必须使用相同 `APP_SECRET`，否则管理界面无法解密并展示已有订阅原链接。

### PostgreSQL

```sh
docker compose -f compose.yaml -f compose.postgres.yaml exec -T db \
  pg_dump -U readio -d readio > readio-$(date +%F).sql
cat readio-$(date +%F).sql | docker compose -f compose.yaml -f compose.postgres.yaml \
  exec -T db psql -U readio -d readio
```

一致性逻辑备份使用 `pg_dump`；恢复前停止应用写入。数据库、`APP_SECRET` 和部署配置必须分别备份。SQLite 与 PostgreSQL 之间首期不提供自动转换。

## 升级

1. 备份数据库、`APP_SECRET`、部署配置和凭据。
2. 在副本环境用新镜像执行迁移并验证 `/api/ready`、登录、订阅列表与 RSS。
3. 切换生产镜像并重启；Goose 自动应用新增版本，失败时进程不就绪。
4. 发生不兼容变更时使用备份和旧镜像恢复，不自动执行 Down。

## 已执行验证（2026-10-18，Asia/Shanghai）

- `docker build` 成功，运行镜像使用非 root 用户，只读根文件系统下 `/api/ready` 为 200。
- SQLite 容器：登录 → 创建订阅 → 公网地址抓取 → 3 条合并条目 → 公开 RSS 200 → 重启容器后数据保留、旧会话 401、RSS 字节一致。
- PostgreSQL Compose：数据库健康后应用就绪 → 创建订阅/抓取/RSS → 重启应用后数据保留 → `goose_db_version` 记录版本 1。
- SQLite 停止应用后打包数据卷，恢复到新卷后订阅列表和 RSS 字节一致；PostgreSQL `pg_dump` 恢复到独立数据库后同样通过。
- 容器验收使用受控公网地址 `93.184.216.34` 指向 Docker 测试网络中的 RSS 服务，生产镜像未放宽 SSRF；真实公网域名抓取需在正常 DNS/出站环境复验。

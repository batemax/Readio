# Docker 与双数据库部署设计

日期：2026-10-18；状态：已实现并通过 SQLite/PostgreSQL 容器验收。

## 运行形态

一个多阶段 Dockerfile：Node 阶段安装锁定依赖并构建前端，Go 阶段构建后端，运行阶段只包含服务程序、前端产物、CA 证书与必要时区数据。Go 提供静态文件与 SPA 回退；/api 和 /rss 路由错误不得回退 HTML。

容器以非 root 运行，默认监听 8080，数据目录 /data。支持只读根文件系统，只有数据卷及必要临时目录可写。提供健康检查命令或内置探针访问 /api/ready。收到 SIGTERM 后停止接收新请求，取消抓取与调度，等待运行中事务结束，关闭 HTTP 服务并关闭数据库。

默认单应用实例，两种数据库部署都不支持横向扩容。PostgreSQL 是持久化选项，不改变任务调度拓扑。

## 配置契约

| 变量 | 默认/要求 | 作用 |
| --- | --- | --- |
| HTTP_ADDR | :8080 | HTTP 监听 |
| PUBLIC_BASE_URL | 必填 | 外部访问的 http(s) 根地址，生成绝对订阅链接，首期不支持子路径 |
| ADMIN_PASSWORD | 必填，至少 12 字符 | 管理密码，启动时校验，禁止日志输出 |
| APP_SECRET | 必填，32 随机字节的 base64 值 | 令牌加密；随数据一起安全备份 |
| DB_DRIVER | sqlite | sqlite 或 postgres；其他值启动失败 |
| SQLITE_PATH | /data/readio.db | SQLite 文件路径 |
| DATABASE_URL | postgres 模式必填 | PostgreSQL DSN，密码不得出现在日志中 |
| DEFAULT_FETCH_INTERVAL_MINUTES | 30 | 新建订阅默认间隔；页面未传时使用，5–10080 |
| DEFAULT_MAX_ITEMS | 500 | 新建订阅默认条数，1–5000 |
| TRUSTED_PROXY_CIDRS | 空 | 只有所列代理可影响客户端 IP 和协议判断 |
| STATIC_DIR | web | 构建后的前端目录；镜像内为 /app/web |

配置由环境提供；示例文件只含占位值，不提交真实 .env。Docker Compose 可读取部署者本地 .env，后端自身不隐式加载该文件。生产公网通过反向代理提供 HTTPS；根据 PUBLIC_BASE_URL 设置 Secure Cookie 并校验 Origin。启动按配置验证、连接数据库、执行迁移、恢复任务、启动服务顺序执行；迁移失败不得就绪。

## Compose 交付

- compose.yaml：默认 SQLite，映射 8080 和 readio-data:/data，传入 PUBLIC_BASE_URL、管理员密码、APP_SECRET；只读根文件系统、`no-new-privileges` 与 `/tmp` tmpfs。
- compose.postgres.yaml：作为覆盖文件，将应用 DB_DRIVER 改为 postgres，提供 PostgreSQL 17.11 服务、pgdata 数据卷与健康依赖；从部署环境读取连接凭据，不将数据库端口暴露至宿主公网。
- README 提供 SQLite 默认启动命令及组合文件 PostgreSQL 启动命令、配置示例、就绪检测、日志脱敏与停止步骤。
- PostgreSQL 镜像及依赖版本在实现时核实并固定，禁止直接使用 latest；远端数据库使用验证证书的 TLS 连接。

## 备份与升级

SQLite 初期使用停应用后备份整个数据卷的方式，避免 WAL 活跃时仅复制主文件；备份前确保容器已完全停止。PostgreSQL 使用一致性逻辑备份及对应恢复工具。两种模式都必须另行安全备份 APP_SECRET、部署配置和凭据。

升级前备份，先在副本执行迁移与读取验证，再升级应用；迁移通过 Goose v3.29.0 执行，由 goose_db_version 记录；Go 构建基线为 1.26.0+，参见 [数据模型](../docs/architecture/data-model.md)。发生不兼容迁移时使用升级前备份和旧镜像恢复，不承诺自动降级。SQLite 和 PostgreSQL 之间首期不提供自动转换；恢复必须使用相同存储类型。

验收涵盖：两种模式启动就绪、创建与刷新、容器重启保留配置及订阅地址、停止后恢复 SQLite、PostgreSQL 逻辑恢复、错误凭据与迁移失败时不就绪、数据目录权限和非 root 运行。上述项目已在 2026-10-18 执行，详见 [部署说明](README.md)。

## 实现与验证结果（2026-10-18）

- `Dockerfile` 使用 Node 22.23.3、Go 1.27.2、Alpine 3.24.2 多阶段构建；运行镜像 uid 10001、只读根文件系统、`/data` 卷与 `/tmp` tmpfs。
- `compose.yaml` 提供 SQLite 默认部署；`compose.postgres.yaml` 提供 PostgreSQL 17.11 覆盖，数据库端口不暴露。
- 两种模式均验证 `/api/ready`、登录、创建订阅、抓取、公开 RSS 和重启后数据保留；SQLite 还验证了停止后卷备份/恢复，PostgreSQL 验证了 `pg_dump`/`psql` 恢复。
- 验证时通过 Docker 测试网络把公网测试地址映射到受控 RSS 容器，生产镜像未放宽 SSRF；真实公网抓取仍需部署环境具备正常 DNS 与出站网络。
- 详细命令、配置和验证记录见 [部署说明](README.md)。

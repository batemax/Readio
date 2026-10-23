# 数据模型与数据库迁移设计

日期：2026-10-18（Asia/Shanghai）
状态：已实现；业务表、约束、索引与双数据库 SQL 迁移均已落地并通过测试。
关联：[整体设计](../design/rss-merge-mvp.md)、[API](../api/rss-merge-mvp.md)、[部署](../../deploy/design.md)。

## 1. 类型与通用约束

SQLite 为默认数据库，PostgreSQL 可配置选择；相同逻辑结构分别维护 SQL，不使用 ORM 自动改表。

| 逻辑类型 | SQLite | PostgreSQL | 约定 |
| --- | --- | --- | --- |
| ID | TEXT | TEXT | 应用生成 UUID 字符串，不依赖数据库扩展 |
| text | TEXT | TEXT | 默认 NOT NULL；明确标记可空的字段除外 |
| integer | INTEGER | INTEGER | 正整数和范围用 CHECK 约束 |
| bigint | INTEGER | BIGINT | 版本、时间、长度；Go 使用 int64 |
| timestamp | INTEGER | BIGINT | Unix 毫秒、UTC；API 转换 RFC 3339 |
| boolean | INTEGER CHECK IN (0,1) | BOOLEAN | 仅 Goose 管理表需要，业务状态使用文本枚举 |
| digest | TEXT | TEXT | SHA-256 小写十六进制，固定 64 字符 |
| JSON object | TEXT | JSONB | SQLite 使用 json_valid 和 json_type 检查；应用按白名单解码 |

下表使用上述逻辑类型，“空”表示允许 NULL。所有 CHECK 和外键在两套迁移中明确声明；文本长度按 Unicode 字符计，URL 限制也在 API 校验。时间由应用统一传入，不依赖不同数据库的时间函数；除可选时间外要求 >=0。所有业务外键建立索引。SQLite 每个连接开启 foreign_keys；时间展示不受 DB 时区影响。

## 2. 关系

```mermaid
erDiagram
  merge_feeds ||--|{ sources : contains
  sources ||--o{ source_items : caches
  merge_feeds ||--o| feed_snapshots : publishes
  feed_snapshots ||--o{ feed_snapshot_items : freezes
  merge_feeds ||--o{ refresh_jobs : schedules
  refresh_jobs ||--o{ refresh_job_sources : records
```

sessions 与 Goose 版本表独立。source_items 为可变缓存；feed_snapshot_items 为当前发布快照的稳定预览副本，避免来源刷新、删除和合并去重导致 RSS 与预览不一致。

## 3. 字段字典

### merge_feeds：合并订阅配置

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| id | ID | 必填，PK | 订阅标识 |
| title | text | 必填 | 长度 1–120 |
| description | text | 默认空串 | 长度 <=2000 |
| interval_minutes | integer | 默认 30 | CHECK 5–10080 |
| max_items | integer | 默认 500 | CHECK 1–5000 |
| token_hash | digest | 必填，UNIQUE | 订阅令牌摘要，固定 64 字符 |
| token_ciphertext | text | 必填 | AES-256-GCM 加密令牌的版本化 base64 包，含 nonce；密钥由 APP_SECRET 提供 |
| config_version | bigint | 默认 1 | CHECK >=1，乐观锁版本 |
| next_fetch_at | timestamp | 必填 | 下次调度时间，新建为当前时间 |
| last_published_at | timestamp | 空 | 最近发布成功时间，与快照一致 |
| created_at | timestamp | 必填 | 创建时间 |
| updated_at | timestamp | 必填 | 配置修改时间 |

索引：token_hash 唯一索引；next_fetch_at 普通索引供到期扫描；(created_at,id) 供游标列表。标题允许重复。接口默认值可由环境覆盖，存储层始终传入解析后的有效值，DDL 默认值仅作防线。

### sources：订阅私有来源

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| id | ID | PK | 来源标识 |
| feed_id | ID | 必填，FK | merge_feeds.id，ON DELETE CASCADE |
| url | text | 必填 | 规范化的抓取 URL，长度 <=4096，不含 userinfo |
| url_hash | digest | 必填 | 对规范化 URL 求摘要，用于同组唯一约束，避免长 URL 索引 |
| position | integer | 必填 | >=0，顺序由应用保持连续；不设唯一约束以允许事务内重排 |
| title | text | 默认空串 | 最近成功解析的来源标题，空时 UI 显示主机名 |
| status | text | 默认 pending | CHECK pending/ok/error |
| last_attempt_at | timestamp | 空 | 最近抓取尝试 |
| last_success_at | timestamp | 空 | 最近成功抓取或 304 |
| last_error_code | text | 空 | 仅存脱敏错误码，成功后清空 |
| etag | text | 空 | 最近成功缓存对应的 ETag |
| last_modified | text | 空 | 上游条件请求字段原值 |
| created_at | timestamp | 必填 | 创建时间 |
| updated_at | timestamp | 必填 | 最近配置/状态变更 |

UNIQUE(feed_id,url_hash)，索引(feed_id,position,id)。同一 URL 可以属于不同订阅，各自独立抓取。修改 URL 当作删除旧源并新增，避免沿用旧 ETag 和缓存。每订阅 1–100 源由配置写入事务校验，不使用跨行 CHECK。

### source_items：来源缓存

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| id | ID | PK | 缓存行标识 |
| source_id | ID | FK | sources.id，ON DELETE CASCADE |
| identity_key | digest | 必填 | SHA-256(type 前缀 + 原始 GUID/规范化链接/后备值)，64 字符 |
| guid | text | 空 | 原始 RSS GUID/Atom id |
| link | text | 空 | 规范化绝对条目链接 |
| title | text | 必填 | 规范化标题，可空串 |
| summary_html | text | 默认空串 | 已清洗摘要 |
| published_at | timestamp | 必填 | 含首次发现回退后的有效发布时间 |
| first_seen_at | timestamp | 必填 | 首次发现时间，更新不覆盖 |
| enclosure_url | text | 空 | 有效 HTTP(S) 媒体地址 |
| enclosure_type | text | 空 | 音频 MIME |
| enclosure_length | bigint | 空 | >=0，未知长度为 0 |
| podcast_metadata | JSON object | 默认 {} | 白名单播客字段 |
| updated_at | timestamp | 必填 | 内容最近写入时间 |

UNIQUE(source_id,identity_key)，索引(source_id,published_at DESC,identity_key)。CHECK enclosure 三字段要么全部 NULL，要么全部非 NULL。guid/link 不建长文本索引。缓存 upsert 后按确定顺序截断到所属订阅 max_items；抓取失败不清理缓存。

### feed_snapshots：当前已发布 RSS

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| feed_id | ID | PK/FK | merge_feeds.id，ON DELETE CASCADE |
| generation | bigint | 必填 | >=1，每次发布递增，即使内容相同也递增 |
| config_version | bigint | 必填 | >=1，本次发布使用的配置版本 |
| rss_xml | text | 必填 | 完整、编码正确的 RSS 2.0 |
| content_hash | digest | 必填 | RSS 字节摘要，ETag 来源 |
| item_count | integer | 必填 | CHECK 0–5000，与预览行数一致 |
| published_at | timestamp | 必填 | 发布时间 |

快照不存在表示从未发布，不用空 XML 代替。保留一个当前版本，不作历史 RSS 归档。

### feed_snapshot_items：发布内容预览

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| feed_id | ID | PK 部分/FK | feed_snapshots.feed_id，ON DELETE CASCADE |
| position | integer | PK 部分 | >=0，发布时按最终顺序从 0 编号 |
| identity_key | digest | 必填 | 最终条目稳定 ID，与输出 GUID 关联 |
| title / summary_html | text | 必填 | 清洗后的发布内容 |
| link | text | 空 | 发布时链接 |
| published_at | timestamp | 必填 | 发布时条目时间 |
| source_title | text | 必填 | 来源名称快照 |
| source_url | text | 必填 | 脱敏来源地址，移除查询串及 fragment |
| enclosure_url / enclosure_type / enclosure_length | 同 source_items | 空 | 同样的全空/全有约束 |
| podcast_metadata | JSON object | 默认 {} | 白名单元数据快照 |

PRIMARY KEY(feed_id,position)，UNIQUE(feed_id,identity_key)。不关联可变 source_items，删除来源后旧快照仍可正常预览。事务内更新快照与全部预览行；分页事务读取 generation 与条目，避免不同发布版本混读。游标包含 generation 和 position，版本变化返回 snapshot_changed。

### refresh_jobs：刷新任务

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| id | ID | PK | 任务 ID |
| feed_id | ID | FK | merge_feeds.id，ON DELETE CASCADE |
| config_version | bigint | 必填 | >=1，抓取所针对的配置 |
| status | text | 默认 queued | CHECK queued/running/succeeded/partial/failed/interrupted |
| trigger_kind | text | 必填 | CHECK create/config/manual/scheduled/recovery |
| requested_at | timestamp | 必填 | 入队时间 |
| started_at / finished_at | timestamp | 空 | 开始/结束时间 |
| source_total | integer | 必填 | CHECK 1–100 |
| source_succeeded / source_failed | integer | 默认 0 | >=0，二者和 <= source_total |
| last_error_code | text | 空 | 脱敏任务失败摘要码 |

索引(feed_id,requested_at DESC,id) 与(status,requested_at)。两种数据库均建部分唯一索引：UNIQUE(feed_id) WHERE status IN ('queued','running')，确保每订阅只有一个活动任务；竞争失败返回已有任务。任务中断状态不要求统计完成；正常完成时应用校验成功与失败之和等于 source_total。

### refresh_job_sources：逐来源执行结果

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| job_id | ID | PK 部分/FK | refresh_jobs.id，ON DELETE CASCADE |
| source_id | ID | PK 部分 | 来源标识快照，不设 FK，以便来源删除后保留历史 |
| status | text | 默认 pending | CHECK pending/running/succeeded/failed/interrupted |
| http_status | integer | 空 | CHECK 100–599 |
| error_code | text | 空 | 来源脱敏错误码 |
| item_count | integer | 默认 0 | >=0，解析保留条数 |
| started_at / finished_at | timestamp | 空 | 执行时间 |

PRIMARY KEY(job_id,source_id)。不记录秘密 URL、原始响应或任意错误字符串。每订阅保留最新 100 个终态任务，删除时级联清理明细；活动任务不清理。

### sessions：管理会话

| 字段 | 类型 | 空/默认 | 含义与约束 |
| --- | --- | --- | --- |
| token_hash | digest | PK | 仅存会话令牌 SHA-256，固定 64 字符 |
| created_at | timestamp | 必填 | 创建时间 |
| expires_at | timestamp | 必填 | > created_at，默认 24 小时后 |

索引(expires_at)。登录验证后写入，退出删除，后台定期清理过期会话。当前单实例方案启动时清空会话，保证修改部署密码并重启后旧会话失效；订阅令牌不受影响。管理员密码来自部署环境，不设 users 表。

### goose_db_version：Goose 管理表

使用 Goose 默认版本表，不再自行维护 schema_migrations。

| 字段 | SQLite | PostgreSQL | 说明 |
| --- | --- | --- | --- |
| id | INTEGER PRIMARY KEY AUTOINCREMENT | INTEGER GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY | Goose 内部行 ID |
| version_id | INTEGER NOT NULL | BIGINT NOT NULL | 迁移版本，初始记录为 0 |
| is_applied | INTEGER NOT NULL | BOOLEAN NOT NULL | Goose 管理的应用状态 |
| tstamp | TIMESTAMP DEFAULT(datetime('now')) | TIMESTAMP DEFAULT now() | Goose 写入时间，保持工具默认类型 |

实际建表由固定版本 Goose 管理，业务 SQL 不创建或修改此表；历史由工具解释，不把 version_id 当业务外键，也不将此表当作完整的失败审计日志。

## 4. 事务与一致性

- 配置写入：核对 config_version，更新订阅、来源及顺序，递增版本，创建/复用活动任务；整个事务提交后才返回成功。
- 配置变化但有旧任务：保留旧任务至停止，设置 next_fetch_at 为当前时间；旧任务提交前检查配置版本，标记 interrupted 并在同一事务排入最新配置任务，不能静默漏掉刷新。来源缓存写入同样检查版本与来源存在性。
- 成功抓取：在独立事务中更新来源缓存、条件请求标记和来源状态；304 仅更新检查状态。
- 发布：锁定订阅并核对版本，生成最终条目；在一个事务中替换 RSS、预览、generation、last_published_at，完成任务并更新 next_fetch_at。SQLite 使用写事务串行化；PostgreSQL 对 feed 行加锁。
- 失败：不替换已发布快照；任务与调度时间仍落库。删除订阅后迟到任务不重建记录，外键和版本检查共同约束。
- 调度：唯一活动任务索引为最终去重保障；重启恢复将 running 及其未完成明细标记 interrupted，再排队。禁止多个应用实例并发运行。

## 5. Goose 迁移约定

采用 `github.com/pressly/goose/v3 v3.29.0`，要求 Go >=1.26.0；依赖版本及校验由 go.mod/go.sum 管理。仅作为库引入，不引入 CLI 的全部数据库驱动。依据：[官方模块](https://github.com/pressly/goose/blob/v3.29.0/go.mod)、[Provider 文档](https://pressly.github.io/goose/documentation/provider/)。

```text
backend/migrations/
├── sqlite/00001_init.sql
└── postgres/00001_init.sql
```

两套迁移版本号与业务语义一致，文件包含 `-- +goose Up` 和 `-- +goose Down`。初始迁移创建业务表、约束和索引；SQLite 与 PostgreSQL 两套版本均已实际执行。已发布迁移禁止编辑，变更新增递增版本；默认不允许乱序补跑。Goose 版本记录不等于 Flyway 式 SQL 校验和验证，需通过 Git 审查与测试保证旧迁移不变。

迁移封装为 backend/internal/storage/migrate.go 的 Migrate(ctx, db, driver, fs)，选择数据库子目录并调用实例级 Provider.Up，避免全局方言状态。SQL 已通过 backend/migrations 的 go:embed 打包；启动时连接数据库并迁移，成功后恢复任务并启动 HTTP/调度，失败返回错误并退出，不自动执行 Down 或跳过版本。

默认事务迁移，SQL 故障返回错误，失败诊断进入脱敏应用日志；不承诺 goose_db_version 记录每一次失败。禁止在未知状态下强行改版本或自动重试非事务 DDL。破坏性变更先备份并在副本演练；Down 仅供开发及明确恢复流程使用。

## 6. 验证结果

两种数据库均验证空库迁移、重复启动不重复执行、唯一约束及级联删除、活动任务并发冲突、发布时间排序、快照分页一致性和数据备份恢复。当前只有初始迁移，尚无上一版本升级演练；迁移失败由 Goose 事务与启动失败路径约束，破坏性 Down 仅供开发恢复使用。SQLite 检查每连接外键与 JSON 能力；PostgreSQL 使用真实测试实例。

## 7. 实现与验证结果

- 初始迁移已落地：`backend/migrations/sqlite/00001_init.sql` 与 `backend/migrations/postgres/00001_init.sql`，由 `backend/migrations/embed.go` 打包。
- 启动时连接数据库并执行 Goose Up；重复启动不会重复执行，迁移失败则启动失败且 `/api/ready` 不就绪。
- SQLite 启用外键、WAL、单写入连接和 busy timeout；PostgreSQL 使用连接池和事务行锁。
- 存储契约测试在 SQLite 和 PostgreSQL 分别验证：创建/更新/删除级联、配置版本冲突、唯一活动任务、来源缓存截断、首次发现时间保留、条件请求状态、快照发布与 generation、分页、令牌轮换、会话过期、运行任务恢复和到期任务入队。
- 迁移与测试使用真实 PostgreSQL 17.11 实例；`goose_db_version` 记录版本 1。测试库需独立，PostgreSQL 多包测试应使用 `go test -p 1` 避免共享库互相清理。

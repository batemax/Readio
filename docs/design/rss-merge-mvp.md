# RSS 合并基础功能设计

日期：2026-10-18（Asia/Shanghai）
状态：已实现并通过验收
分支：`codex/rss-merge-mvp`

本文描述已实现的行为、边界与验收结果。关联文档：[产品范围](../product/requirements.md)、[接口契约](../api/rss-merge-mvp.md)、[页面设计](ui/rss-merge-mvp.md)、[部署设计](../../deploy/design.md)。

## 1. 范围与默认值

- 单用户管理，可创建多个合并订阅；每个订阅包含自己的源列表、标题、说明、刷新间隔和保留条目数。
- 输入 RSS 2.0、Atom 1.0、常见播客 RSS，统一输出 RSS 2.0；播客条目保留 enclosure 及常用 iTunes 字段。
- 刷新默认 30 分钟，支持页面配置和手动触发；初次保存后立即抓取。
- 默认保留最新 500 条，按发布时间倒序，优先 GUID 去重，无 GUID 时使用条目链接。
- 抓取失败保留此前成功内容；其他来源继续更新，页面显示来源状态与失败原因。
- 单用户密码登录；公开订阅地址携带随机令牌，客户端无需管理登录。
- 默认 SQLite，可选 PostgreSQL，两者功能和接口相同。
- 中文、英文界面，浏览器语言匹配、手动切换、保存偏好；响应式布局及音频预览。
- 单应用容器同时提供前端、API、定时抓取和 RSS；Compose 默认 SQLite，可选 PostgreSQL。

首期不包含多用户、多实例调度、OPML 导入、全文抓取、自定义过滤规则、源站账号登录、私有请求头、内网源、音频代理、跨数据库自动迁移。可输入带查询参数的 HTTP(S) 源地址，但按秘密值处理，不记录完整地址到日志。

## 2. 组件与数据流

```mermaid
flowchart LR
  UI[Vue 管理界面] --> API[Go API / 鉴权]
  API --> DB[(SQLite 或 PostgreSQL)]
  API --> JOB[持久化刷新任务]
  TIMER[定时调度] --> JOB
  JOB --> FETCH[受限 HTTP 抓取]
  FETCH --> PARSE[解析与规范化]
  PARSE --> MERGE[去重 / 排序 / 截断]
  MERGE --> DB
  PLAYER[订阅客户端] --> RSS[令牌 RSS 接口]
  RSS --> DB
```

Go 按 config、httpapi、auth、feed、fetcher、scheduler、storage 分层。HTTP 层只做鉴权、校验和序列化，领域层处理解析合并；SQL 使用参数绑定，方言差异集中在存储适配器与迁移。Vue 使用 Composition API、独立 API 客户端和 locale 消息文件。

RSS 请求读取已发布的合并结果，不同步请求上游。配置、源内容、抓取状态、任务和合并结果持久化，重启无需重新创建订阅。

## 3. 数据模型

完整字段类型、NULL/默认值、主外键、索引和事务约束见 [数据模型与迁移设计](../architecture/data-model.md)，该文档为数据结构的详细依据。

所有 ID 使用应用生成的 UUID，业务时间存 UTC Unix 毫秒；API 使用 RFC 3339，界面按浏览器时区显示。数据库分别提供迁移文件，公共存储契约保持一致。

| 实体 | 主要字段与约束 |
| --- | --- |
| merge_feeds | id、title（1–120 字符）、description（最多 2000 字符）、interval_minutes（5–10080）、max_items（1–5000）、token_hash（唯一）、token_ciphertext、config_version、next_fetch_at、last_published_at、created_at、updated_at |
| sources | id、feed_id、url（最多 4096 字符）、position、status、last_attempt_at、last_success_at、last_error_code、etag、last_modified；同一 feed 内规范化 URL 唯一 |
| source_items | id、source_id、identity_key、guid、link、title、summary_html、published_at、first_seen_at、enclosure、podcast_metadata；source_id + identity_key 唯一 |
| feed_snapshots | feed_id（唯一）、generation、rss_xml、content_hash、published_at；一次事务替换已发布内容 |
| refresh_jobs | id、feed_id、status、requested_at、started_at、finished_at、config_version、结果统计与失败摘要 |
| sessions | token_hash、expires_at、created_at；只保存会话令牌摘要 |
| feed_snapshot_items | feed_id、position、identity_key、发布时内容与脱敏来源；固定当前快照预览，避免可变来源缓存影响分页 |
| refresh_job_sources | job_id、source_id、逐来源状态与脱敏执行结果 |
| goose_db_version | Goose 自动维护迁移版本和执行状态，不由业务代码建表 |

source_items 保存规范化字段和白名单播客元数据，不保存任意 XML 扩展或整个原始响应。enclosure 包含 url、type、length；podcast_metadata 支持 duration、explicit、author、image、episode、season、episodeType。

每个源最多缓存所属订阅 max_items 条，合并后再限制全局条数。因此这是有上限的订阅缓存，不是永久归档：源中消失的旧条目可留到被新条目挤出；降低上限会删除超出部分，增大上限只能从之后的抓取补充。

SQLite 使用数据卷文件、启用外键及 WAL、单写入连接和有界 busy timeout；PostgreSQL 使用连接池。数据库类型启动时选择，运行中不切换。SQLite/PostgreSQL 的建表、约束、排序和事务通过同一套存储契约测试验证。

## 4. 抓取与调度

- 单应用实例，调度器每 15 秒扫描到期订阅，数据库持久化 next_fetch_at；重启时将遗留 running 任务标记 interrupted，并重新排队。
- 一个 feed 同时仅有一个 queued/running 任务；API 并发请求和调度竞争通过事务和唯一活动任务约束去重。重复手动触发返回同一任务。
- 最多同时抓取 4 个来源，所有任务共用并发上限；每个源超时 20 秒、最多 5 次重定向、解压后响应体最多 10 MiB、解析条目最多 10000 条。超限整体视为该源失败。
- 支持 ETag/Last-Modified 条件请求；304 保留缓存并更新成功检查时间。仅在内容成功解析且缓存提交成功后保存新的条件请求标记。
- 任务完成后按完成时间加配置间隔设置下一次运行，不累积补跑；失败也等待下一周期，用户可手动重试。
- 部分源失败时，合并成功来源的新数据和失败来源的缓存；全部失败时保留已发布结果，任务 failed。首次抓取全部失败时尚无快照，输出 503。
- 所有源成功为 succeeded，部分成功为 partial，全部失败为 failed；正常解析出的空源算成功，首次空结果可以发布合法空 RSS。
- 更新标题、源列表、间隔、上限时递增 config_version 并排队刷新；发布前核对版本，过期任务不得覆盖新配置结果。删除 feed 时级联清理记录，正在执行的任务取消并丢弃结果。
- 每个来源成功结果独立事务入库；最终合并快照单独事务发布。失败不会破坏上一个有效 RSS。

## 5. 规范化与合并

1. RSS guid、Atom id 映射为原始标识；无标识时使用规范化绝对链接；两者均无时对规范化标题、音频 URL、原始发布时间计算内容摘要作为后备键。
2. 去重键带类型前缀（guid/link/fallback）。相同 GUID 跨源合并，GUID 不同但链接相同的条目首期仍视为不同条目。
3. 冲突时优先发布时间较新的记录，再按用户源列表顺序，最后按稳定键排序。结果可重复生成且顺序稳定。
4. 发布时间依次使用条目发布时间、更新时间；均缺失或无效时使用首次发现时间，之后刷新不改变该回退时间。
5. 规范化链接解析相对地址，统一 scheme/host 大小写、去除 fragment 和默认端口；保留 path 大小写与查询参数，避免破坏签名地址。
6. 输出使用稳定规范键的摘要作为 guid，isPermaLink=false；enclosure 保留有效音频地址、MIME 与长度；未知长度用 0，不下载音频验证。
7. 输出 channel title/description 来自用户配置，link 指向该订阅的应用预览页；language 不随管理界面语言切换。条目 title、link、description、pubDate 和白名单播客字段按实际数据输出。
8. 条目保留原始来源名称与链接，预览可见，RSS 在 description 中附来源信息。缺少有效 enclosure 的普通文章仍可输出，页面不显示播放器。
9. XML 由编码器生成，过滤非法 XML 字符，正确处理 HTML 和命名空间；不字符串拼接 XML，不承诺无损保留全部源站扩展字段。

来源调整后先保留上次发布快照，刷新完成后切换新版本；页面明确显示“配置已保存，输出等待刷新”。重置订阅令牌立即使旧链接失效，不等待抓取。

## 6. 安全与访问

- 首次启动从 ADMIN_PASSWORD 设置管理员密码，内存中使用密码哈希进行校验，不保存明文；未配置时拒绝启动。修改部署密码后重启并清除原有会话。
- 会话使用加密随机令牌，HttpOnly、SameSite=Lax Cookie，默认 24 小时过期；HTTPS 启用 Secure。登录按来源 IP 限速，错误信息不区分账号是否存在。
- 管理 API 默认需要登录；同源部署，变更请求严格验证 Origin，客户端发送 JSON，拒绝跨站请求；反向代理头仅信任显式配置的代理。
- 每个 feed 使用 32 随机字节的独立订阅令牌。保存摘要用于校验，以 APP_SECRET 加密保存原值以支持登录后复制；APP_SECRET 必须持久化，变更需显式重置令牌。令牌重置后返回新 URL，旧 URL 返回 404。
- 源地址和订阅令牌只返回给已登录管理界面；日志脱敏，不包含原始查询参数、Cookie、密码或数据库凭据。源删除不会影响其他 feed 的来源配置。
- 抓取仅允许 HTTP(S)，禁止 URL userinfo、非标准端口、回环、私有、链路本地、保留及云元数据地址；对初始地址和每次重定向检查，解析所有 A/AAAA 并校验，通过受控 Dial 固定到已验证地址，防止 DNS 重绑定；禁用环境代理。未提供放开内网访问的页面开关。
- XML 不解析外部实体、不执行 DTD，限制大小与条目数；拒绝不支持的编码和损坏内容，返回可定位的错误码。
- 摘要在服务端按允许列表清洗，前端只能渲染清洗结果；移除脚本、事件属性、iframe、危险 URL。图片地址仅允许 HTTPS/HTTP，默认点击后加载以减少第三方请求；外链使用 noopener/noreferrer。
- 播放器直接访问源站音频，设置 preload=none，仅用户操作后加载；浏览器 HTTPS 混合内容或源站限制导致播放失败时提供外链提示。

迁移使用 Goose v3.29.0，最低 Go 版本为 1.26.0；SQL 通过 go:embed 打包，启动时连接数据库后执行，失败则退出且不就绪。

## 7. 验收与实现顺序

1. 配置、双数据库迁移、存储契约、鉴权和 SSRF 边界；验证空配置、非法地址、迁移失败时拒绝启动。
2. 解析与合并：RSS、Atom、播客、无效日期、重复项、稳定顺序、XML 特殊字符、空源和保留上限使用固定样例测试。
3. 调度与 API：使用本地受控测试服务验证超时、304、失败保留、并发去重、重启恢复、配置竞争和删除竞争；测试专用传输可注入，不放宽生产抓取边界。
4. Vue 管理：新增、编辑、删除、刷新、复制、令牌重置、分页预览、音频与所有状态；中英文切换不丢表单内容，无未翻译的产品文案。
5. Docker：SQLite 与 PostgreSQL 分别走创建订阅→定时刷新→订阅 XML→重启保留数据；验证健康检查及备份恢复。

后端执行 gofmt、go vet、go test（包含双数据库契约）；前端执行依赖安装并提交锁文件、npm run build，浏览器验证桌面/移动端和键盘路径。容器执行构建、两套 Compose 启动与恢复演练。依赖选型在实现时核查官方资料并记录实际锁定版本；本设计不代表构建或兼容性已验证。

## 8. 实现与验收结果（2026-10-18）

实现模块：

- `internal/config`：环境解析与启动校验；`PUBLIC_BASE_URL`、密码、32 字节 `APP_SECRET`、数据库和默认值。
- `internal/storage`：SQLite/PostgreSQL 连接、go:embed 迁移、订阅/来源/缓存/快照/任务/会话存储与事务。
- `internal/feed`：RSS/Atom 解析、日期与链接规范化、HTML 白名单清洗、去重合并、RSS 2.0/iTunes 渲染。
- `internal/fetcher`：标准端口、公网地址解析与校验、受控 DNS Dial、条件请求、重定向、超时和 10 MiB 限制。
- `internal/auth`：bcrypt 密码、会话摘要、登录限速、AES-256-GCM 令牌加密。
- `internal/app`：抓取调度、逐来源事务、配置版本竞争、快照发布、中断恢复。
- `internal/httpapi`：管理 API、RSS、Cookie/Origin/安全头、SPA 静态文件与就绪检查。

验收结果：

- 后端 `gofmt`、`go vet`、`go test ./...` 通过；SQLite 与 PostgreSQL 分别运行存储契约和 API 集成测试，PostgreSQL 使用真实实例并串行执行。
- 测试覆盖 RSS/Atom/播客解析、非法日期与 XML、脚本与危险 URL 清洗、去重冲突与稳定排序、截断、RSS 输出、SSRF 地址分类、非标准端口、条件请求、超时、重定向、登录限速、Origin 校验、配置版本冲突、删除竞争、快照分页与令牌重置。
- 前端 `npm ci`、`vue-tsc` 和 Vite 生产构建通过；使用 Chrome 无头浏览器验证登录、新建/编辑、字段错误聚焦、预览与音频、重置弹窗、Escape、中英文切换、刷新后语言与会话保留、375px 移动端及无水平溢出。
- Docker 镜像构建成功，非 root 用户与只读根文件系统下可用；SQLite 与 PostgreSQL Compose 均完成创建订阅→抓取→公开 RSS→重启保留数据→旧会话失效，另完成 SQLite 数据卷和 PostgreSQL `pg_dump` 恢复演练。
- 容器与浏览器验收使用受控公网地址 `93.184.216.34` 指向 Docker 测试网络中的 RSS 服务，生产镜像未启用任何放宽 SSRF 的开关；当前宿主 DNS 会把公网域名解析到保留地址 `198.18.0.0/15`，因此未在本机直接验证真实公网域名抓取，部署环境需具备正常公网 DNS 和出站访问。

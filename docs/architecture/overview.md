# 架构

Vue 管理界面 → Go HTTP API → 应用协调层 → Feed 领域逻辑 / 抓取器 → 存储适配。

单应用实例同源提供 Vue 静态资源、管理 API、令牌 RSS 和持久化调度；默认 SQLite，可配置 PostgreSQL。抓取结果规范化后按来源独立事务入库，最终在一个事务中按配置版本原子发布合并快照。外部反向代理可负责 HTTPS。

## 分层

- `internal/config`：环境变量校验，启动失败即退出。
- `internal/httpapi`：路由、会话 Cookie、Origin 校验、JSON 序列化、安全响应头、RSS 与 SPA。
- `internal/auth`：bcrypt 密码、会话摘要、登录限速、令牌哈希与 AES-256-GCM 加密。
- `internal/app`：订阅用例、任务调度、逐来源抓取协调、版本竞争、快照发布与恢复。
- `internal/feed`：RSS/Atom/播客解析、链接与日期规范化、白名单清洗、去重合并与 RSS 2.0 渲染。
- `internal/fetcher`：限制超时、响应体、重定向与标准端口；解析并校验全部 A/AAAA，使用已验证 IP Dial，禁用环境代理。
- `internal/storage`：SQLite/PostgreSQL 连接、Goose 迁移、事务化存储契约。
- `frontend`：Vue 3 Composition API、独立 API 客户端、vue-i18n 与响应式管理界面。

## 数据流

1. 管理界面保存配置；API 校验来源 URL 并写入配置与刷新任务，配置版本递增。
2. 调度器每 15 秒扫描到期订阅，使用部分唯一索引保证每个订阅只有一个活动任务；重启时把遗留 running 任务标记 interrupted 并重新排队。
3. 抓取器按来源执行条件请求；解析成功后更新来源缓存、条件请求标记和状态，失败保留旧缓存。
4. 应用合并成功来源与失败来源的缓存，按稳定键去重、发布时间倒序、配置上限截断，生成 RSS。
5. 发布事务校验配置版本，替换当前快照和预览行，递增 generation，记录发布时间与下次抓取。
6. 公开 RSS 只读快照，支持 ETag/304；旧令牌重置后立即 404。

## 边界与一致性

- 单实例部署；同一数据库禁止多个应用实例并发调度。
- SQLite 使用 WAL、外键、单写入连接和 busy timeout；PostgreSQL 使用连接池与行锁。
- 所有外键级联清理；来源删除不影响其他订阅；快照预览不依赖可变缓存。
- 配置更新与旧任务竞争通过 config_version 与事务检查处理；过期任务不得覆盖新配置结果。
- 迁移失败、数据库不可用或调度器未启动时 `/api/ready` 返回 503。

字段、约束、索引与 Goose 迁移见 [数据模型](data-model.md)，完整行为见 [基础功能设计](../design/rss-merge-mvp.md)。

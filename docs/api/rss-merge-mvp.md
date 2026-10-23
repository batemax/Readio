# RSS 合并 API 契约

日期：2026-10-18；状态：已实现并通过验收。所有路由均在 `backend/internal/httpapi` 中注册。

管理 API 前缀 `/api`，除登录和健康检查外要求会话 Cookie。JSON 字段使用 snake_case；时间为 UTC RFC 3339；ID 是不透明字符串。列表使用 limit（默认 20，1–100）及 opaque cursor，返回 `{items, next_cursor}`，最后一页 next_cursor=null。

## 路由

| 方法及路径 | 行为与响应 |
| --- | --- |
| POST /api/auth/login | `{password}`；200 `{authenticated:true}` 并设置会话 Cookie；401 登录失败；429 限速 |
| POST /api/auth/logout | 删除会话、清 Cookie，204 |
| GET /api/auth/session | 200 `{authenticated:true}`；未登录 401 |
| GET /api/feeds | 分页返回订阅摘要及最近任务状态 |
| POST /api/feeds | 创建订阅与源，201 返回完整 feed，并持久化初次刷新任务 |
| GET /api/feeds/{id} | 返回完整 feed、来源状态、活动任务和 snapshot 状态 |
| PUT /api/feeds/{id} | 全量更新配置，200 返回 feed，触发刷新；必须携带 config_version，过期返回 409 |
| DELETE /api/feeds/{id} | 删除订阅、来源、缓存和任务，204 |
| POST /api/feeds/{id}/refresh | 202 `{job_id,status}`；已有活动任务则返回该任务 |
| GET /api/jobs/{id} | 返回任务、各源成功/失败统计、开始结束时间、错误码 |
| GET /api/feeds/{id}/items | 对当前已发布结果分页；无快照返回空列表并附 snapshot_ready=false |
| POST /api/feeds/{id}/token/reset | 200 `{output_url}`，立即撤销旧令牌 |
| GET /rss/{token}.xml | 无管理登录要求；200 RSS 2.0，支持 ETag/If-None-Match 返回 304 |
| GET /api/health | 保留现有 200 `{"status":"ok"}` 语义，仅进程存活 |
| GET /api/ready | 数据库连接、迁移和调度器已就绪为 200，否则 503；不依赖上游是否在线 |

## 配置与结果

创建请求示例：

```json
{
  "title": "我的订阅",
  "description": "合并后的节目与文章",
  "interval_minutes": 30,
  "max_items": 500,
  "sources": [
    {"url": "https://example.com/feed.xml"},
    {"url": "https://example.org/atom.xml"}
  ]
}
```

每个 feed 必须有 1–100 个唯一来源。省略刷新间隔和条目上限使用默认值；标题必填。PUT 的 sources 为完整有序列表，已有来源携带 id，新来源省略 id，被移除的 id 删除；拒绝不属于该 feed 的 id。后端规范化 URL 后检查重复。

feed 返回 id、上述配置、config_version、created_at、updated_at、next_fetch_at、output_url、last_published_at、snapshot_ready、published_config_version、active_job 和 sources。source 返回 id、url、position、title、status（pending/ok/error）、last_attempt_at、last_success_at、last_error_code；错误显示时不包含秘密 URL。URL 语法和网络安全校验失败同步返回 422；上游不可达或无效 XML 作为异步任务结果呈现，创建仍成功。

任务状态为 queued/running/succeeded/partial/failed/interrupted；job 返回 feed_id、config_version、source_total、source_succeeded、source_failed、started_at、finished_at。前端有活动任务时每 2 秒轮询，页面隐藏时暂停，结束后刷新 feed 与预览。

预览条目包括 id、title、link、summary_html（已清洗）、published_at、source_title、source_url（去除秘密参数）、enclosure（url/type/length，可空）、podcast_metadata。分页绑定快照 generation，响应携带 generation；游标对应快照过期返回 409 `snapshot_changed`，客户端重新加载第一页。

RSS Content-Type 为 `application/rss+xml; charset=utf-8`；未知、已撤销或已删除令牌返回 404；首次未生成快照返回 503 和 Retry-After: 30；已有快照即使后台失败仍返回 200。令牌和管理数据使用 Cache-Control: no-store；RSS 使用 Cache-Control: private, no-cache，并在日志隐藏令牌路径。

## 错误

```json
{"error":{"code":"validation_error","message":"Invalid input","fields":{"interval_minutes":"out_of_range"}}}
```

message 仅用于诊断，界面按 code 与 fields 翻译，不将英文错误直出为主要提示。常用状态：400 请求损坏、401 未登录、404 不存在、409 配置或快照冲突、422 校验失败、429 限速、503 尚未就绪。抓取错误码包括 source_unreachable、source_timeout、source_forbidden、source_too_large、source_invalid_xml、source_unsupported_format；内部错误不返回 SQL、凭据或堆栈。

## 实现补充与验收

实际返回在上述契约上补充了以下字段，均为向后兼容的新增：

- feed 与 feed 摘要：`snapshot_generation`、`item_count`、`last_job_status`。
- 完整 feed：`active_job`（含逐来源执行明细）。
- 任务：`trigger_kind`、`requested_at`、`last_error_code` 和 `sources` 明细。
- 条目：`podcast_metadata` 始终为对象；无 enclosure 时为 `null`。

实现细节：

- 列表 `limit` 默认 20、最大 100；游标为不透明 base64url JSON。
- 快照游标绑定 generation；发布新 generation 后旧游标返回 409 `snapshot_changed`。
- 管理 API 的变更请求严格要求 `Origin` 与 `PUBLIC_BASE_URL` 完全一致，并限制 JSON 请求体为 1 MiB。
- 响应统一带 `Cache-Control: no-store`、`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、CSP 和 Permissions-Policy；RSS 的 Cache-Control 为 `private, no-cache`。
- 所有时间以 UTC RFC 3339 返回，空时间字段为 `null`。

集成测试覆盖登录、限速、CSRF、创建/更新/删除、配置版本冲突、刷新去重、部分失败、首次全部失败、RSS/ETag/304、令牌重置、预览分页、旧快照游标、会话退出、配置竞争和删除竞争；同一套 API 测试在 SQLite 与 PostgreSQL 上通过。

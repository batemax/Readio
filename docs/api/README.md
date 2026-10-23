# HTTP API

完整路由、字段、错误码与分页规则见 [RSS 合并 API 契约](rss-merge-mvp.md)。

## 公开接口

- `GET /api/health`：进程存活，返回 `{"status":"ok"}`，不检查数据库或上游。
- `GET /api/ready`：数据库连通且调度器已启动时 200，否则 503。
- `POST /api/auth/login`、`POST /api/auth/logout`、`GET /api/auth/session`：单用户会话。
- `GET /rss/{token}.xml`：公开合并 RSS，支持 ETag/If-None-Match。

## 管理接口

以下接口要求会话 Cookie，写入请求还要求与 `PUBLIC_BASE_URL` 一致的 `Origin`：

- `GET/POST /api/feeds`
- `GET/PUT/DELETE /api/feeds/{id}`
- `POST /api/feeds/{id}/refresh`
- `GET /api/feeds/{id}/items`
- `POST /api/feeds/{id}/token/reset`
- `GET /api/jobs/{id}`

所有响应使用 JSON snake_case、UTC RFC 3339 时间；错误格式为 `{"error":{"code","message","fields"}}`。列表限制 1–100 条并使用 opaque cursor。

# HTTP API

## 已实现

`GET /api/health`

成功：HTTP 200，Content-Type 为 `application/json; charset=utf-8`，响应：

```json
{"status":"ok"}
```

仅表示 HTTP 服务可响应，不检查数据库或上游订阅源。

## 待设计

订阅源、合并 Feed、刷新状态、RSS 输出与鉴权。实现前定义请求、响应、校验、错误码和分页规则。

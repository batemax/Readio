# 0004：MVP 实现依赖与验收边界

日期：2026-10-18；状态：已采用。

## 背景

按 docs/design/rss-merge-mvp.md 实现完整 MVP，需要选择 SQLite/PostgreSQL 驱动、HTML 清洗、令牌加密、前端国际化和容器基础镜像，并留下可复现的验收证据。

## 选择

- Go 依赖：modernc.org/sqlite v1.60.1（纯 Go、无 cgo）、pgx/v5 v5.11.0、google/uuid v1.6.0、golang.org/x/crypto v0.58.0（bcrypt）、golang.org/x/net v0.61.0（HTML 清洗）。
- 前端依赖：vue-i18n 11.4.16；Vue 3.5.44、Vite 7.3.7、TypeScript 5.9.3、vue-tsc 3.3.13，均写入 package-lock.json。
- 容器基础镜像：node:22.23.3-alpine3.24、golang:1.27.2-alpine3.24、alpine:3.24.2、postgres:17.11-alpine3.24。
- SQLite 使用 WAL、外键、单写入连接；PostgreSQL 使用连接池与事务行锁。Goose SQL 用 go:embed 打包。
- 摘要清洗使用 x/net/html 允许列表，不引入运行时前端 sanitizer；RSS 由 encoding/xml 结构体生成。
- 生产抓取保持严格 SSRF：仅公网 HTTP(S) 标准端口、禁用环境代理、校验全部解析地址并固定已验证 IP。测试通过注入传输/测试网络验证，不增加生产环境放宽开关。
- Docker 运行镜像非 root、只读根文件系统，只挂载 `/data` 和 `/tmp`。

## 影响

- modernc SQLite 避免 cgo 并简化静态构建，但数据库繁忙时写事务串行；单实例约束不变。
- PostgreSQL 验证需要真实实例，测试库需独立；跨包测试使用 `-p 1` 避免共享库互相清理。
- 当前宿主 DNS 将公网域名解析到 `198.18.0.0/15`，严格 SSRF 会按设计拒绝；浏览器与容器验收使用 Docker 测试网络中的受控公网地址，真实公网域名抓取仍需在正常 DNS/出站环境验证。
- 临时 `cmd/devserver` 仅用于本机验收，不属于部署产物，提交前删除。

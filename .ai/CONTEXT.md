# 当前上下文

更新时间：2026-10-23（Asia/Shanghai）

## 目标

构建可自部署的 Podcast XML/RSS 合并和管理软件，Go 后端，Vue 前端；按设计文档完成功能开发、自动化测试与验收。

## 已实现

- 配置校验、SQLite/PostgreSQL 连接、Goose 双数据库迁移和启动接入。
- 单用户 bcrypt 密码、会话摘要、登录限速、严格 Origin 校验、订阅令牌加密与重置。
- SSRF 安全抓取：公网 HTTP(S) 标准端口、全部地址校验、受控 DNS Dial、条件请求、重定向/超时/10 MiB 限制。
- RSS 2.0/Atom 1.0/播客解析、日期与链接规范化、HTML 白名单清洗、GUID/链接/后备键去重、稳定排序、缓存截断、RSS 2.0 + iTunes 输出。
- 持久化调度：每 15 秒扫描、单订阅唯一活动任务、4 路来源并发、304、部分失败保留、配置版本竞争、删除竞争、重启恢复。
- 管理 API、公开令牌 RSS（ETag/304、503 未发布）、健康/就绪、SPA 静态文件、安全响应头。
- Vue 管理界面：登录、订阅 CRUD、来源排序/批量添加、输出复制/刷新/重置/删除、预览分页、音频、会话恢复、zh-CN/en、桌面与 375px 移动端、键盘与确认弹窗。
- Docker 多阶段镜像、只读根文件系统、非 root、SQLite 与 PostgreSQL Compose、备份恢复说明。

## 已执行验证

- `gofmt -l .`、`go vet ./...`、`go test ./...` 通过（SQLite）。
- 使用真实 PostgreSQL 17.11：`go test -p 1 ./...` 通过；覆盖迁移、存储契约、API。
- 前端 `npm ci`、`vue-tsc --noEmit`、`vite build` 通过。
- Chrome 无头浏览器：1280×900、375×812；登录、新建/编辑、校验聚焦、预览、音频、重置弹窗与 Escape、中英文切换、刷新保留语言/会话、无水平溢出。
- Docker：镜像构建成功；SQLite 与 PostgreSQL Compose 都完成创建订阅→抓取→RSS→重启保留数据；SQLite 卷备份恢复、PostgreSQL `pg_dump` 恢复均通过。最终代码重建镜像后再次执行两种数据库容器验收，结果一致。
- 生产镜像抓取使用受控公网地址 `93.184.216.34` 指向测试 RSS 容器，未启用任何 SSRF 放宽；当前宿主 DNS 将公网域名解析为 `198.18.0.0/15`，严格策略按设计拒绝。

## 限制

- 单实例；同一数据库不能多实例调度。首期不含多用户、OPML、自定义过滤、内网源、跨数据库自动迁移。
- 当前宿主无法直接验证真实公网域名抓取，需在正常 DNS/出站环境复验。
- 临时工具链在 `/tmp/readio-toolchain`（Go 1.27.2、Node 22.23.3、npm 缓存、Playwright core），不在仓库或系统 PATH 中。
- 临时验收 devserver 已删除，不属于提交内容。

## 设计状态

- docs/design/rss-merge-mvp.md、docs/api/rss-merge-mvp.md、docs/architecture/data-model.md、docs/design/ui/rss-merge-mvp.md、deploy/design.md 均已更新为已实现，并附验收结果。
- 依赖与镜像版本记录在 README、.ai/decisions/0004-mvp-implementation-stack.md。

## 下一步

1. 待：在具备正常公网 DNS/出站的环境复验真实 RSS 域名（当前宿主无法完成）。
2. 功能提交 c5286b5 及收尾记录已推送至 origin/codex/rss-merge-mvp，已建立上游跟踪。

临时 devserver 已删除；验收容器、测试网络、临时卷与宿主测试服务均已清理；最终 `scripts/check.sh`、`git diff --check` 与 PostgreSQL 测试均通过。

## 本轮提交核对（2026-10-23）

已核对当前改动均为 RSS 合并 MVP、部署及配套文档；环境示例为占位值，构建产物和依赖目录被忽略。原临时 Go 工具链及模块缓存不完整，本轮重新下载至 /tmp/readio-commit-toolchain、/tmp/readio-commit-gopath 后执行检查。历史 PostgreSQL、浏览器及容器验收记录保留，本轮不将其计作重新执行。

本轮 scripts/check.sh 已通过：格式、go vet、Go 测试（SQLite）、前端类型检查及生产构建、git diff --check。本轮未重跑 PostgreSQL、浏览器、Docker 或真实公网域名验收。

推送状态：用户明确确认 batemax/Readio 目标后，git push -u origin codex/rss-merge-mvp 成功；已解除此前审批阻碍。本轮仅推送和更新收尾记录，未重跑构建及测试。

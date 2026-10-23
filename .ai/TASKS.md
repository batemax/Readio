# 任务清单

## 已完成

- [x] 建立前后端基础结构、设计目录、AI 规范与收尾流程。
- [x] 确认首期范围：单用户、多合并订阅、RSS/Atom/播客、SQLite/PostgreSQL、zh-CN/en、Docker。
- [x] 完成整体、API、数据模型、页面与部署设计，创建 `codex/rss-merge-mvp` 分支。
- [x] 安装 Go/Node 临时工具链，生成 `frontend/package-lock.json` 并纳入本轮提交，前端构建通过。
- [x] 编写 SQLite/PostgreSQL 初始迁移并接入启动；验证空库、重复启动和 Goose 版本记录。
- [x] 实现存储契约、订阅 CRUD、来源缓存、快照发布、任务与会话。
- [x] 实现单用户鉴权、会话、登录限速、Origin 校验、令牌加密/轮换。
- [x] 实现 SSRF 安全抓取、条件请求、超时、重定向、响应大小限制和错误码。
- [x] 实现 RSS/Atom/播客解析、清洗、去重、稳定排序、截断和 RSS 2.0/iTunes 输出。
- [x] 实现持久化调度、来源并发、部分失败保留、配置竞争、删除竞争和重启恢复。
- [x] 实现管理 API、公开 RSS、健康/就绪、SPA 与安全头。
- [x] 实现 Vue 管理界面、i18n、响应式、预览、音频与确认弹窗。
- [x] 通过 SQLite/PostgreSQL 自动化测试、Chrome 桌面/375px 验收。
- [x] 提供 Dockerfile、双数据库 Compose、备份升级说明，并完成容器与恢复演练。

## 待办

- [x] 删除临时 `backend/cmd/devserver`，停止并清理验收容器、测试网络、临时卷/数据库。
- [x] 运行最终 `scripts/check.sh`、`git diff --check`，核对变更范围。
- [ ] 在具备正常公网 DNS/出站的环境复验真实 RSS 域名抓取（当前宿主 DNS 返回保留地址）。
- [x] 提交 codex/rss-merge-mvp 功能改动（c5286b5），通过提交前检查。
- [ ] 推送 codex/rss-merge-mvp；自动审批拒绝，等待用户明确授权目标 git@github.com:batemax/Readio.git。

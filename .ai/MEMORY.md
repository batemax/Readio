# 长期记忆

- 项目名：Readio；可自部署的 Podcast XML/RSS 合并与管理软件；Go 后端 + Vue 3 前端。
- 中文为当前文档和协作语言；代码标识符使用英文。每个工作单元完成后按 AGENTS.md 更新上下文、记忆、任务、决策和日志。
- 首期范围已实现：单用户密码管理、多个合并订阅、RSS/Atom/播客、默认 30 分钟刷新与 500 条缓存、GUID 优先去重、失败保留旧输出、zh-CN/en 界面、音频预览。
- 数据库默认 SQLite，可配置 PostgreSQL；单应用实例。Goose 维护双数据库 SQL 迁移，Go 最低 1.26.0；SQLite 用 WAL/外键/单写入连接，PostgreSQL 用连接池与事务锁。
- 安全边界：管理员密码仅保存 bcrypt 哈希；会话只存摘要；订阅令牌 32 随机字节、SHA-256 索引、AES-256-GCM 加密；写请求严格同源 Origin；公开抓取仅公网 HTTP(S) 标准端口，校验全部解析地址并固定已验证 IP，禁用环境代理。
- 部署：多阶段 Docker 镜像，uid 10001 非 root，只读根文件系统；`compose.yaml` 默认 SQLite，`compose.postgres.yaml` 覆盖 PostgreSQL；备份必须包含 APP_SECRET。
- 已锁定依赖：Goose 3.29.0、modernc SQLite 1.60.1、pgx 5.11.0、Vue 3.5.44、vue-i18n 11.4.16、Vite 7.3.7；容器基础镜像固定为 Node 22.23.3、Go 1.27.2、Alpine 3.24.2、PostgreSQL 17.11。
- 2026-10-18 已通过 SQLite/PostgreSQL 存储与 API 测试、Chrome 桌面/375px 浏览器验收、两种数据库容器及备份恢复演练。当前宿主 DNS 返回保留地址，真实公网域名抓取未在宿主验证；容器验收使用受控公网地址，生产 SSRF 边界未放宽。

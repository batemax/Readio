# Readio

可自部署的 Podcast RSS/XML 合并与管理软件，采用 Go 后端和 Vue 3 前端。

当前阶段：项目骨架。已提供健康检查和基础页面；订阅 CRUD、抓取、去重、合并输出、持久化与鉴权尚未实现。

## 目录

```text
backend/           Go HTTP 服务、业务模块与数据库迁移
frontend/          Vue 3 + TypeScript + Vite
docs/              产品、架构、设计、接口和开发规范
.ai/               AI 上下文、记忆、决策与操作日志
scripts/           本地检查脚本
deploy/            自部署配置与说明
AGENTS.md          AI 开发入口与强制收尾规则
```

## 本地开发

需要 Go 1.22+、Node.js 22.12+ 和 npm。版本为初始开发基线，依赖锁定后应随项目维护。

```sh
cp .env.example .env
make backend
# 另一终端
cd frontend
npm install
npm run dev
```

后端默认 http://localhost:8080，前端默认 http://localhost:5173。
Vite 将 `/api` 代理至后端；`GET /api/health` 返回 `{"status":"ok"}`。
后端支持 `HTTP_ADDR` 环境变量；`.env` 不会自动加载，修改后需自行导出变量。

```sh
make check
```

检查需要本地工具链及已安装的前端依赖。首次 `npm install` 后保留并提交 `package-lock.json`。

开发前阅读 [AGENTS.md](AGENTS.md)、[当前上下文](.ai/CONTEXT.md) 和 [开发规范](docs/development/standards.md)。

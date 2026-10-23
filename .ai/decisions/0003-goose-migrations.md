# 0003：采用 Goose 管理双数据库迁移

日期：2026-10-18；状态：已采用并完成双数据库验证。

## 背景

用户明确要求加入 Goose，并增加数据模型设计。项目默认 SQLite，同时支持 PostgreSQL，需要统一记录数据库迁移执行状态。

## 选择

锁定 github.com/pressly/goose/v3 v3.29.0，使用实例级 Provider 和默认 goose_db_version 表；SQLite/PostgreSQL 分目录维护同版本 SQL，替换概要设计中的自建 schema_migrations。最低 Go 从 1.22 提升到该版本要求的 1.26.0。

详细设计单独维护 docs/architecture/data-model.md，补齐字段类型、空值、默认值、索引、外键和事务；新增快照预览行与逐来源任务结果，保证预览一致性及可定位的抓取状态。

## 影响

不引入 Goose CLI 或其他数据库驱动；go.mod/go.sum 锁定实际依赖。初始 SQL 已落地，启动时连接数据库并调用 Migrate，迁移失败阻止启动。Goose 版本表并非完整失败审计或迁移文件校验和机制，已发布 SQL 保持不变，失败使用应用日志诊断。

本地临时工具链放在 /tmp，不修改系统安装。SQLite 与 PostgreSQL 17.11 真实实例均完成空库迁移、重复启动、业务存储契约和容器验证。

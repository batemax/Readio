# 存储适配

默认 SQLite，可选 PostgreSQL；存储契约、SQL 迁移与两套数据库适配已实现。

已引入 Goose v3.29.0，要求 Go >=1.26.0。`Migrate(ctx, db, driver, migrations)` 接收已打开的 `*sql.DB` 和根迁移文件系统，按 sqlite/postgres 子目录运行待执行迁移；调用方必须处理错误并停止启动。使用实例级 Provider，版本由 Goose 默认表记录。

启动时打开数据库、执行 go:embed 迁移并恢复中断任务。SQLite 使用 WAL/外键/单写入连接，PostgreSQL 使用连接池；详细字段、索引和事务见 [数据模型](../../../docs/architecture/data-model.md)。

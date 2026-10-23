# 数据库迁移

使用 Goose v3.29.0，最低 Go 1.26.0；SQLite 与 PostgreSQL 初始迁移均已落地。

按 sqlite/ 和 postgres/ 两套目录维护相同版本及业务语义，初始文件为 00001_init.sql，包含 `-- +goose Up` 与 `-- +goose Down`。Goose 自动创建 goose_db_version；不再维护自定义 schema_migrations。已发布迁移不得编辑，后续改动新增版本。

`embed.go` 将 SQL 打包进二进制；启动时 `internal/storage` 连接数据库并调用 `Migrate`。迁移失败会阻止服务就绪；升级前备份，禁止启动时自动执行 Down。

完整数据字典与迁移约定见 [数据模型设计](../../docs/architecture/data-model.md)。

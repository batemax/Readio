# 开发规范

## 代码

Go 使用 gofmt，显式处理错误，通过 context 控制 I/O 超时；HTTP 层不承载合并业务逻辑。TypeScript 开启 strict；Vue 使用 Composition API，区分 API 访问与页面状态。

配置来自环境变量，不提交秘密值。外部网络输入、XML、URL 和上传内容必须验证。新增依赖需说明目的并提交对应锁文件。

## 验证

后端修改运行 gofmt、go vet 和相关 go test；前端修改运行 npm run build，交互变化按风险做浏览器验证。业务规则应有有意义的测试，骨架和纯占位文档无需机械添加测试。

无法运行时记录具体缺失环境，不声称通过。提交前检查 git diff --check 和无关变更。

## 文档与 AI

接口、配置和行为变化同步文档。按 AGENTS.md 每次工作完成后更新上下文、核对记忆、维护任务及日志。

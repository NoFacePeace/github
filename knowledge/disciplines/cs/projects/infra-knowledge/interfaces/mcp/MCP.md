# MCP 检索工具

知识库通过 MCP 提供最多 20 个只读查询工具。实例实际开放的工具取决于启用的后端能力，可通过 `tools/list` 查看。

## 1. 仓库查找

查询方式与候选结果的用法见[仓库查找](../../retrieval/repositories/Repositories.md)。

| 工具 | 用途 |
| --- | --- |
| `list_repos` | 按名称、CMDB 路径或描述查找已注册仓库，也可分页浏览。 |
| `find_repos_by_metric` | 按完整指标名或显式别名精确查找候选仓库。 |

## 2. 文档检索

| 工具 | 用途 |
| --- | --- |
| `list_documents` | 列出指定仓库的文档目录，可按标题、标签和版本筛选。 |
| `get_document` | 按文档 ID 读取全文，一次可读取最多三个已知 ID。 |
| `search_documents` | 在单个仓库内融合关键词和向量召回，返回命中章节及来源。 |
| `get_chapter` | 按章节 ID 读取正文和来源。 |

`list_documents` 和 `search_documents` 省略 `commitSha` 时使用最近一次成功发布的可读文档批次。分页或后续读取可复用返回的 `resolvedCommitSha` 来固定版本。虚拟仓库无需指定 Git 版本。

## 3. 代码图谱

| 工具 | 用途 |
| --- | --- |
| `query_codebase` | 查询图谱节点、关系、路径和影响范围。 |
| `read_code_node` | 读取图谱节点对应的源码片段。 |

## 4. 源码查询

| 工具 | 用途 |
| --- | --- |
| `list_repo_files` | 列出指定目录的直接子项。 |
| `find_repo_files` | 递归匹配仓库内的文件路径。 |
| `read_repo_files` | 读取指定文件或行段。 |
| `search_repo_code` | 按文本或正则搜索源码，返回路径、行号和匹配内容。 |

## 5. 运行时

| 工具 | 用途 |
| --- | --- |
| `list_alerts` | 分页查询监控平台的告警事件。 |
| `get_alert_detail` | 按告警 ID 查询事件、规则、触发规则的指标数据源和候选仓库。 |
| `get_repo_data_sources` | 查找仓库关联的指标和日志数据源。 |
| `query_logs_dedup` | 按 CMDB 路径和时间范围查询日志，返回去重分组和样本。 |
| `query_metrics` | 执行 PromQL 即时或范围查询，支持批量查询。 |
| `search_trace` | 查找 Trace、Span 或操作名称。 |
| `trace_detail` | 按 Trace ID 展开单条链路的 Span。 |
| `get_service_deployments` | 按 CMDB 路径查询当前生产部署及完整 Git SHA。 |

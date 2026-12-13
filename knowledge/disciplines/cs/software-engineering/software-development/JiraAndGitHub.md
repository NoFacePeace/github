# Jira 与 GitHub

## 1. 管理能力映射

| 管理需要 | Jira | GitHub |
| --- | --- | --- |
| 工作范围 | Project | Projects |
| 大型交付与功能 | Epic、Story 或团队配置的工作项类型 | 父 Issue、子 Issue，以及可用的 Issue 类型或标签 |
| 任务与缺陷 | Task、Bug、Subtask | Issue、子 Issue、类型或标签 |
| 待办与进度 | Backlog、Board、Sprint | Projects 的列表或看板视图、Iteration 字段 |
| 状态与流转 | Workflow 配置状态、转换及规则 | Projects 的 Status 字段与自动化 |
| 阶段与版本 | 版本和发布管理 | Milestones 跟踪目标，Releases 发布版本和说明 |
| 代码、评审与构建 | 通过开发工具集成关联 | Repository、Pull Request、Actions |
| 设计文档 | 链接 Confluence 或其他文档来源 | 仓库 Markdown、Wiki 或外部文档链接 |

上表按管理目的对应。工作项层级和字段取决于团队配置。Jira 的状态转换规则与 GitHub Projects 的字段更新能力有差异，映射时应结合实际流程。

## 2. GitHub 单独使用

用父 Issue 汇总功能，子 Issue 跟踪具体工作，Projects 维护状态与迭代。通过 PR 关联实现工单，使用 Milestones 跟踪阶段目标，使用 Releases 记录发布版本。设计文档可以随代码差异一同评审。

## 3. Jira 与 GitHub 并用

一种分工是以 Jira 为需求、执行状态、迭代和交付范围的主记录，GitHub 保存代码、PR、构建和发布产物。PR 引用 Jira 工作项编号，Jira 工作项关联设计、PR、测试和发布证据。一次发布的版本记录应关联对应的交付范围和 GitHub Release。

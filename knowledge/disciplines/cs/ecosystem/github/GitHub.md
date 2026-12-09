# GitHub

GitHub 提供 Git 仓库托管、代码评审和研发协作。需求、设计和测试说明可以写在仓库的 Markdown 文档里，实际工作用 Issue 分派与跟踪。

## 1. Issue 类型与标签

Issue 是工作记录，可以用来跟踪功能、任务、缺陷和待处理问题。组织仓库可为一条 Issue 选择一个类型，常见的组织默认类型是 `Feature`、`Task` 和 `Bug`。仓库标签可同时标记多个维度，例如给 `Bug` 加上 `area:reimbursement` 和 `priority:high`。

需要拆分工作时，可以在功能 Issue 下建立子 Issue，分别分派实现与验证任务。

## 2. Projects 与 Milestones

| 功能 | 用途 | 示例 |
| --- | --- | --- |
| Projects | 按负责人、优先级和状态汇总工作，可覆盖多个仓库。 | 「报销系统」看板覆盖首版和后续迭代。 |
| Milestones | 按仓库归拢计划在同一版本或截止日前完成的 Issue 和 PR，以关闭条目的比例显示进度。 | `v1.0` 里程碑跟踪首版工作。 |

同一条 Issue 可以同时出现在 Project 看板和仓库的 Milestone 中。

## 3. Pull Request 与交付

Pull Request 用于评审代码或文档变更，并展示自动化检查。开发 PR 可以关联需求或任务 Issue。使用 `Closes #42` 时，PR 合入默认分支会关闭对应 Issue。若工作还需要独立测试或业务验收，可只引用 Issue 编号，验收通过后再关闭。

## 4. Issue 与 Pull Request 模板

- Issue 模板放在 `.github/ISSUE_TEMPLATE/`，可用 Markdown 模板或 YAML 表单。仓库的 Issue 模板编辑器提供 Bug report 和 Feature request 等选项，模板进入默认分支后可在新建 Issue 时选择。
- Pull Request 模板可放在 `.github/pull_request_template.md`，用于预填变更说明、验证方式和关联工作。

# 开发、验证与交付：测试方案

[功能说明](../features/engineering.md) · [技术方案](../designs/engineering.md) · [产品测试方案](product.md)

## 验收场景

F-038：固定依赖和构建入口可用；文档改动只运行适用检查；代码/未知变更运行完整 PR 路径；失败和取消保留失败状态与清理；原生打包不自动发布正式版本。

## 已有入口

[工程辅助回归](../../tests/harness/test_project_layout.py)、[Makefile](../../Makefile)、[PR CI](../../.github/workflows/ci.yml) 与 [扩展回归](../../.github/workflows/regression.yml)。运行方式及边界见产品测试方案。实际运行结果以对应 PR 或 CI 证据为准。

## PR 并行检查

[分片回归](../../tests/harness/test_ci.py) 按 runner 的当前清单核对 core gate 无遗漏、无重复，每个分片都有实际命令；汇总状态必须拒绝缺失、失败、取消及未经文档路径授权的跳过。软件检查保留 `make test lint` 的全部入口、prompt、Web Access、required CI 的 capabilities 场景和定向 race。Intelligent UI 的取消/提交、宿主参数权威、RPC opt-in 与 SSE 撤权回归在 Agent、SQLite、Web、Bridge 包中启用 race；`startup-ui` 继续运行真实 CSP 下的流式预览及既有交互门禁，harness 防止遗漏这些包、入口和浏览器依赖。`connected-apps` 与 `connected-apps-app` 并行覆盖 `make test-connected-apps` 的全部入口，`browser-infra` 与 `browser-apps` 并行覆盖 `make test-browser` 与 `make test-infra`，`web-access-race` 与 `web-plugins` 并行覆盖 `make test-web-access` 与 Web 插件门禁；纯 JS 分片（`frontend`、`provider`）跳过 Go 工具链与 Linux 沙箱依赖安装，防止发布空 Go 缓存。每个分片使用独立 checkout、构建、一次性测试二进制缓存和证据目录，继续由 process owner 验证源状态及取消清理。软件与系统分片的外层时限以 workflow 为准。Memory 的 SQLite 子集复用已有 race 清单执行器，通过 `--shard 1/2` 与 `--shard 2/2` 在 `memory-context` 与 `memory-race` 两个分片间按实测耗时均衡执行，每个分片最多三个独立进程；按原名称模式动态发现测试，以执行回执核对全部 root 恰好一次，保留每进程 race／count／10 分钟 Go 时限。`test_race.py` 覆盖新 root 自动进入、分片合并无遗漏无重复、缺失和重复回执均拒绝通过；不得跳过测试或忽略取消来满足时限。GitHub 的 `Ubuntu checks` 必须等待全部选中分片；不以单个分片通过代替整个 PR 通过。

五分钟目标使用完整远端 workflow 起止时间验证，同时区分排队、安装与实际检查时间；冷缓存、外部服务和 hosted runner 排队不能通过删除覆盖或放宽断言规避。文档-only 仍实际执行文档检查，并产生同名 required status。

用[首次回复旅程](product.md#critical-user-journeys)核对实际打包、安装和首次对话。暂时移走安装副本的 Artifact 插件清单，通过普通 CLI 验证写入被拒绝，数据库没有激活图或 Artifact。恢复文件后核对独立的默认组合清单及正常对话和重启恢复。

四个必需的 `channels-web-*` 分片覆盖 Preferences 交互、设置一致性、账户/API 连接和任务导航。`test_required_and_extended_web_channels_execute_the_same_disjoint_actions` 核对必需和扩展工作流都覆盖完整 Web 行为清单，每项运行一次。布局断言、通知 CAS／丢失确认／无脚本回退和真实模型连接仍由浏览器与 HTTP 场景验证。CI 无法检查未提交的代码；本地修复清单、PR 范围及合并后部署的 revision／资源核对记录在 PR，而非用文档字串测试替代。

Main 交接回归等待实际 `reply_committed` 通知后检查两条持久回复，Worker 在整个断言期间保持阻塞；保留五秒测试挂起保护；假模型按协议同时识别原生 ToolResult 和响应式 Main 的 runtime tool_results 证据，按最近普通用户输入作答，不把合法的异步投递当成模型错误。原生下拉的外部点击检查等待弹层完成打开后再点击，保留关闭与焦点断言，不通过人工关闭掩盖失败。

## 工程基础重构回归

`internal/llm/architecture_test.go` 使用 `go list` 的实际传递依赖保护模型边界：`llm` 共享契约不依赖适配器、`provider` 协议不依赖 Steward 领域状态，`account` 与 `sqlite` 不依赖 `bridge`。该检查随 Go 包测试进入每次代码 PR，间接引入的越界依赖也会失败。

F-039：`internal/agent/sqlite/foundation_test.go` 验证流暂停时状态查询与跨进程回收、Web Run 失败后的下一条请求、流式预览无逐片状态写入、trace 写失败诊断和内部错误 cause。`internal/app/runtime_test.go` 验证实际能力依赖修复后可重试且只发布成功 registry。Task/CodeMode 相关既有暂停、Child、重放、未知副作用和 SIGKILL 测试必须继续通过；使用 race 检查受影响并发边界。

[渠道观察器回归](../../tests/harness/test_channels.py) 使用真实 SQLite WAL 连接，在两次查询之间提交 Run 完成和新投递，验证等待条件使用一致快照，并验证成功、查询异常均关闭连接。系统测试中的连接关闭继续保留事务提交/回滚语义。

调度查询优化复用 `internal/agent/sqlite/scheduler_test.go` 的默认容量、跨进程额度、过期所有权和公平性回归，以及 capacity/scheduling system gates。容量 gate 在同一持久化目录执行三批各 1,000 个 Child，记录逐批耗时并检查唯一身份、既有并发上限、预设业务失败和租约回收；不新增不稳定的绝对时间断言。

Race 入口在 SQLite 分片之前分别运行 Bridge 与诊断记录器包，避免压力分片挤占 RPC / 100 ms 诊断写入契约的 CPU 时间。测试断言、生产时限与 `-race -count=1 -timeout=15m` 保持；harness 核对完整入口和两个分组入口都覆盖全部包且无遗漏或重复。失败日志尾部直接出现在 CI 输出中，被取消的兄弟分片不覆盖原始失败摘要；完整日志继续留在 artifact。

## Go 模块化重构验收（F-040）

| 范围 | 必须保持的行为 / 已有入口 |
| --- | --- |
| 包和接口边界 | `go test ./...` / `go vet ./...` 验证调用方编译；Computer 新适配器实现 LifecycleStore；App 不暴露 SQLite DTO 和执行访问器。 |
| CLI 语法与生命周期 | `cmd/steward/command_test.go` 独立列出合法/非法形式，非法命令在创建状态前拒绝；已有 metadata/control/barrier 用例；startup/main/account/operations system 场景驱动实际 CLI。 |
| Computer 事务 | `agent/sqlite/computer_test.go`、`computer_use_test.go` 通过新适配器验证过期 Code owner、重复计划、恢复/取消、checkpoint 与 fenced event；该跨模块集成测试留在事务权威处。 |
| 运维只读报表 | `agent/sqlite/operations_test.go` 验证真实状态库的计数、trace 和脱敏字段；operations system gate 验证实际 CLI。 |
| Task 接纳与执行 | 既有 tasks/task_control/task_completion 测试验证 receipt 重用、epoch、continue 新 Root、暂停/取消与失败 rollback；拆 helper 不新增事务。 |
| Web 和模型设置 | web package tests 与 channels system gate 验证认证、CSRF、JSON/form/multipart、模型选择、账户与关闭；HTTP 路由/字段不变。 |
| 能力组装 | `app/runtime_test.go` 验证失败不发布部分 registry、修复后可重试；core 工具/CodeMode/Child 场景验证冻结能力与真实调用路径。 |

跨模块变更运行既有 `make test lint` 和相关 core system gates；Computer/Task claim 与取消相关场景运行定向 race。环境导致的未执行、失败和跳过独立报告，不以编译成功代替行为验证。不为拆文件新增测试框架。

开源治理验收：`make lint` 检查 GitHub workflow；HTML 图片链接回归防止 README 引用失效，正式 Ghost 图标通过真实 Chromium 首帧像素核对；startup gate 实际打包、解压、安装并核对项目/Web/Go notices。`make audit` 记录当前漏洞库结果，网络失败与漏洞发现均不能记为通过。远端分支清理需要保存原 SHA、合并证据或所有者明确退役授权、经独立恢复验证的 Git bundle 和带 lease 的删除记录；管理权限不足应明确报告。

手动执行 native packages 需实际通过四个平台的启动契约、安装诊断、打包和重新下载后的 checksum 校验；Linux runner 必须安装 Bubblewrap，不能跳过 doctor 的缺失依赖断言。Actions 更新固定完整提交，并核对官方输入/输出兼容性；手动分支构建仍不得创建或发布 release。

## 当前验证限制

上下文契约的必过保护复用现有 Go lane 的 `make test-prompts test-go` 和 capabilities-race lane：首轮 system/history/recall/user 顺序、工具续轮前缀字节一致、同一输入不重复检索、新输入身份重新检索及旧策略重放由所属 Go 回归证明。真实 CLI 召回系统场景另行核对一次冻结与业务/内部摘要轮次，避免把合法压缩当作重复业务执行。

容量门禁的模型元数据持久化偶发失败根因尚未确认，追踪证据见 [PR #118](https://github.com/z-chenhao/steward/pull/118)。后续通过不等于该问题已修复；再次出现时保留具体失败位置、上下文及存储等待证据，不放宽生产时限、写入或恢复保护。

文档检查复用 `scripts/check_docs.py`：页面需可从 README 导航到达，本地链接有效，且遵循当前主题布局、稳定文件名和非日志式章节规则。对应 harness 覆盖违规文档的 CLI 失败与真实协议日期、代码示例的合法使用。内容准确性和有效约束仍须人工审查。

恢复与检查入口的 CI 可达性由 `tests/harness/test_ci.py` 验证：四个必需的 `channels-web-*` 分片须共同执行完整场景清单，包括账户重连、实际 Trace/任务详情和 Memory 检查；维护拒绝原因及隐私恢复回归须继续匹配必需 Memory race 清单。用例文件存在不等于进入门禁。恢复场景直接验证用户动作后的可用状态，不用额外人工修复步骤补齐结果；外部 CLI 夹具按固定官方产物的实际输出维护。

### Apps 竞态分批

Apps 竞态沿用 `tests/system/race.py --part apps` 的实际 Go 动态清单：每进程最多12个 root、最多两个单 CPU 进程，保持 `-race -count=1 -timeout=15m`。required `make test-connected-apps` 在领域包之后运行该阶段；完整 race／packages 阶段也独立分批 App，不重复放回其他包集合。回执须与发现清单恰好一致，缺失／重复／外来／失败或未排空进程均拒绝；skip 明确记录，实际默认组合另由系统入口要求四种场景 terminal 全通过。该 part 使用独立的 `evidence/race-apps`，不覆盖并发 Memory 清单。

# 开发、验证与交付：技术方案

[功能说明](../features/engineering.md) · [测试方案](../test-plans/engineering.md) · [产品测试方案](../test-plans/product.md)

## 当前架构

产品逻辑与测试分属明确模块。Makefile 和现有 system runner 提供本地入口，CI 自动执行这些入口；发布流水线独立准备原生包和草稿发布。

Go 必过检查覆盖上下文顺序与逻辑输入冻结。用 `make test-prompts` 在本地定向校验 system/history/recall/user 顺序、工具续轮消息前缀和新输入重新召回。`capabilities-race` 覆盖 Recall 与 ConversationalRecall 的竞态回归。

Web 的固定资源目录归 `assets.go`，MCP 注册与调用分别维护；系统测试共用的模型 HTTP peer 归 `tests/system/provider_endpoint.py`，不再由渠道 gate 反向导入模型 gate。

调度器在单条 SQL 内物化一次活跃租约集合，供各额度维度复用，避免查询计划按 Agent 反复扫描历史 Run。该集合仅属于当前语句的数据库快照，保留既有 claim 事务、fencing、公平排序与额度配置。

```mermaid
flowchart TD
    S["源码与固定依赖"] --> M["Makefile / system runner"]
    M --> P["PR 软件检查"]
    M --> E["扩展回归 / race"]
    S --> R["显式原生打包 / 草稿发布"]
```

### 运行时边界（F-039）

```mermaid
flowchart TD
    UI["Web / TUI / CLI"] --> Q["只读查询：分页、按 ID、内存投影"]
    UI --> A["单一 Actor / Agent Loop"]
    BOOT["后台依赖准备与重试"] --> READY["成功后发布能力与开放 ingress"]
    READY --> A
    A --> T["统一 Tool Executor / 受信 builtin 目录"]
    T --> TASK["Task 生命周期判断"]
    T --> CODE["CodeMode VM / 重启 / 重放协调"]
    CODE --> T
    T --> SQL["SQLite：claim / fencing / 原子提交"]
    A --> SQL
    SQL --> OUT["持久化结果与 Outbox"]
    STAGE["Artifact 流 / 哈希：事务外，文件锁"] --> SQL
    A --> PREVIEW["临时流式预览"]
    A --> TRACE["有界生命周期轨迹 / 写失败诊断"]
```

- `agent.RunFailure` 仅表示终态失败已提交，Web 可继续处理新请求；基础设施错误不能冒充该类型。CLI 可用 `errors.Is` 检查模型 cause。
- `app.WithEvents` 先交给 UI 生命周期，再在可取消的后台连接循环准备 broker/能力/恢复扫描。入口在准备成功前关闭；失败保留脱敏日志并重试。能力准备仅缓存成功，不为重试生成第二条执行管线。
- `task/transitions.go` 计算继续/停止/完成约束，适配器在同一事务读取权威事实、应用 CAS 并创建或 steering Root。`tool/codemode/execution.go` 定义其消费的持久边界并拥有 VM 重建循环；`agent/sqlite` 实现 SQL、claim 和调用接纳。
- `tool/builtins.go` 是 Host 名称、权限、内部可见性和分发家族的唯一目录。外部 provider 不能注册任意 Host 工具。冻结 ToolSpec 与角色裁减规则保持原有字节和语义。
- `agent.OperationError` 保留 operation、分类和可解包 cause；对外 Error 文本不拼接原始错误内容。召回服务不可用与状态库故障分开分类。
- `message_update` 是进程内预览，无持久序号/重放保证；完整 GenerationResult、Tool 结果、checkpoint 和业务事件仍由原有事务保存。生命周期 trace 有单次写入期限，写失败报告 `TRACE_UNAVAILABLE`。这不替代 F-031/F-034/F-035/F-036 的观测产品。
- 内部 Phase/Role/RunStatus 使用命名类型，序列化字符串不变。Provider Bridge 的图片、assistant/tool 消息转换拆成有名函数；不修改 QuickJS prelude/runtime 指纹。

迁移：不增加 schema 版本，不重写历史数据或已冻结请求。Artifact staging 文件名继续沿用生成的平面 key；文件锁需要支持 advisory flock 的本地文件系统，存储根的 OS 账户仍为信任边界。升级须先停止旧版本进程，再启动新版本；旧回收器不识别新 staging 锁，禁止混跑旧、新二进制操作同一 data root。

### Go 模块边界（F-040）

按领域职责和依赖方向组织实现，函数长度只作为检查线索，不为缩短文件拆开权威事务。

| 所属模块 | 当前职责与边界 |
| --- | --- |
| `computer/sqlite` | Computer 生命周期与 status；Run 适配器只绑定同一事务的 claim 检查与事件写入。 |
| `operations` / `operations/sqlite` | 领域报表类型与只读查询分开；额度、审批、ToolOutcome 类型归所属领域。 |
| `cmd/steward` | 单一语法表选择命令；options、command、model_input、operations、test_options、dispatch 分阶段，`run` 组装进程生命周期。 |
| Web handlers | 单一认证/CSRF 边界之后，消息、附件、模型、账户、通知由命名函数处理。 |
| Task 接纳 | executeTask 负责接纳与 replay；创建和控制使用事务内 helper，`taskChange` 保存当前行、请求及变更。 |
| App 组合根 | builtinDefinitions 建立能力，runtimeRegistry 校验，prepareRuntime 组装并在成功后一次发布；私有 runtimeRuns 不作为外部 SQLite 访问入口。 |

```mermaid
flowchart TD
    CLI["cmd/steward：语法 → 输入 → 生命周期 → 分发"] --> APP["app：组合根 / 领域类型接口"]
    WEB["web：认证与 CSRF → 有名的动作处理"] --> APP
    APP --> OPS["operations 报表类型"]
    OPSQ["operations/sqlite：只读查询"] --> OPS
    APP --> RUN["agent/sqlite：Run / Tool 权威事务"]
    RUN --> HOST["绑定 Code claim 的 ExecutionHost"]
    COMP["computer/sqlite：生命周期 SQL"] --> HOST
    HOST --> TX["同一 state.db 事务：fence + 元数据 + 事件"]
    RUN --> TX
    APP --> DOMAIN["agent / tool / interaction 的结果类型"]
```

依赖约束：`computer/sqlite` 不导入 `agent/sqlite` 或 `app`，不接触 provider；`operations/sqlite` 不执行 Runtime 工作，只读取所需快照。[Go Core 依赖检查](../../tests/harness/testdeps/sqlite_adapters_test.go)会拒绝两个 SQLite 适配器直接或间接依赖 App、Agent SQLite、Provider 实现或 Bridge。Consumer interface 在 Computer 适配器定义，由 Agent 适配器实现绑定。`ExecutionHost.Write` 必须在执行 change 前、同一事务内验证 Code claim，事件必须加入该事务；不能用一个无 fence 的普通 DB callback 代替。

Computer 的 Begin 拆为已接纳计划读取、当前实例决策和原子计划写入；Task helper 不调用 BeginTx/Commit，继续与 receipt/epoch/Root 一次提交。JSON canonical encoding、冻结请求、SQL/schema 与模型可见工具定义不变，内部类型改名不改变序列化。

插件调用与状态的 Go 字面写入，以及已接纳事件的字面 `UPDATE`，归 `internal/rsi/sqlite`。跨领域操作使用 Host 已开启的事务。Host 继续接纳新事件和冻结 Run 绑定。 [存储归属检查](../../tests/harness/testdeps/rsi_sqlite_test.go)

保留的边界：Run、Tool、Task 的多表变更仍集中在权威事务适配器，不能为了减少文件长度而独立提交。`agent/sqlite` 因此仍不是一个很小的包；这部分是事务一致性边界。Provider 协议、沙箱与系统验证脚本不因 Go 拆包而重设计。不建立通用 service/repository/ports 框架替代领域职责。

### Web 导入边界

Web 构建按实际 TypeScript 工程检查 `web/src` 的模块循环，包括类型导入。Intelligent UI 的状态和动作消费者从私有 Host HTTP 层读取响应类型。 [导入检查](../../web/import-boundaries.mjs) · [Host HTTP 契约](../../web/src/intelligent-ui/host-api.ts)

## 当前流程

用户问题 → 登记需求 → 检查代码与相关约束 → 实现与成比例验证 → 更新功能/设计/测试及状态 → 审查交付。F-038 不授予发布授权。

## 协议、实现与配置约束

本功能协议在此维护。既有编号用于追溯协议，不代表所有设计目标均已实现；完成状态以需求主索引为准。

<a id="contract-14-技术选型"></a>

### 14. 技术选型

| 层次 | 已确认选型 |
|---|---|
| 核心后端 | Go |
| 部署形态 | 一期模块化单体，未来可拆服务 |
| 模型 Provider | 独立 Go Model Provider Bridge；协议实现归 `llm/provider`，RPC 归 `llm/bridge`；Pi AI 仅作协议参考，不依赖其 SDK |
| Code Mode | 独立 Node.js JavaScript 沙箱 |
| Agent Tool | `builtin__agent_run`、Code Mode `agent.run()` 与 `tools.*`、`cua.*` 共用 ToolInvocation 管线；复用 QuickJS 和父 ToolInvocation 的内部恢复协议 |
| 本地隔离环境 | Lume macOS VM + Guest 内 Cua Driver |
| Memory/Conversation 权威存储 | 分离的 SQLite 数据库 |
| 事件队列 | NATS JetStream |
| 事件协议 | CloudEvents Structured JSON |
| 本地/云端执行抽象 | ComputerProvider |
| Artifact 传递 | `artifact_ref` |

<a id="contract-141-go-工程组织"></a>

#### 14.1 Go 工程组织

- 产品实现归 `internal/`，版本化插件协议与 SDK 归 [`pkg/rsiplugin`](steward-rsi-plugins.md)。
- `cmd/steward` 是产品主进程入口。`cmd/plugins/` 提供独立插件可执行入口。
- `internal/app` 是不包含业务逻辑的 Composition Root，负责依赖组装、启动和关闭。
- 接口由使用方所在模块定义；SQLite、NATS、飞书、macOS VM 等实现放在对应模块的具名子包中。
- 不建立通用的 `ports/`、`adapters/`、`controller/`、`service/`、`repository/` 大目录。

```text
cmd/steward/              # 产品主进程与 Go Provider Bridge 入口
cmd/plugins/              # 独立插件可执行入口
pkg/rsiplugin/            # 版本化插件协议与 Go SDK
web/                     # TypeScript 展示层；构建产物嵌入 Go Web Adapter
provider-bridge/          # 旧部署兼容启动器与协议测试夹具
internal/
  app/
  config/
  interaction/
  agent/
  task/
  conversation/
  memory/
  context/
  llm/
    bridge/
    provider/
    account/
    sqlite/
    secret/
  skill/
  tool/
  computer/
  artifact/
  delivery/
  event/
  observability/
runtime/
  javascript/            # QuickJS Code Mode Sidecar；无模型凭据
```

具名实现子包示例：

```text
memory/sqlite
conversation/sqlite
llm/bridge
llm/secret
event/nats
computer/macosvm
computer/environment
computer/sqlite
interaction/feishu
tool/mcp
```

<a id="contract-142-模块职责边界"></a>

#### 14.2 模块职责边界

- `interaction`：渠道接入、身份绑定，并将输入归一化为 `InboundEvent`。
- `agent`：Agent Actor、Main/Worker Agent Loop、Task 创建决策、Run 树生命周期、创建权限、深度与 Worker 调度；Code Mode 通过 AgentService 只创建 Child Run，不建立 Workflow 模块。
- `task`：持久化工作对象、状态及其关联 Run，不承载执行循环。
- `conversation`：保存权威消息历史。
- `memory`：长期记忆、召回与 Memory Curator。
- `context`：为每次 Turn 组装、裁剪、冻结和压缩上下文，不拥有来源数据。
- `llm`：管理 ModelProfile/ModelSnapshot、Provider Bridge、模型目录、能力 Probe 与固定主模型调用；一期不做动态模型路由。
- `llm/secret`：封装数据根下的私有文件 SecretStore 与显式环境变量引用；`llm/memory` 提供测试用内存实现。只返回受控 Credential，不把 Secret 暴露给领域存储或模型。
- `skill`：Skill 的发现、读取、候选、审核和生命周期。
- `tool`：工具注册、发现、ToolInvocation 与调用；包括 AgentToolExecutor、Computer Tool Executor、Code Mode 的内部 CodeExecutionState/CodeCall Ledger 和 Sidecar 桥接。
- `tool` 与 `agent/sqlite` 共同落实副作用前的授权、冻结审批与执行权检查；当前没有独立的 `security` 包。
- `computer`：管理逻辑 Computer、运行 Instance、Checkpoint、恢复和并发仲裁。
- `artifact`：管理产物生命周期及 `artifact_ref`。
- `delivery`：管理 `DeliveryRequest`、Outbox 和渠道发送。
- `event`：定义 CloudEvents 信封、发布订阅接口及 NATS JetStream 实现。
- `observability`：承接日志、指标、Trace、RunTrace 和 DLQ 告警，不参与业务决策。
- `config`：加载和校验进程配置。
- `app`：组装模块并管理进程生命周期，不承载业务逻辑。

<a id="ci-continuous-integration-and-delivery"></a>

## Continuous integration and delivery

CI is the automation that runs software checks. Unit, integration and end-to-end
are test levels; using CI does not turn a unit test into an end-to-end test.

<a id="ci-pull-requests-and-main"></a>

### Pull requests and main

[CI](../../.github/workflows/ci.yml) preserves `Ubuntu checks` as the sole required
aggregate status. A scope job selects documentation-only checks or the full code
path. The [CI partition](../../tests/system/ci.py) defines isolated Ubuntu jobs.
The lanes with longer measured durations can request runners as soon as scope
succeeds. A short release job opens the remaining matrix while those checks
run. Both matrices use the same setup and evidence rules. GitHub controls when
each runner starts.

- Software lanes run all `make test lint` work. The Go partitions cover the
  prompt test roots, and `make test-prompts` runs them locally as a focused check.
  The ordinary Go lanes use the `make test-go-core` and `make test-go-domains`
  selectors and audit the discovered roots against the recorded outcomes.
  The core checks give SQLite an independent lane. The domain checks give App
  and SQLite their own lanes. The remaining core and domain packages run up to
  four at a time after isolated Bridge, recorder, and local environment deadline
  checks. The App lane uses observed Linux durations to balance its four workers.
  The lanes also cover `make test-tool-discovery` and `make test-connected-apps`.
  Connected Apps uses one account race job and three App race shards. Each App
  shard gives timing-sensitive roots the full CPU budget before running the
  remaining batches concurrently. The App domain job delegates its overlapping
  roots to those required race shards.
  The SQLite jobs delegate overlapping roots to the required Connected Apps,
  Memory, Artifact, Capabilities, GitHub, MCP, Web, and tool-discovery races.
  The last two follow the SQLite selectors in `make test-web-access` and
  `make test-tool-discovery`. The ordinary lanes record delegated roots alongside
  their results. Local `make test-go` still runs the full ordinary Go inventory.
  The `browser-infra`, `browser-apps`, and `lint` jobs partition `make test-browser`.
  App browser recipes run two at a time in each job. The managed Apps Interface
  tests admit up to two independent versions per recipe with their original Go
  deadlines. The managed Interface browser lifecycle has a separate
  five-minute Go invocation from the owner HTTP editorial, settings, and logo
  checks. The lint job reuses its frontend and browser setup.
  The `tools-provider` lane builds Steward once for the provider-bridge tests
  and its product gates. The deadline checks run the production bridge and
  HTTP transport on Go's test clock with the original timeout values and
  cancellation assertions.
  Jobs that compile the SQLite race package use a separate Go build cache.
  That cache is populated by a job that runs the instrumented SQLite package.
  Coding uses it for the host test binaries. Its disposable container still
  runs the cold Steward build with its own Go cache.
  The App race shards and Connected Apps lifecycle checks share the cache
  populated by their instrumented App builds.
- System lanes cover the core gates without duplicate scenarios, plus dedicated
  plugin and race lanes. The SQLite Memory races run in `go-domains-app` (1/3),
  `memory-race` (2/3), and `memory-context` (3/3). The first shard reuses the App
  runner after its ordinary checks. The Memory shards also run roots shared
  with dedicated SQLite races. Other lanes include `web-access-race` / `web-plugins`
  partitioning `make test-web-access`; `capabilities-race`; `artifact-plugins`;
  `plugin-contracts` / `mcp-race`; `github-plugins`; `connected-apps-plugins`;
  and `coding-development`. The MCP, Computer, and tool-discovery product gates
  use the same build in `plugin-contracts`. Four jobs cover disjoint Web
  channel shards. The third shares its Steward build with channel transport.
  On a four-CPU runner, the two groups run concurrently with two Go CPUs
  each and write separate reports. The first Web shard shares its build with
  the Feishu product gate. The fourth Web shard shares its build with the
  Memory maintenance and recall product gates. Connected Apps bootstrap
  shares its build with the local provider and account product gates.
  The Feishu and local provider fixtures run serially to preserve their
  existing CLI command deadlines.
  The Connected Apps core race lane runs the package checks on one Go CPU
  while its three SQLite workers run on the other CPUs. Both use the same
  test selectors and deadlines as the serial local target.
  Four lifecycle jobs each share one build
  across their Connected Apps and managed Intelligent UI checks. Connected Apps
  runs its CLI and meeting checks separately. Intelligent UI keeps its complete
  visual flow in the startup job. The memory shards own the SQLite
  race roots shared with the capabilities lane. Each runner builds its own
  binary, records its hash and source state, and owns disposable fixtures and
  a per-step disposable test-binary cache (`STEWARD_TEST_BUILD_CACHE_DIR`).
  The Web group runs up to four independent scenarios at a time when at least
  16 logical CPUs are available. Smaller runners execute the scenarios serially.
  Each scenario writes to an isolated directory before the gate assembles the report.
  The ordinary local gate still runs both groups.
  Each of the three Artifact SQLite race jobs gives timing-sensitive tests
  the full CPU budget first. Other Artifact batches run two at a time on a
  four-CPU runner. Each job then runs its Capabilities shard, with one worker
  per CPU after the isolated tests. Both suites keep their package deadlines.
  The Artifact lifecycle job runs the native race checks and the CLI gate.
  The GitHub plugin job builds the distribution and gives the background
  watcher race check the full runner CPU budget. The remaining bundle and
  SQLite races run concurrently, with one Go CPU for the bundle checks.
  The stock CLI gate runs after all races pass.
  The Web core race job gives Search and Read the full runner CPU budget.
  Its other four recipes run in pairs with two Go CPUs per recipe.
  Web plugin method and image races target the SQLite package that owns them.
  The Web extraction race runs up to two SQLite batches together, with two Go
  CPUs per batch on a four-core runner. The Web plugins job runs the SQLite
  image race and stock CLI gate. The Connected Apps race job owns both Apps
  bootstrap checks, and the Artifact lifecycle job owns the shipped
  distribution check.
  The Main, Task and Child CI job runs up to two gates on its single build.
  Each gate owns its processes, data and evidence. The runner stops the remaining
  work if a gate fails and retains the results from any gates that started.
  Intelligent UI runs up to two independent scenarios at a time and writes
  each scenario's reports and screenshots to its own evidence directory.

The local Make targets remain sequential and unchanged. Jobs share dependency
caches, not mutable build outputs, node_modules or application state. Native
Select behavior and 320px touch/layout assertions remain part of channels.
Production timeouts and the provider's real 30/90/180-second deadline probes
remain unchanged. Full race coverage stays in extended regression.

The memory SQLite subset reuses
the private race inventory runner: discover the same name-pattern selection,
partition it across at most three independent processes, and verify every root
executes exactly once. Each process retains `-race`, `-count=1`, a ten-minute Go
deadline and one admitted CPU. This avoids a cumulative serial package deadline
without dropping coverage or creating another scheduler; the existing full-race
policy remains separate. The ordinary `make test-memory` entry point is unchanged.
The end-to-end target is under five minutes for each PR, main, and extended
workflow. Measure the time from workflow creation to its final successful job
on GitHub, including queue and setup time.

Hosted Ubuntu setup keeps the runner's APT index mirror order and gives the
MIT Ubuntu archive priority for package downloads. APT index and install steps
have 150-second and 180-second process limits. Locked npm and browser setup has
a 120-second limit per stage with owned-child cleanup. A dependency download
failure fails the lane.
The three jobs that pair Artifact and Capabilities SQLite races and the ordinary
extended SQLite jobs install the sandbox packages without Tesseract. The
historical SQLite jobs and product jobs install Tesseract for native OCR coverage.

The dedicated `connected-apps` software lane runs `make test-connected-apps`: focused race checks for the Composio adapter, account lifecycle, migration, approval/replay and registry boundaries. `browser-infra` also runs the maintained Apps lifecycle and shared-help browser gate, retaining its screenshots with other lane evidence. Neither lane needs a live Composio key.

The Go checks also exercise production tool composition, including a forged
loaded-tool checkpoint and no native fallback without a JavaScript runtime.
The model dependency test uses Go's transitive dependency graph: shared contracts
cannot depend on adapters, provider protocols cannot depend on domain state,
and account/storage cannot depend on the RPC transport.

PR checks use GitHub’s proposed merge commit, so the checked code includes the current base. Artifact names identify that checked commit.

The private built-in distribution catalog identifies each shipped folder, expected package ID and typed startup setting. Source packaging reads the folder names from the freshly built binary. Startup checks the same catalog before activation, and the bootstrap checks the supplied manifests and owner policy. An incomplete installed bundle fails before activation. Explicit historical or embedded configurations continue to supply their own directories. The build query is internal to distribution tooling.

Fresh full-distribution tests share the [reviewed default inventory](../../tests/fixtures/plugins/default-owner-inventory.json). Plugin entries identify instances. Owner case entries identify the instance, contract and canonical inputs, including fixture resources. The active graph and installed policy supply observed identities. Compare both inventories and report missing, extra or duplicate entries. Feature-specific assertion values remain in their owning policy cases. Review a planned inventory change with the feature change and retain the observed production bootstrap as evidence.

Documentation-only PRs run the local link/index check without installing Go,
Node or Chromium. The `Ubuntu checks` job still executes and reports a status;
there is no workflow-level path filter that leaves branch protection pending.
Unknown paths, code changes, empty diffs and main pushes use the full PR path.

Software and system jobs have a 60-minute outer execution budget for the complete managed-plugin integration inventory. Individual Go package, native driver and browser scenario deadlines remain unchanged. The former 10-minute job budget cancelled unfinished required checks; a larger outer budget does not turn a failed or timed-out test into a pass. The five-minute latency target is currently unmet and must be assessed from actual remote timing.

A lane stops on its first failure; other lanes finish and retain their evidence
(`fail-fast: false`). The aggregate uses `always()` and requires successful scope
and every selected lane. Missing, failed or cancelled work cannot pass; skipped
code lanes are accepted only for the explicit successful documentation path.
The process owner forwards cancellation, allows fixture cleanup and kills
remaining owned groups. Logs and results include checked commit, lane and run
attempt. Tests never need an online model account.
The coding-development artifact keeps the source inventory, input digests,
build reports, and diagnostics. The downloaded toolchain cache stays on the
runner. The Coding environment and development checks run concurrently, with
two Go CPUs allocated to each host check. Each check owns its temporary
workspace and containers. The development check prepares a fresh image and
verifies preparation cancellation before driving its browser and database flows.

The partition deliberately avoids per-file test selection, shared executable
artifacts and a custom parallel process scheduler. Repeated runner setup is the
tradeoff for isolation and bounded critical paths. Changes to the partition must
preserve core coverage and fail-closed aggregation; the infrastructure tests
exercise both. Queue time and complete remote wall time are reported with PR
validation rather than treated as guaranteed by job timeouts.

<a id="ci-extended-regression"></a>

### Extended regression

[Extended regression](../../.github/workflows/regression.yml) runs weekly and via
manual dispatch. Eleven Ubuntu jobs run the product gates, grouped by observed
runtime. Eight of those jobs also run the required workflow's Web channel,
Connected Apps lifecycle, and managed Intelligent UI checks. Each job builds
Steward once and uses that executable for its assigned checks. The local
`make test-full` command runs the complete gates.
The first, second, and fourth Web channel jobs and `full-3` run up to two
product gates at a time after their initial checks.
Extended Capabilities, Delivery, and Tools run two independent cases at a
time. The required Tools job uses the same case concurrency.
Other Ubuntu jobs cover the full Go race inventory across three App shards
(`race.py --part app --shard K/6`), the other packages (`race.py --part other-packages`),
eight SQLite shards (`race.py --part sqlite --shard K/8 --exclude-part sqlite-history`),
and three historical upgrade shards (`race.py --part sqlite-history --shard K/3`).
The ordinary SQLite shards use median test durations from recent complete
GitHub runs to distribute the discovered tests across shards and batches.
The runner gives one CPU to each batch after the isolated tests.
App and RSI balance batches using hosted race timings. App shards admit up to
four workers after the timing-sensitive tests. RSI uses up to two workers. The
driver discovers every test from Go and retains the 15-minute deadline for each
batch. The short Bridge and recorder checks retain isolated execution in the
packages job. The remaining packages use up to three Go package workers, with
one Go CPU per test process.
SQLite gives the 9 MiB Tool Discovery fixture, the Main handoff, and the managed
Evidence read under a held WAL writer the full runner CPU budget in their
assigned shards. They keep their original deadlines.
Each historical upgrade shard has a 15-minute process with the full test CPU
budget. It builds the historical seed in version order, then upgrades the
selected copies in parallel. The migration catalog determines the expected
upgrade cases, and each assigned case must report one pass. The runner then
checks its assigned RSI roots under the existing instrumented package deadline.
The three historical jobs together cover every RSI root.
Each Ubuntu job retains results on success and failure and has a 60-minute
outer limit. The 15-minute macOS job checks native CLI/startup, the credential
adapter and offline VM contracts. Actual Guest integration requires explicit
live validation. Run extended regression before releases and broad protocol or
state changes. Use the corresponding focused gates during development.

The tests remain deterministic software regressions. No Golden benchmark,
semantic Judge, paid model call or clause-audit inventory runs in either workflow.

<a id="ci-delivery"></a>

### Delivery

[Native packages](../../.github/workflows/release.yml) remains separate. Manual
runs or explicit version tags build native archives and checksums on supported
Linux/macOS architectures. Linux packaging installs Bubblewrap for the same mandatory
installation diagnostics used locally. Packages retain project and third-party notices;
manual and tag runs download all archives and verify checksums before draft creation,
which rechecks its own downloaded copies. Version tags create an unpublished draft release for
human inspection. An ordinary PR neither deploys nor publishes a release.

Real-account login, external-site compatibility, macOS Computer and real-model
quality require their appropriate explicit live validation. A green PR does not
claim those checks ran. Tests, model evaluation and release authorization have
separate outcomes.

<a id="contributing-repository-ownership"></a>

### Repository ownership

| Location | Purpose |
| --- | --- |
| `cmd/steward`, `internal/` | Application and Go tests beside their implementation |
| `provider-bridge`, `runtime/javascript`, `guest-browser`, `web` | Product runtimes, frontend and their local tests |
| `tests/system/` | Deterministic CLI/UI/process tests and shared fixture support |
| `tests/harness/` | Unit/component regressions for retained test and setup utilities |
| `tests/fixtures/` | Small synthetic protocol, transport and coding samples |
| `scripts/` | Installation, dependency setup, packaging and local maintenance |
| `docs/` | Current architecture, operations and development guidance |

The full Golden Case benchmark, real-model evaluation runners, scores and
historical clause-audit ledgers are maintained outside the product checkout.
They are not PR prerequisites. See [evaluation boundaries](../test-plans/product.md#testing-agent-evaluation).

## Dependency and repository maintenance

The tool argument validator, model object-ID projection, and plugin SDK share
one internal JSON token check for duplicate members, trailing data, and depth.
Each caller keeps its byte budget, number behavior, schema and error handling.
The pinned Go 1.26 toolchain gates `encoding/json/v2` behind a build experiment.
A general JSON Schema engine supports a broader dialect and would still need
Steward's fail-closed vocabulary and compatibility checks. The project container
is pinned to a Unix socket and Engine API 1.44. The Moby client can pin that API,
but its transport alone does not replace response limits, image and invocation
identity, or the recovery rules for an unknown create result.
[Go JSON](https://go.dev/blog/jsonv2-exp) · [JSON Schema for Go](https://github.com/santhosh-tekuri/jsonschema) · [Moby client](https://pkg.go.dev/github.com/moby/moby/client)

Recovery metadata readers and writers use the filesystem primitives that match
their publication rules. Service metadata replaces the file and syncs the parent
directory. VM intent markers are created exclusively and retained across an
unknown dispatch. A library for atomic replacement covers only one operation
in these lifecycles. Project recipes use the standard library's anchored root
with nonblocking open and verify the opened file is regular before reading.
[renameio durability scope](https://github.com/google/renameio#atomicity-vs-durability) · [Go os.Root](https://pkg.go.dev/os#Root)

For versioned pure projections, an explicitly retained native v1 and the
shipped plugin can compile the same v1 implementation. The runtime still
selects a plugin by the active or frozen graph. A future plugin version can
select a new implementation while old binaries and explicit native v1 readers
keep their existing behavior. Schema, bound resource verification and authority
checks remain at their respective owners.

`make lint` includes SHA-pinned workflow validation with actionlint v1.7.12. The independent dependency-audit workflow uses govulncheck v1.9.0 and npm lockfile audits, and runs weekly/manually/on dependency PRs. Dependabot proposes updates without automatic merging. Go 1.26.11 is the current minimum patched toolchain; the application module import path remains compatible.

The root README covers onboarding and directory responsibilities. GOVERNANCE/CONTRIBUTING/SECURITY own collaboration and reporting policies. Current artwork sources are separate from embedded runtime assets; static brand images derive from the production atlas. Historical reconstruction briefs are removed instead of being maintained as competing design authorities.

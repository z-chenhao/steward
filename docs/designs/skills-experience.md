# Skills 与经验沉淀：技术方案

[功能与需求](../features/skills-experience.md) · [测试方案](../test-plans/skills-experience.md) · [主索引](../feature-map.md)

本文的架构与流程描述当前有效实现；明确标记的待实现方案不表示已落地。实现级协议仍服从 [跨功能协议与约束](product-overview.md#contract-0-文档效力与实现规则)。

## 当前架构

Catalog 向 Worker 提供冻结版本的读取工具。可信 Reviewer 维护 skill_candidate 与验证回执，并将已晋升方法发布进目录。显式授权的独立纠正、独立测试成功和失败恢复进入 Reviewer 候选队列。

system 不注入 `<skills>` 或 Skill 索引。Agent 通过 `skill_list({query?, limit?})` 按需搜索当前 Run 的冻结目录；query 匹配名称与用途，复用工具发现的确定性关键词排名（支持中英文），空查询按名称浏览。默认 8 条，limit 限于 1–128 条，返回仅含 name/description，不加载正文。Host 的版本、范围、资源来源留在冻结元数据中。`skill_view({name, path?})` 按名称读取正文或相对资源，适配器校验冻结文件指纹；Skill 不声明角色，也不授予工具权限。

```mermaid
flowchart TD
    C["受控 Skill Catalog"] --> L["list / view → Main 与 Worker"]
    X["CLI skill manage"] --> R["可信 Experience Reviewer"]
    R --> V["候选 / 证据 / 晋升"]
    V --> C
    E["所有者标记的纠正 / 测试回执"] --> R
```

## 当前流程与目标差异

读取已有 Skill 按需执行。经验候选来自 CLI 的显式提案或本机 Chat 的已授权学习输入。Reviewer 验证候选，所有者操作晋升。新 Run 读取新版本。

- **F-022**：受控目录 list/view 与全目录指纹冻结已实现。 普通 Main/Worker 不管理目录；变化不热替换旧 Run 的冻结 Skill。
- **F-023**：可信 Reviewer 有 propose/verify/promote/reject/retire。独立成功和失败恢复使用已审批的 Go 或 Node 精确测试回执。其他方法证据需要独立标准。

### 已授权结果学习

Task 原执行与后来复验由本机所有者和 Reviewer 消费。Host 在接纳授权消息的同一事务查询不可变 `conversation_intent`，读取同所有者的确切 `tool_invocation`、`approval` 和 Run 与 Task 归属。重复成功要求相同的所有者命名方法和独立的 Task。失败恢复要求失败的测试回执及同 Task 紧邻后继 epoch 的成功回执，且两次运行的工具资源相同。任务当前代次、批准哈希、一次已知执行、完整退出证明与 Forget 边界都参与裁决。原始日志由原回执保留。

`experience-learning` 1.0.4 接纳私有配方输入 `outcome_suite=node_tap`。插件只接收原因和套件类型。Host 用冻结 Bash 命令和终态结果确认 `node --test --test-reporter=tap` 至少执行一项测试。计数和退出码须一致，取消、跳过、todo、超时和截断拒绝作为证明。混合 Go 和 Node 回执不算同一套件。复验从候选的不可变来源引用和回执参数恢复相同命令，无需另存状态。原有 Go 候选继续使用原命令。旧插件仅接纳原配方输入。TAP 确认已审批测试的执行结果。代码和断言的质量仍由所有者审核。浏览器示范文件由操作者导入，缺少受信执行回执，仍保留于私有草案流程。

`FormData` 会用 CRLF 提交 Web Chat 的多行文字。Host 只在解析显式学习指令和匹配历史授权时将 CRLF 当作 LF。Conversation、回执和命令的原始字节继续参与原有读回和校验。

`experience-learning` 使用已有私有配方整理所有者编写的步骤，并指定证据和验证门槛。Host 提供步骤及原因。候选保留确切授权消息和执行回执。对结果触发的候选，本机 Reviewer 的 `start_verification` 在同一事务中建立独立 Task、候选 ID 和方法哈希的绑定，再冻结 Root 的方法上下文。Task 列表使用固定描述。Reviewer 验证该首代 Root 的确切审批回执。普通 Task 的成功与历史无绑定回执不计入晋升门槛。拒绝和退役保留方法名与生命周期记录，后续报告不能重开候选。

新复验的 Root 先用 `builtin__read` 阅读适用的项目说明和方法指定的文件，判断是否需要改动。对于只要求审查和测试的方法，直接验证现有文件。方法未指定测试文件时，可用测试结果定位后续审查，并如实报告审查范围。复验使用已绑定的工作区，目录和能力探测不需要另起 Bash 命令。默认配置下，Root 通过 `builtin__codemode_execute` 调用读工具和 `tools.builtin__bash`。直接暴露工具的 Run 可直接调用。测试仍须按确切命令获得普通 Bash 审批。

这段执行指引随新 Task 冻结，由 Host 连接当前工作区、候选方法与审批入口。插件继续提供原方法配方。更改指引无需改写候选正文、历史 Task 或既有模型请求，也无需增加执行服务。

学习触发使用已有 Conversation 与执行回执。复验授权独立保存在不可变的 `experience_verification_task` 中。另一种方案是让所有者通过 Chat 指令启动，再将 Task 创建回执追溯到带标记的消息。这会把私有方法和启动意图引入普通 Main 历史。直接通过 Reviewer 固定方法复用现有 Task 队列、模型快照、审批和 Forget 围栏。该接线是私有实验级，普通模型仍使用既有 list/view 权限。

## 代码与依赖

- [internal/skill/catalog.go](../../internal/skill/catalog.go)
- [internal/skill/experience.go](../../internal/skill/experience.go)
- [internal/agent/sqlite/experience.go](../../internal/agent/sqlite/experience.go)
- [cmd/steward/resources.go](../../cmd/steward/resources.go)

## 验证与交付

验收场景、已有入口和剩余覆盖统一在 [测试方案](../test-plans/skills-experience.md) 维护。实际执行结果以对应版本的 PR 或 CI 证据为准；架构说明不证明回归或 Live 验证通过。

## 协议、实现与配置约束

本功能协议在此维护。既有编号用于追溯协议，不代表所有设计目标均已实现；完成状态以需求主索引为准。

<a id="contract-7-skill-系统"></a>

### 7. Skill 系统

<a id="contract-71-skill-结构与加载"></a>

#### 7.1 Skill 结构与加载

M3 实现说明：本地 Agent 从显式配置的受控目录读取摘要；list/view 对 Main 和 Root/Child Worker 开放；新 Run 冻结 Skill 目录摘要，模型按需搜索，manage 不对普通循环开放。完整目录（含 references/scripts/assets）的内容版本和 scope 进入冻结 ToolSpec `resource_hash` 及 Capability Snapshot `skill_set_hash`。工具描述只说明搜索和读取接口，目录摘要与全文均按需返回。旧 Run 不热更新 Skill；内容或配置漂移时 fail closed。配置、权限和兼容规则见 `docs/designs/integrations.md`。

- 使用成熟的 Agent Skills 目录约定。
- 每个 Skill 以 `SKILL.md` 为入口，可选包含 `scripts/`、`references/` 和 `assets/`。
- 启动时在 Host 冻结 Skill 摘要和资源指纹，模型按需搜索摘要并读取完整内容。
- Skill 保存可复用的方法、工作流和经验，不保存原始执行日志。

<a id="contract-72-skill-工具"></a>

#### 7.2 Skill 工具

```text
builtin__skill_list
builtin__skill_view
builtin__skill_manage
```

- Main 和 Worker Agent Loop 可以列出和读取 Skill；Main 用于聚焦业务调用及委派判断，Worker 独立选择执行方法。旧 Main 仍按原冻结快照恢复，不重写既有能力。
- Skill 修改主要由 Experience Reviewer 执行，普通 Agent Loop 不直接随意修改 Skill。
- 用户明确纠正，或一次失败后得到验证成功的解决方案，可以快速形成候选经验。
- 普通成功执行先保留为候选，重复验证后再提升为稳定 Skill。

<a id="capabilities-skills"></a>

### Skills

The configured catalog belongs to this data root's local Agent. `agent` and
`workspace` identify the curated scope; neither grants cross-Agent access. Each
directory contains frontmatter `name`/`description` in `SKILL.md` and optional
references/scripts/assets. Names match their directories. Symlinks, malformed
metadata and oversized catalogs are rejected. Hashes include every catalog file,
not only the summary. No full body is embedded in the startup description.

`builtin__skill_list({query?, limit?})` searches frozen names and descriptions; an empty query browses alphabetically. Defaults to 8 results, with a 1–128 limit. Ranking reuses deterministic tool keyword search, including CJK terms; this is not embedding search. Only name and description are returned. Versions and curated resource scopes remain in the Host capability snapshot.
`builtin__skill_view({name, path?})` defaults to `SKILL.md`; relative
references must already exist in the catalog. The Host binds reads to frozen file hashes. A changed file returns
`NON_DETERMINISTIC_REPLAY`; paths cannot escape the configured root. The model
cannot select a version; a supplied `version` field is rejected.
Non-UTF-8 assets use the common binary-result Artifact path, preserving bytes
without placing invalid text in model history.
Changing a reference or scope changes the frozen set hash. A restarted old Run
fails compatibility selection if its catalog no longer matches. Restore the old
catalog to continue it; do not silently switch versions. Ordinary Main/Worker
tools cannot manage Skills. The trusted [Experience Reviewer](../features/memory-context.md)
owns the separate propose/verify/promote/retire lifecycle.

Skill frontmatter opens and closes with an unindented `---` delimiter line.
The same punctuation inside a name or description is metadata, and body text
after the closing delimiter remains intact. Publication validates generated bytes
with the catalog's parser and size limit before writing or publishing a candidate;
unreadable metadata cannot advance it to promoted. The writer format and resource
hashes are unchanged, so no data migration is needed. The lifecycle harness covers
punctuation-bearing metadata through promotion, new-process startup, catalog
list/view, retirement and another startup.

Each configured catalog admits at most 128 active Skills. Pending publication
and retained retirement directories do not consume active slots or enter model
summaries. The loader enumerates directory entries in batches of 128, retains at
most 128 active entries, and keeps the existing per-file/per-Skill size limits.
Publication validates the full active catalog, then admits a new Skill under an
exclusive OS lock on the catalog directory. Readers share that lock; retirement
uses the same writer boundary. There is no persistent lock file, and process
exit releases ownership. A contended writer fails closed and can be retried.

At capacity, `skill manage promote` returns `RESOURCE_LIMIT`; the candidate stays
verified at its current version. Retirement preserves its audit copy and frees
one slot, after which that same candidate/version can be promoted. An identical
already-published Skill succeeds even at capacity, recovering a crash between
directory rename and candidate status commit. A partial pending `SKILL.md` can
be rewritten on retry; unexpected staged resources or links are rejected. No
audit copies are removed to make room. These changes need no migration and do
not change valid Skill bytes or frozen resource hashes. The lifecycle harness
proves last-slot publication, full rejection with unchanged candidate state,
retirement, retry and fresh-process readback with more than 128 retained entries.
That cardinality action selects an explicit 131,072-token local Fake profile so
the 128 summaries and list results fit; earlier small-profile compaction and
context-budget assertions run unchanged before that selection.

## Prompt 资源

新 Run 的 Capability Snapshot 保存 Skill 摘要、版本与文件指纹元数据，system 不预载目录或工具操作说明，发现与读取指导放在 Code Mode 和 Skill 工具描述中。正文和相对资源通过 `skill_view({name, path?})` 按需读取，Host 执行冻结校验。模型不传版本；旧必填 version 接口不保留兼容分支，已有 Run 的冻结记录不重写。Skill 无法扩大角色权限。

## 当前设计取舍

Skill 是方法库，Memory 是用户事实，两者分开。Skill 目录保存在冻结的 Host metadata 中；摘要按需搜索，内容按需读取，保留匹配、版本及相对资源约束。经验审核生命周期不授予普通 Main/Worker Skill 管理或写入权限。

方法库发现／资源入口已迁入独立策略包，冻结文件与权限仍归 Host；设计边界见[插件设计](../designs/plugins-evolution.md#已提取的方法库边界)。相关回归为 `TestSkillPlugin*`、`make test-prompts` 与 `capabilities` 实际分发包场景。经验 Reviewer 的原始证据、验证和晋升不因此开放给普通插件。

经验配方的升级、回退与可信最低门槛见[插件设计](../designs/plugins-evolution.md#已提取的经验配方边界)。`TestExperiencePlugin*` 覆盖配方生命周期。`TestExperienceApproved*` 和 `memory-maintenance` 覆盖授权结果及 Reviewer。

### 示范草案的私有边界

浏览器只监听操作者显式开始和停止之间的受信事件，每次限于当前本机页面，最多 32 步。录制文件和最终草案由操作者持有。经身份验证的 Web 入口只接受动作、标签和独立样例的有限状态转移。Host 读取当前有效组合，向 `experience-learning` 独立进程分发私有 `steward.browser-demonstration/1`；停用或隔离后拒绝新的复验。插件生成步骤并从初态沿样例边验证终态，无浏览器、持久化或网络写入能力。此操作独立于带执行证据的经验候选晋升，跨页面录制与网站自动回放超出此试点。

### 独立纠正的聚合

受信入口只识别本机操作者显式发送的单文本学习指令，按私密内容检查和大小上限筛查。当前 `experience-learning` 组合的私有 `steward.correction-recipe/1` 将授权步骤组织成程序并指定独立来源门槛。Host 校验门槛至少为二、检查当前组合和 Forget 界线，再在原输入事务中按 Main Run 去重、按 Conversation 顺序绑定原始引用，复用既有 Reviewer 提案与版本记录。正式方法只由既有独立验证和所有者晋升写出。历史拒绝不会因重试、换组合或再次使用同名方法键而恢复。

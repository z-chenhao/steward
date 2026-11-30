# 文件产物与多模态输入

管理附件和交付物，并补齐文件内容进入模型的链路。

[需求主索引](../feature-map.md) · [技术方案](../designs/artifacts-media.md) · [测试方案](../test-plans/artifacts-media.md)

## 功能说明

同一渠道事件的同一个附件只占用一份配额。Web 下载声明原文件长度，传输中断后客户端可以识别不完整结果。

用户能上传、保存、搜索、下载交付物，引用具有访问边界。

用户上传图片后，选定视觉模型能实际收到授权图片内容。

用户交付音视频或文档后，Agent 能获取适合任务的内容和来源。

本文描述用户行为和范围；逐项完成状态以主索引为准。当前能力依据代码静态盘点，配置可用性与真实服务/模型质量需分别验证。

## 需求与验收

<a id="f-012"></a>

### F-012 · 可重新打开的文件产物

成果搜索传入空字符串 `cursor` 开始分页，后续沿用原查询和返回的 `next_cursor`。每页最多 50 份，创建时间相同的文件按引用排序。原有无游标调用仍返回描述符数组。记得正文而忘记文件名时，可在原工具传入 `content:true` 和准确的非空片段。该模式在已授权的文本、JSON 和已启用阅读器的 DOCX 中匹配原文，直接返回原件引用。每次新搜索重查来源授权和到期时间。

**需求**：用户能上传、保存、搜索、下载交付物，引用具有访问边界。

**插件迁移边界**：`artifact-workbench` 的搜索／读取及 Run 内默认产物元数据、回执／保留期已接通真实 Tool；配置请求随 Run 冻结并由 Child 继承，外部效果前固定完整配方。所有者保存、渠道／代码报告、清理选择与不可变附件类型也已接通；无需模型即可执行所有者操作。该功能业务已完成私有插件迁移；标准三十包组合、真实渠道类型、PR 报告与原二十九包 Run／Child／引用兼容已纳入验收。原生搜索／读取及产物配方仅供明确历史执行，停用已迁移服务不静默回退；切换同时清理被替代实现，兼容消费者与删除条件见[所属设计](../designs/artifacts-media.md#artifact-插件边界)。

**当前实现**：Artifact 存储、哈希校验、发布选择、Task 引用与渠道文件入口已实现。新 Run 的工具结果、附件提示与 Code Mode 使用普通文件对象 ID；读取、OCR、发布和委派按所属操作解析 ID，内部授权及旧冻结回执不变。

**边界与剩余工作**：保存文件不等于理解内容；发布仅选择当前 Run 最终输出，不授予外部发送权限。

**验收目标**：验证读回字节与哈希、作用域、保留期、并发保存、删除和重启恢复。

<a id="f-013"></a>

### F-013 · 用户图片视觉输入与本地 OCR

**需求**：用户上传图片后，选定视觉模型能实际收到授权图片内容；纯文本模型也能显式识别图片文字并保留来源。

**当前实现**：Web 上传和 CLI `chat send-parts` 的显式用户图片进入冻结的 ImageRefs 投影；已启用图片能力的选定模型会在实际供应商请求中收到授权缩图；ChatGPT 账户按认证目录默认启用，自定义兼容端点经过视觉 Probe。Main/Worker 默认获得 `builtin__image_ocr`，可由独立版本化 OCR 插件制定识别策略并处理本地 Tesseract 结果，提取授权图片中的文字、词框和引擎置信分数，完整结果保存为关联原图的 Artifact。

**边界**：支持 PNG/JPEG 和静态 WebP，单图最多 8 MiB、约 3355 万像素（32 × 1024²）。工作集最多保留 8 张不同图片，激进上下文重试最多 4 张；省略的像素保留引用与说明。文本模型保留引用并明确说明未看到图片，不读取或发送像素。格式不支持、图片损坏或越界在供应商调用前失败，不把文件名当作图像理解。真实模型的理解质量独立评测。

**验收目标**：通过真实消息入口上传图片，在最终供应商请求中验证图片存在，并验证无权限/不支持模型的行为；纯文本模型通过真实 OCR 工具收到文字，已提交 OCR 结果在重启后复用。

<a id="f-014"></a>

### F-014 · 音视频与文档内容处理

托管 DOCX 读取器 1.0.4 提取正文、内容控件、嵌套表格和主文档中的文本框。段落、子表和文本框按文档中的位置读出。旧版分页引用沿用原读取器。

**需求**：用户交付音视频或文档后，Agent 能获取适合任务的内容和来源。

**当前实现**：DOCX 解析已接入独立 Go 插件，保留原有工具与文件引用。标准构建／安装分发该包，首次运行按独立用例验证初始组合；已有自定义组合由所有者显式纳入，历史执行继续原解释器。上传普通 DOCX 并随消息提交原文件引用后，Main 可显式调用 `builtin__evidence_read({kind:"artifact",ref,offset,limit})`。正文段落与表格单元格按文件顺序返回。每页保留原 Artifact ref，原文件可继续打开。页面的 `representation: "docx_text"` 表示偏移与总长度按提取后的 UTF-8 文本字节计；用 `next_offset` 继续。本地操作者同时携带返回的 `reader_revision`，可在换版或停用后继续同一已验收解释器的分页；停机／隔离仍会拒绝。Main 的解释器已按 Run 固定，无需选择字段。

上传的 PDF 可用同一入口读取带页码的正文。每页保留原文件引用，`pdf_text` 的偏移按 UTF-8 字节计算。原件留在本地，冻结的 Web Extract 插件直接读取经授权的字节。大小上限为 8 MiB，扫描图像中的文字需要独立 OCR。

**边界与剩余工作**。DOCX 仅读取标准 MIME 和指向标准主文档部件的包。损坏的包返回 `INVALID_ARGUMENT`，超出预算返回 `RESOURCE_LIMIT`。正文读取无须 Office 或网络。文本框支持 Word 的 DrawingML 形状和 VML 文本框。合并单元格坐标、分组形状、跨页文本框布局、页眉页脚、脚注和嵌入对象仍待支持。PDF 的扫描 OCR、多栏重排和表格结构，以及其他文档格式仍需单独覆盖。

本地英文录音转写支持普通 16 位 PCM WAV。音频插件 1.0.1 支持单声道或双声道，采样率为 16、44.1 或 48 kHz。输入须在 20 MiB 以内且不超过十分钟，采样率和声道数较高时先达到字节上限。先安装 whisper.cpp 1.9.2 并准备官方 `ggml-tiny.en.bin`。最后一条命令向本地驱动授权这一个原件的本次转写。

```sh
steward audio enable-plugin /absolute/path/to/plugins/audio-transcript
steward artifact save meeting.wav audio/wav < meeting.wav
steward audio transcribe-local artifact:ID /absolute/path/to/ggml-tiny.en.bin
```

返回 JSON 包含原件名称、可打开的原件引用、内容摘要，以及每段转写的起止毫秒与文本。使用 `steward artifact open artifact:ID` 可核对原音。系统可分别报告格式不支持、模型缺失或不匹配、解码器不可用、识别失败、输出不兼容和静音。普通附件保存与证据读取只显示原有元数据；启用后，本地 owner 读取 WAV 元数据还可看到转写命令。音频与识别文本只在本地处理，转写结果由命令返回，未写入 Agent 或任务历史。

音频插件 1.0.2 接受标准单声道、16 kHz、16 位 FLAC。以 `audio/flac` 保存后使用同一显式转写命令。返回的 `duration_source: "flac_streaminfo"` 表示时长取自已检查的流头。最大输入 20 MiB，声明时长不超过十分钟。

音频插件 1.0.3 增加单声道或双声道的 24 位 PCM WAV，以及经典 AVI 中从零点开始的单条 16 位 PCM 声轨。两者支持 16、44.1 或 48 kHz，沿用 20 MiB 和十分钟的上限。将 AVI 以 `video/x-msvideo` 保存后使用 `audio transcribe-local`。结果引用原视频，`duration_source: "avi_audio_frames"` 表示按原声轨中实际帧数计时。该命令转写视频中的英文语音。其他容器与压缩声轨、视频画面理解、分离说话人和其他语言仍待支持。

**验收目标**：逐格式验证可获取的内容、原始文件关联、失败反馈和实际任务输出；质量由独立评测衡量。

<a id="f-080"></a>

### F-080 · 可持续编辑的交付物

从原 Task 的交付消息选择「预览」，或从执行记录展开交付文件并选择「打开预览」。UTF-8 Markdown 和纯文本文件在 1 MiB 内可选择「编辑」和「保存修订」。从当前预览选择「下载」可导出该版文件。从修订能打开原稿和上一版，从旧预览能重新打开最新修订。原消息、预览和下载链接仍指向当时交付的字节。

保存只追加新修订。未改动的正文保留原稿，已受理的相同提交打开同一个修订。基于过期版本提交不同正文会报告冲突，显示未保存草稿，用户可打开最新版后自行合并。编辑采用文本源稿，保存统一为 LF 换行，并保留原名称和媒体类型。新修订沿用 Task 保留期和既有显式授权入口。

需当前安装选用包含修订服务的 `artifact-workbench` 和支持 Task 预览入口的 Web Workbench。关闭 Web 绑定会拒绝读写，Forget 会让已打开的保存表单失效。插件停用时拒绝新保存，已接纳版本仍依原 Artifact 授权读取。

首轮覆盖直接编辑、保存版本、回看与文件下载。AI 选区改写和差异审阅、富文本画布及共享为后续范围。行为参照沿用需求研究的 [Claude Artifacts](https://support.claude.com/en/articles/17153992-what-are-artifacts-and-how-do-i-use-them)、[Gemini Canvas](https://support.google.com/gemini/answer/16047321) 和 [ChatGPT Canvas](https://academy.openai.com/public/clubs/work-users-ynjqu/resources/canvas)。验收见[文件产物测试方案](../test-plans/artifacts-media.md#f-080-task-文本修订)。

## 如何使用

CLI 可用 DOCX MIME 保存文件，再用 `chat send-parts` 的 `file` ContentPart 随消息提供引用。操作者也可将 `{"ref":"artifact:...","limit":4096}` 通过 stdin 交给 `steward evidence read` 检查文档文字。

Web 的附件选择器可随文字提交文件。CLI 用 `steward artifact save NAME MEDIA_TYPE` 从 stdin 保存，随后用 `steward artifact describe REF` 或 `steward artifact open REF` 检查和读取。

在 Settings 添加 ChatGPT 账户模型后，图片能力按模型目录默认启用，无需勾选或连接测试；自定义兼容端点默认请求图片能力并在连接时验证。随后可随消息上传 PNG/JPEG 或静态 WebP。CLI 的模型 JSON 输入使用 `capabilities.image_input: true`，图片 ContentPart 必须为 `{"type":"image","artifact_ref":"artifact:..."}`；普通 `file` 不自动加载像素。

新 Run 才启用这条用户图片投影；升级前的活动 Run 沿用其冻结表示。正常停止旧进程后统一升级，不混跑不同投影版本。音视频和复杂文档仍由 F-014 跟踪，文件运输不等于内容理解。

### 图片文字识别（F-013 增强）

上传 PNG/JPEG 后可要求 Agent「识别图片中的文字」。模型通过 `builtin__image_ocr({artifactRef})` 显式调用本地 OCR，Direct Tool 和 Code Mode 使用同一执行路径。视觉模型也可使用此工具；OCR 不改变所选模型，不调用另一家视觉服务。支持英文、简体中文和繁体中文语言包，以返回的 `languages` 为本次实际使用的语言。

先安装运行依赖，再启动 Steward：

```sh
# Ubuntu / Debian，简体中文和英文
sudo apt-get install tesseract-ocr tesseract-ocr-eng tesseract-ocr-chi-sim bubblewrap
# macOS
brew install tesseract tesseract-lang
steward doctor
```

繁体中文在 Debian/Ubuntu 另装 `tesseract-ocr-chi-tra`。自定义语言目录可在启动前设置绝对路径 `TESSDATA_PREFIX`。只使用已安装的 eng/chi_sim/chi_tra；缺少某语言包不会推定能够识别该语言。Doctor 报告依赖与语言包，缺少 OCR 不阻止普通对话，调用会明确失败 `PROVIDER_UNAVAILABLE`。Linux 还需要启用非特权 user namespaces；macOS 使用 Seatbelt，作业位于规范化的私有系统临时目录，支持系统临时路径别名。没有无沙箱执行回退。

结果标记 `method: "ocr"`，包含 `source_ref`、原图尺寸、文字、词框与 `document_ref`。坐标以原图左上角为原点，单位为像素；`confidence` 是 0–100 引擎分数，不是正确率概率。模型预览最多 2048 字节文字、16 个词框，完整 JSON 可用 Artifact 工具按范围读取。识别最多保留 4096 个词和 128 KiB 文字，截断会标记 `truncated`；空白图可成功返回空文字。

OCR 能提供截图中的文字证据，不能证明布局、颜色、图表关系或场景理解。处理原图，沿用 8 MiB/32 × 1024² 像素限制；调用总期限为 30 秒。没有自动发布、向用户发送文件或写入长期 Memory。文字会作为普通 Tool 结果进入当前模型上下文，依旧属于不可信的图片内容。

标准分发初次启动为 DOCX／OCR 验证并选择初始组合；已有选择不自动扩写。首次选择 OCR 服务后，新 Run／Child 固定插件版本；停用后新工作明确不可用，不复活原生路径，历史 Run 保留旧解释器。插件可独立升级／回退，原图、完整结果 Artifact、工具名及 Direct／Code Mode 协议不变。

引擎及语言包身份随新 Run 冻结。安装、升级或变更语言目录后重启并建立新 Run；旧冻结调用不会换引擎继续执行。升级前完成 Main 与需保留的旧 Run，Worker Task 可暂停后由新 Main append 接续。已经提交的结果复用原始文字与 Artifact，不重新识别。

## 详细操作参考

- [文件操作详情](#artifacts-artifact-storage-and-operations-steward-14)

## 操作说明与配置细节

本功能协议在此维护。既有编号用于追溯协议，不代表所有设计目标均已实现；完成状态以需求主索引为准。

<a id="artifacts-artifact-storage-and-operations-steward-14"></a>

## Artifact storage and operations

历史与新对象均在同一可见范围内按元数据发现；选中引用交付前再核对版本、内容哈希与当前授权。

Artifacts reopen through opaque `artifact:` references. Only the Store resolves
references to storage keys. Files live beneath `app.data_root/artifacts`;
metadata, references, publications and tombstones live in state.db schema v11.
The forward migration preserves schema v10 data and frozen Run capabilities.

This installation has one local user principal (`local`), tied to its data root
and OS account. This is not a multi-user server or a bearer-reference API. The
Host constructs user/Agent/Task/Run scope. The CLI acts as that local user;
models never choose scope. Cross-user and cross-Agent access fail. Worker
outputs are immutable, Run-owned and readable within the same Task. Main
inputs require explicit grants; Task create/append validate and pin accessible
refs. Same Task visibility does not inject any file contents into context.

<a id="artifacts-cli-boundary"></a>

### CLI boundary

```sh
printf 'report text' | bin/steward artifact save report.md text/markdown
bin/steward artifact describe ARTIFACT_REF
bin/steward artifact open ARTIFACT_REF > ./download.md
bin/steward artifact delete ARTIFACT_REF VERSION
bin/steward artifact cleanup
bin/steward artifact cleanup apply
```

`save` streams stdin and accepts a display name and MIME type. It accepts no
source path or URL. `open` verifies size/SHA-256 before emitting bytes to stdout.
`describe` returns metadata without paths, storage keys, owner IDs or download
URLs. The local user may inspect expired/deleted metadata for audit; content
reads and all Worker operations reject expired/deleted refs. Active/paused Task
ownership or explicit Task attachment suspends expiry; the frozen per-object
retention duration runs for at least that duration after the last associated
Task ends. Descriptors omit expiry while a Task protects the object. Delete checks
version and references, then tombstones metadata. Recovery unlinks deleted
bytes on the next startup; cleanup apply also unlinks after commit. Audit
metadata remains. Referenced objects cannot be deleted.

`chat send-parts [REQUEST_KEY]` reads a JSON array on stdin, bounded to 16 KiB.
Text uses `{ "type": "text", "text": "..." }`; image/audio/video/file parts use
`{ "type": "file", "artifact_ref": "..." }` with their semantic type. The Host
validates and pins each input before accepting it. Large files are uploaded
through `artifact save`, then passed by reference. A verified image-capable profile
receives explicitly typed user image parts through the scoped pixel envelope on
new Runs; text-only profiles receive reference
hints and an explicit no-pixels notice. Other files remain references and can
request bounded text reads. Transport does not establish model understanding quality. [M6 fixtures](../test-plans/product.md) exercise
image/source-region and media handling with explicit Fakes; [Computer Use](computer-use.md)
provides scoped file transfer. Those paths have separate proof limits.

## 实现与验证依据

代码入口、最新架构与取舍见 [技术方案](../designs/artifacts-media.md)；已有检查、未覆盖场景和验收方法见 [测试方案](../test-plans/artifacts-media.md)。


Artifact 名称与媒体类型约束由内部 `artifact.Input.Validate` 统一维护，staging 与 Computer 导出展示接纳复用，原限制与授权不变。Computer 方法只能选择缺省展示字段，不能改原字节、路径或 ArtifactRef；集成场景见 [Computer 测试方案](../test-plans/computer-use.md)。

审阅工作中的小文本、JSON（最多 1 MiB）和 PNG/JPEG（最多 8 MiB）可在 Web 打开被动预览。HTML 类文本按纯文字显示。其他文件保留原件下载；预览照常检查授权。

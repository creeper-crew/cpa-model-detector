# CPA 模型检测与历史插件

[源码仓库](https://github.com/creeper-crew/cpa-model-detector) · [下载安装包](https://github.com/creeper-crew/cpa-model-detector/releases/latest)

当前共享版本：**0.1.8**。安装包包含 Linux amd64 原生插件、66 个参考身份的离线指纹库、示例配置及源码。

适配 CLIProxyAPI **8.0.29** 的原生动态插件。选择一个独立 OAuth 账号或 API 凭据，读取该来源注册的模型，再执行：

**ciallo 初筛 → 收到完整回复后等待 300 秒 → lm-detector 模型指纹归因。**

初筛回复 Ciallo、颜文字、ciao 或其他文字均继续，只记录现象。模型请求全程带精确 AuthID 与供应商限制；来源消失、禁用或调用失败不会切到另一个来源继续。

## 已实现

- 中文管理页：来源/模型选择，归因次数、协议、推理强度和请求时限。
- 默认三次归因，可选 1–30 次。超过三次每组三条分别评分，不合成虚假的总置信度。
- 一两条有效回答显示候选排名；三条有效且校准匹配时显示参考库内置信度。
- **SQLite 历史记录**：按来源、模型筛选与翻页；查看初筛、原始回答、候选排名、参数、时间、失败原因、指纹库版本；导出完整 JSON。
- 每日或固定间隔的定时检测，默认 Asia/Shanghai；可编辑、启停、删除 / 撤销删除、查看上次记录。
- 等待阶段重启恢复；请求中断不自动重发；取消保留已有历史。
- 指纹库离线导入、手动更新、可选每日自动更新；每个任务固定数据版本。
- 每次归因回答单独保存并显示首字时间、输出 tokens/s、输出 token 数；实时页、历史详情和 JSON 导出使用同一份指标。
- 倒计时只更新数字，不重建内容；任务数据变化时也保留当前任务中各层折叠菜单的展开状态。

指纹排名是参考库内归因，不是推理能力分数。参考库未覆盖或合并的型号无法被可靠区分。响应的自报模型、请求模型与指纹候选分别显示，不能把自报名称当身份证明。

安装步骤见 [DEPLOYMENT.md](DEPLOYMENT.md)，验证范围见 [VERIFICATION.md](VERIFICATION.md)，版本说明见 [CHANGELOG.md](CHANGELOG.md)。

## 安装到现有 Linux CPA

发布包提供 Linux amd64 动态库、参考数据、配置例子和源码。将动态库复制为：

```text
/opt/cliproxyapi/plugins/cpa-model-detector.so
```

**文件名必须是 `cpa-model-detector.so`**，与配置中的插件 ID 相同。将包内 `reference/` 复制到 `/opt/cliproxyapi/model-detector-reference/`，按 `config.example.yaml` 合并本插件配置。`data_dir` 应归 CPA 服务用户所有且可写。

CPA 8.0.29 的单来源模型列表需要管理认证。有两种使用方式：

1. 手动使用：在插件页输入当前 CPA 管理密钥。插件只在内存中保留该管理密钥；不保存供应商 API Key/OAuth 令牌。
2. 需要重启后无人值守定时：在 CPA 服务环境中提供 `CPA_MANAGEMENT_KEY`（可通过 `management_key_env` 更改变量名）。它是 **CPA 管理密钥**，不是 `/v1` 客户端 Key。请在现有服务的环境文件内配置，不要写进本项目或历史数据库。

`management_url` 是服务器上 CPA 自身的本机地址，通常 `http://127.0.0.1:8317`；Windows 的 `2018` SSH 隧道端口不应填入远端配置。

通过 CPA 的插件管理加载/重载插件（或在安排好的时间重启 CPA）。后台出现 **模型检测与历史** 菜单，也可以打开资源地址（将主机和端口替换为自己的 CPA 地址）：

```text
http://127.0.0.1:8317/v0/resource/plugins/cpa-model-detector/index
```

菜单资源仅含静态界面；来源、历史、任务等接口位于 `/v0/management/model-detector/*`，由 CPA 的管理认证保护。没有登录时不会显示私人数据。

第一次使用先检查“指纹库”显示的覆盖列表与版本，选择来源和模型，再点击开始。等待期间关闭页面不取消任务。每个来源同时只允许一个检测任务；插件无法阻止其他客户端在该账号上发请求。

## 定时与历史

首字时间从插件发出模型请求到收到第一个可见文本，元数据或纯推理事件不计作首字。输出速度为输出 token 数除以首段到末段文本的观测时段；上游提供推理 token 明细时扣除推理部分，否则标明使用上游输出计数。计时包含 CPA 传输与缓冲影响，属于插件观测值。

缺少上游用量、文本集中在同一个事件中无法测出生成时段、以及升级前未采集计时的历史记录，指标显示“不可用”，不会用字符数或总耗时伪造速度。

在“定时检测”页直接选择单个账号 / API 来源、该来源的模型及归因参数，然后保存计划。参数独立于“开始检测”页；编辑计划在定时页完成。执行方式与对应时间在同一行：每日只显示每日时间，固定间隔只显示分钟间隔。计划卡片标明绑定账号，来源失效不会切换到其他账号。停用或删除计划均保留历史，也不取消已经开始的任务。删除采用可撤销标记，撤销后恢复为停用状态，避免意外继续消耗。每日时区控制设定时刻的换算（默认北京时间），固定间隔按经过的分钟数计算；列表中的下次执行时间和历史仍统一显示北京时间。

数据库位于 `<data_dir>/history.db`，使用 WAL 模式；任务原始回答与归因 JSON 保存在数据库中。备份应使用 SQLite 在线 backup 命令或在插件停止后复制数据库及其 WAL，避免直接复制正在写入的单个文件。升级不会主动清空历史。

定时冲突与失败记录在计划卡片；错过多次计划只补一次。初筛或归因发生网络、认证、容量错误则结束当前任务，保留错误，不自动重试或补题。

## 构建与验证

需要 Go 1.26 和目标平台 C 编译器。Linux 本机：

```sh
go mod download
go test ./...
sh scripts/build.sh
```

Windows 使用已有 Zig 0.13.0 交叉编译：

```powershell
./scripts/build.ps1 -TargetOS linux -Go '你的go.exe路径' -Zig '你的zig.exe路径'
./scripts/build.ps1 -TargetOS windows -Go '你的go.exe路径' -Zig '你的zig.exe路径'
```

真实上游离线夹具测试：设置 `CPA_DETECTOR_TEST_DATA` 为含 `unified_bank.json`、`shared_detector.bin`、`fixture.json` 的目录，再运行 `go test ./internal/scoring -v`。夹具格式是 `[ { "text": "整数回答", "expected_count": 300 } ]`。

原生 C ABI 冒烟验证（Python，无真实账号调用）：

```sh
python scripts/smoke_host.py dist/cpa-model-detector-linux-amd64.so --bank-dir /path/to/offline-data
```

Windows 可将库参数换成 `.dll`。脚本检查真实 300 秒期限，然后仅在它创建的临时夹具数据库中前移期限来完成快速集成测试；产品等待仍为五分钟。

本地界面预览明确使用模拟来源：

```sh
go run ./cmd/preview --listen 127.0.0.1:2019 --bank-dir /path/to/offline-data
```

打开输出地址，演示管理密钥为 `demo-token`。预览不会接触你的 CPA 或供应商。

## 状态与依赖

检测算法直接使用 [lm-detector](https://github.com/Ikaleio/lm-detector) 固定提交的 Go SDK。来源模型列表反映 CPA 的逐凭据运行时注册，并非上游实时容量保证。

版本更新会保留旧检测参数目录供等待任务恢复与历史核查。数据量增长时可通过已导出的记录和数据库备份自行管理；本版本不提供删除历史按钮。

安装成功不代表某个真实来源已通过检测；来源归因结论应以选择账号和模型后得到的记录为准。

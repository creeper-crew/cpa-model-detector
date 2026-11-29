# 验证范围

公开版本 0.1.8 基于已验证的 0.1.7 功能，调整插件仓库链接、版本号及共享安装文档。此次发布不操作任何生产环境，不使用真实供应商执行检测。

## 本次发布检查

- Go 全项目单元及集成测试，使用固定上游公开离线数据验证归因。
- Go vet 静态检查。
- JavaScript 语法检查及 11 项界面回归测试。
- Linux amd64 C-shared 原生插件构建。
- Windows amd64 C ABI / RPC 模拟宿主集成检查。
- 发布包路径、源码、授权文件与 SHA-256 清单检查。

## 功能验证覆盖

来源与模型绑定、默认三次与单次归因、五分钟等待边界、等待恢复、取消与历史持久化、分页筛选、单次候选无置信度、三次分组评分、流解析、首字与输出速度指标、倒计时展开状态，以及每日和间隔计划。

计划回归覆盖删除与定时触发互斥、历史保留、幂等删除、禁止旧表单恢复已删除计划、撤销后保持停用，以及已删除计划不占用列表上限。

## 复现

```sh
go test ./...
go vet ./...
node --check internal/app/web/app.js
node --test scripts/ui.test.cjs
CPA_DETECTOR_TEST_DATA=/path/to/reference go test ./internal/scoring -v
sh scripts/build.sh
python scripts/smoke_host.py dist/cpa-model-detector.so --bank-dir /path/to/reference
```

Windows 上用 Go 1.26、Zig 0.13.0 和 `scripts/build.ps1` 构建。执行 race 检查时需要 `CGO_LDFLAGS=-lapi-ms-win-core-synch-l1-2-0` 与 `-ldflags=-linkmode=external`。

模拟来源验证不等于真实供应商结论。归因能力受参考库覆盖限制，模型别名与库外身份需要结合原始回答复核。安装到自己的 CPA 后，还应确认目录权限、管理认证与接口兼容性。

## 0.1.9 指纹升级验证（2026-11-29）

- 使用最新 SDK 与 77 身份库运行全项目测试；新身份覆盖测试验证 11 个新增身份及精确哈希。
- 新 SDK 同时加载和评分旧 66 身份库，升级后旧版本文件不变，历史和计划结构不变。
- 原生 C ABI 与界面回归继续验证账号绑定、固定 300 秒等待、单次排名不带置信度，以及历史恢复。
- 离线参考激活工具不连接模型、不打开历史数据库，便于更新已有托管库而无需清空历史。

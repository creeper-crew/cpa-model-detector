# 安装与升级

适配目标为 CLIProxyAPI 8.0.29，使用 C ABI v1 / RPC schema 6 的原生动态插件。其他版本需要自行验证插件接口兼容性。

## Linux amd64

1. 在本仓库 Releases 下载 `cpa-model-detector-0.1.9-linux-amd64.zip`，按同页 `SHA256SUMS.txt` 校验下载文件，再解压。
2. 将 `cpa-model-detector.so` 复制到 CPA 的插件目录。动态库文件名必须为 `cpa-model-detector.so`，与插件 ID 一致。
3. 将包内 `reference/` 复制到一个持久目录，例如 `/opt/cliproxyapi/model-detector-reference/`。
4. 将 `config.example.yaml` 的插件条目合并到自己的 CPA 配置，保留其他插件。按实际部署修改插件目录、`data_dir`、`bank_dir` 和 `management_url`。
5. 保证 CPA 服务用户可以读取动态库和指纹数据，并能写入 `data_dir`。通过 CPA 插件管理加载或重载；需要重启时应先确认没有正在执行的请求。
6. 在管理后台打开“模型检测与历史”。路由为 `/management.html#/plugin-pages/cpa-model-detector/0`。静态资源地址为 `/v0/resource/plugins/cpa-model-detector/index`。
7. 在插件页输入自己的 CPA 管理密钥并连接，然后选择单个账号或 API 来源及模型。

`management_url` 指向 CPA 服务进程可访问的管理根地址，例如 `http://127.0.0.1:8317`。不要填入只在另一台电脑上存在的 SSH 隧道端口。

## 管理认证与定时任务

手动连接的管理密钥只保存在内存中。服务重启后，需要重新连接才能读取配置型来源及逐账号模型。

需要重启后无人值守运行计划时，在 CPA 服务环境中配置 `CPA_MANAGEMENT_KEY`，或用 `management_key_env` 指定环境变量名。这里需要 CPA 的管理密钥，不能使用普通 `/v1` 客户端 API Key。不要把真实密钥写入仓库、示例配置或历史数据库。

每日计划按所选时区解释设定时间：`Asia/Shanghai` 的 `09:00` 是北京时间每天上午九点。间隔计划按经过的分钟数计算。界面历史和执行时间统一以北京时间展示。

计划固定到选中的单个来源及模型；来源不可用时记录错误，不切换账号。删除计划会停止未来调度，保留历史和已开始的任务；撤销删除后恢复为停用，需要手动启用。

## 升级与备份

升级前保存配置、旧动态库及插件数据。数据库为 `<data_dir>/history.db`，采用 SQLite WAL；应使用 SQLite 在线备份，或停止服务后连同 WAL 文件一起备份。

替换插件时保留 `data_dir` 与历史指纹版本。新版不会主动清空已有历史和计划。回退前需要检查新旧版本的数据兼容性。

## 参考库

安装包包含固定上游提交 `643587185bf9c54b0c94ec6b2bed600f764177ec` 的 77 个参考身份。数据来源、构建时间与校验和见 `reference/PROVENANCE.json`；授权见 `reference/LICENSE`。

仓库不包含任何真实账号、供应商密钥、历史数据库或私人服务器部署记录。首次公开版本的验证范围见 `VERIFICATION.md`。

## 升级已有实例的指纹库

新版安装包的 bank_dir 不会自动覆盖已有的托管指纹版本，以免回滚用户手动更新。需要显式升级到包内数据时，确认没有正在采样的检测，备份现有历史库与 library/current.json，再执行包内工具：

```sh
chmod +x cpa-model-detector-reference
./cpa-model-detector-reference --library-dir /opt/cliproxyapi/data/model-detector/library --bank-dir /opt/cliproxyapi/model-detector-reference
```

该工具只校验并原子激活参考指纹，不打开历史数据库、不启动 CPA，也不发模型请求。保留旧 versions/ 子目录，确保历史及等待任务仍能读取原指纹。运行用户应对 library 目录有写权限，新增文件应归 CPA 服务用户所有。

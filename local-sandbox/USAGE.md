# hf-payment-local-sandbox 使用说明

适用版本：`hf-payment-local-sandbox` 1.0.1（本地联调控制与模拟沙箱；默认 `serve` 对齐 `huifu-pay-integration` 1.6.0 与 `huifu-subscription-pay` 1.0.0）

在线网关对齐：`huifu-pay-integration` 1.6.0（`jpt-x-skill-source: hfps/1.6.0`）与 `huifu-subscription-pay` 1.0.0（`jpt-x-skill-source: hfss/1.0.0`）

冻结离线场景包来源 Skill：`huifu-pay-integration` 1.3.1（合同包 `huifu-pay-integration-1.3.0-r4`，可通过 `--legacy-r4-compat` 或 `validate scenarios` 显式启用）

## 重要边界

本地沙箱服务只用于本地协议模拟、场景演练、SDK sample 检查和报告生成。它不是官方联调环境，不代表官方联调通过，也不代表生产环境可以直接上线。

预览版未进行正式代码签名和 macOS 公证。首次运行时，如果系统提示安全确认，请按本公司内部软件分发流程处理。

## 解压后文件

平台 archive 中通常包含：

- `hf-payment-local-sandbox` 或 `hf-payment-local-sandbox.exe`
- `start-local-sandbox.cmd`：Windows 双击启动器
- `start-local-sandbox.command`：macOS 双击启动器
- `start-local-sandbox.sh`：Linux / macOS 终端启动器
- `README.txt`
- `USAGE.md`
- `build-info.json`
- `LICENSE`
- `THIRD_PARTY_NOTICES.txt`

外层 preview zip 还包含 `dist/SHA256SUMS.txt`、各平台 archive、SBOM、provenance、release manifest 和 readiness report。

## 快速检查

Linux / macOS：

```bash
chmod +x ./hf-payment-local-sandbox
./hf-payment-local-sandbox version --json
./hf-payment-local-sandbox doctor --json
./hf-payment-local-sandbox validate contract
```

Windows PowerShell：

```powershell
.\hf-payment-local-sandbox.exe version --json
.\hf-payment-local-sandbox.exe doctor --json
.\hf-payment-local-sandbox.exe validate contract
```

`doctor` 和 `validate contract` 都通过后，再启动服务。

## 普通用户双击启动

预览包解压后，普通用户优先使用启动器，不需要手写命令：

- Windows：双击 `start-local-sandbox.cmd`
- macOS：双击 `start-local-sandbox.command`
- Linux：在终端运行 `./start-local-sandbox.sh`

启动器会使用 `official-demo` Profile，默认启动：

- 控制台：`http://127.0.0.1:8765/`
- 本地网关：`http://127.0.0.1:8766`
- 数据目录：解压目录下的 `sandbox-data`
- 报告目录：解压目录下的 `sandbox-report`

启动后会自动打开浏览器控制台，并在启动窗口打印 `Admin token`。测试期间不要关闭启动窗口；需要在页面生成报告或停止服务时，输入这个 token。如果浏览器没有自动打开，手动访问 `http://127.0.0.1:8765/`。

## 启动服务

Linux / macOS：

```bash
./hf-payment-local-sandbox serve \
  --control-port 8765 \
  --gateway-port 8766 \
  --credential-profile official-demo \
  --data-dir ./sandbox-data \
  --report-dir ./sandbox-report \
  --print-json
```

Windows PowerShell：

```powershell
.\hf-payment-local-sandbox.exe serve `
  --control-port 8765 `
  --gateway-port 8766 `
  --credential-profile official-demo `
  --data-dir .\sandbox-data `
  --report-dir .\sandbox-report `
  --print-json
```

启动成功后，标准输出会打印 `ready` JSON，其中包括：

- `control_url`：控制面接口地址，默认在 `127.0.0.1:8765`
- `gateway_url`：支付网关模拟地址，默认在 `127.0.0.1:8766`
- `health_url`：健康检查地址
- `data_dir`：本地数据目录
- `report_dir`：本轮报告目录
- `mode`：默认 `local-simulation`
- `credential_profile`：默认示例建议使用 `official-demo`
- `signature_model`：本地沙箱加验签模型，默认 `dual_key_local_sandbox`
- `admin_token`：控制面管理令牌
- `csrf_token`：控制面写操作校验令牌，仅 `--print-json` 启动输出返回
- `webhook_endpoint_key`：本地 Webhook 验签用端点密钥，仅 `--print-json` 启动输出返回
- `update_index_url`：公开版本索引地址，默认 `https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/huifuskills/hf-payment-local-sandbox-latest.json`

停止服务时使用 `Ctrl+C`。正常退出时会写入报告目录。

## 交互控制台

启动后，在浏览器打开 `control_url`，例如：

```text
http://127.0.0.1:8765/
```

控制台会自动刷新本轮沙箱状态：

- 首次进入页面：展示本地沙箱服务使用声明；默认勾选“不再提示”，同意后继续使用，拒绝后停止本地沙箱服务并尝试关闭当前页面
- 接入信息：版本、运行模式、Profile、签名模型、合同包和指纹
- 项目接入配置：当前 `gateway_url`、凭证导出、配置复制和使用说明
- 顶部指标卡：支付、退款、关单的主数字为总数，下方只展示成功、处理中和失败；对账、请求日志、事件和安全发现展示总数
- 业务状态：以标签页查看支付、退款、关单、对账任务，并在可触发记录上发送测试 Notify 或 Webhook
- 托管支付：支付记录中可点击“模拟成功”，用于模拟用户完成托管收银台支付；项目再次查单会得到成功状态
- 请求日志：点击“详情”查看入参、响应参数、信封和签名摘要；摘要只展示 `sign_sha256` 和长度，不展示原始 `sign`。如果显示 `invalid_envelope`、`sign_status=missing` 或 `missing_fields`，通常表示客户项目没有按 `sys_id/product_id/sign/data` envelope 发送请求
- 事件流：最新请求、状态流转、故障注入和场景事件
- 通知与安全：Notify、Webhook 投递记录和安全拦截
- 版本更新：读取公开 JSON 索引，提示是否有新版，并提供当前平台下载地址和 SHA256

点击“导出凭证”、“复制配置”、“生成报告”、“停止”、请求日志“详情”或手动触发 Notify/Webhook 时，需要输入启动输出中的 `admin_token`。检查更新不需要 token，只会请求公开版本索引，不上传私钥、公钥、`sys_id`、`product_id`、`huifu_id`、请求日志、报告、Webhook 地址或 Notify 地址。页面不会持久化保存 token；状态接口不会返回 `admin_token`、`csrf_token`、完整私钥、Webhook 端点密钥或回调 URL query 明文；回调目标会按 `REDACTED` 展示。

常用按钮：

- “导出凭证”：下载 `sandbox-credentials.json`，用于把 `sys_id`、`product_id`、请求签名私钥和验签公钥配置到客户项目
- “复制配置”：复制带 `merchant_private_key` 和 `merchant_public_key` 的项目接入配置，方便粘贴到本机配置模板；不要粘贴到工单、聊天窗口或公开文档
- “显示 Webhook Key”：输入 `admin_token` 后显示 `webhook_endpoint_key`，用于客户项目验证本地沙箱 Webhook 签名；业务侧计算大写 `MD5(raw_body + webhook_endpoint_key)` 并与 URL query 中的 `sign` 比较
- “保存 Webhook”：在页面输入本机 Webhook 接收地址后保存，本次运行内业务状态里的 Webhook 成功/失败按钮会变为可用
- “检查更新”：读取 `hf-payment-local-sandbox-latest.json`，如有新版则展示下载按钮、文件名、大小和 SHA256；沙箱不会自动替换正在运行的程序
- “使用说明”：打开页面内接入步骤、请求签名流程和响应验签流程
- “支持”：显示技术支持入口
- “回到顶部”：页面右下角浮动按钮，长页面滚动后可快速回到顶部

业务状态统计口径：

- 支付：`P` 表示处理中，`S` 表示成功，`F` 表示失败或已被关单影响
- 退款：业务记录主要出现 `P` 和 `S`；超额等失败通常直接返回失败响应，不一定形成退款业务记录
- 关单：业务记录主要出现 `P` 和 `S`；关单成功后，原支付可能进入 `F` 状态

手动触发 Notify/Webhook：

- 手动触发 Notify/Webhook 只发送测试投递 payload 并记录投递结果，不修改支付、退款、关单主记录；“模拟成功”会修改托管支付主记录
- 支付、退款和关单记录支持 Notify 成功/失败；支付、退款和关单记录支持 Webhook 成功/失败；关单 Notify 使用原下单交易保存的 `notify_url`
- Notify 是交易接口 `notify_url` 回调，使用 `application/x-www-form-urlencoded;charset=UTF-8` 表单提交 `sign` 和 `resp_data`；接收端应从表单参数读取 `resp_data/sign`，不要用只接收 JSON body 的 Controller
- Notify 接收方必须返回 `RECV_ORD_ID_<req_seq_id>` 才算投递成功
- Webhook 是平台事件通知，使用 `application/json` 原始请求体，`sign` 放在 URL query；沙箱按官方口径发送大写 MD5，Webhook 不使用 `RECV_ORD_ID_` 回包
- Webhook 接收方返回任意 HTTP 2xx 才算投递成功；3xx 重定向会被拦截并记录安全发现
- 如果业务记录没有 `notify_url`，Notify 成功/失败按钮会禁用；退款未单独传 `notify_url` 时会继承原交易 `notify_url`，关单会使用原下单交易 `notify_url`。如果未配置 Webhook 目标，Webhook 成功/失败按钮会禁用。可以启动时传 `--webhook-target`，也可以在页面“Webhook 目标地址”输入本机接收地址并保存。后端仍会再次校验触发条件，避免页面状态过期导致误投递

## 检查更新

控制台会从公开 JSON 索引检查最新版本：

```text
https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/huifuskills/hf-payment-local-sandbox-latest.json
```

首次打开页面时会自动检查一次，也可以在“接入信息”区域点击“检查更新”。如果发现新版，页面会展示当前平台下载按钮、文件名、大小和 SHA256。沙箱不会静默下载、安装或替换正在运行的程序；用户下载新版后，需要按预览包说明手动解压并重新启动。

维护者生成公开 JSON 索引：

```bash
python3 scripts/generate_local_sandbox_update_index.py \
  --manifest release-preview/1.0.1/dist/release-manifest.json \
  --public-base-url https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/huifuskills/ \
  --output release-preview/1.0.1/hf-payment-local-sandbox-latest.json
```

上传时保持文件名：

```text
hf-payment-local-sandbox-latest.json
```

并和各平台 archive 放在同一公开目录下：

```text
https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/huifuskills/
```

## 凭证

推荐使用 `official-demo` Profile。它把用户可见配置收敛为一套本地沙箱加验签凭证：

- `product_id`
- `sys_id`
- 商户请求签名私钥，本机读取或首次启动生成，不会内置到预览包
- 沙箱响应验签公钥，以 `merchant_public_key` 字段导出给商户项目

预览包不会内置、日志输出或报告回显完整私钥。首次使用 `official-demo` 时，如果 `sandbox-data/credentials/official-demo-merchant-private.pem` 或 `sandbox-data/credentials/official-demo-sandbox-private.pem` 不存在，沙箱会在本机生成两套 RSA 密钥：商户私钥用于客户项目请求签名，沙箱私钥用于本地沙箱响应和通知加签。文件只应保存在本机受控目录，不要提交到 Git、工单、聊天窗口或公开文档。

页面导出凭证：

1. 打开控制台 `control_url`，默认是 `http://127.0.0.1:8765/`。
2. 在页面右上方输入启动窗口打印的 `Admin token`。
3. 在“项目接入配置”区域点击“导出凭证”。
4. 浏览器会下载 `sandbox-credentials.json`。这个文件包含私钥材料，只能保存在本机受控目录，不要提交到 Git、工单、聊天窗口或公开文档。

导出的 JSON 与页面“复制配置”使用同一套扁平 key，不再包含重复的 `merchant_config`、`sandbox_config` 或说明型嵌套层。字段包括：

- `gateway_url`：配置到客户项目的 SDK 网关地址、base URL、endpoint 或支付出口层
- `sys_id`、`product_id`：配置到客户项目的汇付系统号和产品号
- `huifu_id`：本地样例汇付 ID，默认 `6666000100000001`；接真实联调或生产时改为客户自己的汇付 ID
- `skill_source`：凭证导出元数据保留的旧沙箱兼容值（`hfps/1.3.1;sandbox/1.0.1`）；正常本地联调与官方接入请按当前 Skill 显式配置来源头：斗拱 1.6.0 接口传 `hfps/1.6.0`，订阅 1.0.0 接口传 `hfss/1.0.0`，冻结 `1.3.0-r4` 历史兼容调试才使用 `hfps/1.3.1;sandbox/1.0.1`
- `merchant_private_key`：客户项目用于请求签名的 PKCS8 Base64 私钥，无 PEM 头尾，无换行，优先配置到官方 SDK（在 `demos/*-subscription-pay` 中对应环境变量 `PRI_KEY`）
- `merchant_public_key`：客户项目用于验证沙箱响应和通知签名（以及 KAC 敏感字段 `*_rsa` 加密）的 X509 Base64 公钥，无 PEM 头尾，无换行（在 `demos/*-subscription-pay` 中对应环境变量 `SYS_PUB_KEY`）
- `webhook_endpoint_key`：客户项目用于验证本地沙箱 Webhook 签名的 32 位终端密钥；Webhook 验签规则是大写 `MD5(raw_body + webhook_endpoint_key)`，不要和 RSA 公私钥混用
- `signature_model`：`dual_key_local_sandbox`
- `usage`：字段用途说明

`merchant_private_key` 和 `merchant_public_key` 是商户项目需要配置的两项 RSA 值：前者用于请求加签（商户私钥），后者为沙箱平台公钥，用于响应和 Notify 验签（以及 KAC 请求 `*_rsa` 字段加密），不表示同一对 RSA 密钥。`webhook_endpoint_key` 只用于 Webhook 的 MD5 验签，不是 RSA 私钥或公钥。`skill_source` 用于 SDK 来源请求头：当前 `huifu-pay-integration` 1.6.0 使用 `hfps/1.6.0`，`huifu-subscription-pay` 1.0.0 使用 `hfss/1.0.0`；只有冻结的 `1.3.0-r4` 历史场景回放才保留 `hfps/1.3.1;sandbox/1.0.1`，官方联调和生产严禁携带 `;sandbox/...` 后缀。

查看 Profile 指纹，不会回显完整私钥：

```bash
./hf-payment-local-sandbox credentials show-profile official-demo
```

本地沙箱模式下，请求签名使用导出的商户私钥；沙箱用本机保存的商户请求验签公钥验请求签名；响应和通知由本机沙箱私钥加签；客户项目优先用导出的 `merchant_public_key` 验响应和通知签名。报告会标记 `signature_model = dual_key_local_sandbox`。

本地沙箱只导出这一套加验签凭证。正式联调或生产环境的真实汇付公钥和证书材料，应按官方联调/生产配置流程单独配置，不和本地沙箱导出的凭证混用。

未指定 `--credential-profile` 时，沙箱仍可生成本地 synthetic RSA 凭证，主要用于维护者回归测试。

查看指纹：

```bash
./hf-payment-local-sandbox credentials show --credential-profile official-demo --data-dir ./sandbox-data
```

普通用户优先使用页面“导出凭证”。维护者排障时也可以使用 CLI 导出，但导出的文件同样包含私钥材料，不能进入仓库、报告或公开文档。

需要重新生成本地凭证时：

```bash
./hf-payment-local-sandbox credentials rotate --data-dir ./sandbox-data
```

`rotate` 只适用于 synthetic 本地凭证，不会修改 `official-demo` Profile。需要更换 `official-demo` 密钥时，停止服务后替换或删除 `sandbox-data/credentials/official-demo-merchant-private.pem` 和 `sandbox-data/credentials/official-demo-sandbox-private.pem`。

## 已有项目接入本地沙箱

如果项目已经接入官方 SDK，不需要把业务代码改成另一套“沙箱 SDK”。推荐做法是在项目现有支付出口层增加一个仅本地启用的运行模式。

先双击启动沙箱或使用本地启动器启动服务，再在页面“项目接入配置”区域复制 `gateway_url` 并导出 `sandbox-credentials.json`。

然后在项目配置中切换这些值：

- 将网关地址改为 `gateway_url`，默认是 `http://127.0.0.1:8766`
- 使用 `official-demo` Profile 导出的同一套 `product_id/sys_id` 和请求签名私钥字段；官方 SDK 优先使用 `merchant_private_key`
- 响应和通知验签优先使用导出的 `merchant_public_key`
- 请求头按所调用接口体系传入 `jpt-x-skill-source`：斗拱 1.6.0 接口传 `hfps/1.6.0`，KAC 订阅 1.0.0 接口传 `hfss/1.0.0`（仅冻结 `1.3.0-r4` 历史兼容回放使用 `hfps/1.3.1;sandbox/1.0.1`）
- 如请求中有 `huifu_id`，斗拱接口请求头传 `jpt-x-skill-huifu_id: <huifu_id>`；KAC 订阅接口按外层 `sys_id` 传 `jpt-x-skill-huifu_id: <sys_id>`
- `notify_url` 优先使用本机 loopback 地址
- `notify_url` 或 Webhook 目标需要访问外部地址时，启动服务时必须显式传入 `--notify-allow <完整通知或 Webhook 地址>`
- Webhook 转发目标使用 `--webhook-target <完整本地地址>` 配置；外部 Webhook 目标同样需要 `--notify-allow`

访问地址取决于项目运行位置：

- 项目和沙箱在同一台宿主机进程中运行：使用 `http://127.0.0.1:8766`
- 项目在 Docker 容器中运行：容器内的 `127.0.0.1` 是容器自身，通常要改用宿主机地址，例如 Docker Desktop 的 `http://host.docker.internal:8766`
- 项目在另一台机器或局域网容器中运行：需要显式把沙箱网关监听到可访问地址，例如 `--gateway-host 0.0.0.0 --unsafe-expose-gateway`；这只建议在受控内网临时调试时使用，调试结束后立即关闭

如果当前 SDK 暴露了网关地址、base URL、endpoint 或 HTTP client 配置项，直接把它配置为 `gateway_url`，项目原有的 SDK request、签名和响应解析链路可以继续使用。

浏览器前端直接跨 Origin 调用本地沙箱可能被本地安全策略拦截；推荐由后端 SDK、支付出口层或本地开发代理访问 `gateway_url`。

如果当前 SDK 没有暴露网关地址配置项，不建议改 SDK 源码，也不建议用 hosts 劫持官方域名到本机。正确做法是在项目已有支付网关封装层增加 `local-sandbox` 分支：

- 生产、官方联调仍走官方 SDK 原路径
- 本地沙箱模式复用项目已有的订单组装、字段校验、幂等键和请求对象
- 发送阶段改为按汇付 envelope 直接 POST 到 `gateway_url + 接口路径`
- 响应解析后返回给项目原有的业务服务接口，尽量保持调用方不变
- 这个分支必须由环境变量或 profile 显式启用，禁止在生产环境默认启用

换句话说，已有项目接入本地沙箱时，改的是“项目支付出口配置/封装层”，不是业务下单流程，也不是官方 SDK 包本身。

沙箱会校验请求签名、网关响应签名、notify_url 签名、Webhook raw body 签名、幂等、状态流转、回调确认、退款、关单、对账文件和部分渠道差异字段。

## 加验签流程

请求签名流程：

```mermaid
flowchart LR
  A["客户项目组装 data"] --> B["按 SDK v2 sorted-json 口径序列化"]
  B --> C["使用导出的请求签名私钥执行 SHA256withRSA 签名"]
  C --> D["组装 envelope: sys_id + product_id + sign + data"]
  D --> E["POST 到本地 gateway_url + 接口路径"]
  E --> F["沙箱校验 sys_id/product_id 与 Profile 一致"]
  F --> G["沙箱用本机保存的商户请求验签公钥验请求签名"]
```

响应验签流程：

```mermaid
flowchart LR
  A["沙箱生成响应 data"] --> B["沙箱用本机沙箱私钥执行 SHA256withRSA 加签"]
  B --> C["返回 sign + data 给商户项目"]
  C --> D["商户项目使用 merchant_public_key"]
  D --> E["按同一 sorted-json 口径序列化响应 data"]
  E --> F["执行 SHA256withRSA verify"]
  F --> G["验签通过后处理 resp_code、状态和幂等"]
```

## 场景验证

不启动常驻服务，也可以直接跑内置场景：

```bash
./hf-payment-local-sandbox validate scenarios \
  --report-dir ./scenario-report \
  --print-json
```

这会生成完整报告目录。报告中应重点查看：

- `summary.json`
- `scenario-results.json`
- `endpoint-coverage.json`
- `fixture-coverage.json`
- `business-scenario-coverage.json`
- `sample-coverage.json`
- `sample-import-report.json`
- `secret-scan.json`
- `security-findings.json`
- `report-manifest.json`

验证报告完整性：

```bash
./hf-payment-local-sandbox validate report --path ./scenario-report
```

渲染报告：

```bash
./hf-payment-local-sandbox report \
  --report-dir ./scenario-report \
  --format md \
  --output ./scenario-report/report.md
```

支持的格式：`json`、`md`、`html`。

## 覆盖口径

当前合同包覆盖：

- 聚合支付创建、查询、退款、退款查询、关单、关单查询
- 托管支付预下单、查单、退款、退款查询、关单、拆单支付订单查询
- 对账文件查询与本地下载边界
- notify_url 与 Webhook 差异
- 字段保留、签名、幂等、状态流转、错误注入、SSRF 防护和报告脱敏
- 19 个脱敏样例可导入为 `sample-*` 派生 fixture

`sample-import-report.status = partial` 是正常口径：它表示已有脱敏样例，但仍有生产等价样例缺口需要后续补充。

## 不覆盖的内容

本地沙箱不验证：

- 商户真实权限、渠道开通、appid/openid 绑定
- 真实费率、风控、清结算、资金流和生产路由
- 官方联调结果、生产准入、公网下载签名与公证
- 前端 Checkout 组件本身的真实浏览器支付链路

这些项目需要走官方联调、业务审批和上线检查。

## 订阅支付（huifu-subscription-pay 9+5）与本地 HTTPS 联调

### 1. 启动双栈本地网关（保留默认 HTTP，同时开启本地 CA 签名 HTTPS）

默认 `serve` 保持 HTTP（兼容既有 `huifu-pay-integration` 客户端）。需要验证要求证书校验的 HTTPS 客户端（例如 `demos/python-subscription-pay`、`demos/java-subscription-pay`、`demos/php-subscription-pay`）时，可附加 `--gateway-tls`（将主网关切换为 HTTPS）或 `--gateway-tls-port <port>`（在保留 HTTP 网关的同时开启第二个 HTTPS 端口）：

```bash
./hf-payment-local-sandbox serve \
  --credential-profile official-demo \
  --data-dir ./sandbox-data \
  --report-dir ./sandbox-report \
  --gateway-port 8766 \
  --gateway-tls-port 8767 \
  --print-json
```

`ready` 事件与 `/__health/ready` 会返回：

- `gateway_url`：HTTP 网关地址（例如 `http://127.0.0.1:8766`）
- `gateway_tls_url`：HTTPS 网关地址（例如 `https://127.0.0.1:8767`）
- `gateway_ca_cert`：本地沙箱自签测试 CA 公钥路径（默认 `<data-dir>/tls/local-sandbox-ca.pem`；叶子证书包含 `localhost`、`127.0.0.1`、`::1` SAN）

### 2. 客户端信任本地测试 CA（不关闭 TLS 校验）

- **Python**（`demos/python-subscription-pay/util/client_util.py` 的 `HttpUtil` 默认开启 `CERT_REQUIRED` 与主机名校验）：

```bash
export SSL_CERT_FILE=./sandbox-data/tls/local-sandbox-ca.pem
```

- **Java**（先导入到临时 PKCS12 truststore，再在每次 `java` 启动参数中同时传入 `-Djavax.net.ssl.trustStore` 与 `-Djavax.net.ssl.trustStorePassword=changeit`）：

```bash
keytool -importcert -noprompt -alias hf-local-sandbox-ca \
  -file ./sandbox-data/tls/local-sandbox-ca.pem \
  -keystore ./sandbox-data/tls/local-sandbox-truststore.p12 \
  -storetype PKCS12 -storepass changeit

# 通过 JAR（或 classpath）运行 Java Demo 时必须附带两个 truststore JVM 参数：
java -Djavax.net.ssl.trustStore=./sandbox-data/tls/local-sandbox-truststore.p12 \
  -Djavax.net.ssl.trustStorePassword=changeit \
  -jar demos/java-subscription-pay/target/java-subscription-pay-1.0.0.jar \
  SubscriptionOpenDemo --live --request /tmp/open_req.json
```

> 若先运行过 `mvnw -f demos/java-subscription-pay/pom.xml -DskipTests package`，上述 JAR 即位于 `demos/java-subscription-pay/target/java-subscription-pay-1.0.0.jar`；也可改用 `-cp "demos/java-subscription-pay/target/classes:demos/java-subscription-pay/target/lib/*" com.huifu.subscription.demo.SubscriptionOpenDemo`。

- **PHP**（在 `php -d` 参数中显式指定 `curl.cainfo` 与 `openssl.cafile`）：

```bash
php -d curl.cainfo=./sandbox-data/tls/local-sandbox-ca.pem \
  -d openssl.cafile=./sandbox-data/tls/local-sandbox-ca.pem \
  demos/php-subscription-pay/demo/SubscriptionOpenDemo.php --live --request /tmp/open_req.json
```

> 安全提示：仅将 `local-sandbox-ca.pem` 与 `local-sandbox-truststore.p12` 用于本机离线沙箱调试，不要将其安装到系统/生产全局信任库，也不要使用关闭证书/主机名校验的客户端参数。

### 3. 从空数据目录完成凭证导出、构造请求并调用本地 Demo

确认第 1 步 `serve --credential-profile official-demo --data-dir ./sandbox-data` 已启动完成（首次从空目录启动会自动在 `./sandbox-data` 下生成商户与沙箱双密钥及本地 CA 证书），随后在新终端执行：

```bash
# 3.1 导出 official-demo 本地双密钥凭证到临时文件
./hf-payment-local-sandbox credentials export \
  --credential-profile official-demo \
  --allow-private-export \
  --data-dir ./sandbox-data \
  --format json > /tmp/local-sub-creds.json

# 3.2 从导出的 JSON 读取 PRI_KEY（merchant_private_key）与 SYS_PUB_KEY（merchant_public_key）
eval "$(python3 - <<'PY'
import json, shlex
c = json.load(open('/tmp/local-sub-creds.json', encoding='utf-8'))
print(f"export PRI_KEY={shlex.quote(c['merchant_private_key'])}")
print(f"export SYS_PUB_KEY={shlex.quote(c['merchant_public_key'])}")
PY
)"

# 3.3 配置 demos/*-subscription-pay 所需全部环境变量（8 个，含 TLS 信任变量）
export SSL_CERT_FILE=./sandbox-data/tls/local-sandbox-ca.pem
export appId=6666000108840829
export host=127.0.0.1:8767
export projectNo=PJ2026E2E
export templateId=TPL2026E2E
export huifuId=6666000108840829

# 3.4 准备合成请求文件 /tmp/open_req.json（KAC 外层 product_id 可选，jpt-x-skill-source 为 hfss/1.0.0，jpt-x-skill-huifu_id 为 appId/sys_id）
# 默认不传 deduction_first_force（避免触发 D08 未确认时序模拟）
cat <<'EOF' > /tmp/open_req.json
{
  "data": {
    "req_seq_id": "DEMO-OPEN-20261118-01",
    "req_date": "20261118",
    "project_no": "PJ2026E2E",
    "template_id": "TPL2026E2E",
    "bind_card_method": "1",
    "bill_nos": "DEMO-BILL-01;DEMO-BILL-02",
    "card_name": "本地测试用户",
    "bank_id": "00000000",
    "dc_type": "D",
    "page_ret_url": "https://127.0.0.1.invalid/return"
  },
  "sensitive": {
    "cert_no_rsa": "110101199001011234",
    "mobile_no_rsa": "13800000000",
    "card_no_rsa": "6222020000000000000"
  }
}
EOF

# 3.5 执行 Python --live 本地 HTTPS 请求（Java / PHP 可直接复用同一组环境变量和 /tmp/open_req.json）
python3 demos/python-subscription-pay/demo/subscription_open_demo.py --live --request /tmp/open_req.json
```

全部 8 个环境变量含义（`PRI_KEY` / `SYS_PUB_KEY` / `appId` / `projectNo` / `templateId` / `huifuId` / `host` / `SSL_CERT_FILE`）：
- `PRI_KEY`：来自导出 JSON 的 `merchant_private_key`（PKCS8 Base64，请求签名用）。
- `SYS_PUB_KEY`：来自导出 JSON 的 `merchant_public_key`（沙箱平台公钥 X509 Base64，用于加密 `*_rsa` 敏感字段及验证响应/通知签名）。
- `appId`：外层 `sys_id`（`official-demo` 为 `6666000108840829`；KAC 出站头 `jpt-x-skill-huifu_id` 与之一致，`jpt-x-skill-source` 为 `hfss/1.0.0`）。
- `host`：本地 HTTPS 网关 `host:port`（示例 `127.0.0.1:8767`）；`SSL_CERT_FILE` 供 Python 信任测试 CA；Java 使用上面 `keytool` + `-Djavax.net.ssl.trustStore` / `-Djavax.net.ssl.trustStorePassword=changeit`；PHP 使用 `-d curl.cainfo` / `-d openssl.cafile`。
- `projectNo` / `templateId` / `huifuId`：项目号、模板号，以及后台推送通知验签时的商户身份核对值。

或直接运行仓库提供的一键本机 HTTP(S) 端到端验证脚本（自动定位 Go 工具链或通过 `--go-bin` 指定、信任本地 CA、验证全部 9 个主动接口 + 5 类后台推送 + 13 个斗拱 1.6.0 接口）：

```bash
python3 -m pip install -r demos/python-subscription-pay/requirements.txt
python3 scripts/verify_subscription_local_sandbox.py
```

验收已解压的本机平台预览包时，将其可执行文件路径传给同一脚本的 `--sandbox-bin` 参数。脚本用临时凭证和随机回环端口启动该文件，逐次验证签名、通知回执及报告。

### 4. 已实现的 9 个主动接口与 5 种后台推送控制面

- 9 个主动网关端点（`/kac-institutepay-ser/api/`）：
  `subscription/open`、`subscription/query`、`multiperiod/query`、`bill/query2`、`multiperiod/stop`、`bill/stop`、`refund`、`refund/query`、`contract/sms/send/record`。
- 协议与差异对齐：
  - 请求严格按 Fastjson 1.2.62 规范化 + SHA256withRSA 验签；`*_rsa` 敏感字段使用沙箱私钥 RSA/ECB/PKCS1Padding 解密。
  - `subscription/query` 绑卡返回 `bind_status="S"`，`multiperiod/query` 返回 `bind_status="Y"`；两者 `size` 按 `T47/R16`、`T51/R16` 返回 8 位前导零定长字符串（如 `"00000000"`、`"00000001"`、`"00000003"`），与实际 `multi_period_info_details` 条数一致。`subscription/open` 返回的 `agreement_url`（`T44/R28`，最长 256 字符）使用短稳定映射标识（`/__merchant/subscription/authorize?ref=<short_ref>`），对最长 128 字符含非 ASCII 与转义字符的合规 `multi_period_no` 均保持总长 `<= 256` 且可在本机真实打开定位原合同，同时保留历史 `?multi_period_no=` 查询兼容；开通及追加账单生成的 `bill_name`（`T57/R19`，最长 30 字符）按 UTF-8 字符安全构造，保留原合同名前缀与 `-第N期` 期次且不截断请求中的 `multi_period_name`（最长 50 字符）。`bill/query2` 默认返回字符串金额，附加请求头 `jpt-x-sandbox-scenario: SUB_DECIMAL_RESPONSE` 可让 bill_amt、charge_amt 返回裸 JSON 小数。wait_charge_amt 始终为字符串，例如 "0.00"，并参与响应 RSA 签名。旧版 Demo 仍可访问沙箱兼容路径 `bill/query`。
  - 同一活跃 `req_seq_id` 与合同/账单状态严格幂等防重放：`subscription/open`（T44/R1）、`contract/sms/send/record` 与 `multiperiod/stop` 均按 `req_date + req_seq_id` 去重（`subscription/open` 在验签、解密后按明文及业务字段计算内部幂等摘要，同日随机 RSA 重加密重放返回相同结果、同日同流水改载荷返回 `22000004` 冲突、不同日期使用相同 `req_seq_id` 可分别受理不同合同/账单且旧单留存；`bill/stop` 与 `refund` 维持既有单流水约束，不全局放宽；`subscription/open` 的 `bill_nos` 按 UTF-8 字符数、唯一性及总长 `<= 2000` 校验）。因 `subscription/query`（T47/R3）仅传 `org_req_seq_id` 而不含原日期且尚无官方消歧规则，当同一 `req_seq_id` 跨日开通多份合同时，本机沙箱显式返回 `22000004` 歧义拒绝（后台 `/__admin/subscription/bind` 与 `/__admin/subscription/deliver` 仅传歧义流水而未指定 `multi_period_no` 时同样返回 HTTP 400 且不修改状态或投递通知），请改用 `multiperiod/query` 或显式传 `multi_period_no`；单一候选的既有调用方保持不变。
  - **`BindCard` 首次事件快照与重放隔离**：实际绑卡（`POST /__admin/subscription/bind`）与 `POST /__admin/subscription/deliver`（`msg_type="BindCard"`）共用同一锁内首次绑卡事件快照。首次绑卡后即便追加账单或推进时钟，再以 `duplicate=true` 重投 `BindCard` 仍原样复用首次事件的报文、流水、时间与签名原文（ACK 摘要稳定），不产生额外状态变更或扣款；从未绑卡的 `STOP` 或 `PROCESS` 合同禁止凭 `duplicate=true` 变为 `S` 或发送成功通知（返回 HTTP 400），已绑卡后终止的合同仍可合法重放其历史绑卡事件。
  - **`subscription/open` 用户编号分配与授权归属（T44/R1、R4、R26；T51/R11）**：验签解密后同日同明文重加密重放沿既有幂等摘要原样返回首次分配的 `user_no` 与 `auth_token`，不额外签发新令牌，也不重新激活已过期令牌。在 2 小时有效期内（`now < expires_at`，含合法跨日续用）传入服务端已签发的有效 `auth_token` 时，复用原 `user_no` 与该 `auth_token` 并刷新有效期。对于空 `auth_token` 首开、已过期（`now >= expires_at`，满 7200 秒及以上）或未签发的客户端输入字符串，本机沙箱策略为按新用户开通：在锁内分配独立模拟 `user_no`（长度 `<= 20`）并签发全新的服务端 `auth_token`（长度 `<= 32`，未曾签发且不同于传入值），绝不跨人撞号；已过期旧令牌的原归属 `user_no` 与原到期时间完整保留不变（不改绑、不续活），未签发的输入也不会直接变成服务端有效授权，原合同与原账单归属保持不变。需注意：过期 `auth_token` 是按新用户另发授权还是直接拒收属于生产线上确认边界，按新用户开通并轮换新授权是本机沙箱模拟策略。
- **`BillRelease` 提前通知与实际出账区分、显式目标、完成态追加与防倒序/重放口径（P104–P106、P67）**：触发 `BillRelease` 若传入 `bill_no`，严格按该 `bill_no` 匹配（已存在时校验所属合同与金额、未传 `duplicate=true` 不重复释放；新 `bill_no` 按请求金额创建并计入合同），不再跨账单降级释放合同内第一张待出账单；仅省略 `bill_no` 时按合同查找首张可触发 `BillRelease` 的 `WAIT_RELEASE` 账单。按 `notify-bill-release.md`（P104–P106）与 `bill-stop.md`（P67），本机沙箱以当前沙箱业务日期（随 `POST /__admin/clock/advance` 推进）与账单 `bill_release_date` 比较，明确区分**提前通知**与**实际出账**：
  - 当 `bill_release_date` 晚于当前业务日期（未来期，例如已绑卡不限期数合同提前一个月通知下期账单）时，`BillRelease` 通知与 `bill/query2` 均保持 `WAIT_RELEASE`，当日调用 `bill/stop` 会按“未出账账单不能终止”拒绝且零副作用、不污染原 `req_seq_id`；未到出账日前重复调用非 `duplicate` 的 `BillRelease` 返回 HTTP 400，`duplicate=true` 则原样重放原提前通知载荷与 `req_seq_id`。
  - 当当前业务日期已到达或超过 `bill_release_date`（当前期或通过 `/__admin/clock/advance` 推进至出账日）时，对尚未实际出账的 `WAIT_RELEASE` 账单（包括此前已发过 `WAIT_RELEASE` 提前通知的未来期，不会被 `subReleaseByBil` 永久卡住）调用 `BillRelease` 会推进为 `WAIT_CHARGE`、发出新的已出账事件并刷新 `subReleaseByBil`，此后 `bill/query2` 返回 `WAIT_CHARGE` 且 `bill/stop` 可正常终止为 `STOP`；已实际出账后的非 `duplicate` 重复调用拒绝（HTTP 400），`duplicate=true` 原样重放最近一次已记录的 `BillRelease` 载荷与 `req_seq_id` 且不二次入账。
  - 对已付清（`FINISH`）合同成功追加新账单并计入总额后，合同状态自动回到 `PROCESS`，待新增账单扣足后重新回到 `FINISH`（`STOP` 合同、校验失败或重复出账均不改写合同状态，未绑卡合同亦不被误改写）。按本机防倒序与去重规则（不作为官方网关时序定论）：仅未出账 `WAIT_RELEASE`、绑卡后尚未扣款的首期 `WAIT_CHARGE`（`ChargeAmtFen=0` 且 `RefundedFen=0`）或本次显式新建的账单允许首次 `BillRelease`；对已扣款/部分扣款/已退款/`STOP` 的账单（包括 `D08` `deduction_first_force="Y"` 绑卡首扣后已进入 `ALREADY_CHARGE` 的账单）拒绝首次 `BillRelease`；`duplicate=true` 仅允许重放确实存在历史 `BillRelease` 记录（`subReleaseByBil`）的账单并原样复用原 `req_seq_id` 与载荷（不改变余额、状态或事件），无历史记录时（含未出账已 `STOP` 或仅走首扣的账单）同样拒绝，不合成新的 `REL` 流水。上述时钟推进与控制面单次投递属于本机联调模拟手段，与文档明确的提前一个月通知（P104–P106）和出账后方可终止（P67）规则严格区分。
- **`InPreRefund` 完成时间与重放不可变口径**：主动退款（`gateway`）在首次结算进入 `S` 时冻结 `finish_time`（14 位 `yyyyMMddHHmmss`），首次构造 `InPreRefund` 通知后冻结不可变业务载荷；后续跨秒自动/手工投递或 `duplicate=true` 重放原样复用首次完成时间与签名原文（SHA-256 摘要与 `RECV_ORD_ID_<sha256>` ACK 保持一致），不发生重复财务变动；首次投递晚于结算时仍沿用首次结算的 `finish_time`，并严格隔离主动退款、后台 `InPreRefund` 与 `IcsAutoRefund` 归属。
- **`IcsAutoRefund` 与 `RECV_ORD_ID` 应答口径**：`IcsAutoRefund` 的 `resp_code`/`resp_desc` 随 `trans_stat`（`S` vs `F`）严格区分，`remark` 仅保留或补充备注说明；KAC 推送及 `replay --kind subscription-notify` 接收端必须返回 HTTP 200 且原始响应正文从第 0 字节起以 ASCII `RECV_ORD_ID` 开头（裸前缀、附后缀与尾换行均认可；前置空格/换行/BOM、大小写不符或非 200 均不确认并按重试策略重投）。
- **订阅历史重投（`duplicate=true`）只读口径**：`/__admin/subscription/deliver` 在 `duplicate=true` 下仅在锁内按既有事件稳定标识只读查找并重放历史快照，绝不新建扣款/退款、绝不改账或占号：`AutomaticDeduction` 支持 `req_seq_id`/`sys_seq_id`/`hf_seq_id`（区分省略状态与显式 `S`/`F` 冲突，历史 `F` 省略状态可重放）；`InPreRefund` 后台事件支持 `req_seq_id`/`hf_seq_id`、非 ICS 退款支持 `refund_seq_id`（同时传入须一致；未结算主动退款 `P` 禁止凭 `duplicate=true` 结算，已结算 `S` 但尚未投递的主动退款允许首次晚投并沿用固化 `finish_time`）；`IcsAutoRefund` 仅支持退款 `req_seq_id`/`hf_req_id`（`org_hf_req_id`、`ticket_id`、同额或最近付款不可单独指认历史退款）。缺失合法事件号、陌生号、跨归属或矛盾标识均返回 HTTP 400 且零副作用。
- **短信日志、普通扣款时序与首扣顺序（P42、P104–106、P169–171 & D08）**：
  - 按 `sms-send-record.md`（P169–171），提交 `contract/sms/send/record` 只登记短信发送日志，**不会触发扣款**；普通 `AutomaticDeduction`（`pay_status="S"` 且非 `D08` 首扣）除要求目标账单存在已接受短信记录（`bill.SmsCount > 0`）外，还校验当前沙箱业务日期与出账状态：对尚未到达 `bill_release_date` 的未来期或仍处于 `WAIT_RELEASE` 未实际出账状态的账单，即使已下发 `WAIT_RELEASE` 预告并已上送短信，仍拒绝普通成功扣款（返回 HTTP 400），全额/部分金额拒绝后账单状态、余额、流水和成功通知/投递计数零变更。推进时钟至 `bill_release_date`（含出账日到 `payment_due_date` 之间）及 `payment_due_date` 之后、经实际 `BillRelease` 进入 `WAIT_CHARGE` 且满足短信/金额条件后，同流水重试受理一次、幂等重放只计一次。说明：因本机沙箱无真实商户控台模板配置（P42）且按统一 `+5` 日合成 `payment_due_date`，在 `bill_release_date <= 当前业务日期 < payment_due_date` 且已实际进入 `WAIT_CHARGE`（待核销）后的中间阶段允许本机模拟扣款，属本机联调策略而不虚构额外生产窗口限制；合法历史扣款事件重放、STOP 拒绝及 `D08` 显式首扣模拟均保持独立语义。
  - 按 `known-differences.md`（D08），生产上 `deduction_first_force="Y"`（绑卡即扣）与首期短信要求及 0–6 点截止规则的交互尚待官方最终确认；本沙箱默认开户省略该字段，仅当请求显式传 `deduction_first_force="Y"` 时，`POST /__admin/subscription/bind` 会在绑卡时附带触发一次受标记的首扣模拟响应（事件日志 `events.ndjson` 记录 `"first_force_sms_unconfirmed_boundary": "D08_simulated_without_sms"`，不作为官方定论）。
- **STOP、统一退款预算、预留、结算与后台关联**：
  - `multiperiod/stop` 与 `bill/stop` 会将 `WAIT_CHARGE` / `PORTION_CHARGE` 终止为 `STOP`，已扣成功部分与剩余可退额（`charge_amt - refunded - pending`）保留不受破坏；已为 `STOP` 的合同或账单拒绝新短信日志、非重复重放的 `BillRelease` 和新扣款，幂等重放既有 `STOP` 的通知则返回 `duplicate: true`。
  - 主动 `/refund` 创建 `WAIT` 预留，与后台 `InPreRefund`、`IcsAutoRefund` 共用统一可退可用额（`ChargeAmtFen - RefundedFen - pending`），防超退且拒绝将已失败退款改写为成功；后台合法 `InPreRefund` 与 `IcsAutoRefund` 可凭自身退款 `req_seq_id` 调用 `/refund/query` 查询。
  - `IcsAutoRefund` 严禁拿 `bill.BillNo` 伪造 `org_req_seq_id`，显式 `org_hf_req_id` 先校验其真实存在、成功且归属当前账单与项目（失败则拒绝且不改账单/预留/索引），同时受原支付可退余额外限与账单可用余额双重约束；失败通知（`trans_stat="F"`）仅记录失败事实不记账。
- 5 种后台通知（`BindCard`、`BillRelease`、`AutomaticDeduction`、`InPreRefund`、`IcsAutoRefund`）：
  1. 启动时传 `--subscription-notify-target http://127.0.0.1:<port>/notify`，或在运行时调用 `POST /__admin/subscription/notify-target`（需带 Admin Bearer Token 与 `X-Huifu-Sandbox-CSRF` 头）。
  2. 访问开户返回的 `agreement_url`（`GET /__merchant/subscription/authorize`）查看授权页，随后调用 `POST /__admin/subscription/bind` 完成模拟绑卡并自动推送 `BindCard`。
  3. 通过 `POST /__admin/subscription/deliver`（`msg_type` 取 `BillRelease`、`AutomaticDeduction`、`InPreRefund`、`IcsAutoRefund`）触发其余推送；本地接收方使用 `demos/python-subscription-pay/demo/common_asyn_demo.py`（`process_asyn_result`）或 Java/PHP 对应 `AsynDemo` 验签并返回 `RECV_ORD_ID_<sha256>` 文本确认。

### 5. 已确认本机口径与待真实资料确认边界

| 类别 | 已确认本机实现口径 | 待真实资料确认边界（沙箱不擅自定论） |
| --- | --- | --- |
| 订阅协议（9+5） | Fastjson 1.2.62 规范化 + SHA256withRSA、`*_rsa` 解密、5 类异步表单验签与 `RECV_ORD_ID_<sha256>`、`auth_token` 2 小时内同用户续用与过期/未签发时保留原归属并轮换新授权的本机策略、P169 普通扣款前置短信日志、STOP 阻止新出账/新扣款、统一退款预算/预留与 ICS 真实支付流水关联 | `subscription/open` 与 `refund` 的 `custom_notify_url` 交易异步回调格式/触发条件、`auth_token` 过期后生产选择拒绝或另发授权、`deduction_first_force="Y"` 在生产是否豁免短信及 0–6 点时间窗精确阈值（D08） |
| 斗拱接口（13 条） | `hfps/1.6.0`：聚合 1 分钟不可关单（`20000001`）与终态码（`23000000`/`30000001`）、关单后查询保持 `F`、`HuifuID`/原单类型/`org_req_date` 全入口校验、聚合 `U_JSAPI` `pay_info` 与渠道条件必填（`T_JSAPI`/`T_MINIAPP` `sub_openid`、`U_JSAPI` `qr_code`+`customer_ip`）、托管 H5/PC 单选 `trans_type` 保真及普通通知渠道 `Object` 形态、支付宝小程序 `pre_order_type=2` 外层 `app_data` 原始字符上限 2000 与 `jump_url` `<= 256`（直达/紧凑直达/本机控制面短链接 302）、`pre_order_type=3` `miniapp_data.need_scheme` 必填校验、聚合查单 `tx_metadata` 五项子对象按官方查询原件输出 `String(JSON)` 逐层解码、聚合补贴参与方/承担方同主体身份与模拟账号完整稳定、补贴入参类型与下限严格校验、聚合手续费补贴结果按 `AMT*0.0021` 整数分向下取整与上限规则投影、`filequery` `task_details`/`file_details` + 本机 ZIP（常规类型内含 CSV，`SETTLE_FUND_BILL` 内含真实 OOXML `.xlsx` 工作簿）下载 + `RECON_EMPTY`/`RECON_FAILED` | 真实通道费率/分账清结算资金流、建单同步响应扩展字段在真实线上的包装差异、支付宝小程序真实客户端拉起与生产网关超长 `jump_url` 缩短策略、普通托管通知 `remark` 超过 45 字符/字节时生产拒绝/截断/透传及长度单位口径、补贴缺省账户的真实默认账户规则、补贴本金 `ACCT_FEE` 与商户手续费补贴并存时的生产计算/活动配置明细（`cur_allowance_config_infos`）、真实银行渠道权限与生产公网对账模板（含生产 CSV/XLSX 真实业务表头）/分片及下载签名 |

## 存量 13 个接口（huifu-pay-integration 1.6.0）对齐说明

- 正常 `serve` 默认遵循 `huifu-pay-integration` 1.6.0（建议携带 `jpt-x-skill-source: hfps/1.6.0`），并默认开启 `--enforce-close-min-age=true`（1 分钟聚合关单保护，响应码 `20000001`）。如需在测试中快速推进时间而不真等待 60 秒，可调用控制面 `POST /__admin/clock/advance`（`{"seconds": 65}`）；如需回放冻结的 `huifu-pay-integration-1.3.0-r4` 历史兼容规则（如终态关单错误码 `LS200004`、跳过 1 分钟与银联关单限制），请显式传 `--legacy-r4-compat --enforce-close-min-age=false` 或运行 `validate scenarios`。
- `POST /v2/trade/hosting/payment/preorder`：`pre_order_type=2`（支付宝小程序）与 `3`（微信小程序）不再强制要求 `hosting_data`（仅 `pre_order_type=1` 必传）。
- `POST /v2/trade/check/filequery`：`task_details`（含 `huifu_id`、`data_date`、`file_id`、`file_name`、`bill_type`、`task_start_time`、`task_end_time`、`download_url`、`task_stat`）与 `file_details`（含 `huifu_id` 等）对齐返回数组形态；默认 `1.6.0` 模式对齐 `reconciliation-v2.md`（186/193/198/223–225 行）与 `hostingpay-query-reconciliation.md`（200/212 行），`file_name` 为 `<file_date>_<huifu_id>_<bill_type>.zip`，成功（`FP` → `S`）后本机回环 `download_url` 返回 `Content-Type: application/zip` 的标准 ZIP 压缩包（按商户/日期/类型严格隔离、重复下载字节一致）：
  - **`SETTLE_FUND_BILL`**：ZIP 内含单个标准 OOXML 工作簿成员 `<file_date>_<huifu_id>_settlefund.xlsx`（工作表 `settlefund`，使用与 CSV 一致的 6 列合成字段与数据，可由 Apache POI 等标准工作簿客户端直接解析；`RECON_EMPTY` 时 `record_count=0`，工作表仅含表头行）；生产真实业务表头与多文件分片仍待线上样本确认。
  - **其余已支持类型**（`TRADE_BILL`、`SETTLE_BILL`、`SPLIT_BILL`、`WITHDRAWAL_BILL`、`SETTLE_USER_BILL`、`MERGE_BILL` 及对应月账单）：ZIP 内含单个本机合成 CSV 成员（如 `<file_date>_<huifu_id>_order_1.csv`、`<file_date>_<huifu_id>_settle_1.csv` 等，标准库 Go `archive/zip` 或 Python `zipfile.ZipFile` 可直接解包读取；`RECON_EMPTY` 时 `record_count=0`，ZIP 内含仅表头 CSV）。
  - 全部类型均支持失败（`F`，无 `file_details`，首次由 `FP → F` 时固化 `task_end_time` 并在重复/并发查询及推进时钟后保持 `file_id`/`task_start_time`/`task_end_time` 稳定不变，按 `file_id` 下载返回 HTTP 409）与过期/禁止/不存在下载（HTTP 410/403/404）；显式 `--legacy-r4-compat` 保留冻结历史裸 CSV（`.csv` / `text/csv;charset=utf-8`）下载兼容。
- `POST /v2/trade/hosting/payment/close` 与 `POST /v2/trade/payment/scanpay/close`：拒绝终态 `S`/`F` 订单（1.6.0 下聚合返回 `23000000`，托管返回 `30000001`）；聚合关单拒绝对银联二维码（`U_*`）关单（错误码 `23000004`），正常 `serve` 默认执行 1 分钟内不可关单（`20000001`）且允许 `jpt-x-sandbox-scenario: CLOSE-WITHIN-ONE-MINUTE` 透传到关单校验；聚合关单处理中暂停 `scanpay/query` 自动推进成功，且已达 `S` 的支付不被关单覆写为 `F`；`closequery` 在正常模式下强制校验 `req_date`、`req_seq_id`、`huifu_id`、`org_req_date` 及原单定位键并原样回传 `req_date`/`req_seq_id`；所有查询、关单、退款、退查及分账查询入口均校验 `huifu_id`、原单类型（聚合/托管隔离）及必填 `org_req_date` / `req_date`，同 `req_seq_id` 跨商户/日期/产品在回调、通知、Webhook、手动投递、UI 与 `final-state.json` 保持完全隔离。
- **并发创建原子幂等**：`POST /v4/trade/payment/create` 与 `POST /v2/trade/hosting/payment/preorder` 对 `(kind, huifu_id, req_date, req_seq_id)` 的查重与建单在单次互斥锁内原子执行；并发同载荷只生成一个订单实体与同一套签发标识（`hf_seq_id`、`out_ord_id`、`party_order_id`、`pre_order_id`），每个签发键均可查回原单；并发同自然键不同载荷仅一个请求获受理，其余返回 `LS000006` 且不污染已建单记录。
- **托管合单（`merge_pay_flag=Y` / `sub_orders_request` / `sub_orders_response`）**：`POST /v2/trade/hosting/payment/preorder`（`pre_order_type` 为 `1`/`2`/`3`，不支持 `4`，且不可同时启用 `multi_pay_way_flag=Y` 或 `split_pay_flag=Y`）支持字符串承载的 `sub_orders_request`（2..20 笔子单、每笔 `>= 0.01` 且总额等于 `trans_amt`、同一 `huifu_id` 当天 `sub_req_seq_id` 唯一）。预下单与退款 `sub_orders_request` 内已支持的目录 `String` 字段均严格校验为 JSON 字符串（拒绝 number/bool/object/array 隐式强转；选填 `null` 按缺省处理；金额须为保留两位小数的十进制字符串；忽略未知扩展字段）。`merge_pay_flag=Y` 订单与 `splitpay/query` 严格互斥（误调用 `splitpay/query` 返回 `LS200009` 且不合成拆单子单）。支付侧 `queryorderinfo` 与签名支付异步通知投影支付子单列表 `sub_orders_response`（含子单标识、金额与按原子单 `delay_acct_flag` 映射的 `fund_freeze_stat`，支付异步保留官方 `sub_trams_amt` 拼写与 `is_div`），用于核对合单支付子单状态及获取退款所需 `sub_hf_seq_id` / `sub_req_seq_id`。退款侧合单调用 `htRefund` 必须传退款 `sub_orders_request`（校验父子双余额、在途预留与同笔 `sub_req_seq_id` 唯一），并在受理时记录/快照各目标原子单的冻结状态（`FREEZE`/`UNFREEZE`）；按官方契约，`htRefund` 首次受理与同流水 `P`/`S` 重试的同步回执仅提供父级退款摘要（如 `resp_code`、`req_date`、`req_seq_id`、`hf_seq_id`、`ord_amt`、`trans_stat`），**不包含** `sub_orders_response`；子单退款列表 `sub_orders_response` 及其冻结快照须从 `queryRefundInfo`（`P`/`S` 态一致）回包或签名退款异步通知读取。
- **建单重放、银联 JS 唤起参数、聚合渠道条件必填与托管失效时间**：`T_JSAPI`、`A_JSAPI`、`U_JSAPI` 等聚合下单同载荷重放均保留稳定的 `pay_info` 与渠道扩展字段（不新发 `hf_seq_id`）；其中 `U_JSAPI` 按 `unionpay-js-guide.md:40–53` 返回可直接赋给 `window.location` 的本机稳定模拟 URL（`https://local-sandbox.invalid/unionpay/jsapi/pay?...`，不把商户上送外站地址作为联调跳转目标），`U_NATIVE` 保持返回 `qr_code`。默认 `1.6.0` 下 `POST /v4/trade/payment/create` 在分配流水与建账前按 `trade_type` 校验官方明确声明的 `method_expand` 必填项：`T_JSAPI` 与 `T_MINIAPP` 必传非空字符串 `sub_openid`（不波及 `T_APP`），`U_JSAPI` 必传非空字符串台牌 `qr_code` 与持卡人 `customer_ip`（不波及 `U_NATIVE` 与反扫），缺失或类型不合规签回 `LS200007` 且零副作用（同流水补齐后可成功一次）；显式 `--legacy-r4-compat` 保留历史回放兼容。托管 H5/PC 请求省略 `time_expire` 时按 10 分钟生成并固化 `yyyyMMddHHmmss` 默认值，初次与重放均返回稳定的 `time_expire`、`goods_desc`、`current_time`，且重试不刷新绝对失效时间。
- **1.6.0 聚合扩展、补贴校验与逐阶段解码口径**：
  - **不同阶段的字段路径与 wire 类型区分**（切勿把查单的双层 `String(JSON)` 规则无差别套用到建单、异步或 `r4`）：
    1. **请求侧（`POST /v4/trade/payment/create` `request.data`）**：禁止传 `tx_metadata` 包装层（否则返回 `LS200008`）；`acct_split_bunch`、`terminal_device_data`、`combinedpay_data`、`combinedpay_data_fee_info`、`trans_fee_allowance_info` 直接作为 `data` 顶层字段上送。默认 `1.6.0` 下，三项补贴容器本身必须按目录为 `String(JSON)`（`combinedpay_data` 为 `String(JSON Array)`，`combinedpay_data_fee_info`、`trans_fee_allowance_info` 为 `String(JSON Object)`），裸 JSON 数组/对象或非字符串将被签名拒绝（`LS200008`）且不创建业务状态。
    2. **建单与幂等重放响应（`POST /v4/trade/payment/create` `response.data`）**：`aggregation-create.md` 表格标注 `tx_metadata` 为展示分组且返回样例未携带补贴/设备扩展，而 `aggregation-order-tx-metadata.md` 指出同步返回存在包装差异（真实线上建单包装**未经线上实测验证**）。本机沙箱在 `1.6.0` 默认保留既有本地建单合同：`response.data.tx_metadata` 为 `String(JSON Object)`，解码一次即得投影后的业务对象/数组（`acct_split_bunch` 为 Object、`terminal_device_data` 为仅含 `terminal_ip`/`terminal_location` 的 Object、`combinedpay_data` 为 Array、`combinedpay_data_fee_info` 为 Object、`trans_fee_allowance_info` 为 Object，不含查单专属的 `allowance_type`/`no_allowance_desc`），以兼容既有建单调用方与幂等重放校验。
    3. **查单响应（`POST /v4/trade/payment/scanpay/query` `response.data`，含 `P`/`S`、正扫/反扫及微信/支付宝/银联/通用分支）**：严格对齐官方查询原件 `aggregation-query.md:137,486-490` 与原子目录 `payment-complete-field-catalog.md:1227-1275`——外层 `data.tx_metadata` 为 `String(JSON Object)`，解码一次后，同一子表内明确为 `String(JSON)` 的全部五项子字段均编码为 JSON 字符串，需再各自解码一次得到业务对象/数组（业务对象内部字段如 `acct_split_bunch.acct_infos`、`cur_allowance_config_infos` 保持原生 Array/Object，不再额外编码）：
       - `tx_metadata` → `JSON.parse` → `acct_split_bunch`（`String` → `JSON.parse` → `Object`）
       - `tx_metadata` → `JSON.parse` → `combinedpay_data`（`String` → `JSON.parse` → `Array`）
       - `tx_metadata` → `JSON.parse` → `combinedpay_data_fee_info`（`String` → `JSON.parse` → `Object`）
       - `tx_metadata` → `JSON.parse` → `trans_fee_allowance_info`（`String` → `JSON.parse` → `Object`，附带 `allowance_type` 与 `no_allowance_desc`）
       - `tx_metadata` → `JSON.parse` → `terminal_device_data`（`String` → `JSON.parse` → `Object`，仅含允许的 `terminal_ip`/`terminal_location`；仅有 MAC/IMEI 等指纹时不透传指纹也不臆造定位值）
    4. **聚合付款异步通知（正扫/反扫 `resp_data`）**：无 `tx_metadata` 包装层，按各自异步字段表直接展开在 `resp_data` 顶层：`combinedpay_data` 为 `String(JSON Array)`、`combinedpay_data_fee_info` 为 `String(JSON Object)`、`trans_fee_allowance_info` 为 `Object`（含 `allowance_type`，未补贴时附带 `no_allowance_desc`）、`acct_split_bunch` 为 `Object`（配 `is_div`）、`mer_dev_location` 为 `Object`（仅含 `terminal_ip`/`terminal_location`）。
    5. **历史冻结模式（`--legacy-r4-compat`）**：保持 `1.3.0-r4` 旧合同，`tx_metadata` 维持原始 `Object` 形态与原始子字段，不做 `1.6.0` 嵌套字符串编码。
    6. **逐层解码示例（Python）**：
       ```python
       # 1) scanpay/query (1.6.0): 外层 tx_metadata 解一次，五项 String(JSON) 子字段再各解一次
       q_meta = json.loads(query_data["tx_metadata"])
       q_combined = json.loads(q_meta["combinedpay_data"])                # list[dict]
       q_fee_info = json.loads(q_meta["combinedpay_data_fee_info"])       # dict
       q_allowance = json.loads(q_meta["trans_fee_allowance_info"])       # dict
       q_terminal = json.loads(q_meta["terminal_device_data"])            # dict (terminal_ip/terminal_location)
       q_split = json.loads(q_meta["acct_split_bunch"])                   # dict (acct_infos is list)

       # 2) payment/create & replay (1.6.0 本地建单合同): 外层 tx_metadata 解一次即业务对象/数组
       c_meta = json.loads(create_data["tx_metadata"])
       c_combined = c_meta["combinedpay_data"]                            # list[dict]
       c_fee_info = c_meta["combinedpay_data_fee_info"]                   # dict
       c_allowance = c_meta["trans_fee_allowance_info"]                   # dict

       # 3) 聚合付款异步 resp_data (1.6.0): 顶层按各自目录类型读取
       n_combined = json.loads(notify_resp_data["combinedpay_data"])      # list[dict]
       n_fee_info = json.loads(notify_resp_data["combinedpay_data_fee_info"])  # dict
       n_allowance = notify_resp_data["trans_fee_allowance_info"]         # dict (已为 Object)
       ```
  - **1.6.0 补贴入参约束**：`combinedpay_data[].amount` 若传非空值须为 `String`、固定两位小数且 `>= 0.01`（如 `"1.5"`、`"1"`、`"0.00"` 或数值均返回签名 `LS200008` 且不创建状态）；`combinedpay_data[]` 中的 `huifu_id`/`user_type`/`acct_id` 与 `combinedpay_data_fee_info` 中的 `huifu_id`/`acct_id` 等声明为 `String` 的子项若传非字符串（数值、布尔、数组、对象）均签名拒绝（`LS200008`）；`trans_fee_allowance_info.allowance_fee_amt` 区分省略（缺键/`""`/`null` 按未申请 `0.00` 处理）与明确传入——明确传入时须为 `String` 且至少 1 分（明确 `"0.00"` 返回 `LS200008`；合规 `"0.01"` 在零手续费订单上仍受理并封顶输出 `"0.00"`、`no_allowance_desc="5"`）。聚合退款（`scanpay/refund`）顶层选填 `combinedpay_data` 在默认 1.6.0 下同样于占号建账前严格校验真实 `String(JSON Array)`（非空数组）及每项必填字段 `huifu_id`（`String(32)`）、`user_type`（`channel`/`merchant`/`agent`/`mertomer`）、`acct_id`（`String(32)`）与 `amount`（`String(14)` 两位小数 `>= 0.01`），非法输入签回 `LS200008` 且零副作用，省略该字段保持可用（不揣测未有官方字段表依据的实盘补贴分摊或退费估值）。订阅与 `--legacy-r4-compat` 历史解析行为保持不变。
  - **补贴参与方身份、同主体账号与本机费率模拟规则**：所有请求选填省略场景均正常受理，未发送的父对象一律不虚构；仅在父对象存在时为回包必填（`Y`）字段补齐稳定、归属同一主体的非空值（不原地改写存储的 `Payment.TxMetadata`，不污染请求幂等摘要或其他订单）：
    - 显式传入的 `huifu_id`/`user_type`/`acct_id`/`amount` 照实保留、绝不被其他子行覆盖；若调用方在两条输入中明确传入了同一 `acct_id`，沙箱原样保留用户入参而不擅自改写，但不会将已被其他主体显式声明的账号作为缺省值自动复用或分配；
    - 省略 `huifu_id` 时，优先复用同订单内与当前显式 `acct_id` 无歧义绑定的唯一主体，或同订单唯一的补贴主体，多主体歧义或无显式主体时回落到订单商户 `payment.HuifuID`；
    - 省略 `acct_id` 时，同一交易的 `combinedpay_data[]` 与 `combinedpay_data_fee_info` 先统一解析全部实际参与主体并登记全部显式账号，再在单笔订单范围内无状态确定性分配（不依赖子行顺序、明细/承担方角色、Go map 迭代次序、并发/处理次序或当前阶段）：（1）若同一 `huifu_id` 在本单仅有一个无歧义且未被其他主体显式占用的显式 `acct_id`，直接复用该账号；（2）其余缺省主体按 `huifu_id` 字典序依次尝试本机模拟候选账号（`F` + 8 位数字，长度 9 <= 字段上限 32；默认本地档案商户 `6666000100000001` 首选 `F00000001`，其余主体首选原 `SHA-256` 候选值），若候选值已被本单其他主体显式声明或已自动分配（含其他主体显式占用 `F00000001` 的情形），则按确定性序号（`#1`、`#2`…）递增探测直至获得未占用账号。由此保证**同单内**自动分配绝不跨主体复用，且在建单、幂等重放、查单（`P`/`S`）、签名异步与并发读取间严格一致；**跨单范围**不维护全局可变账号表，非冲突主体及相同参与方/显式占用集合的订单跨单保持同一稳定账号且不互相污染，彼此无关的独立订单各自按本单参与方解析。省略 `user_type` 时优先同主体无歧义值，否则默认 `"agent"`；明细省略 `amount` 时输出 `"0.00"`。该默认账户、冲突规避与费率规则均为**本机联调模拟规则**，与真实汇付开户默认账户及生产费率规则严格区分，生产口径以实测资料为准。
    - 金额计算保持既有本机费率 `AMT*0.0021`（整数分向下取整，与 `payment_fee.fee_amount` 一致）：补贴本金（`combinedpay_data[].amount` 汇总，封顶于 `trans_amt`）、补贴部分手续费（`combinedpay_fee_amt = min(sum(combinedpay_data[].amount), trans_amt) * 21 / 10000`）与商户交易手续费（`receivable_fee_amt = payment_fee.fee_amount`、`allowance_fee_amt = min(申请值, receivable_fee_amt)`、`actual_fee_amt = receivable_fee_amt - allowance_fee_amt`）严格区分；查单 `allowance_type`（`0` 不补贴、`1` 全额补贴、`2` 部分补贴）与 `no_allowance_desc`（应收手续费为 `0.00` 时为 `"5"`、省略申请金额未补贴时为 `"9"`、已补贴时为空字符串 `""`）。线上真实费率表、补贴本金与商户手续费补贴并存时 `ACCT_FEE`/`TRANS_FEE` 扣减关系及 `cur_allowance_config_infos` 活动规则属待脱敏真样本确认边界。
  - **查单冻结、延时标识、分账退款、退还手续费、退查日期与备注口径**：
    - `method_expand` 在网关响应中按 `String(JSON Object)` 单层语义输出，不将请求 `auth_code` 原样回显为结果。`scanpay/query` 返回与支付状态及 `delay_acct_flag` 一致的 `delay_acct_flag`、`freeze_time`、`unfreeze_amt`、`unfreeze_time` 与 `fund_freeze_stat`；未传 `delay_acct_flag` 默认 `N`（非法值返回 `LS200008` 不建单）。当 `delay_acct_flag="Y"` 时，建单/重放与 `P`/`S` 查单均保留 `delay_acct_flag="Y"`（查单 `S` 态提供待确认金额 `unconfirm_amt`），在未经交易确认前始终保持 `fund_freeze_stat="FREEZE"`、`unfreeze_amt="0.00"` 与 14 位占位 `unfreeze_time`（不提前报告已解冻本金），正/反扫支付异步通知均返回 `is_delay_acct="1"` 与 `fund_freeze_stat="FREEZE"`；即时交易（`N`）在 `S` 态解冻并通知 `is_delay_acct="0"`。尚未解冻时的 14 位 `unfreeze_time` 占位仅用于满足合同 `Y`/14 位格式解析，不代表真实到账或渠道解冻（生产 `P` 态及延时交易 `unfreeze_time` 真实报文属待补脱敏资料缺口）。
    - 聚合退款（`scanpay/refund`）同步受理、幂等重放及带原单上下文的业务拒绝回执均按原子目录必填规则原样返回本次请求上下文的 `product_id`（不硬编码默认值）。当显式传入 `acct_split_bunch` 时，沙箱区分字段形态与业务规则校验：（1）非合法 `String(JSON Object)`、空对象、空数组、缺必填子字段、非字符串子字段或非两位小数正金额等格式/类型错误返回 `LS200008`；（2）以整分合并累计本次退款 `acct_infos` 与 `confirm_acct_infos` 全部明细金额，总额与 `ord_amt` 不等（含少 1 分、多 1 分等）在受理前返回 `23000003`（“退款分账金额总和必须等于退款订单金额”）；（3）定位并验证已成功（`S`）原支付后，依据该笔原支付自身的 `delay_acct_flag` 与 `Payment.TxMetadata["acct_split_bunch"]`（支持金额分账、比例分账、多行/重复主体及任意顺序，同商户不同原单互不借用）核对分账串：若退款包含任一 `confirm_acct_infos`（纯确认分账或与 `acct_infos` 混合），原支付必须为延时交易（`delay_acct_flag="Y"`），对即时原单（`delay_acct_flag="N"` 或省略默认 `N`，无论建单期是否传过 `acct_split_bunch`）均在受理前返回 `23000004`（“分账串信息与原交易不匹配”）；若原支付存在建单期分账串，所有退款 `acct_infos` 与延时单 `confirm_acct_infos` 的接收方 `huifu_id` 须属于原支付分账接收方集合；对无建单期分账串的原单传入 `acct_infos` 同样返回 `23000004`。上述拒绝均带真实签名且无副作用（不占退款流水与余额、不生成退款记录/事件/通知，同流水更正为合法普通分账后可正常受理、幂等重放并结算一次）。受理/重放与 `P`/`S` 退查以 `String(JSON)` 原样返回本笔分账明细，成功退款异步通知以 `Object` 返回 `acct_split_bunch`（含必填 `fee_amt`），并在 `final-state.json` 独立保存。1.6.0 下无显式分账退款请求保持可选且不虚构归属收单商户的 `acct_infos`（同步/查退省略可选 `acct_split_bunch`，异步通知返回仅含 `fee_amt` 的对象；冻结 `--legacy-r4-compat` 保留历史兼容投影）。本机沙箱不新增 `/v2/trade/payment/delaytrans/confirm` 交易确认 API、亦不虚构原交易确认记录：仅对延时原单（`delay_acct_flag="Y"`）允许在本地模拟分支上送 `confirm_acct_infos`（核对结构、整分总金额等于 `ord_amt` 及建单期分账名单），真实 `confirm_hf_seq_id` 归属、确认金额及单接收方累计可退清算上限属真实确认/清算待核范围。
    - **本机报表与控制面可退余额口径（非生产清算规则）**：`final-state.json` 支付项与控制面快照（`/__ui/state`、`/__admin/state` 及页面“支付”表“当前可退”列）在同一锁快照下明确区分两种余额并保证元/分一致，避免将未结算在途预留误读为可继续申请额度：
      - **当前可新申请退款额度**（`final-state.json` 的 `refundable_amount` / `refundable_amount_fen`、控制面 `refundable_amt` / `refundable_amount_fen`）：与网关退款受理上限完全同源——仅 `S` 态原支付可退，等于 `max(0, trans_amt_fen - refunded_amount_fen - pending_refund_amount_fen)`；未成功（`P`）或已关单/失败（`F`）支付固定为 `"0.00"` / `0`。例如 100.00 元 `S` 支付受理一笔 10.00 元 `P` 态退款后，`refunded_amount_fen=0`、`pending_refund_amount_fen=1000`、`refundable_amount_fen=9000`（`refundable_amount="90.00"`），此时申请 90.01 元会被 `23000003` 拒绝；该笔退款结算（`P → S`）后，`refunded_amount_fen=1000`、`pending_refund_amount_fen=0`、`refundable_amount_fen=9000`（不重复扣减）。
      - **已结算剩余差额与在途预留**（`final-state.json` 的 `settled_refundable_amount` / `settled_refundable_amount_fen`、`pending_refund_amount` / `pending_refund_amount_fen` 与控制面 `settled_refundable_amt` / `settled_refundable_amount_fen`、`pending_refund_amt` / `pending_refund_amount_fen`）：`settled_refundable_amount_fen` 反映仅扣除**已结算**退款（`S`）后的原单差额（`S` 态原单为 `max(0, trans_amt_fen - refunded_amount_fen)`，非 `S` 态为 `0`），用于与已结算口径字段（`refunded_amount`、延时 `unconfirm_amt`、托管 `order_stat` 及退还手续费累计基数）对照；`pending_refund_amount_fen` 反映当前 `P` 态在途退款预留总额（同 `(kind, huifu_id, req_date, req_seq_id)` 精确隔离，失败 `F` 退款不占预留）。
      - 可复验读法：调用 `POST /__admin/report` 后读取 `<report-dir>/final-state.json` 中 `payments["<kind>|<huifu_id>|<req_date>|<req_seq_id>"]` 的 `refundable_amount_fen`（当前可申请）与 `settled_refundable_amount_fen` / `pending_refund_amount_fen` / `refunded_amount_fen`，或 `GET /__ui/state`（及 `GET /__admin/state`）读取 `payments[]` 对应字段；两者均满足 `S` 态下 `refundable_amount_fen = max(0, settled_refundable_amount_fen - pending_refund_amount_fen)`。上述实时扣减与报表投影仅是本机沙箱可观测与联调防超退口径，**不构成真实汇付生产清算或账务入账规则**。
    - **聚合退还手续费本机整分规则（非生产清算定论）**：原单本地手续费固定沿用 `org_fee_fen = floor(trans_amt_fen * 21 / 10000)`（与 `payment_fee.fee_amount` 一致）。单笔退款在 `P` 态受理/查询预估退费 `floor(ord_amt_fen * org_fee_fen / trans_amt_fen)`；首次结算进入 `S` 时按原单累计已退本金 `new_settled_fen` 计算目标累计退费 `target_cum_fee = floor(new_settled_fen * org_fee_fen / trans_amt_fen)`，本笔实退手续费 `fee_fen = clamp(target_cum_fee - prev_refunded_fee_fen, 0, org_fee_fen - prev_refunded_fee_fen)` 并固化本笔退费及结算时点累计快照（`total_ref_amt`、`total_ref_fee_amt`、`ref_cut`）。由此保证普通全退、多笔部分退款（含反序结算与满额末分）及零费订单在同步回执、查退、成功通知三者间严格平账，且重复查询/通知不重复累加或超过原手续费；生产真实费率、退费比例与补贴/分账清算规则仍待脱敏实盘资料核实。
    - `scanpay/refundquery` 在 1.6.0 模式下遵循官方定位规则：传入退款全局流水号 `org_hf_seq_id` 时可省略 `org_req_date`，仅使用 `org_req_seq_id` 或 `mer_ord_id` 时必须提供 `org_req_date`（缺日期返回 `LS000002` 且不递增查询次数、不推进状态、不结算、不投递）；错日期、跨商户与多定位键冲突均在状态推进前拒绝；`--legacy-r4-compat` 保留冻结 `r4` 的历史调用兼容。`queryRefundInfo` 原样回显本次查询的 `req_date`/`req_seq_id`。`refund.settled` 与 `close.settled` 仅在首次进入终态时写入 `events.ndjson` 一次。
    - 聚合支付与聚合退款各自独立保存并原样回传商户上送的 `remark`（支持中文与转义字符，非字符串返回 `LS200008`）：支付备注在建单、重放、`P`/`S` 查单与支付异步中原样返回，退款备注在受理、重放、`P`/`S` 退查与退款异步中原样返回；两者互不串用，未传备注时不从原支付或其他退款继承。
    - **1.6.0 交易/退款金额严格校验与 `synthetic` 产品上下文防串用**：默认 1.6.0 下聚合建单（`create`）、托管预下单（`preorder`）的 `trans_amt` 以及 `scanpay/refund` 与 `htRefund`（覆盖普通、合单与拆单托管公共入口）的 `ord_amt` 共用同一严格金额校验，在幂等命中、余额预留、生成流水/预下单号或写入状态前校验线上原始 JSON 类型为 `String`、长度 `<= 14`（最大 `"99999999999.99"`）、恰好两位小数且为正的整分金额（`>= 0.01`）；非规范输入（如 JSON 数字 `1`、字符串 `"0.5"`、`"1"`、`"0.00"`、`"-1.00"`、`"1.+1"` 或超过 14 字符字符串）均签回本机沙箱格式错误码 `LS000005`（非汇付生产错误码）且无建单/退单、预留、事件或通知，同流水更正为合法金额（如 `"1.00"`、`"0.50"`）后可正常受理、重放、结算一次并在回查与异步通知保留原两位小数（KAC 订阅与其他默认接口同样保持现行严格校验）。仅发送历史来源头 `hfps/1.3.1;sandbox/1.0.1` 不会绕过默认严格模式。仅在显式启用 `--legacy-r4-compat` 回放冻结 `1.3.0-r4` 历史场景时，建单/预下单 `trans_amt` 与托管退款 `htRefund` 沿历史 `parseAmountFen` 规则复现（接受 JSON 数字 `1` 与 `"0.5"`，仍拒绝 `"1.+1"`、`"0.00"`、`"-1.00"`），聚合退款 `ord_amt` 沿历史聚合回放解析复现（保留正数范围与防溢出校验，接受 `"1.+1"`、JSON 数字 `1`、`"0.5"`）；**上述历史回放兼容仅用于复现旧沙箱行为，不代表汇付官方金额格式，严禁推广到正常联调**。在 `synthetic` 多产品档案下，每笔建单、退单、关单及对账任务记录其所属 `product_id`：同产品同载荷重放正常返回，不同产品复用同一业务流水或跨产品查询/退款/关单/对账会签回本机沙箱错误码（`LS000006` 冲突或 `LS000008` 产品不匹配），绝不向另一产品回放他人流水号或产品号；`official-demo` 固定产品档案保持兼容。
    - **托管私有信息映射、手续费标志、插件 `scheme_code`、通知必填字段、延时标志、独立退款分账、终态重放与手续费本机平账口径**：
      - `preorder` 在默认 1.6.0 下按各渠道官方契约分别读取可选 `private_info`（`pre_order_type="1"` 读 `hosting_data.private_info`，`pre_order_type="2"` 读 `app_data.private_info`，`pre_order_type="3"` 读 `miniapp_data.private_info`；容器必须为 `String(JSON Object)`，字段为 `String` 且 UTF-8 字符长度 `<= 255`，非字符串或超长返回 `LS200009` 且不建单，各渠道互不串读），原样保存并在签名 `queryorderinfo`（`P`/`S`）与支付异步通知的顶层 `remark` 字段返回（保留中文、转义字符与空白；预下单同步及重放回执不额外虚构顶层 `remark`；冲突重放返回 `LS000006` 且不覆写已存备注）。若同时传入非空嵌套 `private_info` 与本机顶层 `remark`，严格以对应渠道官方嵌套 `private_info` 为准；仅省略/`null`/空串时才兼容回落使用顶层 `remark`。`htRefund` 退款备注完全独立，仅读取本笔退款请求的 `remark`，不继承原支付 `private_info`/`remark`。**文档长度口径边界说明**：H5/PC、微信小程序、支付宝小程序预下单入参 `private_info` 及普通查单 `remark` 官方均声明 `String(255)`，但三种普通支付异步通知表均将 `remark` 声明为 `String(45)` 同时写明“原样返回”。本机沙箱在 `<= 255` 个 UTF-8 字符范围内统一选择在查单与三种普通通知中**完整原样回传**而不擅自截断（实测 `45` ASCII 同时满足两表；`46` ASCII、`255` ASCII 及 `255` 汉字 / `765` UTF-8 字节在本机均完整回传）。生产网关对超过 `45` 的内容究竟是拒绝、截断还是透传，以及长度按字符还是字节计算，均**未经线上实盘样本证实**，须以脱敏生产样本为准。
      - **普通 H5/PC 单选/多选 `trans_type` 与普通通知渠道对象形态**：默认 1.6.0 下 `pre_order_type="1"` 显式传入单个或多个逗号分隔的官方 `trans_type` 编码（如 PC `A_NATIVE,T_JSAPI`、H5 `T_JSAPI,U_JSAPI`、`QUICK_PAY,U_JSAPI`、单选 `U_JSAPI`）时，沙箱按请求 `hosting_data.request_type`（`P` PC / `M` H5）保留集合中适用场景的合法选项，于预下单创建阶段确定性选定并持久化其中一个合法成员（本机采用首个适用成员，不规定生产择优路由优先级），使 `P`/`S` 查询 `queryorderinfo.pay_type`、确认后查单及管理端直通成功（`/__admin/hosting/success`）、自动/手动支付异步通知 `trans_type` 与报告保持一致且绝不落回集合外渠道；省略 `trans_type` 时沿用既有本机默认，`--legacy-r4-compat` 保留历史行为。按 `hosting-h5.md:461–463` 与 `hostingpay-preorder-h5-pc-response.md`，普通 H5/PC（`pre_order_type="1"`）支付异步通知在签名前将实际存在的合法 `wx_response`、`alipay_response`、`unionpay_response` 转为 JSON `Object` 输出，不改动原单存储（同单 `queryorderinfo` 始终保持 `String(JSON)`，多次通知重放亦保持 `Object` 无漂移，无渠道扩展时不凭空造值）；微信/支付宝小程序通知及 `--legacy-r4-compat` 各自保持其 `String(JSON)` 形态。
      - `preorder` 持久化可选字符串 `fee_flag`（`"1"` 外扣、`"2"` 内扣，省略默认本地内扣 `2`，非法类型/取值返回 `LS200009` 不占号），`queryorderinfo`（`P`/`S`）与托管支付异步通知返回整数 `1`/`2`（区别手续费扣款标志与具体费率，保持既有本机模拟计费）；默认 1.6.0 下在新增订单与占号前同步严格校验各端必填结构（任意缺项、错类型、超长或未知枚举签回 `LS200009` 且零副作用，同流水补齐后首次成功并支持幂等重放，不波及显式 `--legacy-r4-compat`）：
        - **支付宝小程序（`pre_order_type="2"`）**：按 `hostingpay-preorder-alipay-mini.md:94,134,251` 在解析、压紧、重编码及建单占号前校验外层信封解码后的 `app_data` 原始字符串 Unicode 字符数 `<= 2000`（超过 2000 即使压紧后更短也签回 `LS200009` 且零副作用、同号改短后可受理；2000 字符可受理与重放，已受理后改换表示按既有幂等摘要返回 `LS000006`；非字符串 `app_data` 保持返回 `LS000005`），并校验内层 `app_data.app_schema` 为必填非空有效字符串（UTF-8 字符数 `<= 100`、无控制字符；选填 `appid` 为 `String(32)`、`private_info` 为 `String(255)`）。沙箱原样保存并回显商户送入的 `app_schema`（含字面 `+`、`%2B`、`%25` 及已有百分号转义），不猜测上送层数。已签回执的 `jump_url` 始终满足 `<= 256` 字符且首次/跨秒/并发重放返回同单同链接，按三档本机策略输出（均属**本机联调模拟**，生产网关缩短策略与真实客户端拉起待生产样本核对；显式 `--legacy-r4-compat` 维持历史行为）：
          1. **原直达链接**（长度 `<= 256`）：保留原有 `alipays://platformapi/startapp?appId=ALIAPP-LOCAL-SANDBOX&thirdPartSchema=...&page=...&bank_switch=Y` 形态。
          2. **紧凑直达链接**（原直达超限时优先尝试，长度 `<= 256`）：保留真实 26 位 `pre_order_id`、既有 `appId`、完整 `thirdPartSchema` 与相同 `page`（`pages/cashier/cashier?p=<pre_order_id>&s=app`），仅省去可选 `bank_switch=Y` 与页路径冗余转义（常规 100 字符 ASCII 与 67 字符预编码回跳仍可直达）。
          3. **本机控制面短链接**（紧凑直达仍超 256 时，如 94/98/99/100 字符密集预编码回跳）：签回 `<control_url>/__merchant/hosting/alipay/jump?pre_order_id=<pre_order_id>`（绝对本机 `http(s)://` 链接，`<= 256`）。该入口为**本机模拟只读重定向入口**：仅按既有 `pre_order_id` 索引读取已存的 `pre_order_type=2` 支付宝预单构造目标，不接受请求传入目标参数（多余参数返回 `400`），未知或非支付宝预单返回 `404`（不返回 `Location`、绝不解析到别单）；`GET` 仅返回 `302 Found` 与 `Location: alipays://platformapi/startapp?...`，不确认支付、不发送通知、不访问外部渠道。
          - **本机联调消费步骤（不自动唤起外部客户端）**：函数接收 `serve --print-json` 输出的 `ready`（含环回 HTTP `control_url` 与 `csrf_token`）以及 SDK **已验签的预下单回执 `signed_reply`**。按 URI scheme 区分——若 `jump_url` 为 `alipays://` 则直接解析；若为本机控制面 `http://` 短链接（校验同源且仅限环回控制面，`--gateway-tls` 作用于网关、控制面固定为本机 HTTP）则执行一次不自动跟随的 `GET` 读取 `302` 响应头 `Location` 得到完整 `alipays://` 启动串；随后两条路径一致解析 `thirdPartSchema`（还原原 `app_schema`）与 `page`（`pages/cashier/cashier`、`p=<pre_order_id>`、`s=app`），再用解出的 `p` 依次调用 `GET /__merchant/hosting/callback?pre_order_id=<p>`（仍为 `P`）、带 `X-Huifu-Sandbox-CSRF: ready["csrf_token"]` 的 `POST /__merchant/hosting/confirm`（`{"pre_order_id": "<p>"}`；缺头返回 `403` 且保持 `P`），最后调用签名 `queryorderinfo`（核对 `trans_stat=="S"`、`pay_type=="A_JSAPI"`）并核对异步通知验签与 `RECV_ORD_ID_<req_seq_id>` ACK。以下可执行函数同时覆盖直达与 99 字符预编码短链（全程仅访问本机环回，证据不输出凭证）：
            ```python
            import http.client
            import json
            from urllib.parse import parse_qs, urlencode, urlsplit

            def consume_local(ready, signed_reply, app_schema):
                # ready 来自 `serve --print-json`；signed_reply 为已验签的 preorder 回执 data。
                base = urlsplit(ready["control_url"])
                if base.scheme != "http" or base.hostname not in {"127.0.0.1", "localhost", "::1"}:
                    raise ValueError("control_url must be loopback HTTP")

                def local(method, path, body=None, headers=None):
                    conn = http.client.HTTPConnection(base.hostname, base.port, timeout=5)
                    try:
                        conn.request(method, path, body=body, headers=headers or {})
                        r = conn.getresponse()
                        return r.status, r.getheader("Location"), r.read()
                    finally:
                        conn.close()

                uri = urlsplit(signed_reply["jump_url"])
                if uri.scheme == "http":
                    if uri.netloc != base.netloc:
                        raise ValueError("short link must match loopback control origin")
                    status, location, _ = local("GET", uri.path + "?" + uri.query)
                    if status != 302 or not location:
                        raise RuntimeError(f"expected 302 Location from local short link, got {status}")
                    uri = urlsplit(location)
                if uri.scheme != "alipays":
                    raise RuntimeError(f"unexpected launch scheme: {uri.scheme}")
                params = parse_qs(uri.query, strict_parsing=True)
                if params.get("thirdPartSchema") != [app_schema]:
                    raise RuntimeError("thirdPartSchema mismatch")
                page = urlsplit(params["page"][0])
                ps = parse_qs(page.query, strict_parsing=True)
                pid = signed_reply["pre_order_id"]
                if page.path != "pages/cashier/cashier" or ps.get("p") != [pid] or ps.get("s") != ["app"]:
                    raise RuntimeError("cashier page/p/s mismatch")
                form = {"pre_order_id": pid}
                status, _, body = local("GET", "/__merchant/hosting/callback?" + urlencode(form))
                if status != 200 or json.loads(body).get("state") != "P":
                    raise RuntimeError(f"callback must keep state P, got {status}")
                headers = {
                    "Content-Type": "application/json",
                    "X-Huifu-Sandbox-CSRF": ready["csrf_token"],
                }
                status, _, body = local("POST", "/__merchant/hosting/confirm", json.dumps(form).encode(), headers)
                if status != 200 or not json.loads(body).get("ok"):
                    raise RuntimeError(f"confirm failed with status {status}")
                return pid
                # 随后以原签名网关调用 POST /v2/trade/hosting/payment/queryorderinfo（核对 trans_stat=="S"、pay_type=="A_JSAPI"），
                # 并在商户 notify_url 接收器上验签异步通知原文后返回精确 ACK（RECV_ORD_ID_<req_seq_id>）。
            ```
        - **微信小程序（`pre_order_type="3"`）**：按 `hosting-wechat-mini.md:146–148,295` 严格校验 `miniapp_data.need_scheme` 为必填 `String(1)` 且仅允许 `"Y"` 或 `"N"`；传 `"N"`（微信插件支付，可省略 `seq_id`）时首次预下单与幂等重放均返回空 `scheme_code=""` 且不虚构 `seq_id`，传 `"Y"`（可省略 `seq_id`）在分配唯一 `pre_order_id` 后生成逐单绑定的短链 `weixin://dl/business/?t=<pre_order_id>`（长度 `<= 64`，不含商户敏感信息，异商户/异日同流水互不重复，同单并发/跨秒重放稳定，本机模拟令牌算法不推定生产算法；`--legacy-r4-compat` 保留旧常量）。
        - **抖音直连（`pre_order_type="4"`）**：按 `hostingpay-preorder-douyin-direct.md:70–125` 与 `hosting-douyin.md:76–142` 校验 `dy_data` 为 JSON 对象字符串（`<= 2048`）、`sub_appid` 非空 `String(32)`、`busi_scene` 为 `"APP"` 或 `"H5"`、`scene_info` 为 JSON 对象且含合法 IPv4/IPv6 `payer_client_ip`（`<= 45`）；`busi_scene="H5"` 时必传 `h5_info` JSON 对象及 `type`（`"Ios"`/`"Android"`/`"Wap"`），并接受合法可选字段（`coupon_info` JSON 字符串、`h5_info.app_name`/`app_url`/`bundle_id`/`package_name`）。服务端持久化已校验场景：`APP` 的 `jump_url` 为兼容官方客户端解析的本机合成 JSON 对象字符串（含 `package="Sign=DYPay"`、`appid`、`partnerid`、`prepayid`、`noncestr`、`timestamp`、`sign`，长度 `<= 256`，关联本单且同号重放稳定），`H5` 保留本机合成 HTTPS 中间页 URL（不追踪跳转）；`queryorderinfo.pay_type` 与已签支付异步通知 `trans_type`（含重复投递及跨商户隔离）在 `APP`/`H5` 上分别严格输出 `Y_APP`/`Y_H5`。显式 `--legacy-r4-compat` 保留原兼容。
      - `preorder` 持久化顶层 `delay_acct_flag`（`Y`/`N`，省略默认 `N`，非法值返回 `LS200009`）；`queryorderinfo`（`P`/`S`）返回 `is_delay_acct="Y"/"N"` 与 `is_div="Y"/"N"`（按有效分账计算），普通托管支付异步通知（含重放投递）返回字符串 `is_delay_acct="1"/"0"` 与 `is_div="1"/"0"`（与有效分账一致）；微信小程序声明拆单（`pre_order_type="3"` 且 `split_pay_flag="Y"`）时父单 `acct_split_bunch` 不生效（不回显、查询 `is_div="N"`、通知 `is_div="0"`、不作为子单退款合法分账来源，仅核对子单自身有效分账配置），且其拆单支付成功通知返回原交易请求封套实际 `sys_id`（不误用 `huifu_id`），既有合单 `sub_orders_response` 与 `--legacy-r4-compat` 历史契约不变（不新增 `delaytrans/confirm`）。
      - `htRefund` 独立解析并保存本笔退款的 `acct_split_bunch` 与 `remark`（支持与原支付备注互不串用，原支付分账/扩展不会覆盖退款回执）：有分账明细时在首次受理、重放、`P`/`S` 查退与异步通知统一按托管官方 `String(JSON)` 投影本笔明细（如原单 B30/C70、退款仅 B10 时全程仅返回 B10）；普通无分账托管退款在同步与查退省略可选 `acct_split_bunch` 且不编造虚构收方，必填异步字段返回合法空明细 `String(JSON)`（`{"acct_infos":[],"fee_amt":"..."}`，与同步退费一致）。
      - 已进入终态 `S` 的托管 `htRefund` 重放返回与 `queryRefundInfo` 一致的通道状态（`trans_stat="S"`、`bank_code="SUCCESS"`、`bank_message="退款成功"`）与同一 `hf_seq_id`，且不重复累计退费、事件或通知。
      - 托管退款手续费沿本机模拟口径（`A_*` 原手续费 `0.04`、`T_*` 原手续费 `0.03`，非生产费率规则）按与聚合一致的整分比例及累计差额在首次结算时固化，确保单笔全退与多笔部分退（含逆序结算、重放）的支付查询 `fee_amt`、退查 `fee_amt` 与通知 `org_fee_amt`/`fee_amt`/`total_ref_fee_amt` 严格平账且按同一归属范围（父级直退 vs 子单退款）独立累计、跨单隔离。
      - **显式 `--legacy-r4-compat` 历史托管回放**：启用 `--legacy-r4-compat --enforce-close-min-age=false`（来源头 `hfps/1.3.1;sandbox/1.0.1`）时，完整保留 `1.3.0-r4` 历史字段与状态形态：普通托管退款回调保持 `org_fee_amt="0.00"`、`total_ref_fee_amt="0.00"` 且不附加 1.6.0 新增的 `fee_amt`/`acct_split_bunch`/`remark`，`htRefund` 受理与 `S` 重放保持历史 `bank_code="00000100"` / `bank_message="交易正在处理中"` 与 `fee_amt="0.03"`，`htRefund.ord_amt` 保持自身历史 `parseAmountFen` 兼容（接受 JSON 数字 `1` 与 `"0.5"`，不走聚合特殊回放解析器），`queryRefundInfo` 保持历史 3 行模拟 `acct_split_bunch`。
- **托管拆单子交易合成规则与子单退款**：`POST /v2/trade/hosting/payment/preorder` 传入 `pre_order_type=3` 与 `split_pay_flag=Y` 会从单一子交易列表生成并索引拆单明细；普通未声明 `split_pay_flag=Y` 的托管单在只读调用 `/v2/trade/hosting/payment/splitpay/query` 演示子清单时，**不会**改变原单作为普通托管单的合法退款方式。`trans_list[]` 内只保留官方字段（`pay_type`、`org_hf_seq_id`、`party_order_id`、`trans_amt`、`ref_amt`、`trans_stat`、`alipay_response`/`wx_response` 等），其中“按父单金额 2:1（`0.01` 为单子单）合成 `A_NATIVE` + `T_MINIAPP` 子交易及 `-ALI`/`-WX` 标识”属于本机模拟规则，而非官方路由定论。默认 `1.6.0` 下，对声明 `split_pay_flag=Y` 的拆单发起 `htRefund` 必须按官方字段表严格二选一，**仅允许**在下述两种目标子交易 `trans_list[i]` 定位字段中传入恰好一个非空值（同时携带 `huifu_id`、`org_req_date` 等必填字段），拒绝均发生在退单创建、退款全局号生成与余额预留前且零副作用（不占退款流水号、不写业务事件或通知，同一退款流水更正至单一有效子标识后可正常受理、结算一次并获一次 ACK）；以下错误码均为本机沙箱错误码（非汇付生产网关错误码）：
  - 读取 `trans_list[i].party_order_id` → 赋给 `htRefund` 请求字段 `org_party_order_id`（不同时传非空 `org_hf_seq_id` / `org_req_seq_id`）
  - 或读取 `trans_list[i].org_hf_seq_id` → 赋给同名 `htRefund` 请求字段 `org_hf_seq_id`（不同时传非空 `org_party_order_id` / `org_req_seq_id`）
  - **沙箱业务定位拒绝（`LS200009`）**：已识别该拆单与商户/产品归属后，若单独传入父单 `org_req_seq_id` / `org_hf_seq_id` / `org_party_order_id`、将子定位与父单 `org_req_seq_id` 同传，或对同一子单同时传入非空的 `org_hf_seq_id` 与 `org_party_order_id`（违背二选一），均签回 `LS200009`。
  - **沙箱定位缺失/错配/冲突拒绝（`LS000004`）与跨产品拒绝（`LS000008`）**：缺失全部原单定位键、未知定位键、错日期（`org_req_date`）、错商户（`huifu_id`）、不同子单定位混搭（如子 A `org_hf_seq_id` + 子 B `org_party_order_id`）以及父子 `org_hf_seq_id`/`org_party_order_id` 冲突混搭（子 `org_hf_seq_id` + 父 `org_party_order_id` 或父 `org_hf_seq_id` + 子 `org_party_order_id`）在原单定位阶段即签回 `LS000004`；跨产品调用（`product_id` 不匹配）签回 `LS000008`。
  - 沙箱会校验子交易所属父单、商户、原日期、产品及原支付成功状态；子交易与父单共用父单实付可退额度且受各自子交易金额上限约束，支持部分退款、同子多笔手续费平账、在途预留、双子并发防超退、`queryRefundInfo` 回查、退款通知及 `final-state.json` / `events.ndjson` 溯源。仅在显式 `--legacy-r4-compat` 历史兼容模式下，才按旧沙箱模拟保留对拆单一致双子定位及父请求号的兼容入口（非官方契约行为）。
- **托管查询 `ref_amt`（可退金额）本机口径与资料边界**：
  - 单位与计算：响应字段 `ref_amt`（`queryorderinfo` 顶层与 `splitpay/query` 的 `trans_list[].ref_amt`）均为单位元、保留两位小数的十进制字符串（如 `"0.15"`、`"0.00"`），沙箱内部统一以**分**为单位在同一锁保护快照下计算，与 `htRefund` 受理可用额保持一致。
  - 本机语义：官方 `hostingpay-query-payment-status-query.md` 与 `hostingpay-query-splitpay.md` 将 `ref_amt` 定义为“可退金额”，但未明示在途（`P`）退款预留时的扣减规则。本机沙箱统一采用**“在这一次查询时对该单最多可以新申请多少退款”**口径：
    - 未成功（`P`）或已关单/失败（`F`）的交易固定返回 `"0.00"`。
    - 成功（`S`）父单返回 `max(0, trans_amt - settled_refunded - pending_P_refunds)`；拆单成功（`S`）子交易返回 `min(parent_available, max(0, child_trans_amt - child_settled_refunded - child_pending_P_refunds))`，不低于 `"0.00"`；后续 `P → S` 结算不会重复扣减，幂等重放或被拒请求不改变余额。
    - **非可加性与状态区分**：同一拆单下不同子单的 `trans_list[].ref_amt` 各自独立受“父单共享剩余可用额”和“子单自身剩余可用额”双重封顶，因此各子单展示的 `ref_amt` 之和可能大于父单可退余额（不可直接相加）；`order_stat`（`1` 成功、`6` 部分退款、`3` 已退款）仅反映**已结算**累计退款状态，不因在途 `P` 预留提前跳变。该在途扣减展示规则为本机联调模拟口径，生产真实表现以汇付实测资料为准。
- **个人订阅扣款截止日、前端订单标识隔离、渠道成功报文与入站条件/容器矩阵口径（默认 1.6.0）**：
  - **个人账单扣款截止日（`bill_end_date`）**：首期与追加账单均使用账单已存 `bill_end_date` 与沙箱业务时钟判定新流水普通成功（`pay_status="S"` 且非首次绑卡 `D08`）的上界，**包含截止当日**（建议测试固定时区如 `TZ=UTC`，生产模板时区以脱敏实盘资料为准）。超过 `bill_end_date` 次日起的新流水全额或部分普通成功扣款返回控制面 `400`，不占扣款流水号、不改余额/核销时间、不增扣款事件或成功通知；跨日重放既有旧成功扣款仍按原载荷投递且不重复记账；同日另一有效账单可扣；显式 `F` 与 `D08` 保持既有路径。
  - **聚合前端调起参数与二维码隔离**：默认模式下聚合建单及同载荷重放均沿已存唯一订单标识 `hf_seq_id` 生成稳定且异单独立的前端消费值（`A_JSAPI` 的 `pay_info.tradeNO`、`T_JSAPI`/`T_MINIAPP`/`T_APP` 的 `pay_info.package` 中 `prepay_id`、`A_NATIVE`/`U_NATIVE` 的 `qr_code` 及既有 `U_JSAPI` 的 `pay_info` URL），保证跨商户同日同流水、同商户跨日同流水即使等额同应用同用户亦互不重复，且同单并发/跨秒重放稳定。`T_APP` 沿用当前本机 JSON 表示，真实微信原生 OpenSDK 调起键待生产样本确认；显式 `--legacy-r4-compat` 保留按 `req_seq_id` 拼接的历史表示。
  - **托管与聚合渠道成功报文及买家归属**：
    - 托管 `pre_order_type="3"`（微信）、`"4"`（抖音 APP/H5）与 `"1"` 单选微信/抖音在签名 `queryorderinfo`、自动异步通知及 `/__admin/deliver` 重投中均由本单快照输出有效 `openid`（`<= 128`）与 `bank_type`（`<= 16`，默认 `OTHERS`），微信原样回传 `wx_data.attach` 与有依据的 `sub_appid`/`sub_openid`，抖音关联本单 `dy_data.sub_appid`。查单中 `wx_response`/`dy_response` 均为 `String(JSON Object)`；通知中仅 `type1` 微信（及支付宝/银联）为 `Object`，`type1` 抖音与 `type3`/`type4` 均为 `String(JSON Object)`。
    - 聚合微信四类（`T_JSAPI`/`T_MINIAPP`/`T_APP`/`T_MICROPAY`）原样回传 `method_expand.attach` 至成功查单 `method_expand`（`String(JSON Object)`）与成功通知/重投 `wx_response`（含非空 `openid`、`bank_type`，绝不输出 `auth_code`）。默认聚合微信通知 `wx_response` 依当前 skill 与官方表定义列采用 JSON **`Object`**（官方说明栏另写“jsonObject字符串”的文档分歧待生产脱敏样本核实）；显式 `--legacy-r4-compat` 保留历史兼容形态。
    - 聚合支付宝 `A_JSAPI` 成功及重查 `method_expand` 回传本单已知 `buyer_id`（不被固定模板覆盖）；仅传 `buyer_logon_id` 建单时省略 `buyer_id` 并返回由本单输入脱敏派生的 `buyer_logon_id`。`A_MICROPAY`/`U_JSAPI` 与 `--legacy-r4-compat` 既有字段保持不变。
  - **聚合买家、托管路由与托管入站原始容器长度矩阵**：
    - 聚合 `A_JSAPI` 建单要求 `method_expand` 为合法 `String(JSON Object)` 且 `buyer_id`（`String(28)`）与 `buyer_logon_id`（`String(100)`）至少一项为非空白有效字符串（两项均合法可同传，生产优先级不设本地断言；可选字段 `null` 按缺省处理；显式错类型或超长返回 `LS200007`）；`A_NATIVE` 不要求买家，`A_MICROPAY` 仍校验 `auth_code`。
    - 托管 `pre_order_type` `1`/`2`/`3` 指定非空 `channel_no`（`String(32)`）时必须同时传入非空白 `pay_scene`（`String(2)`，不限定仅 `"02"`）；显式空/空白 `channel_no`、错类型或超长均返回 `LS200009`；未传或 `null` `channel_no` 时允许省略/`null`/空白或单独传合法 `pay_scene`；`pre_order_type="4"` 不适用本条。
    - 托管预下单入站 JSON 字符串容器在解码支付信封后、解析/压紧前按产品矩阵计 Unicode 码点数，超限即返回 `LS200009`（`type1`: `hosting_data`/`biz_info`/`acct_split_bunch` `<= 2000`，`wx_data`/`alipay_data`/`dy_data`/`unionpay_data`/`terminal_device_data` `<= 2048`，`largeamt_data` `<= 2500`；`type2`: `app_data`/`hosting_data`/`biz_info`/`acct_split_bunch` `<= 2000`，`alipay_data`/`terminal_device_data` `<= 2048`；`type3`: `miniapp_data`/`hosting_data`/`biz_info`/`acct_split_bunch`/`split_pay_data` `<= 2000`，`wx_data`/`terminal_device_data` `<= 2048`；`type4`: `dy_data` `<= 2048`）。上述拒绝均不占流水、不建单、不发通知，同流水更正后一次受理；显式 `--legacy-r4-compat` 保持既有兼容。
  - **v25 聚合通知外层/渠道对象、反扫设备、部分贴息、非成功查单资金、长账号脱敏与 KAC 停单业务时钟（默认 1.6.0）**：
    - **聚合付款异步外层四键与全渠道 Object 投影**：默认 1.6.0 下，聚合支付自动通知、单次投递内重试与管理端人工投递（`/__admin/deliver`，含 `outcome="failure"` 对照）在 `application/x-www-form-urlencoded;charset=UTF-8` 表单中统一输出网关外层四键：`resp_code="00000000"`（8 位字符串）、非空 `resp_desc`（`<= 512` 字符）、`sign`（对表单解码后 `resp_data` 原文 UTF-8 字节的 RSA-SHA256 Base64 签名）与 `resp_data`；其他通知（托管付款、退款、关单、KAC 后台推送、Webhook 及 `--legacy-r4-compat`）保持各自原有信封。聚合付款异步通知在签名前将已存在的 `alipay_response`、`unionpay_response` 与 `wx_response` 均投影为 JSON `Object`（不原地改写存储快照，同步/查单 `method_expand` 维持 `String(JSON Object)`，银联反扫 `unionpay_response.party_order_id` 与微信 `attach` 逐单关联且不泄漏 `auth_code`）。
    - **反扫设备信息准入（`T_MICROPAY`/`A_MICROPAY`/`U_MICROPAY`）**：默认 1.6.0 下建单在占号前校验顶层 `terminal_device_data` 为合法 JSON 对象字符串且内含合法 IPv4 字符串 `device_ip`（拒绝省略、`null`、空白、裸对象、非法 JSON/数组、非字符串/空白/非法 IPv4/IPv6 或仅传 `mer_device_type`/`mer_device_ip`/`location`，返回 `LS200008` 且零副作用、同号补正可受理）；正扫仍可选且保留原位置投影与 MAC/IMEI 隐私断言；`--legacy-r4-compat` 维持历史兼容。
    - **花呗分期部分贴息（`fq_mer_discount_flag="P"`）载体校验**：默认 1.6.0 下按生效产品各自字段路径在占号前校验非空活动参数（不校验私有活动键，不模拟真实活动资格，`Y` 或省略为正控，拒绝零副作用且同号可更正）：
      1. 托管 `pre_order_type="1"` / `"2"`：`alipay_data.fq_mer_discount_flag="P"` 时必传 `alipay_data.ali_business_params`（非空 `String(JSON Object)`，`<= 512` Unicode 字符，错层/空对象/裸对象/513 拒签 `LS200009`）。
      2. 聚合 `A_JSAPI` / `A_NATIVE` / `A_MICROPAY`：顶层 `fq_mer_discount_flag="P"` 时必传 `method_expand.ali_business_params`（非空 `String(JSON Object)`，`<= 512` Unicode 字符，错层/空对象/裸对象/513 拒签 `LS200007`）。
      3. 托管 `pre_order_type="3"` 且 `split_pay_flag="Y"`（真拆单）：`split_pay_data.fq_mer_discount_flag="P"` 时校验 `split_pay_data.ali_business_params`。**文档矛盾与本机模拟声明**：官方原件 `hosting-wechat-mini.md:113` 对拆单 `ali_business_params` 同时标注 `String(1)` 与 `JSONObject`（字段目录 2305–2306 注记“需要官方确认”）；为满足本机联调，真拆单且 `P` 时支持表达非空对象的 JSON 对象字符串，亦兼容已解析的非空 JSON 对象（缺失、空对象及非对象返回 `LS200009`），外层沿用 `split_pay_data` 2000 字符上限，不套用支付宝 512 限制、不强制矛盾的 1 字符，亦不模拟生产活动资格（具体编码与长度待脱敏生产样本确认）。`split_pay_flag="N"` 时拆单参数不生效；`pre_order_type="4"` 无此规则。
    - **聚合查单状态与渠道实付事实对齐**：默认 1.6.0 下未支付（`P`）与未付已关单（`F`）查单保留顶层标价 `trans_amt`，但微信不再回传正数 `cash_fee`（回 `"0.00"`）或 `"交易成功"` 描述（`P` 为 `"交易处理中"`、`F` 为 `"交易已关闭"`），支付宝省略成功明细 `fund_bill_list` 且 `buyer_pay_amount="0.00"`；已成功（`S`）样本保留原渠道实付与成功描述，且已付订单关单失败不覆写终态。
    - **支付宝长 `buyer_logon_id` 遮罩长度上限**：默认 1.6.0 下对合法 97/98/100 Unicode 码点长账号，回查 `method_expand.buyer_logon_id` 保持非空、属于本单、真正隐去部分原始字符（去星不可还原）且 `<= 100` Unicode 码点（保留短邮箱/手机号既有回归，仅账号时仍不虚构 `buyer_id`/`buyer_user_id`；`--legacy-r4-compat` 保留旧模板）。
    - **KAC 停合同与停账单业务时钟一致**：`multiperiod/stop` 与 `bill/stop` 统一采用沙箱业务时钟记录各子账单首次进入 `STOP` 的 14 位 `yyyyMMddHHmmss` 时间；已停子单保留首次停止时刻与原核销余额，跨日原号重放及新流水复读均不漂移。
  - **v26 托管选路/渠道实付事实、CLI 重放持久身份与五类 KAC 样例、支付宝全长度脱敏、聚合幂等现金与后台退款业务时钟（默认 1.6.0 / 订阅 1.0.0）**：
    - **托管 `type1` 渠道准入与幂等**：仅原始请求省略 `trans_type` 键时沿用默认渠道；显式空串/空白/仅分隔符/`null`/非字符串以及与 `request_type` 无交集的集合在占号和分配 `pre_order_id` 前签回 `LS200009`（缺 `request_type` 时维持 `LS000002`），零副作用且同号补正可受理；已建单同号改传不同列表（即便过滤首选相同）或坏值均保留既有幂等冲突，不改写原单。
    - **托管渠道实付事实与非成功状态描述**：托管 `wx_response` 仅在实际选中微信（`type3` 或 `type1` 选 `T_*`）时生成微信实付对象，且按当前原单状态决定 `cash_fee`（`S` 态为实付，`P`/`F` 态为 `"0.00"`）；`type1` 选银联（如 `U_JSAPI,T_JSAPI`）时不产生微信实付或第二渠道交易事实（仅保留中性渠道标记）。`queryorderinfo` 的 `bank_code`/`bank_desc` 区分 `P`（`PROCESSING`/`交易处理中`）、`F`（`CLOSED`/`交易已关单`）与 `S`（成功）。
    - **CLI 重放持久签名身份与五类 KAC 对齐**：`replay` 支持与 `serve`/`credentials` 一致的 `--data-dir` 与 `--credential-profile`（默认读取/初始化持久凭证而不猜选目录中其他档案，且省略 `--report-dir` 时不落隐式 `runs/<秒>` 报告；仅显式传 `--ephemeral` 时使用临时内存密钥）。聚合重放带有效 `trans_type="A_NATIVE"` 与四键外层；五类 KAC 重放样例补齐 T93/T100/T109/T116/T183 必填字段、合法日期与状态（`BillRelease` 使用 `WAIT_CHARGE`、`InPreRefund` 提供 `finish_time` 与对象数组 `bill_infos`、`IcsAutoRefund` 补齐 `req_seq_id`/`req_date`/`ticket_id`/`remark`）。
    - **支付宝买家账号脱敏与聚合幂等回执当前现金**：`maskAlipayBuyerLogonID` 仅对结构化极短邮箱（单码点本地部 + 单码点域标签 + 两码点后缀，如 `a@b.cn`/`x@y.de`）保留旧式样，其余单码点本地部邮箱（含 32/64/65/97/98/100 码点与 Unicode）均真正隐藏原字符且 `<= 100` 码点。聚合 `T_JSAPI`/`T_MINIAPP`/`T_APP` 幂等重放按当前原单状态动态投影 `wx_response` 现金（`P`/`F` 为 `"0.00"`、`S` 为实付金额），不改写存储的首次创建快照，保持 `hf_seq_id` 与 `pay_info` 稳定。
    - **KAC 后台退款 UTC 业务时钟**：后台 `InPreRefund` 与 `IcsAutoRefund` 首次触发时在锁内统一按沙箱 UTC 业务时钟固化 `req_date`、`finish_time` / 合成 `ticket_create_time`，退款查询回显本次 `req_date` 并以 `org_req_date` 准确对齐原退款业务日，跨日重复投递保留首次记录。
  - **v27 托管拆单微信实付、订阅只读重投、type1 场景枚举、延时待确认一致与 KAC 首字节前缀（默认 1.6.0 / 订阅 1.0.0）**：
    - **托管声明拆单微信实付（`R27-01`）**：对声明 `split_pay_flag="Y"` 的托管单，锁内独立拷贝含 `SplitChildren` 的支付快照，锁外签名投影与投递；`S` 态微信 `wx_response.cash_fee` 精确等于已成功微信子交易（`T_*`）之和（1.00 混合拆单为 `0.34`，0.01 单微信子单为 `0.01`），`P`/`F` 态为 `0.00`；子退款仅降低可退额 `ref_amt` 而不改写历史实付；普通未声明拆单即便调用兼容 `splitpay/query` 仍按普通单输出。
    - **托管 `type1` `hosting_data.request_type` 精确校验（`R27-03`）**：默认 1.6.0 下按解码后内层 `hosting_data` 原始键存在性、JSON 类型与精确 `String(1)` 枚举（仅 `"M"` 或 `"P"`）校验：指定 `trans_type` 时必传 `"M"`/`"P"`；省略 `trans_type` 时允许省略 `request_type`（页面默认 `P`，支付渠道沿用既有资料选路），但无论是否指定 `trans_type`，显式非法场景（`"X"`、数字、布尔、`null`、空串、数组、对象，以及本次默认模式收紧的小写 `"m"`/`"p"` 和带空白填充串）均在新单占号前签回 `LS200009` 且零副作用；显式 `--legacy-r4-compat` 保留历史行为。
    - **延时聚合 `unconfirm_amt` 跨出口一致（`R27-04`）**：`delay_acct_flag="Y"` 时，未付 `P` 与未付关闭 `F` 在创建、原号重放及 `scanpay/query` 的当前待确认额均为 `"0.00"`；已付 `S` 无券为 `"1.00"`（退款 `P` 预留期间仍为已结算差额，退款结算后随部分/全退同步下降）；即时 `N` 与 `U_MICROPAY` 既有样例特例保持不变。
    - **订阅历史重投只读（`R27-02`）与 KAC 首字节 ACK（`R27-05`）**：详见上文订阅控制面口径；KAC 推送与 CLI `replay --kind subscription-notify` 均以 HTTP 200 且原始正文第 0 字节匹配 `RECV_ORD_ID` 确认，并在不持久化任意外部响应全文的前提下输出脱敏诊断与摘要。
  - **v28 托管退款原路渠道、退款生命周期金额/时间、合单子单待确认额与订阅退款两位金额规范（默认 1.6.0 / 订阅 1.0.0）**：
    - **托管退款按原路渠道与条件扩展（`R28-01`）**：默认 1.6.0 下，普通托管及合单退款依原付款实际 `pay_type`（`hostingQueryPayType`）、声明拆单退款依目标子交易 `pay_type` 确定退款渠道与扩展，不再按请求展示资料优先级误判。交换 `U_JSAPI,T_JSAPI` 次序（同带 `wx_data`）时两单在受理、重放、退查、自动/手工通知与 `refund.standard` Webhook 全程分别沿 `U`/`T` 输出，银联退款与 `ONLINE_PAY_B2C`（带 `wx_data`）不泄漏未选中的微信零钱或非零微信现金；网银、快捷、大额、抖音等无目录依据的一字退款码省略 `pay_channel`；保留单选 `U`、省略默认 `A`、仅微信资料 `T` 受理/退查与声明拆单 `A`/`T` 子单既有正例。
    - **退款申请、预留、已退、通道宣告与完成时间（`R28-02`）**：默认 1.6.0 下，聚合退款查询与托管退款查询/异步/Webhook 在未结算 `P` 或人工 `outcome="failure"` 副本中省略 `actual_ref_amt` 与 `trans_finish_time`（合单子行省略 `sub_actual_ref_amt`，首笔 `P` 省略零值 `sub_total_ref_amt`，续退 `P` 仅输出该原子已结算历史如 `"0.10"`），且银联/支付宝通道扩展不在 `P` 或人工 `F` 提前宣告 `SUCCESS` 或到账明细（保留微信 `P` 申请构成、估算退费与 `trans_time`）。真实结算进入 `S` 时按沙箱业务时钟固化 14 位 `trans_finish_time`，跨日复查与补投保持稳定且无二次结算；人工 `failure` 副本带标记且不改动或回冲真实账本；聚合超额同步拒绝（`23000003/F`）零占款、同号更正可受理。显式 `--legacy-r4-compat` 保留历史回放形态。
    - **托管合单子单当前待确认额（`R28-03`）**：`merge_pay_flag="Y"` 时，未付 `P` 与未付关单 `F` 的子单 `unconfirm_amt` 均为 `"0.00"`；已付 `S` 后即时子（`N`）为 `"0.00"`，延时子（`Y`）在锁内快照按整分 `sub_trans_amt - sub_settled_refunded` 计算（例如 `0.30` 延时子经 `0.10` 预留→结算→`0.20` 预留→结算五时点依次展示 `0.30→0.30→0.20→0.20→0.00`，父单可退 `ref_amt` 同步扣减预留并拦截超额追加申请，原额、兄弟子及付款历史通知不漂移；该预留展示口径为本机无券未延时确认约定，线上时点另待校准）。
    - **订阅后台退款两位金额规范与快照冻结（`R28-04`）**：`/__admin/subscription/deliver` 保留接受一位小数输入（如 `"0.3"`），在首次建立 `InPreRefund`（`S`）或 `IcsAutoRefund`（`S`/`F`）退款记录与签名载荷快照时按整分统一规范为两位小数字符串（`"0.30"`），签名退查同步返回两位 `refund_amt`；同号等值改写重试或显式 `duplicate=true` 跨日重投均严格复用首次载荷字节与签名而不重复记账，冲突金额/跨事件号/`F→S` 保持拒绝；既有历史已签发快照按原样重投。
  - **v29 普通托管演示子号原支付归属与合单退查可选原子手续费（默认 1.6.0）**：
    - **普通托管演示子号按实际父付款原路核账（`R29-01`）**：默认 1.6.0 下，未声明 `split_pay_flag="Y"` 的普通托管单在只读调用 `splitpay/query` 后，仍保留既有演示子号（`org_hf_seq_id`、`org_party_order_id` 及既有混合定位）的兼容受理与演示行限额追踪；但退款渠道（`pay_channel`）、业务变体、通道扩展、原付款标识（`org_hf_seq_id`/`party_order_id`/`org_out_order_id`）、原交易金额（`org_ord_amt`）与原/退手续费（含零费整行退款不回退演示子费）一律归属实际父付款，不再被演示行 `T_MINIAPP`/`A_NATIVE` 覆写（如普通 `U_JSAPI` 1.00 用演示 `T` 子号退款全程走 `U`、无 `wx_response`、原额 `1.00`/原费 `0.00`；`ONLINE_PAY_B2C` 省略 `pay_channel`）。真正声明 `split_pay_flag="Y"` 的拆单继续按目标子交易渠道、子额、子费与子号单定位规则处理；保留 `v17` 混退及既有持久记录与 `--legacy-r4-compat` 兼容。
    - 普通托管单混用父单号或演示子号退款时，每种定位的部分退款保留各自累计额。最后一笔本金结算时退清这笔原付款的剩余手续费。例如实付 1.00、原手续费 0.04，先用演示子号退 0.34、再用父号退 0.66，两笔退费合计 0.04。显式 r4 模式下，引用演示子交易的历史回调继续报告该子交易的原金额。
    - **合单退查与退款通知可选原子单原手续费（`R29-02`）**：默认 1.6.0 下，共享子行序列化（`queryRefundInfo` `P`/`S` 态及自动/手工退款通知 `sub_orders_response`）在原子单无可溯源正原手续费（`>= 0.01`）时省略可选 `sub_org_fee_amt` 键，不签发 `"0.00"`、不编造 `"0.01"`、不借用父单或兄弟子单费用或本次退款手续费；仅当原子单存在有依据的正原手续费时按原子单输出两位小数。显式 `--legacy-r4-compat` 保留历史 `"0.00"` 形态；顶层 `fee_amt` 保留正额且不在此改动其他金额字段。

## 重放通知

`replay` 默认复用与 `serve`、`credentials export` 相同的 `--data-dir` 与 `--credential-profile` 持久签名身份（未传 `--report-dir` 时不写隐式报告目录；仅显式加 `--ephemeral` 时改用单次内存临时密钥）。从空目录复现时，先按包内启动器（`--data-dir ./sandbox-data --credential-profile official-demo`）启动 `serve` 或先执行 `credentials export --data-dir ./sandbox-data --credential-profile official-demo --allow-private-export --format json` 取出平台公钥 `merchant_public_key` 配置到接收端，再为每次重放指定独立的 `--report-dir`（勿覆盖服务运行报告目录）。若 `serve` 未指定 `--data-dir` 与 `--credential-profile`（默认 `$XDG_STATE_HOME/huifu-payment-sandbox` 与 `synthetic` 档案），在重放命令中同样省略这两个参数即可共用同一套持久身份。

向本地 notify 接收器重放（聚合付款，需与 `serve` 使用同一 `--data-dir` 和 `--credential-profile`，接收端验签后返回精确 `RECV_ORD_ID_<req_seq_id>`）：

```bash
./hf-payment-local-sandbox replay \
  --kind notify \
  --data-dir ./sandbox-data \
  --credential-profile official-demo \
  --target http://127.0.0.1:9000/notify \
  --report-dir ./replay-report
```

向本地 KAC 订阅推送接收器重放（`--msg-type` 可选 `BindCard`、`BillRelease`、`AutomaticDeduction`、`InPreRefund`、`IcsAutoRefund`，接收端验签后返回 HTTP 200 且以 `RECV_ORD_ID` 开头的纯文本）：

```bash
./hf-payment-local-sandbox replay \
  --kind subscription-notify \
  --msg-type BindCard \
  --data-dir ./sandbox-data \
  --credential-profile official-demo \
  --target http://127.0.0.1:9000/kac/notify \
  --report-dir ./sub-replay-report
```

向本地 Webhook 接收器重放（独立于 RSA 凭证，使用显式 32 字符 ASCII 本地合成密钥，接收端对原始 JSON 请求体校验大写 `MD5(raw_body + key)` 后返回 2xx）：

```bash
./hf-payment-local-sandbox replay \
  --kind webhook \
  --target http://127.0.0.1:9000/webhook \
  --webhook-endpoint-key local-sandbox-webhook-key-000032 \
  --report-dir ./webhook-replay-report
```

外部地址默认会被拒绝；如确需使用，请先确认安全边界，再按命令提示配置允许列表。

## 清理数据

先 dry-run：

```bash
./hf-payment-local-sandbox purge \
  --data-dir ./sandbox-data \
  --older-than 168h \
  --dry-run \
  --print-json
```

确认后删除：

```bash
./hf-payment-local-sandbox purge \
  --data-dir ./sandbox-data \
  --older-than 168h \
  --print-json
```

## 常见问题

端口被占用：

```bash
./hf-payment-local-sandbox serve --control-port 8865 --gateway-port 8866 --print-json
```

非 loopback 网关地址被拒绝：

默认只允许本机访问。除非明确需要局域网调试，并已确认风险，否则不要使用 `--unsafe-expose-gateway`。

报告校验失败：

先确认服务是正常退出，或手动调用控制面报告接口生成报告；然后执行：

```bash
./hf-payment-local-sandbox validate report --path ./sandbox-report
```

样例覆盖显示 partial：

这是当前预览版的正常状态。已有 19 个脱敏样例进入 sample-backed 统计，但仍保留生产等价样例补齐项。

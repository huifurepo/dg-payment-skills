# 汇付支付沙箱服务

## 产品定位与特色

汇付支付沙箱服务（`hf-payment-local-sandbox`）是面向开发者的本地支付协议模拟与闭环演练工具。它使用冻结的支付协议契约、合成凭证和脱敏样例，帮助开发者在正式联调前发现接入实现问题。

服务默认仅在本机运行，提供本地控制台与模拟网关。开发者可在不创建真实交易的前提下，演练支付请求、签名验签、通知、查单补偿、退款、关单、对账和异常处理。

它的核心特色如下：

| 特色 | 说明 |
| --- | --- |
| 本地优先 | 控制台和网关默认监听本机，不依赖真实支付通道即可开始演练。 |
| 双钥模型 | 商户请求签名与沙箱响应/通知签名使用独立本地 RSA 密钥，便于完整演练加验签方向。 |
| 故障注入 | 可模拟处理中、失败、超时、错误回包、重复通知和验签异常等路径。 |
| 可验证报告 | 输出场景、接口、fixture、安全发现和敏感信息扫描结果，并可校验报告完整性。 |
| 安全限制 | 默认限制外部回调和网关暴露，管理令牌、私钥和回调敏感信息不写入公开状态与报告。 |

> 本地沙箱通过，不代表官方联调通过，也不代表具备生产上线条件。

## 预览版及下载

当前公开预览版为 `hf-payment-local-sandbox 1.0.0`。源码中的 `1.0.1` 仅为提测候选版本，尚未作为公开下载包发布，请不要将其视为已公开版本。

| 项目 | 当前口径 |
| --- | --- |
| 公开版本 | `hf-payment-local-sandbox 1.0.0` |
| 发布类型 | Preview 预览版 |
| 协议合同包 | `huifu-pay-integration-1.3.0-r4` |
| 候选版本 | 源码中的 `1.0.1` 仅用于提测，尚未公开发布 |

[下载汇付支付本地沙箱服务预览包](https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/huifuskills/hf-payment-local-sandbox-latest-preview.zip)

预览包包含各平台程序包、启动器、使用说明、SHA-256 清单、SBOM、provenance 和发布清单。请下载后校验包内校验文件，并选择与当前系统匹配的程序包。

预览包支持 Windows x86_64、macOS Intel、macOS Apple Silicon 和 Linux x86_64。首次运行前请遵循所在组织的软件分发与终端安全规定；预览版尚未完成正式代码签名和 macOS 公证。

## 适用场景

| 场景 | 可获得的帮助 |
| --- | --- |
| 聚合支付接入 | 在本机演练下单、查单、退款、关单和对账调用。 |
| 托管支付接入 | 演练预下单、模拟支付成功、查单、退款、关单和通知闭环。 |
| 存量系统改造 | 验证支付出口层切换、签名、响应解析、幂等与状态机兼容性。 |
| 回调处理开发 | 演练 `notify_url`、Webhook、重复投递、重放和验签失败。 |
| 测试与排障 | 运行内置场景、故障注入和静态建议扫描，生成可分享的脱敏报告。 |

本服务只用于支付交易的本地协议演练。企业或个人商户进件、图片上传、商户业务开通、费率查询和审核状态处理，请使用汇付商户进件集成能力。

## 覆盖能力

| 类别 | 当前本地模拟能力 |
| --- | --- |
| 聚合支付 | 创建、查询、退款、退款查询、关单、关单查询。 |
| 托管支付 | H5/PC 预下单、查单、退款、退款查询、关单、拆单支付订单查询。 |
| 对账 | 对账文件查询与本地下载边界演练。 |
| 协议校验 | 请求 envelope、签名验签、字段约束、幂等和状态流转。 |
| 通知演练 | `notify_url`、Webhook、手动投递、重复投递与重放。 |
| 场景与安全 | 故障注入、SSRF 防护、报告脱敏、敏感信息扫描和安全发现。 |

沙箱支持对部分渠道差异字段进行本地演练，但不模拟微信、支付宝、银联、抖音等真实通道的实际受理、授权或资金结果。

## 安装启动

解压平台程序包后，建议先检查版本、运行环境和协议契约：

```bash
./hf-payment-local-sandbox version --json
./hf-payment-local-sandbox doctor --json
./hf-payment-local-sandbox validate contract
```

普通用户可使用包内启动器快速启动：

- Windows：双击 `start-local-sandbox.cmd`。
- macOS：双击 `start-local-sandbox.command`。
- Linux 或 macOS 终端：执行 `./start-local-sandbox.sh`。

也可通过命令行启动服务：

```bash
./hf-payment-local-sandbox serve \
  --control-port 8765 \
  --gateway-port 8766 \
  --credential-profile official-demo \
  --data-dir ./sandbox-data \
  --report-dir ./sandbox-report \
  --print-json
```

启动成功后，控制台默认地址为 `http://127.0.0.1:8765/`，模拟网关默认地址为 `http://127.0.0.1:8766`。`--print-json` 会输出本轮运行的地址、模式、Profile 和本机管理令牌。

测试期间请保留启动窗口。结束服务时按 `Ctrl+C`，服务会保存本轮运行数据和报告。若端口被占用，可为控制台和网关指定未使用的本地端口。

## 项目切换本地网关

在控制台“项目接入配置”中导出 `sandbox-credentials.json`，将其中的本地测试配置仅写入开发环境。导出文件包含私钥材料，必须存放在本机受控目录，禁止提交到代码仓库。

项目切换时，使用 `gateway_url` 作为 SDK 网关地址、Base URL、endpoint 或支付出口层地址；使用导出的 `sys_id`、`product_id` 和 `merchant_private_key` 发起本地签名请求。

项目使用导出的 `merchant_public_key` 验证沙箱响应和接口通知签名。Webhook 使用独立的 `webhook_endpoint_key`，按 `MD5(raw_body + webhook_endpoint_key)` 校验 URL query 中的签名。

如果 SDK 支持修改网关地址，应直接配置为 `gateway_url`，复用原有请求组装、签名和响应解析链路。前端不建议直接跨 Origin 调用本地网关，推荐由服务端、支付出口层或本地开发代理访问。

若 SDK 未提供网关配置，请在项目自身的支付出口封装层增加显式启用的 `local-sandbox` 分支。不要修改官方 SDK 源码，不要使用 hosts 劫持官方域名，也不要让该分支在生产环境默认启用。

项目与沙箱在同一宿主机运行时使用 `http://127.0.0.1:8766`。Docker 容器通常应使用宿主机地址；跨机器调试须显式开放网关，且仅建议在受控内网临时使用。

## 控制台功能

启动后访问控制台，可查看本轮沙箱的版本、协议契约、运行模式、Profile、模拟网关地址、支付状态、事件流、通知投递和安全发现。

| 功能 | 用途 |
| --- | --- |
| 项目接入配置 | 查看并复制本地网关配置，导出本地测试凭证。 |
| 业务状态 | 查看支付、退款、关单和对账任务；托管支付可执行“模拟成功”。 |
| 请求日志 | 查看脱敏的请求、响应、协议 envelope 和签名摘要。 |
| 通知与安全 | 查看 Notify、Webhook 投递记录及安全拦截结果。 |
| 报告管理 | 生成本轮报告并在停止服务前保存。 |
| 版本更新 | 读取公开版本索引，展示可下载版本与 SHA-256；不会静默安装更新。 |

导出凭证、显示 Webhook 密钥、保存 Webhook、生成报告和停止服务需要输入启动时输出的 `admin_token`。控制台不会持久化保存该令牌，也不会在状态接口中返回完整私钥或回调 URL query。

## 支付、退款、通知与 Webhook 演练

聚合支付和托管支付均可在本地演练下单、查单、退款、关单与对账链路。托管预下单记录可在控制台执行“模拟成功”，随后由项目主动查单或接收通知完成本地闭环验证。

沙箱可注入处理中、失败、超时、错误回包、字段错误、重复通知和验签失败等情况。建议验证服务端是否正确处理金额核对、幂等、终态保护、通知 ACK 和通知缺失后的查单补偿。

接口 `notify_url` 与平台 Webhook 是不同协议，不能混用：

| 类型 | 请求格式 | 验签与处理要点 |
| --- | --- | --- |
| `notify_url` | `application/x-www-form-urlencoded`，包含 `sign` 与 `resp_data` | 按支付协议验签，完成幂等处理并返回约定成功回包。 |
| Webhook | `application/json` 原始请求体，签名位于 URL query | 使用 Webhook 终端密钥验签，不能套用接口通知的 ACK 规则。 |

通知与 Webhook 默认优先投递到本机 loopback 地址。外部目标地址、外部 Webhook 或回放必须通过 `--notify-allow` 精确放行；服务会校验协议、地址、DNS 解析和受限网段。

可使用以下命令重放本地通知：

```bash
./hf-payment-local-sandbox replay \
  --kind notify \
  --target http://127.0.0.1:9000/notify \
  --report-dir ./replay-report
```

## 报告与安全机制

内置场景可不启动常驻服务直接执行：

```bash
./hf-payment-local-sandbox validate scenarios \
  --report-dir ./scenario-report \
  --print-json
```

执行后校验报告并导出 Markdown、HTML 或 JSON：

```bash
./hf-payment-local-sandbox validate report --path ./scenario-report

./hf-payment-local-sandbox report \
  --report-dir ./scenario-report \
  --format md \
  --output ./scenario-report/report.md
```

建议重点查看 `scenario-results.json`、`endpoint-coverage.json`、`fixture-coverage.json`、`security-findings.json`、`secret-scan.json` 和 `report-manifest.json`。这些文件用于证明本地演练范围，不构成官方验收或生产准入证明。

沙箱使用两套本地 RSA 密钥：商户私钥用于项目请求签名，沙箱私钥用于响应和通知签名。私钥仅保留在本机受控目录；控制台、日志与报告不会明文回显完整私钥。

外部地址默认受限，且管理能力与支付协议面分离。请不要将控制台、`admin_token`、本地私钥、Webhook 密钥、真实商户信息或生产交易数据暴露到公网。

## 不覆盖范围

本地沙箱不创建真实交易，也不验证商户、服务商、`sys_id`、`product_id`、`huifu_id` 或 `project_id` 的真实权限、开通状态和渠道关系。

本地沙箱不验证微信、支付宝、银联、抖音等真实通道，亦不验证 appid/openid 绑定、费率、风控、分账准入、清结算、发票、取现和生产资金结果。

本地沙箱不替代官方联调、生产准入、公网回调验证、真实证书配置、网络策略检查、渠道配置确认和生产监控检查，也不覆盖 Checkout 前端组件的真实浏览器支付链路。

当前公开预览版使用冻结的支付协议契约快照。支付宝/微信小程序预下单、对账数组字段、聚合关单准入和托管支付终态关单保护等问题，应以最新官方接口文档和正式联调结果为准。

## 常见问题

### 沙箱通过后，可以直接上线吗？

不可以。沙箱结果只能说明本地模拟范围内的协议和业务闭环演练结果。真实权限、通道、费率、风控、网络和资金结果，必须通过官方联调、上线检查和生产验证确认。

### 已接入官方 SDK，是否需要改写业务流程？

不需要。优先在 SDK 配置中切换本地网关；不支持时，仅在项目支付出口封装层增加本地分支。订单组装、字段校验、幂等键和调用方接口应尽量保持不变。

### 为什么不能使用真实生产密钥和订单？

沙箱用于本地模拟，不需要真实生产数据。使用真实密钥或流水会扩大泄露风险，也会混淆本地演练与真实交易边界；请使用 `official-demo` 的本地凭证和合成数据。

### 为什么外部回调地址被拒绝？

为防止 SSRF 和误投递，通知默认仅允许本机 loopback 地址。确需访问外部地址时，请确认目标安全可控，并使用 `--notify-allow` 精确放行完整 URL。

### 容器中无法访问 `127.0.0.1:8766` 怎么办？

容器内的 `127.0.0.1` 指向容器自身。请改用宿主机地址，例如 Docker Desktop 的 `host.docker.internal`，并确认宿主机防火墙、端口映射和本地网络策略允许访问。

## 预览版声明与技术支持

当前公开下载为 `hf-payment-local-sandbox 1.0.0` 预览版。预览版用于本地开发和协议演练，不应作为官方联调通过、生产准入、通道验收或资金结果的证明。

预览版不会静默更新或替换正在运行的程序。控制台仅读取公开版本索引，在发现新版时展示下载信息与 SHA-256；请由开发者自行下载、校验、解压并重启。

如需支付接口接入、签名验签、通知、退款、对账或上线指导，请参阅[汇付支付集成](./huifu-payment-integration.md)。如需商户开户、资料上传和业务开通，请参阅[汇付商户进件集成](./huifu-merchant-onboarding.md)。

如需官方技术支持或接入答疑，请通过汇付官方技术支持渠道联系。提交问题时请提供脱敏后的报错信息、接口场景、运行环境和报告摘要，切勿发送私钥、完整订单数据或个人信息。

| 渠道 | 联系方式 |
| --- | --- |
| 客服电话 | `400-820-2819` |
| 官方邮箱 | [cs@huifu.com](mailto:cs@huifu.com) |
| GitHub | [dg-payment-skills](https://github.com/huifurepo/dg-payment-skills) |
| 官方论坛 | [斗拱 AI 交流论坛](https://paas.huifu.com/bbs/category/5/%E6%96%97%E6%8B%B1ai) |

## support

<img src="https://jfile.cloudpnr.com/app-311617f2-d414-4fac-bf65-c0a729310072/a27a3d84-c379-4b52-be7b-6733699d56c6.png" alt="汇付支付技术支持" width="371" />

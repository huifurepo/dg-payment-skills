# 汇付订阅支付 Java Demo 1.0.0

[接口文档](https://docs.qq.com/doc/DU1JGcmRqbFpXT3FQ) · [说明文档](https://docs.qq.com/doc/DT3hkemptUVZMQ01J) · [常见问题](https://docs.qq.com/doc/DSkx2ZHhCdFJSaEJP)

参考提供的 Java Demo，按“一个接口一个文件”组织。覆盖9个主动接口、5类后台推送；开通使用已有模板号。请求、参数说明和业务场景直接写在对应文件中。

## 先运行一个接口

使用已有 JDK 8、11、17 或 21。源码包先执行 `./mvnw package`；依赖固定在 pom.xml。运行包已有 JAR 和 lib，无需 Maven。下方源码文件链接用于源码包。

```bash
./bin/run.sh BillQueryDemo
./bin/run.sh BillQueryDemo --list
./bin/run.sh BillQueryDemo --scenario paid
```

每个 Demo 类都有独立 `public static void main(String[] args)`，可以在 IDE 直接运行。`bin/run.sh` 只是运行包的便捷选择器，不是必须入口。编译后可绕过它：

```bash
java -cp "target/classes:target/lib/*" com.huifu.subscription.demo.BillQueryDemo --scenario paid
```

运行包将 classpath 改为 `java-subscription-pay-1.0.0.jar:lib/*`。Windows 使用 `;` 分隔 classpath，或 `bin\run.cmd BillQueryDemo`。

默认是离线模拟：临时生成密钥，走真实的请求校验、签名和验签，但不访问网关、不发短信。`--list` 列出场景；9个接口共23个业务场景，参数来源与下一步均在代码注释中。

## 文件在哪里

| 目录 | 用途 |
| --- | --- |
| `src/main/java/com/huifu/subscription/demo/` | 唯一的业务示例层：接口名带Demo，通知名带AsynDemo，每个文件可以独立启动 |
| `src/main/java/com/huifu/subscription/util/` | 具名公共工具，文件名带Util：配置、HTTP、签验、请求校验、通知应答；不复制到每个接口里 |
| `src/main/resources/api_data/` | 运行资料：`api_contract_data.json`用于请求字段校验和错误码说明；`version_data.json`生成默认来源头。不是测试数据 |

`api_data`就是“接口协议资料”，不存商户密钥，也不是测试样例。`api_contract_data.json`记录接口路径和字段规则，例如哪些请求参数必填、字符串最长多少；工具用它检查请求。`version_data.json`保存1.0.0版本信息，用来生成来源头。接入开发通常只需阅读`demo`里的接口文件、填写真实配置和请求参数，不需要修改这两个资料文件。

维护测试放在仓库的 `tests/subscription/`，共享测试资料在 `test_data/`，文件名以 `_data.json` 结尾。开发交付包不带这些维护文件。协议报文的 `data` 是平台规定的业务对象字段，不能改名。

| 接口 | 直接阅读/运行的文件 |
| --- | --- |
| 开通用户订阅 | [SubscriptionOpenDemo.java](src/main/java/com/huifu/subscription/demo/SubscriptionOpenDemo.java) |
| 用户订阅查询 | [SubscriptionQueryDemo.java](src/main/java/com/huifu/subscription/demo/SubscriptionQueryDemo.java) |
| 多期账单查询 | [MultiperiodQueryDemo.java](src/main/java/com/huifu/subscription/demo/MultiperiodQueryDemo.java) |
| 账单查询 | [BillQueryDemo.java](src/main/java/com/huifu/subscription/demo/BillQueryDemo.java) |
| 关闭订阅接口(解约\取消订阅) | [SubscriptionStopDemo.java](src/main/java/com/huifu/subscription/demo/SubscriptionStopDemo.java) |
| 账单终止接口(可选) | [BillStopDemo.java](src/main/java/com/huifu/subscription/demo/BillStopDemo.java) |
| 退款 | [RefundDemo.java](src/main/java/com/huifu/subscription/demo/RefundDemo.java) |
| 退款查询 | [RefundQueryDemo.java](src/main/java/com/huifu/subscription/demo/RefundQueryDemo.java) |
| 收款短信发送日志接收 | [SmsSendRecordDemo.java](src/main/java/com/huifu/subscription/demo/SmsSendRecordDemo.java) |

## 真实请求：沿用原包配置名

原包使用 `RsaSecretKeyConstant` 静态常量，并未实现环境变量读取。本版按原名读取以下七个变量，大小写一致，不复制原包中的实际值。配置示例见 [.env.example](.env.example)，程序不自动加载该文件。

| 变量名 | 含义 |
| --- | --- |
| `PRI_KEY` | 商户签名私钥，PEM或Base64 DER原文 |
| `SYS_PUB_KEY` | 对应网关环境的平台公钥，用于加密/验签；不是商户公钥 |
| `appId` | 原包系统标识，写入外层公共参数`sys_id` |
| `projectNo` | 真实项目号；开通请求未显式提供project_no时使用 |
| `templateId` | 已有模板号；开通请求未显式提供template_id时使用 |
| `huifuId` | 可选的通知商户身份核对值；不作为出站系统标识头 |
| `host` | 主机名，如原包的kac.cloudpnr.com；不带https://或路径，工具统一使用HTTPS |

将密钥原文设置到对应环境变量；如果密钥原本保存在文件，先由部署配置读取文件内容再设置变量。不会新增密钥文件名环境变量。

准备一个真实请求文件，如账单查询：

```json
{"data":{"req_seq_id":"本次查询流水","req_date":"20261116","bill_no":"原账单号"}}
```

```bash
./bin/run.sh BillQueryDemo --live --request /私有目录/request_data.json
```

请求文件替换离线参数；仅项目/模板允许使用上述同名真实配置补充，其他缺失参数直接报错。开通可提供`sensitive`对象中的证件/手机号/卡号明文，由客户端加密；也可在data提供对应密文，同名明文和密文不能并存。短信日志另需`successful_receipt_id`和`sensitive.user_mobile_rsa`，回执是商户已发送成功的本地引用，不进入wire；该接口不发送短信、不触发扣款。

所有接口请求默认携带 `jpt-x-skill-source: hfss/1.0.0`、`jpt-x-skill-huifu_id: <本次sys_id>`。后者原样来自appId构造的同次信封，无独立覆盖变量；两个头都不放进data。来源覆盖和可选product_id仅可通过程序参数配置，不新增环境变量。

## 通知：验签后接入自己的业务方法

[BindCardAsynDemo.java](src/main/java/com/huifu/subscription/demo/BindCardAsynDemo.java)、[BillReleaseAsynDemo.java](src/main/java/com/huifu/subscription/demo/BillReleaseAsynDemo.java)、[DeductionAsynDemo.java](src/main/java/com/huifu/subscription/demo/DeductionAsynDemo.java)、[RefundAsynDemo.java](src/main/java/com/huifu/subscription/demo/RefundAsynDemo.java)、[IcsRefundAsynDemo.java](src/main/java/com/huifu/subscription/demo/IcsRefundAsynDemo.java)。

```bash
./bin/run.sh DeductionAsynDemo --list
./bin/run.sh DeductionAsynDemo --scenario success
./bin/run.sh DeductionAsynDemo --scenario business-failed
./bin/run.sh DeductionAsynDemo --scenario invalid-signature
```

后两个场景预期以非零状态退出且不输出成功ACK。正常场景仅模拟业务方法返回成功，不代表实际入账。

真实控制器参考 [CommonAsynDemo.java](src/main/java/com/huifu/subscription/demo/CommonAsynDemo.java)：把框架解码一次的resp_data和sign传入，提供自己的业务处理函数。公共异步工具`AsynNotifyUtil`先验原文签名，再调用业务函数，只有业务返回true才给出ACK；业务失败或异常不应答成功。身份、原单、金额和幂等由项目业务方法核对。通知示例不自带数据库、存储或重放；稳定的ACK字符串也不是去重实现。

单期账单用 `bill_no` 调用 `POST /kac-institutepay-ser/api/bill/query2`。响应中的待核销金额 `wait_charge_amt` 是 JSON 字符串，例如 `"8.00"` 或 `"0.00"`。

只对请求参数执行字段表强校验；同步响应和通知不做必填/类型/长度表校验。返回的裸小数使用精确解析，保持签名覆盖的数据；不转float/double，不跳过验签。HTTP保留TLS校验、超时，拒绝重定向和自动重试。网络结果未知时查询原请求，不能重发资金请求。开通授权链接、前端回跳、出账、ACK都不等于付款成功；退款不自动解约。

五类后台推送与开通/退款交易异步不同。原资料未确认交易异步传输，本版只提供已确认的后台推送接入方式；其余通过查询补偿，不猜测通知协议。

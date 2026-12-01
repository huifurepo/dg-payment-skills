# 订阅支付 Skill 与 PHP Demo 分析及实施方案

本轮按用户要求完成资料分析、方案整理和复审，尚未创建正式 Skill 或 PHP Demo。建议新增同级独立 `huifu-subscription-pay` Skill，PHP Demo 放在 `demos/php-subscription-pay/`，分别交付。以用户提供的 KAC 文档和 Java Demo 为来源，覆盖正文除第 15 项外的全部接口；不用现有斗拱支付 SDK 的协议替代 KAC 协议。

## 1. 来源和分析边界

| 来源 | 本轮核验 |
| --- | --- |
| `docs/official-docs/订阅支付API(9.15).docx` | 读取完整正文 XML、表格、自动编号及三张流程图。SHA-256：`b5a7d8101c381e1af1f94191b6ff4721a892094dda0cb87c44f30c7142841d0f` |
| `docs/official-docs/java demo.zip` | 读取全部调用示例、RSA/HTTP工具、通知 Controller、DTO、POM；资源只检查结构，不使用其中凭据。SHA-256：`fda174e828104ebe38e7de63524dae921fc99ae45b3e6a1e7a51f0b3f60928c9` |
| 仓库约定 | `REPOSITORY_FILE_POLICY.md`、`maintainer-contracts/SKILL_FAMILY_ARCHITECTURE.md`、manifest、现有 Skill、打包和验证入口 |
| PHP 官方文档 | 核对维护版本、OpenSSL 签验/加密和 JSON 编码；链接见第 10 节 |

下文 `P40`、`T44/R1` 等定位表示 `word/document.xml` 中 body 的零基子节点位置、表格和零基行号，与临时提取文件一致；不是 Word 页码。原始提取与探针在 `.tmp/subscription-research/`。正式证据摘要见同目录维护文件 `subscription-payment-2026-11-08-research.json`。

文件名的“9.15”只作为来源标签，不推定完整版本或发布日期。Java 源文件注释日期为 2026-09-17，不能据此推定它一定覆盖全部文档。Java readme 的两个腾讯文档链接本轮无法通过浏览工具读取，未将其作为新增事实依据。

## 2. 接口覆盖

生产 API 前缀为 `https://kac.cloudpnr.com/kac-institutepay-ser/api`。以下路径严格保留原大小写。Java 的七个主动调用使用 JSON POST；其余五个拟沿用同一传输，标为基于同产品 Demo 的实现假设，并在联调核实。

| 编号 | 能力及原文定位 | 路径或通知类型 | Java 覆盖 | 方案 |
| --- | --- | --- | --- | --- |
| 1 | 开通用户订阅 P40/T44 | `/subscription/open` | `SubscriptionOpen` | 纳入，含同步响应和交易异步结果 |
| 2 | 用户订阅查询 P45/T47 | `/subscription/query` | `SubscriptionQuery` | 纳入，使用 `org_req_seq_id` 定位 |
| 3 | 多期账单查询 P49/T51 | `/multiperiod/query` | `MultiperiodQuery` | 纳入，使用 `multi_period_no` 定位 |
| 4 | 账单查询 P54/T57 | `/bill/query` | `BillQuery` | 纳入，使用 `bill_no` 定位 |
| 5 | 关闭订阅 P60/T63 | `/multiperiod/stop` | `MultiperiodClose` | 纳入，合同级关闭 |
| 6 | 账单终止 P65/T68 | `/bill/stop` | 无 | 纳入，单期关闭；已扣款成功不能关闭 |
| 7 | 预显示模板账单 P69/T71 | `/multiperiod/template/multi/bill/show` | 无 | 纳入 |
| 8 | 模板查询 P73/T76 | `/multiperiod/queryTemplate` | 无 | 纳入 |
| 9 | 退款 P78/T80 | `/refund` | `BillRefund` | 纳入，含同步响应和交易异步结果 |
| 10 | 退款查询 P81/T84 | `/refund/query` | `BillRefundQuery` | 纳入，使用 `refund_seq_id` 定位 |
| 11 | 绑卡成功推送 P89/T93 | `BindCard` | 通用 Controller | 纳入 |
| 12 | 自动代扣推送 P96/T100 | `AutomaticDeduction` | 通用 Controller | 纳入，成功及失败 |
| 13 | 出账推送 P103/T109 | `BillRelease` | 通用 Controller | 保留；适用对象存在说明差异，见第 4 节 |
| 14 | 退款结果推送 P112/T116 | `InPreRefund` | 通用 Controller | 纳入，正文说明仅成功通知 |
| 15 | 存量绑卡上送 P152/T164 | `/contract/legacy/card/receive` | 无对应调用 | **按用户要求排除** |
| 16 | 短信发送日志上送 P167/T173 | `/contract/sms/send/record` | 无 | **纳入，新订阅同样需要** |
| 17 | 新增多期模板 P175/T177 | `/multiperiod/addTemplate` | 无 | 纳入，控台创建是另一种选择 |
| 18 | ICS 自动退款推送 P180/T183 | `IcsAutoRefund` | 通用 Controller | 纳入，成功及失败 |

最终为 **12 个主动调用 + 5 类推送**，另外包含第 1、9 项各自的交易异步字段，不能把它们遗漏或误计成额外主动调用接口。Java 有 7 个主动调用示例，需按文档补足 5 个；通用 Controller 没有五类通知各自的业务处理。

第 15 项仅在维护排除清单和 Skill 边界说明中点名，不生成它的客户端方法、请求 DTO、运行示例、正向接口参考页或字段目录。第 13、16 项不随第 15 项排除。文档总览 T23 的“支付结果通知”没有正文合同，暂列待补资料，不虚构第六类 `msg_type`。

## 3. 业务流程与协议结论

新用户流程为：配置/创建模板 → 开通订阅 → 消费者打开 `agreement_url` 完成授权绑卡 → 通知或查询确认绑卡 → 获取逐期 `bill_no` → 商户实际发送短信并上送发送日志 → 汇付按账单既定时间扣款 → 接收代扣结果并查单补偿 → 按需关闭合同、终止单期或退款。

短信发送和日志上送是不同动作。P169–172 明确每期必须上送日志，否则不会扣款；汇付不替商户发送短信，日志接口也不触发立即扣款。Demo 提供短信服务适配边界及离线模拟，真实上送只接受已成功发送的记录，不内置实际短信供应商、不伪造 `status=S`。首次强扣与短信先后关系另列待确认。

`multi_period_no` 是合同编号，`bill_no` 是单期账单编号，`template_id` 是模板编号。开通返回 URL 或 `resp_code=00000000` 不等于绑卡/扣款完成。`auth_token` 文档有效期两小时，同一用户再次开通时带入；作为授权凭据保管，不复制示例 token。

| 层次 | 已有证据 | PHP 实现方向 |
| --- | --- | --- |
| 公共请求 | T15：`sys_id`、可选 `product_id`、`sign`、JSON `data`；Java 发送 data 对象 | 信封与业务数据分离；`product_id` 按配置透传；只对业务 data 签名 |
| 请求签名 | `RsaUtils.sign` 实际使用 `SHA256WithRSA`，PKCS#8 私钥，UTF-8，Base64输出 | 显式 `OPENSSL_ALGO_SHA256`；算法依据代码，不能采用误写 SHA1 的方法注释 |
| 同步响应验签 | 七个示例均读取 `data` 对象，排序后验证外层 `sign` | 验签失败直接报错，不进入业务状态更新 |
| 推送验签 | Controller 读取请求参数 `resp_data` 与 `sign`，直接验证 resp_data 字符串 | 对表单解析后的字符串原文验签；不重排 JSON、不重复 URL 解码；保留 `+`、斜杠和空格语义 |
| 推送 ACK | 五类推送正文均要求 `RECV_ORD_ID` 开头；Controller 注释说明 HTTP 200 | 成功持久化/幂等处理后 HTTP 200 + `RECV_ORD_ID_...`；失败不返回成功前缀 |
| 敏感字段 | 身份证/手机/卡号 `_rsa` 使用汇付公钥；Java `Cipher.getInstance("RSA")` | OpenSSL RSA PKCS#1 v1.5 加密后 Base64；严格检查失败。Java 本地 SunJCE 探针已验证显式 PKCS1 可解密，真实环境仍以兼容向量/联调确认 |

本轮在临时目录实际编译原 `RsaUtils.java`，使用 POM 指定 Fastjson **1.2.62** 和 Hutool **5.8.27**，只运行自造数据和临时生成密钥的离线探针。运行环境 Java **21.0.6 / SunJCE**，未运行指向生产的应用 main。

探针确认：对象键递归排序，数组元素顺序保留；对象中的 null 被忽略，数组中的 null 保留；空字符串、空对象、空数组不同；中文和 `/` 原样输出，U+2028/U+2029 转义；内容为 JSON 的字符串不解析、不重排。金额字符串和带前导零的标识原样保留。签名验签、篡改拒绝、PKCS1 解密验证通过，同时实际复现了加密异常返回明文。

这些结果只验证所测向量。PHP `CanonicalJson` 要进一步和 Java 对照，而不是只写 `ksort`。已声明请求可选字段以省略表示缺失，不把 null 当显式清空；非法 null 报错，响应验签的 null 处理按 Java 序列化证据。不得使用 `JSON_NUMERIC_CHECK` 改写金额/流水；对象/数组、超大整数和数值词法要有独立测试，不允许精度丢失后碰运气验签。

## 4. 差异、缺口和处理决定

| ID | 事实与证据 | 处理及确认范围 |
| --- | --- | --- |
| D01 | Java 开通发送 `trx_device_info_str`、`trx_contract_info_str`，T44 无这两个字段；同名域的字段表出现在被排除的 T164。Java DTO实际序列化为camelCase，T164子字段为snake_case；DTO注释还存在期数小于12、日期1–25与文档24期、1–31的差异 | 不把第15项合同搬到开通接口。保留“Java示例扩展、正式合同待确认”的说明；实现受控扩展入口，默认不发送，不覆盖正式字段。需官方确认开通是否必传及独立 schema；不擅自统一子字段命名或沿用DTO注释约束 |
| D02 | `SubscriptionOpen` 用 `B` 加32位 UUID，生成33位流水；T44/R1 限32位 | 开通示例用符合32位约束的标识；通用客户端保留调用方流水，超长报错，不截断 |
| D03 | 用户订阅查询 `bind_status=S`，多期查询却写 `Y`（T47/R18、T51/R18） | 按接口分别映射文档规定的成功值并保留原值，不全局接受S/Y；文档外值先保留为未知，官方确认实际返回 |
| D04 | `bill_no` 不同方向32/128/1024，模板编号32/128；`alias_labels` 必填栏为空，T57/R22 未明确类型 | 按接口/方向保留差异，空白标未知；退款查询的1024位 bill_no 是分号列表，不能当单个编号。不要用一个全局长度常量 |
| D05 | 第1项 `custom_notify_url` 明确不等于回调推送配置；第1/9项交易异步未明确各自信封、验签、ACK | 设置独立交易异步路由与业务 DTO；通用 Controller 只能证明其展示的 resp_data 推送方式，不能据此宣布覆盖所有交易异步。未确认协议的 live handler 关闭成功ACK/状态变更，仅离线合同演示；用查询补偿 |
| D06 | 总览有支付结果推送，正文没有；出账通知正文说针对存量无限期，新增绑卡流程图却包括接口13 | 支付推送留资料缺口；BillRelease 保留，是否用于新订阅无限期由项目确认；多期查询作为取账单方式 |
| D07 | 短信 `send_time` 写 `yyyyMMddHHMMSS`；其他时间写 `yyyyMMddHHmmss`；短信内容写“已经扣款金额” | 保存原文差异，拟按14位年月日时分秒实现；分钟/秒和扣前短信文案待确认。时区作为配置，不从开发机时区推定 |
| D08 | `deduction_first_force=Y` 表示绑卡即扣，且0–6点风控失败；同时每期要求短信日志 | 默认示例不打开强扣；联调前确认首次强扣与短信顺序、时区及模板延迟参数，不许为了演示自动打开扣款 |
| D09 | 新增模板字段为 `first_felease_after_day_num`，路径有 `queryTemplate`、`addTemplate` | 严格保留拼写与大小写；不得“修正”为 release 或小写路由 |
| D10 | 文档只有生产域名；Java中的测试域名用于回跳/通知示例 | 不推导可用测试 API 地址；base URL 显式配置，默认离线。真实测试域名、项目/模板/银行列表需补齐 |
| D11 | 第14项 `InPreRefund` 使用 `pay_amt`、`pay_status`，第18项使用 `ord_amt`、`trans_stat`、`hf_req_id`；14项还有 `ics_refund_flag` | 两类消息独立解析，不擅改 hf_req_id 为 hf_seq_id；关联原支付后归并退款账本，避免14/18及交易异步重复记账。需确认交叉投递及流水对应关系 |
| D12 | Java POM的groupId/artifactId含 adapay；resources 中含 API key 和私钥字段 | 名称不能证明存在适配 KAC 的正式 PHP SDK；不复制资源目录或内嵌压缩包，不试用其中凭据。仅保留源码位置和哈希证据 |
| D13 | 新增模板T177/R3要求调用方传template_id，但输出字段不含template_id；模板查询请求的中文标签却写“多期账单编号” | 以英文wire key定位模板，保存调用方提供的template_id；不期待新增接口自动返回新ID，不用multi_period_no替代 |
| D14 | P12记载汇付代退款接入安排及2026-09-30计划日期；P181要求事先接入ICS自动退款才推送 | 保留接入前提，项目实际是否开通需核实；不能因计划日期已过去就认定已开通，也不能由本Demo自动替商户同意或变更该配置 |

还应保留模板最多24期、首期/非首期扣款次数不能大于5、无限期第一次出两期再提前一个月出账的原文。不能把第15项的合同期限、解约、迁移校验自动扩展为第1项规则。新增模板具体组合约束、完整返回码、重试次数与间隔未充分说明时，只实现已知约束，不编造默认值。

## 5. Java Demo 可以借鉴及必须修正的部分

可以借鉴七条精确路由、JSON POST 信封、签名/验签输入和密钥格式。HTTP工具实际采用 Apache 默认 TLS 构造，不应把其他 SDK 的“关闭证书校验”问题误报到本 Demo。

必须修正：

1. `RsaUtils.encrypt` 的异常分支返回明文；PHP版抛异常并中止发包，测试确保没有网络请求。
2. `CommonAsynResultController` 验签 true/false 都返回成功 ACK；PHP版只在校验且持久化成功后确认接收。
3. 七个示例只打印验签布尔值，没有强制业务失败分支；PHP版强制失败关闭。
4. 请求/响应全量输出、示例凭据/个人信息、默认生产域名和自动生成流水不能直接复制到可运行示例。
5. Controller 未见类级 `@Controller`/`@RestController`，ZIP也未见 Spring Boot启动类；不能把它当作已启动可部署的回调服务。PHP版提供明确可启动的路由器。
6. POM依赖不是订阅支付官方 SDK，Java Demo也没有存储、幂等、查单补偿、五类消息路由等完整闭环。

## 6. 新 Skill 设计

新建 `huifu-subscription-pay`，建议首版 `1.0.0`，与既有两个 Skill 同级。描述精确匹配“汇付KAC订阅支付、合同分期账单、绑卡授权、短信日志、自动代扣和订阅退款”。协议指导不绑定 PHP，代码适配首版以 PHP 和已核验 Java 示例为依据。

入口 `SKILL.md` 保留范围、业务选择、路由、签验关键差异、终态和资料缺口处理。按需加载 references，结构建议如下：

```text
huifu-subscription-pay/
  SKILL.md
  agents/openai.yaml
  references/
    overview.md
    protocol-and-crypto.md
    php-integration.md
    java-demo-evidence.md
    field-catalog.md
    known-differences.md
    state-and-idempotency.md
    notify-transport.md
    subscription-open.md ... sms-send-record.md ... template-create.md
    notify-bind-card.md ... notify-ics-auto-refund.md
    source-index.md
    version-policy.md
```

十二个主动调用与五类推送各有原子参考；第1/9项交易异步字段归各自原子参考并在通知导航中链接。完整字段目录覆盖方向、嵌套路径、类型/长度、必填原文、枚举/条件及来源锚点；DTO名称是展示分组，不增加不存在的 wire key。

Skill 必须明确：同步受理与业务成功分开；订阅、绑卡、账单、代扣尝试、退款分开建模；`AutomaticDeduction=F` 只说明这次扣款失败，不自动终止合同或把账单永久判失败；退款S/F/P按各方向合同处理；未知状态保留并查单，不映射为成功。

独立安装后可读到必要协议和 PHP 实现指导，不能依赖仓库外 DOCX、Java ZIP 或另一个 Skill。维护源和 Demo 不打进 Skill ZIP。订阅 Skill 定义自己的KAC传输规则；现有支付 Skill 的官方 SDK-only 规则只适用于其自身产品能力。现有两个 Skill 添加必要的订阅转交路由，不将开户或普通聚合支付误归订阅。

注册 manifest、独立 reference manifest、订阅领域回归和 cross-route。实现时适配 `validate_skills.py`、`skill_validation_config.py`、发布证据套件列表等仍带旧领域假设的代码；不把新模块伪装成 payment/onboarding，不强绑斗拱三语言 SDK 锁。新来源锁绑定文档和Java证据；若复用现有无 `sdk_source_lock` 打包分支，必须验证它实际将两份来源证据一起绑定到 provenance。

可复现来源放在 `maintainer-contracts/official-sources/subscription/`：保存DOCX的相关原始XML、流程图、逐表定位及原文件哈希；Java保留无凭据的RSA/传输工具原始字节、各调用源码哈希和必要脱敏片段。脱敏片段同时记录原成员哈希、变换说明和片段哈希；不能把脱敏内容冒充原字节。整个Java ZIP及resources不复制入Git或发布包。原始文档证据可保留第15项用于证明排除边界，运行时Skill字段目录与Demo实现仍排除该项。

仓库文件政策增加新 Skill 和 Demo 源码路径，仍保持每个 Skill包只含 `SKILL.md/agents/references`。正式发布沿用干净提交和 SHA/provenance 规则。来源头如果需要新增标识，应作为仓库约定记录并验证KAC可接受性；本轮没有KAC `skill_source`证据，不直接套现有 hfps 标识或声称官方要求。

## 7. PHP Demo 设计

建议最低 PHP **8.3**，主要验证 **8.4/8.5**，无框架、Composer PSR-4，使用 `ext-openssl`、`ext-curl`、JSON能力，回调持久化示例使用 `PDO SQLite`。PHP 8.2将在2026年底结束安全支持，故新Demo不以它为默认基线。版本依据见第10节。

验收同时运行8.3最低版本兼容检查与8.4/8.5核心测试，避免宣称支持未经验证的最低版本；若用户已有PHP版本约束，再按实际环境调整。

```text
demos/php-subscription-pay/
  composer.json
  README.md
  .env.example
  config/example.php
  src/Config.php
  src/Crypto/{CanonicalJson,RsaSigner,RsaEncryptor}.php
  src/Transport/{Transport,CurlTransport,MockTransport}.php
  src/SubscriptionClient.php
  src/Contract/                 # 12个请求合同及分方向响应/通知校验
  src/Notification/             # 5类推送，交易异步协议独立
  src/Storage/                  # SQLite示例仓储、事务和唯一键
  examples/                    # 12个独立调用示例与新用户流程
  public/{index,router}.php     # 推送入口、交易异步入口、回跳演示
  tests/                       # 协议向量、mock传输、通知幂等
  fixtures/                    # 纯合成数据
```

客户端集中处理校验、加密、签名、发包、同步验签和错误分类，暴露十二个明确方法；调用示例只保留业务入参和结果。扩展字段有显式来源标记且不能覆盖已声明字段。公共调用不自动补/替换调用方日期、流水和金额；示例初次创建业务意图可以生成流水，并在首次网络调用前保存，超时重查使用同一原始定位信息。

密钥从环境或服务端文件路径加载，支持PKCS#8私钥、SPKI公钥PEM及提供材料中的Base64 DER规范化；验证格式和用途，不把解密能力当作所有接口必须具备的功能。加密使用汇付公钥，签名使用商户私钥，验签使用汇付公钥。RSA最大明文字节数按密钥位数和padding检查，不静默分段，不吞错、不返回明文。

cURL保留证书和主机校验，显式连接/总超时，不跟随跨域重定向。异常区分网络失败、HTTP失败、JSON失败、验签失败、业务失败和处理中；日志只记必要请求标识、接口、响应码等脱敏信息。未知结果进入查询补偿，不换流水自动重开订阅、重发退款或重报短信。

Demo默认运行 `MockTransport`，不连接真实网关。live模式需显式配置地址、sys_id、项目、模板、密钥和通知地址。真实短信服务另接入；包内不带Java资源凭据。`README`明确离线、协议兼容、真实联调三个完成层级。

回调端点区分后台配置的推送、开通交易异步、退款交易异步和前端回跳；不把所有入口按一个 `msg_type` 处理。前端回跳只展示状态并查后端。五类推送以Java表单参数方式为首个支持模式，其他 Content-Type 需有证据再添加。

通知执行“验签 → 字段及原单关联核对 → 事务落库/幂等业务更新 → ACK”。保存原始消息的受控审计记录和摘要，避免敏感内容落普通日志。重复同一消息可重复ACK；并发失败/事务回滚不ACK。找不到原单时先进入可重放待关联队列，只有确认持久化后才ACK；不得把未关联消息直接当支付成功。

幂等分两层：接收层防相同报文重复；业务层按事件类型、项目/合同/账单、支付或退款流水和状态归并。不能只按账单号或req_seq_id永久屏蔽后续事件。一次扣款失败后成功、多次尝试、同支付多笔退款、14/18两种退款推送并存均需测试。若缺少跨通知稳定关联键，保留待核对状态并查询；不凭金额相同合并，不能双重增加已退金额。

合同关闭、单期终止和退款是不同操作。不存在“收到退款就擅自再发关订阅请求”的隐式行为；单期状态可能出现部分核销或退款后状态，不使用对所有消息通用的“任何终态永不变化”规则。以官方各状态域和业务原单核对结果驱动更新。

## 8. 实施顺序与验收

| 阶段 | 交付 | 验收重点 |
| --- | --- | --- |
| A 来源和合同 | 18项清单、15排除、12+5字段合同、来源锁、差异清单 | XML正文/图/Java逐项复核；正式/示例/推断分开；不静默丢表格字段 |
| B 协议底座 | CanonicalJson、RSA、配置、mock及curl传输 | 与指定Fastjson版本逐字节比较；Java↔PHP互验签/互解密；异常不会发包或降级明文 |
| C 功能示例 | 12个方法与调用示例、5类推送、2类交易异步合同 | 每个接口正确URI/输入/响应；未知交易异步传输保持明确待配置；短信闭环不漏 |
| D Skill | 独立Skill、原子参考、完整字段目录、路由和PHP指导 | `skill-creator`结构校验；独立加载能生成正确方案；未混入第15项实现 |
| E 集成和回归 | manifest、领域/跨域回归、Demo独立包候选 | 现有校验不被新领域误触发；Skill白名单、Demo解压运行、敏感资源排除 |
| F 官方联调 | 补齐缺口后测试环境记录 | 真实新用户授权、短信、扣款结果、查询、关闭及退款闭环；只有实际执行通过才标已联调 |

关键验证用例：

- 12条主动路由全部通过mock检查请求方法、精确路径、信封和字段类型；覆盖第6/7/8/16/17五个Java缺失接口。
- 签名原文覆盖中文、URL、换行、空值、空对象/数组、嵌套列表、JSON字符串、0/false、大整数、金额与前导零；签名篡改/错误密钥/无效Base64拒绝。
- 五种推送、开通/退款异步字段分别验证；使用顺序/空白与规范化结果不同的向量，验证原文验签与排序验签故意互换失败；表单`+`和URL编码仅解一次。
- 验签失败、数据库失败、重放、并发、乱序、扣款F后S、退款P后S/F、多个退款通知路径、自动退款未存在本地退款请求、未知消息与状态。
- 关闭订阅不误关其他合同；单期终止不等同全合同关闭；`resp_code`成功不能覆盖业务失败/处理中；新建流水与原交易流水不混用。
- 每期短信前置、发送失败不上送S、日志上送超时保留待核对、首次强扣默认关闭、BillRelease不依赖第15项上线。
- 第15项仅出现在排除说明/边界回归，客户端没有该路由，字段目录没有其专属schema；支付结果通知缺明细不能被自动补造。
- 真实模型回归在实施阶段按仓库发布流程单独执行并记录；本轮没有运行，也不将静态词条匹配称为真实模型验证。

字段验收按每条路径的全属性做来源比较，不只检查数量；字段数在正式生成并独立复核后冻结，本轮不报未经验证的字段总数。独立校验应直接读取原XML/固定源，不只用同一个生成器自我比较。

## 9. 复审结论和待确认事项

方案复审按范围、协议、业务状态、仓库交付四个维度进行，由本轮主执行者完成，未声称独立多人评审。审查记录及修订结果见 `subscription-payment-2026-11-08-review.json`。

**建议进入实现。** 已知资料缺口可以通过协议适配边界、明确标注和查询补偿隔离，不阻断已知接口的离线开发。它们仍限制真实联调完成度，不能宣称整套生产可用。

联调前优先向汇付确认：①开通两个trx扩展域是否必传及合同；②两种交易异步信封/签名/ACK及重试策略；③可用测试环境、银行列表与项目配置；④首次强扣和短信前置时序；⑤bind_status差异、出账推送适用范围；⑥ICS与普通退款通知关联、退款查询能否定位ICS退款、正文缺失的支付结果通知；⑦时间格式/时区及短信内容。无需为整理这些问题暂停其他实现。

当前机器有Java/Maven，没有PHP/Composer；本轮完成的是文档/源码检查和Java离线探针，未执行PHP测试、网关请求、真实绑卡/扣款/退款或短信。实施B阶段先准备隔离PHP运行环境，再做跨语言验证。

## 10. PHP 官方核验来源

- [PHP维护版本](https://www.php.net/supported-versions.php)：8.3安全支持至2027-12-31，8.4至2028-12-31，8.5至2029-12-31。
- [openssl_sign](https://www.php.net/manual/en/function.openssl-sign.php)：显式选择SHA-256，不依赖默认SHA-1；兼容最低版本时不用8.5才新增的padding参数。
- [openssl_verify](https://www.php.net/manual/en/function.openssl-verify.php)：只有返回值严格为1才是验证成功。
- [openssl_public_encrypt](https://www.php.net/manual/en/function.openssl-public-encrypt.php)：RSA公钥加密与PKCS1 padding支持。
- [json_encode](https://www.php.net/manual/en/function.json-encode.php)：UTF-8、编码flags及数值精度行为；具体Java兼容性由对照向量验证。

# 汇付支付 Skills

本仓库提供三个可独立安装、升级和回滚的汇付 Skill。

| Skill | 版本 | 使用场景 |
| --- | --- | --- |
| [huifu-pay-integration](huifu-pay-integration/SKILL.md) | `1.7.1` | 聚合支付、托管支付与 H5/PC 聚合跳转、余额支付、延时交易、checkout-js、下单、查单、关单、退款、对账、支付通知、微信付款码用户标识、分润汇总与明细、电子回单、出金、结算/DM 额度查询、账户余额与账务查询、本地沙箱和支付上线 |
| [huifu-merchant-onboarding](huifu-merchant-onboarding/SKILL.md) | `1.2.1` | 企业/个人商户进件、运营媒介授权、用户开户与入驻、子账户开通/修改、电子合同、统一页面进件、下级权限及微信/支付宝 AT 管理 |
| [huifu-subscription-pay](huifu-subscription-pay/SKILL.md) | `1.0.0` | KAC 订阅绑卡、合同与分期账单、短信日志、自动代扣和退款通知 |

用户只需加载当前任务相关的 Skill。商户进件与分账/结算用户开户由进件 Skill 处理，余额与账务查询由支付 Skill 处理；同时涉及开户配置与支付或账务时组合加载两个 Skill。

## 选择 Skill

| 用户目标 | 加载 |
| --- | --- |
| 接入 KAC 订阅支付，或在本地沙箱演练订阅流程 | `$huifu-subscription-pay` |
| 发起支付、查单、退款、对账或接 checkout-js | `$huifu-pay-integration` |
| 企业/个人商户开户、上传资料、开通/修改业务、电子合同、页面进件、AT 配置/实名或进件状态 | `$huifu-merchant-onboarding` |
| 创建分账/结算企业或个人用户、用户业务入驻或查询用户配置 | `$huifu-merchant-onboarding` |
| 新商户开户后立即接支付 | 两个 Skill；先完成进件状态，再交接支付 |
| 在本地沙箱演练斗拱支付 | `$huifu-pay-integration` |

各 Skill 独立携带所需的 references。

## 托管预下单文档勘误（2026-12-08）

支付 1.7.1 同步 H5/PC、支付宝小程序及微信小程序请求表的编码说明。H5/PC 聚合跳转时，`app_data` 和 `miniapp_data` 分别编码一次，作为字符串放入业务 `data`。商户进件 1.2.1 的 36 页官方资料与上次相同。[复核记录](maintainer-contracts/interface-refresh-2026-12-07.md#12-月-8-日复核)

## 支付与进件接口更新（2026-12-07）

支付 1.7.1 新增 H5/PC 聚合跳转参数，覆盖 42 个接口、3,779 条字段路径。商户进件 1.2.1 同步运营媒介授权条件以及用户入驻、修改和查询字段，覆盖 36 个接口、3,532 条字段路径。[执行方案与验收](maintainer-contracts/interface-refresh-2026-12-07.md)

## 支付接口更新（2026-11-22）

支付 1.7.0 增加五个查询接口，共覆盖 42 个 API、3,764 条字段路径。线上核对支付和进件原有的 93 份资料，原文字节全部相同。详见[实施规格](maintainer-contracts/payment-expansion-2026-11-22-spec.md)。

## KAC 订阅支付

订阅 Skill 覆盖 9 个主动接口和 5 类后台推送。安装步骤、接入准备和常见问题见[订阅支付使用指南](docs/official-docs/huifu-subscription-pay.md)。订阅开通、每期账单、退款和短信日志的接口字段及处理规则见 [订阅 Skill](huifu-subscription-pay/SKILL.md)。三种语言的示例可以独立运行，使用方法见 [Java Demo](demos/java-subscription-pay/README.md)、[PHP Demo](demos/php-subscription-pay/README.md) 和 [Python Demo](demos/python-subscription-pay/README.md)。

## 商户进件文档维护（2026-11-09，版本仍为1.2.0）

重新比对商户Skill的36份官方文档：1份更新、35份未变。业务开通修改的 `jxf_conf_info.jxf_bank_pay_info.jxf_bank_info.sign_start_date` 正式长度由7修正为8，与8位日期示例一致；String、C及条件未变。接口与字段数量仍为36 API / 3,578路径；来源快照更新为11-09，SDK证据日期保持10-08，支付Skill文件不变。详见[本次维护记录](maintainer-contracts/onboarding-refresh-2026-11-09.md)。

## 版本更新（2026-11-04）

支付1.6.0新增主动取现、资金代发、出金交易查询、批量出金交易查询、结算记录查询、DM取现额度查询六接口，均按资金交易目的归支付Skill。进件1.2.0同步捷行付银行配置层级与微信企业码配置，开通/修改/详情按方向保留独立合同。支付覆盖37 API / 3,532字段路径，进件36 API / 3,578字段路径。

重新获取93份官方文档：87份已有中8份变化、79份不变，6份新增。三份商户正式表累计新增106、删除62、同路径改7，净增44；六个出金API新增198路径。五份支付指南的配置链接、示例转义和标点变化全部记录。通知的通道、账务、回账和退汇分别处理；列表类型、日期长度及示例冲突保留待确认项。

SDK沿用10-08核验版本；追加接口14个专属类的三语言入口和字段已有独立源码核验，另以六条真实Python链离线检查最终签名body/来源头、原单定位、TS批量条件省略、空值清理和声明键碰撞。185例规则与完整回答正反例纳入统一门禁。Windows脚本同步接入，但不称为已执行Windows、真实模型或资金网关联调。

[执行方案](maintainer-contracts/payout-expansion-2026-11-04-plan.md)已经三位agent复审后实施；[逐页检查](maintainer-contracts/official-document-review-2026-11-04.json)保留全部差异，[字段审计](maintainer-contracts/api-review-2026-11-04.json)绑定六份Git基线与历史不可变证据。[实现复核](maintainer-contracts/payout-expansion-2026-11-04.md)记录接口分工、冲突和门禁范围。候选包按本地门禁结果交付，不代表已发布。

## 上一轮版本更新（2026-10-25）

支付1.5.0新增交易确认、V3确认查询、确认退款、确认退款查询，以及账户余额、账务流水和汇总结果查询；进件1.1.0新增商户子账户开通与修改。九接口按支付7、进件2独立路由。支付当前31 API / 3,334字段路径，进件36 API / 3,534字段路径。

78份既有文档已重新获取：13份变化、65份不变。已同步6份托管合单/子单字段、商户详情开通状态、用户通知与协议/外扣配置及开户sys_id关系注记。SDK仍使用10-08锁定证据；8个新增接口的三语言专属类与路由已核验，汇总查询使用官方通用入口。JSON退款查询无正式响应、汇总查询同步/异步矛盾及通知协议缺口明确保留。

方案及复查见[执行方案](maintainer-contracts/interface-expansion-2026-10-25-plan.md)，逐页差异见[文档检查](maintainer-contracts/official-document-audit-2026-10-25.md)，接口归属、特殊合同与验证见[本轮结果](maintainer-contracts/interface-expansion-2026-10-25.md)。基础与新增目录分别校验，历史来源与沙箱保持不变。源码交付以 Git 提交记录为准，版本及本地检查不代表已完成平台发布、真实资金联调或全量模型评测。

后续[详细复查](maintainer-contracts/interface-expansion-detailed-review-2026-10-25.md)覆盖87份在线来源与本轮完整变更，并解释账户管理五接口为何分配到两个Skill；补齐后的172例规则及正反例自检通过。

## 上一轮版本更新（2026-10-10，历史记录）

支付 skill 1.4.0 新增余额支付、支付查询、退款、退款查询、手续费试算、付款关系提交和发送短信验证码七接口，并提供 Java/PHP/Python 官方 SDK 调用参考。支付目录覆盖24个API、2,930条完整字段路径。短信没有专属 Request，使用精确路由的官方通用入口。

重新下载并比较用户提供的78份官方文档：支付44份、进件34份，发现6份已有文档变更。进件 skill 同步为1.0.5，目录共3,366条路径；修正图片上传、业务开通修改、统一页面查询和支付宝实名结构。旧来源锁及沙箱 r1-r4 保留。Java3.0.41、Lightning1.0.6、PHP2.0.31、Python2.0.28从官方固定提交/制品重新核验；PHP现有TLS事实只作非阻断提示。

第二轮复核78份文档，8份托管支付页变化、70份不变；支付路径总数仍2,930。改动清单、开发及复审见 [第二轮方案](maintainer-contracts/api-review-2026-10-10-plan.md) 和 [复核结果](maintainer-contracts/api-review-2026-10-10.md)。第一轮记录见 [10-08报告](maintainer-contracts/api-review-2026-10-08.md)。活动来源、SDK与版本由 `skills-manifest.json` 选择。本次开发不表示发布或真实资金联调。

第三轮整理两个Skill入口，合并四份重复导览、移出四份维护者回归提示，历史版本页原字节归档；原始来源与完整字段目录保持不变。方案见 [第三轮整理方案](maintainer-contracts/skill-review-2026-10-10-plan.md)。旧发布指南已标明历史适用版本，候选整理结果不代表已发布。

提测前已进行真实模型评测和子代理官方网关联调，修复SDK初始化、响应验签消费边界、过期摘要及通知字段方向。现有资料支持6个接口、9次真实查询/试算请求；Python2.0.28商户费率查询验签兼容问题仍有局部能力缺口，Java3.0.41官方入口已验证成功。严格模型回归仍未全通过，支付/退款资金、短信及真实回调未覆盖。问题、修复与逐轮证据见 [提测前评测报告](maintainer-contracts/pre-submission-live-evaluation-2026-10-10.md) 和 [修复方案](maintainer-contracts/pre-submission-live-evaluation-2026-10-10-plan.md)。

## 上一版商户进件 1.0.4 更新（2026-09-28，历史记录）

上一版商户进件采用 2026-09-22 的 34 接口、3,367 条字段路径（商户 2,210、用户 611、扩展 546），本地 SDK 证据为 Java 3.0.41、PHP 2.0.31、Python 2.0.28。三个电子合同使用 `/v2/agreement/*` 精确路由和官方 SDK 通用入口。当前进件 API/SDK 来源及刷新记录由 `skills-manifest.json` 选择。

该次仅合入商户进件；当时支付维持 1.3.5 及原有来源、SDK 文档和包内容。历史进件复审记录中伴随支付版本只表示当时的工作区快照，不改变支付当前发布状态。

## 目录

```text
huifu-pay-integration/
├── SKILL.md
├── agents/openai.yaml
└── references/                  # 支付专属，131 份

huifu-merchant-onboarding/
├── SKILL.md
├── agents/openai.yaml
└── references/                  # 商户、用户与扩展进件合同，72 份

huifu-subscription-pay/
├── SKILL.md
├── agents/openai.yaml
└── references/                  # KAC 订阅支付，33 份

maintainer-contracts/            # 仓库维护证据，不进入任何 Skill ZIP
├── payment-references.json
├── onboarding-references.json
├── subscription-references.json
├── reference-migration-ledger.json
├── reference-transformation-review.json
├── merchant-onboarding-source-lock.json             # 2026-07-29 历史锁
├── merchant-onboarding-source-lock-2026-08-10.json  # 历史十一接口锁
├── merchant-onboarding-source-lock-2026-08-24.json  # 十二接口历史锁（r1）
├── merchant-onboarding-source-lock-2026-08-24-r2.json # 历史十三接口锁
├── merchant-onboarding-source-lock-2026-08-31.json # 历史十三接口锁
├── merchant-onboarding-source-lock-2026-09-22.json # 历史十三接口锁
├── merchant-onboarding-1.0.2-source-lock.json       # 1.0.2 r1 历史组合锁
├── merchant-onboarding-1.0.2-r2-source-lock.json    # 历史组合发布锁
├── user-onboarding-source-lock.json                 # 历史五接口锁
├── user-onboarding-source-lock-2026-08-24-r1.json  # 六接口历史锁
├── user-onboarding-source-lock-2026-08-24-r2.json  # 七接口历史锁
├── user-onboarding-source-lock-2026-08-24-r3.json  # 八接口历史锁
├── user-onboarding-source-lock-2026-08-24-r4.json  # 历史九接口锁
├── user-onboarding-source-lock-2026-08-31.json     # 历史九接口锁
├── user-onboarding-source-lock-2026-09-22.json     # 历史九接口锁
├── onboarding-extension-source-lock-2026-09-22.json # 历史十二扩展接口锁
├── merchant-onboarding-1.0.2-r3-source-lock.json    # 六用户接口历史组合锁
├── merchant-onboarding-1.0.2-r4-source-lock.json    # 七用户接口历史组合锁
├── merchant-onboarding-1.0.2-r5-source-lock.json    # 八用户接口历史组合锁
├── merchant-onboarding-1.0.2-r6-source-lock.json    # 历史组合发布锁
├── merchant-onboarding-1.0.2-r7-source-lock.json    # 1.0.2 历史组合发布锁
├── merchant-onboarding-1.0.3-source-lock-2026-09-22.json       # 历史34接口组合发布锁
└── official-sources/

tests/regression/
├── payment.json                 # 65 个支付主用例
├── onboarding.json              # 44 个商户进件主用例
├── user-onboarding.json         # 15 个用户开户、入驻、查询与维护用例
├── cross-route.json             # 43 个跨域路由用例
├── interface-expansion.json     # 9 个延时交易和账户管理用例
├── payout-expansion.json        # 9 个出金和捷行付用例
├── query-expansion.json         # 5 个支付查询用例
├── subscription.json            # 16 个订阅支付用例
└── subscription-cross-route.json # 4 个订阅跨域路由用例
```

`skills-manifest.json` 登记各 Skill 的版本、目录、参考文件清单、回归套件和打包配置。

完整的边界决策、迁移证明、打包合同和未来新增模块流程见 `maintainer-contracts/SKILL_FAMILY_ARCHITECTURE.md`。

## 支付 Skill

入口：[huifu-pay-integration/SKILL.md](huifu-pay-integration/SKILL.md)

主要能力：

- 聚合支付、托管支付和余额支付的 Java、PHP、Python 接入。
- 余额手续费试算、付款关系和短信验证。
- checkout-js 前端组件及服务端终态闭环。
- 下单、查单、关单、退款、对账和支付通知。
- 请求头、签名、验签、幂等和请求字段保留。
- `hf-payment-local-sandbox` 本地演练。

支付前置未满足时，支付 Skill 只说明需要完成账户/渠道准备，并把具体进件实施交给 `$huifu-merchant-onboarding`。

## 商户进件 Skill

入口：[huifu-merchant-onboarding/SKILL.md](huifu-merchant-onboarding/SKILL.md)

精确接口：

| 接口 | reference | 当前字段路径数 |
| --- | --- | ---: |
| 企业商户进件 | `merchant-onboarding-enterprise.md` | 177 |
| 个人商户进件 | `merchant-onboarding-individual.md` | 129 |
| 商户业务开通 | `merchant-onboarding-business-open.md` | 472 |
| 图片上传 | `merchant-onboarding-image-upload.md` | 8 |
| 商户详细信息查询 | `merchant-onboarding-detail-query.md` | 602 |
| 申请单状态查询 | `merchant-onboarding-application-status-query.md` | 93 |
| 商户业务开通修改 | `merchant-onboarding-business-open-modify.md` | 465 |
| 商户基本信息修改 | `merchant-onboarding-basic-info-modify.md` | 199 |
| 商户费率信息查询 | `merchant-onboarding-rate-query.md` | 35 |
| 商户状态变更 | `merchant-onboarding-status-change.md` | 14 |
| 商户短信发送 | `merchant-onboarding-sms-send.md` | 20 |
| 商户多费率配置 | `merchant-onboarding-multifee-config.md` | 27 |
| 商户多费率配置查询 | `merchant-onboarding-multifee-query.md` | 17 |

完整目录共 2,258 个节点，包括 1,301 个请求、777 个同步响应和 180 个通知节点。父对象、数组、类型、长度、Y/N/C、说明和来源 SHA 见：

- `huifu-merchant-onboarding/references/merchant-onboarding-complete-field-catalog.md`
- `huifu-merchant-onboarding/references/merchant-onboarding-field-contracts.md`
- `huifu-merchant-onboarding/references/merchant-onboarding-external-resources.md`

商户十三接口快照复审于 `2026-12-07`。业务开通和修改请求更新了运营媒介主体与授权材料的条件。企业商户进件与详情查询分别保留以下股东手机号字段。

- `request.data.share_holder_info_list[].mobile_no`
- `response.data.share_holder_info_list[].mobile_no`

另有一项已记录的历史说明纠正：详情查询
`response.data.mer_config_info.online_fee_conf_list[].bus_type` 补回官方表格跨物理行中的
`5/6` 枚举和示例值；路径、方向、类型、长度和必填性均未变化。
历史新增五接口机械展开702个节点；后续每轮历史来源锁继续保持不可变。`scripts/validate_onboarding_source_refresh.py` 守护历史刷新，当前独立解析器逐项比较全部十三接口的字段属性。

## 用户开户与入驻能力（同属商户进件 Skill）

入口：[huifu-merchant-onboarding/SKILL.md](huifu-merchant-onboarding/SKILL.md)

| 接口 | Endpoint | 字段路径数 |
| --- | --- | ---: |
| 企业用户开户 | `POST /v2/user/basicdata/ent` | 43 |
| 个人用户开户 | `POST /v2/user/basicdata/indv` | 34 |
| 企业用户基本信息修改 | `POST /v2/user/basicdata/ent/modify` | 37 |
| 个人用户基本信息修改 | `POST /v2/user/basicdata/indv/modify` | 26 |
| 用户业务入驻 | `POST /v2/user/busi/open` | 133 |
| 用户业务入驻修改 | `POST /v2/user/busi/modify` | 135 |
| 非同名对公结算卡申请状态查询 | `POST /v2/user/apply/query` | 21 |
| 用户信息查询 | `POST /v2/user/basicdata/query` | 152 |
| 用户列表查询 | `POST /v2/user/list/query` | 17 |

用户子域完整目录共598个节点，包括313个请求、213个同步响应和72个通知节点。进件 Skill 在内部强制区分 `userHuifuId` 与 `merchantHuifuId`，不得因 wire 键同为 `huifu_id` 而复用 DTO。图片上传的 `data.huifu_id` 只支持直属商户号，不支持用户开户返回的用户号。

用户九接口复审于 `2026-12-07`。业务入驻及修改的请求按电子回单条件填写签约人。两者的升级通知仍可返回用户等级，详情查询保留用户等级和延迟交易配置。

## 进件扩展能力（同属商户进件 Skill）

| 接口 | Endpoint | 字段路径数 |
| --- | --- | ---: |
| 电子合同重发 | `POST /v2/agreement/elect/signurl/resend` | 13 |
| 电子合同列表查询 | `POST /v2/agreement/apply/list` | 40 |
| 电子合同拒签 | `POST /v2/agreement/elect/rejectsign` | 12 |
| 开通下级商户权限配置 | `POST /v2/merchant/busi/head/config` | 141 |
| 商户统一进件（页面版） | `POST /v2/merchant/url/forward` | 59 |
| 统一进件页面版查询 | `POST /v2/merchant/busi/status/query` | 51 |
| 微信商户配置 | `POST /v2/merchant/busi/config` | 31 |
| 微信商户配置查询 | `POST /v2/merchant/busi/config/query` | 32 |
| 微信实名认证 | `POST /v2/merchant/busi/realname` | 51 |
| 微信实名认证状态查询 | `POST /v2/merchant/busi/realname/query` | 22 |
| 支付宝实名申请提交 | `POST /v2/merchant/busi/ali/realname/apply` | 69 |
| 支付宝实名申请单查询 | `POST /v2/merchant/busi/ali/realname/query` | 25 |

扩展目录共546个节点（请求340、同步响应161、异步45）。九个商户/AT路由有专属Request；三个电子合同的新agreement路由没有匹配专属类，使用经验证的官方SDK通用入口，不得用旧invoice类替代，也不生成手写生产HTTP。当前真实冲突保留在 `onboarding-extension-field-contracts.md`。

## 官方来源

当前商户进件快照来自用户指定的十三个汇付官方地址：

- 企业商户进件：<https://paas.huifu.com/partners/api/doc/shgl/shjj/api_shjj_qyshjbxxrz_kyc.md>
- 个人商户进件：<https://paas.huifu.com/partners/api/doc/shgl/shjj/api_shjj_grshjbxxrz_kyc.md>
- 商户业务开通：<https://paas.huifu.com/partners/api/doc/shgl/shywkt/api_shjj_shywkt_kyc.md>
- 图片上传：<https://paas.huifu.com/navigator/ossApi/api_shjj_shtpsc.json>
- 商户详情查询：<https://paas.huifu.com/partners/api/doc/shgl/shjj/api_shjj_shxxxxcx_kyc.md>
- 申请状态查询：<https://paas.huifu.com/partners/api/doc/shgl/shjj/api_shjj_sqdztcx.md>
- 商户业务开通修改：<https://paas.huifu.com/partners/api/doc/shgl/shywkt/api_shjj_shywktxg_kyc.md>
- 商户基本信息修改：<https://paas.huifu.com/partners/api/doc/shgl/shjj/api_shjj_shjbxxxg_kyc.md>
- 商户费率信息查询：<https://paas.huifu.com/partners/api/doc/shgl/shjj/api_merchant_conf_search_cx.md>
- 商户状态变更：<https://paas.huifu.com/partners/api/doc/shgl/api_shgl_shztbg.md>
- 商户短信发送：<https://paas.huifu.com/partners/api/doc/shgl/shjj/api_shjj_shdxfs.md>
- 商户多费率配置：<https://paas.huifu.com/partners/api/doc/shgl/shywkt/api_shjj_shywkt_dflpz.md>
- 商户多费率配置查询：<https://paas.huifu.com/partners/api/doc/shgl/shywkt/api_shjj_shywkt_dflcx.md>

同一进件 Skill 中用户开户、入驻、查询与维护能力的九个官方地址：

- 企业用户开户：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_qyyhjbxxzc.md>
- 个人用户开户：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_gryhjbxxzc.md>
- 用户业务入驻：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_ywrz.md>
- 用户申请单状态查询：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_yhsqdzt.md>
- 用户信息查询：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_yhywcx.md>
- 企业用户基本信息修改：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_qyyhjbxxxg.md>
- 个人用户基本信息修改：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_gryhjbxxxg.md>
- 用户业务入驻修改：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_ywrzxg.md>
- 用户列表查询：<https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_yhlbcx.md>

十二个进件扩展接口的官方地址及文件摘要见[进件扩展来源索引](huifu-merchant-onboarding/references/onboarding-extension-official-service-source-index.md)。维护者可用[商户进件 1.2.1 来源锁](maintainer-contracts/merchant-onboarding-1.2.1-source-lock-2026-12-07.json)定位各子域来源锁和原始快照。交易分账明细查询、延时交易、账务查询及出金接口均由支付 Skill 提供。

## 安装与更新

Codex 会从仓库级 `.agents/skills/` 和用户级 `~/.agents/skills/` 发现 Skill。ZIP 解压后应保留以 Skill 名命名的根目录，例如：

```text
.agents/skills/huifu-pay-integration/SKILL.md
.agents/skills/huifu-merchant-onboarding/SKILL.md
.agents/skills/huifu-subscription-pay/SKILL.md
```

只供当前仓库使用时放入仓库根目录的 `.agents/skills/`；需要跨仓库使用时放入 `~/.agents/skills/`。不要把不同 Skill 的文件直接解压到同一个目录。

### 只安装支付

安装完整的 `huifu-pay-integration/` 目录，不要只复制部分 references。

### 只安装进件

安装完整的 `huifu-merchant-onboarding/` 目录。它不依赖支付 Skill。

### 只安装订阅支付

解压订阅 Skill 包，将完整的 `huifu-subscription-pay/` 目录放入所选的 skills 目录。需要本地联调示例时，使用仓库的 `demos/` 目录。

### 同时安装

将所需目录分别安装为独立 Skill。不要合并它们的 references，也不要建立共享运行时 Skill。

升级和回滚按 Skill 独立进行：

- 支付 `1.7.1` 可以单独回滚到支付 `1.7.0`。
- 进件 `1.2.1` 可以单独回滚到进件 `1.2.0`。
- 旧 `1.3.2` 作为归档回退，不继续作为长期路由 Skill。

`skill_source` 优先使用显式合同值。使用默认值时，仅支付使用 `hfps/1.7.1`，仅进件使用 `hfms/1.2.1`，两者同时参与时使用 `hfps/1.7.1;hfms/1.2.1`。

## 本地沙箱

默认网关支持斗拱支付 1.6.0 和 KAC 订阅支付 1.0.0。订阅接口可在本机完成开通、模拟绑卡、出账、短信登记、扣款、退款和通知验签。历史回放使用冻结的 `huifu-pay-integration-1.3.0-r4` 合同及样例。

从仓库根目录运行 `python3 scripts/verify_subscription_local_sandbox.py` 可验证 9 个订阅接口、5 类通知和 13 个斗拱接口。需要 Go 1.22 或以上版本，以及 Python Demo 的依赖。启动参数、测试 CA 和三语言接入示例见[本地沙箱使用说明](local-sandbox/USAGE.md#订阅支付huifu-subscription-pay-95与本地-https-联调)。

本地沙箱通过不代表官方联调通过，也不代表具备生产上线条件，不验证真实权限、通道、费率、风控或资金结果。

## 校验

Linux/CI：

```bash
scripts/validate-skills.sh
```

Windows：

```powershell
powershell -ExecutionPolicy Bypass -File scripts\validate-skills.ps1
```

静态门禁包括：

- 各 Skill 的结构、frontmatter、agents 元数据和 reference manifest。
- 订阅支付的 294 个业务字段、6 个公共字段、16 个订阅用例和 4 个跨域路由用例，以及 Java、PHP 和 Python Demo 测试。
- 110 份旧 reference 的迁移守恒及原样移动 SHA。
- 无跨 Skill 相对路径、无孤儿 reference。
- 2,258 字段商户目录、十三份官方来源 SHA、历史刷新守恒和独立全属性比较。
- 598 字段用户目录、九份官方来源 SHA 和独立双解析器全属性比较。
- 546 字段扩展目录、十二份官方来源 SHA、当前官方冲突、SDK 边界及组合发布锁校验。
- 支付 44 页官方来源锁、24 个基础 API 的 3,111 条完整字段路径及独立全属性比较；交易分账明细查询按 String(JSON Array) 解码并锁定全部数组子路径。
- 支付示例代码、字段保留、敏感信息扫描和三语言官方 SDK-first 门禁；仅图片 `/v2/supplementary/picture` 对 PHP/Python 开放受控通用 POST/自写 HTTPS 降级。
- 新增九接口的368条字段与原始来源独立比较、八个专属SDK×三语言精确路由、Python序列化和覆盖行为离线探针。
- 三个独立 Skill ZIP 的构建、文件白名单和内容 SHA。

SDK 源码证据：

```bash
HUIFU_SDK_ROOT=/path/to/sdk scripts/validate-skills.sh
```

发布门禁：

```bash
HUIFU_SDK_ROOT=/path/to/sdk \
REAL_MODEL_EVIDENCE_ROOT=/path/to/new/evidence-directory \
RELEASE_OUTPUT_DIR=/path/to/new/release-directory \
scripts/validate-release.sh
```

现有发布门禁覆盖支付与进件两个 Skill。它分别以 `payment-only`、`onboarding-only`、`user-onboarding-only` 和 `all-skills` 加载模式执行83、49、15、43个真实模型案例。脚本创建新的证据和产物目录，重放校验各套件的 `run-manifest.json` 与 `summary.json`，并在 `RELEASE_OUTPUT_DIR` 中保留这两个 Skill 的 ZIP、SHA 和 provenance。订阅 Skill 可独立构建开发包，其 20 个回归用例目前由静态门禁校验。

## 回归测试

规则自检：

```bash
python3 scripts/run_real_model_regression.py --validate-rules-only
```

支付、商户进件、用户开户和跨域路由分别运行：

```bash
python3 scripts/run_real_model_regression.py \
  --suite payment --load-mode payment-only --timeout 300

python3 scripts/run_real_model_regression.py \
  --suite onboarding --load-mode onboarding-only --timeout 300

python3 scripts/run_real_model_regression.py \
  --suite user-onboarding --load-mode user-onboarding-only --timeout 300

python3 scripts/run_real_model_regression.py \
  --suite cross-route --load-mode all-skills --timeout 300
```

当前共190个真实模型案例：支付83、商户进件49、用户开户15、跨域路由43。支付和商户进件套件的计数包含三个扩展文件中的 23 个用例。用户开户套件单独运行，加载同一个 `huifu-merchant-onboarding` Skill。规则自检只验证用例定义和正反例，真实模型回归需单独执行。

## 打包

```bash
python3 scripts/package_skill.py \
  --skill huifu-pay-integration \
  --output-dir dist

python3 scripts/package_skill.py \
  --skill huifu-merchant-onboarding \
  --output-dir dist

python3 scripts/package_skill.py \
  --skill huifu-subscription-pay \
  --output-dir dist

```

每次构建输出 ZIP、SHA-256 和 provenance sidecar。ZIP 文件集合严格等于对应 Skill 的 `SKILL.md`、`agents/openai.yaml` 和 reference manifest 登记的直属 Markdown；维护合同、其他 Skill、沙箱、嵌套目录和测试脚本均不会进入。以上单独的 `package_skill.py` 命令只适合开发构建；正式上传物必须来自 `validate-release.sh` 的 `RELEASE_OUTPUT_DIR`，其 provenance 会把四个 suite 的运行清单和汇总文件摘要绑定到 `test_evidence`。

## 安全边界

- 不将私钥、身份证、银行卡、手机号、图片资料或生产流水写入仓库、日志和回答示例。
- Java、PHP、Python 的常规真实请求均使用对应官方 SDK；进件对本次本地 SDK 的 TLS 风险保留事实和非阻断咨询提示；支付已同步核验相同 SDK 基线。Java `BasePay.debug=false` 与 PHP `DEBUG=false` 仍是独立敏感日志要求。
- 进件图片接口当前只有 Java `3.0.41` 可用官方 `BasePayClient.request/upload` 专用实现；PHP `2.0.31` 的 `CURLFile` 包装路径关闭签验，Python `2.0.28` 的专用 Request 存在字段、文件键和方法签名缺陷，不能直接调用。两种语言可仅对该图片接口使用保持 multipart、`data` 加签、TLS 和日志边界的通用 POST/自写 HTTPS 降级。
- 未确认的进件通知 ACK、验签原文、HTTP、超时和重试只输出确认清单。
- 同步支付响应、页面回跳和前端 callback 都不是支付终态。

# 汇付支付与商户进件 Skill 接口文档审查

2026 年 12 月 6 日（洛杉矶时间）逐一读取清单中的 98 个官方地址，全部返回 HTTP 200。以 `feature_skills-15` 的 `e08184d` 和两个 Skill 当前启用的来源快照为基线，92 页原始字节相同，6 页有影响接入的变化。对这 6 页再次抓取得到相同摘要，并按请求、同步响应、异步通知分别比较了嵌套字段和正文。[逐页记录、原文 SHA-256 与字段差异](official-document-review-2026-12-06.json)

| Skill | 版本 | 审查页数 | 与快照完全相同 | 有变化 |
| --- | --- | ---: | ---: | ---: |
| 汇付支付集成 | 1.7.0 | 62 | 61 | 1 |
| 汇付商户进件 | 1.2.0 | 36 | 31 | 5 |

## 支付集成

**H5/PC 预下单新增聚合跳转能力。** 官网标注更新于 2026/11/26。原接口请求新增 9 条字段路径，同步响应新增 6 条，异步通知字段没有变化。当前支付 Skill 的完整字段目录在该接口下仍收录 333 条，新文档为 348 条。[官网 H5/PC 预下单](https://paas.huifu.com/partners/api/doc/cpjs/api_cpjs_hosting.md) · [Skill 请求说明](../huifu-pay-integration/references/hostingpay-preorder-h5-pc-request.md) · [Skill 响应说明](../huifu-pay-integration/references/hostingpay-preorder-h5-pc-response.md)

| 方向 | 新字段及接入影响 |
| --- | --- |
| 请求标记 | `aggre_scene_type` 为选填的 `String(16)`，聚合预下单取 `aggr_pre_order`。原 H5/PC 的 `pre_order_type` 仍为 `1`。 |
| 请求扩展参数 | `app_data` 含 `appid`、`app_schema`、`private_info`。`miniapp_data` 含 `seq_id`、`private_info`、`need_scheme`。两组父字段在正式表中均为选填的 `String(2000)`。使用微信小程序扩展时，组内的 `need_scheme` 必填，外部唤起填 `Y`，微信插件填 `N`。 |
| 同步响应 | `aggr_pre_order_data` 为选填的 `String(2000)`。支付宝跳转链接取 `alipay_jump_url`，微信跳转信息取内层 `miniapp_data` 的 `gh_id`、`path`、`scheme_code`。当 `need_scheme=N` 时，文档说明 `scheme_code` 返回空。 |

极速版介绍、快速开始、18 篇渠道指引及 6 个聚合 API，以及对账单 V2、其余 8 个托管接口、余额支付、延时交易、微信用户标识、分账分润、电子回单、支付侧账户查询和出金文档均与当前快照相同。分润明细沿用已纳入 Skill 的修订，`profit_rate` 仍为 `String(4)`。[官网分润明细查询/下载](https://paas.huifu.com/partners/api/doc/fz/api_fz_mx_cx.md)

## 商户进件

| 官方接口 | 官网更新日期 | 与当前 Skill 的差异 |
| --- | --- | --- |
| [商户业务开通](https://paas.huifu.com/partners/api/doc/shgl/shywkt/api_shjj_shywkt_kyc.md) | 2026/11/27 | 运营媒介的两项条件必填规则调整，字段路径仍为 472 条。 |
| [商户业务开通修改](https://paas.huifu.com/partners/api/doc/shgl/shywkt/api_shjj_shywktxg_kyc.md) | 2026/11/27 | 同步调整上述两项规则，字段路径仍为 465 条。 |
| [用户业务入驻](https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_ywrz.md) | 2026/12/04 | 请求表删除 16 条路径，调整签约人必填条件。全页由 149 条降至 133 条。 |
| [用户业务入驻修改](https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_ywrzxg.md) | 2026/12/04 | 请求表同样删除 16 条路径并调整签约人必填条件。全页由 151 条降至 135 条。 |
| [用户信息查询](https://paas.huifu.com/partners/api/doc/yhgl/api_yhgl_yhywcx.md) | 2026/12/04 | 同步响应表删除 14 条路径。全页由 166 条降至 152 条。 |

**商户业务开通和修改。** 两页都调整了请求中 `online_media_info_list[]` 下两个字段的说明，必填栏仍为 `C`。当运营媒介类型为 S1、S2、S3、S4 时，必须填写 `media_mer_common_flag`，以 `Y/N` 表明主体是否一致。当运营媒介主体与商户主体不一致时，必须提供 `authorize_materials`。旧版所列商户类型、开通业务及分账比例门槛已从这两项条件中移除。沿用旧判断可能漏收授权材料。单独的「商户详细信息查询」页本次原文相同，更新时需区分开通请求和详情响应。[Skill 商户进件字段目录](../huifu-merchant-onboarding/references/merchant-onboarding-complete-field-catalog.md)

**用户业务入驻及修改。** 两张请求表都移除了 `account_level`、`balance_pay_config`、`account_recharge_config`、`delay_pay_config`，每页连同子字段共删除 16 条路径。`sign_user_info` 现列出的必填条件是开启电子回单，已移除按 LV3 资金能力触发的条件。当前 Skill 仍指导在这两类请求中发送上述配置。更新时应同步修改示例、字段校验和 LV3 指引，保留两接口异步通知中的 `async.data.account_info.account_level`。[Skill 用户业务入驻](../huifu-merchant-onboarding/references/user-onboarding-business-open.md) · [Skill 用户业务入驻修改](../huifu-merchant-onboarding/references/user-onboarding-business-modify.md) · [Skill 字段规则](../huifu-merchant-onboarding/references/user-onboarding-field-contracts.md)

**用户信息查询。** 同步响应移除 `response.data.balance_pay_config` 和 `response.data.account_recharge_config`，含子字段共 14 条。仍保留 `response.data.delay_pay_config` 及 `response.data.account_info.account_level`。更新时应使依赖余额支付或充值配置的读取逻辑能处理字段缺失，并保留延迟交易配置及用户等级的读取。[Skill 用户信息查询](../huifu-merchant-onboarding/references/user-onboarding-detail-query.md)

H5/PC 预下单及上述三个用户接口还更新了加签验签说明的链接。这四页的签名字段类型、长度和必填标记均与快照相同。此次结论基于公开接口文档，字段从正式表移除后的网关兼容行为仍需联调确认。[官方加签验签说明](https://paas.huifu.com/docs/start/#/api_v2jqyq)

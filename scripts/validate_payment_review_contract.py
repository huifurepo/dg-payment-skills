#!/usr/bin/env python3
"""Validate reviewed payment contracts and executable examples."""

from __future__ import annotations

import json
import re
from pathlib import Path
from unittest.mock import Mock

from payment_catalog_examples import redact_identifier_example
from skill_validation_config import PAYMENT_SOURCE_LOCK, payment_source_dir
from validation_runtime import require_assertions_enabled


require_assertions_enabled()


ROOT = Path(__file__).resolve().parent.parent
REFS = ROOT / "huifu-pay-integration/references"


def read(name: str) -> str:
    return (REFS / name).read_text(encoding="utf-8")


def require(text: str, *needles: str) -> None:
    for needle in needles:
        assert needle in text, f"missing reviewed contract: {needle}"


def forbid(text: str, *needles: str) -> None:
    for needle in needles:
        assert needle not in text, f"stale/forbidden reviewed contract: {needle}"


def validate_current_atomic_fields() -> None:
    """Pin the revised field semantics in the human-facing atomic tables."""
    contracts = {
        "hostingpay-preorder-h5-pc-request.md": {
            "aggre_scene_type": ("String", "16", "N"),
            "app_data": ("String", "2000", "N"),
            "app_data.appid": ("String", "32", "N"),
            "app_data.app_schema": ("String", "100", "N"),
            "app_data.private_info": ("String", "255", "N"),
            "miniapp_data": ("String", "2000", "N"),
            "miniapp_data.seq_id": ("String", "64", "N"),
            "miniapp_data.private_info": ("String", "255", "N"),
            "miniapp_data.need_scheme": ("String", "1", "Y"),
        },
        "hostingpay-preorder-h5-pc-response.md": {
            "trans_finish_time": ("String", "13", "N"),
            "aggr_pre_order_data": ("String", "2000", "N"),
            "alipay_jump_url": ("String", "256", "N"),
            "miniapp_data": ("String", "2000", "N"),
            "miniapp_data.gh_id": ("String", "64", "N"),
            "miniapp_data.path": ("String", "64", "N"),
            "miniapp_data.scheme_code": ("String", "64", "N"),
        },
        "hostingpay-preorder-alipay-mini.md": {"trans_finish_time": ("String", "13", "N")},
        "hostingpay-preorder-wechat-mini.md": {"trans_finish_time": ("String", "13", "N"), "req_seq_id": ("String", "64", "Y")},
        "hostingpay-preorder-h5-pc-response-channel.md": {"cash_fee": ("String", "12", "N"), "coupon_fee": ("String", "12", "N"), "coupon_info": ("Object", "-", "N")},
        "hostingpay-query-payment-status-query.md": {"cash_fee": ("String", "12", "N"), "coupon_fee": ("String", "12", "N"), "coupon_info": ("String(JSON Array)", "-", "N")},
        "hostingpay-refund-query.md": {"coupon_info": ("String(JSON Array)", "-", "N"), "spnsrId": ("String", "20", "N"), "type": ("String", "4", "N"), "offstAmt": ("String", "14", "N"), "dy_response": ("String(JSON Object)", "6000", "N"), "trans_finish_time": ("String", "14", "N")},
    }
    for filename, fields in contracts.items():
        seen = set()
        for line in read(filename).splitlines():
            if not line.startswith("|"):
                continue
            cells = [cell.strip().strip('`') for cell in re.split(r'(?<!\\)\|', line.strip('|'))]
            if len(cells) != 6 or cells[0] not in fields:
                continue
            name = cells[0]
            assert tuple(cells[2:5]) == fields[name], (filename, name, cells[2:5])
            seen.add(name)
        assert seen == fields.keys(), (filename, fields.keys()-seen)
    print("current atomic payment tables validated: timestamp, decimal strings, array encoding and optionality")


def validate_hosting_launch_examples() -> None:
    """Exercise the published H5 adapter with synthetic SDK results, without a gateway."""
    filename = "hostingpay-preorder-h5-pc-jump.md"
    source, = re.findall(r"^```python\n(.*?)\n```$", read(filename), re.M | re.S)
    namespace = {}
    exec(compile(source, filename, "exec"), namespace)
    send = namespace["send_h5_preorder"]
    request = Mock()
    ordinary = {"jump_url": "https://cashier.example/order", "pre_order_id": "example-order"}
    business = {"resp_code": "00000000", **ordinary}
    existing = {"notify_url": "https://merchant.example/notify"}

    request.post.return_value = business
    assert send(request, existing) == ordinary
    request.post.assert_called_once_with(existing)
    assert send(request, existing, aggregate=True) == ordinary
    request.post.assert_called_with({**existing, "aggre_scene_type": "aggr_pre_order"})

    app = {"app_schema": "example%3A%2F%2Freturn", "private_info": "example"}
    for scheme, link in (("N", ""), ("Y", "weixin://example")):
        mini = {"gh_id": "example-app", "path": "pages/example", "scheme_code": link}
        ali = "alipays://example"
        request.post.return_value = {
            **business, "aggr_pre_order_data": json.dumps({
                "miniapp_data": json.dumps({**mini, "private_info": "server-only"}), "alipay_jump_url": ali,
            })
        }
        result = send(request, existing, aggregate=True, app_data=app, miniapp_data={"need_scheme": scheme})
        assert result == {**ordinary, "miniapp_data": mini, "alipay_jump_url": ali}
        sent, = request.post.call_args.args
        assert json.loads(sent["app_data"]) == app
        assert json.loads(sent["miniapp_data"]) == {"need_scheme": scheme}
        assert sent["aggre_scene_type"] == "aggr_pre_order"
        assert sent["notify_url"] == existing["notify_url"]
    assert existing == {"notify_url": "https://merchant.example/notify"}

    for invalid in ({}, {"need_scheme": "N", "seq_id": "example"}, {"need_scheme": "X"}):
        request.post.reset_mock()
        try:
            send(request, existing, aggregate=True, miniapp_data=invalid)
        except ValueError:
            pass
        else:
            raise AssertionError(f"accepted invalid miniapp request: {invalid}")
        request.post.assert_not_called()

    for invalid in ({"data": business}, {"resp_code": "90000000", **ordinary},
                    {**business, "aggr_pre_order_data": "[]"},
                    {**business, "aggr_pre_order_data": json.dumps({"miniapp_data": "not JSON"})}):
        request.post.return_value = invalid
        try:
            send(request, existing, aggregate=True)
        except ValueError:
            pass
        else:
            raise AssertionError(f"accepted invalid preorder response: {invalid}")

    for field, url in (("alipay_jump_url", "alipays://app?order=test%26merchant%3Dsample"),
                       ("scheme_code", "weixin://example/?t=sample")):
        redacted = redact_identifier_example(field, f"示例值：{url}；条件说明")
        assert redacted == f"示例值：[示例 {field}]；条件说明"
    print("H5 preorder example validated: ordinary checkout, Alipay, WeChat Scheme and plugin, rejected errors")


def validate_preorder_wire_examples() -> None:
    """Decode each published request once and check each mini program's own response."""
    scenarios = {
        "1": ("h5-pc-request", {"hosting_data": "Y", "biz_info": "N", "app_data": "N", "miniapp_data": "N"}),
        "2": ("alipay-mini", {"hosting_data": "N", "biz_info": "N", "app_data": "Y"}),
        "3": ("wechat-mini", {"hosting_data": "N", "biz_info": "N", "miniapp_data": "Y", "split_pay_data": "N"}),
    }
    for kind, (slug, required) in scenarios.items():
        document = read(f"hostingpay-preorder-{slug}.md")
        request_doc, _, response_doc = document.partition("## 同步返回参数")
        request_example, = re.findall(r"^```json\n(.*?)\n```$", request_doc, re.M | re.S)
        example = json.loads(request_example)
        data = example if kind == "1" else example["data"]
        for field, flag in required.items():
            wire_value = data[field]
            assert isinstance(wire_value, str) and len(wire_value) <= 2000, (kind, field)
            assert isinstance(json.loads(wire_value), dict), (kind, field, "expected one JSON object encoding")
            row, = re.findall(rf"^\| `?{field}`? \| (.*?) \|$", request_doc, re.M)
            _, field_type, length, required_flag, description = row.split(" | ", 4)
            assert (length, required_flag) == ("2000", flag), (kind, field, row)
            assert field_type == "String(JSON Object)" or (
                field_type == "String" and "JSON 对象字符串" in description
            ), (kind, field, row)
        payer = "payer_check_ali" if kind == "2" else "payer_check_wx"
        assert isinstance(json.loads(data["biz_info"])[payer], dict), (kind, "native child object")
        if kind == "1":
            assert data["aggre_scene_type"] == "aggr_pre_order"
            assert json.loads(data["miniapp_data"])["need_scheme"] == "N"
            continue
        assert data["pre_order_type"] == kind
        response_example, = re.findall(r"^```json\n(.*?)\n```$", response_doc.split("## 异步返回参数")[0], re.M | re.S)
        response = json.loads(response_example)["data"]
        assert response["resp_code"] == "00000000" and response["req_seq_id"] == data["req_seq_id"]
        if kind == "2":
            assert json.loads(data["app_data"])["app_schema"]
            assert response["jump_url"].startswith("alipays://")
        else:
            assert data["split_pay_flag"] == "Y" and json.loads(data["split_pay_data"])["fq_mer_discount_flag"] == "Y"
            assert json.loads(data["miniapp_data"])["need_scheme"] == "Y"
            launch = json.loads(response["miniapp_data"])
            assert launch["gh_id"] and launch["path"] and launch["scheme_code"].startswith("weixin://")
    print("hosted preorder wire examples validated: 11 request field contracts and two distinct mini program responses")


def validate_preorder_signing_links() -> None:
    """Keep each signing reference on the same field and direction as its official table."""
    source_dir = payment_source_dir(json.loads(PAYMENT_SOURCE_LOCK.read_text(encoding="utf-8")))
    for slug in ("h5", "alipay-mini", "wechat-mini"):
        official = (source_dir / f"hosting-{slug}.md").read_text(encoding="utf-8")
        official_request, official_response = official.split("#### 同步返回参数", 1)
        if slug == "h5":
            request = read("hostingpay-preorder-h5-pc-request.md")
            response = read("hostingpay-preorder-h5-pc-response.md")
        else:
            request, response = read(f"hostingpay-preorder-{slug}.md").split("## 同步返回参数", 1)
        comparisons = [(official_request, request, "sign"), (official_response, response, "sign")]
        if slug == "alipay-mini":
            comparisons.append((official_request, request, "req_date"))
        for source, guide, field in comparisons:
            field_row = rf"^\|\s*`?{field}`?\s*\|.*$"
            official_row = re.search(field_row, source, re.M)
            guide_row = re.search(field_row, guide, re.M)
            assert official_row and guide_row, (slug, field)
            urls = r"\]\((https://[^)]+)\)"
            expected = re.findall(urls, official_row[0])
            assert expected and re.findall(urls, guide_row[0]) == expected, (slug, field, guide_row[0])


def main() -> int:
    validate_current_atomic_fields()
    validate_hosting_launch_examples()
    validate_preorder_wire_examples()
    validate_preorder_signing_links()
    matrix = read("shared-server-sdk-matrix.md")
    require(
        matrix,
        "dg-java-sdk",
        "3.0.41",
        "2.0.31",
        "2.0.28",
        "官方 SDK-only 传输规则",
        "非阻断开发提醒",
        "三种语言的真实请求都使用官方 Request/facade/client",
        "不得手写 HTTP 补位",
        "V2TradeHostingPaymentPreorderDyRequest",
    )
    forbid(matrix, "## 传输安全硬停", "联调/生产可运行代码硬停")

    for filename in (
        "aggregation-java-sdk-quickstart.md",
        "hostingpay-java-sdk-quickstart.md",
    ):
        text = read(filename)
        debug = text.index("BasePay.debug = false;")
        first_init = min(
            position
            for token in ("BasePay.init", "Payment.create", "Payment.query")
            if (position := text.find(token)) >= 0
        )
        assert debug < first_init, f"{filename}: debug must be disabled before SDK use"

    order = read("aggregation-order-request.md")
    require(
        order,
        "| `method_expand` | 交易类型扩展参数 | String(JSON Object) | - | Y |",
        "约 3 分钟后置失败",
        "约 24 小时后置失败",
        "银联不支持",
        "超过一分钟",
    )

    wechat = read("aggregation-order-method-wechat.md")
    require(
        wechat,
        "payment-complete-field-catalog.md",
        "微信反扫 `T_MICROPAY` 请求字段",
        "### `T_MICROPAY` 的 `method_expand.scene_info.store_info`",
        "### `wx_response.promotion_detail[].goods_detail[]`",
    )
    forbid(
        wechat,
        "### `T_APP` 的 `method_expand.scene_info",
        "### `promotion_detail.goods_detail[]`",
    )

    for filename in (
        "hostingpay-preorder-h5-pc-request.md",
        "hostingpay-preorder-alipay-mini.md",
        "hostingpay-preorder-wechat-mini.md",
    ):
        text = read(filename)
        require(text, "channel_no", "String | 32", "pay_scene", "String | 2")

    for filename in (
        "aggregation-query-reconciliation.md",
        "hostingpay-query-reconciliation.md",
    ):
        text = read(filename)
        require(
            text,
            "MERGE_BILL",
            "短时预签名凭据",
            "禁用跨 host 重定向",
            "路径穿越",
        )

    refund = read("aggregation-refund.md")
    require(
        refund,
        "payment-complete-field-catalog.md",
        "不是完整 DTO",
        "`cash_refund_fee`",
        "`refund_coupon_info[]`",
        "`promotion_detail[]`",
        "`refund_amount`",
        "`goods_detail[]`",
        "`refund_amt`",
        "`refund_quantity`",
        "`sub_merchant_id`",
        "`coupon_refund_list[]`",
        "`refund_recv_wallet_id`",
    )

    splitpay = read("hostingpay-query-splitpay.md")
    require(
        splitpay,
        "payment-complete-field-catalog.md",
        "不能按叶字段名合并请求与响应中的 `org_req_seq_id`",
        "## `response.data.trans_list[]`",
        "### `response.data.trans_list[].wx_response.promotion_detail[]`",
        "### `response.data.trans_list[].wx_response.promotion_detail[].goods_detail`",
        "### `response.data.trans_list[].alipay_response.voucher_detail_list[]`",
    )

    refund_query = read("hostingpay-refund-query.md")
    require(
        refund_query,
        "同步响应 data 嵌套参数展开",
        "以下对象全部属于 `response.data`",
        "payment-complete-field-catalog.md",
        "### `response.data.acct_split_bunch`",
        "#### `response.data.acct_split_bunch.acct_infos[]`",
        "### `response.data.split_fee_info`",
        "#### `response.data.split_fee_info.split_fee_details[]`",
        "### `response.data.unionpay_response`",
        "#### `response.data.unionpay_response.coupon_info[]`",
        "旧冲突已关闭",
    )

    hosting_refund = read("hostingpay-refund.md")
    require(
        hosting_refund,
        "| `loan_flag` | String | 2 | N |",
        "| `bank_info_data` | String(JSON Object) | 1024 | C |",
        "| `refund_desc` | String | 200 | N |",
        "| `acct_split_bunch` | String(JSON Object) | 4000 | Y |",
        "| `org_hf_seq_id` | String | 128 | N |",
        "`unionpay_response.coupon_info[]`",
        "`split_fee_info.split_fee_details[]`",
        "| `org_hf_seq_id` | String | 128 | C | 与 `org_req_seq_id` 二选一，不能都为空 |",
        "| `org_req_seq_id` | String | 128 | C | 与 `org_hf_seq_id` 二选一，不能都为空 |",
        "risk_check_data.ip_addr",
        "旧风控示例冲突已关闭",
        "String(JSON Object)",
        "退款异步外层仍标为 `data`",
    )
    for snippet in (
        "| `org_ord_amt` | String | 14 | Y |",
        "| `org_fee_amt` | String | 14 | Y |",
        "| `trans_date` | String | 8 | Y |",
        "| `trans_type` | String | 40 | Y |",
        "| `total_ref_amt` | String | 14 | Y |",
        "| `total_ref_fee_amt` | String | 14 | Y |",
        "| `ref_cut` | String | 14 | Y |",
        "| `acct_split_bunch` | String(JSON Object) | 4000 | Y |",
    ):
        require(hosting_refund, snippet)

    skill = (ROOT / "huifu-pay-integration/SKILL.md").read_text(encoding="utf-8")
    require(
        skill,
        "Lightning Java `1.0.6`",
        "通用 Java `3.0.41`",
        "PHP `2.0.31`",
        "## 官方 SDK-only 传输规则",
        "非阻断开发提醒",
        "真实请求都必须使用对应官方 SDK",
        "不得为了“规避 TLS”",
        "完整 DTO、完整响应、嵌套字段或同名字段核对",
        "references/payment-complete-field-catalog.md",
        "合同定位路径",
        "实际 JSON/解码路径",
        "不把官网展示分组当成 wire key",
        "按当前请求实际加载并参与生成的 Skill 集合取值",
        "仅本 Skill 使用 `hfps/1.7.1`",
        "两个 Skill 都参与当前请求时使用 `hfps/1.7.1;hfms/1.2.1`",
        "顺序固定为支付、进件",
        "官方 `BsPayDemo/loader.php` 与 `Composer/BsPayConfig.php`",
        "加载任何 SDK 文件前固定 `DEBUG=false`",
    )

    header_policy = read("shared-request-header-policy.md")
    require(
        header_policy,
        "仅支付：hfps/1.7.1",
        "支付 + 进件：hfps/1.7.1;hfms/1.2.1",
        "双 Skill 顺序固定为支付、进件",
        "英文分号且不加空格",
        "原样透传该值，不再追加默认值",
    )

    catalog = read("payment-complete-field-catalog.md")
    require(
        catalog,
        "合同定位路径（仅定位，禁止作为 wire/DTO 层级）",
        "wire 字段路径",
        "String(JSON) 解码后路径",
        "只有官方说明明确写出“只为方便文档展示”或本地已记录接口所有者确认的节点才从 wire/解码路径移除",
        "聚合交易查询 `response.data.method_expand` 下的 `T_*` / `A_*` / `U_*` 行是场景分组",
        "聚合查询及退款查询响应中的 `tx_metadata`",
        "[需要官方确认]",
        "官网相对地址原文",
        "已确认的坏锚点会追加规范目标",
        "公共返回码全集",
        "聚合正扫异步返回参数",
        "聚合反扫异步返回参数",
        "异步消息简介",
        "[接入方确认勘误]",
        "应为 `A_MICROPAY: 支付宝付款码`",
        "官网临时签名 URL 示例已省略",
        "指定网银支付首次跳转银行页面需要打开浏览器弹窗限制",
        "参见图片说明",
        "https://cloudpnrcdn.oss-cn-shanghai.aliyuncs.com/opps/imgs/hosting/",
    )
    forbid(
        catalog,
        "https://paas.huifu.com/partners/api/doc/cpjs/[官网示例图片已省略]",
    )

    query_contract = read("hostingpay-query-payment-status-query.md")
    require(
        query_contract,
        "quick_online_response` 必须标记为 `String（子表编码待确认）`",
        "不得生成固定 JSON decode 路径",
        "| quick_online_response | 快捷网银响应 | String（子表编码待确认） |",
    )
    aggregation_query = read("aggregation-query-payment-query.md")
    require(
        aggregation_query,
        "成功样例专属兼容键（参数表未定义）",
        "buyer_pay_amount",
        "buyer_user_id",
        "invoice_amount",
        "point_amount",
        "send_pay_date",
        "固定 DTO、校验器和业务判断不得依赖这些键",
        "只解码一次",
        "文档场景分组，不是线上返回的 key",
        "直接位于解码后对象的根层",
        "支付宝付款码交易的正式值是 `A_MICROPAY`",
        "当前官网成功示例已经使用该正确值",
        "把支付宝付款码重复写成 `A_NATIVE`",
        "线上字段名是 `response.data.trade_type`",
        "非法 JSON、解码后不是 Object",
        "保留原始值和规范化视图",
        "`buyer_logon_id` 属于账号信息",
    )
    forbid(
        aggregation_query,
        "表格双解码",
        "样例单解码",
        "只有当正式枚举对应的包装键存在时才尝试第二次严格解码",
        "官网也没有给出它与 `A_MICROPAY` 的映射证据",
    )
    common_params = read("aggregation-common-params.md")
    require(
        common_params,
        "本节只描述**聚合下单请求侧**",
        "不得外推到查询响应",
        "查询响应 `response.data.method_expand`",
        "只解码一次且字段单层平铺",
        "https://paas.huifu.com/partners/api/doc/csfl/api_csfl.md",
        "https://paas.huifu.com/partners/api/doc/csfl/api_csfl_mcjs.md",
    )
    async_notify = read("shared-async-notify.md")
    require(
        async_notify,
        "https://paas.huifu.com/partners/start/ybxx/jiekouguifan_ybxx.md",
        "同时指向同一接口页的“聚合正扫异步返回参数”和“聚合反扫异步返回参数”两套通知参数",
        "验签后按通知 `resp_data.trans_type` 与已匹配原订单的 `trade_type` 核对",
        "请求/同步的 `trade_type` 不能作为通知中已声明字段读取",
        "缺失时可依据已匹配的落库原交易核对",
        "无法匹配或类型冲突时先查单核对",
        "HTTP `500-599` 默认重试 `3` 次",
        "不能把所有错误统一写成“最多 3 次”",
        "不得据此让商户接收端、SDK 或主动请求客户端关闭 TLS",
        "只表示协议字段可省略",
        "生产方案依赖异步通知",
        "上线必备配置",
        "不能使用官网示例 URL 或把示例当默认值",
    )
    error_codes = read("aggregation-error-codes.md")
    require(
        error_codes,
        "https://paas.huifu.com/partners/api/doc/csfl/api_csfl_ywm.md",
        "https://paas.huifu.com/partners/api/doc/csfl/api_csfl.md",
        "https://paas.huifu.com/partners/api/doc/csfl/api_csfl_mcjs.md",
        "不是全集",
        "合并查看",
        "`00000000` 不等于“交易最终成功”",
    )
    splitpay_php = read("hostingpay-query-php-scenarios.md")
    require(
        splitpay_php,
        "json_decode($transListRaw, true, 512, JSON_THROW_ON_ERROR)",
        "array_values($transList) !== $transList",
        "`trans_list` 在线上响应中是 `String(JSON Array)`",
    )

    require(
        matrix,
        "## 调试日志硬停",
        "BsPayDemo/loader.php",
        "Composer/BsPayConfig.php",
        "rsa_merch_private_key",
        "加载任何 SDK",
        "DEBUG=false",
    )
    for filename in ("aggregation-php-adapter.md", "hostingpay-php-adapter.md"):
        adapter = read(filename)
        require(
            adapter,
            "🔴 DEBUG 硬停",
            "defined('DEBUG') && DEBUG !== false",
            "define('DEBUG', false)",
            "拒绝启动：PHP SDK DEBUG 已启用",
        )
        assert adapter.index("define('DEBUG', false)") < adapter.index(
            "require_once HUIFU_SDK_ROOT . '/init.php'"
        ), f"{filename}: DEBUG must be fixed before loading the SDK"

    php_network_call = re.compile(
        r"\$(?:payment|client)->"
        r"(?:create|query|close|closeQuery|refund|refundQuery|postRequest)\s*\("
    )
    for filename in (
        "aggregation-php-adapter.md",
        "aggregation-query-php-scenarios.md",
        "hostingpay-php-adapter.md",
        "hostingpay-preorder-php-scenarios.md",
        "hostingpay-query-php-scenarios.md",
        "hostingpay-refund-php-scenarios.md",
    ):
        text = read(filename)
        require(text, "官方", "SDK", "不得")
        executable_lines = [
            line
            for line in text.splitlines()
            if php_network_call.search(line.split("//", 1)[0])
        ]
        assert executable_lines, (
            f"{filename}: missing official PHP SDK network call"
        )

    print("payment review contract validated: security, routing and high-risk fields")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

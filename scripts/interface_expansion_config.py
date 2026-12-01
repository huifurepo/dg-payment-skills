"""Reviewed ownership and source positions for the 2026-11-04 cumulative API additions."""
from dataclasses import dataclass
from pathlib import Path
import json

ROOT = Path(__file__).resolve().parent.parent
_manifest = json.loads((ROOT / "skills-manifest.json").read_text())
DATE = json.loads((ROOT / _manifest["skills"]["huifu-pay-integration"]["additional_source_lock"]).read_text())["source_date"]
PAYMENT = "huifu-pay-integration"
ONBOARDING = "huifu-merchant-onboarding"
VERSIONS = {PAYMENT: ("1.6.0", "1.7.0"), ONBOARDING: ("1.1.0", "1.2.0")}
CATALOGS = {PAYMENT: "payment-extension-complete-field-catalog.md", ONBOARDING: "merchant-account-complete-field-catalog.md"}
LOCKS = {name: _manifest["skills"][name]["additional_source_lock"] for name in VERSIONS}
COMMON = (("请求信封", "request"), ("同步响应信封", "response"), ("请求 data", "request.data"), ("同步响应 data", "response.data"))
ACCOUNT = (("请求信封", "request"), ("请求 data", "request.data"), ("同步响应信封及 data", "response"))


@dataclass(frozen=True)
class Interface:
    key: str
    title: str
    skill: str
    url: str
    route: str
    surfaces: tuple
    request_class: str | None
    module: str | None

    @property
    def filename(self):
        return self.key + (".json" if self.url.endswith(".json") else ".md")

    @property
    def reference(self):
        return self.key + ".md"


INTERFACES = (
    Interface("delay-confirm", "交易确认", PAYMENT, "https://paas.huifu.com/partners/api/doc/smzf/api_jyqr.md", "/v2/trade/payment/delaytrans/confirm", COMMON + (("异步信封", "async"), ("异步 resp_data", "async.resp_data")), "V2TradePaymentDelaytransConfirmRequest", "v2_trade_payment_delaytrans_confirm_request"),
    Interface("delay-confirm-query", "交易确认查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/smzf/api_jyqrcx.md", "/v3/trade/payment/delaytrans/confirmquery", COMMON, "V3TradePaymentDelaytransConfirmqueryRequest", "v3_trade_payment_delaytrans_confirmquery_request"),
    Interface("delay-confirm-refund", "交易确认退款", PAYMENT, "https://paas.huifu.com/partners/api/doc/smzf/api_jyqrtk.md", "/v2/trade/payment/delaytrans/confirmrefund", COMMON, "V2TradePaymentDelaytransConfirmrefundRequest", "v2_trade_payment_delaytrans_confirmrefund_request"),
    Interface("delay-confirm-refund-query", "交易确认退款查询", PAYMENT, "https://paas.huifu.com/navigator/ossApi/api_jyqrtkcq.json", "/v2/trade/payment/delaytrans/confirmrefundquery", (("正式请求 data", "request.data"),), "V2TradePaymentDelaytransConfirmrefundqueryRequest", "v2_trade_payment_delaytrans_confirmrefundquery_request"),
    Interface("account-subaccount-open", "子账户开通配置", ONBOARDING, "https://paas.huifu.com/partners/api/doc/zhgl/api_zhgl_zhpz_kyc.md", "/v2/merchant/settle/config", ACCOUNT + (("审核异步信封及 data", "async"),), "V2MerchantSettleConfigRequest", "v2_merchant_settle_config"),
    Interface("account-subaccount-modify", "修改子账户配置", ONBOARDING, "https://paas.huifu.com/partners/api/doc/zhgl/api_zhgl_xgzh_kyc.md", "/v2/merchant/settle/modify", ACCOUNT + (("审核异步信封及 data", "async"),), "V2MerchantSettleModifyRequest", "v2_merchant_settle_modify"),
    Interface("account-balance-query", "账户余额信息查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/jyjs/api_jyjs_yuexxcx.md", "/v2/trade/acctpayment/balance/query", ACCOUNT, "V2TradeAcctpaymentBalanceQueryRequest", "v2_trade_acctpayment_balance_query_request"),
    Interface("account-ledger-query", "账务流水查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/yuer/api_acctlscx.md", "/v2/trade/acctpayment/acctlog/query", ACCOUNT, "V2TradeAcctpaymentAcctlogQueryRequest", "v2_trade_acctpayment_acctlog_query_request"),
    Interface("account-ledger-summary-query", "账务流水汇总结果查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/zhy/api_acct_log_summary.md", "/v2/trade/acctpayment/acctlog/summary", ACCOUNT, None, None),
    Interface("payout-withdraw", "主动取现", PAYMENT, "https://paas.huifu.com/partners/api/doc/jyjs/qx/api_qx.md", "/v2/trade/settlement/encashment", COMMON + (("异步通知", "async"),), "V2TradeSettlementEncashmentRequest", "v2_trade_settlement_encashment_request"),
    Interface("payout-transfer", "资金代发", PAYMENT, "https://paas.huifu.com/partners/api/doc/daifa/api_daifa_yhkdf.md", "/v2/trade/settlement/surrogate", COMMON + (("异步通知", "async"),), "V2TradeSettlementSurrogateRequest", "v2_trade_settlement_surrogate_request"),
    Interface("payout-query", "出金交易查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/jyjs/qx/api_cjjycx.md", "/v2/trade/settlement/query", COMMON, "V2TradeSettlementQueryRequest", "v2_trade_settlement_query_request"),
    Interface("payout-batch-query", "批量出金交易查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/api_plcjjycx.md", "/v2/trade/batchtranslog/query", COMMON, "V2TradeBatchtranslogQueryRequest", "v2_trade_batchtranslog_query_request"),
    Interface("payout-settlement-query", "结算记录查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/jyjs/qx/api_jsjlfycx.md", "/v2/merchant/basicdata/settlement/query", COMMON, "V2MerchantBasicdataSettlementQueryRequest", "v2_merchant_basicdata_settlement_query_request"),
    Interface("payout-dm-quota-query", "DM取现额度查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/jyjs/qx/api_DMqxedcx.md", "/v2/trade/settlement/enchashment/dmamt/query", COMMON, "V2TradeSettlementEnchashmentDmamtQueryRequest", "v2_trade_settlement_enchashment_dmamt_query_request"),
    Interface("wechat-user-id", "微信用户标识查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/smzf/api_wxyhbs.md", "/v2/trade/wxusermark/query", (COMMON[0], COMMON[2], COMMON[1], COMMON[3]), 'V2TradeWxusermarkQueryRequest', 'v2_trade_wxusermark_query_request'),
    Interface("profit-channel-query", "服务商分润月/日汇总数据查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/fz/api_fz_fws_cx.md", "/v2/profit/channel/query", COMMON, None, None),
    Interface("profit-merchant-query", "商户分润月/日汇总数据查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/fz/api_fz_sh_cx.md", "/v2/profit/mer/query", COMMON, None, None),
    Interface("profit-detail-query", "分润明细查询/下载", PAYMENT, "https://paas.huifu.com/partners/api/doc/fz/api_fz_mx_cx.md", "/v2/profit/profitDetail/query", COMMON + (("异步文件结果", "async"),), None, None),
    Interface("electronic-receipt-query", "电子回单查询", PAYMENT, "https://paas.huifu.com/partners/api/doc/api_dzhdcx.md", "/v2/trade/payment/getelectronicreceipt", COMMON, 'V2TradePaymentGetelectronicreceiptRequest', 'v2_trade_payment_getelectronicreceipt_request'),
)

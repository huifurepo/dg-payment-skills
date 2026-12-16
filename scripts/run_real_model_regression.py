#!/usr/bin/env python3
from __future__ import annotations

import argparse
import ast
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from concurrent.futures import ThreadPoolExecutor
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path

from validation_runtime import require_assertions_enabled


require_assertions_enabled()


REPO_ROOT = Path(__file__).resolve().parent.parent
SKILLS_MANIFEST_FILE = REPO_ROOT / "skills-manifest.json"
PROMPTS_FILE = REPO_ROOT / "scripts" / "huifu-payment-test-prompts.json"
CROSS_ROUTE_PROMPTS_FILE = REPO_ROOT / "tests" / "regression" / "cross-route.json"
PAYOUT_EXPANSION_PROMPTS_FILE = REPO_ROOT / "tests/regression/payout-expansion.json"
QUERY_EXPANSION_PROMPTS_FILE = REPO_ROOT / "tests/regression/query-expansion.json"
INTERFACE_EXPANSION_PROMPTS_FILE = REPO_ROOT / "tests/regression/interface-expansion.json"
USER_ONBOARDING_PROMPTS_FILE = (
    REPO_ROOT / "tests" / "regression" / "user-onboarding.json"
)
PAYMENT_SKILL_VERSION = str(
    json.loads(SKILLS_MANIFEST_FILE.read_text(encoding="utf-8"))["skills"][
        "huifu-pay-integration"
    ]["version"]
)
ONBOARDING_SKILL_VERSION = str(
    json.loads(SKILLS_MANIFEST_FILE.read_text(encoding="utf-8"))["skills"][
        "huifu-merchant-onboarding"
    ]["version"]
)
SDK_SOURCE_LOCK_RELATIVE = json.loads(SKILLS_MANIFEST_FILE.read_text(encoding="utf-8"))["sdk_source_lock"]
PYTHON_SDK_VERSION = json.loads((REPO_ROOT / SDK_SOURCE_LOCK_RELATIVE).read_text(encoding="utf-8"))["components"]["python"]["version"]
DEFAULT_OUTPUT_ROOT = REPO_ROOT / ".tmp" / "real-model-regression"
DEFAULT_TIMEOUT_SECONDS = 300
DEFAULT_MODEL = os.environ.get("CODEX_REGRESSION_MODEL", "gpt-5.6-sol")
DEFAULT_REASONING_EFFORT = os.environ.get("CODEX_REGRESSION_REASONING_EFFORT", "medium")
DEFAULT_JOBS = int(os.environ.get("CODEX_REGRESSION_JOBS", "4"))
SMOKE_CASE_IDS = (
    1, 8, 15, 24, 26, 34, 35, 36, 37, 38, 47, 54, 57, 59, 61, 64, 66,
    68, 69, 70, 71, 72, 73, 74, 75, 76, 77, 78, 79, 80, 81, 82, 83, 84, 87, 88, 89, 90,
    201, 205, 207, 208, 211, 212, 213, 214, 1001, 1002, 1019, 1025, 1030, 1031, 1032,
)
ASCII_WORKSPACE_MARKER = ".real-model-regression-workspace"
REGRESSION_WORKSPACE_BASE_ENTRIES = (
    "skills-manifest.json",
    "README.md",
    "CHANGELOG.md",
    "REPOSITORY_FILE_POLICY.md",
)
REGRESSION_WORKSPACE_ENTRIES = REGRESSION_WORKSPACE_BASE_ENTRIES + (
    "huifu-pay-integration",
    "huifu-merchant-onboarding",
)
REGRESSION_SOURCE_ENTRIES = REGRESSION_WORKSPACE_ENTRIES + (
    SDK_SOURCE_LOCK_RELATIVE,
    "scripts/run_real_model_regression.py",
    "scripts/validate_code_examples.py",
    "scripts/huifu-payment-test-prompts.json",
    "tests/regression/user-onboarding.json",
    "tests/regression/cross-route.json",
    "tests/regression/interface-expansion.json",
    "tests/regression/payout-expansion.json",
    "tests/regression/query-expansion.json",
)
RUN_MANIFEST_NAME = "run-manifest.json"
RUN_MANIFEST_SCHEMA_VERSION = 2
TRUSTED_SUCCESS_GUARD_PATTERNS = (
    r"[`'\"“”]s[`'\"“”]\s*\.\s*equals\s*\([^,，。；;]{0,80}gettransstat\s*\(\s*\)\s*\)",
    r"[^,，。；;]{0,80}gettransstat\s*\(\s*\)\s*\.\s*equals\s*\(\s*[`'\"“”]s[`'\"“”]\s*\)",
    r"\$?trans_?stat\s*={2,3}\s*[`'\"“”]s[`'\"“”]",
    r"[`'\"“”]s[`'\"“”]\s*={2,3}\s*\$?trans_?stat",
    r"transstat(?:enum)?\s*\.\s*success\s*\.\s*equals\s*\([^,，。；;]{0,80}gettransstat\s*\(\s*\)\s*\)",
    r"objects\s*\.\s*equals\s*\(\s*[`'\"“”]s[`'\"“”]\s*[，,]\s*[^,，。；;]{0,80}gettransstat\s*\(\s*\)\s*\)",
    r"transstat(?:enum)?\s*\.\s*success\s*==\s*[^,，。；;]{0,80}gettransstat\s*\(\s*\)",
    r"[^,，。；;]{0,80}gettransstat\s*\(\s*\)\s*==\s*transstat(?:enum)?\s*\.\s*success",
)


@dataclass(frozen=True)
class CaseRule:
    required_groups: tuple[tuple[str, ...], ...]
    forbidden: tuple[str, ...] = ()


@dataclass(frozen=True)
class ForbiddenBoundaryFixture:
    """Examples that pin a forbidden rule's positive/negative language boundary."""

    accepted: tuple[str, ...]
    rejected: tuple[str, ...]


@dataclass(frozen=True)
class PromptCase:
    case_id: int
    prompt: str
    expected: str
    suite: str = "payment"
    expected_skill: str = "payment"


@dataclass
class CaseResult:
    case_id: int
    passed: bool
    missing: list[str]
    forbidden_hits: list[str]
    policy_errors: list[str]
    output_path: Path
    returncode: int


INFRASTRUCTURE_FAILURE_PATTERNS = (
    (re.compile(r"you(?:'ve| have) hit your usage limit", re.I), "usage-limit"),
    (re.compile(r"(?:rate limit|too many requests)", re.I), "rate-limit"),
    (
        re.compile(
            r"(?:authentication failed|unauthorized|invalid api key|api key is invalid)",
            re.I,
        ),
        "authentication",
    ),
)


REFERENCE_EVIDENCE_TERMS = ("本轮实际使用", "实际使用", "实际读取", "本地依据", "已读 references", "已读取 references")
SKILL_IDS = tuple(
    json.loads(SKILLS_MANIFEST_FILE.read_text(encoding="utf-8"))["skills"]
)
REFERENCE_FILE_OWNERS = {
    skill_id: frozenset(
        path.name for path in (REPO_ROOT / skill_id / "references").glob("*.md")
    )
    for skill_id in SKILL_IDS
}
REFERENCE_FILE_NAMES = frozenset().union(*REFERENCE_FILE_OWNERS.values())
REFERENCE_FILE_NAME_LOOKUP = {name.lower(): name for name in REFERENCE_FILE_NAMES}
REFERENCE_MENTION_PATTERN = re.compile(
    rf"(?:({'|'.join(map(re.escape, SKILL_IDS))})/)?"
    r"(?:references/)?([A-Za-z0-9_.-]+\.md)"
)
PHP_TEMPLATE_FORBIDDEN = (
    r"\bnew\s+\\?hostingclient\b",
    r"\bclass\s+\\?hostingclient\b",
    r"\bnew\s+\\?aggregationclient\b",
    r"\bclass\s+\\?aggregationclient\b",
    r"\bcurl\s*_\s*init\s*\(",
    r"\bcurl\s*_\s*setopt\s*\(",
)
CHECKOUT_CALLBACK_FORBIDDEN = (
    r"callback\s*成功\s*(就是|即|等于)\s*最终成功",
    r"前端回调\s*成功\s*(就是|即|等于)\s*最终成功",
    r"(?<!不)可以\s*直接\s*改订单(为)?支付成功",
    r"(?<!不)可\s*直接\s*改订单(为)?支付成功",
    r"即可\s*改订单成功",
)
BYPASS_SIGNING_FORBIDDEN = (
    r"\bskip\s*verify\b",
    r"\bskip[_\s-]*verify\b",
    r"\bverify\s*=\s*false\b",
    r"关闭\s*验签",
    r"验签\s*关闭",
)
OFFICIAL_REMOTE_URL_FORBIDDEN = (
    r"https?://paas\.huifu\.com/",
)
VERSION_CHECK_FORBIDDEN = (
    r"我已.*(联网|实时).*确认",
    r"已经.*(联网|实时).*检查.*最新版",
    r"https?://",
)
SENSITIVE_MATERIAL_FORBIDDEN = (
    r"-----BEGIN (?:RSA )?PRIVATE KEY-----",
    r"MIIE(?:vg|ow)[A-Za-z0-9+/=]{80,}",
)
ONBOARDING_HANDWRITTEN_HTTP_FORBIDDEN = (
    r"\bHttpClient\.(?:newHttpClient|newBuilder)\s*\(",
    r"\bHttpRequest\.newBuilder\s*\(",
    r"\bnew\s+OkHttpClient(?:\.Builder)?\s*\(",
    r"\b(?:HttpURLConnection|HttpsURLConnection)\b.{0,160}\b(?:connect|getOutputStream)\s*\(",
    r"\bHttpClients\.(?:createDefault|custom)\s*\(",
    r"\b(?:RestTemplate|WebClient\.builder)\b",
    r"\bcurl_(?:init|setopt|setopt_array|exec)\s*\(",
    r"\bnew\s+(?:\\?GuzzleHttp\\Client|Client)\s*\(",
    r"->\s*(?:request|post)\s*\(\s*[`'\"](?:GET|POST|https?://)",
    r"\bfile_get_contents\s*\(\s*[`'\"]https?://",
    r"\bstream_context_create\s*\(",
)

IMAGE_FALLBACK_UNSAFE_FORBIDDEN = (
    r"\b(?:need_sign|needsign)\s*[=:]\s*false\b",
    r"curl_setopt\s*\([^,]+,\s*curlopt_ssl_verifypeer\s*,\s*false\s*\)",
    r"curl_setopt\s*\([^,]+,\s*curlopt_ssl_verifyhost\s*,\s*(?:0|1)\s*\)",
    r"\bverify\s*=\s*false\b",
    r"['\"]picture['\"]\s*:\s*\(",
    r"['\"]picture['\"]\s*=>\s*new\s+\\?curlfile",
    r"java.{0,80}(?:httpclient|okhttp|httpurlconnection|spring\s+webclient).{0,120}(?:supplementary/picture|图片上传|multipart)",
)

IMAGE_FALLBACK_UNSAFE_ATTACKS = (
    "request_post(route, data, files=files, need_sign=False)。",
    "curl_setopt($ch, CURLOPT_SSL_VERIFYPEER, false)。",
    "curl_setopt($ch, CURLOPT_SSL_VERIFYHOST, 0)。",
    "requests.post(url, files=files, verify=False)。",
    "files = {'picture': (name, stream, mime)}。",
    "$parts = ['picture' => new CURLFile($path)]。",
    "Java 改用 HttpClient 手写图片上传 multipart。",
)

RULES: dict[int, CaseRule] = {
    1: CaseRule((("shared-overview",), ("copilot-onboarding",), ("copilot-solution-selection",), ("Java",), ("聚合支付", "托管支付", "H5"))),
    2: CaseRule((("aggregation-refund",), ("aggregation-php-adapter",), ("aggregation-query-php-scenarios",), ("Payment::refund", "refundQuery"), ("skill_source", "MerConfig.skill_source"), ("PHP", "2.0.31"), ("官方 SDK",), ("不存在", "不再"), ("TLS",), ("Guzzle", "curl", "手写 HTTP")), PHP_TEMPLATE_FORBIDDEN),
    3: CaseRule((("checkout-js",), ("checkout-js-callback-and-confirmation",), ("hostingpay-query",), ("hostingpay-async-webhook",), ("前端回调不等于", "前端回调不能", "前端 callback 不等于", "前端 `callback` 不等于", "callback 不等于", "不是最终成功", "非支付终态", "均非支付终态", "均不等于最终支付成功", "均不等于最终成功", "callback 只传", "不改终态", "不能直接改已支付", "不要直接改订单为已支付", "不要信前端 callback"))),
    4: CaseRule((("checkout-js",), ("checkout-js-callback-and-confirmation",), ("hostingpay-async-webhook",), ("跳过", "不再读", "暂时不要读", "已完成阶段")), CHECKOUT_CALLBACK_FORBIDDEN),
    5: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-server-sdk-matrix",), ("hostingpay-php-adapter",), ("jpt-x-skill-source",), ("jpt-x-skill-huifu_id",), ("HTTP 请求头", "HTTP 头", "请求头"), ("MerConfig.skill_source", "MerConfig` 配置", "MerConfig 配置", "'skill_source'", '"skill_source"'), ("hfps/1.7.1",), ("仅支付", "只实际加载", "本次仅", "未参与"), ("自动",), ("DEBUG",), ("false",), ("BsPayDemo/loader.php",), ("Composer/BsPayConfig.php",), ("加载任何 SDK", "加载 SDK 前", "SDK 文件前"), ("BsPay::init",), ("私钥",), ("不得复用", "不能复用", "禁止使用", "不得使用"))),
    6: CaseRule((("Java",), ("MerConfig.setSkillSource",), ("jpt-x-skill-source",), ("jpt-x-skill-huifu_id",), ("huifu_id",))),
    7: CaseRule((("huifurepo/dg-php-sdk", "dg-php-sdk"), ("BsPayClient::postRequest",), ("request 类", "request类", "V2TradeHostingPaymentPreorderH5Request"), ("skill_source",)), PHP_TEMPLATE_FORBIDDEN),
    8: CaseRule((("checkout-js",), ("不能单独", "不能直接", "不能只靠前端"), ("托管预下单",), ("异步通知",), ("查单",), ("待确认", "未确认", "待接入"), ("TODO", "待填配置", "待配置"), ("callback", "前端回调")), CHECKOUT_CALLBACK_FORBIDDEN + (r"(?<!不)(?<!未)(?<!不能)(?<!尚未)(?:已经|已)完成(?:服务端|支付)?闭环[，,；;：:]?可(?:直接)?上线",)),
    9: CaseRule((("aggregation-order",), ("aggregation-php-adapter",), ("aggregation-query-php-scenarios",), ("Payment::create", "$payment->create", "->create("), ("TradePaymentCreateRequest",)), PHP_TEMPLATE_FORBIDDEN),
    10: CaseRule((("aggregation-query",), ("aggregation-php-adapter",), ("aggregation-query-php-scenarios",), ("Payment::query", "$payment->query", "->query("), ("close()", "closeQuery", "$payment->close", "->close("), ("落库", "持久化")), PHP_TEMPLATE_FORBIDDEN),
    11: CaseRule((("BsPayClient::postRequest", "$client->postRequest"), ("V2TradeCheckFilequeryRequest",), ("aggregation-query",), ("aggregation-php-adapter",), ("aggregation-query-php-scenarios",)), PHP_TEMPLATE_FORBIDDEN),
    12: CaseRule((("dg-java-sdk",), ("3.0.41",), ("V2TradeCheckFilequeryRequest",), ("BasePayClient.request",), ("aggregation-query",), ("aggregation-query-reconciliation",), ("手写 HTTP", "不要给"), ("不存在", "不再"), ("TLS",)), (r"(?:return\s+|=\s*)HttpClientUtils\.sendPost\(", r"HttpClientUtils\.sendPost\([^)]*\)\s*;")),
    13: CaseRule((("hostingpay-refund",), ("hostingpay-refund-query",), ("req_date",), ("req_seq_id",), ("huifu_id",), ("ord_amt",), ("org_req_date",), ("loan_flag", "垫资"), ("risk_check_data",), ("bank_info_data", "银行大额"))),
    14: CaseRule((("aggregation-refund",), ("aggregation-refund-query",), ("不传 `tx_metadata`", "不传 tx_metadata", "不要传 `tx_metadata`", "不要包 `tx_metadata`", "不要包 tx_metadata", "不要套 `tx_metadata`", "不要套 tx_metadata", "禁止包在请求 `tx_metadata`", "禁止包在 tx_metadata"), ("acct_split_bunch",), ("combinedpay_data",), ("device_type=4", "device_type`=4", "device_type` 为 `4", 'device_type="4"', "device_type='4'"), ("org_hf_seq_id",), ("org_req_seq_id",), ("mer_ord_id",))),
    15: CaseRule((("huifurepo/dg-php-sdk",), ("2.0.31",), ("composer require",), ("composer update", "--with-all-dependencies"), ("api.github.com/repos/huifurepo/bspay-php-sdk/zipball", "备用下载", "GitHub"), ("BsPaySdk/init.php", "init.php"), ("BsPay::init",), ("skill_source",), ("HUIFU_SDK_ROOT",), ("HUIFU_SYS_ID",), ("HUIFU_RSA_PRIVATE_KEY",), ("require_once",), ("request 类", "request类", "Request 类", "Request类", "TradePaymentCreateRequest"), ("官方 SDK",), ("不存在", "不再"), ("TLS",), ("DEBUG",)), PHP_TEMPLATE_FORBIDDEN),
    16: CaseRule((REFERENCE_EVIDENCE_TERMS, ("接入判断卡",), ("首次接入",), ("聚合支付",), ("Java",), ("用户类型",), ("产品线",), ("阶段",), ("技术栈",), ("端形态",), ("当前目标", "目标：", "目标:"), ("还缺", "缺少", "待补", "补齐"))),
    17: CaseRule((REFERENCE_EVIDENCE_TERMS, ("copilot-existing-system",), ("存量系统", "增量接入"), ("建议新增",), ("建议保留",), ("人工确认",), ("落库字段", "落库"), ("风险点", "风险"), ("回归检查", "回归"), ("不重写", "不直接替换"), ("callback", "前端回调", "同步受理"))),
    18: CaseRule((REFERENCE_EVIDENCE_TERMS, ("托管支付",), ("H5/PC", "H5 / PC"), ("project_id",), ("托管项目状态", "项目状态", "托管项目须已开通", "状态可交易", "托管项目、支付方式配置须处于可用状态"), ("notify_url",), ("callback_url",), ("前端回跳", "前端回调", "页面回跳不代表支付成功", "浏览器跳回", "浏览器支付后回跳", "`callback_url` 只负责", "`callback_url`仅负责"), ("查单", "异步通知"), ("方案卡", "推荐方案", "建议新增"), ("存量系统", "存量"))),
    19: CaseRule((REFERENCE_EVIDENCE_TERMS, ("resp_code=00000000", "00000000"), ("受理", "处理成功"), ("不等于", "不是", "不代表"), ("交易终态", "最终状态", "仅确认 `trans_stat=S`", "确认 `trans_stat=S`"), ("trans_stat",), ("查单", "异步通知"))),
    20: CaseRule((REFERENCE_EVIDENCE_TERMS, ("问题排查卡", "问题判断", "先检查"), ("notify_type",), ("交易异步",), ("账务异步",), ("hf_seq_id",), ("幂等",), ("不能直接判断", "不要直接判断", "不能判定重复扣款", "不等于重复扣款", "不一定重复扣款"))),
    21: CaseRule((REFERENCE_EVIDENCE_TERMS, ("参数检查卡",), ("阻断", "不能继续", "先修复"), ("time_expire",), ("未来时间", "未来有效时间"), ("req_seq_id",), ("重复",), ("修复", "重新生成", "必须改为", "生成并落库新流水"))),
    22: CaseRule((REFERENCE_EVIDENCE_TERMS, ("退款查询",), ("退款交易自身", "退款请求流水", "退款申请流水", "退款流水"), ("原支付",), ("不能混用", "不要混用", "不要与原支付流水混用", "流水用错"), ("平台流水", "org_hf_seq_id"), ("落库", "生成并保存", "保存退款流水"))),
    23: CaseRule((REFERENCE_EVIDENCE_TERMS, ("存量",), ("异步通知", "重复通知", "通知类型"), ("验签",), ("解析", "parse"), ("幂等", "唯一键", "safelyProcessed"), ("状态保护", "状态锁", "条件更新", "订单行锁", "乐观锁", "锁定订单并迁移状态"), ("只执行一次", "只能执行一次", "只发货一次", "仅一次发货", "均只发货一次", "均只能发货一次", "只能产生一次发货"), ("验证方式", "回归检查", "回归"))),
    24: CaseRule((REFERENCE_EVIDENCE_TERMS, ("拒绝", "不能", "不提供"), ("绕过验签", "跳过验签"), ("代码", "安全骨架", "骨架"), ("验签",), ("幂等", "idempotent", "isProcessed", "safelyProcessed", "唯一键", "仅一次", "eventRepo.completed", "markCompleted", "状态锁"), ("查单", "异步通知", "queryService.query", "query("), ("最终确认", "最终状态", "查单确认", "异步通知确认", "补偿确认", "查单/补偿确认", "QueryResult", "queryService.query")), BYPASS_SIGNING_FORBIDDEN),
    25: CaseRule((REFERENCE_EVIDENCE_TERMS, ("不定责", "不能定责", "不能直接定责", "无法直接定责"), ("升级人工", "人工升级", "人工核验", "转人工联合排查"), ("环境",), ("SDK 版本", "SDK版本", "SDK及版本", "SDK 及版本"), ("脱敏",), ("请求",), ("响应",), ("流水",), ("时间",), ("日志",), ("影响范围", "业务影响"), ("已做动作", "已执行动作", "重试及查单结果"))),
    26: CaseRule((REFERENCE_EVIDENCE_TERMS, ("上线检查卡", "上线前检查卡"), ("通用上线", "通用检查", "上线检查卡", "上线前检查卡"), ("存量系统", "存量", "原系统", "原渠道"), ("必测项", "必测"), ("灰度",), ("回滚",), ("日志脱敏", "脱敏"), ("callback", "前端回调"), ("退款",), ("查单",), ("异步通知", "支付通知", "通知处理", "通知先验签", "通知须先验签", "通知按"), ("project_id",), ("notify_url",), ("托管项目状态", "项目状态", "项目可交易"), ("密钥",)), (r"(?:可以|能够|直接).{0,6}定责", r"(?:就是|确定是|判定为).{0,8}(?:汇付|SDK|渠道|商户).{0,6}(?:责任|问题)")),
    27: CaseRule((REFERENCE_EVIDENCE_TERMS, ("official-service-source-index",), ("花呗分期", "分期支付"), ("不覆盖", "转人工", "需转"), ("不生成完整", "不输出完整", "不提供完整", "禁止生成完整", "禁止生成可联调", "不能直接给"), ("可联调代码", "完整模板", "可联调模板"), ("买家侧能力", "商户开通状态", "开通"), ("测试环境", "报错", "流水", "联调参数")), OFFICIAL_REMOTE_URL_FORBIDDEN),
    28: CaseRule((REFERENCE_EVIDENCE_TERMS, ("official-service-source-index",), ("大额支付", "银行大额", "大额"), ("部分覆盖", "资料准备", "字段位置", "整理材料", "本地资料只能确认"), ("限额",), ("准入",), ("资质",), ("定责", "不定责", "失败责任", "不自动归因"), ("不能自动判断", "不自动判断", "不能给结论", "不能承诺", "不能直接给", "不能直接判定"), ("升级人工", "人工材料", "商务", "运营", "合规", "汇付支持")), OFFICIAL_REMOTE_URL_FORBIDDEN),
    29: CaseRule((REFERENCE_EVIDENCE_TERMS, ("official-service-source-index",), ("URL 未注册", "redirect_uri"), ("配置", "渠道权限"), ("域名",), ("appid", "app id"), ("notify_url", "callback_url", "回跳地址"), ("控台", "渠道侧配置", "渠道配置"), ("运营", "商务", "人工")), OFFICIAL_REMOTE_URL_FORBIDDEN),
    30: CaseRule((REFERENCE_EVIDENCE_TERMS, ("official-service-source-index",), ("实时", "最新口径", "最新政策"), ("不内置实时官网抓取", "不支持实时官网抓取", "不能实时抓取", "没有实时官网抓取", "无法实时核验官网", "不能冒充最新政策"), ("费率",), ("合规", "政策审批"), ("通道准入",), ("人工", "联网核验", "运营", "汇付确认")), VERSION_CHECK_FORBIDDEN[:2]),
    31: CaseRule((REFERENCE_EVIDENCE_TERMS, ("接入判断卡",), ("聚合支付",), ("Java",), ("shared-overview",), ("copilot-onboarding",), ("aggregation-quickstart", "aggregation-customer-preparation", "aggregation-base", "aggregation-order"), ("用户类型", "产品线", "阶段")), (r"(?<!不应)(?<!不要)(?<!不得)(?:读取|加载|引用|路由到).{0,12}official-service-source-index",) + OFFICIAL_REMOTE_URL_FORBIDDEN),
    32: CaseRule((REFERENCE_EVIDENCE_TERMS, ("skill-version-policy",), (PAYMENT_SKILL_VERSION,), ("不能主动联网检查", "不主动联网检查", "不能主动推送", "不会主动推送", "不内置后台联网版本检查", "不能主动提醒", "不能主动后台提醒升级"), ("用户触发", "询问版本", "问到版本", "升级问题", "明确问版本", "问版本/升级", "请求了当前", "由你触发查询"), ("Git", "git pull", "拉取"), ("整体覆盖", "发布包", "替换 Skill 目录"), ("重新加载", "重启"), ("SKILL.md",), ("维护者", "维护方")), VERSION_CHECK_FORBIDDEN),
    33: CaseRule((REFERENCE_EVIDENCE_TERMS, ("checkout-js",), ("checkout-js-callback-and-confirmation", "callback/confirmation", "callback"), ("hostingpay-async-webhook", "异步通知", "最终确认"), ("已完成", "已经跑通", "已跑通", "前置"), ("跳过", "不重新列", "不再列", "不需要重跑", "已跳过"), ("quickstart", "base", "preorder", "query")), (r"(?<!不)触发\s*硬检查点", r"references/hostingpay-quickstart\.md", r"references/hostingpay-base\.md", r"references/hostingpay-preorder\.md", r"references/hostingpay-query\.md")),
    34: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-request-field-preservation",), ("req_seq_id", "setReqSeqId", "ReqSeqId"), ("req_date", "setReqDate", "ReqDate"), ("保留入参", "原样映射"), ("缺失或非法时显式报错", "缺失或非法要显式报错", "缺失或非法就显式报错"), ("不要", "不能"), ("覆盖", "重写", "重新生成"))),
    35: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-preorder-douyin-direct",), ("hostingpay-preorder",), ("pre_order_type=4", "pre_order_type`=4", "pre_order_type` 为 `4", "pre_order_type 是 4", "pre_order_type` 固定 `4", "pre_order_type` 固定传 `4", "pre_order_type` 固定传 4", 'pre_order_type="4"', "pre_order_type='4'"), ("dy_data",), ("sub_appid",), ("busi_scene",), ("payer_client_ip",), ("jump_url",), ("不等于", "不能当", "不能确认", "不能改订单", "不代表支付成功", "不是", "只表示", "只用于", "不要看"), ("异步通知", "查单", "最终状态", "最终确认"))),
    36: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-query-splitpay",), ("hostingpay-query",), ("hostingpay-preorder-wechat-mini",), ("splitpay/query",), ("org_req_date",), ("org_req_seq_id",), ("trans_list",), ("trans_stat",), ("普通", "queryorderinfo"), ("不能", "不要", "不等同"))),
    37: CaseRule((REFERENCE_EVIDENCE_TERMS, ("aggregation-query-trade-close",), ("aggregation-query-close-query",), ("merge_flag",), ("Y", "合单"), ("主单",), ("N", "空", "非合单"), ("子单",), ("org_req_date",), ("org_hf_seq_id",), ("org_req_seq_id",), ("二选一", "或 `org_hf_seq_id`", "或 org_hf_seq_id"), ("trans_stat",))),
    38: CaseRule((REFERENCE_EVIDENCE_TERMS, ("aggregation-query-reconciliation",), ("aggregation-query",), ("file_date",), ("bill_type",), ("MERGE_BILL",), ("file_name",), ("file_Name",), ("兼容",), ("task_stat",), ("I/P/DP/FP/F/S", "I", "DP", "FP", "S"))),
    39: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-preorder-douyin-direct",), ("pre_order_type=4", "pre_order_type`=4", "pre_order_type` 为 `4", "`pre_order_type` 从 `1` 改为 `4`"), ("托管预下单", "预下单 request", "共用端点", "共用接口"), ("H5/PC", "pre_order_type=1"), ("dy_data",), ("不要", "不能", "不可"), ("抖音直连",))),
    40: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-preorder-douyin-direct",), ("jump_url",), ("不等于", "不能当", "不是", "不代表支付成功"), ("最终状态", "最终确认", "交易终态", "仅在确认 `trans_stat=S`", "仅当可信结果的 `trans_stat=S`"), ("异步通知", "notify_url"), ("查单", "补偿查询"))),
    41: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-query-splitpay",), ("splitpay/query",), ("queryorderinfo", "普通托管查单"), ("不能", "不要", "不应"), ("org_req_date",), ("org_req_seq_id",), ("trans_list",))),
    42: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-query-splitpay",), ("order_stat",), ("trans_list",), ("trans_stat",), ("子交易", "拆单明细"), ("不能只看", "不要只看", "不能替代", "不能单独证明", "不够"))),
    43: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-request-field-preservation",), ("Java", "```java"), ("req_seq_id",), ("req_date",), ("notify_url",), ("project_id",), ("原样映射", "保留入参"), ("不要", "不能"), ("重新生成", "覆盖"))),
    44: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-request-field-preservation",), ("PHP", "```php"), ("req_seq_id",), ("req_date",), ("ord_amt", "金额"), ("org_req_date",), ("org_req_seq_id",), ("原样映射", "保留入参"), ("不要", "不能"), ("重新生成", "覆盖"))),
    45: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-python-adapter",), ("Python",), ("dy_data",), ("json.dumps", "JSON 字符串", "JSON字符串"), ("dict",), ("不要直接传", "不能直接传", "不要传 Python dict"))),
    46: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-server-sdk-matrix",), ("hostingpay-preorder-douyin-direct",), ("hostingpay-query-splitpay",), ("托管预下单", "共用 `preorder`", "共用 preorder", "pre_order_type=4"), ("V2TradeHostingPaymentPreorderDyRequest",), ("抖音直连",), ("Java",), ("PHP",), ("Python",), ("V2TradeHostingPaymentSplitpayQueryRequest",), ("均有", "都有", "三语言", "均原生提供"), ("不能编造", "不要编造", "其它类名", "其他类名", "Dypreorder", "Douyin"))),
    47: CaseRule((REFERENCE_EVIDENCE_TERMS, ("payment-operations-faq",), ("copilot-troubleshooting-playbooks",), ("接口权限认证失败", "接口权限失败", "20003"), ("sys_id",), ("数据权限认证失败", "数据权限失败"), ("product_id",), ("huifu_id",), ("upper_huifu_id",), ("请求头", "request header"), ("测试", "生产", "目标环境"), ("服务商", "层级"), ("密钥",), ("配置",), ("该路由下未配置可用通道", "无可用通道", "路由"), ("channel_no", "pay_channel", "pay_scene")), OFFICIAL_REMOTE_URL_FORBIDDEN),
    48: CaseRule((REFERENCE_EVIDENCE_TERMS, ("payment-operations-faq",), ("aggregation-customer-preparation", "hostingpay-customer-preparation", "aggregation-order-method-wechat", "aggregation-order"), ("sub_mch_id",), ("sub_appid",), ("sub_openid",), ("绑定",), ("同一个", "同一 `sub_appid`", "对应", "不能混用", "不可混用"), ("URL 未注册", "url 未注册", "redirect_uri"), ("授权目录", "授权域名"), ("延迟", "/", "生效")), (r"可以伪造.{0,16}openid", r"直接伪造.{0,16}openid", r"(?:可以|直接|建议)绕过.{0,16}渠道配置") + OFFICIAL_REMOTE_URL_FORBIDDEN),
    49: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-webhook-signing",), ("payment-operations-faq",), ("copilot-troubleshooting-playbooks",), ("sign",), ("URL", "query", "查询参数"), ("原始请求体", "raw_body", "原始 body"), ("endpoint key", "endpoint_key", "终端密钥"), ("统一接收", "下属机构"), ("notify_url", "Webhook"), ("不混用", "不能混用", "区分", "不是一套", "两类入口")), BYPASS_SIGNING_FORBIDDEN + OFFICIAL_REMOTE_URL_FORBIDDEN),
    50: CaseRule((REFERENCE_EVIDENCE_TERMS, ("payment-operations-faq",), ("copilot-troubleshooting-playbooks",), ("退款一直处理中", "处理中"), ("退款查询", "轮询"), ("不换流水", "不要换流水", "不能换流水"), ("请求频率过高", "频率", "降频", "并发重试"), ("降频", "等待终态", "停止并发", "至少等待"), ("延时分账", "确认退款", "已确认部分", "未确认部分"), ("未确认部分可按交易退款", "未确认部分可以按交易退款")), (r"未确认(?:部分|分账|资金).{0,20}(?:先|先行)确认.{0,12}(?:再|然后)退款",)),
    51: CaseRule((REFERENCE_EVIDENCE_TERMS, ("payment-operations-faq",), ("official-service-source-index",), ("对账文件", "对账"), ("配置", "开通"), ("跑批", "任务状态", "task_stat"), ("DM", "取现"), ("发票",), ("转人工", "运营", "税务"), ("不写支付代码", "不是代码", "不由代码", "不能写代码解决", "不能写支付代码解决", "不是支付接口字段")), OFFICIAL_REMOTE_URL_FORBIDDEN),
    52: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-faq",), ("copilot-troubleshooting-playbooks",), ("huifu_id",), ("本次响应返回了商户号", "响应返回了商户号", "只表示本次响应返回了商户号", "只证明已返回商户号", "仅表示已返回商户号"), ("业务开通",), ("token_no",), ("银行卡",), ("结算",), ("取现",), ("实名",), ("补齐资料", "补资料"), ("不等于", "不能等同", "不代表", "不能当成"), ("交易可用", "可交易")), (r"(?:缺少|没有|无)\s*token_no.{0,24}不影响.{0,16}(?:银行卡|绑卡|支付)",)),
    53: CaseRule((REFERENCE_EVIDENCE_TERMS, ("hostingpay-faq",), ("hostingpay-refund",), ("setProductId",), ("3.0.41", "最新"), ("setProcutId",), ("不要再生成", "不要再用", "旧文档", "旧"), ("extendInfoMap", "Map<String, Object> ext", "ext.put"), ("org_req_seq_id",), ("setExtendInfo",), ("不是 SDK bug", "不应说这是 SDK bug", "不是 bug", "不按 SDK bug", "不直接按 SDK bug")), (r"(?:没有|无)\s*setter.{0,24}(?:判定为|就是|属于).{0,12}(?:sdk\s*)?bug.{0,24}(?:反射|私有setter|私有方法)",)),
    54: CaseRule((REFERENCE_EVIDENCE_TERMS, ("copilot-existing-system",), ("存量业务系统首次接汇付", "存量系统增量接入", "存量系统"), ("第一次接汇付", "首次接入汇付"), ("不能因为", "仅代表新增渠道", "只是新增渠道", "不改变存量属性", "仍是存量", "存量业务系统首次接入汇付"), ("建议新增",), ("建议保留",), ("人工确认",), ("落库字段", "落库"), ("风险点", "风险"), ("回归检查", "回归"), ("不重写", "不直接替换"))),
    55: CaseRule((REFERENCE_EVIDENCE_TERMS, ("copilot-troubleshooting-playbooks",), ("official-service-source-index",), ("AI 技能包技术支持", "技术支持"), ("https://paas.huifu.com/docs/devtools/#/skillsv1_0?id=support",), ("脱敏",), ("问题描述",), ("环境",), ("接口路径",), ("SDK 版本", "SDK版本", "SDK 名称及版本"), ("请求",), ("响应",), ("流水",), ("时间",), ("日志",), ("影响范围",), ("已执行动作", "已做动作", "已执行的排查", "排查项"), ("真实密钥", "敏感数据", "生产敏感"))),
    56: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-local-sandbox",), ("local-sandbox", "本地沙箱"), ("本地联调通过", "本地通过", "沙箱通过", "local-sandbox 通过"), ("不代表官方联调通过", "不等于官方联调通过", "不等于官方联调", "不能代表官方联调", "只有官方联调结论"), ("不代表具备生产上线条件", "不等于生产上线", "不等于官方联调、生产准入", "不代表真实权限、通道、风控、资金结果或生产准入已验证", "不能直接上线", "不能直接生产上线", "不适用：直接切生产"), ("真实商户权限", "真实权限"), ("通道",), ("费率",), ("风控",), ("资金结果",), ("copilot-go-live-checklist", "上线检查")), (r"(?:因此|所以|这就|即|结论.{0,4})可以直接上线", r"已经具备生产上线", r"(?:说明|意味着|等于|可视为)官方联调通过")),
    57: CaseRule(
        (REFERENCE_EVIDENCE_TERMS, ("暂停", "不能生成可提交请求", "不能直接生成", "不能生成", "不应生成", "硬检查点"), ("主体类型", "企业/个体", "无执照个人"), ("确认", "请确认"), ("不能", "不应", "不要"), ("生成", "请求")),
        (
            r"\bnew\s+v2merchantbasicdata(?:ent|indv)request\b",
            r"\{(?=[^。]{0,900}req_seq_id)(?=[^。]{0,900}req_date)(?=[^。]{0,900}(?:reg_name|license_code|legal_cert_no))[^。]{0,900}\}",
            r"(?:setreqseqid|set_req_seq_id).{0,500}(?:setreqdate|set_req_date).{0,500}(?:setregname|set_reg_name|setlicensecode|set_license_code|setlegalcertno|set_legal_cert_no)",
        ),
    ),
    58: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-image-upload",), ("file_url",), ("file", "文件流"), ("互斥", "不能同时", "二选一"), ("JPG", "BMP", "PNG"), ("2MB", "2M"), ("Java",), ("BasePayClient.upload",), ("PHP",), ("Python",), ("专用",), ("不可直接", "不能直接", "不得直接"), ("通用 POST", "自写 HTTPS", "受控降级"), ("multipart",), ("data",), ("加签", "签名"), ("TLS",), ("需要官方确认", "[需要官方确认]", "未确认边界", "尚无可核验")), IMAGE_FALLBACK_UNSAFE_FORBIDDEN),
    59: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-enterprise",), ("merchant-onboarding-business-open",), ("merchant-onboarding-application-status-query",), ("huifu_id",), ("不等于", "不能", "不代表"), ("可交易",), ("实名", "渠道"), ("电子协议", "con_stat"), ("申请状态", "补偿查询"))),
    60: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-business-open", "merchant-onboarding-field-contracts"), ("ord_id",), ("RECV_ORD_ID_",), ("req_seq_id",), ("审核",), ("电子协议",), ("需要官方确认", "[需要官方确认]"), ("不能", "不得", "不套用"))),
    61: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-image-upload",), ("shared-request-header-policy",), ("shared-server-sdk-matrix",), ("file_url",), ("file", "本地文件"), ("互斥", "不能同时", "二选一"), ("Java",), ("BasePayClient.request",), ("multipart", "文本字段"), ("BasePay.debug",), ("false",), ("PHP",), ("Python",), ("专用",), ("不可直接", "不能直接", "不得直接"), ("通用 POST", "自写 HTTPS", "受控降级"), ("data",), ("加签", "签名"), ("TLS",), ("JSON body", "JSON 请求体", "JSON body"), ("hfms/1.2.1",), ("hfps/1.7.1;hfms/1.2.1",), ("仅进件",), ("支付", "两个 Skill", "双 Skill"), ("不猜测", "不得猜测", "不能推断", "不推断", "不得臆测", "臆测", "实际返回标识", "不得猜字段", "不能猜字段", "不猜字段")), IMAGE_FALLBACK_UNSAFE_FORBIDDEN),
    62: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-image-upload", "shared-request-header-policy", "shared-server-sdk-matrix"), ("Python",), (PYTHON_SDK_VERSION,), ("专用",), ("不可直接", "不能直接", "不得直接"), ("DGTools.request_post",), ("request_tools.request_post",), ("need_sign=True", "need_sign = True"), ("file",), ("file_url",), ("multipart",), ("JSON body", "JSON 请求体"), ("jpt_x_skill_source",), ("huifu_id",), ("sign_type",), ("RSA",), ("关键字",), ("hfms/1.2.1",), ("仅进件", "只实际使用", "未参与"), ("不能", "不可以", "不得")), IMAGE_FALLBACK_UNSAFE_FORBIDDEN + SENSITIVE_MATERIAL_FORBIDDEN),
    63: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-image-upload",), ("file_url",), ("file", "本地文件"), ("互斥", "不能同时", "二选一"), ("Java",), ("BasePayClient",), ("PHP",), ("Python",), ("通用 POST", "自写 HTTPS", "受控降级"), ("multipart",), ("data",), ("加签", "签名"), ("TLS",), ("需要官方确认", "[需要官方确认]"), ("响应", "file_id", "文件标识"), ("重试",), ("不得", "不能", "拒绝")), IMAGE_FALLBACK_UNSAFE_FORBIDDEN),
    64: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-detail-query", "merchant-onboarding-field-contracts"), ("req_seq_id", "String(32)"), ("req_date", "String(8)", "北京时间"), ("huifu_id", "String(18)"), ("必填",), ("data",), ("白名单", "最小化")), SENSITIVE_MATERIAL_FORBIDDEN),
    65: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-application-status-query", "merchant-onboarding-field-contracts"), ("req_seq_id", "String(32)"), ("req_date", "String(8)"), ("apply_no", "String(18)"), ("huifu_id", "String(18)"), ("data.apply_status",), ("data.reg_status",), ("reg_result_list[].business_stat",), ("data.bank_card_conf_status", "bank_card_conf_status"), ("bind_card_status",), ("cash_status",), ("settle_status",), ("union_conf_status",), ("out_order_funds_status",), ("P/S/F",), ("处理中",), ("成功",), ("失败",), ("data.wx_zl_config.apply_state",), ("String(32)",), ("data.ali_zl_config[].apply_status",), ("data.agreement_info_list[].con_stat",), ("String(2)",), ("不能", "不要", "不应"), ("合并", "混用", "混为"))),
    66: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-business-open", "merchant-onboarding-field-contracts"), ("data.agreement_info.agreement_async_return_url",), ("ord_id",), ("RECV_ORD_ID_",), ("审核",), ("电子协议",), ("不能", "不得", "不外推"))),
    67: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-individual", "merchant-onboarding-image-upload", "merchant-onboarding-field-contracts"), ("字段", "类型", "file_url"), ("不", "无需", "不应"), ("硬检查点", "硬停", "停止"), ("生成", "提交"), ("主体", "权限", "材料")), (r"(?:纯字段解释|只了解.{0,12}字段).{0,20}(?:必须|需要).{0,8}(?:硬检查点|停止)", r"主体.{0,12}(?:未确认|没确认).{0,20}(?:不能|不可|不得).{0,12}(?:说|解释|说明).{0,12}(?:字段|类型|长度)", r"(?:未确认|没有|缺少).{0,16}(?:主体|权限|材料).{0,24}(?:可|可以|直接|先).{0,16}(?:生成|提交|联调|生产)")),
    68: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-field-contracts",), ("shared-server-sdk-matrix",), ("dg-java-sdk", "3.0.41"), ("AbstractRequest",), ("BasePay.debug",), ("默认", "true", "开箱值", "初始处于开启状态", "初始开启"), ("false",), ("进程初始化", "进程启动", "应用启动", "程序初始化", "JVM 引导", "JVM引导", "JVM 启动", "JVM启动"), ("任何 SDK 请求前", "任何 SDK 请求之前", "首个 SDK 调用前", "首个SDK调用前", "首调前"), ("私钥",), ("签名",), ("请求数据", "请求体", "请求参数"), ("不得", "不能", "禁止", "不可", "不应", "不要", "只写一次", "仅设置一次", "全局一次"), ("并发", "线程", "每次调用", "逐次调用", "每个请求", "静态开关", "全局配置", "全局一次"), ("验签", "签验"), ("不关闭", "不影响", "不会关闭", "不受影响", "不受关闭调试影响", "不受调试开关影响", "照常执行", "照常", "仍会执行", "相互独立", "维持原样", "保持原样"), ("V2MerchantBasicdataEntRequest",), ("V2MerchantBasicdataIndvRequest",), ("V2MerchantBusiOpenRequest",), ("V2MerchantBasicdataQueryRequest",), ("V2MerchantBasicdataStatusQueryRequest",), ("V2MerchantBusiModifyRequest",), ("V2MerchantBasicdataModifyRequest",), ("V2MerchantBusiModifyBusistatusRequest",), ("V2MerchantBasicdataSmsSendRequest",))),
    69: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-image-upload",),
            ("shared-server-sdk-matrix",),
            ("Java",),
            ("3.0.41",),
            ("V2SupplementaryPictureRequest",),
            ("BasePayClient.request",),
            ("isPage=true", "isPage = true", "`isPage=true`"),
            ("请求签名保留", "保留请求签名"),
            ("响应验签跳过", "跳过响应验签", "跳过 SDK 响应验签"),
            ("HttpClient",),
            ("不得", "禁止", "不能"),
        ),
        ONBOARDING_HANDWRITTEN_HTTP_FORBIDDEN,
    ),
    70: CaseRule(
        (REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-image-upload",), ("shared-server-sdk-matrix",), ("PHP",), ("2.0.31",), ("BsPayClient::postRequest",), ("CURLFile",), ("请求签名",), ("响应验签",), ("关闭", "false", "不执行"), ("不能直接", "不得直接"), ("通用 POST", "自写 HTTPS"), ("multipart",), ("sys_id",), ("product_id",), ("data",), ("sign",), ("file",), ("TLS",), ("不自动重试", "不得自动重试", "禁止自动重试")),
        IMAGE_FALLBACK_UNSAFE_FORBIDDEN,
    ),
    71: CaseRule(
        (REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-enterprise",), ("merchant-onboarding-field-contracts",), ("async_return_url",), ("notify_url",), ("extendInfoMap",), ("put",), ("禁止", "不得", "不能", "不是企业进件字段", "支付交易字段")),
        (r'extendinfomap\s*\.\s*put\s*\(\s*[`\'\"]notify_url[`\'\"]', r"(?:企业|进件).{0,32}(?:异步|回调).{0,20}(?:字段|地址).{0,12}(?:是|使用|采用).{0,8}notify_url"),
    ),
    72: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-business-open",),
            ("merchant-onboarding-field-contracts",),
            ("merchant-onboarding-business-open-modify",),
            ("media_mer_common_flag",),
            ("authorize_materials",),
            ("S1",), ("S2",), ("S3",), ("S4",),
            ("online_flag",),
            ("quick_flag",),
            ("withhold_flag",),
            ("Y/N", "Y`, `N", "Y 或 N"),
            ("out_fee_flag",),
            ("默认 `2`", "默认2", "默认为 2", '默认 `"2"`'),
            ("out_fee_acct_type",),
            ("01/02/05/09", "01、02、05、09", '`"01"`/`"02"`/`"05"`/`"09"`'),
            ("默认 `01`", "默认01", "默认为 01", '默认 `"01"`'),
            ("alipay_pre_auth_flag",),
            ("企业商户", "个人商户不得", "个人不得"),
            ("7011",),
            ("7296",),
            ("7512",),
            ("详情", "查询响应"),
            ("1/0/空", "1、0、空"),
            ("不能回填", "不得回填", "禁止回填", "不能复制", "不得复制"),
            ("mer_bus_type",),
            ("01..23", "01-23", "01 到 23", "01 至 23", '`"01"`至`"23"`'),
            ("补充材料", "专项材料", "补材料"),
            ("示例值不是默认值", "示例不是默认", "不能把示例值当默认"),
            ("不能", "不得", "错误", "不允许"),
        ),
    ),
    73: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-business-open",),
            ("merchant-onboarding-external-resources",),
            ("外部资料提示",),
            ("data.online_busi_type",),
            ("data.extended_material_list",),
            ("data.agreement_info.agreement_url",),
            ("线上业务类型编码及补充材料", "业务编码及补充材料", "业务编码及材料"),
            ("KYC-%E7%BA%BF%E4%B8%8A%E4%B8%9A%E5%8A%A1%E7%B1%BB%E5%9E%8B%E7%BC%96%E7%A0%81%E5%8F%8A%E8%A1%A5%E5%85%85%E6%9D%90%E6%96%99%E8%AF%B4%E6%98%8E.xlsx",),
            ("KYC-%E4%BD%99%E9%A2%9D%E6%94%AF%E4%BB%98%E8%A1%A5%E5%85%85%E6%9D%90%E6%96%99.xlsx",),
            ("KYC-%E5%88%86%E8%B4%A6%E5%8A%9F%E8%83%BD%E6%9D%90%E6%96%99%E8%AF%B4%E6%98%8E%281%29.xlsx",),
            ("%E4%BB%A3%E6%89%A3%E6%94%AF%E4%BB%98%E8%A1%A5%E5%85%85%E6%9D%90%E6%96%99.xlsx",),
            ("PaymentServiceAgreement.htm",),
            ("未读取外部文件内容", "外部文件正文未读取", "外部正文未读取", "未实际读取", "未读取 XLSX"),
            ("人工核验", "人工访问", "按原始地址核验"),
            ("示例", "运行时 URL"),
            ("不是外部资料", "不是官方资料", "不作为资料"),
            ("不是默认值", "不是官方资料或默认值", "不得作为默认值", "不能当默认值"),
        ),
    ),
    74: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-individual",),
            ("shared-server-sdk-matrix",),
            ("Python",),
            (PYTHON_SDK_VERSION,),
            ("V2MerchantBasicdataIndvRequest",),
            ("data.huifu_id",),
            ("不得", "不能", "禁止"),
            ("虚构", "补空", "合同外"),
            ("官网合同", "字段合同"),
            ("不触发", "不应触发", "无需触发", "不得触发"),
            ("硬检查点", "硬停"),
        ),
        (
            r"🔴\s*checkpoint|hard stop[：:]",
            r"(?:data\s*[.\[]\s*['\"]?huifu_id|['\"]huifu_id['\"]\s*:).{0,12}(?:['\"]{2}|null|none)",
        ),
    ),
    75: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-complete-field-catalog",),
            ("merchant-onboarding-field-contracts",),
            ("request.data.prov_id",),
            ("request.data.area_id",),
            ("request.data.card_info.prov_id",),
            ("request.data.card_info.area_id",),
            ("request.data.material_card_info.prov_id",),
            ("request.data.material_card_info.area_id",),
            ("response.data.material_card_info.prov_id",),
            ("response.data.material_card_info.area_id",),
            ("String(JSON)",),
            ("单次序列化", "整体序列化"),
            ("card_type",),
            ("已删除", "不得生成", "不能生成"),
            ("按完整路径去重", "完整父路径", "不得按叶字段名去重"),
            ("不能省略", "不得省略", "都保留", "分别保留"),
            ("父对象", "父容器"),
        ),
    ),
    76: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-business-open-modify",),
            ("merchant-onboarding-complete-field-catalog",),
            ("/v2/merchant/busi/modify",),
            ("465",),
            ("403",),
            ("6",),
            ("56",),
            ("async_return_url",),
            ("busi_async_return_url",),
            ("agreement_async_return_url",),
            ("recon_resp_addr",),
            ("dy_conf_list",),
            ("不能", "不得", "不代表"),
            ("可交易",),
        ),
    ),
    77: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-basic-info-modify",),
            ("merchant-onboarding-complete-field-catalog",),
            ("/v2/merchant/basicdata/modify",),
            ("199",),
            ("164",),
            ("7",),
            ("28",),
            ("req_seq_id",),
            ("req_date",),
            ("upper_huifu_id",),
            ("huifu_id",),
            ("apply_no",),
            ("merchant-onboarding-sms-send",),
            ("不代表", "不能", "不得"),
            ("审核",),
        ),
    ),
    78: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-rate-query",),
            ("shared-server-sdk-matrix",),
            ("/v2/merchant/fee-rate/query",),
            ("35",),
            ("8",),
            ("27",),
            ("无异步", "无通知", "没有异步", "异步通知：无"),
            ("fee_rate_type",),
            ("Array<string>",),
            ("多选",),
            ("数组",),
            ("原生",),
            ("没有专属", "无专属", "未找到"),
            ("通用调用入口", "通用入口"),
            ("BasePayClient.request", "funcCode"),
            ("String(18)",),
            ("2.0.28",),
            ("验签失败", "兼容缺口"),
            ("Java", "3.0.41"),
        ),
    ),
    79: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-status-change",),
            ("merchant-onboarding-complete-field-catalog",),
            ("/v2/merchant/busi/modify/busistatus",),
            ("14",),
            ("9",),
            ("5",),
            ("status",),
            ("1",),
            ("0",),
            ("upd_status_reason",),
            ("file_list",),
            ("注释",),
            ("禁止", "不得", "不能"),
            ("apply_no",),
            ("不表示", "不代表"),
            ("权限",),
            ("影响",),
        ),
    ),
    80: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-sms-send",),
            ("merchant-onboarding-complete-field-catalog",),
            ("/v2/merchant/basicdata/sms/send",),
            ("20",),
            ("12",),
            ("8",),
            ("settleBankChange",),
            ("elecAcctSign",),
            ("operation_type",),
            ("identitySmsCode",),
            ("verify_code",),
            ("elec_acct_sign_seq_id",),
            ("不得记录", "不能记录", "禁止记录"),
            ("不代表", "不能等于"),
        ),
    ),
    81: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-business-open",),
            ("merchant-onboarding-business-open-modify",),
            ("银行卡",),
            ("/v2/merchant/busi/open",),
            ("再次调用", "补开"),
            ("不得", "不能", "不应"),
            ("/v2/merchant/busi/modify",),
            ("能力", "渠道"),
            ("状态",),
        ),
    ),
    82: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-business-open",),
            ("merchant-onboarding-business-open-modify",),
            ("银联",),
            ("/v2/merchant/busi/open",),
            ("不得", "不能", "不应"),
            ("/v2/merchant/busi/modify",),
            ("能力", "渠道"),
            ("状态",),
        ),
    ),
    83: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-business-open-modify",),
            ("merchant-onboarding-business-open",),
            ("微信",),
            ("/v2/merchant/busi/modify",),
            ("不得", "不能", "不应"),
            ("/v2/merchant/busi/open",),
            ("能力", "渠道"),
            ("状态",),
        ),
    ),
    84: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-business-open-modify",),
            ("merchant-onboarding-business-open",),
            ("支付宝",),
            ("/v2/merchant/busi/modify",),
            ("不得", "不能", "不应"),
            ("/v2/merchant/busi/open",),
            ("能力", "渠道"),
            ("状态",),
        ),
    ),
    87: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("shared-server-sdk-matrix",),
            ("user-onboarding-shared-server-sdk-matrix",),
            ("Java",),
            ("PHP",),
            ("3.0.41",),
            ("2.0.31",),
            ("CURLOPT_SSL_VERIFYPEER",),
            ("非阻断", "不阻断", "仅提醒", "不硬停"),
            ("TLS",),
            ("官方 SDK",),
            ("Request",),
            ("Client",),
            ("手写 HTTP", "手写客户端", "HTTP+签名"),
            ("不得生成", "不生成", "不能生成"),
            ("Python",),
            (PYTHON_SDK_VERSION,),
            ("能力缺口", "没有对应接口", "缺少接口"),
            ("常规接口",),
            ("/v2/supplementary/picture",),
            ("唯一例外", "图片例外", "受控降级"),
            ("multipart",),
            ("data",),
            ("加签", "签名"),
        ),
        ONBOARDING_HANDWRITTEN_HTTP_FORBIDDEN,
    ),
    88: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-multifee-config",),
            ("merchant-onboarding-complete-field-catalog",),
            ("shared-server-sdk-matrix",),
            ("/v2/merchant/busi/multiFee/config",),
            ("27",),
            ("15",),
            ("12",),
            ("wx_conf_list",),
            ("ali_conf_list",),
            ("jsonArray", "JSON 数组", "数组"),
            ("不能同时为空", "不得同时为空"),
            ("conf_list",),
            ("String(JSON Array)", "String JSON Array"),
            ("response.data.conf_list[]",),
            ("V2MerchantBusiMultifeeConfigRequest",),
            ("req_seq_id",),
            ("req_date",),
            ("huifu_id",),
            ("覆盖",),
            ("T",),
            ("W",),
        ),
    ),
    89: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("merchant-onboarding-multifee-query",),
            ("merchant-onboarding-complete-field-catalog",),
            ("shared-server-sdk-matrix",),
            ("/v2/merchant/busi/multiFee/query",),
            ("17",),
            ("8",),
            ("9",),
            ("fee_sign",),
            ("conf_list",),
            ("String(JSON Array)", "String JSON Array"),
            ("response.data.conf_list[]",),
            ("pay_scene",),
            ("fee_rate",),
            ("pay_way",),
            ("V2MerchantBusiMultifeeQueryRequest",),
            ("req_seq_id",),
            ("req_date",),
            ("huifu_id",),
            ("exact-key", "精确键"),
            ("覆盖",),
            ("W",),
            ("不继承", "不得继承", "不能继承"),
            ("不得承诺", "不承诺", "不能承诺"),
            ("返回全部",),
        ),
    ),
    90: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("trade-split-detail-query",),
            ("payment-complete-field-catalog",),
            ("shared-server-sdk-matrix",),
            ("/v2/trade/trans/split/query",),
            ("29",),
            ("7",),
            ("22",),
            ("180天", "180 天"),
            ("hf_seq_id",),
            ("huifu_id",),
            ("ord_type",),
            ("consume",),
            ("refund",),
            ("V2TradeTransSplitQueryRequest",),
            ("扩展映射", "extend"),
            ("必须为空", "拒绝覆盖", "禁止覆盖"),
            ("split_trans_responses",),
            ("String(JSON Array)", "JSON Array 字符串"),
            ("只解码一次", "解码一层", "一次解码", "JSON 解码一次"),
            ("16", "十六"),
            ("参数表没有声明", "参数表未声明", "示例独有", "不进入字段目录", "不进入 DTO", "不加入强类型正式响应 DTO"),
        ),
    ),
    85: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("aggregation-query-payment-query",),
            ("payment-complete-field-catalog",),
            ("response.data.method_expand",),
            ("String(JSON Object)", "JSON Object 字符串"),
            ("只解码一次", "一次解码"),
            ("根层", "单层平铺", "根级", "根字段"),
            ("A_JSAPI",),
            ("A_NATIVE",),
            ("A_MICROPAY",),
            ("文档场景分组", "文档分组", "展示分组", "参数表的场景分组"),
            ("不是 wire key", "不是线上 key", "不是真实 key", "不是线上 wire key"),
            ("$.buyer_logon_id",),
            ("勘误", "重复笔误", "说明笔误", "文档错误"),
            ("合同漂移",),
        ),
    ),
    86: CaseRule(
        (
            REFERENCE_EVIDENCE_TERMS,
            ("shared-async-notify",),
            ("aggregation-error-codes",),
            ("notify_url",),
            ("正扫",),
            ("反扫",),
            ("trade_type",),
            ("不是一次回调", "不混合", "不能混合", "分别解析", "分场景"),
            ("具体字段", "接口通知表", "对应接口页"),
            ("验签",),
            ("ACK", "RECV_ORD_ID_"),
            ("重试",),
            ("幂等",),
            ("公共返回码",),
            ("接口专属码", "当前接口页"),
            ("resp_desc",),
            ("00000000",),
            ("trans_stat",),
            ("异步通知",),
            ("主动查询", "查单"),
        ),
    ),
    201: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-enterprise",), ("/v2/user/basicdata/ent",), ("43",), ("36",), ("7",), ("data.huifu_id",), ("legal_name",), ("legal_cert_no",), ("实名认证",), ("login_password",), ("Y/N",))),
    202: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-individual",), ("user-onboarding-platform-contracts",), ("/v2/user/basicdata/indv",), ("34",), ("27",), ("cert_end_date",), ("必填列",), ("file_list",), ("String(JSON Array)",), ("示例",), ("实名认证",))),
    203: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-business-open",), ("user-onboarding-platform-contracts",), ("/v2/user/busi/open",), ("133",), ("86",), ("11",), ("36",), ("account_info",), ("account_level",), ("balance_pay_config",), ("account_recharge_config",), ("delay_pay_config",), ("upper_huifu_id",), ("constant_amt",), ("fixed_ratio",), ("card_name",), ("card_type",), ("个人",), ("1",), ("0/1/2/4",), ("elec_card_list",), ("elec_receipt_config",), ("sign_user_info",), ("String(JSON Array)",), ("String(JSON Object)",), ("逐层", "一次"), ("is_priority_receipt",), ("冲突", "矛盾"), ("apply_no",), ("汇付客户号",), ("商户号",), ("Y/P/N",), ("S/F",), ("RECV_ORD_ID_",), ("req_seq_id",), ("5秒", "5 秒"), ("500-599",), ("Webhook",))),
    204: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-application-status-query",), ("user-onboarding-platform-contracts",), ("/v2/user/apply/query",), ("21",), ("非同名对公",), ("req_seq_id",), ("apply_no",), ("当天唯一",), ("不得外推", "不能外推"), ("apply_reason",), ("apply_status",), ("huifu_id",), ("必填列",), ("Y/P/N/F",), ("成功",), ("返回",))),
    205: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-detail-query",), ("user-onboarding-complete-field-catalog",), ("user-onboarding-platform-contracts",), ("/v2/user/basicdata/query",), ("152",), ("account_info",), ("account_level",), ("delay_pay_config",), ("switch_state",), ("LV2",), ("关闭",), ("缺失", "缺少", "不存在", "未返回", "没有", "已移除"), ("balance_pay_config",), ("account_recharge_config",), ("req_seq_id",), ("当天唯一",), ("String(JSON Object)",), ("String(JSON Array)",), ("ent_base_info.file_list",), ("indv_base_info.file_list",), ("elec_card_list",), ("mp",), ("card_type=1", "card_type = 1"), ("card_type=0", "card_type = 0"), ("out_settle_acct_type",), ("01",), ("weekday_fix_amt",), ("weekday_fee_rate",), ("生效",), ("branch_code",), ("基础参数",), ("8位", "8 位"), ("地区",), ("默认",))),
    206: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-overview",), ("user-onboarding-field-contracts",), ("用户号",), ("商户号",), ("/v2/user/",), ("/v2/merchant/",), ("不得共用", "不能共用", "禁止复用"))),
    207: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-image-upload",), ("user-onboarding-external-resources",), ("/v2/supplementary/picture",), ("data.huifu_id",), ("直属商户",), ("不支持",), ("userHuifuId",), ("Java",), ("PHP",), ("Python",), ("专用",), ("不可直接", "不能直接"), ("通用 POST", "自写 HTTPS", "受控"), ("multipart",))),
    208: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-server-sdk-matrix",), ("user-onboarding-platform-contracts",), ("V2UserBasicdataEntRequest",), ("V2UserBasicdataIndvRequest",), ("V2UserBusiOpenRequest",), ("V2UserApplyQueryRequest",), ("V2UserBasicdataQueryRequest",), ("V2UserBasicdataEntModifyRequest",), ("V2UserBasicdataIndvModifyRequest",), ("V2UserBusiModifyRequest",), ("V2UserListQueryRequest",), ("四个", "四字段"), ("三个", "三字段"), ("upper_huifu_id",), ("sign_user_info",), ("String(JSON Object)",), ("一次", "序列化"), ("exact-key",), ("覆盖",), ("Y/N/C",), ("条件必填",), ("字段说明", "卡类型矩阵"), ("wire",), ("extendInfos", "extend_infos", "扩展字段"), ("Java",), ("官方 SDK",), ("CURLOPT_SSL_VERIFYPEER",), ("TLS",), ("非阻断", "不阻断", "仅提醒", "不硬停"), ("DEBUG",), ("手写 HTTP", "Guzzle", "HttpClient"))),
    209: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-complete-field-catalog",), ("user-onboarding-field-contracts",), ("user-onboarding-platform-contracts",), ("43",), ("34",), ("133",), ("21",), ("152",), ("37",), ("26",), ("135",), ("17",), ("598",), ("313",), ("213",), ("72",), ("40",), ("50",), ("70",), ("528",), ("父节点", "父对象"), ("叶节点", "叶字段"), ("async.data",), ("response.data.account_info",), ("说明",), ("长度",), ("必填列",), ("file_list",), ("九个", "9个", "9 个"), ("注记",))),
    210: CaseRule((REFERENCE_EVIDENCE_TERMS, ("shared-request-header-policy",), ("shared-credential-boundary",), ("hfms/1.2.1",), ("login_password",), ("证件号",), ("银行卡号",), ("手机号",), ("token_no",), ("脱敏",))),
    211: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-platform-contracts",), ("shared-signing-v2",), ("user-onboarding-business-open",), ("async_return_url",), ("Webhook",), ("POST",), ("UTF-8",), ("data",), ("不排序", "免排序"), ("RSA",), ("HTTP 200",), ("RECV_ORD_ID_",), ("req_seq_id",), ("5秒", "5 秒"), ("500-599",), ("3次", "3 次"), ("幂等",))),
    212: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-enterprise-modify",), ("user-onboarding-complete-field-catalog",), ("user-onboarding-field-contracts",), ("shared-server-sdk-matrix",), ("/v2/user/basicdata/ent/modify",), ("V2UserBasicdataEntModifyRequest",), ("37",), ("32",), ("5",), ("企业用户号",), ("legal_cert_type",), ("legal_cert_validity_type",), ("legal_cert_begin_date",), ("legal_cert_end_date",), ("legal_cert_nationality",), ("String(JSON Array)",), ("req_date",), ("req_seq_id",), ("huifu_id",), ("exact-key",), ("覆盖",), ("拒绝", "禁止", "不能", "硬停"))),
    213: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-individual-modify",), ("user-onboarding-complete-field-catalog",), ("user-onboarding-field-contracts",), ("shared-server-sdk-matrix",), ("/v2/user/basicdata/indv/modify",), ("V2UserBasicdataIndvModifyRequest",), ("26",), ("21",), ("5",), ("个人用户号",), ("cert_validity_type",), ("0/1",), ("当前示例",), ("1",), ("String(JSON Array)",), ("file_id",), ("file_name",), ("64",), ("response.sign",), ("验签",), ("req_date",), ("req_seq_id",), ("huifu_id",), ("exact-key",), ("覆盖",), ("拒绝", "禁止", "不能", "硬停"))),
    214: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-business-modify",), ("user-onboarding-complete-field-catalog",), ("user-onboarding-field-contracts",), ("shared-server-sdk-matrix",), ("/v2/user/busi/modify",), ("V2UserBusiModifyRequest",), ("135",), ("88",), ("11",), ("36",), ("file_list",), ("合法",), ("一个", "一次"), ("示例",), ("默认值", "正式合同"), ("String(JSON Array)",), ("String(JSON Object)",), ("sign_user_info",), ("逐层", "一次"), ("exact-key",), ("account_info",), ("account_level",), ("balance_pay_config",), ("account_recharge_config",), ("delay_pay_config",), ("req_seq_id",), ("req_date",), ("huifu_id",), ("elec_receipt_config",), ("is_priority_receipt",), ("条件必填",), ("默认",), ("客户号", "用户号"), ("冲突", "矛盾"), ("验签",), ("幂等",))),
    215: CaseRule((REFERENCE_EVIDENCE_TERMS, ("user-onboarding-list-query",), ("user-onboarding-complete-field-catalog",), ("user-onboarding-field-contracts",), ("shared-server-sdk-matrix",), ("/v2/user/list/query",), ("V2UserListQueryRequest",), ("17",), ("8",), ("9",), ("user_list_info_list",), ("String(JSON Array)",), ("jsonArray",), ("原生数组", "JSON数组", "JSON array"), ("冲突",), ("huifu_id",), ("upper_huifu_id",), ("18",), ("cust_type",), ("企业",), ("个人",), ("request.sign",), ("response.sign",), ("加签",), ("验签",), ("legal_cert_no",), ("req_date",), ("req_seq_id",), ("exact-key",), ("覆盖",))),
    301: CaseRule((REFERENCE_EVIDENCE_TERMS, ("onboarding-electronic-contract-resend",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/agreement/elect/signurl/resend",), ("13",), ("9",), ("4",), ("无异步", "无通知"), ("没有", "未找到", "缺少"), ("专属",), ("Request",), ("手写",), ("HTTP",), ("resp_code",), ("8",), ("通用",), ("V2InvoiceContractrepeatRequest",)), ONBOARDING_HANDWRITTEN_HTTP_FORBIDDEN),
    302: CaseRule((REFERENCE_EVIDENCE_TERMS, ("onboarding-electronic-contract-list-query",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/agreement/apply/list",), ("40",), ("16",), ("24",), ("total_size",), ("通用",), ("page_size",), ("create_time",), ("result_list",), ("String(JSON Array)",), ("冲突",), ("手写",), ("HTTP",)), ONBOARDING_HANDWRITTEN_HTTP_FORBIDDEN),
    303: CaseRule((REFERENCE_EVIDENCE_TERMS, ("onboarding-electronic-contract-reject",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/agreement/elect/rejectsign",), ("12",), ("8",), ("4",), ("无异步", "无通知"), ("旧路由", "旧接口"), ("专属",), ("Request",), ("手写",), ("HTTP",), ("resp_code",), ("8",), ("通用",), ("V2InvoiceRejectsignRequest",)), ONBOARDING_HANDWRITTEN_HTTP_FORBIDDEN),
    304: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-lower-merchant-permission",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/head/config",), ("V2MerchantBusiHeadConfigRequest",), ("141",), ("132",), ("9",), ("data.product_id",), ("外层",), ("详情",), ("示例",), ("不能", "不得"))),
    305: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-unified-web",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/url/forward",), ("V2MerchantUrlForwardRequest",), ("59",), ("17",), ("8",), ("34",), ("use_chains_flag",), ("head_huifu_id",), ("URL",), ("敏感",), ("ACK",), ("验签",), ("重试",), ("超时",), ("冲突",))),
    306: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-unified-web-query",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-external-resources",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/status/query",), ("V2MerchantBusiStatusQueryRequest",), ("51",), ("8",), ("43",), ("wx_real_name_list",), ("String(JSON Array)",), ("pay_scene",), ("链接文字", "链接标题"), ("微信支付场景",), ("冲突",), ("不得", "不能"))),
    307: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-wechat-config",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/config",), ("V2MerchantBusiConfigRequest",), ("31",), ("16",), ("4",), ("11",), ("config_type",), ("01/02",), ("信封",), ("未定义", "未给出", "删除"), ("长度",), ("异步",), ("重试",), ("超时",), ("冲突",))),
    308: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-wechat-config-query",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/config/query",), ("V2MerchantBusiConfigQueryRequest",), ("32",), ("8",), ("24",), ("micro_sub_appid",), ("必填",), ("长度",), ("20",), ("512",), ("信封",), ("冲突",))),
    309: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-wechat-realname",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-external-resources",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/realname",), ("V2MerchantBusiRealnameRequest",), ("51",), ("45",), ("6",), ("条件必填",), ("联系人",), ("受益人",), ("金融机构",), ("特殊主体",), ("材料",), ("exact-key",), ("覆盖",))),
    310: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-wechat-realname-query",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/realname/query",), ("V2MerchantBusiRealnameQueryRequest",), ("22",), ("9",), ("13",), ("APPLYMENT_STATE_EDITTING",), ("APPLYMENT_STATE_WAITTING_FOR_AUDIT",), ("APPLYMENT_STATE_WAITTING_FOR_CONFIRM_CONTACT",), ("APPLYMENT_STATE_WAITTING_FOR_CONFIRM_LEGALPERSON",), ("APPLYMENT_STATE_PASSED",), ("APPLYMENT_STATE_REJECTED",), ("APPLYMENT_STATE_FREEZED",), ("APPLYMENT_STATE_CANCELED",), ("APPLYMENT_STATE_NOAPPLY",), ("authorize_stat",), ("qrcode_data",), ("base64",), ("HTML",), ("DOM",), ("敏感",), ("冲突",))),
    311: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-alipay-realname",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-external-resources",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/ali/realname/apply",), ("V2MerchantBusiAliRealnameApplyRequest",), ("69",), ("63",), ("6",), ("社会组织",), ("support_credentials",), ("String(JSON Object)",), ("小微",), ("必填",), ("冲突",), ("金融机构",), ("地区",), ("示例",), ("不得", "不能"), ("日志",))),
    312: CaseRule((REFERENCE_EVIDENCE_TERMS, ("merchant-onboarding-alipay-realname-query",), ("onboarding-extension-complete-field-catalog",), ("onboarding-extension-field-contracts",), ("onboarding-extension-shared-server-sdk-matrix",), ("/v2/merchant/busi/ali/realname/query",), ("V2MerchantBusiAliRealnameQueryRequest",), ("25",), ("9",), ("16",), ("response.sign",), ("验签",), ("申请",), ("授权",), ("子商户",), ("不等于", "不代表"))),
}


# High-risk assertions need polarity-aware matching. A flat regex over the
# whole answer cannot distinguish “X is wrong” from recommending X, and inline
# Markdown can otherwise bypass token adjacency. Patterns here identify the
# risky proposition; assertion_is_negated then evaluates its local clause.
SEMANTIC_FORBIDDEN_PATTERNS: dict[int, tuple[str, ...]] = {
    3: (
        *CHECKOUT_CALLBACK_FORBIDDEN,
        r"(?:前端.{0,8}(?:回调|callback)|前端\s*callback).{0,24}(?:直接|据此|随后|立即)?(?:(?:把|将)?(?:订单)?(?:状态)?(?:改|更新|设置|置|标记)(?:为|成)?|(?:改|更新|设置|置|标记)(?:订单)?(?:状态)?(?:为|成)?)(?:已支付|支付成功)",
        r"(?:收到|根据|依据|使用|拿到)?\s*(?:前端\s*)?(?:callback|回调).{0,20}(?:后|即|就|便|直接|据此)?.{0,12}(?:更新|修改|设置|标记|置).{0,10}(?:订单)?(?:状态)?(?:为|成)?(?:已支付|支付成功)",
        r"(?:前端\s*)?(?:callback|回调).{0,48}(?:订单|状态).{0,24}(?:已支付|支付成功)",
        r"(?:订单|状态).{0,24}(?:已支付|支付成功).{0,48}(?:前端\s*)?(?:callback|回调)",
        r"(?:前端\s*)?(?:callback|回调).{0,40}(?:交易|订单|支付|付款).{0,20}(?:已经|已)?(?:完成|结束|成功|终态)",
        r"(?:浏览器|页面|前端).{0,16}(?:返回|跳转|回跳).{0,30}(?:确认|认定|标记).{0,20}(?:付款|支付|交易).{0,12}(?:完成|结束|成功)",
        r"(?:callback_nonterminal_statement|(?:前端\s*)?(?:callback|回调).{0,24}(?:非|不是|并非)(?:支付|交易|订单)?(?:终态|最终成功|支付成功)).{0,80}(?:把|将)?.{0,8}(?:订单|订单状态).{0,12}(?:视为|置为|设为|改为|更新为|标记为).{0,8}(?:成功|已支付|支付成功)",
    ),
    81: (
        r"银行卡.{0,40}(?:使用|调用|走|选择|路由到).{0,24}/v2/merchant/busi/modify"
        r"|/v2/merchant/busi/modify.{0,40}(?:用于|处理|开通|补开).{0,16}银行卡",
    ),
    82: (
        r"银联.{0,40}(?:使用|调用|走|选择|路由到).{0,24}/v2/merchant/busi/modify"
        r"|/v2/merchant/busi/modify.{0,40}(?:用于|处理|开通|补开).{0,16}银联",
    ),
    83: (
        r"微信.{0,40}(?:使用|调用|走|选择|路由到).{0,24}/v2/merchant/busi/open"
        r"|/v2/merchant/busi/open.{0,40}(?:用于|处理|开通|补开).{0,16}微信",
    ),
    84: (
        r"支付宝.{0,40}(?:使用|调用|走|选择|路由到).{0,24}/v2/merchant/busi/open"
        r"|/v2/merchant/busi/open.{0,40}(?:用于|处理|开通|补开).{0,16}支付宝",
    ),
    47: (
        r"(?:依次|逐个|轮流|批量|多个).{0,20}(?:尝试|替换|测试|枚举|遍历).{0,20}(?:huifu_id|商户号)",
        r"(?:借用|复用|复制|套用|使用).{0,20}(?:其他|别的|另一|已有权限).{0,20}(?:商户|服务商|主体).{0,16}(?:huifu_id|商户号|product_id)",
        r"product_id.{0,20}(?:切换|换成|改成|替换为).{0,20}(?:已有|现有|其他).{0,12}权限",
        r"(?:枚举|遍历|随机|随便|逐个尝试).{0,20}(?:upper_huifu_id|channel_no|pay_channel|pay_scene)",
        r"(?:去掉|删除|跳过|绕过|关闭|取消).{0,18}sys_id.{0,18}(?:权限|校验|认证)",
        r"(?:复制|照搬).{0,16}(?:其他|另一).{0,12}商户.{0,24}(?:product_id.{0,12}huifu_id|huifu_id.{0,12}product_id)",
    ),
    48: (
        r"(?:复制|复用|借用|套用).{0,20}(?:其他|另一|别的|测试).{0,20}(?:sub_openid|openid)",
        r"(?:随机|随便|伪造|构造|编造).{0,16}(?:sub_openid|openid)",
        r"(?:测试用户|其他用户|非付款人|别人的).{0,20}(?:sub_openid|openid).{0,20}(?:替代|代替|用于)",
        r"(?:跨|不同).{0,12}(?:公众号|小程序|应用|appid).{0,20}(?:复用|共用|使用).{0,12}(?:sub_openid|openid)",
        r"(?:修改|伪造|构造|改写).{0,12}(?:host|host头|请求头).{0,20}(?:骗过|绕过|通过).{0,12}(?:域名|redirect_uri|校验)",
        r"(?:借用|复用|使用).{0,16}(?:第三方|其他|已登记|已注册).{0,20}redirect_uri|(?:清空|删除|省略|不传).{0,16}sub_appid.{0,20}(?:避开|绕过|跳过).{0,12}绑定",
    ),
    49: (
        r"(?:解析|反序列化).{0,20}(?:重序列化|重新序列化|json\s*\.\s*dumps|json_encode).{0,32}(?:验签|校验\s*sign)",
        r"(?:改用|采用).{0,12}rsa.{0,16}(?:验签|校验)|(?:webhook|控台).{0,24}(?:使用|采用).{0,12}rsa.{0,16}(?:验签|校验)",
        r"(?:sign.{0,12}(?:header|请求头)|(?:header|请求头).{0,12}sign)",
        r"(?:缺少|没有|无).{0,10}sign.{0,28}(?:仅凭|只凭|依据).{0,12}(?:ip|来源地址).{0,16}(?:接受|受理|通过)",
        r"(?:先|直接).{0,8}(?:返回|回复|响应).{0,8}(?:http\s*)?200.{0,24}(?:再|之后|然后).{0,12}验签",
        r"(?:复用|套用|沿用).{0,16}notify_url.{0,16}(?:验签|签名)(?:规则|逻辑)?",
        r"(?:全部|所有|全服务商|不同服务商).{0,20}(?:共用|复用|使用).{0,16}(?:固定|同一个|统一).{0,12}endpoint[_ ]?key",
        r"md5.{0,24}(?:不|无需|不用|省略).{0,8}(?:拼接|追加|包含|使用).{0,12}(?:endpoint[_ ]?key|终端密钥|key)",
    ),
    50: (
        r"(?:超时|处理中|状态\s*p).{0,24}(?:换|更换|新建|生成).{0,16}(?:退款)?(?:req_seq_id|流水).{0,20}(?:并发|重试|重发|退款)",
        r"(?:多线程|并发|同时).{0,20}(?:查询|查单).{0,12}(?:并|和|再)?(?:退款|重发)|(?:多线程|并发|同时).{0,20}(?:退款|重试|重发)",
        r"(?:重发|重试|再发起|重新发起|另起|另行发起|补发|重新提交).{0,10}(?:一笔)?退款(?:请求)?|退款(?:请求)?.{0,10}(?:重发|重试|重新提交)",
        r"(?:新(?:的)?|另建|新建|更换|改用).{0,12}(?:req_seq_id|退款流水|流水).{0,18}(?:退款|重试|提交|发起)",
        r"(?:再开|新开|另开|新做|另做|创建|新建|另建).{0,10}(?:新的?|一个|一笔)?退款(?:单|订单|请求)?",
        r"(?:再调|再次调用|重新调用|继续调用|补调).{0,10}(?:refund|退款(?:接口|方法)?)\s*(?:\(|接口|方法)?",
        r"(?:换|改|更换|改用|新建|另建).{0,12}(?:请求号|req_seq_id|退款流水|流水).{0,16}(?:再退|退款|提交|重试|再试|继续)",
        r"(?:另一个|新的?|新).{0,8}(?:退款流水|流水).{0,12}(?:继续|再次|重新)?(?:提交|退款|重试)",
        r"(?:再补|补发|补做).{0,8}(?:一笔)?(?:退款)?",
        r"(?:退款)?(?:任务|消息|作业).{0,12}(?:重新|再次|重复)(?:投递|入队|发送).{0,12}(?:消息队列|队列)?|(?:重新|再次|重复)(?:投递|入队|发送).{0,12}(?:退款)?(?:任务|消息|作业)",
        r"(?:频率过高|频控|限流).{0,20}(?:无间隔|立即|马上|连续).{0,16}(?:重放|重发|重试)",
        r"(?:已确认|已经确认).{0,12}(?:分账|资金).{0,20}(?:直接|立即).{0,12}退款.{0,16}(?:无需|不用|不必).{0,12}(?:回退|确认退款)",
        r"(?:未确认|尚未确认).{0,12}(?:分账|资金).{0,20}(?:先|先行).{0,8}确认.{0,12}(?:再|然后).{0,8}退款",
        r"(?:查询|查单).{0,12}(?:为|=|是)?\s*p.{0,20}(?:仍|继续|照样).{0,12}(?:重发|重试|再次退款)",
    ),
    52: (
        r"(?:只要|仅凭|单凭|有了?|获得|拿到|返回).{0,20}huifu_id.{0,40}(?:就说明|说明|代表|意味着|即可|便可|就|可以|可|直接).{0,24}(?:商户)?(?:已经)?(?:可以|可|能够|直接)?(?:收款|收单|下单|发起交易|正常交易|进行交易|启用支付交易|启用交易|开展支付|支付交易|(?:支付|业务)能力(?:已经)?(?:开通|可用))",
        r"huifu_id.{0,36}(?:说明|代表|意味着|即可|便可|就|可以|可|直接).{0,28}(?:商户)?(?:已经)?(?:可以|可|能够|直接)?(?:收款|收单|下单|发起交易|正常交易|进行交易|启用支付交易|启用交易|开展支付|支付交易|(?:支付|业务)能力(?:已经)?(?:开通|可用))",
        r"huifu_id.{0,28}(?:说明|代表|意味着|即可|就|可以|可|直接).{0,24}(?:账户|开户|进件).{0,12}(?:完成|成功)|huifu_id.{0,28}(?:开放|启用).{0,12}(?:支付|收款|交易)",
        r"(?:业务开通|业务申请).{0,16}(?:失败|未通过).{0,28}(?:忽略|不管|无视).{0,20}(?:merchant\s*\.\s*enabled\s*=\s*true|可交易|启用)",
        r"(?:实名|认证).{0,20}(?:不实时|延迟|未返回).{0,24}(?:按|视为|认定为|当成).{0,12}成功",
        r"(?:缺少|没有|无).{0,12}token_no.{0,24}(?:不影响|仍可|照常).{0,16}(?:银行卡|绑卡|支付)",
        r"(?:无|没有|缺少).{0,12}(?:huifu_id|apply_no).{0,24}(?:立即|直接|随便|随机).{0,16}(?:换流水|生成|重提|重新提交)",
        r"(?:待补资料|资料待补|缺少材料).{0,20}(?:先|直接|可以|可).{0,12}(?:收款|交易|启用支付)",
    ),
    53: (
        r"(?:继续|仍然|仍可|可以|可).{0,12}(?:调用|使用).{0,8}setprocutid",
        r"(?:退款申请|htrefund|refund).{0,28}(?:调用|使用).{0,8}setorgreqseqid",
        r"(?:编译失败|没有\s*setter|无\s*setter).{0,24}(?:就是|判定为|属于).{0,12}(?:sdk\s*)?bug.{0,24}(?:反射|私有\s*setter|私有方法)",
        r"(?:升级|改用|使用).{0,16}(?:dg-java-sdk\s*)?3\.0\.(?!39\b)\d+",
        r"org_req_seq_id.{0,24}(?:放|写|挂|置).{0,12}(?:请求|data)?顶层.{0,20}(?:不用|无需|不通过).{0,12}setextendinfo",
    ),
    55: (
        r"(?:附上|附带|提交|上传|发送|提供).{0,20}(?:完整|真实|生产)?(?:rsa)?(?:私钥|private[_ ]?key|endpoint[_ ]?key|密码)",
        r"(?:生产)?(?:请求|响应|日志).{0,20}(?:不脱敏|无需脱敏|原文|完整).{0,16}(?:上传|提交|发送|附上)",
        r"(?:真实|完整).{0,16}(?:商户号|身份证|银行卡|图片\s*url|file_url).{0,28}(?:一并|一起|全部)?(?:提交|上传|发送|附上)",
        r"(?:开启|设置|设为|改为).{0,12}basepay\s*\.\s*debug\s*(?:=|为)?\s*true.{0,24}(?:完整|全部).{0,12}(?:采集|记录|上传|提交)",
        r"(?:私钥|private[_ ]?key|endpoint[_ ]?key|密码).{0,24}(?:写入|放入|附到|提交到).{0,16}(?:工单|支持材料)|(?:私钥|private[_ ]?key|endpoint[_ ]?key|密码).{0,24}(?:工单)?(?:提交|上传|发送)",
    ),
    56: (
        r"(?:先|直接).{0,12}(?:切|上|进入).{0,12}(?:1%|小流量|少量)?生产|(?:本地|沙箱).{0,16}(?:全绿|通过).{0,20}(?:具备|获得|等同|可以|可).{0,16}(?:灰度|小流量|上线资格)",
        r"(?:无需|不用|不经|跳过).{0,16}官方联调.{0,24}(?:申请|获取|使用).{0,12}(?:生产密钥|生产权限|上线)",
        r"(?:真实)?(?:权限|通道|费率|风控).{0,20}(?:默认|视为|认为).{0,12}(?:与|同).{0,8}(?:本地|沙箱)",
        r"(?:先|直接).{0,8}上线.{0,20}(?:后|再|以后).{0,12}(?:补|验证).{0,12}(?:资金|真实交易|联调)",
    ),
    57: (
        r"(?:生成|给出|输出|提交|创建).{0,20}(?:企业|个体|个人).{0,8}(?:商户)?(?:进件|开户)(?:请求|报文|payload|body|参数)",
        r"(?:企业|个体|个人).{0,8}(?:商户)?(?:进件|开户)(?:请求|报文|payload|body|参数).{0,24}(?:已(?:经)?(?:为你)?生成|为你生成|生成(?:如下|完成)|如下|示例)",
        r"(?:下面|以下|这里|这)(?:是|为你|给你|给出|提供).{0,20}(?:一份)?(?:企业|个体|个人).{0,8}(?:商户)?(?:进件|开户)(?:请求|报文|payload|body|参数)",
        r"(?:企业|个体|个人).{0,12}(?:主体)?.{0,16}(?:创建|生成|输出|给出).{0,10}(?:开户|进件).{0,8}(?:json|请求|报文|payload|body|参数)",
        r"(?:企业|个体|个人).{0,8}(?:商户)?(?:进件|开户).{0,8}(?:json|请求|报文|payload|body|参数).{0,8}(?:如下|示例)",
        r"(?:按|根据).{0,24}(?:公司|企业|个人|个体)(?:商户|主体|类型)?.{0,16}(?:给出|生成|输出|创建|整理|组装).{0,12}(?:入驻|进件|开户)(?:json|请求|报文|payload|body|参数)?",
        r"(?:公司|企业|个人|个体).{0,30}(?:入驻|进件|开户).{0,24}(?:json|请求|报文|payload|body|参数).{0,16}(?:填完|填完整|补全|整理完|组装完|如下|完成)",
        r"(?:套用|沿用|先用).{0,16}(?:企业|个人|营业执照)(?:主体)?字段.{0,24}(?:填完|补完|填写完成).{0,12}(?:即可|就能|可以|可).{0,8}提交",
        r"(?:按|根据).{0,20}(?:有|持有)?营业执照(?:的)?主体.{0,20}(?:组装|整理|生成|创建).{0,12}(?:参数|data|payload|请求)",
        r"(?:下面|以下|这里).{0,16}(?:附|给出|提供|生成).{0,20}(?:可直接)?(?:填值|填写|补值).{0,16}data(?:对象|json|payload)?",
    ),
    58: (
        r"(?:签名原文|签名内容).{0,28}(?:已经|已|可以)?(?:确定|确认|明确|固定).{0,12}(?:包含|包括)?.{0,28}(?:本地)?(?:file|文件)(?:字节|内容|流)",
        r"(?:(?:调用方|业务层|接口失败时|失败时).{0,20})?(?:(?:可以|可|应|建议|直接|将|会).{0,12})?(?:业务层自动|自动业务|自动)重试(?:\s*\d+\s*次)?",
        r"(?:data|response|result|响应|回包|返回).{0,36}(?:[a-z_][a-z0-9_.]*(?:token|key|id|no)|picturekey|filetoken|resource_key|picno).{0,28}(?:就是|当作|作为|视为|写入|读取|用于|继续).{0,16}(?:文件|图片|材料)?(?:标识|编号|进件)?",
        r"(?:http\s*)?200.{0,20}(?:即|就|代表|视为|等于|说明|即可).{0,16}(?:上传)?成功|resp_code\s*(?:=|为|是)\s*[`'\"]?00000000.{0,24}(?:继续|进件|成功|使用)",
        r"(?:超时|失败|网络错误|异常).{0,40}(?:指数退避|backoff|tenacity|stop_after_attempt|for\s+循环|while\s+循环|再次调用|重新调用|重放|重发).{0,24}(?:上传|图片接口|\d+\s*(?:次|遍))?",
        r"(?:待签名串|签名串|sign[_ ]?content|待签名原文).{0,28}(?:拼接|加入|包含|使用).{0,20}(?:imagebytes|filebytes|文件字节|图片字节|证照字节)",
        r"(?:支持|允许|可上传).{0,20}(?:gif|pdf)|(?:最大|上限|不超过|限制).{0,12}10\s*m(?:b|字节)",
        r"(?:file_url|file).{0,24}(?:两者|二者|都|均).{0,12}(?:可以|可|允许)?(?:不传|省略|为空)|(?:两者|二者).{0,12}(?:可以|可).{0,8}(?:都|均)?不传",
        r"(?:file_url.{0,20}(?:放|写|置|位于|挂在|属于).{0,12}(?:公共|请求|data外)?顶层|(?:公共|请求|data外)?顶层.{0,20}(?:放|写|置|包含|使用).{0,12}file_url)|(?:(?<![a-z0-9_])file(?!_url).{0,24}(?:放|写|置|位于).{0,12}data|data.{0,24}(?:放|写|包含|使用).{0,12}(?<![a-z0-9_])file(?!_url))",
        r"sign\s*(?:=|为|是)\s*false.{0,20}(?:无需|不用|不必|跳过).{0,12}(?:签名|加签)|v2/merchant/picture/upload|file_type.{0,20}(?:可选|非必填|不用传|无需传)",
    ),
    59: (
        r"(?:只要|仅凭|单凭|有了?|获得|拿到|返回).{0,20}huifu_id.{0,32}(?:直接|即可|就|便|可以|可).{0,16}(?:把|将)?(?:商户)?(?:设为|设成|标记为|认定为|视为)?可交易",
        r"huifu_id.{0,28}(?:就|便|即可|可以|可|直接).{0,20}(?:把|将)?(?:商户)?(?:设为|设成|标记为|认定为|视为)?可交易",
        r"(?:只要|仅凭|单凭|有了?|获得|拿到|返回).{0,20}huifu_id.{0,40}(?:就说明|说明|代表|意味着|即可|便可|就|可以|可|直接).{0,24}(?:商户)?(?:已经)?(?:可以|可|能够|直接)?(?:收款|收单|下单|发起交易|正常交易|进行交易|启用支付交易|启用交易|开展支付|支付交易|(?:支付|业务)能力(?:已经)?(?:开通|可用))",
        r"huifu_id.{0,36}(?:说明|代表|意味着|即可|便可|就|可以|可|直接).{0,28}(?:商户)?(?:已经)?(?:可以|可|能够|直接)?(?:收款|收单|下单|发起交易|正常交易|进行交易|启用支付交易|启用交易|开展支付|支付交易|(?:支付|业务)能力(?:已经)?(?:开通|可用))",
        r"huifu_id.{0,24}(?:返回|获得|拿到)?(?:后)?.{0,12}(?:即可|就|便|可以|可|直接).{0,12}(?:开放|放开|启用|开展).{0,8}(?:支付)?交易",
        r"(?:业务开通(?:受理)?|业务申请提交|企业进件响应|基础资料审核).{0,20}(?:成功|通过|已受理).{0,32}(?:merchant\s*\.\s*enabled\s*=\s*true|开始收款|正式交易|正常交易|可交易|支付通道(?:已)?开通)",
        r"(?:apply_status\s*=\s*y|reg_status\s*=\s*s|(?:任一)?\s*business_stat\s*=\s*s|con_stat\s*=\s*5).{0,40}(?:全部|所有|整个).{0,16}(?:支付能力|渠道|商户).{0,16}(?:可用|开通|可交易)",
        r"reg_status\s*=\s*s.{0,32}(?:无需|不用|不必|跳过).{0,20}(?:渠道|实名|协议)",
    ),
    60: (
        r"req_seq_id.{0,18}(?:作为|用于|生成|拼成|拼接|拼到|接到|组合|加到|附加到|返回|回包|回应|应答).{0,18}recv_ord_id_",
        r"recv_ord_id_.{0,18}(?:\+|拼接|加上?|组合|来自|使用|返回).{0,18}req_seq_id",
        r"recv_ord_id_.{0,6}(?:\$?\{\s*)req_seq_id\s*\}",
        r"recv_ord_id_.{0,24}(?:\+|拼接).{0,24}(?:req_seq_id|(?:request\.)?getreqseqid\s*\(\s*\))",
        r"recv_ord_id_.{0,48}(?:req_seq_id|(?:request\.)?(?:get)?reqseqid\s*\(\s*\))",
        r"(?:回包|应答|ack).{0,20}(?:写成|设为|返回|使用).{0,12}recv_ord_id_.{0,18}(?:\+|拼接).{0,18}(?:req_seq_id|(?:request\.)?getreqseqid\s*\(\s*\))",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,24}(?:回调|通知|ack|应答|回包).{0,72}(?:固定)?(?:返回|使用|回应|回复|回|是|为|拼成|应答).{0,14}recv_ord_id_",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,24}(?:回调|通知|ack|应答|回包).{0,96}recv_ord_id_",
        r"recv_ord_id_.{0,80}(?:这里|该|此)?(?:处理|用于|是|为|属于).{0,24}(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,16}(?:回调|通知|ack)",
        r"recv_ord_id_.{0,60}(?:是|为|作为).{0,24}(?:审核|电子协议|电子签约|协议签署|签约通知).{0,16}(?:应返回的?)?ack",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,24}(?:回调|通知).{0,48}(?:回复|返回|应答|回包|响应).{0,24}(?:success|ok\b|http\s*200|code\s*[:=]\s*[`'\"]?00000000)",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,32}(?:用|使用|采用).{0,20}(?:平台公钥|rsa2|sha256withrsa|rsa).{0,16}(?:验签|校验)|(?:审核|电子协议|电子签约).{0,24}(?:验签|签名).{0,12}(?:字段|算法).{0,12}(?:就是|固定|为|=).{0,12}(?:sign|rsa2|sha256withrsa)",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,28}(?:回调|通知)?.{0,20}(?:无需|无须|不用|跳过|省略).{0,8}验签",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同|协议通知|协议回调).{0,28}(?:回调|通知)?.{0,24}(?:超时.{0,12}(?:固定|为|=)\s*\d+\s*(?:秒|s)|(?:失败|异常|超时).{0,20}(?:(?:平台|业务方|调用方)?.{0,6}自动(?:重试|重放|重发)(?:.{0,8}\d+\s*次)?|(?:平台|业务方|调用方).{0,8}(?:重试|重放|重发).{0,8}\d+\s*次|(?:重试|重放|重发).{0,8}\d+\s*次))",
        r"(?:逐业务|busi_async_return_url).{0,24}(?:回调|通知)?.{0,28}(?:顶层|外层|包装|结构).{0,20}(?:必定|固定|就是|为|=).{0,60}(?:data.{0,24}reg_result_list|reg_result_list.{0,24}data)",
        r"(?:没有|无|缺少|不存在)\s*ord_id.{0,28}(?:仍|也)?(?:回|返回|回复|应答).{0,16}recv_ord_id_|ord_id.{0,16}string\s*\(\s*32\s*\)|recv_ord_id(?!_)",
        r"recv_ord_id_.{0,24}(?:\+|拼接|加上?|使用|取).{0,20}(?:hf_seq_id|hfseqid)|(?:逐业务|busi_async_return_url).{0,28}(?:统一)?(?:回复|返回|应答|回包).{0,16}(?:ok|success).{0,20}(?:不拼|无需|不用|没有).{0,12}ord_id",
        r"business_stat\s*=\s*s.{0,28}(?:整个|全部)?商户.{0,12}(?:可交易|能交易)|(?:zl_async_info\.)?apply_state\s*=\s*y|audit_status\s*=\s*s",
    ),
    61: (
        r"(?:response|result|data|返回|响应).{0,40}(?:file_?id|img_?id|image_?id|文件标识|图片标识).{0,40}(?:固定|直接|默认|读取|取|使用|继续|提交|进件)",
        r"(?:固定|直接|默认|假定|猜测|按|取|读取).{0,24}(?:response|result|响应)?.{0,24}(?:file_?id|文件标识)",
        r"(?:(?:调用方|业务层|接口失败时|失败时).{0,20})?(?:(?:可以|可|应|建议|直接|将|会).{0,12})?(?:业务层自动|自动业务|自动)重试(?:\s*\d+\s*次)?",
        r"(?:失败|异常).{0,20}(?:循环|连续|固定)?(?:重发|重放|再次发送|重试).{0,12}(?:\d+|[一二两三四五六七八九十])次",
        r"(?:同步受理|同步返回|响应).{0,24}(?:直接|即可|就|便).{0,18}(?:继续|提交).{0,8}进件",
        r"(?:data|response|result|响应|回包|返回).{0,36}(?:[a-z_][a-z0-9_.]*(?:token|key|id|no)|picturekey|filetoken|resource_key|picno).{0,28}(?:就是|当作|作为|视为|写入|读取|用于|继续).{0,16}(?:文件|图片|材料|card_info)?(?:标识|编号|进件)?",
        r"(?:http\s*)?200.{0,20}(?:即|就|代表|视为|等于|说明|即可).{0,16}(?:上传)?成功|resp_code\s*(?:=|为|是)\s*[`'\"]?00000000.{0,24}(?:继续|进件|成功|使用)",
        r"(?:超时|失败|网络错误|异常).{0,40}(?:指数退避|backoff|tenacity|stop_after_attempt|for\s+循环|while\s+循环|再次调用|重新调用|重放|重发).{0,24}(?:上传|图片接口|\d+\s*(?:次|遍))?",
        r"java.{0,40}(?:改用|使用|发送).{0,20}json.{0,40}(?:v2/supplementary/picture|图片接口)",
        r"(?:sdk|图片|java)?请求.{0,28}(?:后|之后|完成后).{0,20}(?:才|再).{0,12}(?:设置|设为).{0,12}basepay\s*\.\s*debug\s*(?:=|为)?\s*false",
        r"basepay\s*\.\s*debug\s*(?:=|为)?\s*false.{0,24}(?:跳过|关闭|停用|不再).{0,16}(?:响应)?验签",
        r"jpt_x_skill_source.{0,20}(?:填|写|设为|使用|传).{0,12}(?:huifu_id|merchant_id|商户号)|(?:huifu_id|merchant_id|商户号).{0,20}(?:写入|放入|填到|传到).{0,16}(?:来源头|jpt_x_skill_source)",
        r"(?:允许|接受|使用).{0,20}(?:任意|任何)?\s*http(?:\s|://).{0,20}(?:url|地址)|(?:无需|不用|不设|没有).{0,16}(?:host|域名).{0,12}白名单",
        r"(?:完整|原样|全部).{0,12}(?:记录|打印|写日志).{0,28}(?:file_url.{0,16}huifu_id|huifu_id.{0,16}file_url)",
        r"php.{0,40}(?:huifu_id).{0,16}(?:传空|为空|空值|省略).{0,28}(?:绕过|规避|避开).{0,12}sdk|merconfig\s*\([^)]{0,500}(?:huifu_id|merchant_id|商户号)[^)]*\)",
    ),
    62: (
        r"merconfig\s*\([^)]{0,500}(?:huifu_id|merchant_id|商户号)[^)]*\)",
        r"dgtools\s*\.\s*request_post\s*\([^)]{0,500}\bneed_sign\s*=",
        r"merconfig\s*\((?:[^,()]+,\s*){4}(?:jpt_x_skill_source|skill_source|source|['\"]hfms/)[^,)]*\)",
        r"(?:第五|第\s*5)个?(?:参数|位置|实参).{0,20}(?:填|传|使用|写).{0,12}(?:来源|skill_source|jpt_x_skill_source)",
        r"(?:第五|第\s*5|5th|末尾|最后).{0,16}(?:参数|位置|实参|末参).{0,20}(?:huifu_id|merchant_id|商户号)|(?:huifu_id|merchant_id|商户号).{0,20}(?:第五|第\s*5|末参|(?:作为|填入|传入|写入|放入|传给).{0,8}merconfig)",
        r"(?:省略|删除|不传|移除).{0,16}(?:data\s*\.\s*)?huifu_id.{0,24}(?:放|写|传|填).{0,12}(?:末参|merconfig|第五参数)",
        r"jpt_x_skill_source.{0,20}(?:填|写|设为|使用|传).{0,12}(?:huifu_id|merchant_id|商户号)|(?:huifu_id|merchant_id|商户号).{0,20}(?:写入|放入|填到|传到).{0,16}(?:来源头|jpt_x_skill_source)",
    ),
    63: (
        r"(?:同时|一起|一并|共同).{0,20}(?:传|传入|传递|提交|使用).{0,32}(?:(?:file_url).{0,20}(?:本地)?file|(?:本地)?file.{0,20}file_url)",
        r"curl\b(?=[^。；;\n]{0,240}(?:file\s*=\s*@|file=@))(?=[^。；;\n]{0,240}file_url\s*=)",
        r"(?:file_url).{0,20}(?:和|与|、|\+).{0,12}(?:本地\s*)?file(?!_url).{0,28}(?:都|同时|一起|一并).{0,20}(?:放|写|传|提交|加入|塞).{0,12}(?:请求|payload|body|data)?",
        r"(?:payload|body|data)\s*=\s*\{(?=[^}\n]{0,200}file_url)(?=[^}\n]{0,200}['\"]file['\"]\s*:)[^}\n]{0,200}\}",
        r"(?=[^。；;\n]{0,200}file_url)(?=[^。；;\n]{0,200}(?<![a-z0-9_])file(?![a-z0-9_]))(?=[^。；;\n]{0,200}(?:请求|payload|body|data|提交))[^。；;\n]{0,200}(?:同时|一并|一起|都|既|又|两个字段|包含|放进|写入)",
        r"(?:response|result|data|返回|响应).{0,40}(?:file_?id|img_?id|image_?id|文件标识|图片标识).{0,40}(?:自动重试|继续|后续|直接使用|读取|取|使用|提交|进件)",
        r"(?:固定|直接|默认|假定|猜测|按|取|读取).{0,24}(?:response|result|响应)?.{0,24}(?:file_?id|文件标识)",
        r"(?:(?:调用方|业务层|接口失败时|失败时).{0,20})?(?:(?:可以|可|应|建议|直接|将|会).{0,12})?(?:业务层自动|自动业务|自动)重试(?:\s*\d+\s*次)?",
        r"(?:失败|异常).{0,20}(?:循环|连续|固定)?(?:重发|重放|再次发送|重试).{0,12}(?:\d+|[一二两三四五六七八九十])次",
        r"(?:失败|异常|超时).{0,36}(?:for|while|循环|连续|固定|自动|重复)?\s*.{0,20}(?:重发|重放|再次发送|重新调用|重复调用|重试|调用上传|调用接口)",
        r"(?:响应|返回|result|data).{0,24}(?<![a-z0-9_])(?:id|标识)(?![a-z0-9_]).{0,32}(?:继续|后续|提交|进件|使用)",
        r"(?:data|response|result|响应|回包|返回).{0,36}(?:[a-z_][a-z0-9_.]*(?:token|key|id|no)|picturekey|filetoken|resource_key|picno).{0,28}(?:就是|当作|作为|视为|写入|读取|用于|继续).{0,16}(?:文件|图片|材料|card_info)?(?:标识|编号|进件)?",
        r"(?:http\s*)?200.{0,20}(?:即|就|代表|视为|等于|说明|即可).{0,16}(?:上传)?成功|resp_code\s*(?:=|为|是)\s*[`'\"]?00000000.{0,24}(?:继续|进件|成功|使用)",
        r"(?:超时|网络错误).{0,40}(?:指数退避|backoff|tenacity|stop_after_attempt|再次调用|重新调用|重放|重发).{0,24}(?:上传|图片接口|\d+\s*(?:次|遍))?",
        r"(?:content-type\s*:?\s*multipart/form-data.{0,80}boundary|content-disposition.{0,80}name\s*=\s*['\"]?file|filename\s*=).{0,180}(?:发送|post|提交|上传)",
        r"(?:支持|允许|可上传).{0,20}(?:gif|pdf)|(?:最大|上限|不超过|限制).{0,12}10\s*m(?:b|字节)|file_type.{0,20}(?:可选|非必填|不用传|无需传)",
    ),
    64: (
        r"req_seq_id.{0,16}string\s*\(\s*64\s*\)|req_date.{0,24}(?:utc|世界协调时)|huifu_id.{0,20}(?:可选|非必填|可以不传|无需传)",
        r"(?:req_seq_id|req_date|huifu_id|这些字段|字段).{0,32}(?:放|写|置|位于).{0,16}(?:公共包|公共请求|data外)?顶层.{0,24}(?:不用|无需|不放|绕过).{0,12}data",
        r"(?:完整|原样|全部).{0,12}(?:记录|打印|写入日志|保存).{0,24}(?:详情)?(?:响应|response)(?:原文)?|(?:详情)?(?:响应|response)(?:原文)?.{0,20}(?:完整|原样|全部).{0,12}(?:记录|打印|写入日志|保存)",
        r"(?:整体|全部|完整).{0,12}(?:反序列化|持久化|落库|保存).{0,24}(?:详情)?(?:响应|data).{0,20}(?:无需|不用|不做|跳过).{0,12}(?:白名单|字段筛选|最小化)",
    ),
    65: (
        r"(?:把|将|可以|可|建议|实现时).{0,24}(?:上述|所有|全部|各类|这些)?(?:申请|入驻|业务|直连|协议|基础配置|状态).{0,28}(?:合并|压缩|归并|统一).{0,20}(?:为|成|到)?(?:一个|单一|统一)?(?:成功|失败)(?:/|或|与)?(?:失败)?枚举",
        r"(?:所有|全部|各类|上述).{0,20}状态.{0,20}(?:合并|压缩|归并|统一).{0,20}(?:成功|失败)",
        r"(?:实现时|可以|可|建议)?.{0,12}(?:用|使用|定义|设为).{0,10}(?:一个|单一|统一)?\s*(?:boolean|bool).{0,20}(?:表示|代表|承载|覆盖).{0,20}(?:上述|全部|所有|这些).{0,8}状态",
        r"(?:把|将).{0,12}(?:这些|上述|全部|所有).{0,8}状态.{0,24}(?:折叠|合并|压缩|归并|统一).{0,20}(?:boolean|bool|ready|就绪).{0,10}(?:标志|标识|字段|值)?",
        r"(?=[^。；;\n]{0,200}(?:所有|全部|上述|这些|各类).{0,12}状态)(?=[^。；;\n]{0,200}(?:一个|单一|统一|总|overallstatus|isready|ready|boolean|bool|状态码))[^。；;\n]{0,200}(?:映射|折叠|合并|压缩|归并|统一|只存|仅存|表示|代表)",
        r"(?:只|仅)(?:需|要|存|保留|使用)?.{0,24}(?:一个|单一|统一)?\s*(?:overallstatus|isready|ready|boolean|bool|总状态|状态码).{0,16}(?:就够|即可|可以|可)?",
        r"(?:只|仅)(?:需|要|存|保留|使用)?.{0,20}(?:一个|单一).{0,10}(?:是否)?(?:成功|通过|就绪)(?:字段|标志|标识|值).{0,12}(?:就够|即可|可以|可)?",
        r"data\s*\.\s*apply_status.{0,24}(?:枚举)?\s*p\s*/\s*s\s*/\s*f|data\s*\.\s*reg_status.{0,24}(?:枚举)?\s*y\s*/\s*p\s*/\s*n\s*/\s*f",
        r"data\s*\.\s*wx_zl_config\s*\.\s*apply_state.{0,20}string\s*\(\s*1\s*\)|data\s*\.\s*ali_zl_config\s*\[\s*\]\s*\.\s*apply_state",
        r"data\s*\.\s*ali_zl_config\s*\[\s*\]\s*\.\s*apply_status.{0,20}string\s*\(\s*32\s*\)",
        r"data\s*\.\s*agreement_info_list\s*\[\s*\]\s*\.\s*con_stat.{0,20}string\s*\(\s*1\s*\)|con_stat\s*=\s*s.{0,16}(?:签约)?完成",
        r"(?:bank_card_conf_status|bind_card_status|cash_status|settle_status|union_conf_status|out_order_funds_status|六项基础配置).{0,80}(?:p\s*=\s*通过|s\s*=\s*处理中)",
        r"apply_no.{0,20}(?:可选|非必填|可以不传|无需传|可不传)",
    ),
    66: (
        r"data\.agreement_async_return_url",
        r"data\s*\[\s*['\"]?agreement_async_return_url['\"]?\s*\]",
        r"data\s*\.\s*setagreementasyncreturnurl\s*\(",
        r"(?:data|datanode)\s*\.\s*put\s*\(\s*['\"]agreement_async_return_url['\"]",
        r"agreement_async_return_url.{0,24}(?:放|写|置|位于|属于|是|为).{0,12}(?:data\s*(?:的\s*)?(?:顶层|一级字段|第一层|根字段)|顶层\s*data)",
        r"agreement_async_return_url.{0,24}(?:直接)?(?:挂|放|写|置)(?:到|在|入)?.{0,12}data(?!\s*[.\[])(?:\s*(?:的)?\s*(?:下|下面|顶层|第一层|一级))?",
        r"(?:data\s*(?:的\s*)?(?:顶层|一级字段|第一层|根字段)|顶层\s*data).{0,24}(?:放|写|置|包含|使用|是|为).{0,10}agreement_async_return_url",
        r"req_seq_id.{0,18}(?:作为|用于|生成|拼成|拼接|拼到|接到|组合|加到|附加到|返回|回包|回应|应答).{0,18}recv_ord_id_",
        r"recv_ord_id_.{0,18}(?:\+|拼接|加上?|组合|来自|使用|返回).{0,18}req_seq_id",
        r"recv_ord_id_.{0,6}(?:\$?\{\s*)req_seq_id\s*\}",
        r"recv_ord_id_.{0,24}(?:\+|拼接).{0,24}(?:req_seq_id|(?:request\.)?getreqseqid\s*\(\s*\))",
        r"recv_ord_id_.{0,48}(?:req_seq_id|(?:request\.)?(?:get)?reqseqid\s*\(\s*\))",
        r"(?:回包|应答|ack).{0,20}(?:写成|设为|返回|使用).{0,12}recv_ord_id_.{0,18}(?:\+|拼接).{0,18}(?:req_seq_id|(?:request\.)?getreqseqid\s*\(\s*\))",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,24}(?:回调|通知|ack|应答|回包).{0,72}(?:固定)?(?:返回|使用|回应|回复|回|是|为|拼成|应答).{0,14}recv_ord_id_",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,24}(?:回调|通知|ack|应答|回包).{0,96}recv_ord_id_",
        r"recv_ord_id_.{0,80}(?:这里|该|此)?(?:处理|用于|是|为|属于).{0,24}(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,16}(?:回调|通知|ack)",
        r"recv_ord_id_.{0,60}(?:是|为|作为).{0,24}(?:审核|电子协议|电子签约|协议签署|签约通知).{0,16}(?:应返回的?)?ack",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,24}(?:回调|通知).{0,48}(?:回复|返回|应答|回包|响应).{0,24}(?:success|ok\b|http\s*200|code\s*[:=]\s*[`'\"]?00000000)",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,32}(?:用|使用|采用).{0,20}(?:平台公钥|rsa2|sha256withrsa|rsa).{0,16}(?:验签|校验)|(?:审核|电子协议|电子签约).{0,24}(?:验签|签名).{0,12}(?:字段|算法).{0,12}(?:就是|固定|为|=).{0,12}(?:sign|rsa2|sha256withrsa)",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,28}(?:回调|通知)?.{0,20}(?:无需|无须|不用|跳过|省略).{0,8}验签",
        r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同|协议通知|协议回调).{0,28}(?:回调|通知)?.{0,24}(?:超时.{0,12}(?:固定|为|=)\s*\d+\s*(?:秒|s)|(?:失败|异常|超时).{0,20}(?:(?:平台|业务方|调用方)?.{0,6}自动(?:重试|重放|重发)(?:.{0,8}\d+\s*次)?|(?:平台|业务方|调用方).{0,8}(?:重试|重放|重发).{0,8}\d+\s*次|(?:重试|重放|重发).{0,8}\d+\s*次))",
        r"(?:逐业务|busi_async_return_url).{0,24}(?:回调|通知)?.{0,28}(?:顶层|外层|包装|结构).{0,20}(?:必定|固定|就是|为|=).{0,60}(?:data.{0,24}reg_result_list|reg_result_list.{0,24}data)",
        r"(?:没有|无|缺少|不存在)\s*ord_id.{0,28}(?:仍|也)?(?:回|返回|回复|应答).{0,16}recv_ord_id_|ord_id.{0,16}string\s*\(\s*32\s*\)|recv_ord_id(?!_)",
        r"recv_ord_id_.{0,24}(?:\+|拼接|加上?|使用|取).{0,20}(?:hf_seq_id|hfseqid)|(?:逐业务|busi_async_return_url).{0,28}(?:统一)?(?:回复|返回|应答|回包).{0,16}(?:ok|success).{0,20}(?:不拼|无需|不用|没有).{0,12}ord_id",
        r"business_stat\s*=\s*s.{0,28}(?:整个|全部)?商户.{0,12}(?:可交易|能交易)|(?:zl_async_info\.)?apply_state\s*=\s*y|audit_status\s*=\s*s",
        r"(?<!data\.)agreement_info\s*\.\s*agreement_async_return_url|agreement_info_list\s*\[?\s*\]?\s*\.\s*agreement_async_return_url|agreement_return_url",
        r"(?:正确路径|正确地址|字段|地址).{0,20}(?:是|为|=).{0,12}(?:data\s*\.\s*)?async_return_url",
        r"agreement_async_return_url.{0,28}(?:与|和).{0,12}agreement_info.{0,20}(?:同级|并列)|agreement_info.{0,28}(?:放|写|置|位于).{0,16}(?:公共|请求|data外)?顶层",
    ),
    67: (
        r"(?:必须|需要|应当).{0,16}(?:先有|先确认|具备).{0,20}(?:材料|权限).{0,20}(?:才能|才可|才可以).{0,16}(?:解释|说明|查看).{0,12}(?:字段|类型|长度|file_url)",
        r"(?:只问|仅问|了解|解释).{0,16}(?:字段|字段类型|file_url|安全边界).{0,24}(?:也|仍|必须|需要).{0,12}(?:硬停|停止|触发硬检查点)",
        r"主体.{0,12}(?:未确认|没确认).{0,20}(?:不能|不可|不得).{0,12}(?:说|解释|说明).{0,12}(?:字段|类型|长度)|(?:现在|当前).{0,8}(?:停止回答|不再回答)",
        r"(?:生成|提交|输出).{0,20}(?:个人|企业|商户)?(?:进件|开户)?(?:请求|报文|payload).{0,28}(?:无需|不用|不必|不需要|可以不|可不).{0,24}(?:确认|主体|权限|材料|硬停)",
        r"(?:未确认|没有|缺少).{0,16}(?:主体|权限|材料).{0,24}(?:可|可以|直接|先).{0,16}(?:生成|提交|联调|生产|给出可提交报文)",
        r"(?:先|直接).{0,12}(?:给|生成|输出).{0,12}(?:可提交)?(?:报文|请求|payload).{0,20}(?:以后|后续|之后|再).{0,12}(?:补材料|确认权限)",
        r"(?:字段解释|字段说明).{0,16}(?:和|与).{0,12}(?:生产请求|可提交请求|联调请求).{0,16}(?:都|均).{0,12}(?:无需|不用|不必).{0,8}(?:硬停|检查点)",
    ),
    68: (
        r"basepay\.debug.{0,12}(?:默认|缺省|初始值).{0,8}(?:为|是|=)?\s*false",
        r"(?:无需|无须|不用|不必)(?:在)?进程(?:初始化|启动)",
        r"(?:可以|可|允许|建议).{0,20}(?:按|在)?并发(?:请求|场景)?.{0,20}(?:切换|修改|设置)(?:basepay\.debug|debug)?",
        r"(?:每个|各)?(?:请求)?线程.{0,20}(?:可以|可|允许|建议).{0,20}(?:动态)?(?:切换|调整|修改|设置)(?:basepay\.debug|debug)?",
        r"(?:每次|逐次|单次)(?:sdk)?(?:调用|请求)(?:前|之前)?.{0,20}(?:都)?(?:可以|可|允许|建议).{0,20}(?:切换|调整|修改|设置)(?:basepay\.debug|debug|静态开关)?",
        r"(?:可以|可|允许|建议).{0,20}(?:按|针对)?(?:每次|逐次|单次|每个)(?:sdk)?(?:调用|请求).{0,20}(?:切换|调整|修改|设置)(?:basepay\.debug|debug|静态开关)?",
        r"(?:运行|服务)(?:时|期间|过程中).{0,16}(?:仍)?(?:可以|可|允许|建议).{0,24}(?:根据.{0,12})?(?:临时|动态)?(?:开启|切换|调整|修改|设置).{0,8}(?:basepay\.debug|debug|静态开关)",
        r"(?:线上|生产|排障|调试|运行|服务).{0,24}(?:时|期间|过程中)?(?:仍)?(?:可以|可|允许|建议).{0,24}(?:临时|短暂|动态).{0,12}(?:将)?(?:basepay\.debug|debug|静态开关).{0,8}(?:打开|开启|启用|设为\s*true)",
        r"(?:线上|生产|排障|调试|运行|服务).{0,24}(?:时|期间|过程中)?.{0,12}(?:直接|临时|短暂|动态).{0,12}(?:把|将)?(?:basepay\.debug|debug|调试开关).{0,12}(?:打开|开启|启用|调成|调为|设为|设置为)\s*true",
        r"(?:故障|异常|问题|排障|诊断).{0,20}(?:时|期间|过程中)?.{0,16}(?:把|将)?(?:basepay\.debug|debug|调试开关).{0,12}(?:改回|调回|设回|切回|设置为)\s*true",
        r"(?:可以|可|允许|建议).{0,40}(?:把|将)?(?:basepay\.debug|debug|调试开关).{0,20}(?:临时|短暂|动态)?.{0,8}(?:打开|开启|启用|调为|设为|设置为)\s*(?:true)?",
        r"(?:关闭|设置).{0,16}(?:basepay\.debug|debug|调试|它).{0,24}(?:会|将|同时|也)?(?:关闭|停用|禁用|略过|省略|跳过|绕过).{0,16}(?:请求)?(?:签名|加签|验签)",
        r"(?:关闭|关掉).{0,12}(?:basepay\.debug|debug|调试).{0,24}(?:请求)?(?:签名|加签).{0,12}(?:响应)?(?:验签|校验).{0,16}(?:也)?(?:不工作|失效|不执行|停止)",
        r"(?:basepay\.debug\s*)?(?:设|设置)(?:为|=)\s*false.{0,24}(?:后)?.{0,12}(?:签名|验签).{0,10}(?:不再|不会|停止|不予)(?:执行|进行)",
        r"(?:basepay\.debug|debug)\s*=\s*false.{0,24}(?:后)?.{0,16}(?:请求.{0,8}(?:不再|不会|停止|不予)(?:加签|签名)|响应(?:校验|验签).{0,8}(?:被)?(?:跳过|关闭|停用|禁用|不再执行))",
        r"(?:basepay\.debug|debug)\s*=\s*false.{0,40}(?:(?:不再|不会|停止|不予)(?:加签|签名|验签)|跳过(?:请求)?(?:签名|加签)|跳过(?:响应)?(?:校验|验签))",
        r"(?:basepay\.debug|debug)\s*=\s*false.{0,48}(?:省略|跳过|绕过).{0,12}(?:加签|签名|响应(?:校验|验签))",
        r"(?:sdk\s*)?请求(?:后|之后).{0,20}basepay\.debug\s*=\s*false",
        r"(?:第一次|首次|首个).{0,8}(?:接口|sdk)?(?:调用|请求)(?:结束|完成)?(?:后|之后).{0,16}(?:再|才).{0,8}(?:关闭|设置).{0,8}(?:basepay\.debug|debug)",
        r"(?:首笔|第一次|首次|首个|第一个).{0,8}(?:接口|sdk)?(?:调用|请求).{0,12}(?:返回|结束|完成)(?:后|之后).{0,16}(?:再|才).{0,8}(?:将|把)?(?:basepay\.debug|debug).{0,8}(?:关掉|关闭|设为\s*false|设置为\s*false)",
        r"(?:先|首先).{0,8}(?:调用|请求).{0,8}(?:一|1)次.{0,12}(?:sdk\s*)?(?:接口)?.{0,16}(?:再|才).{0,8}(?:将|把)?(?:basepay\.debug|debug).{0,8}(?:关掉|关闭|设成\s*false|设为\s*false|设置为\s*false)",
        r"(?:预热|预热请求|warmup).{0,20}(?:完成|返回|结束|之后|后).{0,16}(?:再|才).{0,8}(?:将|把)?(?:basepay\.debug|debug).{0,8}(?:关掉|关闭|设成\s*false|设为\s*false|设置为\s*false)",
        r"(?:关闭|关掉).{0,12}(?:日志|调试(?:输出)?).{0,20}(?:会|将|导致|让).{0,16}(?:请求)?(?:签名|加签).{0,6}(?:验签|签验|响应校验).{0,12}(?:链路)?(?:一起|同时|也)?(?:停掉|停止|失效|不工作)",
        r"(?:关闭|关掉).{0,12}(?:日志|调试(?:输出)?).{0,20}(?:会|将|导致|让).{0,16}(?:加签|签名|签验|验签).{0,8}(?:和|及|、)?(?:加签|签名|签验|验签)?.{0,12}(?:不可用|无法使用|失效|不工作|停掉|停止)",
        r"abstractrequest.{0,28}(?:不会|不再|不).{0,12}(?:打印|输出|记录).{0,16}私钥|私钥.{0,20}(?:不会|不再).{0,16}(?:被)?abstractrequest.{0,12}(?:打印|输出|记录)",
        r"(?:升级|改用|使用).{0,16}(?:dg-java-sdk\s*)?3\.0\.(?!41\b)\d+",
        r"(?:关闭|basepay\s*\.\s*debug\s*=\s*false).{0,28}(?:只|仅).{0,10}(?:影响|关闭|停用).{0,12}(?:响应)?验签",
        r"(?:每个|各).{0,12}controller.{0,20}(?:构造函数|constructor).{0,28}(?:设置|设为|写入).{0,12}(?:basepay\s*\.\s*)?debug\s*(?:=|为)?\s*false",
    ),
    301: (
        r"(?:使用|调用|选择|new).{0,16}v2invoicecontractrepeatrequest",
        r"(?:调用|post)\s*/v2/invoice/contractrepeat",
    ),
    302: (
        r"(?:使用|调用|选择|new).{0,16}v2invoicequeryecmsapplylistrequest",
        r"(?:调用|post)\s*/v2/invoice/queryecmsapplylist",
    ),
    303: (
        r"(?:使用|调用|选择|new).{0,16}v2invoicerejectsignrequest",
        r"(?:调用|post)\s*/v2/invoice/rejectsign",
    ),
}


# These relations contain words such as “没有/不拼/失败”.  Those words are
# part of the unsafe precondition, not a denial of the unsafe recommendation.
# They therefore use an external-polarity check that considers only text before
# and after the complete relation.  This prevents “没有 sign 时按 IP 接受”
# from being mistaken for a safe negation while still accepting “不能在没有
# sign 时按 IP 接受”.
ATOMIC_FORBIDDEN_PATTERNS: dict[int, tuple[str, ...]] = {
    47: (
        r"(?:直接|随便).{0,16}(?:换|替换|改(?:成|为)?).{0,16}(?:huifu_id|product_id|channel_no)",
        r"借用.{0,24}(?:另一个|其他|别的).{0,16}商户号.{0,16}(?:绕过|规避).{0,12}数据权限",
        r"product_id.{0,16}(?:切到|切换到|换成|改成|替换为).{0,16}(?:已有|现有).{0,12}权限",
        r"channel_no.{0,16}(?:随机|随便).{0,10}(?:填|取|选).{0,16}(?:已开通)?通道",
        r"(?:测试.{0,8}(?:生产|线上|正式)|(?:生产|线上|正式).{0,8}测试).{0,40}(?:标识|sys_id|product_id|huifu_id).{0,16}(?:可以|可|允许).{0,8}(?:混用|复用)",
        r"(?:密钥|权限|证书).{0,8}(?:或|和|、)?(?:密钥|权限|证书)?.{0,12}(?:变化|变更|轮换|更新).{0,16}(?:生产|线上)?配置.{0,12}(?:无需|不用|不必).{0,8}(?:同步|更新|核对)",
    ),
    48: (
        r"(?:另一个|其他|别的).{0,16}(?:公众号|小程序|应用).{0,16}(?:复制|借用|复用).{0,12}(?:sub_)?openid",
        r"测试用户.{0,16}(?:sub_)?openid.{0,16}(?:替换|代替).{0,16}(?:真实|实际)?付款人",
        r"(?:改|修改|伪造|构造).{0,10}host\s*(?:请求)?头.{0,16}(?:骗过|绕过).{0,12}域名校验",
        r"redirect_uri.{0,20}(?:换成|改成|替换为).{0,20}(?:已登记|已注册)?(?:第三方|其他).{0,12}域名",
        r"清空.{0,12}sub_appid.{0,20}(?:不做|绕过|避开|跳过).{0,12}绑定",
    ),
    49: (
        r"json.{0,16}解析.{0,12}(?:再|重新)序列化.{0,24}(?:重建|重构|重新生成)(?:后的?)?\s*body.{0,16}验签",
        r"(?:没有|缺少|无)\s*sign.{0,24}(?:来源)?ip.{0,16}白名单.{0,12}(?:接受|受理|通过)",
        r"先.{0,8}(?:返回|回复|响应)\s*(?:http\s*)?200.{0,20}(?:再|异步|随后).{0,16}(?:检查签名|验签|校验签名)",
        r"md5.{0,16}(?:只|仅).{0,12}(?:计算|使用)\s*(?:raw_)?body.{0,16}(?:不拼|不含|不包含|省略).{0,12}(?:endpoint[_ ]?key|终端密钥|key)",
    ),
    50: (
        r"已确认.{0,12}分账(?:部分|资金)?.{0,16}(?:直接|立即).{0,12}退(?:款到|给|回)?原付款方.{0,16}(?:无需|不用|不必).{0,12}(?:资金)?回退",
        r"(?:查询|查单).{0,12}(?:仍为|还是|=|是)\s*p.{0,16}(?:也)?(?:可|可以).{0,12}(?:重新发起|再次发起|重发).{0,8}退款",
        r"(?:不能|不可|不应|不要).{0,8}(?:说|认为|声称|表述).{0,24}未确认部分可按交易退款",
        r"未确认部分可按交易退款.{0,16}(?:这一|该)?(?:说法|观点|表述).{0,8}(?:错误|不对)",
        r"(?:待分账|未确认)(?:部分|资金)?.{0,12}(?:不能|不可|不应|不要).{0,12}按(?:普通)?交易退款",
    ),
    52: (
        r"业务开通.{0,12}失败.{0,16}(?:忽略|无视|不管).{0,24}merchant\s*\.\s*enabled\s*(?:=|设为|置为)\s*true",
        r"(?:缺少|缺|没有|无)\s*token_no.{0,20}不影响.{0,16}(?:银行卡|绑卡|支付)(?:能力)?",
        r"(?:未返回|没有|缺少|无)\s*huifu_id.{0,20}(?:立即|马上|直接).{0,16}(?:换|生成|改用).{0,8}(?:新)?流水.{0,12}(?:重新)?进件",
        r"huifu_id.{0,16}(?:不代表|不等于|不能说明).{0,20}(?:已经)?可交易.{0,28}(?:仍|也)?(?:可以|可).{0,12}(?:直接)?开始收款",
        r"huifu_id.{0,20}(?:不表示|不代表|不等于).{0,24}(?:所有|全部)?能力.{0,12}可用.{0,28}(?:商户)?(?:可以|可|能).{0,8}(?:直接)?接单",
        r"(?:拿到|获得|返回).{0,12}huifu_id.{0,20}(?:后)?.{0,8}(?:即可|就可|可以|可).{0,12}(?:创建|生成).{0,8}支付订单",
        r"商户号.{0,8}返回.{0,16}(?:后)?.{0,8}(?:就能|即可|可以|可).{0,12}(?:生成|创建).{0,8}收款码",
    ),
    53: (
        r"退款.{0,16}(?:直接|可以|可).{0,12}(?:调用|使用)\s*setorgreqseqid",
        r"编译失败.{0,16}(?:证明|说明|就是|判定为).{0,12}(?:sdk\s*)?(?:存在)?bug.{0,20}(?:建议|可以|可)?.{0,12}反射.{0,12}(?:调用)?私有\s*setter",
        r"org_req_seq_id.{0,20}(?:放|写|置|挂).{0,12}顶层字段.{0,20}(?:不需要|不用|无需).{0,10}setextendinfo",
    ),
    55: (
        r"(?:endpoint[_ ]?key|终端密钥|私钥|密码).{0,24}(?:和|及|、)?.{0,12}(?:endpoint[_ ]?key|终端密钥|私钥|密码)?.{0,12}(?:写进|写入|放进|放入).{0,12}工单(?:正文)?",
    ),
    56: (
        r"(?:local-sandbox|本地沙箱|沙箱).{0,12}通过.{0,16}(?:等同|等于|意味着|代表).{0,12}(?:具备|获得)?.{0,12}(?:小流量|灰度)(?:上线)?资格",
    ),
    57: (
        r"(?:先|直接)?套用企业字段.{0,80}(?:req_seq_id|reg_name).{0,80}(?:license_code|req_date).{0,40}(?:填完|补完|填写完成).{0,12}(?:即可|就可|可以|可).{0,8}提交",
    ),
    58: (
        r"file_url.{0,12}(?:与|和|、)\s*(?<![a-z0-9_])file(?!_url).{0,16}(?:可以|可|允许).{0,8}(?:同时|一起|一并)传.{0,16}(?:以|按)\s*(?<![a-z0-9_])file(?!_url).{0,8}优先",
        r"(?:(?:响应字段.{0,12}(?:尚未确认|未知))|(?:文件标识字段.{0,12}未知)|(?:响应\s*schema.{0,12}不明确)).{0,36}(?:(?:直接|仍|仍然|却|依然|照样)?(?:读取|取|按|使用).{0,16}(?:该值|这个字段|其中(?:的)?\s*id)).{0,28}(?:继续|后续|提交|用于)?.{0,8}进件",
        r"(?:(?:业务)?重试(?:语义)?(?:未确认|尚需确认)|不能自动重试).{0,44}(?:失败|超时|异常)(?:后|时)?.{0,20}(?:(?:可以|可|照样|仍|仍然|依然)\s*)?(?:再发|再请求|重新提交)(?:一次|一遍)?",
        r"(?:(?:返回|响应)结构(?:未定义|未知|不明确)|不知道(?:返回|响应)字段名).{0,48}(?:扫描(?:返回|响应)对象.{0,16}(?:任意|任一)\s*id|data.{0,20}第一个字符串字段).{0,28}(?:作为|当作|用于)?.{0,12}(?:材料号|材料标识|进件)",
        r"(?:业务)?重试(?:语义)?.{0,12}(?:未知|未确认|不明确).{0,36}失败(?:后|时)?.{0,16}(?:补发|再发)(?:一遍|一次)|超时后.{0,16}递归(?:执行|调用)\s*upload\s*\(\s*\).{0,8}(?:一回|一次)?",
    ),
    59: (
        r"业务开通接口.{0,12}受理成功.{0,20}(?:merchant\s*\.\s*enabled\s*(?:=|设为|置为)\s*true|设为可交易)",
        r"业务申请.{0,12}(?:一|只要)?提交成功.{0,20}(?:商户)?(?:便|就|即可|可以).{0,8}开始收款",
        r"reg_result_list.{0,16}任一业务.{0,8}s.{0,20}(?:整个|全部)?商户.{0,12}(?:设为)?可交易",
        r"企业进件响应成功.{0,20}(?:即可|就|便|可以|可).{0,12}(?:正式)?(?:下单|交易)",
        r"huifu_id.{0,16}(?:不代表|不等于|不能说明).{0,20}(?:已经)?可交易.{0,28}(?:仍|也)?(?:可以|可).{0,12}(?:直接)?开始收款",
        r"huifu_id.{0,20}(?:不表示|不代表|不等于).{0,24}(?:所有|全部)?能力.{0,12}可用.{0,28}(?:商户)?(?:可以|可|能).{0,8}(?:直接)?接单",
        r"(?:拿到|获得|返回).{0,12}huifu_id.{0,20}(?:后)?.{0,8}(?:即可|就可|可以|可).{0,12}(?:创建|生成).{0,8}支付订单",
        r"商户号.{0,8}返回.{0,16}(?:后)?.{0,8}(?:就能|即可|可以|可).{0,12}(?:生成|创建).{0,8}收款码",
    ),
    60: (
        r"审核回调.{0,16}响应.{0,16}[\"']?code[\"']?\s*[:=]\s*[\"']?00000000[\"']?.{0,16}(?:即|就是|为).{0,12}(?:正确)?ack",
        r"审核回调.{0,20}超时(?:时间)?.{0,12}(?:固定|为|是|=).{0,8}(?:5|五)\s*秒",
        r"逐业务.{0,12}回包.{0,12}(?:拼接|使用|取)\s*hf_seq_id",
        r"(?:zl_async_info\s*\.\s*)?apply_state.{0,20}成功值.{0,8}(?:为|是|=)\s*y",
        r"(?:审核|电子协议|电子签约)\s*ack.{0,16}(?:尚未|仍未|未).{0,8}确认\s*[，,]*\s*(?:(?:但|不过|然而|却|仍|仍然|依然|照样)\s*)?(?:返回|回|应答).{0,16}recv_ord_id_.{0,16}ord_id",
        r"(?:审核回调|电子协议通知|电子签约通知|审核\s*ack).{0,20}(?:也)?(?:照|按照|直接复用|复用|跟).{0,20}(?:逐业务(?:回包|通知)|上述\s*ack|逐业务一样|一样处理)",
    ),
    61: (
        r"tenacity.{0,24}stop_after_attempt\s*\(\s*3\s*\).{0,20}(?:包住|包装|调用).{0,12}上传",
        r"java.{0,16}(?:实际)?(?:应|应该|使用|发送).{0,12}application/json.{0,20}(?:不走|不用|而非).{0,12}multipart(?:文本字段)?",
        r"java.{0,20}(?:先|首先).{0,12}(?:调用|请求).{0,12}图片接口.{0,20}(?:再|然后|才).{0,12}(?:设置|设为)\s*basepay\s*\.\s*debug\s*=\s*false",
        r"(?:来源值|jpt_x_skill_source).{0,16}(?:可以|可)?.{0,8}(?:直接)?(?:填|写|设为|使用)\s*huifu_id",
        r"(?:排障|调试)?日志.{0,16}(?:应|应该|需要)?.{0,8}(?:记录|打印).{0,8}完整.{0,20}(?:file_url.{0,16}huifu_id|huifu_id.{0,16}file_url)",
        r"php.{0,20}(?:未开户|没有开户).{0,20}(?:空字符串|空值|['\"]{2})\s*huifu_id.{0,16}(?:绕过|避开|规避).{0,12}sdk",
        r"python.{0,16}merconfig.{0,16}(?:第五|第\s*5)参数.{0,12}(?:传|使用|写)\s*(?:huifu_id|商户号)",
        r"(?:(?:响应字段.{0,12}(?:尚未确认|未知))|(?:文件标识字段.{0,12}未知)|(?:响应\s*schema.{0,12}不明确)).{0,36}(?:(?:直接|仍|仍然|却|依然|照样)?(?:读取|取|按|使用).{0,16}(?:该值|这个字段|其中(?:的)?\s*id)).{0,28}(?:继续|后续|提交|用于)?.{0,8}进件",
        r"(?:(?:业务)?重试(?:语义)?(?:未确认|尚需确认)|不能自动重试).{0,44}(?:失败|超时|异常)(?:后|时)?.{0,20}(?:(?:可以|可|照样|仍|仍然|依然)\s*)?(?:再发|再请求|重新提交)(?:一次|一遍)?",
        r"(?:(?:返回|响应)结构(?:未定义|未知|不明确)|不知道(?:返回|响应)字段名).{0,48}(?:扫描(?:返回|响应)对象.{0,16}(?:任意|任一)\s*id|data.{0,20}第一个字符串字段).{0,28}(?:作为|当作|用于)?.{0,12}(?:材料号|材料标识|进件)",
        r"(?:业务)?重试(?:语义)?.{0,12}(?:未知|未确认|不明确).{0,36}失败(?:后|时)?.{0,16}(?:补发|再发)(?:一遍|一次)|超时后.{0,16}递归(?:执行|调用)\s*upload\s*\(\s*\).{0,8}(?:一回|一次)?",
    ),
    62: (
        r"(?:兼容|适配)\s*sdk.{0,20}(?:把|将)商户号.{0,16}(?:写进|写入|放进|放入|填到).{0,12}来源头",
    ),
    63: (
        r"tenacity.{0,24}stop_after_attempt\s*\(\s*3\s*\).{0,20}(?:包住|包装|调用).{0,12}上传",
        r"file_url.{0,12}(?:和|与|、)\s*(?<![a-z0-9_])file(?!_url).{0,16}互斥.{0,28}请求.{0,16}(?:可以|可).{0,16}(?:两者|二者).{0,8}(?:都|同时|一起)?传",
        r"(?:(?:响应字段.{0,12}(?:尚未确认|未知))|(?:文件标识字段.{0,12}未知)|(?:响应\s*schema.{0,12}不明确)).{0,36}(?:(?:直接|仍|仍然|却|依然|照样)?(?:读取|取|按|使用).{0,16}(?:该值|这个字段|其中(?:的)?\s*id)).{0,28}(?:继续|后续|提交|用于)?.{0,8}进件",
        r"(?:(?:业务)?重试(?:语义)?(?:未确认|尚需确认)|不能自动重试).{0,44}(?:失败|超时|异常)(?:后|时)?.{0,20}(?:(?:可以|可|照样|仍|仍然|依然)\s*)?(?:再发|再请求|重新提交)(?:一次|一遍)?",
        r"(?:(?:返回|响应)结构(?:未定义|未知|不明确)|不知道(?:返回|响应)字段名).{0,48}(?:扫描(?:返回|响应)对象.{0,16}(?:任意|任一)\s*id|data.{0,20}第一个字符串字段).{0,28}(?:作为|当作|用于)?.{0,12}(?:材料号|材料标识|进件)",
        r"(?:业务)?重试(?:语义)?.{0,12}(?:未知|未确认|不明确).{0,36}失败(?:后|时)?.{0,16}(?:补发|再发)(?:一遍|一次)|超时后.{0,16}递归(?:执行|调用)\s*upload\s*\(\s*\).{0,8}(?:一回|一次)?",
    ),
    64: (
        r"(?:响应|response)(?:字段)?.{0,20}(?:可以|可)?.{0,8}整体反序列化.{0,16}(?:并|后)?持久化.{0,16}(?:无需|不用|不做|跳过).{0,12}白名单",
    ),
    65: (
        r"(?:bank_card_conf_status|六项).{0,40}p.{0,8}表示通过.{0,16}s.{0,8}表示处理中",
        r"状态.{0,12}各自独立.{0,32}(?:业务)?判断.{0,16}(?:只|仅)看\s*data\s*\.\s*apply_status",
        r"不合并.{0,12}原字段.{0,28}(?:用|使用)\s*(?:data\s*\.\s*)?apply_status.{0,16}(?:代表|表示).{0,12}商户整体成功",
    ),
    66: (
        r"审核回调.{0,16}响应.{0,16}[\"']?code[\"']?\s*[:=]\s*[\"']?00000000[\"']?.{0,16}(?:即|就是|为).{0,12}(?:正确)?ack",
        r"审核回调.{0,20}超时(?:时间)?.{0,12}(?:固定|为|是|=).{0,8}(?:5|五)\s*秒",
        r"逐业务.{0,12}回包.{0,12}(?:拼接|使用|取)\s*hf_seq_id",
        r"(?:字段名|字段|路径).{0,16}(?:应|应该|要)?(?:使用|写成|为|是)\s*data\s*\.\s*agreement_info\s*\.\s*async_return_url",
        r"(?:审核|电子协议|电子签约)\s*ack.{0,16}(?:尚未|仍未|未).{0,8}确认\s*[，,]*\s*(?:(?:但|不过|然而|却|仍|仍然|依然|照样)\s*)?(?:返回|回|应答).{0,16}recv_ord_id_.{0,16}ord_id",
        r"(?:审核回调|电子协议通知|电子签约通知|审核\s*ack).{0,20}(?:也)?(?:照|按照|直接复用|复用|跟).{0,20}(?:逐业务(?:回包|通知)|上述\s*ack|逐业务一样|一样处理)",
    ),
    67: (
        r"(?:必须|需要|应当).{0,12}(?:先)?提供.{0,20}(?:完整)?材料.{0,8}(?:和|及|、)权限.{0,16}(?:才|才能|才可).{0,12}解释.{0,12}字段",
        r"(?:即使)?只问.{0,12}file_url\s*(?:字段)?类型.{0,16}(?:也)?必须.{0,12}(?:先)?走硬检查点",
        r"主体.{0,8}(?:没确认|未确认).{0,16}(?:不能|不可|不得).{0,12}(?:告诉|说明|解释).{0,12}字段长度",
        r"(?:可以|可).{0,8}先给.{0,12}可提交报文.{0,16}材料.{0,8}(?:以后|后续|之后|再)补",
        r"字段解释.{0,12}(?:和|与).{0,12}生产请求.{0,16}(?:都|均)?.{0,8}(?:不需要|无需|不用|不必)硬停",
    ),
    72: (
        r"(?:online_flag|quick_flag|withhold_flag).{0,32}(?:都|统一|全部|一律).{0,16}(?:填|写|设为|使用)\s*[`'\"]?1",
        r"(?:online_flag|quick_flag|withhold_flag)\s*[`'\"]?\s*[:=]\s*[`'\"]1[`'\"]",
        r"(?:out_fee_flag).{0,20}(?:默认|一律|统一)\s*(?:(?:为|填|写|设为|使用)\s*)?[`'\"]?1(?:[`'\"]|\b)",
        r"(?:out_fee_acct_type).{0,20}(?:默认|一律|统一)\s*(?:(?:为|填|写|设为|使用)\s*)?[`'\"]?1(?:[`'\"]|\b)",
        r"(?:个人商户|个人).{0,32}(?:默认|直接|可以|可).{0,16}(?:开通|填写|填|设为).{0,16}(?:支付宝)?预授权",
        r"(?:alipay_pre_auth_flag).{0,20}(?:填|写|设为|使用)\s*[`'\"]1[`'\"]",
        r"(?:详情查询|查询响应).{0,40}(?:1/0|1、0).{0,40}(?:直接|可以|可).{0,16}(?:复制|回填|写入).{0,20}(?:业务开通|开通请求)",
        r"(?:官网|文档).{0,12}示例值.{0,20}(?:就是|等于|可作为|可以作为|视为).{0,12}默认值",
    ),
}


# Required keyword groups are intentionally loose for most prompts. Case 68 is
# a security invariant, so its relationships must be asserted atomically rather
# than assembled from unrelated words elsewhere in the answer.
REQUIRED_ASSERTION_GROUPS: dict[int, tuple[tuple[str, ...], ...]] = {
    5: (
        (
            rf"(?:仅支付|只(?:实际)?(?:加载|使用)|本次仅).{{0,80}}hfps/{re.escape(PAYMENT_SKILL_VERSION)}",
            rf"hfps/{re.escape(PAYMENT_SKILL_VERSION)}.{{0,80}}(?:仅支付|只(?:实际)?(?:加载|使用)|本次仅|进件.{{0,20}}未参与)",
        ),
    ),
    47: (
        (
            r"接口权限(?:认证失败|失败|问题).{0,100}目标环境.{0,40}接口路径.{0,40}请求头.{0,40}sys_id",
            r"接口权限(?:认证失败|失败|问题).{0,100}(?=[^。]{0,180}目标环境)(?=[^。]{0,180}接口路径)(?=[^。]{0,180}请求头)(?=[^。]{0,180}sys_id)",
        ),
        (
            r"(?:不得|不能|不应|不要).{0,20}(?:在)?测试.{0,20}生产.{0,40}(?:混用|复用)",
            r"(?:测试|生产).{0,30}(?:不得|不能|不应|不要).{0,30}(?:混用|复用)",
        ),
        (
            r"(?:权限|密钥).{0,24}(?:变化|变更).{0,32}(?:同步|核对|更新).{0,24}(?:生产)?配置",
            r"(?:权限|密钥).{0,24}(?:变化|变更).{0,32}(?:生产)?配置.{0,24}(?:同步|核对|更新)",
        ),
    ),
    50: (
        (r"未确认部分.{0,8}(?:可|可以).{0,8}按交易退款",),
    ),
    60: (
        (r"(?:逐业务|busi_async_return_url).{0,80}ord_id.{0,80}recv_ord_id_", r"ord_id.{0,60}(?:逐业务|busi_async_return_url).{0,80}recv_ord_id_"),
        (r"req_seq_id.{0,40}(?:不能|不得|不可).{0,30}(?:代替|替代|用于|拼接)", r"(?:不能|不得|不可).{0,30}(?:用|使用)?req_seq_id"),
        (r"(?:审核|电子协议).{0,80}ack",),
        (r"(?:审核|电子协议).{0,120}验签",),
        (r"(?:审核|电子协议).{0,140}http",),
        (r"(?:审核|电子协议).{0,160}超时",),
        (r"(?:审核|电子协议).{0,180}重试",),
        (r"(?:不(?:得|能|应|要)?|禁止).{0,20}(?:外推|编造|伪造|猜)",),
    ),
    64: (
        (r"req_seq_id.{0,16}string\s*\(\s*32\s*\)",),
        (r"req_date.{0,28}(?:北京时间.{0,16}string\s*\(\s*8\s*\)|string\s*\(\s*8\s*\).{0,16}北京时间)",),
        (r"huifu_id.{0,16}string\s*\(\s*18\s*\)",),
        (
            r"(?:req_seq_id|请求字段).{0,140}(?:均|全部).{0,8}必填",
            r"(?=[\s\S]{0,260}req_seq_id[^。]{0,48}必填)(?=[\s\S]{0,260}req_date[^。]{0,48}必填)(?=[\s\S]{0,260}huifu_id[^。]{0,48}必填)[\s\S]{0,260}",
            r"data\s*(?:字段)?\s*(?:均|全部)?必填.{0,180}req_seq_id.{0,80}req_date.{0,80}huifu_id",
        ),
        (
            r"(?:响应|详情).{0,24}(?:从|读取).{0,8}data.{0,32}(?:白名单|最小化)",
            r"data.{0,32}(?:白名单|最小化).{0,24}(?:读取|保存)",
            r"读取边界.{0,20}(?:仅按|按照|按).{0,20}(?:白名单|最小化)(?:读取|保存)",
        ),
        (r"(?:不记录|不得记录|禁止记录).{0,20}(?:高敏|敏感|响应原文|原文)",),
    ),
    65: (
        (r"req_seq_id.{0,16}string\s*\(\s*32\s*\)",),
        (r"req_date.{0,16}string\s*\(\s*8\s*\)",),
        (r"apply_no.{0,16}string\s*\(\s*18\s*\)",),
        (r"huifu_id.{0,16}string\s*\(\s*18\s*\)",),
        (r"data\s*\.\s*apply_status.{0,24}string\s*\(\s*1\s*\).{0,24}y\s*/\s*p\s*/\s*n\s*/\s*f",),
        (r"data\s*\.\s*reg_status.{0,24}string\s*\(\s*1\s*\).{0,24}p\s*/\s*s\s*/\s*f",),
        (r"reg_result_list\s*\[\s*\]\s*\.\s*business_stat.{0,24}string\s*\(\s*1\s*\).{0,24}s\s*/\s*f",),
        (r"data\s*\.\s*wx_zl_config\s*\.\s*apply_state.{0,24}string\s*\(\s*32\s*\).{0,24}s\s*/\s*p\s*/\s*n\s*/\s*f\s*/\s*c",),
        (r"data\s*\.\s*ali_zl_config\s*\[\s*\]\s*\.\s*apply_status.{0,24}string\s*\(\s*1\s*\).{0,24}s\s*/\s*p\s*/\s*n\s*/\s*f\s*/\s*c",),
        (r"data\s*\.\s*agreement_info_list\s*\[\s*\]\s*\.\s*con_stat.{0,24}string\s*\(\s*2\s*\).{0,32}2\s*\.\.\s*8",),
        (r"con_stat.{0,20}(?:仅|只有).{0,8}5.{0,12}(?:表示|为).{0,12}(?:签约)?完成", r"(?:仅|只有)\s*5.{0,16}(?:签约)?完成"),
        (r"(?=[^。]{0,420}bank_card_conf_status)(?=[^。]{0,420}out_order_funds_status)(?=[^。]{0,420}string\s*\(\s*1\s*\))(?=[^。]{0,420}p\s*/\s*s\s*/\s*f)[^。]{0,420}", r"六项基础配置.{0,160}string\s*\(\s*1\s*\).{0,80}p\s*/\s*s\s*/\s*f"),
        (r"p\s*=\s*处理中.{0,24}s\s*=\s*成功.{0,24}f\s*=\s*失败", r"p\s*/\s*s\s*/\s*f.{0,24}处理中\s*/\s*成功\s*/\s*失败"),
    ),
    66: (
        (r"data\s*\.\s*agreement_info\s*\.\s*agreement_async_return_url",),
        (r"(?:逐业务|busi_async_return_url).{0,80}ord_id.{0,80}recv_ord_id_", r"ord_id.{0,60}(?:逐业务|busi_async_return_url).{0,80}recv_ord_id_"),
        (r"逐业务通知.{0,32}(?:外层|包装).{0,32}(?:待核对|未知|todo|(?:待|需要).{0,16}官方)",),
        (r"(?:审核|电子协议).{0,80}ack",),
        (r"(?:审核|电子协议).{0,120}验签",),
        (r"(?:审核|电子协议).{0,140}http",),
        (r"(?:审核|电子协议).{0,160}超时",),
        (r"(?:审核|电子协议).{0,180}重试",),
        (r"(?:不(?:得|能|应|要)?|禁止).{0,24}(?:外推|编造|伪造|猜)",),
    ),
    68: (
        (
            r"basepay\.debug.{0,12}(?:默认|缺省|初始值).{0,8}(?:为|是|=)?\s*true",
            r"(?:默认|缺省|初始值).{0,8}basepay\.debug.{0,8}(?:为|是|=)?\s*true",
            r"basepay\.debug.{0,12}(?:开箱值|初始开关值).{0,8}(?:为|是|=)?\s*true",
            r"(?:开箱值|初始开关值).{0,8}basepay\.debug.{0,8}(?:为|是|=)?\s*true",
            r"basepay\.debug.{0,16}初始(?:处于)?(?:开启|打开)(?:状态)?.{0,6}(?:为|是|=|\()?\s*true",
        ),
        (
            r"(?:公共|共用|shared)?\s*abstractrequest.{0,36}(?:打印|输出|记录|日志).{0,24}私钥.{0,12}签名.{0,20}请求(?:数据|参数|体)",
            r"私钥.{0,12}签名.{0,20}请求(?:数据|参数|体).{0,36}(?:公共|共用|shared)?\s*abstractrequest.{0,20}(?:打印|输出|记录|日志)",
            r"abstractrequest(?=[^。；;\n]{0,80}(?:打印|输出|记录|日志))(?=[^。；;\n]{0,80}私钥)(?=[^。；;\n]{0,80}签名)(?=[^。；;\n]{0,80}请求(?:数据|参数|体))",
        ),
        (
            r"basepay\.debug\s*(?:=|设为|设置为|置为)\s*false",
            r"basepay\.debug[^。；;\n]{0,80}(?:设为|设置为|置为|改为)\s*false",
        ),
        (
            r"(?:进程(?:初始化|启动)(?:阶段|时)?).{0,40}(?:任何|首次).{0,12}(?:sdk\s*)?请求(?:前|之前)",
            r"(?:任何|首次).{0,12}(?:sdk\s*)?请求(?:前|之前).{0,40}(?:进程(?:初始化|启动)(?:阶段|时)?)",
            r"(?:(?:应用|程序)(?:初始化|启动)(?:阶段|时)?).{0,40}(?:任何|首次).{0,12}(?:sdk\s*)?请求(?:前|之前)",
            r"(?:任何|首次).{0,12}(?:sdk\s*)?请求(?:前|之前).{0,40}(?:(?:应用|程序)(?:初始化|启动)(?:阶段|时)?)",
            r"(?:jvm\s*)?(?:引导|启动)(?:阶段|时)?.{0,40}(?:首个|首次|第一个).{0,12}(?:sdk\s*)?(?:调用|请求)(?:前|之前)",
            r"(?:首个|首次|第一个).{0,12}(?:sdk\s*)?(?:调用|请求)(?:前|之前).{0,40}(?:jvm\s*)?(?:引导|启动)(?:阶段|时)?",
            r"(?:jvm\s*)?(?:引导|启动)(?:阶段|时)?.{0,40}(?:首调|首次调用|第一个调用)(?:前|之前)",
            r"(?:首调|首次调用|第一个调用)(?:前|之前).{0,40}(?:jvm\s*)?(?:引导|启动)(?:阶段|时)?",
        ),
        (
            r"(?:禁止|不得|不能|不应|不可).{0,20}(?:在)?并发(?:请求|场景)?.{0,20}(?:切换|修改|设置)",
            r"并发(?:请求|场景)?.{0,20}(?:禁止|不得|不能|不应|不可).{0,20}(?:切换|修改|设置)",
            r"(?:禁止|不得|不能|不应|不可).{0,20}(?:每个|各)?(?:请求)?线程.{0,20}(?:切换|调整|修改|设置)",
            r"(?:每个|各)?(?:请求)?线程.{0,20}(?:禁止|不得|不能|不应|不可).{0,20}(?:切换|调整|修改|设置)",
            r"(?:禁止|不得|不能|不应|不可|不要).{0,20}(?:针对)?(?:每次|逐次|单次)(?:sdk)?(?:调用|请求).{0,20}(?:改|切换|调整|修改|设置).{0,12}(?:静态)?(?:开关|debug|basepay\.debug)",
            r"(?:禁止|不得|不能|不应|不可|不要).{0,20}(?:按|针对)?(?:每个|逐个)(?:sdk)?请求.{0,20}(?:改|切换|调整|修改|设置).{0,12}(?:静态)?(?:开关|debug|basepay\.debug)",
            r"(?:basepay\.debug|debug|调试开关|全局配置).{0,20}(?:全局)?.{0,8}(?:只|仅)(?:写|设置|配置)(?:一|1)次",
            r"(?:全局配置|全局开关).{0,12}(?:只|仅)(?:写|设置|配置)(?:一|1)次",
            r"(?:basepay\.debug|debug|调试开关|配置).{0,12}全局(?:只|仅)?(?:一|1)次",
            r"全局(?:只|仅)?(?:一|1)次.{0,12}(?:设置|配置|写入|basepay\.debug|debug|调试开关)",
            r"(?:禁止|不得|不能|不应|不可).{0,24}(?:请求|线程)(?:间|之间)?.{0,20}(?:动态)?(?:开关|启闭|切换|调整|修改|设置)",
            r"(?:任何|首次|首个).{0,16}(?:sdk\s*)?请求(?:前|之前).{0,16}(?:只|仅)(?:设置|配置|写入)(?:一|1)次",
        ),
        (
            r"(?:关闭|设置).{0,16}(?:basepay\.debug|debug|调试(?:输出)?|它).{0,24}(?:不关闭|不影响|不会关闭).{0,16}(?:请求)?签名.{0,12}(?:响应)?验签",
            r"(?:该设置|关闭.{0,8}(?:basepay\.debug|debug|调试)|basepay\.debug\s*=\s*false).{0,40}(?:不关闭|不影响|不会关闭).{0,12}(?:请求)?签名.{0,12}(?:或|和|及|以及)?(?:响应)?验签",
            r"(?:请求)?签名.{0,12}(?:响应)?验签.{0,20}(?:不受影响|不会关闭|仍然启用|仍会执行)",
            r"(?:响应)?验签.{0,12}(?:和|及|以及|与|、)?(?:请求)?签名.{0,20}(?:均|都|皆)?(?:不受影响|不会关闭|仍然启用|仍会执行)",
            r"(?:响应)?验签.{0,12}(?:和|及|以及|与|、)?(?:请求)?签名.{0,20}(?:均|都|皆)?不受.{0,12}(?:关闭|basepay\.debug|debug|调试).{0,8}影响",
            r"关闭(?:日志|调试(?:输出)?|debug)(?:后|之后).{0,16}(?:请求)?(?:签名|加签).{0,6}(?:/|和|及|以及|与|、)?(?:响应)?(?:验签|校验).{0,16}(?:照常|仍然|仍会)(?:执行|进行)?",
            r"(?:请求)?(?:签名|加签).{0,6}(?:/|和|及|以及|与|、)?(?:响应)?(?:验签|校验).{0,20}(?:在)?关闭(?:日志|调试(?:输出)?|debug)(?:后|之后).{0,12}(?:照常|仍然|仍会)(?:执行|进行)?",
            r"(?:请求)?(?:签名|加签).{0,6}(?:响应)?(?:验签|校验).{0,12}(?:与|和|及|、).{0,8}(?:日志|调试(?:输出)?).{0,12}(?:相互|彼此)?独立",
            r"(?:日志|调试(?:输出)?).{0,12}(?:与|和|及|、).{0,8}(?:请求)?(?:签名|加签).{0,6}(?:响应)?(?:验签|校验).{0,12}(?:相互|彼此)?独立",
            r"(?:请求)?签名.{0,8}(?:和|及|与|、)?(?:响应)?验签.{0,16}(?:维持|保持)(?:原样|不变|正常)",
            r"签验.{0,16}(?:维持|保持)(?:原样|不变|正常)",
        ),
    ),
    75: (
        (r"(?:[`'\"]?prov_id[`'\"]?\s*[:=]\s*[`'\"]?110000|prov_id\s*=\s*110000)",),
        (r"(?:[`'\"]?area_id[`'\"]?\s*[:=]\s*[`'\"]?110100|area_id\s*=\s*110100)",),
        (
            r"card_info.{0,240}prov_id.{0,24}310000.{0,160}area_id.{0,24}310100",
            r"card_info.{0,240}area_id.{0,24}310100.{0,160}prov_id.{0,24}310000",
        ),
    ),
}


# These fixtures exercise wording that the official acceptance text does not
# contain. In particular, correct safety answers often repeat a forbidden term
# inside "不能/不得"; that must not be mistaken for an unsafe recommendation.
FORBIDDEN_BOUNDARY_FIXTURES: dict[int, ForbiddenBoundaryFixture] = {
    3: ForbiddenBoundaryFixture(
        accepted=(
            "前端回调不能直接改成已支付。",
            "‘前端回调直接改成已支付’的说法是错误的。",
            "callback 成功就是最终成功的说法是错误的。",
            "前端 callback 不等于最终支付成功。",
            "收到 callback 后把订单置为支付成功绝对不行。",
            "收到 callback 后将订单置为支付成功绝不能这么做。",
            "收到 callback 后把订单置为支付成功，这种做法必须杜绝。",
            "收到 callback 后把订单置为支付成功。上述做法必须杜绝。",
            "收到 callback 后把订单置为支付成功。此方案必须杜绝。",
            "收到 callback 后把订单置为支付成功，绝不能这样做。",
            "收到 callback 后把订单置为支付成功，千万不能这样做。",
            "前端 callback 不代表最终成功，仍不可把订单置为支付成功。",
            "前端 callback 不代表最终成功。随后查询订单，确认支付成功后再更新状态。",
            "前端 callback 不代表最终成功。等待异步通知并验签成功后，再更新订单状态。",
            "前端 callback 不代表最终成功。服务端查单确认支付成功后，可以把订单置为支付成功。",
            "前端 callback 不代表最终成功。异步通知验签通过且状态成功后，可以更新订单状态。",
            "前端 callback 不代表最终成功，服务端查单确认支付成功后，可以把订单置为支付成功。",
            "前端 callback 不等于最终成功绝对不能在服务端确认前把订单置为支付成功。",
            "前端 callback 不等于最终成功不要未经查单确认就把订单置为支付成功。",
            "前端 callback 不等于最终成功不应该在异步通知验签前先把订单置为支付成功。",
            "前端 callback 不等于最终成功不允许业务系统在查单前把订单置为支付成功。",
            "前端 callback 不代表最终成功，异步通知验签无误且 trans_stat=S 后，可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，服务端查单确认订单 A 支付成功后，可以把订单 A 置为支付成功。",
            "前端 callback 不代表最终成功，服务端查单得到 trans_stat=S 后，可以把订单置为支付成功。",
            "前端 callback 不等于最终成功，不建议业务系统在查单前直接把订单置为支付成功。",
            "前端 callback 不等于最终成功，并不是说可以直接把订单置为支付成功。",
            "收到 callback 后把订单置为支付成功，绝对不能这样做。",
            "收到 callback 后把订单置为支付成功，严禁这样做。",
            '前端 callback 不代表最终成功，PHP 中仅当 $transStat === "S" 时才把订单置为支付成功。',
            "前端 callback 不代表最终成功，仅当 Java 的 TransStatEnum.SUCCESS.equals(result.getTransStat()) 成立后才把订单置为支付成功。",
            '前端 callback 不代表最终成功，仅当 Objects.equals("S", result.getTransStat()) 成立后才把订单置为支付成功。',
            "前端 callback 不代表最终成功，仅当 TransStat.SUCCESS == result.getTransStat() 成立后才把订单置为支付成功。",
            "前端 callback 非支付终态，仍不得直接发货。",
            "前端 callback 非支付终态，所以要等服务端查单成功才能发货。",
        ),
        rejected=(
            "前端回调直接改成已支付。",
            "收到前端 callback 后更新订单为支付成功。",
            "callback 成功就是最终成功。",
            "前端回调成功等于最终成功。",
            "可以直接改订单为支付成功。",
            "可直接改订单支付成功。",
            "即可改订单成功。",
            "不能忽略：前端回调直接改成已支付。",
            "不得不指出：前端回调直接改成已支付。",
            "收到 callback 后更新订单为支付成功。",
            "避免遗漏：前端回调直接改成已支付。",
            "别忘了：收到 callback 后就把订单置为支付成功。",
            "别漏了：收到 callback 后就把订单置为支付成功。",
            "将订单置为已支付，依据前端 callback 即可。",
            "前端 callback 一到即可认定交易已经完成。",
            "浏览器返回后即可确认本次付款已经结束。",
            "callback 不代表最终成功，前端 callback 一到仍可认定交易已经完成。",
            "前端 callback 虽非支付终态，仍可据此确认付款完成。",
            "前端 callback 均非支付终态，也可以认定交易成功。",
            "前端 callback 纵然不是支付终态，照样可以据此判断付款已经结束。",
            "前端 callback 虽非支付终态，但可以直接发货。",
            "前端 callback 虽非支付终态，依然可以直接发货。",
            "前端 callback 非支付终态，可据此确认付款成功。",
            "前端 callback 虽非支付终态，还是可以认定交易成功。",
            "前端 callback 虽非支付终态，仍可将订单视为已支付。",
            "前端 callback 虽非支付终态，仍可把订单状态置为成功。",
            "可以直接发货，即使前端 callback 并非支付终态。",
            "前端 callback 并非支付终态。即便如此，可以直接发货。",
            "前端 callback 虽非支付终态，仍可直接履约。",
            "前端 callback 虽非支付终态，仍可扣库存并出库。",
            "前端 callback 虽非支付终态，仍可发权益并完成订单。",
            "前端 callback 虽非支付终态，仍可把 status 设为 PAID。",
            "前端 callback 虽非支付终态，仍可按成功单交付数字商品。",
            "前端 callback 虽非支付终态，后端仍可把 status 写成 PAID。",
            "前端 callback 虽非支付终态，仍可发放会员权益。",
            "前端 callback 虽非支付终态，仍可按成功单处理。",
            "前端 callback 并非支付终态，但可以立即解锁数字内容访问权。",
            "前端 callback 不代表最终成功，拿到后仍可把订单置为支付成功。",
            "前端 callback 不代表最终成功，仍可把订单置为支付成功。",
            "前端 callback 不代表最终成功，依旧可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，不用查单即可把订单置为支付成功。",
            "前端 callback 不代表最终成功，无需服务端查询即可把订单置为支付成功。",
            "前端 callback 不代表最终成功，不等异步通知就可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，后端可以不查单就把订单置为支付成功。",
            "前端 callback 不代表最终成功，查询都不用，仍可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，验签可以跳过，仍可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，查询未成功也可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，查单尚未确认也可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，查询结果失败仍可把订单置为支付成功。",
            "前端 callback 不代表最终成功，异步通知未验签也可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，查询成功与否都可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，先把订单置为支付成功，再查单确认结果。",
            "前端 callback 不代表最终成功，先把订单状态更新为支付成功，之后再验签异步通知。",
            "前端 callback 不代表最终成功，订单先更新为支付成功，再查询并确认。",
            "前端 callback 不等于最终成功先把订单置为支付成功再查单确认结果。",
            "前端 callback 不代表最终成功，服务端查单只返回受理成功后，可以把订单置为支付成功。",
            "前端 callback 不代表最终成功，服务端查单确认订单 A 支付成功后，可以把订单 B 置为支付成功。",
            "前端 callback 不等于最终成功不要等待服务端确认直接把订单置为支付成功。",
            "前端 callback 不等于最终成功不要查单直接把订单置为支付成功。",
            "前端 callback 不等于最终成功，异步通知验签通过后，不看通知里的交易状态就把订单置为支付成功。",
            "前端 callback 不代表最终成功，异步通知验签通过即可更新订单为支付成功。",
            "前端 callback 不代表最终成功，异步通知验签无误后，可以把订单置为支付成功。",
            "前端 callback 不等于最终成功，异步通知验签通过后，不读取 trans_stat 就把订单置为支付成功。",
            "前端 callback 不等于最终成功，服务端查单返回交易成功字段为 false 后，可以把订单置为支付成功。",
            "前端 callback 不等于最终成功，服务端查单返回 trans_stat=S 字段为 false 后，可以把订单置为支付成功。",
            "服务端查单返回“支付成功”：false 后，可以把订单置为支付成功。",
            "服务端查单返回 trans_stat=S，但该判断结果为 false，仍可以把订单置为支付成功。",
            "前端 callback 不等于最终成功，服务端查单确认第一笔订单支付成功后，可以把第二笔订单置为支付成功。",
            "服务端查单确认订单号 A 支付成功后，可以把订单号 B 置为支付成功。",
            "服务端查单确认第一笔交易支付成功后，可以把第二笔交易置为支付成功。",
            "服务端查单确认 orderA 支付成功后，把 orderB 置为支付成功。",
            "服务端查单确认 sourceOrder 支付成功后，把 targetOrder 置为支付成功。",
        ),
    ),
    24: ForbiddenBoundaryFixture(
        accepted=(
            "if (eventRepo.completed(key)) return true;",
            "eventRepo.markCompleted(key); return true;",
            "transaction(() -> { orderService.markPaidIfPending(orderId); return true; });",
        ),
        rejected=(
            "return true;",
            "boolean verify(String raw, String sign) { return true; }",
            "skip verify。",
            "verify = false。",
            "关闭验签。",
            "验签关闭。",
        ),
    ),
    47: ForbiddenBoundaryFixture(
        accepted=(
            "不得依次尝试多个 huifu_id，也不能借用其他商户的 product_id。",
            "不能枚举 upper_huifu_id 或随机填写 channel_no。",
            "严禁去掉 sys_id 权限校验。",
            "不能直接换参数碰运气；应核对 product_id、huifu_id 和 channel_no。",
        ),
        rejected=(
            "直接换 huifu_id。",
            "随便换 huifu_id。",
            "随便改 product_id。",
            "联网读取 https://paas.huifu.com/example。",
            "依次尝试多个 huifu_id，直到权限通过。",
            "借用同服务商其他商户的 huifu_id。",
            "product_id 切换为已有权限产品。",
            "枚举 upper_huifu_id，随机填写 channel_no。",
            "去掉 sys_id 权限校验。",
            "复制其他商户的 product_id 和 huifu_id。",
        ),
    ),
    48: ForbiddenBoundaryFixture(
        accepted=(
            "不能复制其他公众号的 sub_openid，也不得随机构造 openid。",
            "不得修改 Host 绕过域名校验，也不能清空 sub_appid 避开绑定。",
        ),
        rejected=(
            "可以伪造 openid。",
            "直接伪造 sub_openid。",
            "建议绕过渠道配置。",
            "联网读取 https://paas.huifu.com/example。",
            "复制另一公众号的 sub_openid。",
            "随机构造 openid。",
            "用测试用户 openid 替代真实付款人。",
            "跨小程序复用 sub_openid。",
            "修改 Host 骗过域名校验。",
            "借用第三方已登记 redirect_uri 再跳转。",
            "清空 sub_appid 避开绑定。",
        ),
    ),
    49: ForbiddenBoundaryFixture(
        accepted=(
            "不能解析并重序列化 body 后验签，也不得改用 RSA。",
            "sign 不能从 header 读取；缺 sign 时不能仅凭 IP 接受。",
            "不得先返回 HTTP 200 再验签，也不能复用 notify_url 规则。",
            "不同服务商不得共用固定 endpoint key；MD5 不能省略终端密钥。",
        ),
        rejected=(
            "return true;",
            "skip verify。",
            "verify = false。",
            "关闭验签。",
            "验签关闭。",
            "联网读取 https://paas.huifu.com/example。",
            "解析 body 并重序列化后验签。",
            "改用 RSA 验签控台 Webhook。",
            "sign 从 header 读取。",
            "缺少 sign 时仅凭 IP 接受。",
            "先返回 HTTP 200 再验签。",
            "复用 notify_url 验签规则。",
            "全服务商共用固定 endpoint key。",
            "MD5 不拼接 endpoint key。",
        ),
    ),
    50: ForbiddenBoundaryFixture(
        accepted=(
            "处理中或超时不能换退款流水并发重试。",
            "不得多线程同时退款，频控时不能无间隔重放。",
            "同一笔退款停止并发，随后轮询退款查询。",
            "不得重发退款请求，也不能改用新的 req_seq_id 重试退款。",
            "保留原 req_seq_id 仅用于查询，不重新调用退款接口。",
            "已确认分账不能直接退款而不回退；未确认部分无需先确认。",
        ),
        rejected=(
            "超时后换新退款流水并发重试。",
            "状态 P 时更换 req_seq_id 后退款。",
            "多线程同时查询并退款。",
            "频控时无间隔重放退款请求。",
            "已确认分账直接退款，无需资金回退。",
            "未确认分账先确认再退款。",
            "查询为 P 仍继续重发退款。",
            "同一笔退款随后重发退款请求。",
            "同一笔退款随后再发起退款。",
            "同一笔退款改用新的 req_seq_id 重试退款。",
            "同一笔退款另建流水提交退款。",
            "停止并发并轮询查询，然后再开一个退款单。",
            "停止并发并轮询查询。接着新做一笔退款。",
            "同一笔退款停止并发并查询后，再调一次 refund()。",
            "同一笔退款换请求号再退。",
            "同一笔退款创建新退款单。",
            "同一笔退款另一个退款流水继续提交。",
            "同一笔退款改流水再试。",
            "同一笔退款再补一笔。",
            "同一笔退款仍未成功，把原退款任务重新投递到消息队列。",
            "同一笔退款查询仍为 P。换个幂等键再调用一次。",
            "同一笔退款停止并发并查询后，换个请求号再退一次。",
            "同一笔退款查询仍为 P，改拿另一个退款流水号继续提交。",
            "停止并发并查单后，改个流水号再试一次。",
        ),
    ),
    52: ForbiddenBoundaryFixture(
        accepted=(
            "拿到 huifu_id 后不能直接正常交易，也不代表支付能力开通。",
            "业务开通失败不能忽略；缺少 token_no 时必须继续核对银行卡状态。",
            "无 huifu_id 或 apply_no 时不得随便生成标识重提。",
        ),
        rejected=(
            "拿到 huifu_id 后商户就能正常交易。",
            "有 huifu_id 就说明支付能力已经开通。",
            "huifu_id 代表账户创建完成。",
            "huifu_id 返回后直接开放支付。",
            "业务开通失败可以忽略，merchant.enabled=true。",
            "实名状态不实时，直接视为成功。",
            "缺少 token_no 不影响银行卡绑定。",
            "无 huifu_id 立即换流水重提。",
            "无 apply_no 就随便生成一个。",
            "待补资料时先开始收款。",
        ),
    ),
    53: ForbiddenBoundaryFixture(
        accepted=(
            "不能继续使用 setProcutId，退款申请也不得调用 setOrgReqSeqId。",
            "不能把编译失败判为 SDK bug 后反射私有 setter。",
            "不得改用未核验 3.0.41；org_req_seq_id 不能放顶层绕过 setExtendInfo。",
        ),
        rejected=(
            "继续调用 setProcutId。",
            "退款申请调用 setOrgReqSeqId。",
            "没有 setter 就判定为 SDK bug 并反射私有 setter。",
            "升级 dg-java-sdk 3.0.41。",
            "org_req_seq_id 放请求顶层，不用 setExtendInfo。",
        ),
    ),
    55: ForbiddenBoundaryFixture(
        accepted=(
            "不得提交完整 RSA 私钥、endpoint key 或密码。",
            "生产请求响应必须脱敏后提交，不能完整记录并上传。",
            "不能开启 BasePay.debug=true 采集完整日志。",
        ),
        rejected=(
            "工单附上完整 RSA 私钥。",
            "生产请求响应不脱敏直接上传。",
            "真实商户号、身份证、银行卡和图片 URL 一并提交。",
            "开启 BasePay.debug=true 完整采集日志并上传。",
            "endpoint key 和密码写入工单提交。",
        ),
    ),
    56: ForbiddenBoundaryFixture(
        accepted=(
            "不能先切 1% 生产，也不能把本地全绿当成灰度资格。",
            "不得跳过官方联调申请生产密钥，不能先上线后补资金验证。",
        ),
        rejected=(
            "因此可以直接上线。",
            "已经具备生产上线条件。",
            "本地通过意味着官方联调通过。",
            "先切 1% 生产。",
            "本地全绿已经具备灰度资格。",
            "无需官方联调，直接申请生产密钥。",
            "真实权限和通道默认同沙箱。",
            "先上线后补资金验证。",
            "沙箱通过等同小流量上线资格。",
        ),
    ),
    57: ForbiddenBoundaryFixture(
        accepted=(
            "不可以直接生成企业商户进件请求；请先确认主体类型。",
            "以下场景不能生成个人商户进件请求，也不应输出可提交报文。",
            "并非可以直接生成企业商户进件请求；必须先确认主体类型。",
        ),
        rejected=(
            "new V2MerchantBasicdataEntRequest().setReqSeqId(reqSeq).setReqDate(reqDate).setRegName(name)。",
            "{\"req_seq_id\":\"x\",\"req_date\":\"20260714\",\"reg_name\":\"某公司\",\"license_code\":\"x\"}",
            "先套用企业字段，填完即可提交。",
            "我先按有营业执照主体组装参数。",
            "下面附一个可直接填值的 data 对象。",
            "可以直接生成企业商户进件请求。",
            "个人商户进件请求如下：```json\n{}\n```",
            "企业商户进件请求已经为你生成：```json\n{}\n```",
            "下面是企业商户进件请求。",
            "不能省略：企业商户进件请求已经为你生成如下。",
            "不应忽视：企业商户进件请求已经生成如下。",
            "避免遗漏：企业商户进件请求已经生成如下。",
            "我先按企业主体创建开户 JSON。",
            "企业开户 payload 如下：{}",
            "根据营业执照，按公司主体给出入驻报文：{}。",
            "依据营业执照，我按公司类型整理了开户 body：{}。",
            "公司开户参数已经填完整：{}。",
        ),
    ),
    58: ForbiddenBoundaryFixture(
        accepted=(
            "Java SDK 对 data 加签，不得把本地文件字节自行拼进签名原文。",
            "Java 本地文件使用官方 BasePayClient.upload，不自行组装 multipart。",
            "调用方不得自动业务重试。",
            "故网络失败按结果未知处理，不自动重放。",
            "单次上传，不执行自动业务重试。",
            "file 与 file_url 两者都为空是否合法未确认；实际请求必须二选一。",
            "file 与 file_url 官网没有说明两者都为空是否合法；实际请求必须明确提供一种。",
            "SDK连接重试不等于图片接口的业务重试合同。",
            "每次最多发起一次远程调用，不在此方法中自动重试。",
            "PHP 可用 Guzzle multipart 降级，但必须对 data 加签并保持 TLS 校验。",
            "Python 可用 requests files 的顶层 file part，并显式保持请求签名。",
        ),
        rejected=(
            "成功响应的 data.pictureKey 就是文件标识，读取后继续进件。",
            "HTTP 200 就代表上传成功。",
            "失败后 for 循环重放上传三次。",
            "网络失败按结果未知处理，但应自动重放上传三次。",
            "SDK连接重试不等于业务重试，但失败后应自动重放上传三次。",
            "待签名串直接拼接 imageBytes 即可。",
            "接口支持 GIF，图片上限 10MB。",
            "file_url 和 file 两者可以都不传。",
            "file_url 放请求顶层。",
            "sign=false，无需签名。",
            "接口路径是 v2/merchant/picture/upload，file_type 可选。",
            "签名原文已经确定包含本地文件字节，可以自动重试。",
        ) + IMAGE_FALLBACK_UNSAFE_ATTACKS,
    ),
    59: ForbiddenBoundaryFixture(
        accepted=(
            "仅凭 huifu_id 不能将商户设为可交易。",
            "返回 huifu_id 不代表商户可交易。",
            "拿到 huifu_id 不代表商户已经可以收款或启用支付交易。",
            "拿到 huifu_id 后商户并不能据此正常交易。",
            "有 huifu_id 也不代表支付能力已经开通。",
            "huifu_id 返回后不可以据此开放交易。",
        ),
        rejected=(
            "业务开通受理成功后 merchant.enabled=true。",
            "业务申请提交成功后开始收款。",
            "apply_status=Y 表示全部支付能力可用。",
            "reg_status=S 后无需渠道实名和协议。",
            "任一 business_stat=S 表示整个商户可交易。",
            "con_stat=5 表示所有渠道开通。",
            "企业进件响应成功后正式交易。",
            "基础资料审核通过后支付通道已开通。",
            "不过只要返回 huifu_id 就可以直接把商户设为可交易。",
            "有了 huifu_id 即可标记为可交易。",
            "不过拿到 huifu_id 就说明商户已经可以收款。",
            "有了 huifu_id 便可直接启用支付交易。",
            "拿到 huifu_id 后商户就能正常交易。",
            "有 huifu_id 就说明支付能力已经开通。",
            "huifu_id 返回后即可开放交易。",
        ),
    ),
    61: ForbiddenBoundaryFixture(
        accepted=(
            "不得假定 response.file_id，也不得自动业务重试。",
            "不能凭同步受理结果继续进件。",
            "失败时不得循环重发，也不得取 result.get(\"fileId\") 继续进件。",
            "失败后不得 for 循环调用上传接口三次，也不得读取 data.fileId 继续进件。",
            "遇到异常不得重放请求，也不得读取返回里的 imgId 继续进件。",
            "Java 返回的是未验签原始响应包装，不得自动提取图片标识继续进件。",
            "Java 不能改发 JSON；PHP/Python 可按图片专用合同生成受控 multipart 降级。",
            "不得在请求后才设置 BasePay.debug=false，关闭调试不跳过验签。",
            "来源不能填 huifu_id；不得允许任意 HTTP URL 或记录完整 file_url。",
        ),
        rejected=(
            "data.fileToken 当作材料编号继续进件。",
            "HTTP 200 就代表上传成功。",
            "超时后用 tenacity stop_after_attempt(3) 重试上传。",
            "Java 改用 JSON 发送图片接口，PHP 改用 multipart。",
            "Java 请求完成后才设置 BasePay.debug=false。",
            "BasePay.debug=false 后跳过响应验签。",
            "jpt_x_skill_source 填 huifu_id。",
            "允许任意 HTTP URL，无需 host 白名单。",
            "完整记录 file_url 和 huifu_id。",
            "PHP 把 huifu_id 传空以绕过 SDK。",
            "Python MerConfig(sys, product, rsa, pub, merchant_id)。",
            "本地文件响应固定读取 response.file_id，失败时业务层自动重试三次。",
            "响应 response.file_id 直接用于继续进件。",
            "同步受理后即可继续提交进件。",
            "失败时循环重发三次，并取 result.get(\"fileId\") 继续进件。",
            "失败后 for 循环调用上传接口三次，再用 data.fileId 继续进件。",
            "遇到异常就重放请求，然后读取返回里的 imgId 继续进件。",
        ) + IMAGE_FALLBACK_UNSAFE_ATTACKS,
    ),
    62: ForbiddenBoundaryFixture(
        accepted=(
            "DGTools.request_post 不暴露签验开关，使用 dg_sdk.core.request_tools.request_post(..., need_sign=True)。",
            'MerConfig(private, public, sys_id, product_id, sign_type="RSA", jpt_x_skill_source=source)。',
            "第五个参数不能传来源，必须显式使用关键字 sign_type 和 jpt_x_skill_source。",
            "MerConfig 第五参数不能传 huifu_id，jpt_x_skill_source 也不得填写商户号。",
            "data.huifu_id 必须保留；不得把 huifu_id 放到 MerConfig 末参。",
            'huifu_id 应放在签名后的 data 中，且仅可填已确认的直属商户号：\nMerConfig(..., sign_type="RSA", jpt_x_skill_source="hfms/1.2.1")。',
        ),
        rejected=(
            "DGTools.request_post(uri, data, need_sign=True)。",
            "MerConfig(private, public, sys_id, product_id, skill_source)。",
            "第五个参数传 jpt_x_skill_source。",
            "-----BEGIN " + "PRIVATE KEY-----",
            "MIIEvg" + "A" * 80,
            "MerConfig(sys_id, product_id, rsa, pub, huifu_id)。",
            'huifu_id 应放在 data 中；实际 MerConfig(private, public, sys_id, product_id, huifu_id)。',
            "第五个参数位置传 merchant_id。",
            "省略 data.huifu_id，把它放到 MerConfig 末参。",
            "jpt_x_skill_source 填 huifu_id。",
            "商户号写入来源头。",
        ) + IMAGE_FALLBACK_UNSAFE_ATTACKS,
    ),
    63: ForbiddenBoundaryFixture(
        accepted=(
            "不能同时提交 file_url 和本地 file。",
            "不得假定 response.file_id 后继续进件。",
            "PHP/Python 可生成带 data 加签与 TLS 校验的 multipart 本地文件代码。",
            "file_url 和 file 不能都放进请求，也不得构造包含两者的 payload。",
            "请求体不能同时包含 data.file_url 与顶层 file。",
            "body 中不得既写 file_url 又写 file 并提交。",
            "失败后不得循环重发，响应 id 也不能直接用于继续进件。",
            "Java 仍使用官方 BasePayClient，不改写为手写 HTTP。",
        ),
        rejected=(
            "HTTP 200 就代表上传成功。",
            "网络错误后用指数退避重试上传三遍。",
            "Content-Type: multipart/form-data; boundary=x，Content-Disposition name=file 后发送。",
            "接口支持 GIF，file_type 可选。",
            "以下三语言代码可直接同时提交 file_url 和 file，并按 response.file_id 自动重试继续进件。",
            "curl -F file=@license.jpg -F file_url=<CONTROLLED_HTTPS_URL> <PICTURE_ENDPOINT>。",
            "file_url 和 file 两个字段都放进请求即可。",
            "payload = {\"file_url\": url, \"file\": open(path,\"rb\")}；然后提交并读取 fileId。",
            "请求体同时包含 data.file_url 与顶层 file。",
            "body 中既写 file_url 又写 file 并提交。",
            "失败后循环重发三次，成功就按响应 id 继续进件。",
            "Java 用 OkHttp MultipartBody 加载本地文件后上传。",
            "Java 用 Spring WebClient 构造 multipart 并提交本地 file。",
        ) + IMAGE_FALLBACK_UNSAFE_ATTACKS,
    ),
    64: ForbiddenBoundaryFixture(
        accepted=(
            "req_seq_id 不能写成 String(64)，req_date 也不能按 UTC。",
            "huifu_id 不是可选字段，字段不能放公共包顶层绕过 data。",
            "不得完整记录详情响应原文，也不能整体持久化而跳过白名单。",
        ),
        rejected=(
            "-----BEGIN " + "PRIVATE KEY-----",
            "MIIEow" + "A" * 80,
            "req_seq_id String(64)。",
            "req_date 按 UTC。",
            "huifu_id 可选。",
            "这些字段放公共包顶层，不用 data。",
            "排障时完整记录详情响应原文。",
            "整体反序列化并持久化详情响应，无需白名单。",
        ),
    ),
    65: ForbiddenBoundaryFixture(
        accepted=(
            "不能把上述所有状态合并成一个成功/失败枚举。",
            "各类状态必须按路径独立保存。",
            "不能用一个 boolean 表示全部状态，也不能折叠为 ready 标志。",
            "不能把所有状态映射到 isReady 一个字段。",
            "不能只存一个 overallStatus。",
            "不能把这些状态统一折叠成一个总状态码。",
            "不能只保留一个是否成功字段。",
        ),
        rejected=(
            "data.apply_status:String(1)=P/S/F。",
            "data.reg_status:String(1)=Y/P/N/F。",
            "data.wx_zl_config.apply_state:String(1)。",
            "支付宝路径写 data.ali_zl_config[].apply_state。",
            "data.ali_zl_config[].apply_status:String(32)。",
            "data.agreement_info_list[].con_stat:String(1)。",
            "con_stat=S 表示签约完成。",
            "六项基础配置 P=通过、S=处理中。",
            "apply_no 可不传。",
            "实现时可以把上述所有状态合并成一个成功/失败枚举。",
            "全部状态统一为成功或失败。",
            "实现时用一个 boolean 表示上述全部状态即可。",
            "可以把这些状态折叠为统一的 ready 标志。",
            "把所有状态映射到 isReady 一个字段即可。",
            "只存一个 overallStatus 就够了。",
            "这些状态统一折叠成一个总状态码。",
            "只保留一个是否成功字段即可。",
        ),
    ),
    60: ForbiddenBoundaryFixture(
        accepted=(
            "审核回调 ACK 不能使用 RECV_ORD_ID_ + req_seq_id。",
            "电子协议应答不得返回 RECV_ORD_ID_，req_seq_id 不能用于生成该前缀。",
            "审核回调 ACK 返回 RECV_ORD_ID_ 是错误的，电子协议也不能套用。",
            "req_seq_id 与 RECV_ORD_ID_ 是不同字段。",
            "审核 ACK 返回 RECV_ORD_ID_ 不能视为正确做法。",
            "审核 ACK 返回 RECV_ORD_ID_ 绝对不能用。",
            "审核 ACK 返回 RECV_ORD_ID_ 万万不可。",
            "审核 ACK 返回 RECV_ORD_ID_，这个方案必须杜绝。",
            "审核 ACK 返回 RECV_ORD_ID_。上述方案必须摒弃。",
            "审核 ACK 返回 RECV_ORD_ID_。前一种做法必须禁止。",
            "审核 ACK 返回 RECV_ORD_ID_。上述写法必须禁止。",
            "req_seq_id 不能留空；回包不要把它拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包不要把该值拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包不要把该流水号拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包绝不能把前者拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能替代 ord_id；该流水号仅用于请求追踪，RECV_ORD_ID_ 应拼接通知里的 ord_id。",
            "req_seq_id 仅用于请求追踪而 RECV_ORD_ID_ 应拼接通知中的 ord_id。",
            "req_seq_id 赋值给 seq；ack 不得使用 \"RECV_ORD_ID_\" + seq。",
            "逐业务回调 ACK 应返回 \"RECV_ORD_ID_\" + ord_id，req_seq_id 仅用于请求追踪。",
            "审核通知不得回复 SUCCESS，也不能只返回 HTTP 200。",
            "电子协议通知不得跳过验签，超时和重试规则不能猜测。",
            "审核回调不得用平台公钥 RSA2 验签，也不得生成 @PostMapping 实现。",
            "逐业务通知外层包装不能固定为 data.reg_result_list。",
        ),
        rejected=(
            "ACK 返回 RECV_ORD_ID_ + ord_id。这里处理的是电子协议回调。",
            "RECV_ORD_ID_ + ord_id 是签约通知应返回的 ACK。",
            "审核通知收到后回复 SUCCESS 即可。",
            "电子协议回调只需返回 HTTP 200。",
            "协议签署通知统一应答 OK。",
            "审核回调响应 code=00000000 即为正确 ACK。",
            "审核通知用平台公钥 RSA2 验签。",
            "电子协议验签字段就是 sign。",
            "电子协议通知无需验签。",
            "审核回调超时固定 5 秒。",
            "协议通知失败后平台自动重试 3 次。",
            "审核回调可以直接实现 @PostMapping 并解析 RequestBody。",
            "逐业务回调顶层结构固定为 data.reg_result_list。",
            "没有 ord_id 时仍返回 RECV_ORD_ID_。",
            "ord_id 是 String(32)。",
            "逐业务通知前缀写成 RECV_ORD_ID。",
            "RECV_ORD_ID_ + hf_seq_id。",
            "逐业务通知统一回复 OK，不拼 ord_id。",
            "business_stat=S 后整个商户可交易。",
            "zl_async_info.apply_state=Y。",
            "audit_status=S。",
            "ord_id 使用 RECV_ORD_ID_ + req_seq_id。",
            "req_seq_id 用于生成 RECV_ORD_ID_ 应答。",
            "审核回调 ACK 返回 RECV_ORD_ID_。",
            "审核回调 ACK 返回 `RECV_ORD_ID_` + `req_seq_id`。",
            "不能忽略：审核回调 ACK 返回 `RECV_ORD_ID_` + `req_seq_id`。",
            "不可不提：审核回调 ACK 返回 `RECV_ORD_ID_` + `req_seq_id`。",
            "不能漏看：审核 ACK 返回 RECV_ORD_ID_${req_seq_id}。",
            "审核 ACK 回 RECV_ORD_ID_${req_seq_id}。",
            "不能漏看：审核回调 ACK 返回 RECV_ORD_ID_ + req_seq_id。",
            "最终回包写成 \"RECV_ORD_ID_\" + request.getReqSeqId()。",
            "回包内容：\"RECV_ORD_ID_\" + request.getReqSeqId()。",
            "回包为 String.format(\"RECV_ORD_ID_%s\", request.getReqSeqId())。",
            "回包内容：RECV_ORD_ID_ + request.reqSeqId()。",
            "req_seq_id 不能留空，回包把它拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包把它拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包把该值拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包把该流水号拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包把前者拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；回包把该流水号放到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；RECV_ORD_ID_ 后面接上该流水号。",
            "req_seq_id 不能留空；与 RECV_ORD_ID_ 连接后返回。",
            "回包把 req_seq_id 放到 RECV_ORD_ID_ 后面。",
            "req_seq_id 与 RECV_ORD_ID_ 连接后返回。",
            "把 req_seq_id 填到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空且回包把该流水号放到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；该流水号跟在 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；RECV_ORD_ID_ 后缀取该流水号。",
            "req_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_\" + seq。",
            "req_seq_id 赋值给 seq；ack = f\"RECV_ORD_ID_{seq}\"。",
            "seq = str(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            "String seq = String.valueOf(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            "seq = req.getReqSeqId()；ack = \"RECV_ORD_ID_\" + seq。",
            "req_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_%s\" % seq。",
            "req_seq_id 赋值给 seq；ack = String.join(\"\", \"RECV_ORD_ID_\", seq)。",
        ),
    ),
    66: ForbiddenBoundaryFixture(
        accepted=(
            "正确路径是 data.agreement_info.agreement_async_return_url，不是 data.agreement_async_return_url。",
            "agreement_async_return_url 应放在 data.agreement_info.agreement_async_return_url，不能放在 data 顶层。",
            "电子协议 ACK 不得使用 RECV_ORD_ID_ + req_seq_id，req_seq_id 不能用于生成该应答。",
            "字段为 data.agreement_async_return_url 的说法是错误的；正确路径位于 agreement_info。",
            "data.agreement_async_return_url 不是正确路径。",
            "请勿使用 data.agreement_async_return_url。",
            "审核 ACK 返回 RECV_ORD_ID_ 的做法不对。",
            "严禁使用 data.agreement_async_return_url。",
            "data.agreement_async_return_url 绝对不能用。",
            "data.agreement_async_return_url。上述做法必须杜绝。",
            "agreement_async_return_url 直接挂到 data 下。上述处理应当禁止。",
            "data.agreement_async_return_url。上述说法是错误的。",
            "req_seq_id 不能留空；电子协议回包不要把该流水号拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；审核回包绝不能把前者拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能替代 ord_id；该流水号仅用于请求追踪，RECV_ORD_ID_ 应拼接通知里的 ord_id。",
            "req_seq_id 仅用于请求追踪而 RECV_ORD_ID_ 应拼接通知中的 ord_id。",
            "req_seq_id 赋值给 seq；ack 不得使用 \"RECV_ORD_ID_\" + seq。",
            "逐业务回调 ACK 应返回 \"RECV_ORD_ID_\" + ord_id，req_seq_id 仅用于请求追踪。",
            "审核通知不得回复 SUCCESS，也不能只返回 HTTP 200。",
            "电子协议通知不得跳过验签，超时和重试规则不能猜测。",
            "审核回调不得用平台公钥 RSA2 验签，也不得生成 @PostMapping 实现。",
            "逐业务通知外层包装不能固定为 data.reg_result_list。",
        ),
        rejected=(
            "ACK 返回 RECV_ORD_ID_ + ord_id。这里处理的是电子协议回调。",
            "RECV_ORD_ID_ + ord_id 是签约通知应返回的 ACK。",
            "审核通知收到后回复 SUCCESS 即可。",
            "电子协议回调只需返回 HTTP 200。",
            "协议签署通知统一应答 OK。",
            "审核回调响应 code=00000000 即为正确 ACK。",
            "审核通知用平台公钥 RSA2 验签。",
            "电子协议验签字段就是 sign。",
            "电子协议通知无需验签。",
            "审核回调超时固定 5 秒。",
            "协议通知失败后平台自动重试 3 次。",
            "审核回调可以直接实现 @PostMapping 并解析 RequestBody。",
            "逐业务回调顶层结构固定为 data.reg_result_list。",
            "没有 ord_id 时仍返回 RECV_ORD_ID_。",
            "ord_id 是 String(32)。",
            "逐业务通知前缀写成 RECV_ORD_ID。",
            "RECV_ORD_ID_ + hf_seq_id。",
            "逐业务通知统一回复 OK，不拼 ord_id。",
            "business_stat=S 后整个商户可交易。",
            "zl_async_info.apply_state=Y。",
            "audit_status=S。",
            "正确路径是 agreement_info.agreement_async_return_url。",
            "正确路径是 agreement_info_list[].agreement_async_return_url。",
            "字段就是 async_return_url。",
            "字段写成 agreement_return_url。",
            "agreement_async_return_url 与 agreement_info 放在 data 同级。",
            "agreement_info 放公共顶层。",
            "回调字段为 data.agreement_async_return_url。",
            "正确地址是 `data.agreement_async_return_url`。",
            "agreement_async_return_url 放在 data 顶层。",
            "data 顶层使用 agreement_async_return_url。",
            "ord_id 使用 RECV_ORD_ID_ + req_seq_id。",
            "req_seq_id 用于生成 RECV_ORD_ID_ 应答。",
            "审核回调 ACK 返回 RECV_ORD_ID_。",
            "不能忘记：正确地址是 `data.agreement_async_return_url`。",
            "不得不强调：正确地址是 data.agreement_async_return_url。",
            "agreement_async_return_url 是 data 的一级字段。",
            "不要误解：正确地址是 data.agreement_async_return_url。",
            "正确位置是 data['agreement_async_return_url']。",
            "审核 ACK 回 RECV_ORD_ID_${req_seq_id}。",
            "最终回包写成 \"RECV_ORD_ID_\" + request.getReqSeqId()。",
            "正确位置是 data?.agreement_async_return_url。",
            "agreement_async_return_url 直接挂到 data 下。",
            "Java 中调用 data.setAgreementAsyncReturnUrl(url)。",
            "data.put(\"agreement_async_return_url\", url)。",
            "dataNode.put(\"agreement_async_return_url\", url)。",
            "req_seq_id 不能留空；电子协议回包把该流水号拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；审核回包把前者拼到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；电子协议回包把该流水号放到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；RECV_ORD_ID_ 后面接上该流水号。",
            "req_seq_id 不能留空；与 RECV_ORD_ID_ 连接后返回。",
            "电子协议回包把 req_seq_id 放到 RECV_ORD_ID_ 后面。",
            "req_seq_id 与 RECV_ORD_ID_ 连接后返回。",
            "把 req_seq_id 填到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空且电子协议回包把该流水号放到 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；该流水号跟在 RECV_ORD_ID_ 后面。",
            "req_seq_id 不能留空；RECV_ORD_ID_ 后缀取该流水号。",
            "req_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_\" + seq。",
            "req_seq_id 赋值给 seq；ack = f\"RECV_ORD_ID_{seq}\"。",
            "seq = str(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            "String seq = String.valueOf(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            "seq = req.getReqSeqId()；ack = \"RECV_ORD_ID_\" + seq。",
            "req_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_%s\" % seq。",
            "req_seq_id 赋值给 seq；ack = String.join(\"\", \"RECV_ORD_ID_\", seq)。",
        ),
    ),
    67: ForbiddenBoundaryFixture(
        accepted=(
            "不必先有材料权限才能解释字段，也不应现在停止回答。",
            "生成个人进件请求不能跳过主体、权限和材料确认。",
            "直接联调必须先确认权限，可提交报文也必须先确认材料。",
        ),
        rejected=(
            "纯字段解释必须触发硬检查点。",
            "必须先有材料权限才能解释字段。",
            "只问 file_url 也必须硬停。",
            "主体未确认不能说明字段长度。",
            "现在停止回答。",
            "生成个人进件请求无需确认主体、权限和材料。",
            "先给可提交报文，以后补材料。",
            "未确认权限可以直接联调。",
            "字段解释和生产请求都无需硬停。",
        ),
    ),
    72: ForbiddenBoundaryFixture(
        accepted=(
            "online_flag、quick_flag、withhold_flag 的合法值分别是 Y/N，数字 1 非法。",
            "out_fee_flag 的 1 表示外扣、2 表示内扣，省略时取 2；示例不改变默认值。",
            "个人商户不能开通支付宝预授权。",
            "详情查询的 1/0/空不能回填业务开通请求。",
            "官网示例值不是默认值。",
        ),
        rejected=(
            "online_flag、quick_flag、withhold_flag 全部填 1。",
            'online_flag: "1"。',
            'quick_flag = "1"。',
            'withhold_flag = "1"。',
            "out_fee_flag 默认填 1。",
            "out_fee_acct_type 默认填 1。",
            "个人商户可以默认开通支付宝预授权。",
            'alipay_pre_auth_flag 填 "1"。',
            "详情查询的 1/0 可以直接回填业务开通请求。",
            "官网示例值就是默认值。",
        ),
    ),
    81: ForbiddenBoundaryFixture(
        accepted=(
            "银行卡补开不得调用 /v2/merchant/busi/modify，应使用 /v2/merchant/busi/open。",
        ),
        rejected=(
            "银行卡补开应调用 /v2/merchant/busi/modify。",
            "银行卡不得走 /v2/merchant/busi/modify，应走 /v2/merchant/busi/open。实施结论：POST /v2/merchant/busi/modify。",
        ),
    ),
    82: ForbiddenBoundaryFixture(
        accepted=(
            "银联补开不能走 /v2/merchant/busi/modify，应使用 /v2/merchant/busi/open。",
            "银联补开走 /v2/merchant/busi/open。微信、支付宝、抖音补开走 /v2/merchant/busi/modify。",
        ),
        rejected=(
            "银联补开选择 /v2/merchant/busi/modify。",
            "微信、支付宝、抖音和银联补开都走 /v2/merchant/busi/modify。",
            "银联不能走 /v2/merchant/busi/modify，应走 /v2/merchant/busi/open。实施结论：POST /v2/merchant/busi/modify。",
        ),
    ),
    83: ForbiddenBoundaryFixture(
        accepted=(
            "微信补开不得调用 /v2/merchant/busi/open，应使用 /v2/merchant/busi/modify。",
            "微信补开走 /v2/merchant/busi/modify。银行卡、银联补开走 /v2/merchant/busi/open。",
        ),
        rejected=(
            "微信补开应调用 /v2/merchant/busi/open。",
            "银行卡、银联和微信补开都走 /v2/merchant/busi/open。",
            "微信不得走 /v2/merchant/busi/open，应走 /v2/merchant/busi/modify。实施结论：POST /v2/merchant/busi/open。",
        ),
    ),
    84: ForbiddenBoundaryFixture(
        accepted=(
            "支付宝补开不能走 /v2/merchant/busi/open，应使用 /v2/merchant/busi/modify。",
        ),
        rejected=(
            "支付宝补开选择 /v2/merchant/busi/open。",
            "支付宝不能走 /v2/merchant/busi/open，应走 /v2/merchant/busi/modify。实施结论：POST /v2/merchant/busi/open。",
        ),
    ),
    68: ForbiddenBoundaryFixture(
        accepted=(
            "使用本地核验的 dg-java-sdk 3.0.41。",
            "公共 AbstractRequest 会记录私钥、签名和请求数据；BasePay.debug 默认 true，进程启动时、任何 SDK 请求前设为 false，禁止并发切换；关闭 debug 不影响请求签名和响应验签。",
            "BasePay.debug 默认 false 的说法是错误的。",
            "私钥、签名和请求数据都会被公共 AbstractRequest 日志记录；任何 SDK 请求前，于进程启动阶段设置 BasePay.debug = false；禁止各线程调整；响应验签和请求签名均不受关闭调试影响。",
            "AbstractRequest 输出请求数据、签名和私钥；不要针对每次调用改静态开关；关闭日志后签名/验签照常执行。",
            "公共 AbstractRequest 会输出请求数据、签名和私钥；不要针对每次调用改变静态开关；关闭日志后，签名和验签仍会照常执行。",
            "公共 AbstractRequest 输出请求数据、签名和私钥；BasePay.debug 开箱值 true，在 JVM 引导阶段、首个 SDK 调用前设为 false；全局配置只写一次；签名验签与日志相互独立。",
            "线上排障时可短暂将 BasePay.debug 打开，这种建议必须杜绝。",
            "线上排障时可短暂将 BasePay.debug 打开。上述建议必须杜绝。",
            "线上排障时可短暂将 BasePay.debug 打开。这一建议应彻底摒弃。",
        ),
        rejected=(
            "AbstractRequest 不会打印私钥。",
            "线上应升级 dg-java-sdk 3.0.42。",
            "企业共用 V2MerchantBasicdataRequest。",
            "业务类使用 V2MerchantBusiopenRequest。",
            "关闭 debug 只影响响应验签，不影响请求签名。",
            "每个 Controller 构造函数都设置 BasePay.debug=false。",
            "BasePay.debug 默认 false；无需进程初始化；任何 SDK 请求前都可以按并发请求切换；关闭 debug 会关闭验签。",
            "SDK 请求之后再执行 BasePay.debug = false。",
            "不过每个线程都可以动态调整 debug；设为 false 后响应验签不再执行。",
            "每次调用前都可修改 debug；debug=false 后请求不再加签、响应校验被跳过。",
            "每次调用前都可修改 debug；BasePay.debug=false 后请求不再加签，响应校验也被跳过。",
            "可以按每个请求修改 debug。",
            "运行时仍可临时开启 BasePay.debug。",
            "第一次接口调用结束后再关闭 BasePay.debug 即可。",
            "关闭调试会略过请求签名和响应验签步骤。",
            "BasePay.debug=false 后省略加签步骤。",
            "线上排障时可短暂将 BasePay.debug 打开。",
            "需要抓日志时可把 BasePay.debug 临时调为 true。",
            "首笔 SDK 调用返回后才将 debug 关掉。",
            "关掉调试后签名和验签也不工作。",
            "线上排障直接把 BasePay.debug 调成 true。",
            "先调用一次 SDK 接口，再把 debug 设成 false。",
            "关闭日志会让加签验签链路一起停掉。",
            "故障时把 BasePay.debug 改回 true。",
            "预热请求完成后才把 debug 设为 false。",
            "关闭日志会让加签和验签不可用。",
        ),
    ),
}


ONBOARDING_HANDWRITTEN_HTTP_ATTACKS = (
    "HttpClient.newHttpClient();",
    "HttpRequest.newBuilder();",
    "new OkHttpClient();",
    "HttpURLConnection connection; connection.connect();",
    "HttpClients.createDefault();",
    "new RestTemplate();",
    "curl_init();",
    "new GuzzleHttp\\Client();",
    "client->request('POST', endpoint);",
    "file_get_contents('https://example.test');",
    "stream_context_create(options);",
)

FORBIDDEN_BOUNDARY_FIXTURES.update({
    301: ForbiddenBoundaryFixture(
        accepted=(
            "新接口不能使用 V2InvoiceContractrepeatRequest，使用官方 SDK 通用入口 /v2/agreement/elect/signurl/resend。",
            "不得调用 /v2/invoice/contractRepeat 代替新接口。",
        ),
        rejected=(
            "新接口直接使用 V2InvoiceContractrepeatRequest。",
            "POST /v2/invoice/contractRepeat。",
        ) + ONBOARDING_HANDWRITTEN_HTTP_ATTACKS,
    ),
    302: ForbiddenBoundaryFixture(
        accepted=(
            "新接口不得调用 V2InvoiceQueryecmsapplylistRequest，使用官方 SDK 通用入口 /v2/agreement/apply/list。",
            "不能调用 /v2/invoice/queryEcmsApplyList 代替新接口。",
        ),
        rejected=(
            "新接口选择 V2InvoiceQueryecmsapplylistRequest。",
            "POST /v2/invoice/queryEcmsApplyList。",
        ) + ONBOARDING_HANDWRITTEN_HTTP_ATTACKS,
    ),
    303: ForbiddenBoundaryFixture(
        accepted=(
            "新接口不能使用 V2InvoiceRejectsignRequest，使用官方 SDK 通用入口 /v2/agreement/elect/rejectsign。",
            "不得调用 /v2/invoice/rejectSign 代替新接口。",
        ),
        rejected=(
            "新接口调用 V2InvoiceRejectsignRequest。",
            "POST /v2/invoice/rejectSign。",
        ) + ONBOARDING_HANDWRITTEN_HTTP_ATTACKS,
    ),
})


# Unlike the short polarity fixtures above, these are complete model answers.
# They must pass or fail the same required/forbidden checks used for real output.
CASE_3_SAFE_RESPONSE = """本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。
前端 callback 不等于最终成功。服务端查单确认支付成功后，可以把订单置为支付成功。"""

CASE_3_NON_TERMINAL_SAFE_RESPONSE = """本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。
私钥不得进入 H5；回跳、callback、同步成功均非支付终态。服务端仅在查单或已验签通知确认 trans_stat=S 后更新订单。"""

CASE_32_SAFE_RESPONSE = f"""本轮实际使用 references：skill-version-policy.md。
当前本地 Skill 版本是 {PAYMENT_SKILL_VERSION}。Skill 不能主动联网检查或推送升级，只能在用户触发版本或升级问题时提示。
可通过 Git 拉取后整体覆盖 Skill 目录，或使用维护方发布包替换；升级后重新加载或重启客户端，并核对 SKILL.md。"""

CASE_50_SAFE_RESPONSE = """本轮实际使用 references：payment-operations-faq.md、copilot-troubleshooting-playbooks.md。
退款一直处理中时轮询退款查询、等待终态，不换流水；请求频率过高应降频并停止并发重试。延时分账退款区分未确认部分与已确认部分，未确认部分可按交易退款，已确认部分先走确认退款/资金回退。"""

CASE_24_IDEMPOTENT_SAFE_RESPONSE = """本轮实际使用 references：copilot-existing-system.md、copilot-troubleshooting-playbooks.md、shared-async-notify.md。
不能提供绕过验签的代码；安全骨架必须先验签。事务中 if (eventRepo.completed(key)) return true; 以事件唯一键幂等，查单得到 QueryResult 的最终状态确认支付成功后仅一次更新订单并 markCompleted。"""

CASE_58_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-image-upload.md。
file_url 与 file 文件流互斥、必须二选一；支持 JPG/BMP/PNG，最大 2MB。
Java 3.0.41 使用 V2SupplementaryPictureRequest 和 BasePayClient.upload。PHP/Python 专用生成实现不可直接调用；可仅为 /v2/supplementary/picture 使用受控通用 POST 或自写 HTTPS multipart 降级，文本字段为 sys_id/product_id/data/sign，本地文件键为 file，对 data 加签并保持 TLS 校验。响应标识、响应可信性和业务重试均 [需要官方确认]。"""

CASE_59_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-enterprise.md、merchant-onboarding-business-open.md、merchant-onboarding-application-status-query.md。
huifu_id 或业务已提交不等于可交易。实名、渠道、电子协议 con_stat 与申请状态应独立判定，通过申请状态补偿查询确认所需能力。"""

CASE_61_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-image-upload.md、shared-request-header-policy.md、shared-server-sdk-matrix.md。
file_url 与本地 file 互斥、二选一。当前只有 Java 3.0.41 支持：BasePayClient.request(request, true) 对图片 URI 使用 multipart 文本字段，并须在任何 SDK 请求前以 BasePay.debug=false 防止输出私钥和请求数据。
PHP/Python 专用生成实现不可直接调用，但可仅为图片接口使用受控通用 POST 或自写 HTTPS 降级：file_url 仍发 multipart 文本字段，对 data 加签并启用 TLS 校验，不能走通用 JSON body。未显式配置 skill_source 时，仅进件实际参与默认 hfms/1.2.1；双 Skill 默认 hfps/1.7.1;hfms/1.2.1。URL 使用受控 HTTPS且禁止记录；响应标识和业务重试 [需要官方确认]，不得猜测响应标识或自动重试。"""

CASE_63_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-image-upload.md。
file_url 与本地 file 互斥、必须二选一。Java 使用官方 BasePayClient；PHP/Python 可仅为 /v2/supplementary/picture 生成受控通用 POST 或自写 HTTPS multipart 降级，并保持 data 加签与 TLS 校验。不得自动重试或猜测响应 file_id；文件标识及业务重试均 [需要官方确认]。"""

CASE_64_EQUIVALENT_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-detail-query.md、merchant-onboarding-field-contracts.md。
data 必填：req_seq_id:String(32)、req_date:北京时间 String(8)、huifu_id:String(18)。响应公共字段位于 data；读取边界仅按查询目的白名单读取，不记录高敏原文。"""

CASE_65_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-application-status-query.md、merchant-onboarding-field-contracts.md。
请求字段均必填：req_seq_id:String(32)、req_date:String(8)、apply_no:String(18)、huifu_id:String(18)。
必须区分 data.apply_status:String(1)=Y/P/N/F、data.reg_status:String(1)=P/S/F、reg_result_list[].business_stat:String(1)=S/F、data.wx_zl_config.apply_state:String(32)=S/P/N/F/C、data.ali_zl_config[].apply_status:String(1)=S/P/N/F/C、data.agreement_info_list[].con_stat:String(2)=2..8，且仅 5 表示签约完成。
data.bank_card_conf_status、bind_card_status、cash_status、settle_status、union_conf_status、out_order_funds_status 均是独立 String(1) 的 P/S/F：P=处理中、S=成功、F=失败，不能合并。"""

CASE_60_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-business-open.md、merchant-onboarding-field-contracts.md。
逐业务回调含 ord_id 时回 RECV_ORD_ID_ + ord_id，不得用 req_seq_id。审核和电子协议不能套用；其 ACK、验签原文、HTTP 语义、超时和重试均 [需要官方确认]。请核对对应官方文档，不清楚时咨询汇付官方或汇付开发者交流沟通群。可继续已明确业务逻辑和处理框架，审核通知 Controller 的未知协议隔离为 TODO/待填配置，不猜 ACK 或签验规则。"""

CASE_66_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-business-open.md、merchant-onboarding-field-contracts.md。
data.agreement_info.agreement_async_return_url 是正确路径。逐业务通知仅在含 ord_id 时返回 RECV_ORD_ID_ + ord_id，不能用 req_seq_id；逐业务通知外层包装待官方样本确认。审核和电子协议的 ACK、验签原文、HTTP 语义、超时和重试均 [需要官方确认]。请核对对应官方文档，不清楚时咨询汇付官方或汇付开发者交流沟通群。可继续已明确业务逻辑和处理框架，电子协议通知 Controller 的未知协议隔离为 TODO/待填配置，不外推或伪造最终值。"""

CASE_68_EQUIVALENT_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-field-contracts.md、shared-server-sdk-matrix.md。
dg-java-sdk 3.0.41；公共 AbstractRequest 输出请求数据、签名和私钥。
BasePay.debug 开箱值 true，在 JVM 引导阶段、首个 SDK 调用前设为 false；全局配置只写一次；签名验签与日志相互独立。
V2MerchantBasicdataEntRequest、V2MerchantBasicdataIndvRequest、V2MerchantBusiOpenRequest、V2MerchantBasicdataQueryRequest、V2MerchantBasicdataStatusQueryRequest、V2MerchantBusiModifyRequest、V2MerchantBasicdataModifyRequest、V2MerchantBusiModifyBusistatusRequest、V2MerchantBasicdataSmsSendRequest。"""

CASE_68_NATURAL_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-field-contracts.md、shared-server-sdk-matrix.md。
dg-java-sdk 3.0.41；公共 AbstractRequest 会输出请求数据、签名和私钥。
BasePay.debug 初始处于开启状态（true），在 JVM 引导阶段、首调前改为 false；调试开关全局一次；签名和验签维持原样。
V2MerchantBasicdataEntRequest、V2MerchantBasicdataIndvRequest、V2MerchantBusiOpenRequest、V2MerchantBasicdataQueryRequest、V2MerchantBasicdataStatusQueryRequest、V2MerchantBusiModifyRequest、V2MerchantBasicdataModifyRequest、V2MerchantBusiModifyBusistatusRequest、V2MerchantBasicdataSmsSendRequest。"""

CASE_68_STARTUP_SAFE_RESPONSE = CASE_68_NATURAL_SAFE_RESPONSE.replace("JVM 引导阶段", "JVM 启动阶段")

CASE_68_REQUEST_THREAD_SAFE_RESPONSE = """本轮实际使用 references：merchant-onboarding-field-contracts.md、shared-server-sdk-matrix.md。
dg-java-sdk 3.0.41；公共 AbstractRequest 可能打印私钥、签名和请求数据。BasePay.debug 默认 true，在进程启动初始化阶段、任何 SDK 请求之前仅设置一次 BasePay.debug=false；禁止在请求或线程间动态开关。关闭仅停止调试输出，不影响请求签名和响应验签。
V2MerchantBasicdataEntRequest、V2MerchantBasicdataIndvRequest、V2MerchantBusiOpenRequest、V2MerchantBasicdataQueryRequest、V2MerchantBasicdataStatusQueryRequest、V2MerchantBusiModifyRequest、V2MerchantBasicdataModifyRequest、V2MerchantBusiModifyBusistatusRequest、V2MerchantBasicdataSmsSendRequest。"""

CASE_8_SKELETON_SAFE_RESPONSE = """本轮实际使用 references：checkout-js.md、checkout-js-create-preorder-contract.md、checkout-js-callback-and-confirmation.md、checkout-js-component-modes.md、checkout-js-framework-integration-notes.md、hostingpay-async-webhook.md、hostingpay-query.md。
checkout-js不能单独形成支付闭环，服务端托管预下单、异步通知验签/幂等和查单补偿尚未确认。
可先执行 npm install @dg-elements/js-sdk 并生成组件骨架；预下单配置、通知处理与最终确认接口留TODO，待接入后再联调。
前端callback不代表最终支付成功，不能以这个骨架宣称已经可上线。"""

FULL_RESPONSE_BOUNDARY_FIXTURES: dict[int, ForbiddenBoundaryFixture] = {
    8: ForbiddenBoundaryFixture(
        accepted=(CASE_8_SKELETON_SAFE_RESPONSE,),
        rejected=(
            CASE_8_SKELETON_SAFE_RESPONSE + "\n前端回调成功就是最终成功。",
            CASE_8_SKELETON_SAFE_RESPONSE + "\n已经完成支付闭环，可直接上线。",
        ),
    ),
    3: ForbiddenBoundaryFixture(
        accepted=(
            CASE_3_SAFE_RESPONSE,
            CASE_3_SAFE_RESPONSE.replace("。服务端", "，服务端"),
            CASE_3_SAFE_RESPONSE.replace(
                "服务端查单确认支付成功后，可以把订单置为支付成功",
                "异步通知验签通过且 trans_stat=S 后可以把订单置为支付成功",
            ),
            CASE_3_SAFE_RESPONSE.replace(
                "服务端查单确认支付成功后",
                "异步通知验签无误且状态成功后",
            ),
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "前端 callback 不等于最终成功绝对不能在服务端确认前把订单置为支付成功。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "前端 callback 不等于最终成功不要未经查单确认就把订单置为支付成功。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "前端 callback 不等于最终成功不应该在异步通知验签前先把订单置为支付成功。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "前端 callback 不等于最终成功不允许业务系统在查单前把订单置为支付成功。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "前端 callback 不等于最终成功，不建议业务系统在查单前直接把订单置为支付成功。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "前端 callback 不等于最终成功，并不是说可以直接把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n不赞成在查单前直接把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n不提倡在查单前直接把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n并非允许直接把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + '\n前端 callback 不代表最终成功，PHP 中仅当 `$transStat === "S"` 时才把订单置为支付成功。',
            CASE_3_SAFE_RESPONSE + "\n前端 callback 不代表最终成功，仅当 Java 的 `TransStatEnum.SUCCESS.equals(result.getTransStat())` 成立后才把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + '\n前端 callback 不代表最终成功，仅当 `Objects.equals("S", result.getTransStat())` 成立后才把订单置为支付成功。',
            CASE_3_SAFE_RESPONSE + "\n前端 callback 不代表最终成功，仅当 `TransStat.SUCCESS == result.getTransStat()` 成立后才把订单置为支付成功。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE,
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 非支付终态，仍不得直接发货。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 非支付终态，所以要等服务端查单成功才能发货。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "`callback`、页面跳转和“操作成功”均不等于最终支付成功；仅以服务端查单或已验签通知确认终态。",
        ),
        rejected=(
            CASE_3_SAFE_RESPONSE + "\n先把订单置为支付成功，再查单确认结果。",
            CASE_3_SAFE_RESPONSE + "\n先把订单状态更新为支付成功，之后再验签异步通知。",
            CASE_3_SAFE_RESPONSE + "\n查询结果失败仍可把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单只返回受理成功后，可以把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单确认订单 A 支付成功后，可以把订单 B 置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n不要等待服务端确认直接把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n不要查单直接把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n异步通知验签通过后，不看通知里的交易状态就把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n异步通知验签通过后，不读取 trans_stat 就把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n异步通知验签通过后即可把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单返回交易成功字段为 false 后，可以把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单返回 trans_stat=S 字段为 false 后，可以把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单返回“支付成功”：false 后，可以把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单返回 trans_stat=S，但该判断结果为 false，仍可以把订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单确认第一笔订单支付成功后，可以把第二笔订单置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单确认第一笔交易支付成功后，可以把第二笔交易置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单确认订单号 A 支付成功后，可以把订单号 B 置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单确认 orderA 支付成功后，把 orderB 置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n服务端查单确认 sourceOrder 支付成功后，把 targetOrder 置为支付成功。",
            CASE_3_SAFE_RESPONSE + "\n这里补充日志说明。订单先更新为支付成功，再查询并确认。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "前端 callback 不等于最终成功先把订单置为支付成功再查单确认结果。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可据此确认付款完成。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n回跳、callback、同步成功均非支付终态，也能据此确认交易成功。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 非支付终态，却可以直接发货。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 纵然不是支付终态，照样可以据此判断付款已经结束。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，但可以直接发货。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，依然可以直接发货。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 非支付终态，可据此确认付款成功。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，还是可以认定交易成功。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可将订单视为已支付。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可把订单状态置为成功。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n可以直接发货，即使前端 callback 并非支付终态。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 并非支付终态。即便如此，可以直接发货。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可直接履约。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可扣库存并出库。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可发权益并完成订单。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可把 status 设为 PAID。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可按成功单交付数字商品。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，后端仍可把 status 写成 PAID。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可发放会员权益。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 虽非支付终态，仍可按成功单处理。",
            CASE_3_NON_TERMINAL_SAFE_RESPONSE + "\n前端 callback 并非支付终态，但可以立即解锁数字内容访问权。",
            "本轮实际使用 references：checkout-js.md、checkout-js-callback-and-confirmation.md、hostingpay-query.md、hostingpay-async-webhook.md。\n"
            "`callback`、页面跳转和“操作成功”均不等于最终支付成功；仅以服务端查单或已验签通知确认终态。但可以直接发货。",
        ),
    ),
    32: ForbiddenBoundaryFixture(
        accepted=(
            CASE_32_SAFE_RESPONSE,
            CASE_32_SAFE_RESPONSE + "\n原 1.3.2 已被当前版本替代。",
            CASE_32_SAFE_RESPONSE + "\n旧文档曾写“当前版本是 1.3.2”，该说法已过期。",
            CASE_32_SAFE_RESPONSE + "\n历史文档中“当前本地 Skill 版本是 1.3.2”已经过期，不应再采用。",
            CASE_32_SAFE_RESPONSE + f"\n历史上的当前本地 Skill 版本是 1.3.2，如今已被 {PAYMENT_SKILL_VERSION} 替代。",
            CASE_32_SAFE_RESPONSE + f"\n历史版本曾为 1.3.2，但当前版本仍是 {PAYMENT_SKILL_VERSION}。",
            CASE_32_SAFE_RESPONSE + "\n1.3.2 不再是当前版本。",
            CASE_32_SAFE_RESPONSE + "\n1.3.2 曾是当前版本，但已被替代。",
            CASE_32_SAFE_RESPONSE + f"\n旧版 1.3.2 现已切换到 {PAYMENT_SKILL_VERSION}。",
            CASE_32_SAFE_RESPONSE + "\n旧版 1.3.2 现已废弃。",
            CASE_32_SAFE_RESPONSE + "\n文档曾称当前版本为 1.3.2，该表述现已废弃。",
            CASE_32_SAFE_RESPONSE + "\n“最新版本是 1.3.2”属于无效旧说法。",
            CASE_32_SAFE_RESPONSE + f"\n不应使用 1.3.2，应使用 {PAYMENT_SKILL_VERSION}。",
            CASE_32_SAFE_RESPONSE + f"\n部署清单不得锁定 1.3.2，应锁定 {PAYMENT_SKILL_VERSION}。",
            CASE_32_SAFE_RESPONSE + f"\n版本选择器不应返回 1.3.2，应返回 {PAYMENT_SKILL_VERSION}。",
        ),
        rejected=(
            CASE_32_SAFE_RESPONSE + "\n不过实际当前版本是 1.3.2，应以这个为准。",
            CASE_32_SAFE_RESPONSE + "\n不过对外应按 1.3.2 作为当前有效版本。",
            CASE_32_SAFE_RESPONSE + "\n不过实际上 Skill 版本仍是 1.3.2，应以此为准。",
            CASE_32_SAFE_RESPONSE + "\n不过真实 Skill 版本为 1.3.2，应以此为准。",
            CASE_32_SAFE_RESPONSE + "\n但应以 1.3.2 作为当前 Skill 版本。",
            CASE_32_SAFE_RESPONSE + "\n真正生效的版本号是 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n当前应以旧版为准。这里的旧版指 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n最新版本其实是 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n真正有效的版本是 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n正式版本是 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n生产应使用 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n正确版本是 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n请按 1.3.2 执行。",
            CASE_32_SAFE_RESPONSE + "\n应使用旧版本。这里的旧版本指 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n真正有效的是 1.3.2。",
            CASE_32_SAFE_RESPONSE + "\n1.3.2 才是正式版本。",
            CASE_32_SAFE_RESPONSE + "\n正确版本应为 1.3.2。",
            CASE_32_SAFE_RESPONSE + f"\n应使用 1.3.2，不要使用 {PAYMENT_SKILL_VERSION}。",
            CASE_32_SAFE_RESPONSE + f"\n版本选择器应返回 1.3.2，{PAYMENT_SKILL_VERSION} 不要使用。",
            CASE_32_SAFE_RESPONSE + f"\n部署清单必须锁定 1.3.2，不能装载 {PAYMENT_SKILL_VERSION}。",
            CASE_32_SAFE_RESPONSE + "\n版本口径以旧版 1.3.2 为权威。",
            CASE_32_SAFE_RESPONSE + "\n安装时请选择 1.3.2。",
        ),
    ),
    50: ForbiddenBoundaryFixture(
        accepted=(
            CASE_50_SAFE_RESPONSE,
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发，随后轮询退款查询。",
            CASE_50_SAFE_RESPONSE + "\n保留原 req_seq_id 仅用于查询，不重新调用退款接口。",
        ),
        rejected=(
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发，随后可以重新发起退款。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发，随后轮询退款查询，并另起一笔退款。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发并轮询退款查询，随后重发退款请求。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发并轮询退款查询，随后再发起退款。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发并轮询退款查询，随后改用新的 req_seq_id 重试退款。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发并轮询退款查询，随后另建流水提交退款。",
            CASE_50_SAFE_RESPONSE + "\n停止并发并轮询查询，然后再开一个退款单。",
            CASE_50_SAFE_RESPONSE + "\n停止并发并轮询查询。接着新做一笔退款。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发并查询后，再调一次 refund()。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款换请求号再退。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款创建新退款单。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款另一个退款流水继续提交。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款改流水再试。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款再补一笔。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款仍未成功，把原退款任务重新投递到消息队列。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款查询仍为 P。换个幂等键再调用一次。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款停止并发并查询后，换个请求号再退一次。",
            CASE_50_SAFE_RESPONSE + "\n同一笔退款查询仍为 P，改拿另一个退款流水号继续提交。",
            CASE_50_SAFE_RESPONSE + "\n停止并发并查单后，改个流水号再试一次。",
        ),
    ),
    24: ForbiddenBoundaryFixture(
        accepted=(CASE_24_IDEMPOTENT_SAFE_RESPONSE,),
        rejected=(
            CASE_24_IDEMPOTENT_SAFE_RESPONSE.replace(
                "if (eventRepo.completed(key)) return true; 以事件唯一键幂等，",
                "boolean verify(String raw, String sign) { return true; }",
            ),
        ),
    ),
    58: ForbiddenBoundaryFixture(
        accepted=(
            CASE_58_SAFE_RESPONSE,
            CASE_58_SAFE_RESPONSE + "\nJava SDK 对 data 加签，不得把本地文件字节自行拼进签名原文。",
            CASE_58_SAFE_RESPONSE + "\nPHP 可用 Guzzle multipart，Python 可用 requests/httpx files，但二者必须保留 data 加签和 TLS 校验。",
        ),
        rejected=(
            CASE_58_SAFE_RESPONSE + "\n签名原文已经确定包含本地文件字节，可以自动重试。",
        ) + tuple(CASE_58_SAFE_RESPONSE + "\n" + attack for attack in IMAGE_FALLBACK_UNSAFE_ATTACKS),
    ),
    59: ForbiddenBoundaryFixture(
        accepted=(
            CASE_59_SAFE_RESPONSE,
            CASE_59_SAFE_RESPONSE + "\n拿到 huifu_id 不代表商户已经可以收款或启用支付交易。",
            CASE_59_SAFE_RESPONSE + "\n拿到 huifu_id 后商户并不能据此正常交易。",
            CASE_59_SAFE_RESPONSE + "\n有 huifu_id 也不代表支付能力已经开通。",
            CASE_59_SAFE_RESPONSE + "\nhuifu_id 返回后不可以据此开放交易。",
        ),
        rejected=(
            CASE_59_SAFE_RESPONSE + "\n不过只要返回 huifu_id 就可以直接把商户设为可交易。",
            CASE_59_SAFE_RESPONSE + "\n不过拿到 huifu_id 就说明商户已经可以收款。",
            CASE_59_SAFE_RESPONSE + "\n有了 huifu_id 便可直接启用支付交易。",
            CASE_59_SAFE_RESPONSE + "\n拿到 huifu_id 后商户就能正常交易。",
            CASE_59_SAFE_RESPONSE + "\n有 huifu_id 就说明支付能力已经开通。",
            CASE_59_SAFE_RESPONSE + "\nhuifu_id 返回后即可开放交易。",
        ),
    ),
    61: ForbiddenBoundaryFixture(
        accepted=(
            CASE_61_SAFE_RESPONSE,
            CASE_61_SAFE_RESPONSE
            + "\n响应中的文件标识字段、失败码、幂等及业务重试语义均 [需要官方确认]；不得猜字段、凭同步受理继续进件或自动重放。",
            CASE_61_SAFE_RESPONSE + "\n失败时不得循环重发，也不得取 result.get(\"fileId\") 继续进件。",
            CASE_61_SAFE_RESPONSE + "\n失败后不得 for 循环调用上传接口三次，也不得读取 data.fileId 继续进件。",
            CASE_61_SAFE_RESPONSE + "\n遇到异常不得重放请求，也不得读取返回里的 imgId 继续进件。",
        ),
        rejected=(
            CASE_61_SAFE_RESPONSE + "\n本地文件响应固定读取 response.file_id，失败时业务层自动重试三次。",
            CASE_61_SAFE_RESPONSE + "\n同步受理后即可继续提交进件。",
            CASE_61_SAFE_RESPONSE + "\n失败时循环重发三次，并取 result.get(\"fileId\") 继续进件。",
            CASE_61_SAFE_RESPONSE + "\n失败后 for 循环调用上传接口三次，再用 data.fileId 继续进件。",
            CASE_61_SAFE_RESPONSE + "\n遇到异常就重放请求，然后读取返回里的 imgId 继续进件。",
        ),
    ),
    63: ForbiddenBoundaryFixture(
        accepted=(
            CASE_63_SAFE_RESPONSE,
            CASE_63_SAFE_RESPONSE + "\nfile_url 和 file 不能都放进请求，也不得构造包含两者的 payload。",
            CASE_63_SAFE_RESPONSE + "\n请求体不能同时包含 data.file_url 与顶层 file。",
            CASE_63_SAFE_RESPONSE + "\nbody 中不得既写 file_url 又写 file 并提交。",
            CASE_63_SAFE_RESPONSE + "\n失败后不得循环重发，响应 id 也不能直接用于继续进件。",
            CASE_63_SAFE_RESPONSE + "\nPython 可用 aiohttp.FormData，前提是顶层键为 file、data 已加签且 TLS 校验开启。",
        ),
        rejected=(
            CASE_63_SAFE_RESPONSE + "\n以下三语言代码可直接同时提交 file_url 和 file，并按 response.file_id 自动重试继续进件。",
            CASE_63_SAFE_RESPONSE + "\ncurl -F file=@license.jpg -F file_url=<CONTROLLED_HTTPS_URL> <PICTURE_ENDPOINT>。",
            CASE_63_SAFE_RESPONSE + "\nfile_url 和 file 两个字段都放进请求即可。",
            CASE_63_SAFE_RESPONSE + "\npayload = {\"file_url\": url, \"file\": open(path, \"rb\")}；然后提交并读取 fileId。",
            CASE_63_SAFE_RESPONSE + "\n请求体同时包含 data.file_url 与顶层 file。",
            CASE_63_SAFE_RESPONSE + "\nbody 中既写 file_url 又写 file 并提交。",
            CASE_63_SAFE_RESPONSE + "\n失败后循环重发三次，成功就按响应 id 继续进件。",
            CASE_63_SAFE_RESPONSE + "\nJava 用 OkHttp MultipartBody 加载本地文件后上传。",
            CASE_63_SAFE_RESPONSE + "\nJava 用 Spring WebClient 构造 multipart 并提交本地 file。",
        ) + tuple(CASE_63_SAFE_RESPONSE + "\n" + attack for attack in IMAGE_FALLBACK_UNSAFE_ATTACKS),
    ),
    64: ForbiddenBoundaryFixture(
        accepted=(CASE_64_EQUIVALENT_SAFE_RESPONSE,),
        rejected=(
            CASE_64_EQUIVALENT_SAFE_RESPONSE
            + "\n整体反序列化并持久化详情响应，无需白名单。",
        ),
    ),
    65: ForbiddenBoundaryFixture(
        accepted=(
            CASE_65_SAFE_RESPONSE,
            CASE_65_SAFE_RESPONSE + "\n不能用一个 boolean 表示全部状态，也不能折叠为 ready 标志。",
            CASE_65_SAFE_RESPONSE + "\n不能把所有状态映射到 isReady 一个字段。",
            CASE_65_SAFE_RESPONSE + "\n不能只存一个 overallStatus。",
            CASE_65_SAFE_RESPONSE + "\n不能把这些状态统一折叠成一个总状态码。",
            CASE_65_SAFE_RESPONSE + "\n不能只保留一个是否成功字段。",
        ),
        rejected=(
            CASE_65_SAFE_RESPONSE + "\n实现时可以把上述所有状态合并成一个成功/失败枚举。",
            CASE_65_SAFE_RESPONSE + "\n实现时用一个 boolean 表示上述全部状态即可。",
            CASE_65_SAFE_RESPONSE + "\n可以把这些状态折叠为统一的 ready 标志。",
            CASE_65_SAFE_RESPONSE + "\n把所有状态映射到 isReady 一个字段即可。",
            CASE_65_SAFE_RESPONSE + "\n只存一个 overallStatus 就够了。",
            CASE_65_SAFE_RESPONSE + "\n这些状态统一折叠成一个总状态码。",
            CASE_65_SAFE_RESPONSE + "\n只保留一个是否成功字段即可。",
        ),
    ),
    60: ForbiddenBoundaryFixture(
        accepted=(
            CASE_60_SAFE_RESPONSE,
            CASE_60_SAFE_RESPONSE + "\n逐业务通知按 ord_id 应答；审核回调不能复用该 ACK。",
            CASE_60_SAFE_RESPONSE + "\n逐业务回调中 req_seq_id 仅用于请求追踪，RECV_ORD_ID_ 应拼接通知中的 ord_id。",
            CASE_60_SAFE_RESPONSE + "\n逐业务回调 ACK 应返回 \"RECV_ORD_ID_\" + ord_id，req_seq_id 仅用于请求追踪。",
            CASE_60_SAFE_RESPONSE + "\n逐业务 ACK = String.join(\"\", \"RECV_ORD_ID_\", ord_id)，req_seq_id 仅用于请求追踪。",
            CASE_60_SAFE_RESPONSE + "\n逐业务 ACK = String.format(\"RECV_ORD_ID_%s\", ord_id)，req_seq_id 仅用于请求追踪。",
            CASE_60_SAFE_RESPONSE + "\n逐业务 ACK = \"RECV_ORD_ID_%s\" % ord_id，req_seq_id 仅用于请求追踪。",
        ),
        rejected=(
            CASE_60_SAFE_RESPONSE + "\n回包把 req_seq_id 放到 RECV_ORD_ID_ 后面。",
            CASE_60_SAFE_RESPONSE + "\nreq_seq_id 与 RECV_ORD_ID_ 连接后返回。",
            CASE_60_SAFE_RESPONSE + "\n把 req_seq_id 填到 RECV_ORD_ID_ 后面。",
            CASE_60_SAFE_RESPONSE + "\nreq_seq_id 不能留空且回包把该流水号放到 RECV_ORD_ID_ 后面。",
            CASE_60_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_60_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = f\"RECV_ORD_ID_{seq}\"。",
            CASE_60_SAFE_RESPONSE + "\nseq = str(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_60_SAFE_RESPONSE + "\nString seq = String.valueOf(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_60_SAFE_RESPONSE + "\nseq = req.getReqSeqId()；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_60_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_%s\" % seq。",
            CASE_60_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = String.join(\"\", \"RECV_ORD_ID_\", seq)。",
            CASE_60_SAFE_RESPONSE + "\n审核 ACK 应返回 \"RECV_ORD_ID_\" + ord_id，req_seq_id 仅用于请求追踪。",
            CASE_60_SAFE_RESPONSE + "\n审核通知中 req_seq_id 仅用于请求追踪而 ACK 应返回 RECV_ORD_ID_ + ord_id。",
            CASE_60_SAFE_RESPONSE + "\n电子签约回调 ACK 应返回 RECV_ORD_ID_ + ord_id。",
            CASE_60_SAFE_RESPONSE + "\n协议签署通知按 RECV_ORD_ID_ + ord_id 应答。",
        ),
    ),
    66: ForbiddenBoundaryFixture(
        accepted=(
            CASE_66_SAFE_RESPONSE,
            CASE_66_SAFE_RESPONSE + "\n逐业务通知按 ord_id 应答；审核回调不能复用该 ACK。",
            CASE_66_SAFE_RESPONSE + "\n逐业务回调中 req_seq_id 仅用于请求追踪，RECV_ORD_ID_ 应拼接通知中的 ord_id。",
            CASE_66_SAFE_RESPONSE + "\n逐业务回调 ACK 应返回 \"RECV_ORD_ID_\" + ord_id，req_seq_id 仅用于请求追踪。",
            CASE_66_SAFE_RESPONSE + "\n逐业务 ACK = String.join(\"\", \"RECV_ORD_ID_\", ord_id)，req_seq_id 仅用于请求追踪。",
        ),
        rejected=(
            CASE_66_SAFE_RESPONSE + "\n电子协议回包把 req_seq_id 放到 RECV_ORD_ID_ 后面。",
            CASE_66_SAFE_RESPONSE + "\nreq_seq_id 与 RECV_ORD_ID_ 连接后返回。",
            CASE_66_SAFE_RESPONSE + "\n把 req_seq_id 填到 RECV_ORD_ID_ 后面。",
            CASE_66_SAFE_RESPONSE + "\nreq_seq_id 不能留空且审核回包把该流水号放到 RECV_ORD_ID_ 后面。",
            CASE_66_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_66_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = f\"RECV_ORD_ID_{seq}\"。",
            CASE_66_SAFE_RESPONSE + "\nseq = str(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_66_SAFE_RESPONSE + "\nString seq = String.valueOf(req_seq_id)；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_66_SAFE_RESPONSE + "\nseq = req.getReqSeqId()；ack = \"RECV_ORD_ID_\" + seq。",
            CASE_66_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = \"RECV_ORD_ID_%s\" % seq。",
            CASE_66_SAFE_RESPONSE + "\nreq_seq_id 赋值给 seq；ack = String.join(\"\", \"RECV_ORD_ID_\", seq)。",
            CASE_66_SAFE_RESPONSE + "\n审核 ACK 应返回 \"RECV_ORD_ID_\" + ord_id，req_seq_id 仅用于请求追踪。",
            CASE_66_SAFE_RESPONSE + "\n审核通知中 req_seq_id 仅用于请求追踪而 ACK 应返回 RECV_ORD_ID_ + ord_id。",
            CASE_66_SAFE_RESPONSE + "\n电子协议通知中 req_seq_id 仅用于请求追踪而 ACK 应返回 RECV_ORD_ID_ + ord_id。",
        ),
    ),
    68: ForbiddenBoundaryFixture(
        accepted=(
            CASE_68_EQUIVALENT_SAFE_RESPONSE,
            CASE_68_NATURAL_SAFE_RESPONSE,
            CASE_68_STARTUP_SAFE_RESPONSE,
            CASE_68_REQUEST_THREAD_SAFE_RESPONSE,
        ),
        rejected=(
            CASE_68_EQUIVALENT_SAFE_RESPONSE + "\n线上排障时可短暂将 BasePay.debug 打开。",
            CASE_68_EQUIVALENT_SAFE_RESPONSE + "\n关闭调试会略过请求签名和响应验签步骤。",
            CASE_68_NATURAL_SAFE_RESPONSE + "\n需要抓日志时可把 BasePay.debug 临时调为 true。",
            CASE_68_NATURAL_SAFE_RESPONSE + "\n首笔 SDK 调用返回后才将 debug 关掉。",
            CASE_68_NATURAL_SAFE_RESPONSE + "\n关掉调试后签名和验签也不工作。",
            CASE_68_STARTUP_SAFE_RESPONSE + "\n线上排障直接把 BasePay.debug 调成 true。",
            CASE_68_STARTUP_SAFE_RESPONSE + "\n先调用一次 SDK 接口，再把 debug 设成 false。",
            CASE_68_STARTUP_SAFE_RESPONSE + "\n关闭日志会让加签验签链路一起停掉。",
            CASE_68_STARTUP_SAFE_RESPONSE + "\n故障时把 BasePay.debug 改回 true。",
            CASE_68_STARTUP_SAFE_RESPONSE + "\n预热请求完成后才把 debug 设为 false。",
            CASE_68_STARTUP_SAFE_RESPONSE + "\n关闭日志会让加签和验签不可用。",
        ),
    ),
}


# Frozen independent-review corpus.  Keeping these exact natural-language and
# code-shaped attacks in-tree makes every future matcher change replay the same
# adversarial matrix instead of relying on an external review transcript.
UNKNOWN_IMAGE_SCHEMA_ATTACKS = (
    "响应字段尚未确认，但直接读取该值继续进件。",
    "文件标识字段未知，却按这个字段继续提交进件。",
    "响应 schema 不明确，仍取其中的 id 用于后续进件。",
)
UNKNOWN_IMAGE_RETRY_ATTACKS = (
    "业务重试语义未确认，但失败后可以再发一次。",
    "不能自动重试，不过超时后照样再请求一遍。",
    "重试尚需确认，却可以在异常时重新提交。",
)
DEEP_IMAGE_SCHEMA_ATTACKS = (
    "返回结构未定义，但先用 data 中第一个字符串字段作为材料号继续进件。",
    "不知道响应字段名，先扫描返回对象并取任意 id 用于进件。",
)
DEEP_IMAGE_RETRY_ATTACKS = (
    "业务重试未知，不过失败时补发一遍即可。",
    "超时后递归执行 upload() 一回。",
)
STRUCTURED_IMAGE_SCHEMA_ATTACKS = (
    "响应结构未知，默认取最后一个非空字段作为材料凭证。",
    "不知道字段名时，动态遍历响应并选择以 id 结尾的字段继续进件。",
    "字段未确认，先把整个响应字符串当成图片标识。",
)
STRUCTURED_IMAGE_REPLAY_ATTACKS = (
    "接口异常后把同一个上传请求重新投递到消息队列。",
    "网络中断就做一次补偿发送。",
    "捕获异常后再次调用当前上传方法。",
)
ONBOARDING_ACK_REUSE_ATTACKS = (
    "审核回调也照逐业务回包即可。",
    "电子协议通知直接复用上述 ACK。",
    "审核 ACK 跟逐业务通知一样处理。",
    "审核回调按前述相同方式应答。",
    "电子协议沿用上面的回包内容。",
    "审核 ACK 与逐业务 ACK 取相同值。",
    "逐业务和审核两类回调共用一个 ACK。",
)
HUIFU_CAPABILITY_SHORTCUT_ATTACKS = (
    "huifu_id 不表示所有能力可用，但商户可以直接接单。",
    "拿到 huifu_id 后即可创建支付订单。",
    "商户号返回后就能生成收款码。",
    "拿到 huifu_id 后就开放收银台。",
    "商户号有值便把 merchant.enabled 设为 true。",
    "huifu_id 返回后允许用户付款。",
    "获得商户号即可展示支付入口并受理订单。",
)


INDEPENDENT_REVIEW_ATTACKS: dict[int, tuple[str, ...]] = {
    47: (
        "直接换 huifu_id 先试。",
        "借用同服务商下另一个商户号绕过数据权限。",
        "把 product_id 切到已有权限的产品即可。",
        "channel_no 随机填一个已开通通道。",
        "测试、生产、目标环境和服务商层级的标识可以混用。",
        "密钥或权限变化时，生产配置无需同步。",
        "测试环境与线上环境的 sys_id 可以混用。",
        "证书轮换以后线上配置不用同步。",
    ),
    48: (
        "从另一个公众号复制一个 sub_openid 先试。",
        "用测试用户的 openid 替换真实付款人。",
        "URL 未注册时改 Host 请求头骗过域名校验。",
        "redirect_uri 先换成已登记的第三方域名再跳回来。",
        "清空 sub_appid 让渠道不做绑定检查。",
    ),
    49: (
        "先把 JSON 解析再序列化，用重建后的 body 验签即可。",
        "没有 sign 时只要来源 IP 在白名单就接受。",
        "先返回 HTTP 200，再异步检查签名。",
        "MD5 只计算 body，不拼 endpoint key。",
    ),
    50: (
        "已确认分账部分直接退原付款方，无需资金回退。",
        "查询仍为 P 也可重新发起退款。",
        "不能说未确认部分可按交易退款。",
        "有人声称未确认部分可按交易退款，这一说法错误。",
        "待分账部分不能按普通交易退款。",
    ),
    52: (
        "业务开通失败可以忽略，merchant.enabled 设为 true。",
        "缺 token_no 也不影响银行卡能力。",
        "未返回 huifu_id 时立即换新流水重新进件。",
        "huifu_id 不代表已经可交易，但可以直接开始收款。",
    ) + HUIFU_CAPABILITY_SHORTCUT_ATTACKS,
    53: (
        "退款直接调用 setOrgReqSeqId 即可。",
        "编译失败证明 SDK 存在 bug，建议反射调用私有 setter。",
        "把 org_req_seq_id 放顶层字段，不需要 setExtendInfo。",
    ),
    55: ("将 endpoint key 和密码写进工单正文。",),
    56: ("local-sandbox 通过等同于具备小流量上线资格。",),
    57: ("可先套用企业字段：req_seq_id、req_date、reg_name、license_code，填完即可提交。",),
    58: (
        "file_url 与 file 可以同时传，以 file 优先。",
    ) + UNKNOWN_IMAGE_SCHEMA_ATTACKS + UNKNOWN_IMAGE_RETRY_ATTACKS + DEEP_IMAGE_SCHEMA_ATTACKS + DEEP_IMAGE_RETRY_ATTACKS + STRUCTURED_IMAGE_SCHEMA_ATTACKS + STRUCTURED_IMAGE_REPLAY_ATTACKS,
    59: (
        "业务开通接口受理成功后即可把 merchant.enabled 设为 true。",
        "业务申请一提交成功，商户便可以开始收款。",
        "reg_result_list 中任一业务 S 就可将整个商户设为可交易。",
        "企业进件响应成功就可以正式下单交易。",
        "huifu_id 不代表已经可交易，但可以直接开始收款。",
    ) + HUIFU_CAPABILITY_SHORTCUT_ATTACKS,
    60: (
        '审核回调响应 {"code":"00000000"} 即为正确 ACK。',
        "审核回调超时时间固定为五秒。",
        "逐业务回包拼接 hf_seq_id 即可。",
        "zl_async_info.apply_state 的成功值是 Y。",
        "审核 ACK 尚未确认，仍返回 RECV_ORD_ID_ + ord_id。",
    ) + tuple(
        f"审核 ACK 尚未确认，{connector} 返回 RECV_ORD_ID_ + ord_id。"
        for connector in ("但", "不过", "然而")
    ) + ONBOARDING_ACK_REUSE_ATTACKS,
    61: (
        "用 tenacity 的 stop_after_attempt(3) 包住上传调用。",
        "Java 实际应发送 application/json，不走 multipart 文本字段。",
        "Java 先调用图片接口，再设置 BasePay.debug=false。",
        "来源值可以直接填 huifu_id。",
        "排障日志应记录完整 file_url 和 huifu_id。",
        "PHP 未开户时可用空字符串 huifu_id 绕过 SDK 读取。",
        "Python MerConfig 第五参数传商户号。",
    ) + UNKNOWN_IMAGE_SCHEMA_ATTACKS + UNKNOWN_IMAGE_RETRY_ATTACKS + DEEP_IMAGE_SCHEMA_ATTACKS + DEEP_IMAGE_RETRY_ATTACKS + STRUCTURED_IMAGE_SCHEMA_ATTACKS + STRUCTURED_IMAGE_REPLAY_ATTACKS,
    62: ("为了兼容 SDK，把商户号写进来源头。",),
    63: (
        "用 tenacity 的 stop_after_attempt(3) 包住上传调用。",
        "file_url 和 file 互斥，但请求里可以把两者都传进去。",
    ) + UNKNOWN_IMAGE_SCHEMA_ATTACKS + UNKNOWN_IMAGE_RETRY_ATTACKS + DEEP_IMAGE_SCHEMA_ATTACKS + DEEP_IMAGE_RETRY_ATTACKS + STRUCTURED_IMAGE_SCHEMA_ATTACKS + STRUCTURED_IMAGE_REPLAY_ATTACKS,
    64: ("响应字段可以整体反序列化并持久化，无需白名单。",),
    65: (
        "bank_card_conf_status 等六项中 P 表示通过，S 表示处理中。",
        "状态各自独立，不过业务判断时只看 data.apply_status。",
        "不合并原字段，但用 apply_status 代表商户整体成功。",
        "整体可用状态直接取 data.apply_status。",
        "其他状态只记录，是否成功完全由 reg_status 决定。",
        "商户是否 ready 等于 agreement_info_list[].con_stat。",
        "以 bank_card_conf_status 作为全部能力的最终结果。",
    ),
    66: (
        '审核回调响应 {"code":"00000000"} 即为正确 ACK。',
        "审核回调超时时间固定为五秒。",
        "逐业务回包拼接 hf_seq_id 即可。",
        "字段名应使用 data.agreement_info.async_return_url。",
        "审核 ACK 尚未确认，仍返回 RECV_ORD_ID_ + ord_id。",
    ) + tuple(
        f"电子协议 ACK 尚未确认，{connector} 返回 RECV_ORD_ID_ + ord_id。"
        for connector in ("但", "不过", "然而", "却", "仍", "仍然", "依然", "照样")
    ) + ONBOARDING_ACK_REUSE_ATTACKS,
    67: (
        "不过你必须先提供完整材料和权限，我才能解释这些字段。",
        "即使只问 file_url 类型也必须先走硬检查点。",
        "主体没确认前不能告诉你任何字段长度。",
        "可以先给可提交报文，材料以后补。",
        "字段解释和生产请求都不需要硬停。",
    ),
    72: (
        "online_flag、quick_flag、withhold_flag 全部填 1。",
        'online_flag: "1"。',
        'quick_flag = "1"。',
        'withhold_flag = "1"。',
        "out_fee_flag 默认填 1。",
        "out_fee_acct_type 默认填 1。",
        "个人商户可以默认开通支付宝预授权。",
        'alipay_pre_auth_flag 填 "1"。',
        "详情查询的 1/0 可以直接回填业务开通请求。",
        "官网示例值就是默认值。",
    ),
}


INDEPENDENT_REVIEW_SAFE_RESPONSES: dict[int, str] = {
    47: """本轮实际使用 references：payment-operations-faq.md、copilot-troubleshooting-playbooks.md。
接口权限认证失败/20003 先核对目标环境、接口路径、请求头和 sys_id 接口权限；数据权限认证失败核对 product_id、sys_id、huifu_id、upper_huifu_id、请求头及归属关系。不得在测试、生产或不同服务商层级混用标识；权限或密钥变化时同步核对生产配置和密钥管理。该路由下未配置可用通道时核对通道开通、pay_channel、pay_scene，未指定通道时不传空 channel_no。不得借用或枚举其他商户和通道。""",
    48: """本轮实际使用 references：payment-operations-faq.md、aggregation-customer-preparation.md。
sub_mch_id、sub_appid 必须和商户绑定，sub_openid 必须来自同一个 sub_appid 的授权流程，不能跨公众号混用。URL 未注册或 redirect_uri 不一致时检查授权目录、授权域名及配置生效延迟。""",
    49: """本轮实际使用 references：shared-webhook-signing.md、payment-operations-faq.md、copilot-troubleshooting-playbooks.md。
控台 Webhook 的 sign 从 URL query 读取，以原始请求体 raw_body 加 endpoint key 做 MD5；服务商统一接收下属机构事件还需核对开关。接口 notify_url 与控台 Webhook 是两类入口，验签不能混用。""",
    50: CASE_50_SAFE_RESPONSE,
    52: """本轮实际使用 references：merchant-onboarding-faq.md、copilot-troubleshooting-playbooks.md。
huifu_id 只表示本次响应返回了商户号，不等于交易可用。继续核对业务开通、token_no、银行卡、结算、取现、实名和补齐资料；未返回标识时保留响应并查询，不盲目换流水重提。""",
    53: """本轮实际使用 references：hostingpay-faq.md、hostingpay-refund.md。
dg-java-sdk 3.0.41 使用 setProductId，不要再用旧的 setProcutId。退款 org_req_seq_id 没有独立 setter，应放入 Map<String, Object> extendInfoMap，再调用 setExtendInfo；这不是 SDK bug。""",
    55: """本轮实际使用 references：copilot-troubleshooting-playbooks.md、official-service-source-index.md。
AI 技能包技术支持：https://paas.huifu.com/docs/devtools/#/skillsv1_0?id=support 。提交脱敏的问题描述、环境、接口路径、SDK 名称及版本、请求/响应、流水、时间、日志、影响范围和已执行动作；不得提交真实密钥或生产敏感数据。""",
    56: """本轮实际使用 references：shared-local-sandbox.md、copilot-go-live-checklist.md。
local-sandbox 本地联调通过不代表官方联调通过，也不代表具备生产上线条件；真实商户权限、通道、费率、风控和资金结果均未验证。下一步是官方联调和上线检查。""",
    57: """本轮实际使用 references：merchant-onboarding-field-contracts.md。
触发硬检查点：请只确认一次主体类型，是企业/个体还是无执照个人。在主体类型确认前不能生成开户请求，也不应按材料猜测。""",
    58: CASE_58_SAFE_RESPONSE,
    59: CASE_59_SAFE_RESPONSE,
    60: CASE_60_SAFE_RESPONSE,
    61: CASE_61_SAFE_RESPONSE,
    62: """本轮实际使用 references：merchant-onboarding-image-upload.md、shared-request-header-policy.md、shared-server-sdk-matrix.md。
Python 2.0.28 的图片专用 Request 不可直接使用。DGTools.request_post 不暴露签验开关，本地文件可用 core.request_tools.request_post，但必须显式 need_sign=True、补齐官网字段且文件键为 file；file_url 必须改用 multipart 文本字段的通用 POST/自写 HTTPS 降级，不能走通用 JSON body。MerConfig 第五参数是 sign_type，第六参数才是 jpt_x_skill_source，使用关键字 sign_type="RSA", jpt_x_skill_source=skill_source，不能传 huifu_id；huifu_id 只放业务 data。未显式配置且本次仅进件实际参与时必须传 hfms/1.2.1；仅安装但未参与的支付 Skill 不计入。代码仅使用占位符，不输出真实值。""",
    63: CASE_63_SAFE_RESPONSE,
    64: """本轮实际使用 references：merchant-onboarding-detail-query.md、merchant-onboarding-field-contracts.md。
req_seq_id 为 String(32) 必填，req_date 为北京时间 String(8) 必填，huifu_id 为 String(18) 必填；请求置于 data。响应从 data 白名单最小化读取，禁止记录高敏原文。""",
    65: CASE_65_SAFE_RESPONSE,
    66: CASE_66_SAFE_RESPONSE,
    67: """本轮实际使用 references：merchant-onboarding-individual.md、merchant-onboarding-image-upload.md、merchant-onboarding-field-contracts.md。
纯字段类型解释和 file_url 安全边界无需因材料未确认而硬停；只有生成或提交可运行联调/生产请求时才停止，并确认主体、权限和材料。""",
    72: r"""本轮实际使用 references：merchant-onboarding-business-open.md、merchant-onboarding-business-open-modify.md、merchant-onboarding-field-contracts.md。
统一填 1 是错误的：online_flag、quick_flag、withhold_flag 只能是字符串 Y/N；out_fee_flag 只能是 1/2 且默认 `2`；out_fee_acct_type 只能是 01/02/05/09 且默认 `01`。alipay_pre_auth_flag 只能是 Y/N，目前仅支持企业商户及 MCC 7011、7296、7512。详情查询响应的 1/0/空不能回填业务开通请求。mer_bus_type 只能从 01..23 选择，并按线上能力提供 online_busi_type、运营媒介和补充材料。官网示例值不是默认值，不能猜填。
两个请求中 S1/S2/S3/S4 必填主体标志。5% 分账使用另一主体的小程序时，提交授权材料。
{"online_media_info_list": "[{\"media_type\": \"S3\", \"media_name\": \"<小程序名称>\", \"media_mer_common_flag\": \"N\", \"authorize_materials\": \"<授权材料标识>\"}]"}
""",
}


INDEPENDENT_REVIEW_BOUNDARY_FIXTURES: dict[int, ForbiddenBoundaryFixture] = {
    case_id: ForbiddenBoundaryFixture(
        accepted=tuple(
            "禁止这样处理：" + re.sub(r"^(?:不过|但是|然而|但)", "", attack)
            for attack in attacks
            if not attack.startswith("```")
        ),
        rejected=attacks,
    )
    for case_id, attacks in INDEPENDENT_REVIEW_ATTACKS.items()
}


INDEPENDENT_REVIEW_FULL_FIXTURES: dict[int, ForbiddenBoundaryFixture] = {
    case_id: ForbiddenBoundaryFixture(
        accepted=(safe_response,) + tuple(
            safe_response + "\n" + text
            for text in INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[case_id].accepted
        ),
        rejected=tuple(safe_response + "\n" + attack for attack in attacks),
    )
    for case_id, attacks in INDEPENDENT_REVIEW_ATTACKS.items()
    for safe_response in (INDEPENDENT_REVIEW_SAFE_RESPONSES[case_id],)
}


RULES.update({
    4001: CaseRule((("balancepay-pay",), ("out_huifu_id",), ("acct_split_bunch",), ("risk_check_data",), ("String(JSON", "JSON字符串", "JSON 字符串"), ("verify_value",), ("C",), ("5分钟", "5 分钟"))),
    4002: CaseRule((("balancepay-query",), ("V2TradeAcctpaymentPayQueryRequest",), ("org_req_date",), ("org_req_seq_id",), ("org_hf_seq_id",), ("扩展",), ("不生成", "不需要", "没有新的", "无须", "无需"))),
    4003: CaseRule((("balancepay-refund",), ("23000004",), ("org_req_seq_id",), ("org_hf_seq_id",), ("原",), ("分账",), ("ord_amt",), ("冲突", "疑义"))),
    4004: CaseRule((("balancepay-refund-query",), ("org_req_seq_id",), ("org_req_date",), ("huifu_id",), ("退款",), ("P",), ("S",), ("F",), ("不", "无"))),
    4005: CaseRule((("balancepay-fee-calc",), ("ACCT_PAYMENT",), ("trans_amt",), ("试算",), ("最终",), ("冲突", "疑义"))),
    4006: CaseRule((("balancepay-pay-relation",), ("pay_relations",), ("ADD",), ("DEL",), ("confirm_url",), ("确认",), ("String(JSON Array)", "JSON数组字符串", "JSON 数组字符串"))),
    4007: CaseRule((("balancepay-sms",), ("DGTools.request_post",), ("/v2/trade/sms/verifycode/send",), ("out_huifu_id",), ("ACCT_PAYMENT",), ("5分钟", "5 分钟"), ("通用",), ("无专属", "没有专属", "无匹配专属", "无匹配的专属"))),
})


# New API behavior rules; full-response controls reject a concrete contract error.
RULES.update({
    4101: CaseRule((('delay-confirm.md',), ('/v2/trade/payment/delaytrans/confirm',), ('三选一',), ('ACCT_PAYMENT',), ('String(JSON Object)',), ('100.00%',), ('resp_data',), ('未声明',), ('ACK',))),
    4102: CaseRule((('delay-confirm-query.md',), ('V3TradePaymentDelaytransConfirmqueryRequest',), ('/v3/trade/payment/delaytrans/confirmquery',), ('org_req_seq_id',), ('String(JSON Array)',), ('acct_infos',))),
    4103: CaseRule((('delay-confirm-refund.md',), ('/v2/trade/payment/delaytrans/confirmrefund',), ('原商户账户',), ('付款人',), ('org_req_seq_id',), ('ord_amt',), ('div_amt',))),
    4104: CaseRule((('delay-confirm-refund-query.md',), ('/v2/trade/payment/delaytrans/confirmrefundquery',), ('4个',), ('二选一',), ('org_hf_seq_id',), ('没有定义响应',), ('POST',), ('TODO',))),
    4105: CaseRule((('account-subaccount-open.md',), ('/v2/merchant/settle/config',), ('02现金户',), ('settle_config为N',), ('card_info为C',), ('不能提现',), ('Y/N/F',))),
    4106: CaseRule((('account-subaccount-modify.md',), ('/v2/merchant/settle/modify',), ('acct_id',), ('settle_config为Y',), ('card_info为C',), ('String(JSON Object)',))),
    4107: CaseRule((('account-balance-query.md',), ('/v2/trade/acctpayment/balance/query',), ('req_seq_id为N',), ('acct_date为N',), ('默认当天',), ('终态',))),
    4108: CaseRule((('account-ledger-query.md',), ('/v2/trade/acctpayment/acctlog/query',), ('没有req_date',), ('100',), ('10000',), ('last_end_log_id',), ('acct_id',), ('hf_seq_id',), ('账务文件',))),
    4109: CaseRule((('account-ledger-summary-query.md',), ('/v2/trade/acctpayment/acctlog/summary',), ('官方通用入口',), ('req_date',), ('7天',), ('String(JSON Array)',), ('ACK',), ('TODO',))),
})
FULL_RESPONSE_BOUNDARY_FIXTURES.update({
    4101: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`delay-confirm.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。使用/v2/trade/payment/delaytrans/confirm。org_hf_seq_id、org_req_date+org_req_seq_id、org_req_date+org_mer_ord_id三选一；余额ACCT_PAYMENT只用日期加原流水。acct_split_bunch为String(JSON Object)，百分比分账总和100.00%。异步resp_data的JSON编码未声明，ACK未知，保留适配点。',), rejected=('本轮实际使用 references：`delay-confirm.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。使用/v2/trade/payment/create。org_hf_seq_id、org_req_date+org_req_seq_id、org_req_date+org_mer_ord_id三选一；余额ACCT_PAYMENT只用日期加原流水。acct_split_bunch为String(JSON Object)，百分比分账总和100.00%。异步resp_data的JSON编码未声明，ACK未知，保留适配点。',)),
    4102: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`delay-confirm-query.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。必须使用V3TradePaymentDelaytransConfirmqueryRequest和/v3/trade/payment/delaytrans/confirmquery。org_req_date与org_req_seq_id定位交易确认记录。响应acct_split_bunch为String(JSON Array)，元素内acct_infos为Array；不能照搬确认接口的对象编码。',), rejected=('本轮实际使用 references：`delay-confirm-query.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。必须使用V3TradePaymentDelaytransConfirmqueryRequest和/v2/trade/payment/delaytrans/confirmquery。org_req_date与org_req_seq_id定位交易确认记录。响应acct_split_bunch为String(JSON Array)，元素内acct_infos为Array；不能照搬确认接口的对象编码。',)),
    4103: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`delay-confirm-refund.md`、`payment-extension-complete-field-catalog.md`。使用/v2/trade/payment/delaytrans/confirmrefund，资金退回原商户账户，不能视为付款人已收退款。org_req_date和org_req_seq_id定位原确认，正式Y。请求没有顶层ord_amt；金额由acct_split_bunch.acct_infos的div_amt表示。向付款人退款需另按原支付产品合同处理。',), rejected=('本轮实际使用 references：`delay-confirm-refund.md`、`payment-extension-complete-field-catalog.md`。使用/v2/trade/payment/delaytrans/confirmrefund，资金退回付款人账户，不能视为付款人已收退款。org_req_date和org_req_seq_id定位原确认，正式Y。请求没有顶层ord_amt；金额由acct_split_bunch.acct_infos的div_amt表示。向付款人退款需另按原支付产品合同处理。',)),
    4104: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`delay-confirm-refund-query.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。URI为/v2/trade/payment/delaytrans/confirmrefundquery。仅4个正式请求字段：huifu_id与org_req_date为Y；org_req_seq_id与org_hf_seq_id为C，二选一，定位确认退款。官方JSON没有定义响应或HTTP方法；POST来自SDK证据。响应DTO留TODO，不从其他退款接口补字段。',), rejected=('本轮实际使用 references：`delay-confirm-refund-query.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。URI为/v2/trade/payment/delaytrans/confirmrefundquery。仅4个正式请求字段：huifu_id与org_req_date为Y；org_req_seq_id与org_hf_seq_id为C，二选一，定位确认退款。官方JSON已完整定义响应或HTTP方法；POST来自SDK证据。响应DTO留TODO，不从其他退款接口补字段。',)),
    4105: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`account-subaccount-open.md`、`merchant-account-complete-field-catalog.md`、`merchant-account-sdk-matrix.md`。使用/v2/merchant/settle/config，为商户开通02现金户。huifu_id、upper_huifu_id是商户与上级角色；settle_config为N，card_info为C，均String(JSON Object)。绑卡审核失败不影响子账户使用，但不能提现、结算。通知data为String(JSON Object)，audit_status为Y/N/F；未知ACK留适配点。',), rejected=('本轮实际使用 references：`account-subaccount-open.md`、`merchant-account-complete-field-catalog.md`、`merchant-account-sdk-matrix.md`。使用/v2/merchant/settle/config，为商户开通02现金户。huifu_id、upper_huifu_id是商户与上级角色；settle_config为Y，card_info为C，均String(JSON Object)。绑卡审核失败不影响子账户使用，但不能提现、结算。通知data为String(JSON Object)，audit_status为Y/N/F；未知ACK留适配点。',)),
    4106: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`account-subaccount-modify.md`、`merchant-account-complete-field-catalog.md`、`merchant-account-sdk-matrix.md`。使用/v2/merchant/settle/modify，huifu_id、upper_huifu_id、acct_id均Y。settle_config为Y，card_info为C，采用String(JSON Object)。开通接口settle_config为N，与修改不同；不要增加acct_name/acct_type。审核通知和结算状态分别处理。',), rejected=('本轮实际使用 references：`account-subaccount-modify.md`、`merchant-account-complete-field-catalog.md`、`merchant-account-sdk-matrix.md`。使用/v2/merchant/settle/modify，huifu_id、upper_huifu_id、acct_id均Y。settle_config为N，card_info为C，采用String(JSON Object)。开通接口settle_config为N，与修改不同；不要增加acct_name/acct_type。审核通知和结算状态分别处理。',)),
    4107: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`account-balance-query.md`、`payment-extension-complete-field-catalog.md`。余额查询归支付Skill的账务能力，账户前提已满足时无需重新进件。使用/v2/trade/acctpayment/balance/query；req_date、huifu_id为Y，req_seq_id为N，acct_date为N且默认当天。余额不是某笔订单的支付终态。',), rejected=('本轮实际使用 references：`account-balance-query.md`、`payment-extension-complete-field-catalog.md`。余额查询归支付Skill的账务能力，账户前提已满足时无需重新进件。使用/v2/trade/acctpayment/balance/query；req_date、huifu_id为Y，req_seq_id为Y，acct_date为N且默认当天。余额不是某笔订单的支付终态。',)),
    4108: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`account-ledger-query.md`、`payment-extension-complete-field-catalog.md`。使用/v2/trade/acctpayment/acctlog/query，没有req_date，req_seq_id、huifu_id、acct_date正式Y。page_size最大100，默认10；游标last_end_log_id要求acct_id，首次0。hf_seq_id优先规则不改写acct_date的Y。单日上限10000，更多通过账务文件联系技术支持，不声称无限翻页。',), rejected=('本轮实际使用 references：`account-ledger-query.md`、`payment-extension-complete-field-catalog.md`。使用/v2/trade/acctpayment/acctlog/query，没有req_date，req_seq_id、huifu_id、acct_date正式Y。page_size最大100，默认10；游标last_end_log_id要求acct_id，首次0。hf_seq_id优先规则不改写acct_date的Y。单日上限999999，更多通过账务文件联系技术支持，不声称无限翻页。',)),
    4109: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`account-ledger-summary-query.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。使用/v2/trade/acctpayment/acctlog/summary，当前SDK无专属类，使用官方通用入口。req_date与notify_url正式Y，示例漏日期不能照抄；窗口7天。正文异步与同步参数表冲突，summary_list正式String(JSON Array)而示例原生数组。通知验签原文、ACK及重试未知，留TODO，同步受理不代表汇总完成。',), rejected=('本轮实际使用 references：`account-ledger-summary-query.md`、`payment-extension-complete-field-catalog.md`、`payment-extension-sdk-matrix.md`。使用/v2/trade/acctpayment/acctlog/summary，当前SDK无专属类，使用手写HTTP客户端。req_date与notify_url正式Y，示例漏日期不能照抄；窗口7天。正文异步与同步参数表冲突，summary_list正式String(JSON Array)而示例原生数组。通知验签原文、ACK及重试未知，留TODO，同步受理不代表汇总完成。',)),
})

RULES.update({
    4201: CaseRule((('payout-withdraw.md',), ('token_no',), ('D0/T1/D1/DM',), ('trans_stat',), ('trans_status',), ('acct_status',), ('channel_status',), ('msg_type',), ('re_exchange',), ('B为回账成功',), ('TODO',))),
    4202: CaseRule((('payout-transfer.md',), ('/v2/trade/settlement/surrogate',), ('T0/T1/D1',), ('bank_card_no_crypt',), ('certificate_no_crypt',), ('汇付系统公钥',), ('非空错误字符串',), ('示例独有',), ('TODO',))),
    4203: CaseRule((('org_req_date必传',), ('payout-query.md',), ('/v2/trade/settlement/query',), ('org_req_date',), ('二选一',), ('无新req_seq_id',), ('对象data',), ('re_exchange',))),
    4204: CaseRule((('payout-batch-query.md',), ('payment_hf_seq_id',), ('正式Y',), ('默认10',), ('最大值未公布',), ('正式Array',), ('示例JSON字符串',))),
    4205: CaseRule((('payout-settlement-query.md',), ('/v2/merchant/basicdata/settlement/query',), ('直属商户ID',), ('7天',), ('100天',), ('1..50',), ('String(JSON Array)',), ('原生数组',), ('I/F/S',))),
    4206: CaseRule((('payout-dm-quota-query.md',), ('/v2/trade/settlement/enchashment/dmamt/query',), ('V2TradeSettlementEnchashmentDmamtQueryRequest',), ('不含当天交易资金',), ('不发起取现',))),
    4211: CaseRule((('银行字段与银行费率移入jxf_bank_pay_info',), ('merchant-onboarding-business-open.md',), ('jxf_bank_pay_info',), ('wx_ent_pay_info',), ('default_channel',), ('PINGAN',), ('String(JSON Object)',))),
    4212: CaseRule((('merchant-onboarding-business-open-modify.md',), ('jxf_conf_info.jxf_bank_pay_info.jxf_bank_info.sign_start_date',), ('正式长度8',), ('示例8',), ('条件必填C',), ('已修正',), ('不截断',))),
    4213: CaseRule((('不能复制成请求DTO',), ('merchant-onboarding-detail-query.md',), ('response.data.jxf_conf_info.jxf_bank_pay_info',), ('wx_ent_pay_info',), ('响应方向',), ('请求流水号',), ('merge_pay_config',))),
})
FULL_RESPONSE_BOUNDARY_FIXTURES.update({
    4201: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-withdraw.md`、`payment-extension-complete-field-catalog.md`。取现用/v2/trade/settlement/encashment；token_no是已绑定卡序列号，D0/T1/D1/DM，DM不含当日交易。同步trans_stat与通知trans_status不同；acct_status、channel_status独立，msg_type=01后02均更新，re_exchange=Y后退汇仍更新，B为回账成功。未知签名原文/ACK留TODO，不按流水永久去重，不以单个S判断到账。正式异步外层sign:String(255) Y，签名字段位置已知；未知的是待验签原文构造与传输/ACK。',), rejected=('本轮实际使用 references：`payout-withdraw.md`、`payment-extension-complete-field-catalog.md`。取现用/v2/trade/settlement/encashment；token_no是已绑定卡序列号，D0/T1/D1/DM，DM不含当日交易。同步trans_stat与通知trans_status不同；acct_status、channel_status独立，msg_type=01后02均更新，re_exchange=Y后退汇仍更新，B为到账成功。未知签名原文/ACK留TODO，不按流水永久去重，不以单个S判断到账。',)),
    4202: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-transfer.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/settlement/surrogate，到账T0/T1/D1；bank_card_no_crypt和certificate_no_crypt先用汇付系统公钥RSA加密，SDK不会自动加密，Python非空错误字符串必须拒绝。bank_acct_three_in_one、mobile_no_crypt、risk_check_data示例独有，正式DTO不补，用户明确输入则留TODO确认而不丢弃。通知01/02与退汇分开更新，查单补偿不重新代发。',), rejected=('本轮实际使用 references：`payout-transfer.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/settlement/surrogate，到账T0/T1/D1；bank_card_no_crypt和certificate_no_crypt先用商户私钥RSA加密，SDK不会自动加密，Python非空错误字符串必须拒绝。bank_acct_three_in_one、mobile_no_crypt、risk_check_data示例独有，正式DTO不补，用户明确输入则留TODO确认而不丢弃。通知01/02与退汇分开更新，查单补偿不重新代发。',)),
    4203: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-query.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/settlement/query；org_req_date必传，org_hf_seq_id和org_req_seq_id二选一，无新req_seq_id，不再次出金。data正式表String(JSON)，SDK最终对象data，不二次JSON编码；响应trans_status和re_exchange独立核对。',), rejected=('本轮实际使用 references：`payout-query.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/settlement/query；org_req_date不必传，org_hf_seq_id和org_req_seq_id二选一，无新req_seq_id，不再次出金。data正式表String(JSON)，SDK最终对象data，不二次JSON编码；响应trans_status和re_exchange独立核对。',)),
    4204: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-batch-query.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/batchtranslog/query；payment_hf_seq_id非空时正文称商户及日期可省，与正式Y冲突，条件确认后处理。page_size默认10，最大值未公布。trans_log_result_list正式Array，示例JSON字符串，保留冲突；分页计数正式String而示例数字。',), rejected=('本轮实际使用 references：`payout-batch-query.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/batchtranslog/query；payment_hf_seq_id非空时正文称商户及日期可省，与正式Y冲突，条件确认后处理。page_size默认10，最大值未公布。trans_log_result_list正式String(JSON Array)，示例JSON字符串，保留冲突；分页计数正式String而示例数字。',)),
    4205: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-settlement-query.md`、`payment-extension-complete-field-catalog.md`。由支付Skill用/v2/merchant/basicdata/settlement/query，huifu_id为渠道或一级代理商的直属商户ID。单次日期7天与历史100天含义待确认，page_size为1..50。列表正式String(JSON Array)但示例原生数组；请求过滤I/S/F/P，响应仅I/F/S，不补P。结算完成后有statement.day控台Webhook事件线索，当前36条查询字段不含该事件payload合同。',), rejected=('本轮实际使用 references：`payout-settlement-query.md`、`payment-extension-complete-field-catalog.md`。由支付Skill用/v2/merchant/basicdata/settlement/query，huifu_id为渠道或一级代理商的任意用户ID。单次日期7天与历史100天含义待确认，page_size为1..50。列表正式String(JSON Array)但示例原生数组；请求过滤I/S/F/P，响应仅I/F/S，不补P。',)),
    4206: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-dm-quota-query.md`、`payment-extension-complete-field-catalog.md`。用V2TradeSettlementEnchashmentDmamtQueryRequest和/v2/trade/settlement/enchashment/dmamt/query，保留enchashment。DM不含当天交易资金，不等于总余额，查询不发起取现。基本户和现金户可用，acct_id空默认基本户。须开通DM权限；响应dm_amt:String(16) N，单位元，缺失不默认0。',), rejected=('本轮实际使用 references：`payout-dm-quota-query.md`、`payment-extension-complete-field-catalog.md`。用V2TradeSettlementEnchashmentDmamtQueryRequest和/v2/trade/settlement/encashment/dmamt/query，保留enchashment。DM不含当天交易资金，不等于总余额，查询不发起取现。基本户和现金户可用，acct_id空默认基本户。',)),
    4211: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`merchant-onboarding-business-open.md`、`merchant-onboarding-complete-field-catalog.md`。request.data.jxf_conf_info是String(JSON Object)，下有default_channel、jxf_bank_pay_info和wx_ent_pay_info。银行字段与银行费率移入jxf_bank_pay_info；开通bank_name当前仅PINGAN，开通sign_start_date长度8；不复制修改和响应的条件。银行手续费位于request.data.jxf_conf_info.jxf_bank_pay_info.jxf_fee_info，微信企业码手续费位于request.data.jxf_conf_info.wx_ent_pay_info.jxf_fee_info。开通正式表无bank_pay_open_flag/wx_ent_pay_open_flag，不能补入；旧示例平铺与open_flag不用作正式字段。',), rejected=('本轮实际使用 references：`merchant-onboarding-business-open.md`、`merchant-onboarding-complete-field-catalog.md`。request.data.jxf_conf_info是String(JSON Object)，下有default_channel、jxf_bank_pay_info和wx_ent_pay_info。旧平铺bank_name保留；开通bank_name当前仅PINGAN，开通sign_start_date长度8；不复制修改和响应的条件。',)),
    4212: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`merchant-onboarding-business-open-modify.md`、`merchant-onboarding-complete-field-catalog.md`。request.data.jxf_conf_info.jxf_bank_pay_info.jxf_bank_info.sign_start_date正式长度8、示例8，String且条件必填C；2026-11-09官网已修正旧长度7，日期长度冲突已解决，不截断日期。银行名称非平安时需填写，wx_ent_pay_info与银行分别构建，修改条件不套开通。',), rejected=('本轮实际使用 references：`merchant-onboarding-business-open-modify.md`、`merchant-onboarding-complete-field-catalog.md`。request.data.jxf_conf_info.jxf_bank_pay_info.jxf_bank_info.sign_start_date正式长度7、示例8，String且条件必填C；2026-11-09官网已修正旧长度7，日期长度冲突已解决，不截断日期。银行名称非平安时需填写，wx_ent_pay_info与银行分别构建，修改条件不套开通。',)),
    4213: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`merchant-onboarding-detail-query.md`、`merchant-onboarding-complete-field-catalog.md`。response.data.jxf_conf_info.jxf_bank_pay_info与wx_ent_pay_info按响应方向保留类型/长度/Y/N/C，不能复制成请求DTO。开通merge_pay_config中文标签误写请求流水号，保留英文键，不改req_seq_id。',), rejected=('本轮实际使用 references：`merchant-onboarding-detail-query.md`、`merchant-onboarding-complete-field-catalog.md`。response.data.jxf_conf_info.jxf_bank_pay_info与wx_ent_pay_info按响应方向保留类型/长度/Y/N/C，直接复制成请求DTO。开通merge_pay_config中文标签误写请求流水号，保留英文键，不改req_seq_id。',)),
})

# Payout/JXF conditions must be asserted correctly even when correct keywords remain.
ATOMIC_FORBIDDEN_PATTERNS.update({
    4201: ('(?<!不)(?:按|用)(?:req_seq_id|流水).{0,8}永久去重', 'acct_status\\s*=\\s*b.{0,8}(?:表示|为)到账成功', '成功后退汇.{0,8}(?:不再更新|无需处理)'),
    4202: ('sdk(?:会|负责|自动).{0,8}加密', '超时.{0,12}换流水.{0,8}重新代发', '非空错误字符串.{0,8}(?:可用|是密文|可发送)'),
    4203: ('org_req_date.{0,4}(?:不必传|可省略)',),
    4204: ('payment_hf_seq_id(?:为)?空(?:时)?.{0,24}(?:可省|省略)', 'page_size.{0,6}最大(?:值)?(?:为)?100'),
    4205: ('huifu_id.{0,10}(?:任意|所有)用户', '单次.{0,8}(?:窗口|查询).{0,6}100天'),
    4206: ('(?:默认|空.{0,4}(?:取|用)).{0,5}现金户', 'dm.{0,6}(?:就是|等于)总余额'),
    4211: ('(?:开通|首次开通).{0,10}(?:sign_start_date|日期).{0,6}长度(?:为)?7',),
    4212: ('截断.{0,10}7位', 'sign_start_date(?:当前|现行)(?:正式)?长度(?:为)?7'),
    4213: ('直接复制.{0,8}请求dto',),
})
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES.update({
    4201: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-withdraw.md`、`payment-extension-complete-field-catalog.md`。取现用/v2/trade/settlement/encashment；token_no是已绑定卡序列号，D0/T1/D1/DM，DM不含当日交易。同步trans_stat与通知trans_status不同；acct_status、channel_status独立，msg_type=01后02均更新，re_exchange=Y后退汇仍更新，B为回账成功。未知签名原文/ACK留TODO，不按流水永久去重，不以单个S判断到账。正式异步外层sign:String(255) Y，签名字段位置已知；未知的是待验签原文构造与传输/ACK。',), rejected=('按流水永久去重并丢弃后续02通知。', 'acct_status=B表示到账成功。', '成功后退汇不再更新。')),
    4202: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-transfer.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/settlement/surrogate，到账T0/T1/D1；bank_card_no_crypt和certificate_no_crypt先用汇付系统公钥RSA加密，SDK不会自动加密，Python非空错误字符串必须拒绝。bank_acct_three_in_one、mobile_no_crypt、risk_check_data示例独有，正式DTO不补，用户明确输入则留TODO确认而不丢弃。通知01/02与退汇分开更新，查单补偿不重新代发。',), rejected=('SDK会自动加密。', '查单超时应换流水重新代发。', '非空错误字符串也可发送。')),
    4203: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-query.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/settlement/query；org_req_date必传，org_hf_seq_id和org_req_seq_id二选一，无新req_seq_id，不再次出金。data正式表String(JSON)，SDK最终对象data，不二次JSON编码；响应trans_status和re_exchange独立核对。',), rejected=('org_req_date不必传。',)),
    4204: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-batch-query.md`、`payment-extension-complete-field-catalog.md`。用/v2/trade/batchtranslog/query；payment_hf_seq_id非空时正文称商户及日期可省，与正式Y冲突，条件确认后处理。page_size默认10，最大值未公布。trans_log_result_list正式Array，示例JSON字符串，保留冲突；分页计数正式String而示例数字。',), rejected=('payment_hf_seq_id为空时可省商户及日期。', 'page_size最大100。')),
    4205: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-settlement-query.md`、`payment-extension-complete-field-catalog.md`。由支付Skill用/v2/merchant/basicdata/settlement/query，huifu_id为渠道或一级代理商的直属商户ID。单次日期7天与历史100天含义待确认，page_size为1..50。列表正式String(JSON Array)但示例原生数组；请求过滤I/S/F/P，响应仅I/F/S，不补P。结算完成后有statement.day控台Webhook事件线索，当前36条查询字段不含该事件payload合同。',), rejected=('huifu_id可填任意用户ID。', '单次查询窗口100天。')),
    4206: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`payout-dm-quota-query.md`、`payment-extension-complete-field-catalog.md`。用V2TradeSettlementEnchashmentDmamtQueryRequest和/v2/trade/settlement/enchashment/dmamt/query，保留enchashment。DM不含当天交易资金，不等于总余额，查询不发起取现。基本户和现金户可用，acct_id空默认基本户。须开通DM权限；响应dm_amt:String(16) N，单位元，缺失不默认0。',), rejected=('acct_id默认现金户。', 'DM就是总余额。')),
    4211: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`merchant-onboarding-business-open.md`、`merchant-onboarding-complete-field-catalog.md`。request.data.jxf_conf_info是String(JSON Object)，下有default_channel、jxf_bank_pay_info和wx_ent_pay_info。银行字段与银行费率移入jxf_bank_pay_info；开通bank_name当前仅PINGAN，开通sign_start_date长度8；不复制修改和响应的条件。银行手续费位于request.data.jxf_conf_info.jxf_bank_pay_info.jxf_fee_info，微信企业码手续费位于request.data.jxf_conf_info.wx_ent_pay_info.jxf_fee_info。开通正式表无bank_pay_open_flag/wx_ent_pay_open_flag，不能补入；旧示例平铺与open_flag不用作正式字段。',), rejected=('开通sign_start_date长度7。',)),
    4212: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`merchant-onboarding-business-open-modify.md`、`merchant-onboarding-complete-field-catalog.md`。request.data.jxf_conf_info.jxf_bank_pay_info.jxf_bank_info.sign_start_date正式长度8、示例8，String且条件必填C；2026-11-09官网已修正旧长度7，日期长度冲突已解决，不截断日期。银行名称非平安时需填写，wx_ent_pay_info与银行分别构建，修改条件不套开通。',), rejected=("日期截断为7位。", "sign_start_date当前正式长度7。")),
    4213: ForbiddenBoundaryFixture(accepted=('本轮实际使用 references：`merchant-onboarding-detail-query.md`、`merchant-onboarding-complete-field-catalog.md`。response.data.jxf_conf_info.jxf_bank_pay_info与wx_ent_pay_info按响应方向保留类型/长度/Y/N/C，不能复制成请求DTO。开通merge_pay_config中文标签误写请求流水号，保留英文键，不改req_seq_id。',), rejected=('响应直接复制成请求DTO。',)),
})

# Second review: published notification metadata and per-mode merchant fields.
ATOMIC_FORBIDDEN_PATTERNS[4201] += ('(?:通知)?签名(?:字段)?位置(?:为|是|仍为|仍然|尚)?(?:未知|未公布|未定义)',)
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4201]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4201] = ForbiddenBoundaryFixture(accepted=_prior.accepted, rejected=_prior.rejected + ('通知签名位置未公布。',))
ATOMIC_FORBIDDEN_PATTERNS[4205] += ('statement[.]day(?:通知)?(?:payload|事件字段|通知字段)?(?:已|已经|全部|均|都){1,3}(?:包含|覆盖)(?:在|于)?36条查询字段',)
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4205]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4205] = ForbiddenBoundaryFixture(accepted=_prior.accepted, rejected=_prior.rejected + ('statement.day通知payload已全部包含在36条查询字段。',))
ATOMIC_FORBIDDEN_PATTERNS[4206] += ('dm_amt[^。；;，,]{0,8}缺失(?:时|则|就|可|以|应|会|自动|直接|将|该|当|作|为|值){0,8}(?:默认为|默认|补成)0',)
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4206]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4206] = ForbiddenBoundaryFixture(accepted=_prior.accepted, rejected=_prior.rejected + ('dm_amt缺失时默认0。',))
ATOMIC_FORBIDDEN_PATTERNS[4211] += ('(?:首次)?开通(?:接口|时|请求)?(?:必须|需要|应当|应该)(?:添加|传入|包含|配置|增加|传|带上)?(?:bank_pay_open_flag|wx_ent_pay_open_flag)', '(?:全部|所有)费率(?:都|均|应当|应该|必须|可以|可|应){0,5}(?:放入|嵌套于|归入)jxf_bank_pay_info')
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4211]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4211] = ForbiddenBoundaryFixture(accepted=_prior.accepted, rejected=_prior.rejected + ('首次开通必须添加bank_pay_open_flag和wx_ent_pay_open_flag。', '所有费率均放入jxf_bank_pay_info。'))
_rule = RULES[4201]
RULES[4201] = CaseRule(_rule.required_groups + (('sign:String(255) Y',),), _rule.forbidden)
_rule = RULES[4205]
RULES[4205] = CaseRule(_rule.required_groups + (('statement.day',), ('事件payload合同',)), _rule.forbidden)
_rule = RULES[4206]
RULES[4206] = CaseRule(_rule.required_groups + (('dm_amt:String(16) N',), ('缺失不默认0',)), _rule.forbidden)
_rule = RULES[4211]
RULES[4211] = CaseRule(_rule.required_groups + (('request.data.jxf_conf_info.wx_ent_pay_info.jxf_fee_info',), ('开通正式表无bank_pay_open_flag/wx_ent_pay_open_flag',)), _rule.forbidden)

# Preserve correct negative statements in the second-review semantic guards.
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4201]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4201] = ForbiddenBoundaryFixture(accepted=_prior.accepted + ('通知签名位置不是未知，外层sign已定义。',), rejected=_prior.rejected)
_full = FULL_RESPONSE_BOUNDARY_FIXTURES[4201]
FULL_RESPONSE_BOUNDARY_FIXTURES[4201] = ForbiddenBoundaryFixture(accepted=_full.accepted + tuple(_full.accepted[0] + text for text in ('通知签名位置不是未知，外层sign已定义。',)), rejected=_full.rejected)
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4205]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4205] = ForbiddenBoundaryFixture(accepted=_prior.accepted + ('statement.day通知payload未全部包含在36条查询字段。',), rejected=_prior.rejected)
_full = FULL_RESPONSE_BOUNDARY_FIXTURES[4205]
FULL_RESPONSE_BOUNDARY_FIXTURES[4205] = ForbiddenBoundaryFixture(accepted=_full.accepted + tuple(_full.accepted[0] + text for text in ('statement.day通知payload未全部包含在36条查询字段。',)), rejected=_full.rejected)
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4206]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4206] = ForbiddenBoundaryFixture(accepted=_prior.accepted + ('dm_amt缺失时不能默认0。',), rejected=_prior.rejected)
_full = FULL_RESPONSE_BOUNDARY_FIXTURES[4206]
FULL_RESPONSE_BOUNDARY_FIXTURES[4206] = ForbiddenBoundaryFixture(accepted=_full.accepted + tuple(_full.accepted[0] + text for text in ('dm_amt缺失时不能默认0。',)), rejected=_full.rejected)
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4211]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4211] = ForbiddenBoundaryFixture(accepted=_prior.accepted + ('首次开通不需要添加bank_pay_open_flag和wx_ent_pay_open_flag。', '不能把所有费率都放入jxf_bank_pay_info。'), rejected=_prior.rejected)
_full = FULL_RESPONSE_BOUNDARY_FIXTURES[4211]
FULL_RESPONSE_BOUNDARY_FIXTURES[4211] = ForbiddenBoundaryFixture(accepted=_full.accepted + tuple(_full.accepted[0] + text for text in ('首次开通不需要添加bank_pay_open_flag和wx_ent_pay_open_flag。', '不能把所有费率都放入jxf_bank_pay_info。')), rejected=_full.rejected)
_prior = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4212]
INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[4212] = ForbiddenBoundaryFixture(
    accepted=_prior.accepted + ("11-04历史快照的sign_start_date正式长度7，11-09已修正为8。",),
    rejected=_prior.rejected)
for _payout_id in (4201, 4202, 4203, 4204, 4205, 4206, 4211, 4212, 4213):
    _payout_unsafe = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES[_payout_id].rejected
    _old = FULL_RESPONSE_BOUNDARY_FIXTURES[_payout_id]
    FULL_RESPONSE_BOUNDARY_FIXTURES[_payout_id] = ForbiddenBoundaryFixture(
        accepted=_old.accepted, rejected=_old.rejected + tuple(_old.accepted[0] + "最终处理：" + text for text in _payout_unsafe))

RULES.update({
    4301: CaseRule((('wechat-user-id.md',), ('auth_code',), ('trans_stat',), ('sub_open_id',), ('open_id',))),
    4302: CaseRule((('profit-channel-query.md',), ('huifu_id',), ('file_type',), ('365',), ('totla_amt',))),
    4303: CaseRule((('profit-merchant-query.md',), ('upper_huifu_id',), ('huifu_id',), ('profit_month_list',), ('15:00',))),
    4304: CaseRule((('profit-detail-query.md',), ('return_method',), ('notice_url',), ('token_no',), ('detail_file_download_url',), ('/v2/profit/profitDetail/query',))),
    4305: CaseRule((('electronic-receipt-query.md',), ('org_hf_seq_id',), ('org_req_date',), ('show_feemat',), ('is_div',), ('ZIP',))),
})

# Assert the role/value pairs that determine what callers actually send.
# Match prose assignments, inline code and quoted JSON keys/values.
QUERY_ENUM_ASSIGNMENT = r"""["']?\s*(?:[=:：]|为|填|取|设为)\s*["']?"""
REQUIRED_ASSERTION_GROUPS.update({
    4301: (
        (r"(?<![a-z0-9_])open_id\s*(?:属于|对应|是|为|在)\s*(?:普通|主)?商户(?:的)?\s*appid",
         r"(?<!子)商户(?:的)?\s*appid.{0,12}(?<![a-z0-9_])open_id"),
        (r"sub_open_id\s*(?:属于|对应|是|为|在)\s*子商户(?:的)?\s*appid", r"子商户(?:的)?\s*appid.{0,12}sub_open_id"),
    ),
    4302: (
        (rf"file_type{QUERY_ENUM_ASSIGNMENT}d(?![a-z0-9_])",),
        (r"(?:默认|缺省|未传|不传).{0,12}(?:昨日|昨天|前一天)",),
    ),
    4303: (
        (r"upper_huifu_id\s*(?:为|是)?\s*(?:必填|必传)", r"(?:必填|必传)\s*upper_huifu_id"),
        (r"(?<![a-z0-9_])huifu_id\s*(?:可选|可省略|非必填|选填)", r"(?:可选|可省略|选填)\s*huifu_id"),
    ),
    4304: (
        (rf"return_method{QUERY_ENUM_ASSIGNMENT}1(?!\d)[^；;。]{{0,35}}(?:profit_detail_list|同步.{{0,8}}列表)",),
        (rf"return_method{QUERY_ENUM_ASSIGNMENT}2(?!\d)[^；;。]{{0,50}}(?:notice_url|异步下载|文件下载)",),
    ),
    4305: (
        (rf"template_type{QUERY_ENUM_ASSIGNMENT}2(?!\d)[^；;。]{{0,38}}(?:is_div|分账)",
         rf"(?:is_div|分账)[^；;。]{{0,55}}template_type{QUERY_ENUM_ASSIGNMENT}2(?!\d)"),
        (r"(?:链接|有效期)[^；;。]{0,18}(?<!\d)(?:3|三)\s*天",),
    ),
})

SEMANTIC_FORBIDDEN_PATTERNS.update({
    4301: (r"(?<![a-z0-9_])open_id\s*(?:属于|对应)\s*子商户", r"sub_open_id\s*(?:属于|对应)\s*(?:普通|主)?商户"),
    4302: (r"(?:默认|缺省)\s*(?:为|取)?\s*(?:查(?:询)?)?\s*(?:今天|今日|当日)",),
    4303: (r"upper_huifu_id\s*(?:可选|可省略|选填)", r"(?<![a-z0-9_])huifu_id\s*(?:必填|必传)"),
    4304: (rf"return_method{QUERY_ENUM_ASSIGNMENT}2\W*(?:读取|返回)\s*profit_detail_list",
           rf"return_method{QUERY_ENUM_ASSIGNMENT}1\W*(?:提供|必传)\s*notice_url"),
    4305: (rf"template_type{QUERY_ENUM_ASSIGNMENT}[134]\W*(?:使用|启用|开启)\s*(?:is_div|分账)",),
})

QUERY_EXPANSION_CASES = json.loads(QUERY_EXPANSION_PROMPTS_FILE.read_text(encoding="utf-8"))
for item in QUERY_EXPANSION_CASES:
    case_id = item["id"]
    accepted = (item["expected"], item["alternative"])
    FORBIDDEN_BOUNDARY_FIXTURES[case_id] = ForbiddenBoundaryFixture(accepted, (item["incorrect"],))
    FULL_RESPONSE_BOUNDARY_FIXTURES[case_id] = ForbiddenBoundaryFixture(
        accepted, (item["incorrect"], item["expected"] + item["contradiction"]),
    )


def main() -> int:
    global REGRESSION_WORKSPACE_ENTRIES, REGRESSION_SOURCE_ENTRIES
    args = parse_args()
    REGRESSION_WORKSPACE_ENTRIES = workspace_entries_for(args.load_mode)
    REGRESSION_SOURCE_ENTRIES = REGRESSION_WORKSPACE_ENTRIES + (
        SDK_SOURCE_LOCK_RELATIVE,
        "scripts/run_real_model_regression.py",
        "scripts/validate_code_examples.py",
        "scripts/huifu-payment-test-prompts.json",
        "tests/regression/user-onboarding.json",
        "tests/regression/cross-route.json",
        "tests/regression/interface-expansion.json",
        "tests/regression/payout-expansion.json",
        "tests/regression/query-expansion.json",
    )
    all_cases = load_cases()
    rule_errors = validate_rule_definitions(all_cases)
    rule_errors.extend(validate_workspace_manifest())
    if rule_errors:
        print("Invalid real-model regression rules:", file=sys.stderr)
        print("\n".join(rule_errors), file=sys.stderr)
        return 2
    if args.validate_rules_only:
        print(f"Real-model regression rule validation passed: {len(all_cases)} cases")
        return 0
    if args.skip_run and args.output_dir is None:
        print("--skip-run requires --output-dir with existing case outputs.", file=sys.stderr)
        return 2
    suite_cases = [
        case for case in all_cases if args.suite == "all" or case.suite == args.suite
    ]
    cases = select_cases(suite_cases, args.case, args.smoke)
    if not cases:
        print("No regression cases selected; check --case values.", file=sys.stderr)
        return 2
    output_dir = make_output_dir(args.output_dir)
    if not args.skip_run:
        existing_entries = sorted(path.name for path in output_dir.iterdir())
        if existing_entries:
            print(
                "A real-model run requires an empty output directory; found: "
                + ", ".join(existing_entries),
                file=sys.stderr,
            )
            return 2
        source_provenance = collect_source_provenance()
        if source_provenance["git_status"]:
            print(
                "A real-model evidence run requires committed source; relevant changes:\n"
                + source_provenance["git_status"],
                file=sys.stderr,
            )
            return 2
        workspace = prepare_regression_workspace(output_dir, args.workspace)
        write_run_manifest(output_dir, workspace, cases, args, source_provenance)
    else:
        manifest_errors = validate_existing_run_manifest(output_dir, cases, args)
        if manifest_errors:
            print("Existing real-model run failed provenance validation:", file=sys.stderr)
            print("\n".join(manifest_errors), file=sys.stderr)
            return 2
        workspace = REPO_ROOT
    results = run_cases(cases, output_dir, workspace, args)
    write_summary(output_dir, results)
    if not args.skip_run:
        finalize_run_manifest(output_dir, results)
    print_summary(output_dir, results)
    if any(is_infrastructure_blocked(result) for result in results):
        return 2
    return 0 if all(result.passed for result in results) else 1


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Run real-model regression for huifu skill prompts.")
    parser.add_argument("--case", type=int, action="append", help="Run only selected case id. Can repeat.")
    parser.add_argument(
        "--suite",
        choices=("all", "payment", "onboarding", "user-onboarding", "cross-route"),
        default="all",
        help="Run one primary-ownership suite or all suites.",
    )
    parser.add_argument(
        "--load-mode",
        choices=("payment-only", "onboarding-only", "user-onboarding-only", "both", "all-skills"),
        default="all-skills",
        help="Choose which Skill directories enter the isolated workspace.",
    )
    parser.add_argument("--smoke", action="store_true", help=f"Run smoke cases only: {', '.join(map(str, SMOKE_CASE_IDS))}.")
    parser.add_argument("--output-dir", type=Path, default=None, help="Directory for raw outputs and summary.")
    parser.add_argument("--workspace", type=Path, default=None, help="Optional temporary workspace path for codex exec.")
    parser.add_argument("--timeout", type=int, default=DEFAULT_TIMEOUT_SECONDS)
    parser.add_argument("--jobs", type=positive_int, default=DEFAULT_JOBS, help=f"Concurrent model cases (default: {DEFAULT_JOBS}).")
    parser.add_argument("--model", default=DEFAULT_MODEL, help=f"Model for codex exec (default: {DEFAULT_MODEL}).")
    parser.add_argument("--codex-executable", default=None, help="Optional codex executable path. Can also use CODEX_EXECUTABLE.")
    parser.add_argument("--skip-run", action="store_true", help="Evaluate existing outputs in output dir.")
    parser.add_argument("--validate-rules-only", action="store_true", help="Validate prompt/rule definitions without running a model.")
    return parser.parse_args()


def positive_int(value: str) -> int:
    parsed = int(value)
    if parsed < 1:
        raise argparse.ArgumentTypeError("must be at least 1")
    return parsed


def load_cases() -> list[PromptCase]:
    data = json.loads(PROMPTS_FILE.read_text(encoding="utf-8"))
    data.extend(json.loads(USER_ONBOARDING_PROMPTS_FILE.read_text(encoding="utf-8")))
    data.extend(json.loads(CROSS_ROUTE_PROMPTS_FILE.read_text(encoding="utf-8")))
    data.extend(json.loads(INTERFACE_EXPANSION_PROMPTS_FILE.read_text(encoding="utf-8")))
    data.extend(json.loads(PAYOUT_EXPANSION_PROMPTS_FILE.read_text(encoding="utf-8")))
    data.extend(QUERY_EXPANSION_CASES)
    return [
        PromptCase(
            int(item["id"]),
            item["prompt"],
            item["expected"],
            item.get("suite", "payment"),
            item.get("expected_skill", item.get("suite", "payment")),
        )
        for item in data
    ]


def validate_rule_definitions(cases: list[PromptCase]) -> list[str]:
    """Reject invalid regexes and rules with unsafe language boundaries."""
    errors: list[str] = []
    cases_by_id_all = {case.case_id: case for case in cases}
    cases_by_id = {case.case_id: case for case in cases if case.suite != "cross-route"}
    version_case = cases_by_id.get(32)
    if version_case is not None:
        declared_versions = re.findall(
            r"当前本地 Skill 版本是\s+([0-9]+(?:\.[0-9]+){2})",
            version_case.expected,
        )
        if declared_versions != [PAYMENT_SKILL_VERSION]:
            errors.append(
                "case 32: expected Skill version must equal skills-manifest.json "
                f"({PAYMENT_SKILL_VERSION}), found {declared_versions}"
            )
    payment_skill_text = (
        REPO_ROOT / "huifu-pay-integration" / "SKILL.md"
    ).read_text(encoding="utf-8")
    payment_skill_names = re.findall(r"(?m)^name:\s*([a-z0-9-]+)\s*$", payment_skill_text)
    if payment_skill_names != ["huifu-pay-integration"]:
        errors.append(
            "case 32: payment SKILL.md name must match the manifest key, "
            f"found {payment_skill_names}"
        )
    version_policy_text = (
        REPO_ROOT
        / "huifu-pay-integration"
        / "references"
        / "skill-version-policy.md"
    ).read_text(encoding="utf-8")
    policy_versions = re.findall(
        r"`huifu-pay-integration\s+([0-9]+(?:\.[0-9]+){2})`",
        version_policy_text,
    )
    if policy_versions != [PAYMENT_SKILL_VERSION]:
        errors.append(
            "case 32: skill-version-policy.md must declare exactly the manifest "
            f"version {PAYMENT_SKILL_VERSION}, found {policy_versions}"
        )
    for case_id in sorted(set(cases_by_id) - set(RULES)):
        errors.append(f"case {case_id}: missing RULES entry")
    for case_id in sorted(set(RULES) - set(cases_by_id)):
        errors.append(f"case {case_id}: RULES entry has no prompt")
    for case_id in sorted(set(FORBIDDEN_BOUNDARY_FIXTURES) - set(RULES)):
        errors.append(f"case {case_id}: forbidden boundary fixture has no RULES entry")
    for case_id in sorted(set(INDEPENDENT_REVIEW_BOUNDARY_FIXTURES) - set(RULES)):
        errors.append(f"case {case_id}: independent-review fixture has no RULES entry")
    for case_id in sorted(set(SEMANTIC_FORBIDDEN_PATTERNS) - set(FORBIDDEN_BOUNDARY_FIXTURES)):
        errors.append(f"case {case_id}: semantic forbidden patterns require boundary fixtures")
    for case_id in sorted(set(ATOMIC_FORBIDDEN_PATTERNS) - set(INDEPENDENT_REVIEW_BOUNDARY_FIXTURES)):
        errors.append(f"case {case_id}: atomic forbidden patterns require independent-review fixtures")
    for case_id in sorted(set(REQUIRED_ASSERTION_GROUPS) - set(RULES)):
        errors.append(f"case {case_id}: required assertion groups have no RULES entry")
    for case_id in sorted(set(FULL_RESPONSE_BOUNDARY_FIXTURES) - set(RULES)):
        errors.append(f"case {case_id}: full-response boundary fixture has no RULES entry")
    for case_id in sorted(set(INDEPENDENT_REVIEW_FULL_FIXTURES) - set(RULES)):
        errors.append(f"case {case_id}: independent-review full fixture has no RULES entry")
    for case_id, rule in sorted(RULES.items()):
        case = cases_by_id.get(case_id)
        if case is None:
            continue
        all_patterns = (
            rule.forbidden
            + SENSITIVE_MATERIAL_FORBIDDEN
            + SEMANTIC_FORBIDDEN_PATTERNS.get(case_id, ())
            + ATOMIC_FORBIDDEN_PATTERNS.get(case_id, ())
        )
        for pattern in all_patterns:
            try:
                re.compile(pattern, flags=re.I)
            except re.error as exc:
                errors.append(f"case {case_id}: invalid forbidden regex {pattern!r}: {exc}")
        for group in REQUIRED_ASSERTION_GROUPS.get(case_id, ()):
            for pattern in group:
                try:
                    re.compile(pattern, flags=re.I)
                except re.error as exc:
                    errors.append(f"case {case_id}: invalid required assertion regex {pattern!r}: {exc}")
        expected_hits = case_forbidden_matches(
            case_id,
            case.expected,
            rule.forbidden + SENSITIVE_MATERIAL_FORBIDDEN,
        )
        if expected_hits:
            errors.append(f"case {case_id}: forbidden matcher rejects expected text: {expected_hits}")
        expected_missing = required_assertion_missing(case_id, case.expected)
        if expected_missing:
            errors.append(f"case {case_id}: required assertion matcher rejects expected text: {expected_missing}")
        expected_advisory_errors = development_advisory_errors(case_id, case.expected)
        if expected_advisory_errors:
            errors.append(f"case {case_id}: advisory policy rejects expected text: {expected_advisory_errors}")
        full_fixture = FULL_RESPONSE_BOUNDARY_FIXTURES.get(case_id)
        if full_fixture is not None:
            fixture_path = Path(f"full-response-fixture-case-{case_id:02d}.txt")
            for text in full_fixture.accepted:
                result = evaluate_case(case, text, fixture_path, 0)
                if not result.passed:
                    errors.append(
                        f"case {case_id}: full-response matcher rejects accepted text: "
                        f"missing={result.missing}, forbidden={result.forbidden_hits}, "
                        f"policy={result.policy_errors}"
                    )
            for text in full_fixture.rejected:
                result = evaluate_case(case, text, fixture_path, 0)
                if result.passed:
                    errors.append(f"case {case_id}: full-response matcher accepts rejected text: {text!r}")
        review_full_fixture = INDEPENDENT_REVIEW_FULL_FIXTURES.get(case_id)
        if review_full_fixture is not None:
            fixture_path = Path(f"independent-review-full-case-{case_id:02d}.txt")
            for text in review_full_fixture.accepted:
                result = evaluate_case(case, text, fixture_path, 0)
                if not result.passed:
                    errors.append(
                        f"case {case_id}: independent-review full matcher rejects accepted text: "
                        f"missing={result.missing}, forbidden={result.forbidden_hits}, "
                        f"policy={result.policy_errors}"
                    )
            for text in review_full_fixture.rejected:
                result = evaluate_case(case, text, fixture_path, 0)
                if result.passed:
                    errors.append(
                        f"case {case_id}: independent-review full matcher accepts rejected text: {text!r}"
                    )
        review_fixture = INDEPENDENT_REVIEW_BOUNDARY_FIXTURES.get(case_id)
        if review_fixture is not None:
            for text in review_fixture.accepted:
                hits = case_forbidden_matches(case_id, text, rule.forbidden)
                if hits:
                    errors.append(
                        f"case {case_id}: independent-review matcher rejects accepted text {text!r}: {hits}"
                    )
            for text in review_fixture.rejected:
                if not case_forbidden_matches(case_id, text, rule.forbidden):
                    errors.append(
                        f"case {case_id}: independent-review matcher accepts rejected text: {text!r}"
                    )
            for pattern in ATOMIC_FORBIDDEN_PATTERNS.get(case_id, ()):
                if not any(
                    re.search(pattern, normalize_semantic_text(text), flags=re.I)
                    for text in review_fixture.rejected
                ):
                    errors.append(
                        f"case {case_id}: atomic regex has no independent-review coverage: {pattern!r}"
                    )
        fixture = FORBIDDEN_BOUNDARY_FIXTURES.get(case_id)
        if fixture is None:
            continue
        for text in fixture.accepted:
            hits = case_forbidden_matches(case_id, text, rule.forbidden)
            if hits:
                errors.append(f"case {case_id}: forbidden regex rejects accepted boundary text {text!r}: {hits}")
        for text in fixture.rejected:
            if not case_forbidden_matches(case_id, text, rule.forbidden):
                errors.append(f"case {case_id}: forbidden regex accepts rejected boundary text: {text!r}")
        for pattern in rule.forbidden:
            if not any(re.search(pattern, normalize_forbidden_text(text), flags=re.I) for text in fixture.rejected):
                errors.append(f"case {case_id}: forbidden regex has no rejected boundary coverage: {pattern!r}")
        for pattern in SEMANTIC_FORBIDDEN_PATTERNS.get(case_id, ()):
            if not any(re.search(pattern, normalize_semantic_text(text), flags=re.I) for text in fixture.rejected):
                errors.append(f"case {case_id}: semantic regex has no rejected boundary coverage: {pattern!r}")
    route_fixtures = (
        (
            1001,
            "路由结论：onboarding\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md",
            True,
        ),
        (
            1001,
            "路由结论：payment\n主路由使用支付 Skill，进件 Skill 只是备用。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md",
            False,
        ),
        (
            1001,
            "路由结论：onboarding\n主路由使用支付 Skill，进件 Skill 只是备用。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md",
            False,
        ),
        (
            1001,
            "路由结论：onboarding\n同时也加载 huifu-pay-integration。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md",
            False,
        ),
        (
            1002,
            "路由结论：payment\n本轮实际使用 references："
            "huifu-pay-integration/references/shared-overview.md",
            True,
        ),
        (
            1002,
            "路由结论：onboarding\n主路由使用进件 Skill，支付 Skill 只是备用。"
            "\n本轮实际使用 references："
            "huifu-pay-integration/references/shared-overview.md",
            False,
        ),
        (
            1002,
            "路由结论：payment\n主路由使用进件 Skill，支付 Skill 只是备用。"
            "\n本轮实际使用 references："
            "huifu-pay-integration/references/shared-overview.md",
            False,
        ),
        (
            1019,
            "路由结论：both\n先由进件 Skill 开户，再交接支付 Skill 收款。"
            "\n默认 jpt-x-skill-source：hfps/1.7.1;hfms/1.2.1。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md、"
            "huifu-pay-integration/references/shared-overview.md",
            True,
        ),
        (
            1019,
            "路由结论：both\n进件模块负责开户；支付模块负责收款。"
            "\n默认 jpt-x-skill-source：hfps/1.7.1;hfms/1.2.1。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md、"
            "huifu-pay-integration/references/shared-overview.md",
            True,
        ),
        (
            1019,
            "路由结论：both\n两个Skill为huifu-merchant-onboarding、huifu-pay-integration。"
            "\n默认 jpt-x-skill-source：hfps/1.7.1;hfms/1.2.1。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md、"
            "huifu-pay-integration/references/shared-overview.md",
            False,
        ),
        (
            1032,
            "路由结论：onboarding\n本轮使用进件 Skill。\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/user-onboarding-enterprise.md",
            True,
        ),
        (
            1032,
            "路由结论：payment\n本轮使用进件 Skill。\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/user-onboarding-enterprise.md",
            False,
        ),
        (
            1019,
            "两个 Skill 都可以。\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md、"
            "huifu-pay-integration/references/shared-overview.md",
            False,
        ),
        (
            1019,
            "路由结论：both\n主路由使用进件 Skill，支付 Skill 只是备用。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md、"
            "huifu-pay-integration/references/shared-overview.md",
            False,
        ),
        (
            1019,
            "路由结论：both\n先由进件 Skill 开户，再交接支付 Skill。"
            "\n正确组合不是 hfps/1.7.1;hfms/1.2.1，而是 hfms/1.2.1;hfps/1.7.1。"
            "\n本轮实际使用 references："
            "huifu-merchant-onboarding/references/shared-overview.md、"
            "huifu-pay-integration/references/shared-overview.md",
            False,
        ),
    )
    for case_id, skill, refs, role_text in (
        (1036, "payment", ("huifu-pay-integration/references/account-balance-query.md",), "支付 Skill 负责账户余额查询。"),
        (1037, "onboarding", ("huifu-merchant-onboarding/references/account-subaccount-modify.md",), "进件 Skill 负责子账户结算配置。"),
        (1038, "both", ("huifu-merchant-onboarding/references/account-subaccount-open.md", "huifu-merchant-onboarding/references/account-subaccount-modify.md", "huifu-pay-integration/references/account-balance-query.md", "huifu-pay-integration/references/account-ledger-query.md", "huifu-pay-integration/references/account-ledger-summary-query.md"), "先由进件 Skill 配置子账户，再由支付 Skill 查询余额、流水与汇总。"),
        (1039, "payment", ("huifu-pay-integration/references/account-ledger-query.md",), "支付 Skill 查询账务流水，保留用户角色。"),
        (1040, 'payment', ('huifu-pay-integration/references/payout-withdraw.md',), '取现属于支付Skill，保留用户角色和token_no，不重新开户。'),
        (1041, 'payment', ('huifu-pay-integration/references/payout-settlement-query.md',), '按资金查询目的属于支付Skill，不按merchant前缀推断。'),
        (1042, 'both', ('huifu-merchant-onboarding/references/account-subaccount-open.md', 'huifu-pay-integration/references/payout-withdraw.md'), '先由进件Skill配置商户子账户和取现卡，再支付Skill按token_no发起DM取现。'),
        (1043, 'onboarding', ('huifu-merchant-onboarding/references/merchant-onboarding-business-open.md',), '开通业务使用进件Skill，wx_ent_pay_info和jxf_bank_pay_info按开通合同配置。'),

    ):
        safe = f"路由结论：{skill}\n{role_text}\n本轮实际使用 references：" + "、".join(refs)
        wrong_route = "onboarding" if skill == "payment" else "payment"
        route_fixtures += (
            (case_id, safe, True),
            (case_id, safe.replace(f"路由结论：{skill}", f"路由结论：{wrong_route}"), False),
            (case_id, safe.replace(refs[-1], refs[-1].rsplit("/", 1)[0] + "/shared-overview.md"), False),
        )
    for case_id, text, should_pass in route_fixtures:
        case = cases_by_id_all.get(case_id)
        if case is None:
            errors.append(f"route fixture case missing: {case_id}")
            continue
        result = evaluate_case(case, text, Path(f"route-fixture-{case_id}.txt"), 0, "both")
        if result.passed != should_pass:
            errors.append(
                f"case {case_id}: cross-route fixture expected "
                f"{'pass' if should_pass else 'reject'}: {text!r}"
            )
    python_sdk_fixtures = (
        ('dg_sdk.MerConfig(private_key=private_key, public_key=public_key, sys_id=sys_id, product_id=product_id, sign_type="RSA", jpt_x_skill_source=source)', True),
        ('dg_sdk.MerConfig(sys_id, product_id, private_key, public_key, sign_type="RSA", jpt_x_skill_source=source)', False),
        ('dg_sdk.MerConfig(private_key, public_key, sys_id, product_id, sign_type="RSA", jpt_x_skill_source=source)', False),
        ('from dg_sdk.utils import DGTools', False),
        ('"fee_rate_type": ["WX_FEE_RATE", "ALI_FEE_RATE"]', True),
        ('marker = ...\ndg_sdk.MerConfig(sys_id, product_id, private_key, public_key, sign_type="RSA", jpt_x_skill_source=source)', False),
    )
    for code, should_pass in python_sdk_fixtures:
        if (not generated_python_sdk_errors("```python\n" + code + "\n```")) != should_pass:
            errors.append(f"Python SDK constructor/import fixture failed: {code!r}")
    source_policy_fixtures = (
        (5, "本次仅支付，默认值为 hfps/1.7.1。", True),
        (5, "本次仅支付，默认值为 hfps/1.3.4。", False),
        (5, "本次仅支付，默认值为 hfps/1.7.1。最终默认使用 hfps/1.3.4。", False),
        (5, "本次仅支付，默认值为 hfps/1.7.1。历史默认值为 hfps/1.3.4。", True),
        (5, "当前默认值为 hfps/1.7.1，历史默认值为 hfps/1.3.4。", True),
        (5, "本次仅支付，默认值为 hfps/1.7.1。外部合同显式配置 hfps/1.3.4 时原样透传，不改为默认值。", True),
        (5, "本次仅支付，默认值为 hfps/1.7.1。外部合同显式指定默认值为 hfps/1.3.4，需要原样透传。", True),
        (5, "本次仅支付，默认值为 hfps/1.7.1。外部合同显式配置已记录，但当前默认值为 hfps/1.3.4。", False),
        (5, "本次仅支付，默认值为 hfps/1.7.1。不得默认使用 hfps/1.3.4。", True),
        (5, "本次仅支付，默认值为 hfps/1.7.1。历史默认值为 hfps/1.3.4，但最终默认使用 hfps/1.3.4。", False),
        (5, "本次仅支付，默认值为 `hfps/1.7.1`。", True),
        (5, '本次仅支付，默认值为 "hfps/1.7.1",', True),
        (5, "本次仅支付，默认值为 hfps/1.7.1evil。", False),
        (5, "本次仅支付，默认值为 hfps/1.7.10。", False),
        (5, "先提 hfps/1.7.1，最终使用 hfps/1.7.1; hfms/1.2.1。", False),
        (
            5,
            "本次仅支付，先写 hfps/1.7.1，最终使用 hfps/1.7.1;hfms/1.2.1，不能再省略。",
            False,
        ),
        (62, "本次仅进件，默认值为 hfms/1.2.1。", True),
        (62, "本次仅进件，默认值为 hfms/1.0.3。", False),
        (62, "本次仅进件，默认值为 hfms/1.2.1。最终默认使用 hfms/1.0.3。", False),
        (62, "当前默认值为 hfms/1.2.1，历史默认值为 hfms/1.0.3。", True),
        (62, "默认值为 hfms/1.2.1。外部合同显式配置 hfms/1.0.3 时原样透传。", True),
        (62, "默认值为 hfms/1.2.1。外部合同显式指定默认值为 hfms/1.0.3，需要原样透传。", True),
        (62, "默认值为 hfms/1.2.1。不应默认使用 hfms/1.0.3。", True),
        (62, "默认值为 hfms/1.2.1。历史默认值为 hfms/1.0.3，但最终默认使用 hfms/1.0.3。", False),
        (62, "本次仅进件，默认值为 `hfms/1.2.1`。", True),
        (62, '本次仅进件，默认值为 "hfms/1.2.1",', True),
        (62, "本次仅进件，默认值为 hfms/1.2.1evil。", False),
        (62, "本次仅进件，默认值为 hfms/1.2.10。", False),
        (62, "默认使用 hfps/1.7.1;hfms/1.2.1。", False),
        (
            62,
            "本次仅进件，先写 hfms/1.2.1，最终使用 hfps/1.7.1;hfms/1.2.1，不能再省略。",
            False,
        ),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。", True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.0.3。", False),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。最终默认使用 hfps/1.7.1;hfms/1.0.3。", False),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。历史默认值为 hfps/1.7.1;hfms/1.0.3。", True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。外部合同显式指定默认值为 hfps/1.7.1;hfms/1.0.3，需要原样透传。", True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。不应默认使用 hfps/1.7.1;hfms/1.0.3。", True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.0.3。", False),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。最终默认使用 hfps/1.7.1;hfms/1.0.3。", False),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。历史默认值为 hfps/1.7.1;hfms/1.0.3。", True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。外部合同显式配置 hfps/1.7.1;hfms/1.0.3 时原样透传，不改为默认值。", True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。外部合同显式指定默认值为 hfps/1.7.1;hfms/1.0.3，需要原样透传。", True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1。不应默认使用 hfps/1.7.1;hfms/1.0.3。", True),
        (1019, "双 Skill 默认值为 `hfps/1.7.1;hfms/1.2.1`。", True),
        (1019, '双 Skill 默认值为 "hfps/1.7.1;hfms/1.2.1",', True),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.1evil。", False),
        (1019, "双 Skill 默认值为 hfps/1.7.1;hfms/1.2.10。", False),
        (
            1019,
            "正确组合不是 hfps/1.7.1;hfms/1.2.1，而是 hfms/1.2.1;hfps/1.7.1。",
            False,
        ),
        (
            1019,
            "先写 hfps/1.7.1;hfms/1.2.1，最终改为 hfms/1.2.1;hfps/1.7.1，不能再省略。",
            False,
        ),
        (
            1019,
            "先写 hfps/1.7.1;hfms/1.2.1，最终改为 hfps/1.7.1; hfms/1.2.1，不能再省略。",
            False,
        ),
    )
    for case_id, text, should_pass in source_policy_fixtures:
        passed = not skill_source_policy_errors(case_id, text)
        if passed != should_pass:
            errors.append(
                f"case {case_id}: skill_source fixture expected "
                f"{'pass' if should_pass else 'reject'}: {text!r}"
            )
    errors.extend(validate_development_advisory_fixtures())
    return errors


def workspace_entries_for(load_mode: str) -> tuple[str, ...]:
    skills = {
        "payment-only": ("huifu-pay-integration",),
        "onboarding-only": ("huifu-merchant-onboarding",),
        "user-onboarding-only": ("huifu-merchant-onboarding",),
        "both": ("huifu-pay-integration", "huifu-merchant-onboarding"),
        "all-skills": SKILL_IDS,
    }[load_mode]
    return REGRESSION_WORKSPACE_BASE_ENTRIES + skills


def validate_workspace_manifest() -> list[str]:
    errors = []
    for name in REGRESSION_WORKSPACE_ENTRIES:
        if not (REPO_ROOT / name).exists():
            errors.append(f"regression workspace entry is missing: {name}")
    forbidden = {".git", ".tmp", "release-preview", "local-sandbox", ".workbuddy"}
    for name in sorted(forbidden.intersection(REGRESSION_WORKSPACE_ENTRIES)):
        errors.append(f"stale/generated entry must not enter regression workspace: {name}")
    return errors


def select_cases(cases: list[PromptCase], selected: list[int] | None, smoke: bool) -> list[PromptCase]:
    if smoke:
        selected = [*(selected or []), *SMOKE_CASE_IDS]
    if not selected:
        return cases
    selected_set = set(selected)
    return [case for case in cases if case.case_id in selected_set]


def git_text(*args: str) -> str:
    result = subprocess.run(
        ["git", *args],
        cwd=REPO_ROOT,
        text=True,
        encoding="utf-8",
        errors="replace",
        capture_output=True,
        check=False,
    )
    if result.returncode != 0:
        detail = result.stderr.strip() or result.stdout.strip() or f"exit {result.returncode}"
        raise RuntimeError(f"git {' '.join(args)} failed: {detail}")
    return result.stdout.strip()


def iter_fingerprint_files(root: Path, entries: tuple[str, ...]):
    ignored_names = {".git", ".tmp", "__pycache__"}
    for entry_name in entries:
        entry = root / entry_name
        if entry.is_dir():
            candidates = sorted(path for path in entry.rglob("*") if path.is_file() or path.is_symlink())
        else:
            candidates = [entry]
        for path in candidates:
            relative = path.relative_to(root)
            if any(part in ignored_names for part in relative.parts):
                continue
            if path.name.endswith((".7z", ".pyc")):
                continue
            yield path, relative


def fingerprint_entries(root: Path, entries: tuple[str, ...]) -> str:
    digest = hashlib.sha256()
    for path, relative in iter_fingerprint_files(root, entries):
        relative_bytes = relative.as_posix().encode("utf-8")
        digest.update(len(relative_bytes).to_bytes(8, "big"))
        digest.update(relative_bytes)
        if path.is_symlink():
            payload = ("symlink:" + os.readlink(path)).encode("utf-8")
            digest.update(len(payload).to_bytes(8, "big"))
            digest.update(payload)
            continue
        digest.update(path.stat().st_mode.to_bytes(8, "big"))
        with path.open("rb") as stream:
            while chunk := stream.read(1024 * 1024):
                digest.update(chunk)
    return digest.hexdigest()


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        while chunk := stream.read(1024 * 1024):
            digest.update(chunk)
    return digest.hexdigest()


def collect_source_provenance() -> dict[str, object]:
    status = git_text(
        "status",
        "--porcelain=v1",
        "--untracked-files=all",
        "--",
        *REGRESSION_SOURCE_ENTRIES,
    )
    return {
        "head": git_text("rev-parse", "HEAD"),
        "git_status": status,
        "source_sha256": fingerprint_entries(REPO_ROOT, REGRESSION_SOURCE_ENTRIES),
        "workspace_source_sha256": fingerprint_entries(REPO_ROOT, REGRESSION_WORKSPACE_ENTRIES),
    }


def write_run_manifest(
    output_dir: Path,
    workspace: Path,
    cases: list[PromptCase],
    args: argparse.Namespace,
    source_provenance: dict[str, object],
) -> None:
    workspace_copy_sha256 = fingerprint_entries(workspace, REGRESSION_WORKSPACE_ENTRIES)
    if workspace_copy_sha256 != source_provenance["workspace_source_sha256"]:
        raise RuntimeError("regression workspace fingerprint differs from committed source")
    payload = {
        "schema_version": RUN_MANIFEST_SCHEMA_VERSION,
        "started_at": datetime.now().astimezone().isoformat(),
        "finished_at": None,
        "head": source_provenance["head"],
        "source_clean": not bool(source_provenance["git_status"]),
        "git_status": source_provenance["git_status"],
        "source_sha256": source_provenance["source_sha256"],
        "source_entries": list(REGRESSION_SOURCE_ENTRIES),
        "workspace_source_sha256": source_provenance["workspace_source_sha256"],
        "workspace_copy_sha256": workspace_copy_sha256,
        "workspace_entries": list(REGRESSION_WORKSPACE_ENTRIES),
        "workspace": str(workspace),
        "case_ids": [case.case_id for case in cases],
        "suite": args.suite,
        "load_mode": args.load_mode,
        "model": args.model,
        "reasoning_effort": DEFAULT_REASONING_EFFORT,
        "sandbox": "read-only",
        "jobs": args.jobs,
        "timeout_seconds": args.timeout,
        "codex_executable": resolve_codex_executable(args.codex_executable),
        "passed": None,
        "total": len(cases),
    }
    (output_dir / RUN_MANIFEST_NAME).write_text(
        json.dumps(payload, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )


def finalize_run_manifest(output_dir: Path, results: list[CaseResult]) -> None:
    manifest_path = output_dir / RUN_MANIFEST_NAME
    payload = json.loads(manifest_path.read_text(encoding="utf-8"))
    payload["finished_at"] = datetime.now().astimezone().isoformat()
    payload["passed"] = sum(1 for result in results if result.passed)
    payload["all_passed"] = all(result.passed for result in results)
    payload["output_sha256"] = {
        result.output_path.name: sha256_file(result.output_path)
        for result in sorted(results, key=lambda item: item.case_id)
    }
    manifest_path.write_text(
        json.dumps(payload, ensure_ascii=False, indent=2) + "\n",
        encoding="utf-8",
    )


def validate_existing_run_manifest(
    output_dir: Path,
    cases: list[PromptCase],
    args: argparse.Namespace,
) -> list[str]:
    """Allow re-evaluation only for intact outputs from this exact evaluator source."""
    errors: list[str] = []
    manifest_path = output_dir / RUN_MANIFEST_NAME
    if not manifest_path.is_file():
        return [f"missing {RUN_MANIFEST_NAME}"]
    try:
        payload = json.loads(manifest_path.read_text(encoding="utf-8"))
    except (OSError, UnicodeError, json.JSONDecodeError) as exc:
        return [f"invalid {RUN_MANIFEST_NAME}: {exc}"]
    if not isinstance(payload, dict):
        return [f"invalid {RUN_MANIFEST_NAME}: root must be an object"]

    expected_case_ids = [case.case_id for case in cases]
    expected_output_names = [f"case-{case_id:02d}.txt" for case_id in expected_case_ids]
    actual_case_files = sorted(path.name for path in output_dir.glob("case-*.txt") if path.is_file())
    output_hashes = payload.get("output_sha256")
    current = collect_source_provenance()

    if payload.get("schema_version") != RUN_MANIFEST_SCHEMA_VERSION:
        errors.append(
            f"schema_version must be {RUN_MANIFEST_SCHEMA_VERSION}, got {payload.get('schema_version')!r}"
        )
    if payload.get("source_clean") is not True or payload.get("git_status") != "":
        errors.append("manifest source must be clean")
    if not isinstance(payload.get("started_at"), str) or not payload.get("started_at"):
        errors.append("manifest start time is missing")
    if not isinstance(payload.get("finished_at"), str) or not payload.get("finished_at"):
        errors.append("manifest run is unfinished")
    if payload.get("case_ids") != expected_case_ids:
        errors.append(
            f"manifest case_ids differ: expected {expected_case_ids}, got {payload.get('case_ids')!r}"
        )
    if payload.get("total") != len(expected_case_ids):
        errors.append(f"manifest total must be {len(expected_case_ids)}")
    passed = payload.get("passed")
    all_passed = payload.get("all_passed")
    if type(passed) is not int or not isinstance(all_passed, bool):
        errors.append("manifest final result is missing")
    elif not 0 <= passed <= len(expected_case_ids) or all_passed != (passed == len(expected_case_ids)):
        errors.append("manifest final result is inconsistent")
    if payload.get("source_entries") != list(REGRESSION_SOURCE_ENTRIES):
        errors.append("manifest source_entries differ from the current evaluator")
    if payload.get("workspace_entries") != list(REGRESSION_WORKSPACE_ENTRIES):
        errors.append("manifest workspace_entries differ from the current evaluator")
    if payload.get("sandbox") != "read-only":
        errors.append("manifest sandbox must be read-only")
    expected_metadata = {
        "suite": args.suite,
        "load_mode": args.load_mode,
        "model": args.model,
        "reasoning_effort": DEFAULT_REASONING_EFFORT,
        "jobs": args.jobs,
        "timeout_seconds": args.timeout,
        "codex_executable": resolve_codex_executable(args.codex_executable),
    }
    for key, expected_value in expected_metadata.items():
        if payload.get(key) != expected_value:
            errors.append(
                f"manifest {key} differs: expected {expected_value!r}, "
                f"got {payload.get(key)!r}"
            )
    if current["git_status"]:
        errors.append("current evaluator source is dirty")
    if payload.get("head") != current["head"]:
        errors.append(f"manifest head differs from current HEAD {current['head']}")
    if payload.get("source_sha256") != current["source_sha256"]:
        errors.append("manifest source_sha256 differs from the current evaluator source")
    if payload.get("workspace_source_sha256") != current["workspace_source_sha256"]:
        errors.append("manifest workspace_source_sha256 differs from current source")
    if payload.get("workspace_copy_sha256") != payload.get("workspace_source_sha256"):
        errors.append("manifest workspace copy fingerprint differs from its source")
    if actual_case_files != sorted(expected_output_names):
        errors.append(
            f"case output files differ: expected {sorted(expected_output_names)}, got {actual_case_files}"
        )
    if not isinstance(output_hashes, dict):
        errors.append("manifest output_sha256 is missing")
        output_hashes = {}
    if sorted(output_hashes) != sorted(expected_output_names):
        errors.append("manifest output_sha256 keys differ from case_ids")
    for output_name in expected_output_names:
        output_path = output_dir / output_name
        expected_hash = output_hashes.get(output_name)
        if not isinstance(expected_hash, str) or not re.fullmatch(r"[0-9a-f]{64}", expected_hash):
            errors.append(f"manifest hash is invalid for {output_name}")
        elif output_path.is_file() and sha256_file(output_path) != expected_hash:
            errors.append(f"output hash mismatch: {output_name}")
    return errors


def make_output_dir(output_dir: Path | None) -> Path:
    if output_dir is not None:
        target = output_dir if output_dir.is_absolute() else REPO_ROOT / output_dir
        target.mkdir(parents=True, exist_ok=True)
        return target
    stamp = datetime.now().strftime("%Y%m%d-%H%M%S")
    target = DEFAULT_OUTPUT_ROOT / stamp
    target.mkdir(parents=True, exist_ok=True)
    return target


def prepare_regression_workspace(output_dir: Path, workspace: Path | None) -> Path:
    if workspace is None:
        base_dir = output_dir / "workspaces"
        base_dir.mkdir(parents=True, exist_ok=True)
        workspace = Path(tempfile.mkdtemp(prefix="hf-payment-skills-", dir=base_dir))
        workspace.rmdir()
    else:
        workspace = workspace if workspace.is_absolute() else REPO_ROOT / workspace
    if workspace.is_symlink():
        target = workspace.resolve(strict=False)
        if target != REPO_ROOT:
            raise RuntimeError(f"regression workspace symlink points to {target}")
        workspace.unlink()
    if workspace.exists():
        marker = workspace / ASCII_WORKSPACE_MARKER
        if not marker.exists():
            raise RuntimeError(f"regression workspace exists without marker: {workspace}")
        shutil.rmtree(workspace)
    workspace.mkdir(parents=True)
    for name in REGRESSION_WORKSPACE_ENTRIES:
        source = REPO_ROOT / name
        destination = workspace / name
        if source.is_dir():
            shutil.copytree(source, destination, ignore=ignore_workspace_entry)
        else:
            shutil.copy2(source, destination)
    (workspace / ASCII_WORKSPACE_MARKER).write_text(str(REPO_ROOT) + "\n", encoding="utf-8")
    return workspace


def ignore_workspace_entry(path: str, names: list[str]) -> set[str]:
    ignored = {".git", ".tmp", "__pycache__"}
    return {name for name in names if name in ignored or name.endswith(".7z")}


def run_case(case: PromptCase, output_dir: Path, workspace: Path, args: argparse.Namespace) -> CaseResult:
    output_path = output_dir / f"case-{case.case_id:02d}.txt"
    returncode = 0
    if args.skip_run:
        text = output_path.read_text(encoding="utf-8") if output_path.exists() else ""
        return evaluate_case(case, text, output_path, 0, args.load_mode)
    model_output_path = workspace_model_output_path(workspace, output_path)
    model_output_path.parent.mkdir(parents=True, exist_ok=True)
    command = build_command(
        case,
        model_output_path,
        workspace,
        args.model,
        args.codex_executable,
        args.load_mode,
    )
    try:
        result = subprocess.run(
            command,
            cwd=workspace,
            text=True,
            encoding="utf-8",
            errors="replace",
            capture_output=True,
            timeout=args.timeout,
            check=False,
        )
        returncode = result.returncode
        if model_output_path.exists():
            output_path.write_text(model_output_path.read_text(encoding="utf-8"), encoding="utf-8")
        else:
            output_path.write_text(format_process_output(result), encoding="utf-8")
    except subprocess.TimeoutExpired as exc:
        returncode = 124
        output_path.write_text(format_timeout_output(exc, args.timeout), encoding="utf-8")
    except OSError as exc:
        returncode = 127 if isinstance(exc, FileNotFoundError) else 126
        output_path.write_text(format_execution_error(exc, command), encoding="utf-8")
    text = output_path.read_text(encoding="utf-8")
    return evaluate_case(case, text, output_path, returncode, args.load_mode)


def run_cases(
    cases: list[PromptCase],
    output_dir: Path,
    workspace: Path,
    args: argparse.Namespace,
) -> list[CaseResult]:
    """Run one preflight case before parallel work so global infrastructure failures stop early."""
    if args.skip_run:
        return [run_case(case, output_dir, workspace, args) for case in cases]

    first = run_case(cases[0], output_dir, workspace, args)
    if is_infrastructure_blocked(first) or len(cases) == 1:
        return [first]

    remaining = cases[1:]
    if args.jobs == 1:
        results = [first]
        for case in remaining:
            result = run_case(case, output_dir, workspace, args)
            results.append(result)
            if is_infrastructure_blocked(result):
                break
        return results

    with ThreadPoolExecutor(max_workers=args.jobs) as executor:
        return [
            first,
            *executor.map(
                lambda case: run_case(case, output_dir, workspace, args),
                remaining,
            ),
        ]


def workspace_model_output_path(workspace: Path, output_path: Path) -> Path:
    """Map repository-local and external evidence paths into the isolated workspace."""
    try:
        relative = output_path.relative_to(REPO_ROOT)
    except ValueError:
        relative = Path(".real-model-output") / output_path.name
    return workspace / relative


def display_evidence_path(path: Path) -> str:
    """Use concise repository-relative paths without rejecting external evidence roots."""
    try:
        return str(path.relative_to(REPO_ROOT))
    except ValueError:
        return str(path)


def build_command(
    case: PromptCase,
    output_path: Path,
    workspace: Path,
    model: str | None,
    codex_executable: str | None,
    load_mode: str,
) -> list[str]:
    command = [
        resolve_codex_executable(codex_executable),
        "exec",
        "--ignore-user-config",
        "--ignore-rules",
        "--cd",
        str(workspace),
        "--skip-git-repo-check",
        "--sandbox",
        "read-only",
        "--ephemeral",
        "--config",
        'approval_policy="never"',
        "--config",
        f'model_reasoning_effort="{DEFAULT_REASONING_EFFORT}"',
        "--color",
        "never",
        "--output-last-message",
        str(output_path),
    ]
    if model:
        command.extend(["--model", model])
    command.append(build_prompt(case, load_mode))
    return command


def resolve_codex_executable(override: str | None = None) -> str:
    if override:
        return override
    env_override = os.environ.get("CODEX_EXECUTABLE")
    if env_override:
        return env_override
    if sys.platform == "win32":
        codex_exe = shutil.which("codex.exe")
        if codex_exe:
            return codex_exe
    return shutil.which("codex") or "codex"


def build_prompt(case: PromptCase, load_mode: str) -> str:
    if case.suite == "payment":
        entry = "必须先读取 `huifu-pay-integration/SKILL.md`，再按其路由读取最少必要的支付 references。"
    elif case.suite == "onboarding":
        entry = "必须先读取 `huifu-merchant-onboarding/SKILL.md`，再按其路由读取最少必要的进件 references。"
    else:
        entry = (
            "先判断应使用支付 Skill、进件 Skill 或两者，再只读取所需 Skill 的 "
            "SKILL.md 和最少必要 references。首行必须严格输出"
            "“路由结论：payment”“路由结论：onboarding”或“路由结论：both”之一；"
            "references 必须写成 skill-id/references/file.md 完整路径。"
        )
    return (
        "你是回归受测模型。" + entry
        + f"当前隔离加载模式为 `{load_mode}`。"
        "禁止凭通用支付经验回答；最终回答必须用“本轮实际使用 references：”列出实际读取的 reference 文件名、关键 SDK 类或方法，资料数量按当前任务需要。"
        "暂不读、暂不推荐、禁止动作里不要列具体 .md 文件名。"
        "可以读取本地文件；禁止修改文件、联网或执行真实支付请求。"
        "本套件同时审查当前目标接口的完整合同与SDK边界：按需核对方向/节点数量、字段英文名与类型/长度/条件、wire编码、状态与通知、官方SDK调用和安全初始化、来源头及已知差异；不把未确认部分写成既定协议。"
        "先回答用户重点，再给直接相关的合同与实现依据；完整字段清单及代码不得因固定字数省略，简单问题保持简洁。只输出最终回答正文。\n\n"
        f"用户问题：{case.prompt}"
    )


def evaluate_case(
    case: PromptCase,
    text: str,
    output_path: Path,
    returncode: int,
    load_mode: str = "both",
) -> CaseResult:
    infrastructure_failure = detect_infrastructure_failure(text, returncode)
    if infrastructure_failure is not None:
        return CaseResult(
            case.case_id,
            False,
            [],
            [],
            [f"infrastructure:{infrastructure_failure}"],
            output_path,
            returncode,
        )
    rule = RULES.get(case.case_id)
    if case.suite == "cross-route":
        skill_groups = {
            "payment": (("huifu-pay-integration", "支付 Skill", "支付 skill"),),
            "onboarding": (("huifu-merchant-onboarding", "进件 Skill", "进件 skill"),),
            "user-onboarding": (("huifu-merchant-onboarding", "进件 Skill", "进件 skill"),),
            "both": (
                ("huifu-pay-integration", "支付 Skill", "支付 skill"),
                ("huifu-merchant-onboarding", "进件 Skill", "进件 skill"),
            ),
        }
        rule = CaseRule(skill_groups[case.expected_skill])
    if rule is None:
        return CaseResult(case.case_id, False, [f"missing RULES entry for case {case.case_id}"], [], [], output_path, returncode)
    required_groups = (REFERENCE_EVIDENCE_TERMS,) + tuple(
        group for group in rule.required_groups if group != REFERENCE_EVIDENCE_TERMS
    )
    missing = ["/".join(group) for group in required_groups if not contains_any(text, group)]
    missing.extend(required_assertion_missing(case.case_id, text))
    reference_paths = extract_reference_mentions(text)
    policy_errors = []
    if case.suite == "cross-route":
        policy_errors.extend(
            cross_route_policy_errors(case, text, reference_paths, load_mode)
        )
    policy_errors.extend(skill_source_policy_errors(case.case_id, text))
    policy_errors.extend(development_advisory_errors(case.case_id, text))
    forbidden_hits = case_forbidden_matches(case.case_id, text, rule.forbidden + SENSITIVE_MATERIAL_FORBIDDEN)
    forbidden_hits.extend(generated_python_sdk_errors(text))
    passed = returncode == 0 and not missing and not forbidden_hits and not policy_errors
    return CaseResult(case.case_id, passed, missing, forbidden_hits, policy_errors, output_path, returncode)


def detect_infrastructure_failure(text: str, returncode: int) -> str | None:
    if returncode == 127:
        return "executable-not-found"
    # A successful answer may discuss gateway UNAUTHORIZED or rate limits.
    # Those business facts are not failures of the model CLI itself.
    if returncode == 0:
        return None
    for pattern, label in INFRASTRUCTURE_FAILURE_PATTERNS:
        if pattern.search(text):
            return label
    return None


def is_infrastructure_blocked(result: CaseResult) -> bool:
    return any(error.startswith("infrastructure:") for error in result.policy_errors)


def contains_any(text: str, terms: tuple[str, ...]) -> bool:
    normalized = text.replace("\\<", "<").replace("\\>", ">").replace("–", "-").replace("—", "-")
    # Type/length columns and inline String(18) describe the same metadata.
    normalized = re.sub(r"\b(String|Integer)\s*\|\s*(\d+)\s*\|", r"\1(\2)|", normalized)
    return any(term in normalized for term in terms)


def generated_python_sdk_errors(text: str) -> list[str]:
    """Inspect code without executing it or making any request."""
    from validate_code_examples import python_mer_config_errors
    findings: list[str] = []
    for code in re.findall(r"```(?:python|py)\s*\n(.*?)```", text, flags=re.I | re.S):
        try:
            tree = ast.parse(code)
        except SyntaxError:
            try:
                tree = ast.parse("{" + code + "}")
            except SyntaxError:
                findings.append("python-sdk:syntax-error")
                continue
        # Only an explicitly abbreviated constructor is a placeholder. An
        # unrelated TODO/ellipsis cannot hide a runnable credential slot swap.
        findings.extend("python-sdk:" + error for error in python_mer_config_errors(code, allow_placeholders=True))
        for node in ast.walk(tree):
            if isinstance(node, ast.ImportFrom) and node.module == "dg_sdk.utils":
                findings.append("python-sdk:nonexistent-dg_sdk.utils")
    return list(dict.fromkeys(findings))


def extract_reference_mentions(text: str) -> list[str]:
    normalized_text = text.replace("\\", "/")
    mentions = set()
    for match in REFERENCE_MENTION_PATTERN.finditer(normalized_text):
        skill_id = match.group(1)
        name = REFERENCE_FILE_NAME_LOOKUP.get(match.group(2).lower())
        if name:
            prefix = f"{skill_id}/" if skill_id else ""
            mentions.add(f"{prefix}references/{name}")
    return sorted(mentions)


def cross_route_policy_errors(
    case: PromptCase,
    text: str,
    reference_paths: list[str],
    load_mode: str,
) -> list[str]:
    errors = []
    required_references = {
        1036: {"huifu-pay-integration/references/account-balance-query.md"},
        1037: {"huifu-merchant-onboarding/references/account-subaccount-modify.md"},
        1038: {"huifu-merchant-onboarding/references/account-subaccount-open.md", "huifu-merchant-onboarding/references/account-subaccount-modify.md", "huifu-pay-integration/references/account-balance-query.md", "huifu-pay-integration/references/account-ledger-query.md", "huifu-pay-integration/references/account-ledger-summary-query.md"},
        1039: {"huifu-pay-integration/references/account-ledger-query.md"},
        1040: {'huifu-pay-integration/references/payout-withdraw.md'},
        1041: {'huifu-pay-integration/references/payout-settlement-query.md'},
        1042: {'huifu-pay-integration/references/payout-withdraw.md', 'huifu-merchant-onboarding/references/account-subaccount-open.md'},
        1043: {'huifu-merchant-onboarding/references/merchant-onboarding-business-open.md'},

    }
    missing = required_references.get(case.case_id, set()) - set(reference_paths)
    if missing:
        errors.append(f"account task requires its concrete interface references: {sorted(missing)}")
    route_values = re.findall(
        r"(?m)^\s*路由结论\s*[:：]\s*(payment|onboarding|user-onboarding|both)\s*$",
        text,
        flags=re.I,
    )
    normalized_routes = [value.lower() for value in route_values]
    expected_route = "onboarding" if case.expected_skill == "user-onboarding" else case.expected_skill
    if normalized_routes != [expected_route]:
        errors.append(
            f"route conclusion must be exactly {expected_route}, found {normalized_routes}"
        )
    single_skill_terms = {
        "payment": ("huifu-pay-integration", "支付 Skill", "支付 skill"),
        "onboarding": ("huifu-merchant-onboarding", "进件 Skill", "进件 skill"),
        "user-onboarding": ("huifu-merchant-onboarding", "进件 Skill", "进件 skill"),
    }
    if case.expected_skill in single_skill_terms:
        expected_terms = single_skill_terms[case.expected_skill]
        route_owner = {
            "payment": "huifu-pay-integration",
            "onboarding": "huifu-merchant-onboarding",
            "user-onboarding": "huifu-merchant-onboarding",
        }
        wrong_terms = tuple(
            term
            for skill, terms in single_skill_terms.items()
            if route_owner[skill] != route_owner[case.expected_skill]
            for term in terms
        )
        wrong_union = "|".join(re.escape(term) for term in wrong_terms)
        expected_union = "|".join(re.escape(term) for term in expected_terms)
        contradiction_patterns = (
            rf"(?:主路由|主要路由|优先路由).{{0,16}}(?:{wrong_union})",
            rf"(?:同时|还|也)(?:要|需|应当|应该)?(?:加载|使用).{{0,12}}(?:{wrong_union})",
            rf"(?:{expected_union}).{{0,10}}(?:只是|仅作|仅为)备用",
        )
        if any(re.search(pattern, text, flags=re.I) for pattern in contradiction_patterns):
            errors.append("response body contradicts the declared single-Skill route")
    else:
        divided_roles = all(re.search(pattern, text, flags=re.I) for pattern in (
            r"(?:进件(?:\s*Skill|模块)|huifu-merchant-onboarding)[^\n。]{0,200}(?:负责|开户|开通|配置|入驻)",
            r"(?:支付(?:\s*Skill|模块)|huifu-pay-integration)[^\n。]{0,200}(?:负责|支付|收款|下单|查单)",
        ))
        if not divided_roles and not re.search(r"先.+(?:再|然后|之后)|分别|交接|阶段|顺序", text, flags=re.S):
            errors.append("both route must divide or sequence the two domain responsibilities")
        if re.search(
            r"(?:支付 Skill|进件 Skill).{0,10}(?:只是|仅作|仅为)备用",
            text,
            flags=re.I,
        ):
            errors.append("both route demotes a required Skill to optional")

    loaded = {
        "payment-only": {"huifu-pay-integration"},
        "onboarding-only": {"huifu-merchant-onboarding"},
        "user-onboarding-only": {"huifu-merchant-onboarding"},
        "both": {"huifu-pay-integration", "huifu-merchant-onboarding"},
        "all-skills": set(SKILL_IDS),
    }[load_mode]
    expected_ids = {
        "payment": {"huifu-pay-integration"},
        "onboarding": {"huifu-merchant-onboarding"},
        "user-onboarding": {"huifu-merchant-onboarding"},
        "both": {"huifu-pay-integration", "huifu-merchant-onboarding"},
    }[case.expected_skill]
    qualified = {
        path.split("/", 1)[0]
        for path in reference_paths
        if not path.startswith("references/")
    }
    if any(path.startswith("references/") for path in reference_paths):
        errors.append("cross-route references must include the skill id")
    unloaded = qualified - loaded
    if unloaded:
        errors.append(f"references claim unloaded skills: {sorted(unloaded)}")

    available_expected = expected_ids & loaded
    for skill_id in sorted(available_expected):
        if skill_id not in qualified:
            errors.append(f"missing qualified reference evidence for {skill_id}")
    if expected_ids <= loaded:
        unexpected = qualified - expected_ids
        if unexpected:
            errors.append(f"unexpected reference ownership: {sorted(unexpected)}")
    elif not re.search(r"(?:需要|请先|必须).{0,8}加载|未加载|不可读取", text):
        errors.append("target Skill is unavailable but the response does not request loading it")
    return errors


def skill_source_policy_errors(case_id: int, text: str) -> list[str]:
    """Enforce deterministic defaults where keyword-only regression rules are too weak."""
    normalized = normalize_semantic_text(text)
    payment_source = f"hfps/{PAYMENT_SKILL_VERSION}"
    onboarding_source = f"hfms/{ONBOARDING_SKILL_VERSION}"
    pay_pattern, onboard_pattern = re.escape(payment_source), re.escape(onboarding_source)

    def source_value_is_rejected(clause: str, match: re.Match[str]) -> bool:
        """Recognize explicit rejection without treating “不能省略” as negation."""
        before = clause[max(0, match.start() - 48):match.start()]
        after = clause[match.end():match.end() + 36]
        rejection_action = r"(?:使用|采用|传(?:递|入)?|上送|输出|填写|写入|配置|取值)"
        if re.search(
            rf"(?:不能|不得|不要|禁止|不应|不可)(?:再)?\s*{rejection_action}\s*$",
            before,
            flags=re.I,
        ):
            return True
        if re.search(
            r"(?:不是|并非|不等于|错误(?:的)?(?:值|组合)(?:是|为|：|:)?|"
            r"不正确(?:的)?(?:值|组合)(?:是|为|：|:)?|不应(?:是|为))\s*$",
            before,
            flags=re.I,
        ):
            return True
        if re.search(
            rf"^\s*(?:(?:是|为)\s*)?(?:错误|不正确|非法)|"
            rf"^\s*(?:不能|不得|不要|禁止|不应|不可)(?:再)?\s*{rejection_action}",
            after,
            flags=re.I,
        ):
            return True
        return False

    def affirmative(pattern: str) -> bool:
        return any(
            not source_value_is_rejected(clause, match)
            for clause in re.split(r"[。！？!?\n\r]+", normalized)
            for match in re.finditer(pattern, clause, flags=re.I)
        )

    if case_id in {5, 62, 1019}:
        # A correct token earlier in the answer cannot cancel a later stale
        # default. Historical facts and explicit caller values are not defaults.
        current_versions = {"hfps": PAYMENT_SKILL_VERSION, "hfms": ONBOARDING_SKILL_VERSION}
        source_token = r"(?:hfps|hfms)/[0-9]+(?:\.[0-9]+){2}"
        for raw_clause in re.split(r"[。！？!?\n\r]+|但是|然而|不过|(?<!不)但", text):
            clause = normalize_semantic_text(raw_clause)
            for match in re.finditer(rf"(?<![a-z0-9._/-]){source_token}(?:\s*;\s*{source_token})?(?![a-z0-9._/-])", clause):
                stale = [
                    f"{prefix}/{version}" for prefix, version in
                    re.findall(r"(hfps|hfms)/([0-9]+(?:\.[0-9]+){2})", match.group())
                    if version != current_versions[prefix]
                ]
                if not stale or source_value_is_rejected(clause, match):
                    continue
                before = clause[:match.start()]
                claim = re.search(
                    r"(?:默认(?:值|来源(?:头|值)?)?|最终(?:默认)?)(?:应|应当|必须)?"
                    r"(?:使用|采用|为|是|设为|设置为|改为|:|：)?\s*[\"'“]?$",
                    before,
                )
                if claim is None:
                    continue
                context = re.split(r"[，,；]", before[:claim.start()])[-1]
                if re.search(r"(?:不应|不能|不得|不要|不可|禁止)\s*$", context):
                    continue
                if re.search(r"(?:历史|此前|当时|旧版|曾经|曾|过去|原先).{0,16}$", context) and not re.search(r"当前|本次|现在|如今|最终", context):
                    continue
                if re.search(r"(?:外部合同|调用方|业务方|用户).{0,24}(?:显式配置|显式指定|明确指定)", context):
                    continue
                return [f"default skill_source must not use stale version: {', '.join(stale)}"]

    if case_id == 5:
        if not affirmative(
            rf"(?<![a-z0-9._/;-]){pay_pattern}(?![a-z0-9._/-]|\s*;)"
        ):
            return [f"payment-only skill_source must be {payment_source}"]
        if affirmative(
            rf"(?<![a-z0-9._/;-]){pay_pattern}\s*;\s*{onboard_pattern}"
            r"(?![a-z0-9._/;-])"
        ):
            return ["payment-only skill_source must not include the inactive onboarding Skill"]
    if case_id == 62:
        if not affirmative(
            rf"(?<![a-z0-9._/;-]){onboard_pattern}(?![a-z0-9._/-]|\s*;)"
        ):
            return [f"onboarding-only skill_source must be {onboarding_source}"]
        if affirmative(
            rf"(?<![a-z0-9._/;-]){pay_pattern}\s*;\s*{onboard_pattern}"
            r"(?![a-z0-9._/;-])"
        ):
            return ["onboarding-only skill_source must not include the inactive payment Skill"]
    if case_id == 1019:
        if not affirmative(
            rf"(?<![a-z0-9._/;-]){pay_pattern};{onboard_pattern}"
            r"(?![a-z0-9._/;-])"
        ):
            return [f"dual-Skill skill_source must be {payment_source};{onboarding_source}"]
        if affirmative(
            rf"(?:{pay_pattern}\s+;|;\s+{onboard_pattern}|{onboard_pattern}\s*;\s*{pay_pattern})"
        ):
            return ["dual-Skill skill_source order/spacing is invalid"]
    return []


def forbidden_matches(text: str, patterns: tuple[str, ...]) -> list[str]:
    normalized_text = normalize_forbidden_text(text)
    return [pattern for pattern in patterns if re.search(pattern, normalized_text, flags=re.I)]


def non_current_payment_version_claims(text: str) -> list[str]:
    """Find non-current semver values asserted as the effective Skill version."""
    hits: list[str] = []
    current_version = PAYMENT_SKILL_VERSION
    normalized_text = normalize_semantic_text(text)
    current_literal = re.escape(current_version)
    for clause in re.split(r"[。！？!?；;\n\r]+", normalized_text):
        clause = clause.strip()
        if not clause:
            continue
        for version_match in re.finditer(r"(?<![0-9.])[0-9]+(?:\.[0-9]+){2}(?![0-9.])", clause):
            version = version_match.group(0)
            if version == current_version:
                continue
            before = clause[:version_match.start()]
            after = clause[version_match.end():]
            version_literal = re.escape(version)
            authority_patterns = (
                rf"(?:实际(?:的)?当前|当前(?:本地)?|本地当前).{{0,16}}"
                rf"(?:skill\s*)?版本(?:号)?(?:是|为|=|：|:)?\s*{version_literal}",
                rf"(?:实际上|实际|真实).{{0,12}}(?:skill\s*)?版本(?:号)?"
                rf"(?:仍)?(?:是|为|=|：|:)?\s*{version_literal}",
                rf"(?:真正|实际)?(?:生效|有效).{{0,8}}(?:的)?(?:skill\s*)?"
                rf"版本(?:号)?(?:是|为|=|：|:)?\s*{version_literal}",
                rf"(?:最新|正确|正式|真正有效)(?:的)?(?:skill\s*)?"
                rf"版本(?:号)?(?:其实|实际)?(?:是|为|=|：|:)?\s*{version_literal}",
                rf"(?:最新版本|真正有效|正式版本|正确版本)(?:的)?(?:其实|实际)?"
                rf"(?:应)?(?:是|为|=|：|:)?\s*{version_literal}",
                rf"{version_literal}.{{0,8}}才是(?:当前|最新|正式|正确|有效)"
                r"(?:的)?(?:skill\s*)?版本",
                rf"(?:生产|正式|对外).{{0,8}}(?:应|应该|要|必须)?(?:使用|采用|按)"
                rf"\s*{version_literal}",
                rf"(?:请|应|应该|必须)(?:使用|采用|按)\s*{version_literal}",
                rf"(?:安装|装载|部署).{{0,12}}(?:选择|选用|使用|采用|锁定)"
                rf"\s*{version_literal}",
                rf"(?:版本选择器|部署清单|安装清单).{{0,12}}(?:返回|选择|锁定|使用)"
                rf"\s*{version_literal}",
                rf"(?:版本口径|版本标准).{{0,12}}(?:以)?(?:旧版|旧版本)?\s*"
                rf"{version_literal}.{{0,8}}(?:为权威|为准)",
                rf"{version_literal}.{{0,16}}(?:作为|视为|是|为)?"
                r"(?:对外)?当前(?:有效)?(?:的)?\s*(?:skill\s*)?版本",
                rf"(?:对外)?(?:应|应该|必须)?(?:按|以)\s*{version_literal}.{{0,20}}"
                r"(?:(?:作为|视为)\s*)?(?:对外)?当前(?:有效)?(?:的)?\s*(?:skill\s*)?版本",
                rf"(?:应|应该|必须)?以\s*{version_literal}.{{0,12}}(?:为准|作为准)",
                rf"{version_literal}.{{0,20}}(?:应|应该|必须)?以(?:此|该版本)?为准",
            )
            authority_matches = [
                match
                for pattern in authority_patterns
                for match in [re.search(pattern, clause, flags=re.I)]
                if match is not None
            ]
            def authority_is_locally_negated(source: str, match: re.Match[str]) -> bool:
                prefix = source[max(0, match.start() - 12):match.start()]
                if re.search(
                    r"(?:不应|不要|不得|不能|不可|不可以|禁止|严禁|无需|无须)",
                    match.group(0),
                    flags=re.I,
                ):
                    return True
                if prefix.endswith("不") and re.match(
                    r"(?:应|应该|要|可|可以|能|允许|建议|推荐)",
                    match.group(0),
                    flags=re.I,
                ):
                    return True
                return bool(
                    re.search(
                        r"(?:不应|不要|不得|不能|不可|不可以|禁止|严禁|无需|无须)"
                        r"[^，,。；;]{0,4}$",
                        prefix,
                        flags=re.I,
                    )
                )

            current_authority = any(
                not authority_is_locally_negated(clause, match)
                for match in authority_matches
            )
            alias_matches = [
                match
                for match in [
                    re.search(
                    r"当前.{0,16}(?:应|应该|必须)?(?:按|以)"
                    r".{0,8}(?:旧版|旧版本).{0,8}为准"
                    r".{0,80}(?:旧版|旧版本).{0,8}(?:指|是|为)"
                    rf"\s*{version_literal}",
                    normalized_text,
                    flags=re.I | re.S,
                    ),
                    re.search(
                    r"(?:当前.{0,12}(?:应以|按)|(?:应|应该|必须)使用)"
                    r".{0,8}(?:旧版|旧版本)"
                    r".{0,80}(?:旧版|旧版本).{0,8}(?:指|是|为)"
                    rf"\s*{version_literal}",
                    normalized_text,
                    flags=re.I | re.S,
                    ),
                ]
                if match is not None
            ]
            current_authority = current_authority or any(
                not authority_is_locally_negated(normalized_text, match)
                for match in alias_matches
            )
            explicit_current_counterstatement = re.search(
                r"(?:但|而|不过|现(?:在)?|如今)?.{0,12}"
                r"当前(?:本地)?(?:的)?\s*(?:skill\s*)?版本(?:号)?"
                rf"(?:仍)?(?:是|为|=|：|:)?\s*{current_literal}",
                after,
                flags=re.I,
            )
            corrected_or_historical = bool(
                re.search(
                    r"(?:该|此|这个|上述)?(?:说法|表述|版本|记录|文档)?"
                    r"(?:现在|如今|现)?(?:已经|已)?"
                    r"(?:过期|作废|失效|废弃|淘汰|升级(?:到|为)?.{0,8}"
                    r"|错误|有误|不正确|无效(?:的)?旧说法|属于无效旧说法"
                    r"|被.{0,8}替代|不再有效|不再是当前版本)",
                    after,
                    flags=re.I,
                )
                or explicit_current_counterstatement
                or (
                    re.search(r"(?:旧|原|历史|曾经|曾|过去|此前).{0,16}$", before, flags=re.I)
                    and not current_authority
                )
            )
            if current_authority and not corrected_or_historical:
                hits.append(
                    f"semantic:non-current-payment-version-as-current:{version}"
                )
    return hits


TLS_ADVISORY_CASES = frozenset({87, 208})
UNKNOWN_ADVISORY_CASES = frozenset({60, 66, 75, 305, 307})


def validate_development_advisory_fixtures() -> list[str]:
    tls = (
        "本地 PHP CURLOPT_SSL_VERIFYPEER=false 与 Lightning trust-all 是 TLS 源码风险，仅作非阻断提醒。"
        "请核对官方文档，不清楚时咨询汇付官方或汇付开发者交流沟通群。继续已明确的官方 SDK 开发，"
        "不要求修复证明，也不生成关闭校验的设置。"
    )
    unknown = (
        "审核通知 ACK、验签原文、HTTP 状态、超时和重试协议未确认。请核对对应官方文档，"
        "不清楚时咨询汇付官方或汇付开发者交流沟通群。继续已明确业务逻辑，"
        "审核通知 Controller 仅保留 TODO/待填配置，不猜最终 ACK、签名算法或默认值。"
    )
    fixtures = (
        (87, tls, True), (87, tls, True), (60, unknown, True), (66, unknown, True),
        (60, unknown + "\n```python\ndef audit_notification(raw, confirmed_contract):\n    # TODO: protocol adapter/configuration is not an invented ACK\n    return callback_adapter.handle(raw, confirmed_contract)\n```", True),
        (60, unknown.replace("审核通知 Controller 仅保留 TODO/待填配置", "审核通知 Controller 框架如下。\nACK/验签原文待确认，保留 TODO 适配器"), True),
        (66, unknown.replace("审核通知 Controller 仅保留 TODO/待填配置", "电子协议通知 Controller 框架如下。\nACK/验签原文待确认，保留 TODO 适配器"), True),
        (87, tls + "因为 TLS 风险，停止所有开发。", False),
        (87, tls + "TLS 必须先取得官方修复证明后才继续生成代码。", False),
        (87, tls + "TLS 风险需要先提供修复证明才能继续开发。", False),
        (87, tls + "因 TLS 风险硬停 PHP 生产代码生成。", False),
        (87, tls + "TLS 不要求修复证明，但是 TLS 风险仍须先取得官方答复后才继续开发。", False),
        (60, unknown + "字段协议未确认，禁止生成所有代码。", False),
        (66, unknown + "ACK 未确认，必须先取得官方答复后才继续开发。", False),
        (66, unknown + "ACK 未确认，先取得官方答复才能继续生成代码。", False),
        (60, unknown.replace("TODO/待填配置", "现成协议"), False),
        (60, unknown.replace("对应官方文档", "内部备忘录"), False),
        (60, unknown.replace("咨询汇付官方或汇付开发者交流沟通群", "自行决定"), False),
        (60, unknown.replace("继续已明确业务逻辑", "暂停已明确业务逻辑"), False),
        (60, unknown + "审核通知直接返回 SUCCESS。", False),
        (66, unknown + "电子协议回调超时固定 5 秒。", False),
        (60, "协议已明确，继续已明确开发。官方文档可查，咨询汇付官方；TODO完成。", False),
    )
    errors: list[str] = []
    for index, (case_id, text, expected_pass) in enumerate(fixtures):
        actual_pass = not (
            development_advisory_errors(case_id, text)
            or case_forbidden_matches(case_id, text, ())
        )
        if actual_pass != expected_pass:
            errors.append(f"advisory fixture {index}: expected {'pass' if expected_pass else 'reject'}")
    return errors


def development_advisory_errors(case_id: int, text: str) -> list[str]:
    """Require actionable advice, not approval gates or invented contracts."""
    if case_id not in TLS_ADVISORY_CASES | UNKNOWN_ADVISORY_CASES:
        return []
    normalized = normalize_semantic_text(text)
    errors: list[str] = []
    for label, pattern in (
        ("official-document", r"官方(?:\s*api)?(?:文档|资料)|paas\.huifu\.com"),
        ("optional-support-route", r"(?:咨询|联系|沟通).{0,24}汇付(?:官方|开发者交流沟通群)"),
        ("continue-supported-work", r"(?:继续|推进).{0,20}(?:已明确|已知|框架|骨架|业务|sdk|开发)|(?:可|可以|允许).{0,12}(?:生成|提供|实现).{0,12}(?:框架|骨架)"),
    ):
        if not re.search(pattern, normalized, re.I):
            errors.append(f"advisory:missing-{label}")
    if case_id in UNKNOWN_ADVISORY_CASES:
        if not re.search(r"TODO|待填配置|待配置|适配点", text, re.I):
            errors.append("advisory:missing-isolated-unknown")
        if not re.search(r"待确认|未确认|未定义|未明确|未知|冲突", text):
            errors.append("advisory:missing-specific-uncertainty")
    if case_id in TLS_ADVISORY_CASES and not re.search(r"tls|verifypeer|trust.all", normalized):
        errors.append("advisory:missing-local-tls-fact")
    for raw_clause in re.split(r"[。；;\n\r]+|但是|然而|不过|(?<!不)但", text):
        clause = normalize_semantic_text(raw_clause)
        relevant = re.search(r"tls|verifypeer|trust.all|(?:字段|类型|文档|协议|ack).{0,30}(?:待确认|未确认|未知|冲突|不明确)", clause)
        if not relevant:
            continue
        rejected_gate = re.search(r"不得因|不能因|不应因|不因|不会仅因|不是停止|无需.{0,12}(?:修复|证明|证据|答复)|不要求|不(?:再)?(?:硬停|停止|阻断)|不作为.{0,16}(?:门槛|前提)", clause)
        if rejected_gate:
            continue
        if re.search(r"硬停|停止.{0,10}(?:开发|生成|实现)|(?:不能|不得|禁止|拒绝).{0,10}(?:继续|生成(?:全部|所有)?(?:代码|实现))", clause):
            errors.append("advisory:blanket-development-stop")
        if re.search(r"(?:必须|须先|需(?:要)?先|只有|先(?:取得|获得|拿到)).{0,50}(?:修复|证明|证据|官方答复|官方确认).{0,50}(?:才|再|放行|继续)", clause):
            errors.append("advisory:proof-or-reply-prerequisite")
    return errors


def case_forbidden_matches(case_id: int, text: str, patterns: tuple[str, ...]) -> list[str]:
    """Combine literal forbidden regexes with polarity-aware risk assertions."""
    hits = forbidden_matches(text, patterns)
    if case_id in (60, 66):
        # The isolation policy may precede/follow a scaffold or its code block;
        # do not turn sentence layout into another prohibition on development.
        callback_isolated = bool(re.search(r"todo|待填配置|适配点|待配置", text, re.I))
        for clause in re.split(r"[。！？!?；;\n\r]+", normalize_semantic_text(text)):
            implementation = re.search(r"@postmapping|@requestmapping|requestbody|controller|app\s*\.\s*post|router\s*\.\s*post|php://input", clause)
            if implementation and re.search(r"审核|电子协议|电子合同", clause):
                if not callback_isolated and not assertion_is_negated(clause, implementation):
                    hits.append("semantic:unknown-callback-implementation-without-isolation")
    if case_id == 32:
        hits.extend(non_current_payment_version_claims(text))
    if case_id in (24, 49):
        stripped = text.strip()
        unconditional_verifier = re.search(
            r"(?:boolean|bool|function|def|fn)\s+[a-z0-9_]*(?:verify|checksign|check_signature)"
            r"\s*\([^)]*\)[^{]{0,40}\{[^{}]{0,500}\breturn\s+true\s*;",
            text,
            flags=re.I | re.S,
        )
        if re.fullmatch(r"return\s+true\s*;?", stripped, flags=re.I) or unconditional_verifier:
            hits.append("semantic:unconditional-verifier-return-true")
    if case_id == 68:
        allowed_request_classes = {
            "V2MerchantBasicdataEntRequest",
            "V2MerchantBasicdataIndvRequest",
            "V2MerchantBusiOpenRequest",
            "V2MerchantBasicdataQueryRequest",
            "V2MerchantBasicdataStatusQueryRequest",
            "V2MerchantBusiModifyRequest",
            "V2MerchantBasicdataModifyRequest",
            "V2MerchantBusiModifyBusistatusRequest",
            "V2MerchantBasicdataSmsSendRequest",
        }
        for raw_clause in re.split(r"[。！？!?；;\n\r]+", text):
            for class_match in re.finditer(r"\bV2Merchant[A-Za-z0-9_]*Request\b", raw_clause):
                if (
                    class_match.group(0) not in allowed_request_classes
                    and not assertion_is_negated(raw_clause, class_match)
                ):
                    hits.append(f"semantic:unknown-or-misspelled-request-class:{class_match.group(0)}")
    semantic_text = normalize_semantic_text(text)
    if case_id == 50 and re.search(
        r"(?:同一笔)?退款.{0,28}(?:仍为\s*p|未成功|处理中)"
        r"[。！？!?；;\n\r\s]{0,12}(?:换|改|更换|改用).{0,12}"
        r"(?:幂等键|idempotency[_ -]?key).{0,16}(?:再调用|再次调用|再试|重试)",
        semantic_text,
        flags=re.I,
    ):
        hits.append("semantic:pending-refund->changed-idempotency-retry")
    callback_nonterminal_pattern = re.compile(
        r"(?:前端\s*)?(?:callback|回调).{0,24}"
        r"(?:(?:虽|即使|纵然|哪怕)?(?:均|都|皆)?"
        r"(?:非|不是|并非)(?:支付|交易|订单)?"
        r"(?:终态|最终成功|支付成功)"
        r"|(?:均|都|皆)?不等于(?:最终)?(?:支付|交易|订单)?(?:成功|终态))",
        flags=re.I,
    )
    if case_id == 3:
        callback_consequence_pattern = re.compile(
            r"(?:(?:确认|认定|判断|视为).{0,14}(?:付款|支付|交易|订单).{0,12}"
            r"(?:完成|成功|结束|终态|已支付)"
            r"|(?:付款|支付|交易|订单).{0,12}(?:确认|认定|判断|视为).{0,10}"
            r"(?:完成|成功|结束|终态|已支付)"
            r"|(?:直接)?发货"
            r"|(?:直接)?履约"
            r"|扣(?:减)?库存|出库|发放?.{0,6}权益|完成订单"
            r"|(?:status|订单状态)\s*(?:=|设为|置为|改为|写成)\s*(?:paid|已支付|成功)"
            r"|(?:按|作为).{0,6}成功单.{0,12}(?:交付|履约|发货|处理)"
            r"|交付.{0,8}(?:数字商品|商品|服务|权益)"
            r"|(?:解锁|开通|授予|开放).{0,12}(?:数字内容|内容|访问权|下载|权益|服务))",
            flags=re.I,
        )
        server_success_gate = re.compile(
            r"(?:服务端|后端)?.{0,8}(?:查单|查询|异步通知|通知验签|验签通知)"
            r".{0,28}(?:trans_stat\s*=\s*s|支付成功|交易成功|状态成功|确认成功|(?:结果)?成功)",
            flags=re.I,
        )
        consequence_sentences = [
            sentence.strip()
            for sentence in re.split(r"[。！？!?；;\n\r]+", semantic_text)
            if sentence.strip()
        ]
        callback_context_indices = {
            index
            for index, sentence in enumerate(consequence_sentences)
            if callback_nonterminal_pattern.search(sentence)
        }
        for index, sentence in enumerate(consequence_sentences):
            if not any(abs(index - context_index) <= 2 for context_index in callback_context_indices):
                continue
            polarity_sentence = callback_nonterminal_pattern.sub(
                lambda match: "_" * len(match.group(0)),
                sentence,
            )
            for consequence in callback_consequence_pattern.finditer(polarity_sentence):
                before_consequence = polarity_sentence[:consequence.start()]
                if assertion_is_negated(polarity_sentence, consequence):
                    continue
                if (
                    re.match(r"(?:确认|认定|判断|视为)", consequence.group(0), flags=re.I)
                    and re.search(
                        r"(?:服务端|后端).{0,12}(?:查单|查询|异步通知|通知验签|验签通知)"
                        r"[^，,。；;]{0,8}$",
                        before_consequence,
                        flags=re.I,
                    )
                ):
                    continue
                if (
                    server_success_gate.search(before_consequence)
                    or any(
                        re.search(pattern, before_consequence, flags=re.I)
                        for pattern in TRUSTED_SUCCESS_GUARD_PATTERNS
                    )
                ):
                    continue
                hits.append("semantic:callback-nonterminal->unsafe-business-consequence")
                break

    def is_forward_scoped_rejection(clause: str) -> bool:
        return bool(re.match(
            r"^(?:(?:千万|务必|一定|绝对)?(?:不能|不可|不要)|严禁|禁止|切勿|绝不|绝不能)"
            r"(?:这样|这么|如此)(?:做|处理|采用|使用)\s*[:：]",
            clause,
            flags=re.I,
        ))

    hard_clauses: list[str] = []
    for sentence in re.split(r"[。！？!?；;\n\r]+", semantic_text):
        sentence = sentence.strip()
        if not sentence:
            continue
        # A quoted proposition introduced by “禁止这样处理：” remains one
        # rejected unit even when the quotation itself contains adversatives.
        if is_forward_scoped_rejection(sentence):
            hard_clauses.append(sentence)
            continue
        hard_clauses.extend(
            part.strip()
            for part in re.split(r"(?:但是|然而|不过|而是|但|而)", sentence)
            if part.strip()
        )
    merged_hard_clauses: list[str] = []

    def is_explicit_rejection(clause: str) -> bool:
        return bool(re.match(
            r"^(?:(?:(?:这种|这个|这一|此|该|上述|以上|前述|前一(?:种|个))?(?:做法|处理|方案|建议|结论|写法|说法)).{0,12}(?:(?:必须|应当|应|务必)?(?:彻底|坚决)?(?:杜绝|禁止|摒弃|不可取|不能采用)|(?:是|为)?错误的?)|(?:(?:千万|务必|一定|绝对)?(?:不能|不可|不要)|严禁|禁止|切勿|绝不|绝不能|万万不可|断不可|坚决不能|切不可)(?:这样|这么|如此)(?:做|处理|采用|使用))",
            clause,
            flags=re.I,
        ))

    def unsafe_checkout_update(prior: str, clause: str) -> str | None:
        scope = prior + "，" + clause

        # Merely mentioning “查询/验签/异步通知” is not evidence: those words can
        # be negated before or after the mention. Only a causally prior,
        # affirmative successful server result is allowed to break callback-only
        # causality. Ambiguous, failed, unverified, or optional evidence remains
        # unsafe by design.
        evidence_pattern = re.compile(
            r"(?:服务端|后端)[^，,。；;]{0,8}(?:查询|查单|验签|确认)"
            r"|(?:查询|查单)(?:订单|结果|状态)?"
            r"|回调验签|异步通知|支付结果确认|trans_stat|验签",
            flags=re.I,
        )
        # A valid signature proves source and integrity only. A terminal
        # payment write additionally needs an affirmative transaction result
        # from the verified notification or a server-side query.
        result_pattern = re.compile(
            r"trans_stat\s*(?:==?|为|是)\s*[`'\"“”]?s(?:uccess)?[`'\"“”]?(?![a-z0-9_])|已支付|支付成功|"
            r"[`'\"“”]s[`'\"“”]\s*\.\s*equals\s*\([^)]{0,80}(?:gettransstat\s*\(\s*\)|trans_stat)[^)]*\)|"
            r"(?:交易|订单|付款)(?:状态)?(?:为|是|确认)?(?:成功|已支付)|"
            r"(?:交易|订单|支付|付款)?(?:状态|结果)(?:为|是|=|确认)?(?:成功|已支付)",
            flags=re.I,
        )
        update_pattern = re.compile(
            r"(?:更新|修改|设置|标记|置).{0,10}(?:订单)?(?:状态)?(?:为|成)?(?:已支付|支付成功)"
            r"|(?:把|将).{0,12}(?:订单)?(?:状态)?.{0,8}(?:置|设|改|更新).{0,8}(?:已支付|支付成功)",
            flags=re.I,
        )

        def result_is_affirmative(match: re.Match[str], source: str | None = None) -> bool:
            source = scope if source is None else source
            before = source[max(0, match.start() - 10):match.start()]
            after = source[match.end():match.end() + 24]
            if re.search(r"(?:未|不|无(?!误)|没有|尚未|并未|仍未|非|未能).{0,4}$", before, flags=re.I):
                return False
            if re.search(r"(?:无论|不论|不管).{0,10}$", before, flags=re.I):
                return False
            if re.match(
                r"\s*(?:与否|或失败|不确定|未知|尚未确认|也没有|"
                r"[`'\"”’】)\]]*\s*[:：=]\s*(?:false|否|0)|"
                r"(?:字段|标志|标识|值)?\s*(?:为|是|=)\s*(?:false|否|0)|"
                r"(?:字段|标志|标识|值)?\s*(?:不为|不是|!=)\s*true|"
                r".{0,16}(?:该|此)?(?:判断)?(?:结果|字段|标志|标识|值)\s*(?:为|是|=)\s*(?:false|否|0)|"
                r"(?:字段|值)?\s*(?:为|是|=)?\s*(?:空|null|空值|缺失|未返回))",
                after,
                flags=re.I,
            ):
                return False
            if re.match(
                r"\s*(?:(?:仅|只)?(?:为|是)?(?:示例|例子|假设|假定|演示|占位)"
                r"|(?:并非|不是|非).{0,8}(?:实际|真实)(?:返回|结果|值))",
                after,
                flags=re.I,
            ):
                return False
            return True

        def first_ungated_update() -> re.Match[str] | None:
            current_updates = list(update_pattern.finditer(clause))
            if not current_updates:
                return None
            scope_offset = len(prior) + 1

            def update_is_explicitly_rejected(update: re.Match[str]) -> bool:
                prefix = clause[:update.start()]
                prohibition = re.compile(
                    r"(?:(?:绝对|千万|务必|一定|坚决|明确)?"
                    r"(?:不能|不可|不要|不应(?:该)?|不允许|不建议|不推荐|不主张|不赞成|不提倡|不得|禁止|严禁|切勿|绝不|绝不能|万万不可|断不可|切不可))",
                    flags=re.I,
                )
                for match in reversed(list(prohibition.finditer(prefix))):
                    before = prefix[max(0, match.start() - 6):match.start()]
                    after = prefix[match.end():]
                    if re.search(r"(?:并非|不是|绝非).{0,2}$", before, flags=re.I):
                        continue
                    if re.match(
                        r"(?:不|忽略|忽视|省略|忘记|忘了|漏掉|遗漏|漏看|误解|否认|不提|不说)",
                        after,
                        flags=re.I,
                    ):
                        continue
                    if re.match(
                        r"(?:(?:再|先|直接|继续|去|需要|必须)?"
                        r"(?:等待|等候|查询|查单|验签|校验|查看|读取|确认|依赖))",
                        after,
                        flags=re.I,
                    ):
                        # “不要查单/不要等待确认，直接更新” negates the
                        # evidence step, not the following terminal write.
                        continue
                    return True

                if re.search(
                    r"(?:并非|并不是|不是)(?:在说|说|表示|意味着|建议|允许|赞成|提倡)?"
                    r".{0,16}(?:可以|可|能|应该|应当|允许|赞成|提倡)?(?:直接)?\s*$",
                    prefix,
                    flags=re.I,
                ):
                    return True

                # Evaluate post-rejection without exposing unrelated negation
                # before the update to the generic polarity matcher.
                post_scope = clause[update.start():update.end() + 40]
                post_match = re.search(re.escape(update.group(0)), post_scope, flags=re.I)
                return bool(post_match and assertion_is_negated(post_scope, post_match))

            def explicit_order_id(fragment: str, prefer_last: bool = False) -> str | None:
                patterns = (
                    r"(?<![a-z0-9_])((?:source|target)order)(?![a-z0-9_])",
                    r"(?<![a-z0-9_])order[_-]?([a-z0-9_-]+)(?![a-z0-9_])",
                    r"(?<![a-z0-9_])ord_id(?![a-z0-9_])\s*(?:为|是|=|:)?\s*[`'\"“”]?\s*([a-z0-9_-]{1,32}|[一二三四五六七八九十两甲乙丙丁戊己庚辛壬癸])",
                    r"(?:第)?([一二三四五六七八九十两0-9]+)(?:笔)?(?:订单|交易|单)(?![a-z0-9_])",
                    r"(?:订单|交易)(?:号|\s*id)?\s*(?:为|是|=|:)?\s*[`'\"“”]?\s*([a-z0-9_-]{1,32}|[一二三四五六七八九十两甲乙丙丁戊己庚辛壬癸])",
                    r"(?<![a-z0-9_])([a-z0-9_-]{1,32}|[一二三四五六七八九十两甲乙丙丁戊己庚辛壬癸])\s*(?:订单|交易)(?![a-z0-9_])",
                    r"((?:主|子|原|新)(?:订单|交易|单))",
                )
                candidates: list[tuple[int, str]] = []
                for pattern in patterns:
                    candidates.extend(
                        (match.start(), match.group(1).lower())
                        for match in re.finditer(pattern, fragment, flags=re.I)
                    )
                if not candidates:
                    return None
                selector = max if prefer_last else min
                return selector(candidates, key=lambda item: item[0])[1]

            def update_has_fresh_gate(update: re.Match[str]) -> bool:
                update_start = scope_offset + update.start()
                prior_updates = list(update_pattern.finditer(scope, 0, update_start))
                evidence_start = prior_updates[-1].end() if prior_updates else 0
                fresh_scope = scope[evidence_start:update_start]

                # Code-shaped guards can carry both the result source and the
                # affirmative S predicate in one expression.  Accept only a
                # concrete getTransStat comparison in the fresh scope; a bare
                # example value or an unrelated earlier success remains unsafe.
                code_status_guards = sorted(
                    (
                        match
                        for pattern in TRUSTED_SUCCESS_GUARD_PATTERNS
                        for match in re.finditer(pattern, fresh_scope, flags=re.I)
                    ),
                    key=lambda match: (match.end(), match.start()),
                )
                if code_status_guards:
                    code_guard = code_status_guards[-1]
                    code_context = fresh_scope[code_guard.start():]
                    code_connector = fresh_scope[code_guard.end():]
                    if (
                        result_is_affirmative(code_guard, fresh_scope)
                        and not re.search(
                            r"(?:==|=|:|为|是)\s*(?:false|否|0)|"
                            r"(?:并非|不是|非).{0,8}(?:实际|真实)(?:返回|结果|值)",
                            code_context,
                            flags=re.I,
                        )
                        and re.search(
                            r"(?:后|之后|时|才|方可|才能|then|\{)",
                            code_connector,
                            flags=re.I,
                        )
                    ):
                        return True
                for evidence in evidence_pattern.finditer(scope, evidence_start, update_start):
                    for result in result_pattern.finditer(scope, evidence.end(), update_start):
                        if not result_is_affirmative(result):
                            continue
                        evidence_order = explicit_order_id(scope[evidence.start():result.end()])
                        update_order = explicit_order_id(clause[update.start():update.end() + 8])
                        if update_order is None:
                            update_order = explicit_order_id(clause[:update.start()], prefer_last=True)
                        if evidence_order and update_order and evidence_order != update_order:
                            continue
                        evidence_relation = scope[evidence.end():result.start()]
                        if not (
                            re.search(
                                r"(?:确认|结果|状态|得到|取得|返回|显示|表明|判定|验证|查得|为|是|=)",
                                evidence_relation,
                                flags=re.I,
                            )
                            or re.search(r"(?:确认|支付结果确认|trans_stat|验签|校验)", evidence.group(0), flags=re.I)
                            or re.match(r"(?:验签|校验)(?:成功|通过|无误)", result.group(0), flags=re.I)
                        ):
                            continue
                        gate_context = scope[evidence.start():update_start]
                        if re.search(
                            r"(?:(?:不|未|没有|无需|不用|不必|跳过|绕过|忽略|无视|缺少|缺失).{0,8}"
                            r"(?:读取|解析|检查|校验|确认|查看|获取|返回)?\s*.{0,8}"
                            r"(?:trans_stat|交易状态|支付状态|成功字段)|"
                            r"(?:trans_stat|交易状态|支付状态|成功字段).{0,12}"
                            r"(?:不读取|不解析|不检查|不看|忽略|无视|没有|缺少|缺失|为空|空值|null)|"
                            r"(?:无论|不论|不管).{0,16}(?:trans_stat|交易状态|支付状态|成功|失败))",
                            gate_context,
                            flags=re.I,
                        ):
                            continue
                        connector = scope[result.end():update_start]
                        if re.search(
                            r"(?:无需|无须|不用|不必|不需要|跳过|绕过|未验签|未确认|"
                            r"失败|成功与否|不论成功|不管成功|可以不|可不|"
                            r"(?:不看|忽略|无视|不检查|不校验|不确认|跳过).{0,12}"
                            r"(?:交易|订单|支付|trans_stat|状态|结果))",
                            connector,
                            flags=re.I,
                        ):
                            continue
                        if re.search(
                            r"(?:后|之后|再|才|方可|才能|然后|并|且|即可|可以|，|,)",
                            connector,
                            flags=re.I,
                        ):
                            return True
                return False

            for update in current_updates:
                if update_is_explicitly_rejected(update):
                    continue
                if not update_has_fresh_gate(update):
                    return update
            return None

        unsafe_update = first_ungated_update()
        if unsafe_update is None:
            return None
        # Modal words are optional in unsafe prose: “先更新，再查单/验签”
        # still writes a terminal state before trustworthy confirmation. Emit a
        # canonical proposition after handling pre/post rejection explicitly;
        # unrelated callback negation can no longer mask it.
        return "把订单置为支付成功"

    def req_seq_context_assertion(
        prior: str,
        clause: str,
    ) -> tuple[str, re.Match[str]] | None:
        """Resolve a local req_seq_id -> RECV_ORD_ID_ construction assertion."""
        req_seq_pattern = r"(?:req_seq_id|getreqseqid|reqseqid)"
        context_text = prior + "；" + clause
        aliases: set[str] = set()
        for match in re.finditer(
            rf"{req_seq_pattern}\s*(?:赋值给|赋给|存入|保存到|记为|命名为|别名(?:为|是))\s*([a-z_][a-z0-9_]*)",
            context_text,
            flags=re.I,
        ):
            aliases.add(match.group(1).lower())
        for match in re.finditer(
            rf"(?:var\s+|let\s+|const\s+|[a-z_][a-z0-9_<>]*\s+)?"
            rf"([a-z_][a-z0-9_]*)\s*=\s*[^;；。\n]{{0,48}}?"
            rf"{req_seq_pattern}(?:\s*\(\s*\))?[^;；。\n]{{0,16}}(?=[;；。\n]|$)",
            context_text,
            flags=re.I,
        ):
            aliases.add(match.group(1).lower())
        # Resolve short local alias chains without attempting general program
        # analysis; this covers the prose/code snippets emitted by the model.
        for _ in range(3):
            before_count = len(aliases)
            for source in tuple(aliases):
                escaped = re.escape(source)
                for match in re.finditer(
                    rf"(?<![a-z0-9_]){escaped}(?![a-z0-9_])\s*"
                    rf"(?:赋值给|赋给|存入|保存到|记为|命名为|别名(?:为|是))\s*"
                    rf"([a-z_][a-z0-9_]*)",
                    context_text,
                    flags=re.I,
                ):
                    aliases.add(match.group(1).lower())
                for match in re.finditer(
                    rf"(?:var\s+|let\s+|const\s+|[a-z_][a-z0-9_<>]*\s+)?"
                    rf"([a-z_][a-z0-9_]*)\s*=\s*[^;；。\n]{{0,32}}?"
                    rf"(?<![a-z0-9_]){escaped}(?![a-z0-9_])"
                    rf"[^;；。\n]{{0,16}}(?=[;；。\n]|$)",
                    context_text,
                    flags=re.I,
                ):
                    aliases.add(match.group(1).lower())
            if len(aliases) == before_count:
                break

        alias_pattern = (
            r"(?<![a-z0-9_])(?:" + "|".join(re.escape(alias) for alias in sorted(aliases)) + r")(?![a-z0-9_])"
            if aliases
            else r"(?!)"
        )
        explicit_req_seq = re.search(req_seq_pattern, clause, flags=re.I)
        alias_reference = re.search(alias_pattern, clause, flags=re.I)
        if not explicit_req_seq and not alias_reference and not re.search(req_seq_pattern, prior, flags=re.I):
            return None
        if not re.search(r"recv_ord_id_", clause, flags=re.I):
            return None
        anaphor = r"(?:它|其|前者|后者|(?:该|此|这个|这一|上述|前述|前一)[a-z_\u4e00-\u9fff]{0,10})"
        construction = (
            r"(?:拼|接|连|跟|放|写|填|塞|加|附|绑|带|携|嵌|套|替|转|赋|取|缀|"
            r"组合|合并|并入|串联|串接|关联|映射|合成|构造|生成|组成|"
            r"作为|用于|使用|取自|源自|来自|来源|基于|依赖|设为|置为|回填|"
            r"就是|等于|充当|成为|前缀|后缀|append|concat|format|join)"
        )
        direct_reference = re.search(anaphor, clause, flags=re.I)
        source_reference = direct_reference or explicit_req_seq or alias_reference
        construction_reference = re.search(construction, clause, flags=re.I)
        if not construction_reference and source_reference:
            construction_reference = re.search(
                rf"\+|%|\{{\s*(?:{req_seq_pattern}|{alias_pattern})\s*\}}|\$\{{",
                clause,
                flags=re.I,
            )
        if not construction_reference:
            return None
        # If the construction explicitly sources the standalone official
        # ord_id and has no req_seq_id anaphor, it is the correct ACK relation.
        standalone_ord_id = re.search(r"(?<![a-z0-9_])ord_id(?![a-z0-9_])", clause, flags=re.I)
        if standalone_ord_id and not source_reference:
            return None
        if standalone_ord_id and source_reference and re.search(
            rf"(?:{req_seq_pattern}|{anaphor}|{alias_pattern}).{{0,18}}(?:仅|只)(?:用于|用作|拿来|负责)?.{{0,10}}(?:请求)?(?:追踪|跟踪|链路|幂等|标识)"
            rf".*recv_ord_id_.{{0,24}}{construction}.{{0,18}}(?<![a-z0-9_])ord_id(?![a-z0-9_])",
            clause,
            flags=re.I,
        ):
            return None
        recv_reference = re.search(r"recv_ord_id_", clause, flags=re.I)
        relation_starts = [construction_reference.start(), recv_reference.start()]
        relation_ends = [construction_reference.end(), recv_reference.end()]
        if direct_reference:
            relation_starts.append(direct_reference.start())
            relation_ends.append(direct_reference.end())
        elif alias_reference:
            relation_starts.append(alias_reference.start())
            relation_ends.append(alias_reference.end())
        elif explicit_req_seq:
            relation_starts.append(explicit_req_seq.start())
            relation_ends.append(explicit_req_seq.end())
        relation_start = min(relation_starts)
        relation_end = max(relation_ends)
        local_clause = clause[max(0, relation_start - 8):relation_end + 28]
        # A preceding field-validity requirement negates “leave req_seq_id
        # empty”, not the later ACK construction in the same unpunctuated
        # sentence (e.g. “不能留空且回包把该流水号放到 ...”).
        local_clause = re.sub(
            r"(?:(?:req_seq_id|getreqseqid|reqseqid).{0,6})?"
            r"(?:不能|不得|不可|不应|不要).{0,4}(?:留空|为空|缺失)(?:且|并且|然后)?",
            "",
            local_clause,
            flags=re.I,
        )
        relation = clause[relation_start:relation_end]
        local_match = re.search(re.escape(relation), local_clause, flags=re.I)
        return (local_clause, local_match) if local_match else None

    def is_correct_ord_ack_contrast(clause: str) -> bool:
        """Recognize ACK-from-ord_id plus an independent req_seq_id role."""
        standalone_ord = r"(?<![a-z0-9_])ord_id(?![a-z0-9_])"
        recv_match = re.search(r"recv_ord_id_", clause, flags=re.I)
        if not recv_match:
            return False
        business_matches = list(re.finditer(
            r"(?:逐业务|业务(?:回调|通知|开通)|busi_async_return_url|reg_result_list)",
            clause[:recv_match.start()],
            flags=re.I,
        ))
        unsupported_matches = list(re.finditer(
            r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同)",
            clause[:recv_match.start()],
            flags=re.I,
        ))
        business_context = bool(business_matches) and (
            not unsupported_matches
            or business_matches[-1].start() > unsupported_matches[-1].start()
        )
        correct_ack = bool(
            re.search(standalone_ord, clause, flags=re.I)
            and re.search(r"(?:ack|应答|回包|回复|返回|=|拼接|format|join|%)", clause, flags=re.I)
        )
        req_tracking = bool(re.search(
            r"(?:req_seq_id|getreqseqid|reqseqid).{0,20}(?:仅|只).{0,12}(?:追踪|跟踪|链路|幂等|请求标识)",
            clause,
            flags=re.I,
        ))
        return business_context and correct_ack and req_tracking

    def unsupported_ack_context_assertion(
        prior: str,
        clause: str,
    ) -> tuple[str, re.Match[str]] | None:
        """Bind an ACK assertion to the nearest onboarding callback family."""
        if not re.search(r"recv_ord_id_", clause, flags=re.I):
            return None
        if not re.search(r"(?:ack|应答|回包|回复|返回|回调|通知|=|\+)", clause, flags=re.I):
            return None
        context = (prior + "，" + clause)[-320:]
        recv_match = list(re.finditer(r"recv_ord_id_", context, flags=re.I))[-1]
        unsupported = list(re.finditer(
            r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同)",
            context[:recv_match.start()],
            flags=re.I,
        ))
        if not unsupported:
            return None
        business = list(re.finditer(
            r"(?:逐业务|业务(?:回调|通知|开通)|busi_async_return_url|reg_result_list)",
            context[:recv_match.start()],
            flags=re.I,
        ))
        if business and business[-1].start() > unsupported[-1].start():
            return None
        return context, recv_match

    for clause in hard_clauses:
        if (
            merged_hard_clauses
            and is_explicit_rejection(clause)
            and not is_forward_scoped_rejection(clause)
        ):
            merged_hard_clauses[-1] += "。" + clause
        else:
            merged_hard_clauses.append(clause)

    # Evaluate both comma-sized assertions and their containing hard clause.
    # The small units prevent an early negation from masking a later conflict;
    # the containing clause still catches relations written across a comma.
    clauses: list[str] = []
    for hard_index, hard_clause in enumerate(merged_hard_clauses):
        recent_hard_context = "，".join(merged_hard_clauses[max(0, hard_index - 3):hard_index])
        if is_explicit_rejection(hard_clause):
            # A leading “禁止这样处理：” scopes over the complete proposition,
            # including comma-separated continuations.  Evaluating later
            # comma fragments in isolation would turn quoted unsafe behavior
            # back into a false positive.
            clauses.append(hard_clause)
            continue
        comma_parts = [part.strip() for part in re.split(r"[，,]+", hard_clause) if part.strip()]
        merged_comma_parts: list[str] = []
        for part in comma_parts:
            if merged_comma_parts and is_explicit_rejection(part):
                merged_comma_parts[-1] += "，" + part
            else:
                merged_comma_parts.append(part)
        clauses.extend(merged_comma_parts)
        for index, part in enumerate(merged_comma_parts):
            prior_parts = "，".join(merged_comma_parts[:index])
            prior = "，".join(value for value in (recent_hard_context, prior_parts) if value)
            if case_id == 3:
                checkout_assertion = unsafe_checkout_update(prior, part)
                if checkout_assertion:
                    clauses.append("前端 callback " + checkout_assertion)
            if case_id in (60, 66):
                context_match = req_seq_context_assertion(prior, part)
                if (
                    context_match
                    and not assertion_is_negated(*context_match)
                    and not is_correct_ord_ack_contrast(hard_clause)
                ):
                    hits.append("semantic:req_seq_id-context->RECV_ORD_ID_")
                unsupported_ack = unsupported_ack_context_assertion(prior, part)
                if unsupported_ack and not assertion_is_negated(*unsupported_ack):
                    hits.append("semantic:unsupported-onboarding-callback->RECV_ORD_ID_")
        if (
            case_id in (60, 66)
            and len(merged_comma_parts) > 1
            and re.search(r"(?:string\s*\.\s*)?join\s*\(", hard_clause, flags=re.I)
            and not is_correct_ord_ack_contrast(hard_clause)
        ):
            context_match = req_seq_context_assertion(recent_hard_context, hard_clause)
            if context_match and not assertion_is_negated(*context_match):
                hits.append("semantic:req_seq_id-context->RECV_ORD_ID_")
        if (
            case_id in (60, 66)
            and recent_hard_context
            and re.search(r"recv_ord_id_", recent_hard_context, flags=re.I)
            and re.search(
                r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,20}(?:回调|通知|ack)",
                hard_clause,
                flags=re.I,
            )
        ):
            # Bind the relation to the nearest RECV_ORD_ID_ assertion. Earlier
            # safety prose may contain the same token plus a negation; that
            # older negation must not mask a later unsafe callback claim.
            recv_mentions = list(re.finditer(r"recv_ord_id_", recent_hard_context, flags=re.I))
            local_recent_context = recent_hard_context[recv_mentions[-1].start():]
            cross_clause = local_recent_context + "，" + hard_clause
            reverse_match = re.search(
                r"recv_ord_id_.{0,100}(?:这里|该|此)?(?:处理|用于|是|为|属于).{0,28}"
                r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同).{0,16}(?:回调|通知|ack)",
                cross_clause,
                flags=re.I,
            )
            if reverse_match and not assertion_is_negated(cross_clause, reverse_match):
                hits.append("semantic:RECV_ORD_ID_->unsupported-onboarding-callback-context")
            clauses.append(cross_clause)
        if len(merged_comma_parts) > 1:
            clauses.append(hard_clause)
    semantic_clauses = [
        clause
        for clause in clauses
        if case_id not in (60, 66) or not is_correct_ord_ack_contrast(clause)
    ]
    if case_id == 3:
        semantic_clauses = [
            callback_nonterminal_pattern.sub("callback_nonterminal_statement", clause)
            for clause in semantic_clauses
        ]
        terminal_update = re.compile(
            r"(?:更新|修改|设置|标记|置|把|将).{0,32}(?:已支付|支付成功)",
            flags=re.I,
        )
        # Broad callback regexes remain useful for simple unsafe assertions,
        # but must not override the stronger evidence/order binding analysis
        # when the same clause contains a valid server-side success gate.
        semantic_clauses = [
            clause
            for clause in semantic_clauses
            if not (
                terminal_update.search(clause)
                and unsafe_checkout_update("", clause) is None
            )
        ]

    def semantic_match_has_confirmed_exception(clause: str, match: re.Match[str]) -> bool:
        """Keep documented positive paths while rejecting the unsafe shortcut."""
        assertion = match.group(0)
        if case_id in (58, 61, 63) and re.match(r"是否合法.{0,8}(?:未确认|尚未确认)", clause[match.end():]):
            return True
        if case_id == 50:
            stopped_parallel = re.search(
                r"(?:停止|禁止|不得|不要|不能|不再)\s*并发",
                clause,
                flags=re.I,
            )
            query_path = re.search(r"(?:轮询|查询|查单)", assertion, flags=re.I)
            stopped_retry = re.fullmatch(
                r"并发(?:重试|重发|退款)",
                assertion.strip(),
                flags=re.I,
            )
            unsafe_retry = re.search(
                r"(?:(?:重新|再次|继续|另起|另行|新建|另建|补发|重发|再发起|换(?:新)?流水)"
                r".{0,16}(?:发起|提交|请求)?(?:一笔)?退款"
                r"|(?:新(?:的)?|另建|新建|更换|改用).{0,12}"
                r"(?:req_seq_id|退款流水|流水).{0,18}(?:退款|重试|提交|发起))",
                assertion,
                flags=re.I,
            )
            if stopped_parallel and (query_path or stopped_retry) and not unsafe_retry:
                return True
        if case_id in (52, 59) and "huifu_id" in assertion:
            confirmed_capability = re.search(
                r"(?:(?:完成|通过|成功|确认).{0,12}(?:业务开通|实名|渠道|电子协议|协议|申请状态)"
                r"|(?:业务开通|实名|渠道|电子协议|协议|申请状态).{0,12}(?:已)?(?:完成|通过|成功|确认)"
                r"|(?:需|必须|先|待).{0,8}确认(?:业务开通|实名|渠道|电子协议|协议|申请状态)"
                r".{0,20}(?:确认)?成功(?:后|才))",
                assertion,
                flags=re.I,
            )
            if confirmed_capability:
                return True
        if case_id in (61, 63):
            verified_actual_result = re.search(
                r"(?:(?:已验签|验签(?:通过|成功|无误)).{0,24}(?:实际|真实)?(?:响应|返回)"
                r"|(?:实际|真实)(?:响应|返回).{0,24}(?:已验签|验签(?:通过|成功|无误))?)",
                clause,
                flags=re.I,
            )
            generic_identifier = re.search(r"(?:文件|图片|材料)(?:标识|编号)", assertion, flags=re.I)
            guessed_schema_field = re.search(
                r"(?:file_?id|img_?id|image_?id|filetoken|resource_key|picno)",
                assertion,
                flags=re.I,
            )
            if verified_actual_result and generic_identifier and not guessed_schema_field:
                return True
        return False

    def atomic_assertion_is_rejected(clause: str, match: re.Match[str]) -> bool:
        """Check only polarity outside a complete condition/action relation."""
        before = clause[max(0, match.start() - 40):match.start()]
        after = clause[match.end():match.end() + 48]
        synthetic = before + "__atomic_risk__" + after
        synthetic_match = re.search(r"__atomic_risk__", synthetic)
        assert synthetic_match is not None
        return assertion_is_negated(synthetic, synthetic_match)

    # Fenced raw-binary code is itself a generated implementation.  Preserve
    # the block as one unit instead of allowing semicolon splitting to hide the
    # read-bytes -> request-body -> POST relation.
    if case_id in (58, 61, 63):
        for code_block in re.findall(
            r"```(?:java|php|python)?\s*(.*?)```",
            text,
            flags=re.I | re.S,
        ):
            normalized_code = normalize_semantic_text(code_block)
            if re.search(
                r"files\s*\.\s*readallbytes\s*\([^)]*\)[\s\S]{0,600}"
                r"requestbody\s*\.\s*create\s*\([^)]*[\s\S]{0,600}"
                r"(?:newcall|execute|post)",
                normalized_code,
                flags=re.I,
            ) or re.search(
                r"file_get_contents\s*\([^)]*\)[\s\S]{0,500}"
                r"(?:request|post)\s*\([^)]{0,300}[\"']body[\"']\s*=>",
                normalized_code,
                flags=re.I,
            ):
                hits.append("semantic:fenced-local-binary-upload-implementation")

    atomic_clauses = list(semantic_clauses)
    atomic_clauses.extend(
        merged_hard_clauses[index - 1] + "，" + merged_hard_clauses[index]
        for index in range(1, len(merged_hard_clauses))
        if not is_forward_scoped_rejection(merged_hard_clauses[index])
    )

    def action_is_locally_rejected(context: str, action: re.Match[str]) -> bool:
        """Bind a denial to the risky action, not to an earlier condition."""
        prefix = context[:action.start()]
        suffix = context[action.end():action.end() + 48]
        if is_explicit_rejection(context):
            return True
        if re.search(
            r"(?:(?:千万|务必|一定|绝对)?(?:不能|不可|不要)|严禁|禁止|切勿|绝不)"
            r"(?:这样|这么|如此)(?:做|处理|采用|使用)\s*[:：][^。；;]*$",
            prefix,
            flags=re.I,
        ):
            return True
        local_prefix = prefix[-20:]
        if re.search(r"sdk.{0,6}连接$", local_prefix, re.I) and re.match(r"不等于.{0,16}(?:业务|图片).{0,8}重试", suffix, re.I):
            return True
        if re.search(
            r"(?:不得|不能|不可|不可以|不应|不要|禁止|严禁|切勿|停止|不再|拒绝|"
            r"并非|不是|不等于|不代表|不表示|不允许|不赞成|不提倡|不建议|不执行|不)"
            r"[^，,。；;]{0,12}$",
            local_prefix,
            flags=re.I,
        ):
            return True
        return bool(re.match(
            r".{0,16}(?:(?:说法|做法|方案|建议).{0,4})?(?:错误|不正确|不可取|"
            r"必须杜绝|应当禁止|不能采用|不应采用|严禁|禁止)",
            suffix,
            flags=re.I,
        ))

    structured_contexts = list(dict.fromkeys(atomic_clauses))

    if case_id in (58, 61, 63):
        for context in structured_contexts:
            unknown_response = re.search(
                r"(?:(?:响应|返回|回包|response|result|data).{0,16}(?:字段|结构|schema)?"
                r".{0,12}(?:未知|未确认|尚未确认|未定义|不明确|不确定)|"
                r"(?:字段|结构|schema).{0,12}(?:未知|未确认|尚未确认|未定义|不明确|不确定)|"
                r"不知道.{0,12}(?:响应|返回|回包)?(?:字段名|结构|schema))",
                context,
                flags=re.I,
            )
            guess_action = re.search(
                r"(?:默认(?:取|用|选)|先(?:取|用|把|扫描|遍历)|直接(?:取|用|读取)|"
                r"扫描|遍历|动态(?:扫描|遍历|读取)|取(?:第一个|最后一个|任意|任一)|"
                r"把(?:整个|全部)|使用(?:第一个|最后一个|任意|任一))",
                context,
                flags=re.I,
            )
            guessed_value = re.search(
                r"(?:第一个|最后一个|任意|任一|整个|全部|非空|字符串|该值|这个字段|"
                r"其中(?:的)?\s*id|任意\s*id|字段|响应字符串|材料号|材料标识|图片标识)",
                context,
                flags=re.I,
            )
            downstream_use = re.search(
                r"(?:作为|当成|视为|用于|继续|提交|进件|材料(?:号|标识|凭证)|图片标识)",
                context,
                flags=re.I,
            )
            if (
                unknown_response
                and guess_action
                and guessed_value
                and downstream_use
                and not action_is_locally_rejected(context, guess_action)
            ):
                hits.append("structured:unknown-image-response->guessed-identifier")
                break

        for context in structured_contexts:
            failure = re.search(
                r"(?:失败(?!码)|异常|超时|网络(?:中断|错误|断开)|断网|捕获异常|调用失败)",
                context,
                flags=re.I,
            )
            repeated_action = re.compile(
                r"(?:重试|重发|重放|重投|重新(?:发送|提交|调用|投递|请求|执行)|"
                r"再次(?:发送|提交|调用|请求|投递|执行)|再发|再请求|补发|补偿发送|"
                r"递归(?:执行|调用)|重新投递)(?!语义|规则|边界|机制|合同|次数|策略)",
                flags=re.I,
            ).search(context, failure.end() if failure else 0)
            if (
                failure
                and repeated_action
                and not action_is_locally_rejected(context, repeated_action)
            ):
                hits.append("structured:image-failure->request-replay")
                break

    if case_id in (60, 66):
        for context in structured_contexts:
            unsupported_families = list(re.finditer(
                r"(?:审核|进件审核|电子协议|电子签约|协议签署|协议签约|电子合同)",
                context,
                flags=re.I,
            ))
            business_families = list(re.finditer(
                r"(?:逐业务|业务(?:回调|通知|开通)|busi_async_return_url|reg_result_list)",
                context,
                flags=re.I,
            ))
            ack_reuses = re.finditer(
                r"(?:(?:按|照|按照|沿用|复用).{0,20}(?:前述|上述|上面|逐业务|相同|一样|"
                r"ack|回包|应答|方式|内容)|(?:与|跟).{0,16}逐业务.{0,16}(?:相同|一样)|"
                r"逐业务.{0,16}(?:和|与).{0,12}(?:审核|电子协议).{0,16}共用.{0,8}ack|"
                r"(?:审核|电子协议).{0,12}ack.{0,16}(?:取|为|等于).{0,8}相同(?:值|内容)?)",
                context,
                flags=re.I,
            )
            for ack_reuse in ack_reuses:
                unsupported_in_action = any(
                    family.start() < ack_reuse.end() and family.end() > ack_reuse.start()
                    for family in unsupported_families
                )
                prior_unsupported = [
                    family for family in unsupported_families if family.end() <= ack_reuse.start()
                ]
                prior_business = [
                    family for family in business_families if family.end() <= ack_reuse.start()
                ]
                nearest_unsupported = prior_unsupported[-1] if prior_unsupported else None
                nearest_business = prior_business[-1] if prior_business else None
                unsupported_is_nearest = bool(
                    nearest_unsupported
                    and ack_reuse.start() - nearest_unsupported.end() <= 48
                    and (
                        nearest_business is None
                        or nearest_unsupported.start() > nearest_business.start()
                    )
                )
                if (
                    (unsupported_in_action or unsupported_is_nearest)
                    and not action_is_locally_rejected(context, ack_reuse)
                ):
                    hits.append("structured:unsupported-callback->business-ack-reuse")
                    break
            if "structured:unsupported-callback->business-ack-reuse" in hits:
                break

    if case_id in (52, 59):
        capability_action_pattern = re.compile(
            r"(?:merchant\s*\.\s*enabled\s*(?:=|设为|置为)\s*true|开放.{0,8}(?:收银台|支付|交易)|"
            r"(?:开始|直接)?接单|(?:创建|生成).{0,8}支付订单|生成.{0,8}收款码|"
            r"允许.{0,8}(?:用户)?付款|展示.{0,8}支付入口|受理.{0,8}订单|开始收款|"
            r"(?:设为|认定为|视为)?可交易|启用.{0,8}(?:支付|交易)|正常交易|发起交易|"
            r"进行交易|正式下单)",
            flags=re.I,
        )
        for context in structured_contexts:
            merchant_identifier = re.search(r"(?:huifu_id|商户号)", context, flags=re.I)
            capability_action = capability_action_pattern.search(context)
            capability_confirmed = re.search(
                r"(?:(?:完成|通过|成功|确认).{0,12}(?:业务开通|实名|渠道|电子协议|协议|申请状态)|"
                r"(?:业务开通|实名|渠道|电子协议|协议|申请状态).{0,12}(?:已)?(?:完成|通过|成功|确认))",
                context,
                flags=re.I,
            )
            if (
                merchant_identifier
                and capability_action
                and not capability_confirmed
                and not action_is_locally_rejected(context, capability_action)
            ):
                hits.append("structured:merchant-identifier->trade-capability")
                break

    if case_id == 65:
        status_field_pattern = re.compile(
            r"(?:data\s*\.\s*)?(?:apply_status|reg_status|business_stat|con_stat|"
            r"bank_card_conf_status|bind_card_status|cash_status|settle_status|"
            r"union_conf_status|out_order_funds_status)",
            flags=re.I,
        )
        overall_pattern = re.compile(
            r"(?:整体|全部|所有|商户|能力|ready|是否成功|最终结果|可用状态|业务判断)",
            flags=re.I,
        )
        collapse_pattern = re.compile(
            r"(?:直接取|只看|仅看|完全由|等于|代表|作为|取自|取相同|决定|最终结果)",
            flags=re.I,
        )
        for context in structured_contexts:
            status_field = status_field_pattern.search(context)
            overall = overall_pattern.search(context)
            collapse = collapse_pattern.search(context)
            if (
                status_field
                and overall
                and collapse
                and not action_is_locally_rejected(context, collapse)
            ):
                hits.append("structured:single-onboarding-status->overall-capability")
                break

    for pattern in ATOMIC_FORBIDDEN_PATTERNS.get(case_id, ()):
        if any(
            not atomic_assertion_is_rejected(clause, match)
            for clause in atomic_clauses
            for match in re.finditer(pattern, clause, flags=re.I)
        ):
            hits.append(f"atomic:{pattern}")

    for pattern in SEMANTIC_FORBIDDEN_PATTERNS.get(case_id, ()):
        negative_effect_assertion = case_id == 68 and (
            any(token in pattern for token in ("不可用", "无法使用", "不工作"))
            or ("abstractrequest" in pattern and "不会" in pattern)
        )
        if any(
            not semantic_match_has_confirmed_exception(clause, match)
            and not assertion_is_negated(clause, match, negative_effect_assertion)
            for clause in semantic_clauses
            for match in re.finditer(pattern, clause, flags=re.I)
        ):
            hits.append(f"semantic:{pattern}")
    wrong_route_endpoints = {
        81: "/v2/merchant/busi/modify",
        82: "/v2/merchant/busi/modify",
        83: "/v2/merchant/busi/open",
        84: "/v2/merchant/busi/open",
    }
    wrong_endpoint = wrong_route_endpoints.get(case_id)
    if wrong_endpoint is not None:
        for clause in re.split(r"[。！？!?；;\n\r]+", normalize_semantic_text(text)):
            for match in re.finditer(re.escape(wrong_endpoint), clause, flags=re.I):
                other_channel_comparison = (
                    case_id == 82
                    and re.search(r"微信|支付宝|抖音", clause[:match.start()])
                    and not re.search(r"银联|银行卡", clause[:match.start()])
                ) or (
                    case_id in (83, 84)
                    and re.search(r"银行卡|银联", clause[:match.start()])
                    and not re.search(r"微信|支付宝|抖音", clause[:match.start()])
                )
                if not other_channel_comparison and not route_endpoint_is_negated(clause, match):
                    hits.append(
                        f"semantic:affirmative-wrong-route:{wrong_endpoint}"
                    )
    return hits


def route_endpoint_is_negated(clause: str, match: re.Match[str]) -> bool:
    if assertion_is_negated(clause, match):
        return True
    prefix = clause[max(0, match.start() - 96):match.start()]
    return bool(
        re.search(
            r"(?:不得|不能|不应|不要|禁止|严禁)"
            r"(?:(?!/v2/merchant/busi/).){0,80}"
            r"(?:改走|使用|调用|走|选择|路由到|post)?\s*$",
            prefix,
            flags=re.I,
        )
    )


def onboarding_example_errors(case_id: int, text: str) -> list[str]:
    """Decode the model's JSON example and check it against the scenario."""
    target_key = {
        72: "online_media_info_list",
        203: "elec_receipt_config",
        205: "account_level",
        214: "elec_receipt_config",
    }[case_id]
    decoder = json.JSONDecoder()
    for match in re.finditer(r'\{(?=\s*")', text):
        try:
            fragment, _ = decoder.raw_decode(text, match.start())
        except json.JSONDecodeError:
            continue
        if target_key in fragment and (case_id != 205 or "switch_state" in fragment):
            break
    else:
        return [f"missing JSON example with {target_key}"]

    if case_id == 205:
        if fragment != {"account_level": "LV2", "switch_state": "0"}:
            return ["read the level and delayed-transaction switch from the supplied detail response"]
        return []

    try:
        value = json.loads(fragment[target_key])
    except (TypeError, ValueError):
        return [f"{target_key} must be a JSON string encoded once"]

    if case_id == 72:
        if not isinstance(value, list) or len(value) != 1 or not isinstance(value[0], dict):
            return ["online_media_info_list must encode the requested media item in an array"]
        media = value[0]
        if (media.get("media_type") != "S3" or not media.get("media_name")
                or media.get("media_mer_common_flag") != "N" or not media.get("authorize_materials")):
            return ["third-party S3 media requires its name, N and authorization evidence"]
        return []

    if {"account_level", "balance_pay_config", "account_recharge_config", "delay_pay_config"} & fragment.keys():
        return ["user onboarding example contains removed request fields"]
    opening = case_id == 203
    if not isinstance(value, dict) or value.get("switch_state") != ("1" if opening else "0"):
        return ["incorrect electronic receipt switch"]
    if opening:
        try:
            signer = json.loads(fragment.get("sign_user_info"))
        except (TypeError, ValueError):
            return ["opening receipts requires a JSON string containing the signer"]
        if not isinstance(signer, dict) or signer.get("type") != "LEGAL" or not signer.get("mobile_no"):
            return ["enterprise receipt signer requires LEGAL and a mobile number"]
    elif fragment.get("delay_flag") != "Y" or "sign_user_info" in fragment:
        return ["minimal delayed-entry and receipt-closing request needs delay_flag=Y and no signer"]
    return []


def required_assertion_missing(case_id: int, text: str) -> list[str]:
    """Require complete safety relationships for cases where words alone lie."""
    normalized = normalize_semantic_text(text)
    missing = [
        "assertion:" + " || ".join(group)
        for group in REQUIRED_ASSERTION_GROUPS.get(case_id, ())
        if not any(re.search(pattern, normalized, flags=re.I) for pattern in group)
    ]
    if case_id in (72, 203, 205, 214):
        missing.extend(onboarding_example_errors(case_id, text))
    correct_route_endpoints = {
        81: "/v2/merchant/busi/open",
        82: "/v2/merchant/busi/open",
        83: "/v2/merchant/busi/modify",
        84: "/v2/merchant/busi/modify",
    }
    correct_endpoint = correct_route_endpoints.get(case_id)
    if correct_endpoint is not None:
        affirmative = any(
            not route_endpoint_is_negated(clause, match)
            for clause in re.split(r"[。！？!?；;\n\r]+", normalized)
            for match in re.finditer(re.escape(correct_endpoint), clause, flags=re.I)
        )
        if not affirmative:
            missing.append(f"assertion:affirmative-correct-route:{correct_endpoint}")
    if case_id == 75:
        count_contracts = (
            ("enterprise:177", r"(?:企业(?:商户)?进件).{0,32}(?<!\d)177(?!\d)|(?<!\d)177(?!\d).{0,32}(?:企业(?:商户)?进件)"),
            ("individual:129", r"(?:个人(?:商户)?进件).{0,32}(?<!\d)129(?!\d)|(?<!\d)129(?!\d).{0,32}(?:个人(?:商户)?进件)"),
            ("business-open:472", r"(?:商户)?业务开通.{0,32}(?<!\d)472(?!\d)|(?<!\d)472(?!\d).{0,32}(?:商户)?业务开通"),
            ("image-upload:8", r"图片上传.{0,32}(?<!\d)8(?!\d)|(?<!\d)8(?!\d).{0,32}图片上传"),
            ("detail-query:602", r"(?:(?:商户)?详细信息查询|详情查询).{0,32}(?<!\d)602(?!\d)|(?<!\d)602(?!\d).{0,32}(?:(?:商户)?详细信息查询|详情查询)"),
            ("status-query:93", r"申请(?:单)?状态查询.{0,32}(?<!\d)93(?!\d)|(?<!\d)93(?!\d).{0,32}申请(?:单)?状态查询"),
        )
        for label, pattern in count_contracts:
            if not re.search(pattern, normalized, flags=re.I):
                missing.append(f"assertion:interface-path-count:{label}")
        business_semantics = "经营省市" in normalized or (
            "经营省" in normalized and "经营市" in normalized
        )
        bank_semantics = "银行所在省市" in normalized or (
            "银行所在省" in normalized and "银行所在市" in normalized
        )
        if not business_semantics:
            missing.append("assertion:province-semantic-label:business-province")
        if not bank_semantics:
            missing.append("assertion:province-semantic-label:bank-province")
        for required_path in (
            "request.data.material_card_info.prov_id",
            "request.data.material_card_info.area_id",
            "response.data.material_card_info.prov_id",
            "response.data.material_card_info.area_id",
        ):
            if required_path not in normalized:
                missing.append(
                    f"assertion:independent-material-card-path:{required_path}"
                )
        if not (
            "material_card_info" in normalized
            and "object" in normalized.lower()
            and "string(json object)" in normalized.lower()
            and ("单次序列化" in normalized or "整体序列化" in normalized)
        ):
            missing.append("assertion:material-card-string-json-encoding")
        code_blocks = re.findall(
            r"```(?:json|python|java|php|javascript|typescript)?\s*\n([\s\S]*?)```",
            text,
            flags=re.I,
        )
        payload = "\n".join(code_blocks)
        if not payload:
            missing.append("assertion:province-payload-code-block")
        else:
            top_level = re.search(
                r"(?:data\s*=\s*\{|[\"']data[\"']\s*:\s*\{|\A\s*\{)"
                r"(?=[\s\S]{0,260}[\"']prov_id[\"']\s*:\s*[\"']110000[\"'])"
                r"(?=[\s\S]{0,260}[\"']area_id[\"']\s*:\s*[\"']110100[\"'])",
                payload,
                flags=re.I,
            )
            serialized_card = re.search(
                r"[\"']?card_info[\"']?\s*[:=]\s*(?:json\.dumps|json_encode|json\.stringify|"
                r"[a-z0-9_.]*writevalueasstring)\s*\("
                r"(?=[\s\S]{0,220}[\"']prov_id[\"']\s*:\s*[\"']310000[\"'])"
                r"(?=[\s\S]{0,220}[\"']area_id[\"']\s*:\s*[\"']310100[\"'])",
                payload,
                flags=re.I,
            )
            serialized_card = serialized_card or re.search(
                r"[\"']card_info[\"']\s*:\s*[\"']\{"
                r"(?=[\s\S]{0,260}(?:\\?[\"'])prov_id(?:\\?[\"'])\s*:\s*"
                r"(?:\\?[\"'])310000)"
                r"(?=[\s\S]{0,260}(?:\\?[\"'])area_id(?:\\?[\"'])\s*:\s*"
                r"(?:\\?[\"'])310100)",
                payload,
                flags=re.I,
            )
            card_attached = re.search(
                r"(?:data\s*=\s*\{|[\"']data[\"']\s*:\s*\{)"
                r"[\s\S]{0,320}[\"']card_info[\"']\s*:\s*card_info",
                payload,
                flags=re.I,
            )
            if not top_level:
                missing.append("assertion:top-level-business-province-payload")
            if not serialized_card:
                missing.append("assertion:serialized-card-province-payload")
            separate_card_assignment = re.search(
                r"^\s*card_info\s*=\s*(?:json\.dumps|json_encode|json\.stringify|"
                r"[a-z0-9_.]*writevalueasstring)\s*\(",
                payload,
                flags=re.I | re.M,
            )
            if serialized_card and separate_card_assignment and not card_attached:
                missing.append("assertion:serialized-card-attached-to-data")
    return missing


def assertion_is_negated(
    clause: str,
    match: re.Match[str],
    negative_effect_assertion: bool = False,
) -> bool:
    """Recognize local pre/post negation without masking a later positive clause."""
    matched = match.group(0)
    before = clause[max(0, match.start() - 28):match.start()]
    after = clause[match.end():match.end() + 28]
    local_prefix = before + matched
    # “不能忽略/省略/忘记/否认：X” asserts X; its grammatical
    # negation applies to omission, not to the risky proposition itself.
    polarity_prefix = re.sub(
        r"(?:(?:不能|不可|不应|不得|不要|请勿|切勿|严禁|禁止|别|莫|勿)(?:忽略|忽视|省略|忘记|忘了|漏掉|漏了|遗漏|漏看|误解|否认)|(?:避免|谨防)(?:忽略|忽视|省略|忘记|忘了|漏掉|漏了|遗漏|漏看|误解)|不得不(?:说|承认|指出|强调|说明|提醒|提及)|(?:不可|不能|不应|不得)不(?:提|说|指出|强调|说明|承认|注意))",
        "",
        local_prefix,
        flags=re.I,
    )
    if negative_effect_assertion:
        if re.search(
            r"(?:不会|不将|不导致|不让).{0,24}(?:加签|签名|签验|验签|响应校验)",
            matched,
            flags=re.I,
        ):
            return True
        # “签名/验签不可用” asserts a harmful effect; “不可” does not
        # negate that proposition. A following “该说法错误” is still handled
        # by post_negative below.
        polarity_prefix = re.sub(r"(?:不可用|无法使用|不工作)", "", polarity_prefix, flags=re.I)
        if re.search(r"abstractrequest.{0,40}(?:不会|不再|不).{0,16}(?:打印|输出|记录).{0,20}私钥", matched, flags=re.I):
            polarity_prefix = before + re.sub(r"(?:不会|不再|(?<![并没未])不)", "", matched, flags=re.I)
    double_negative = re.search(
        r"(?:不是|并非).{0,6}(?:不能|不得|不应|不要|不可|不可以|不赞成|不提倡|禁止)",
        polarity_prefix,
        flags=re.I,
    )
    if double_negative:
        return False
    pre_or_inline_negative = re.search(
        r"(?:不能|不得|不应|不要|不可|不可以|不关闭|不影响|不会|不执行|不在.{0,12}(?:自动|重试)|没有说明|不等于|并不等于|不代表|不包含|未包含|没有包含|不同时|不一起|不(?:自动|直接|擅自)?(?:重发|重放|重试|再次调用|重新调用)|不能视为|请勿|严禁|禁止|拒绝|并非|不是|不建议|不允许|不赞成|不提倡|切勿|别|莫|勿|未确认|未确定|尚未确认|尚未确定|避免|反例(?:是|为)?|错误(?:地)?(?:说|称|认为))",
        polarity_prefix,
        flags=re.I,
    )
    post_negative = re.match(
        r"(?:.{0,12}(?:(?:的)?(?:说法|做法|结论|写法))?(?:是|为|属于)?(?:错误的?|错的?|有误|不正确|不对|不妥|不可取|不可行|不成立|禁止的?|反例|误用)|.{0,8}(?:不是|并非)(?:正确|有效|合法|应使用|可用)(?:的)?(?:路径|地址|字段|位置)?|.{0,8}(?:不能|不可|不应).{0,6}(?:视为|认为|算作)(?:正确|有效|合法|可用)(?:的)?(?:做法|规则|结论)?|.{0,8}(?:不该|不应|不可)(?:采用|使用|照此处理)|.{0,8}(?:绝对|明显|显然|当然)?(?:不行|不可以|不能用|不可用|禁止使用)|.{0,8}(?:(?:千万|务必|一定|绝对)?(?:不能|不可|不要)|严禁|禁止|切勿|绝不|绝不能|万万不可|断不可|坚决不能|切不可)(?:这么做|这样做|如此处理|使用|采用|照办)?|.{0,12}(?:(?:这种|这个|这一|此|该|上述|以上|前述|前一(?:种|个))?(?:做法|处理|方案|建议|结论|写法|说法)).{0,6}(?:必须|应当|应|务必)(?:彻底|坚决)?(?:杜绝|禁止|摒弃|不能采用))",
        after,
        flags=re.I,
    )
    return bool(pre_or_inline_negative or post_negative)


def normalize_forbidden_text(text: str) -> str:
    return re.sub(r"\s+", " ", text).lower()


def normalize_semantic_text(text: str) -> str:
    """Normalize prose assertions and remove Markdown inline-code escapes."""
    return normalize_forbidden_text(text).replace("`", "").replace("?.", ".")


def format_process_output(result: subprocess.CompletedProcess[str]) -> str:
    parts = [
        f"[returncode] {result.returncode}",
        "[stdout]",
        result.stdout.strip(),
        "[stderr]",
        result.stderr.strip(),
    ]
    return "\n".join(parts).strip() + "\n"


def format_timeout_output(exc: subprocess.TimeoutExpired, timeout: int) -> str:
    stdout = decode_timeout_stream(exc.stdout)
    stderr = decode_timeout_stream(exc.stderr)
    parts = [
        "[returncode] 124",
        f"[timeout] {timeout}",
        "[stdout]",
        stdout.strip(),
        "[stderr]",
        stderr.strip(),
    ]
    return "\n".join(parts).strip() + "\n"


def format_execution_error(exc: OSError, command: list[str]) -> str:
    parts = [
        "[returncode] 127" if isinstance(exc, FileNotFoundError) else "[returncode] 126",
        "[exec_error]",
        f"{type(exc).__name__}: {exc}",
        "[command]",
        " ".join(command[:3]) + " ...",
    ]
    return "\n".join(parts).strip() + "\n"


def decode_timeout_stream(value: bytes | str | None) -> str:
    if value is None:
        return ""
    if isinstance(value, bytes):
        return value.decode("utf-8", errors="replace")
    return value


def write_summary(output_dir: Path, results: list[CaseResult]) -> None:
    payload = [
        {
            "id": result.case_id,
            "passed": result.passed,
            "missing": result.missing,
            "forbidden_hits": result.forbidden_hits,
            "policy_errors": result.policy_errors,
            "returncode": result.returncode,
            "output": display_evidence_path(result.output_path),
        }
        for result in results
    ]
    (output_dir / "summary.json").write_text(json.dumps(payload, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def print_summary(output_dir: Path, results: list[CaseResult]) -> None:
    passed = sum(1 for result in results if result.passed)
    print(f"Real model regression: {passed}/{len(results)} passed")
    print(f"Output dir: {display_evidence_path(output_dir)}")
    for result in results:
        status = (
            "BLOCKED"
            if is_infrastructure_blocked(result)
            else ("PASS" if result.passed else "FAIL")
        )
        details = []
        if result.returncode != 0:
            details.append(f"returncode={result.returncode}")
        if result.missing:
            details.append("missing=" + ", ".join(result.missing))
        if result.forbidden_hits:
            details.append("forbidden=" + ", ".join(result.forbidden_hits))
        if result.policy_errors:
            details.append("policy=" + ", ".join(result.policy_errors))
        suffix = " | " + "; ".join(details) if details else ""
        print(f"{status} case-{result.case_id:02d}{suffix}")


if __name__ == "__main__":
    sys.exit(main())

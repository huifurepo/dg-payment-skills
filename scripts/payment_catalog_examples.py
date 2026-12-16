"""Redact example identifiers and launch URLs in payment field descriptions."""
import re


IDENTIFIER_FIELDS = {"sub_appid", "open_id", "sub_open_id", "org_hf_seq_id", "hf_seq_id", "gh_id"}
EXAMPLE_VALUE = re.compile(r"((?:示例值?|例如)\s*[：:]\s*)[A-Za-z0-9_-]+(?:\[官网示例已脱敏\][A-Za-z0-9_-]*)*")
LAUNCH_URL = re.compile(r"(?:alipays|weixin)://[^\s；|]+", re.IGNORECASE)


def redact_identifier_example(path: str, description: str) -> str:
    field = path.rsplit(".", 1)[-1]
    if field in {"alipay_jump_url", "scheme_code"}:
        return LAUNCH_URL.sub(f"[示例 {field}]", description)
    if field not in IDENTIFIER_FIELDS:
        return description
    return EXAMPLE_VALUE.sub(rf"\g<1>[示例 {field}]", description)

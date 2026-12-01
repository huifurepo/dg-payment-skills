#!/usr/bin/env python3
"""End-to-end local verification for huifu-subscription-pay (9+5), TLS CA, and huifu-pay-integration (13 endpoints / 1.6.0).

Starts a real local-sandbox process with ephemeral dirs, dual HTTP + HTTPS (local CA),
connects via the unmodified Python subscription demo HttpUtil & SubscriptionClientUtil
with strict TLS certificate + hostname verification enabled (SSL_CERT_FILE), exercises
all 9 subscription outbound endpoints and all 5 background push notifications through
common_asyn_demo.py, and verifies all 13 DouGong 1.6.0 endpoints (hfps/1.6.0).
"""
from __future__ import annotations

import argparse
from datetime import datetime, timedelta
import hashlib
import http.client
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import shutil
import ssl
import subprocess
import sys
import tempfile
import threading
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
import zipfile


REPO_ROOT = Path(__file__).resolve().parents[1]
SANDBOX_DIR = REPO_ROOT / "local-sandbox"
PY_DEMO_DIR = REPO_ROOT / "demos" / "python-subscription-pay"

if str(PY_DEMO_DIR) not in sys.path:
    sys.path.insert(0, str(PY_DEMO_DIR))

from demo.common_asyn_demo import process_asyn_result  # noqa: E402
from util.client_util import ConfigUtil, HttpUtil, SubscriptionClientUtil  # noqa: E402
from util import crypto_util as legacy_crypto  # noqa: E402


def require(cond: bool, msg: str) -> None:
    """Assert invariant even when Python runs with -O / -OO."""
    if not cond:
        raise AssertionError(msg)


def http_json(url: str, method: str = "GET", body: dict | None = None, headers: dict | None = None) -> tuple[int, dict]:
    data = None if body is None else json.dumps(body).encode("utf-8")
    req_headers = {"Content-Type": "application/json"}
    if headers:
        req_headers.update(headers)
    req = urllib.request.Request(url, data=data, method=method, headers=req_headers)
    with urllib.request.urlopen(req, timeout=10) as resp:
        return resp.status, json.loads(resp.read().decode("utf-8"))


def require_http_error(fn, expected_status: int, label: str) -> dict:
    try:
        fn()
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        require(exc.code == expected_status, f"{label}: expected HTTP {expected_status}, got {exc.code}: {body}")
        return json.loads(body) if body.strip().startswith("{") else {"raw": body}
    raise AssertionError(f"{label}: expected HTTP {expected_status}, succeeded unexpectedly")


def verify_signed_dougong_response(path: str, status: int, res: object, gateway_pub) -> dict:
    require(status == 200, f"{path}: expected HTTP 200, got {status}: {res}")
    require(isinstance(res, dict), f"{path}: expected JSON object envelope, got {type(res).__name__}")
    data = res.get("data")
    sign = res.get("sign")
    require(isinstance(data, dict), f"{path}: response envelope missing dict 'data': {res}")
    require(isinstance(sign, str) and bool(sign.strip()), f"{path}: response envelope missing non-empty 'sign': {res}")
    require(
        legacy_crypto.verify(legacy_crypto.canonical(data), sign, gateway_pub),
        f"{path}: DouGong response RSA signature failed verification",
    )
    return data


def verify_dougong_signature_negative_cases(gateway_pub) -> None:
    for label, bad_res in (
        ("missing_data", {"sign": "abc"}),
        ("missing_sign", {"data": {"resp_code": "00000000"}}),
        ("empty_sign", {"data": {"resp_code": "00000000"}, "sign": "   "}),
        ("bad_sign", {"data": {"resp_code": "00000000"}, "sign": "aW52YWxpZC1zaWdu"}),
    ):
        failed = False
        try:
            verify_signed_dougong_response(f"/self-test/{label}", 200, bad_res, gateway_pub)
        except AssertionError:
            failed = True
        require(failed, f"verify_signed_dougong_response unexpectedly accepted {label}")


def post_signed_dougong(
    gateway_url: str,
    path: str,
    data: dict,
    sys_id: str,
    product_id: str,
    merchant_priv,
    gateway_pub,
    scenario: str = "",
) -> dict:
    env = {
        "sys_id": sys_id,
        "product_id": product_id,
        "data": data,
        "sign": legacy_crypto.sign(legacy_crypto.canonical(data), merchant_priv),
    }
    headers = {
        "jpt-x-skill-source": "hfps/1.6.0",
        "jpt-x-skill-huifu_id": str(data.get("huifu_id") or "6666000100000001"),
    }
    if scenario:
        headers["jpt-x-sandbox-scenario"] = scenario
    status, res = http_json(f"{gateway_url}{path}", method="POST", body=env, headers=headers)
    return verify_signed_dougong_response(path, status, res, gateway_pub)


def find_go_binary() -> str:
    env_go = shutil.which("go")
    if env_go:
        return env_go
    for candidate in ("/usr/local/go/bin/go",):
        if os.path.isfile(candidate) and os.access(candidate, os.X_OK):
            return candidate
    raise RuntimeError("go binary not found on PATH; pass --go-bin")


def verify_subscription_lifecycle(
    control_url: str,
    gateway_tls_url: str,
    ca_cert_path: str,
    admin_headers: dict,
    sys_id: str,
    merchant_priv: str,
    gateway_pub: str,
    project_no: str,
    template_id: str,
    today: str,
    received_lock: threading.Lock,
    received_notifies: list[dict],
    raw_deliveries: list[tuple[str, str]],
) -> tuple[list[str], str]:
    tls_netloc = urllib.parse.urlsplit(gateway_tls_url).netloc
    ctx = ssl.create_default_context(cafile=ca_cert_path)
    config = ConfigUtil(
        appId=sys_id,
        PRI_KEY=merchant_priv,
        SYS_PUB_KEY=gateway_pub,
        projectNo=project_no,
        templateId=template_id,
        huifuId=sys_id,
        host=tls_netloc,
    )
    client = SubscriptionClientUtil(config, HttpUtil(config.base_url(), context=ctx))

    # 1. subscription/open WITHOUT deduction_first_force (ordinary SMS -> deduction flow)
    open_resp = client.open_subscription(
        {
            "req_seq_id": "E2E-OPEN-001",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_name": "E2E年度订阅计划",
            "bind_card_method": "1",
            "bill_nos": "E2E-BILL-01;E2E-BILL-02",
            "card_name": "测试用户",
            "bank_id": "ICBC",
            "dc_type": "D",
            "custom_notify_url": "https://127.0.0.1:65432/custom-boundary",
            "page_ret_url": "https://127.0.0.1:65432/return",
        },
        {
            "cert_no_rsa": "110101199001011234",
            "mobile_no_rsa": "13800138000",
            "card_no_rsa": "6222021001123456789",
        },
    )
    require(open_resp["resp_code"] == "00000000", f"open failed: {open_resp}")
    mp_no = open_resp["multi_period_no"]
    auth_url = open_resp["agreement_url"]
    require(len(auth_url) <= 256, f"agreement_url exceeds 256: len={len(auth_url)}")

    with urllib.request.urlopen(auth_url, timeout=10) as auth_res:
        require(auth_res.status == 200, f"authorize page status={auth_res.status}")
        auth_json = json.loads(auth_res.read().decode("utf-8"))
        require(auth_json.get("ok") and auth_json.get("multi_period_no") == mp_no, f"authorize json={auth_json}")

    st, bind_res = http_json(
        f"{control_url}/__admin/subscription/bind",
        method="POST",
        body={"multi_period_no": mp_no},
        headers=admin_headers,
    )
    require(st == 200 and bind_res.get("ok") and bind_res.get("bind_status") == "S", f"bind failed: {bind_res}")
    with received_lock:
        seen_after_bind = {item["msg_type"] for item in received_notifies}
    require(seen_after_bind == {"BindCard"}, f"bind without deduction_first_force should only emit BindCard, got {seen_after_bind}")

    # 2. subscription/query -> bind_status == "S"; 3. multiperiod/query -> bind_status == "Y"; fixed 8-char size
    sub_q = client.query_subscription({"req_seq_id": "E2E-QRY-SUB-1", "req_date": today, "org_req_seq_id": "E2E-OPEN-001"})
    require(sub_q["resp_code"] == "00000000" and sub_q.get("bind_status") == "S" and sub_q.get("size") == "00000002", f"sub query: {sub_q}")

    mp_q = client.query_multiperiod({"req_seq_id": "E2E-QRY-MP-1", "req_date": today, "multi_period_no": mp_no})
    require(mp_q["resp_code"] == "00000000" and mp_q.get("bind_status") == "Y" and mp_q.get("multi_period_status") == "PROCESS" and mp_q.get("size") == "00000002", f"mp query: {mp_q}")

    # P169 guard: AutomaticDeduction before SMS on E2E-BILL-01 MUST be rejected
    require_http_error(
        lambda: http_json(
            f"{control_url}/__admin/subscription/deliver",
            method="POST",
            body={"msg_type": "AutomaticDeduction", "bill_no": "E2E-BILL-01", "amount": "10.00"},
            headers=admin_headers,
        ),
        400,
        "AutomaticDeduction before SMS should fail P169",
    )

    # 4 & 5. Record SMS for E2E-BILL-01 -> bill/query2 stays WAIT_CHARGE (SMS must not deduct!)
    sms_b1 = client.record_sms(
        {
            "req_seq_id": "E2E-SMS-B1",
            "req_date": today,
            "bill_no": "E2E-BILL-01",
            "send_time": datetime.now().strftime("%Y%m%d%H%M%S"),
            "sms_notification_type": "1",
            "status": "S",
            "msg_body": "您的第1期账单即将扣款。",
        },
        successful_receipt_id="SMS-RECEIPT-B1",
        sensitive={"user_mobile_rsa": "13800138000"},
    )
    require(sms_b1["resp_code"] == "00000000", f"sms b1 failed: {sms_b1}")
    bill1_wait = client.query_bill({"req_seq_id": "E2E-QRY-B1-PRE", "req_date": today, "bill_no": "E2E-BILL-01"})
    require(bill1_wait["status"] == "WAIT_CHARGE" and len(bill1_wait.get("bill_name", "")) <= 30, f"SMS must not auto-deduct: {bill1_wait}")
    require(bill1_wait.get("wait_charge_amt") == "10.00", f"query2 before deduction: {bill1_wait}")

    # Deliver AutomaticDeduction for E2E-BILL-01 -> ALREADY_CHARGE
    st, ded_res = http_json(
        f"{control_url}/__admin/subscription/deliver",
        method="POST",
        body={
            "msg_type": "AutomaticDeduction",
            "bill_no": "E2E-BILL-01",
            "amount": "10.00",
            "pay_status": "S",
            "sys_seq_id": "E2E-DED-SYS-1",
            "req_seq_id": "E2E-DED-REQ-1",
        },
        headers=admin_headers,
    )
    require(st == 200 and ded_res.get("ok"), f"AutomaticDeduction B1 failed: {ded_res}")
    bill1_paid = client.query_bill({"req_seq_id": "E2E-QRY-B1", "req_date": today, "bill_no": "E2E-BILL-01"})
    require(bill1_paid["status"] == "ALREADY_CHARGE" and bill1_paid["charge_amt"] == "10.00", f"bill1 paid: {bill1_paid}")
    require(bill1_paid.get("wait_charge_amt") == "0.00", f"query2 after deduction: {bill1_paid}")

    # Verify SUB_DECIMAL_RESPONSE emits unquoted JSON decimals + valid RSA signature over HTTPS
    dec_payload = {"req_seq_id": "E2E-QRY-B1-DEC", "req_date": today, "bill_no": "E2E-BILL-01"}
    dec_canon = legacy_crypto.canonical(dec_payload)
    dec_env = json.dumps({
        "sys_id": sys_id,
        "data": dec_payload,
        "sign": legacy_crypto.sign(dec_canon, legacy_crypto.private_key(merchant_priv)),
    }).encode("utf-8")
    dec_req = urllib.request.Request(
        f"{gateway_tls_url}/kac-institutepay-ser/api/bill/query2",
        data=dec_env,
        method="POST",
        headers={
            "Content-Type": "application/json; charset=UTF-8",
            "jpt-x-skill-source": "hfss/1.0.0",
            "jpt-x-skill-huifu_id": sys_id,
            "jpt-x-sandbox-scenario": "SUB_DECIMAL_RESPONSE",
        },
    )
    with urllib.request.urlopen(dec_req, context=ctx, timeout=10) as dec_http_resp:
        dec_raw = dec_http_resp.read().decode("utf-8")
    dec_obj = legacy_crypto.decode_response(dec_raw)
    require('"charge_amt":10.00' in dec_raw and dec_obj["data"]["charge_amt"].lexeme == "10.00", f"decimal scenario mismatch: {dec_raw}")
    require(dec_obj["data"]["wait_charge_amt"] == "0.00", "query2 wait_charge_amt must be a JSON string")
    require(legacy_crypto.verify(legacy_crypto.canonical(dec_obj["data"]), dec_obj["sign"], legacy_crypto.public_key(gateway_pub)), "decimal response RSA sig failed")

    # 6. Refund 4.00 + InPreRefund -> query S; reserve 4.00 pending -> 3.00 ICS over-budget rejected -> 2.00 ICS succeeds with sys_seq_id
    rf_resp = client.refund(
        {
            "req_seq_id": "E2E-RF-1",
            "req_date": today,
            "bill_no": "E2E-BILL-01",
            "refund_amt": "4.00",
            "remark": "e2e partial refund",
            "custom_notify_url": "https://127.0.0.1:65432/refund-boundary",
        }
    )
    require(rf_resp["resp_code"] == "00000000" and rf_resp["trans_stat"] == "P", f"refund: {rf_resp}")

    st, inpre_res = http_json(
        f"{control_url}/__admin/subscription/deliver",
        method="POST",
        body={"msg_type": "InPreRefund", "refund_seq_id": "E2E-RF-1"},
        headers=admin_headers,
    )
    require(st == 200 and inpre_res.get("ok"), f"InPreRefund deliver failed: {inpre_res}")

    rf_q = client.query_refund({"req_seq_id": "E2E-RFQ-1", "req_date": today, "refund_seq_id": "E2E-RF-1"})
    require(rf_q["resp_code"] == "00000000" and rf_q["trans_stat"] == "S" and rf_q["refund_amt"] == "4.00", f"refund query 1: {rf_q}")

    # Reserve another 4.00 in flight
    rf_pending = client.refund(
        {"req_seq_id": "E2E-RF-PEND", "req_date": today, "bill_no": "E2E-BILL-01", "refund_amt": "4.00", "remark": "pending reservation"}
    )
    require(rf_pending["resp_code"] == "00000000" and rf_pending["trans_stat"] == "P", f"refund pending: {rf_pending}")

    # 10 - 4 settled - 4 pending = 2.00 remaining; 3.00 ICS MUST be rejected
    require_http_error(
        lambda: http_json(
            f"{control_url}/__admin/subscription/deliver",
            method="POST",
            body={"msg_type": "IcsAutoRefund", "req_seq_id": "E2E-ICS-OVER", "bill_no": "E2E-BILL-01", "amount": "3.00"},
            headers=admin_headers,
        ),
        400,
        "ICS over-budget against pending reservation must fail",
    )

    # Legal 2.00 ICS refund -> org_req_seq_id MUST correlate to deduction sys_seq_id (never bill_no) & be queryable via refund/query
    st, ics_res = http_json(
        f"{control_url}/__admin/subscription/deliver",
        method="POST",
        body={"msg_type": "IcsAutoRefund", "req_seq_id": "E2E-ICS-1", "bill_no": "E2E-BILL-01", "amount": "2.00"},
        headers=admin_headers,
    )
    require(st == 200 and ics_res.get("ok"), f"IcsAutoRefund deliver failed: {ics_res}")
    ics_q = client.query_refund({"req_seq_id": "E2E-RFQ-ICS", "req_date": today, "refund_seq_id": "E2E-ICS-1"})
    require(ics_q["resp_code"] == "00000000" and ics_q["trans_stat"] == "S" and ics_q["refund_amt"] == "2.00", f"ICS refund/query: {ics_q}")

    # 7 & 8. BillRelease advance notice (WAIT_RELEASE -> stop rejected) -> clock advance to release date -> actual BillRelease (WAIT_CHARGE) -> bill/stop -> stopped bill rejects AutomaticDeduction
    st, rel_adv_res = http_json(
        f"{control_url}/__admin/subscription/deliver",
        method="POST",
        body={"msg_type": "BillRelease", "bill_no": "E2E-BILL-02"},
        headers=admin_headers,
    )
    require(st == 200 and rel_adv_res.get("ok"), f"BillRelease advance notice failed: {rel_adv_res}")
    bill2_adv_q = client.query_bill({"req_seq_id": "E2E-QRY-B2-ADV", "req_date": today, "bill_no": "E2E-BILL-02"})
    require(bill2_adv_q["resp_code"] == "00000000" and bill2_adv_q["status"] == "WAIT_RELEASE", f"bill2 advance notice expected WAIT_RELEASE: {bill2_adv_q}")
    bstop_early = client.stop_bill({"req_seq_id": "E2E-STOP-B2", "req_date": today, "bill_no": "E2E-BILL-02"})
    require(bstop_early["resp_code"] != "00000000", f"unreleased future bill2 must reject stop today: {bstop_early}")

    # Record SMS for future E2E-BILL-02 before release date -> ordinary AutomaticDeduction MUST still be rejected (HTTP 400) with zero state mutation
    sms_b2 = client.record_sms(
        {
            "req_seq_id": "E2E-SMS-B2",
            "req_date": today,
            "bill_no": "E2E-BILL-02",
            "send_time": datetime.now().strftime("%Y%m%d%H%M%S"),
            "sms_notification_type": "2",
            "status": "S",
            "msg_body": "您的第2期账单即将扣款。",
        },
        successful_receipt_id="SMS-RECEIPT-B2",
        sensitive={"user_mobile_rsa": "13800138000"},
    )
    require(sms_b2["resp_code"] == "00000000", f"sms b2 failed: {sms_b2}")
    require_http_error(
        lambda: http_json(
            f"{control_url}/__admin/subscription/deliver",
            method="POST",
            body={"msg_type": "AutomaticDeduction", "bill_no": "E2E-BILL-02", "amount": "4.00", "req_seq_id": "E2E-DED-B2-EARLY"},
            headers=admin_headers,
        ),
        400,
        "AutomaticDeduction before bill_release_date must be rejected",
    )
    bill2_still_wait = client.query_bill({"req_seq_id": "E2E-QRY-B2-EARLY", "req_date": today, "bill_no": "E2E-BILL-02"})
    require(
        bill2_still_wait["status"] == "WAIT_RELEASE" and bill2_still_wait["charge_amt"] == "0.00",
        f"early rejected deduction mutated bill2: {bill2_still_wait}",
    )

    st, clk_res = http_json(
        f"{control_url}/__admin/clock/advance",
        method="POST",
        body={"seconds": 32 * 86400},
        headers=admin_headers,
    )
    require(st == 200 and clk_res.get("ok"), f"clock advance for bill2 release date failed: {clk_res}")
    st, rel_res = http_json(
        f"{control_url}/__admin/subscription/deliver",
        method="POST",
        body={"msg_type": "BillRelease", "bill_no": "E2E-BILL-02"},
        headers=admin_headers,
    )
    require(st == 200 and rel_res.get("ok"), f"BillRelease actual release failed: {rel_res}")
    bill2_q = client.query_bill({"req_seq_id": "E2E-QRY-B2", "req_date": today, "bill_no": "E2E-BILL-02"})
    require(bill2_q["resp_code"] == "00000000" and bill2_q["status"] == "WAIT_CHARGE", f"bill2 after release date expected WAIT_CHARGE: {bill2_q}")

    bstop = client.stop_bill({"req_seq_id": "E2E-STOP-B2", "req_date": today, "bill_no": "E2E-BILL-02"})
    require(bstop["resp_code"] == "00000000" and bstop["status"] == "STOP", f"bill stop: {bstop}")
    require_http_error(
        lambda: http_json(
            f"{control_url}/__admin/subscription/deliver",
            method="POST",
            body={"msg_type": "AutomaticDeduction", "bill_no": "E2E-BILL-02", "amount": "10.00"},
            headers=admin_headers,
        ),
        400,
        "STOP bill must reject AutomaticDeduction",
    )

    # 9. multiperiod/stop + confirm E2E-BILL-01 retains historical charge_amt
    mp_stop = client.stop_subscription({"req_seq_id": "E2E-STOP-MP", "req_date": today, "multi_period_no": mp_no})
    require(mp_stop["resp_code"] == "00000000", f"mp stop: {mp_stop}")
    mp_after = client.query_multiperiod({"req_seq_id": "E2E-QRY-MP-2", "req_date": today, "multi_period_no": mp_no})
    require(mp_after["multi_period_status"] == "STOP", f"mp after stop: {mp_after}")
    bill1_final = client.query_bill({"req_seq_id": "E2E-QRY-B1-END", "req_date": today, "bill_no": "E2E-BILL-01"})
    require(bill1_final["charge_amt"] == "10.00", f"stopped contract lost historical paid charge_amt: {bill1_final}")

    # Verify all 5 push msg_types arrived, passed common_asyn_demo.py + business assertions
    with received_lock:
        snapshot = list(received_notifies)
        raw_snapshot = list(raw_deliveries)
    by_type = {}
    for item in snapshot:
        by_type.setdefault(item["msg_type"], []).append(item)
    expected_types = ["AutomaticDeduction", "BillRelease", "BindCard", "IcsAutoRefund", "InPreRefund"]
    require(sorted(by_type.keys()) == expected_types, f"received push types {sorted(by_type.keys())} != {expected_types}")
    require(by_type["BindCard"][0]["multi_period_no"] == mp_no and by_type["BindCard"][0]["bind_status"] == "S", f"BindCard payload: {by_type['BindCard']}")
    require(
        len(by_type["BillRelease"]) >= 2
        and by_type["BillRelease"][0]["bill_no"] == "E2E-BILL-02"
        and by_type["BillRelease"][0]["bill_status"] == "WAIT_RELEASE"
        and by_type["BillRelease"][-1]["bill_no"] == "E2E-BILL-02"
        and by_type["BillRelease"][-1]["bill_status"] == "WAIT_CHARGE",
        f"BillRelease payload: {by_type['BillRelease']}",
    )
    require(by_type["AutomaticDeduction"][0]["pay_amt"] == "10.00" and by_type["AutomaticDeduction"][0]["sys_seq_id"] == "E2E-DED-SYS-1", f"Deduction payload: {by_type['AutomaticDeduction']}")
    require(by_type["InPreRefund"][0]["req_seq_id"] == "E2E-RF-1" and by_type["InPreRefund"][0]["pay_status"] == "S" and by_type["InPreRefund"][0]["pay_amt"] == "4.00", f"InPreRefund payload: {by_type['InPreRefund']}")
    ics_notify = by_type["IcsAutoRefund"][0]
    require(
        ics_notify.get("org_req_seq_id") == "E2E-DED-SYS-1" and ics_notify.get("org_req_seq_id") != "E2E-BILL-01",
        f"ICS notify org_req_seq_id must match deduction sys_seq_id, not bill_no: {ics_notify}",
    )

    # Verify negative common_asyn_demo behavior directly (tampered resp_data and business returning False)
    require(len(raw_snapshot) > 0, "no raw notify delivery captured")
    sample_raw, sample_sign = raw_snapshot[0]
    tampered_failed = False
    try:
        process_asyn_result({"resp_data": sample_raw.replace("{", "{\"tampered\":1,", 1), "sign": sample_sign}, lambda _d: True)
    except ValueError:
        tampered_failed = True
    require(tampered_failed, "process_asyn_result must reject tampered resp_data")
    biz_false_failed = False
    try:
        process_asyn_result({"resp_data": sample_raw, "sign": sample_sign}, lambda _d: False)
    except RuntimeError:
        biz_false_failed = True
    require(biz_false_failed, "process_asyn_result must raise and not ACK when business returns False")

    # Separate D08 boundary simulation probe: deduction_first_force=Y
    d08_open = client.open_subscription(
        {
            "req_seq_id": "E2E-OPEN-D08",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "bind_card_method": "1",
            "deduction_first_force": "Y",
            "bill_nos": "E2E-D08-B1",
            "card_name": "测试用户D08",
            "bank_id": "ICBC",
            "dc_type": "D",
        },
        {"cert_no_rsa": "110101199001011234", "mobile_no_rsa": "13800138000", "card_no_rsa": "6222021001123456789"},
    )
    require(d08_open["resp_code"] == "00000000", f"D08 open failed: {d08_open}")
    st, d08_bind = http_json(
        f"{control_url}/__admin/subscription/bind",
        method="POST",
        body={"multi_period_no": d08_open["multi_period_no"]},
        headers=admin_headers,
    )
    require(st == 200 and d08_bind.get("bind_status") == "S", f"D08 bind failed: {d08_bind}")
    d08_b1 = client.query_bill({"req_seq_id": "E2E-QRY-D08-B1", "req_date": today, "bill_no": "E2E-D08-B1"})
    require(d08_b1["status"] == "ALREADY_CHARGE", f"D08 first-force bind should simulate deduction: {d08_b1}")

    # Auth-token ownership, valid cross-day reuse, unissued input, and 7200s expiry isolation
    auth_sensitive = {
        "cert_no_rsa": "110101199001012222",
        "mobile_no_rsa": "13800138222",
    }
    yesterday_str = (datetime.now() - timedelta(days=1)).strftime("%Y%m%d")
    auth_open1 = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-1",
            "req_date": yesterday_str,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-1",
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B1",
            "card_name": "授权验证甲",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    require(auth_open1["resp_code"] == "00000000", "E2E-AUTH-1 open failed")
    u_auth1 = auth_open1["user_no"]
    tok_auth1 = auth_open1["auth_token"]
    require(bool(u_auth1) and bool(tok_auth1) and len(tok_auth1) <= 32, "E2E-AUTH-1 missing/invalid user_no or auth_token")

    # Valid cross-day reuse within 2h keeps same user_no and auth_token
    auth_reuse = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-REUSE",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-REUSE",
            "auth_token": tok_auth1,
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B-REUSE",
            "card_name": "授权验证甲",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    require(
        auth_reuse["resp_code"] == "00000000"
        and auth_reuse["user_no"] == u_auth1
        and auth_reuse["auth_token"] == tok_auth1,
        "valid cross-day auth_token reuse must keep user_no and auth_token",
    )

    # Unissued client-supplied auth_token must not be promoted into a server token
    unissued_in = "E2E-UNISSUED-CLIENT-TOKEN"
    auth_uniss1 = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-UNISS-1",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-U1",
            "auth_token": unissued_in,
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B-U1",
            "card_name": "授权验证乙",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    auth_uniss2 = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-UNISS-2",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-U2",
            "auth_token": unissued_in,
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B-U2",
            "card_name": "授权验证丙",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    require(
        auth_uniss1["resp_code"] == "00000000"
        and auth_uniss2["resp_code"] == "00000000"
        and auth_uniss1["auth_token"] != unissued_in
        and auth_uniss2["auth_token"] != unissued_in
        and auth_uniss1["auth_token"] != auth_uniss2["auth_token"]
        and auth_uniss1["user_no"] != auth_uniss2["user_no"],
        "unissued auth_token input must issue independent server tokens and never become valid",
    )

    # Fresh token + exact 7200s clock advance -> new user_no & new auth_token, expired token stays unreactivated
    auth_base = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-BASE",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-BASE",
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B-BASE",
            "card_name": "授权验证丁",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    require(auth_base["resp_code"] == "00000000", "E2E-AUTH-BASE open failed")
    u_base = auth_base["user_no"]
    tok_base = auth_base["auth_token"]
    st, adv_tok = http_json(
        f"{control_url}/__admin/clock/advance",
        method="POST",
        body={"seconds": 7200},
        headers=admin_headers,
    )
    require(st == 200 and adv_tok.get("ok"), f"clock advance 7200s failed: {st} {adv_tok}")
    auth_exp1 = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-EXP-1",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-EXP1",
            "auth_token": tok_base,
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B-EXP1",
            "card_name": "授权验证戊",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    auth_exp1_replay = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-EXP-1",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-EXP1",
            "auth_token": tok_base,
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B-EXP1",
            "card_name": "授权验证戊",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    auth_exp2 = client.open_subscription(
        {
            "req_seq_id": "E2E-AUTH-EXP-2",
            "req_date": today,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_no": "E2E-AUTH-MP-EXP2",
            "auth_token": tok_base,
            "bind_card_method": "2",
            "bill_nos": "E2E-AUTH-B-EXP2",
            "card_name": "授权验证己",
            "bank_id": "ICBC",
        },
        auth_sensitive,
    )
    require(
        auth_exp1["resp_code"] == "00000000"
        and auth_exp1["user_no"] != u_base
        and auth_exp1["auth_token"] != tok_base
        and auth_exp1_replay["user_no"] == auth_exp1["user_no"]
        and auth_exp1_replay["auth_token"] == auth_exp1["auth_token"]
        and auth_exp2["resp_code"] == "00000000"
        and auth_exp2["user_no"] not in {u_base, auth_exp1["user_no"]}
        and auth_exp2["auth_token"] not in {tok_base, auth_exp1["auth_token"]},
        "expired auth_token must rotate to independent server token without reactivating old token",
    )
    mp_base_q = client.query_multiperiod({"req_seq_id": "E2E-QRY-AUTH-BASE", "req_date": today, "multi_period_no": "E2E-AUTH-MP-BASE"})
    require(mp_base_q["resp_code"] == "00000000" and mp_base_q["user_no"] == u_base, "original contract lost user_no ownership")
    return expected_types, mp_no


def verify_all_13_dougong_endpoints(
    control_url: str,
    gateway_http_url: str,
    admin_headers: dict,
    sys_id: str,
    product_id: str,
    merchant_priv_pem: str,
    gateway_pub_pem: str,
    today: str,
    dg_notify_url: str = "",
    dg_lock: threading.Lock | None = None,
    dg_notifies: list[dict] | None = None,
) -> list[str]:
    merchant_priv = legacy_crypto.private_key(merchant_priv_pem)
    gateway_pub = legacy_crypto.public_key(gateway_pub_pem)
    verify_dougong_signature_negative_cases(gateway_pub)
    huifu_id = "6666000100000001"

    def call(path: str, data: dict, scenario: str = "") -> dict:
        return post_signed_dougong(gateway_http_url, path, data, sys_id, product_id, merchant_priv, gateway_pub, scenario=scenario)

    # 1. /v4/trade/payment/create + 2. /v4/trade/payment/scanpay/query + 3. /v2/trade/payment/scanpay/close + 4. /v2/trade/payment/scanpay/closequery
    agg_close_ord = call("/v4/trade/payment/create", {
        "req_seq_id": "DG-AGG-CL-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_NATIVE", "trans_amt": "0.50", "goods_desc": "1.6.0 agg close",
    })
    require(agg_close_ord["resp_code"] == "00000100", f"agg create close: {agg_close_ord}")
    agg_close_hf = agg_close_ord["hf_seq_id"]

    # CLOSE-WITHIN-ONE-MINUTE header passes gateway fault layer into close guard -> 20000001
    cl_scen = call("/v2/trade/payment/scanpay/close", {
        "req_date": today, "req_seq_id": "DG-CL-SCEN", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-AGG-CL-1",
    }, scenario="CLOSE-WITHIN-ONE-MINUTE")
    require(cl_scen["resp_code"] == "20000001", f"CLOSE-WITHIN-ONE-MINUTE scenario expected 20000001, got {cl_scen}")

    # Normal clock < 60s -> 20000001; advance clock 65s -> close succeeds 00000000
    cl_1min = call("/v2/trade/payment/scanpay/close", {
        "req_date": today, "req_seq_id": "DG-CL-1MIN", "huifu_id": huifu_id,
        "org_req_date": today, "org_hf_seq_id": agg_close_hf,
    })
    require(cl_1min["resp_code"] == "20000001", f"1-min close guard expected 20000001, got {cl_1min}")

    st, adv = http_json(f"{control_url}/__admin/clock/advance", method="POST", body={"seconds": 65}, headers=admin_headers)
    require(st == 200 and adv.get("ok"), f"clock advance failed: {adv}")

    cl_ok = call("/v2/trade/payment/scanpay/close", {
        "req_date": today, "req_seq_id": "DG-CL-OK", "huifu_id": huifu_id,
        "org_req_date": today, "org_hf_seq_id": agg_close_hf,
    })
    require(cl_ok["resp_code"] == "00000000", f"aged close failed: {cl_ok}")

    # Close query x2 -> close S & org F, subsequent scanpay/query MUST stay F!
    call("/v2/trade/payment/scanpay/closequery", {"req_date": today, "req_seq_id": "DG-CQ-1", "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": "DG-AGG-CL-1"})
    cq2 = call("/v2/trade/payment/scanpay/closequery", {"req_date": today, "req_seq_id": "DG-CQ-2", "huifu_id": huifu_id, "org_req_date": today, "org_hf_seq_id": agg_close_hf})
    require(cq2["trans_stat"] == "S" and cq2["org_trans_stat"] == "F" and cq2.get("req_seq_id") == "DG-CQ-2" and cq2.get("req_date") == today, f"closequery expected S/F: {cq2}")

    for i in range(3):
        aq = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "req_date": today, "req_seq_id": "DG-AGG-CL-1"})
        require(aq["trans_stat"] == "F", f"closed scanpay/query #{i+1} flipped from F to {aq}")

    # UnionPay U_NATIVE close -> 23000004; terminal close on closed order -> 23000000
    up_ord = call("/v4/trade/payment/create", {
        "req_seq_id": "DG-AGG-UP-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "U_NATIVE", "trans_amt": "0.20", "goods_desc": "unionpay close check",
    })
    require(up_ord["resp_code"] == "00000100", f"U_NATIVE create: {up_ord}")
    http_json(f"{control_url}/__admin/clock/advance", method="POST", body={"seconds": 65}, headers=admin_headers)
    up_cl = call("/v2/trade/payment/scanpay/close", {
        "req_date": today, "req_seq_id": "DG-CL-UP", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-AGG-UP-1",
    })
    require(up_cl["resp_code"] == "23000004", f"UnionPay close expected 23000004, got {up_cl}")
    term_agg_cl = call("/v2/trade/payment/scanpay/close", {
        "req_date": today, "req_seq_id": "DG-CL-TERM-AGG", "huifu_id": huifu_id,
        "org_req_date": today, "org_hf_seq_id": agg_close_hf,
    })
    require(term_agg_cl["resp_code"] == "23000000", f"terminal agg close expected 23000000, got {term_agg_cl}")

    # Create paid aggregation order -> 5. /v4/trade/payment/scanpay/refund & 6. /v4/trade/payment/scanpay/refundquery
    agg_paid = call("/v4/trade/payment/create", {
        "req_seq_id": "DG-AGG-PAID-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "paid agg",
    })
    require(agg_paid["resp_code"] == "00000100", f"agg paid create: {agg_paid}")
    agg_paid_hf = agg_paid["hf_seq_id"]
    call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": agg_paid_hf})
    agg_paid_q = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": agg_paid_hf})
    require(agg_paid_q["trans_stat"] == "S", f"agg paid confirm: {agg_paid_q}")

    # Wrong org_req_date rejected on refund
    bad_agg_rf = call("/v4/trade/payment/scanpay/refund", {
        "req_date": today, "req_seq_id": "DG-AGG-RF-BADDATE", "huifu_id": huifu_id,
        "ord_amt": "0.10", "org_req_date": "20000101", "org_hf_seq_id": agg_paid_hf,
    })
    require(bad_agg_rf["resp_code"] == "LS000004", f"wrong org_req_date agg refund expected LS000004, got {bad_agg_rf}")

    agg_rf = call("/v4/trade/payment/scanpay/refund", {
        "req_date": today, "req_seq_id": "DG-AGG-RF-1", "huifu_id": huifu_id,
        "ord_amt": "0.25", "org_req_date": today, "org_hf_seq_id": agg_paid_hf, "mer_ord_id": "DG-MER-1",
    })
    require(agg_rf["resp_code"] == "00000100", f"agg refund: {agg_rf}")
    require(agg_rf.get("product_id") == product_id, f"agg refund missing/wrong product_id: {agg_rf}")
    # v15: in-flight P refund must reflect live available refundable balance in control UI state (0.75) vs settled balance (1.00)
    st_ui, ui_pend = http_json(f"{control_url}/__admin/state", method="GET", headers=admin_headers)
    require(st_ui == 200, f"admin state during P refund failed: {st_ui}")
    ui_paid_pend = next((p for p in ui_pend.get("payments", []) if p.get("req_seq_id") == "DG-AGG-PAID-1"), None)
    require(
        ui_paid_pend is not None
        and ui_paid_pend.get("refundable_amt") == "0.75"
        and ui_paid_pend.get("refundable_amount_fen") == 75
        and ui_paid_pend.get("pending_refund_amount_fen") == 25
        and ui_paid_pend.get("settled_refundable_amount_fen") == 100
        and ui_paid_pend.get("refunded_amount_fen") == 0,
        f"v15 pending UI refundable balance mismatch: {ui_paid_pend}",
    )
    call("/v4/trade/payment/scanpay/refundquery", {"huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": "DG-AGG-RF-1"})
    agg_rfq = call("/v4/trade/payment/scanpay/refundquery", {"huifu_id": huifu_id, "org_req_date": today, "mer_ord_id": "DG-MER-1"})
    require(agg_rfq["trans_stat"] == "S", f"agg refundquery: {agg_rfq}")
    st_ui2, ui_set = http_json(f"{control_url}/__admin/state", method="GET", headers=admin_headers)
    require(st_ui2 == 200, f"admin state after S refund failed: {st_ui2}")
    ui_paid_set = next((p for p in ui_set.get("payments", []) if p.get("req_seq_id") == "DG-AGG-PAID-1"), None)
    require(
        ui_paid_set is not None
        and ui_paid_set.get("refundable_amt") == "0.75"
        and ui_paid_set.get("refundable_amount_fen") == 75
        and ui_paid_set.get("pending_refund_amount_fen") == 0
        and ui_paid_set.get("settled_refundable_amount_fen") == 75
        and ui_paid_set.get("refunded_amount_fen") == 25,
        f"v15 settled UI refundable balance mismatch: {ui_paid_set}",
    )
    bad_agg_rfq = call("/v4/trade/payment/scanpay/refundquery", {"huifu_id": huifu_id, "org_req_date": "20000101", "mer_ord_id": "DG-MER-1"})
    require(bad_agg_rfq["resp_code"] == "23000001", f"wrong org_req_date agg refundquery expected 23000001, got {bad_agg_rfq}")

    # 7. /v2/trade/hosting/payment/preorder (type=1, type=2 strict app_schema + 2000 container + <=256 jump_url, type=4 Douyin APP/H5) & 8. queryorderinfo & 9. hosting close & 10-12 hosting refund/splitpay
    pre_t2_bad = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "DG-HOST-T2", "huifu_id": huifu_id,
        "trans_amt": "0.10", "goods_desc": "miniapp missing app_schema", "pre_order_type": "2",
        "trans_type": "A_JSAPI", "app_data": json.dumps({}),
    })
    require(pre_t2_bad["resp_code"] == "LS200009" and not pre_t2_bad.get("pre_order_id"), f"preorder type=2 missing app_schema expected LS200009: {pre_t2_bad}")
    pre_t2 = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "DG-HOST-T2", "huifu_id": huifu_id,
        "trans_amt": "0.10", "goods_desc": "miniapp no hosting_data", "pre_order_type": "2",
        "trans_type": "A_JSAPI", "app_data": json.dumps({"app_schema": "https://example.invalid/ali"}),
    })
    require(pre_t2["resp_code"] == "00000000" and len(pre_t2.get("jump_url", "")) <= 256, f"preorder type=2 failed: {pre_t2}")

    # v23: Alipay miniapp app_data 2001 container reject -> same-seq dense 99-char pre-encoded recovery -> local short redirect -> callback/confirm/query
    ali_std = '{"app_schema":"localcallback"}'
    ali_2001 = "{" + " " * (2001 - len(ali_std)) + ali_std[1:]
    pre_t2_over = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "DG-HOST-T2-LONG", "huifu_id": huifu_id,
        "trans_amt": "0.10", "goods_desc": "miniapp 2001 container", "pre_order_type": "2",
        "app_data": ali_2001, "notify_url": dg_notify_url,
    })
    require(pre_t2_over["resp_code"] == "LS200009" and not pre_t2_over.get("pre_order_id"), f"preorder type=2 2001 app_data expected LS200009: {pre_t2_over}")
    ali_dense_raw = "x://a/" + "+" * 28 + "Z"
    ali_dense_w = urllib.parse.quote(ali_dense_raw, safe="")
    pre_t2_long = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "DG-HOST-T2-LONG", "huifu_id": huifu_id,
        "trans_amt": "0.10", "goods_desc": "miniapp dense99", "pre_order_type": "2",
        "app_data": json.dumps({"app_schema": ali_dense_w}, separators=(",", ":")),
        "notify_url": dg_notify_url,
    })
    require(pre_t2_long["resp_code"] == "00000000" and len(pre_t2_long["jump_url"]) <= 256, f"preorder type=2 dense99 failed: {pre_t2_long}")
    ali_u = urllib.parse.urlsplit(pre_t2_long["jump_url"])
    require(ali_u.scheme in ("http", "https") and ali_u.hostname == "127.0.0.1", f"expected local short redirect for dense99: {pre_t2_long['jump_url']}")
    ali_conn = http.client.HTTPConnection(ali_u.hostname, ali_u.port, timeout=10)
    try:
        ali_conn.request("GET", ali_u.path + "?" + ali_u.query, headers={"Host": ali_u.netloc})
        ali_r = ali_conn.getresponse()
        ali_r.read()
        ali_loc = ali_r.getheader("Location") or ""
        require(ali_r.status == 302 and ali_loc.startswith("alipays://platformapi/startapp?"), f"bad short redirect: {ali_r.status} {ali_loc}")
    finally:
        ali_conn.close()
    ali_args = urllib.parse.parse_qs(urllib.parse.urlsplit(ali_loc).query, strict_parsing=True)
    require(ali_args["thirdPartSchema"][0] == ali_dense_w and urllib.parse.unquote(ali_args["thirdPartSchema"][0]) == ali_dense_raw, f"thirdPartSchema mismatch: {ali_args}")
    ali_page = urllib.parse.urlsplit(ali_args["page"][0])
    ali_p = urllib.parse.parse_qs(ali_page.query, strict_parsing=True)["p"][0]
    require(ali_page.path == "pages/cashier/cashier" and ali_p == pre_t2_long["pre_order_id"], f"alipay page mismatch: {ali_args['page']}")
    q_ali_p = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-Q-T2-LONG-P", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-T2-LONG",
    })
    require(q_ali_p["resp_code"] == "00000000" and q_ali_p["trans_stat"] == "P", f"GET short link must not confirm order: {q_ali_p}")
    st_cb_ali, _ = http_json(f"{control_url}/__merchant/hosting/callback?pre_order_id={urllib.parse.quote(ali_p, safe='')}", method="GET")
    require(st_cb_ali == 200, f"alipay callback failed: {st_cb_ali}")
    # USAGE.md regression: confirm without X-Huifu-Sandbox-CSRF must return 403 and keep order P
    require_http_error(
        lambda: http_json(f"{control_url}/__merchant/hosting/confirm", method="POST", body={"pre_order_id": ali_p}),
        403,
        "alipay confirm without CSRF",
    )
    q_ali_still_p = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-Q-T2-LONG-P2", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-T2-LONG",
    })
    require(q_ali_still_p["trans_stat"] == "P", f"403 confirm must keep order P: {q_ali_still_p}")
    st_cf_ali, _ = http_json(f"{control_url}/__merchant/hosting/confirm", method="POST", body={"pre_order_id": ali_p}, headers=admin_headers)
    require(st_cf_ali == 200, f"alipay confirm failed: {st_cf_ali}")
    q_ali_s = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-Q-T2-LONG-S", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-T2-LONG",
    })
    require(q_ali_s["resp_code"] == "00000000" and q_ali_s["trans_stat"] == "S" and q_ali_s["pay_type"] == "A_JSAPI", f"alipay query after confirm failed: {q_ali_s}")

    # Douyin direct (pre_order_type=4): strict validation + APP JSON session (Y_APP) + H5 intermediate URL (Y_H5)
    for dy_scene, bad_meta, good_meta, want_type in (
        (
            "APP",
            {},
            {"sub_appid": "DY-E2E-APP", "busi_scene": "APP", "scene_info": {"payer_client_ip": "127.0.0.1"}},
            "Y_APP",
        ),
        (
            "H5",
            {"sub_appid": "DY-E2E-H5", "busi_scene": "H5", "scene_info": {"payer_client_ip": "::1"}},
            {"sub_appid": "DY-E2E-H5", "busi_scene": "H5", "scene_info": {"payer_client_ip": "::1"}, "h5_info": {"type": "Wap"}},
            "Y_H5",
        ),
    ):
        dy_seq = f"DG-HOST-DY-{dy_scene}"
        bad_dy = call("/v2/trade/hosting/payment/preorder", {
            "req_date": today, "req_seq_id": dy_seq, "huifu_id": huifu_id,
            "trans_amt": "1.20", "goods_desc": f"douyin {dy_scene}", "pre_order_type": "4",
            "dy_data": json.dumps(bad_meta), "notify_url": dg_notify_url,
        })
        require(bad_dy["resp_code"] == "LS200009" and not bad_dy.get("pre_order_id"), f"douyin {dy_scene} bad input expected LS200009: {bad_dy}")
        ok_dy = call("/v2/trade/hosting/payment/preorder", {
            "req_date": today, "req_seq_id": dy_seq, "huifu_id": huifu_id,
            "trans_amt": "1.20", "goods_desc": f"douyin {dy_scene}", "pre_order_type": "4",
            "dy_data": json.dumps(good_meta), "notify_url": dg_notify_url,
        })
        require(ok_dy["resp_code"] == "00000000", f"douyin {dy_scene} preorder failed: {ok_dy}")
        rep_dy = call("/v2/trade/hosting/payment/preorder", {
            "req_date": today, "req_seq_id": dy_seq, "huifu_id": huifu_id,
            "trans_amt": "1.20", "goods_desc": f"douyin {dy_scene}", "pre_order_type": "4",
            "dy_data": json.dumps(good_meta), "notify_url": dg_notify_url,
        })
        require(rep_dy["jump_url"] == ok_dy["jump_url"] and len(ok_dy["jump_url"]) <= 256, f"douyin {dy_scene} jump_url unstable/overlong: {ok_dy}")
        if dy_scene == "APP":
            sess = json.loads(ok_dy["jump_url"])
            require(
                isinstance(sess, dict)
                and sess.get("package") == "Sign=DYPay"
                and sess.get("appid") == "DY-E2E-APP"
                and ok_dy["pre_order_id"] in str(sess.get("prepayid", "")),
                f"douyin APP session mismatch: {sess}",
            )
        else:
            require(urllib.parse.urlsplit(ok_dy["jump_url"]).scheme == "https", f"douyin H5 jump_url expected https: {ok_dy}")
        st_cf, cf_res = http_json(
            f"{control_url}/__merchant/hosting/confirm",
            method="POST",
            body={"pre_order_id": ok_dy["pre_order_id"]},
            headers=admin_headers,
        )
        require(st_cf == 200 and cf_res.get("ok"), f"douyin {dy_scene} confirm failed: {cf_res}")
        q_dy = call("/v2/trade/hosting/payment/queryorderinfo", {
            "req_date": today, "req_seq_id": f"Q-{dy_seq}", "huifu_id": huifu_id,
            "org_req_date": today, "org_req_seq_id": dy_seq,
        })
        require(q_dy["trans_stat"] == "S" and q_dy["pay_type"] == want_type, f"douyin {dy_scene} query pay_type mismatch: {q_dy}")
        if dg_lock is not None and dg_notifies is not None and dg_notify_url:
            with dg_lock:
                matched = [n for n in dg_notifies if n.get("req_seq_id") == dy_seq]
            require(len(matched) >= 1 and matched[0].get("trans_type") == want_type and matched[0].get("trans_stat") == "S", f"douyin {dy_scene} notify mismatch: {matched}")

    # Cross-kind guard: hosting queryorderinfo MUST reject aggregation order
    cross_q = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-CROSS-Q1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-AGG-PAID-1",
    })
    require(cross_q["resp_code"] == "LS000004", f"cross-kind queryorderinfo expected LS000004, got {cross_q}")

    # Hosting close (type=1 unpaid) + terminal hosting close -> 30000001
    pre_t1_cl = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "DG-HOST-CL", "huifu_id": huifu_id,
        "trans_amt": "0.80", "goods_desc": "hosting close test", "pre_order_type": "1",
        "hosting_data": json.dumps({"project_title": "CloseTest", "project_id": "PJ_HOST_CL"}),
    })
    require(pre_t1_cl["resp_code"] == "00000000", f"preorder type=1 close: {pre_t1_cl}")
    h_cl = call("/v2/trade/hosting/payment/close", {
        "req_date": today, "req_seq_id": "DG-HOST-CL-OP", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-CL",
    })
    require(h_cl["resp_code"] == "00000000", f"hosting close: {h_cl}")
    h_cl_term = call("/v2/trade/hosting/payment/close", {
        "req_date": today, "req_seq_id": "DG-HOST-CL-AGAIN", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-CL",
    })
    require(h_cl_term["resp_code"] == "30000001", f"terminal hosting close expected 30000001, got {h_cl_term}")
    h_cl_q = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-HOST-CL-Q", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-CL",
    })
    require(h_cl_q["trans_stat"] == "F" and h_cl_q["ref_amt"] == "0.00", f"closed hosting queryorderinfo mismatch: {h_cl_q}")

    # Paid hosting order -> queryorderinfo confirm -> splitpay/query -> htRefund -> queryRefundInfo
    h_private_info = "E2E 原单附言 / v17"
    pre_paid = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "DG-HOST-PAID", "huifu_id": huifu_id,
        "trans_amt": "1.20", "goods_desc": "hosting paid", "pre_order_type": "1",
        "hosting_data": json.dumps({"project_title": "PaidTest", "project_id": "PJ_HOST_PAID", "private_info": h_private_info}, ensure_ascii=False),
    })
    require(pre_paid["resp_code"] == "00000000" and "remark" not in pre_paid, f"preorder paid: {pre_paid}")
    h_q_p = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-HOST-QP", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-PAID",
    })
    require(h_q_p["trans_stat"] == "P" and h_q_p.get("remark") == h_private_info, f"hosting queryorderinfo P expected remark: {h_q_p}")
    st, h_confirm = http_json(
        f"{control_url}/__admin/hosting/success",
        method="POST",
        body={"req_seq_id": "DG-HOST-PAID", "pre_order_id": pre_paid["pre_order_id"]},
        headers=admin_headers,
    )
    require(st == 200 and h_confirm.get("ok"), f"hosting confirm failed: {h_confirm}")
    h_q = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-HOST-Q1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-PAID",
    })
    require(h_q["trans_stat"] == "S" and h_q["order_stat"] == "1" and h_q["ref_amt"] == "1.20" and h_q.get("remark") == h_private_info, f"hosting queryorderinfo expected S/1/1.20+remark: {h_q}")

    h_split = call("/v2/trade/hosting/payment/splitpay/query", {
        "req_date": today, "req_seq_id": "DG-HOST-SP1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-PAID",
    })
    require(h_split["resp_code"] == "00000000", f"hosting splitpay/query failed: {h_split}")

    # Default 1.6.0 htRefund rejects non-canonical ord_amt (JSON int / 1-decimal string) before reservation; same req_seq_id succeeds once repaired
    for bad_amt in (1, "0.4"):
        h_rf_bad_amt = call("/v2/trade/hosting/payment/htRefund", {
            "req_date": today, "req_seq_id": "DG-HOST-RF-1", "huifu_id": huifu_id,
            "ord_amt": bad_amt, "org_req_date": today, "org_req_seq_id": "DG-HOST-PAID",
        })
        require(
            h_rf_bad_amt["resp_code"] == "LS000005" and "hf_seq_id" not in h_rf_bad_amt,
            f"non-canonical hosting htRefund ord_amt={bad_amt!r} expected LS000005 without hf_seq_id: {h_rf_bad_amt}",
        )
    h_rf = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "DG-HOST-RF-1", "huifu_id": huifu_id,
        "ord_amt": "0.40", "org_req_date": today, "org_req_seq_id": "DG-HOST-PAID",
    })
    require(h_rf["resp_code"] == "00000000" and h_rf["trans_stat"] == "P" and "remark" not in h_rf, f"htRefund: {h_rf}")
    h_q_pend = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-HOST-Q-PEND", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-PAID",
    })
    require(h_q_pend["order_stat"] == "1" and h_q_pend["ref_amt"] == "0.80", f"pending hosting queryorderinfo expected 1/0.80: {h_q_pend}")
    call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "DG-HOST-RFQ-1",
        "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": "DG-HOST-RF-1",
    })
    h_rfq = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "DG-HOST-RFQ-2",
        "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": "DG-HOST-RF-1",
    })
    require(
        h_rfq["trans_stat"] == "S" and h_rfq["req_date"] == today and h_rfq["req_seq_id"] == "DG-HOST-RFQ-2",
        f"queryRefundInfo expected S + echoed req_date/req_seq_id: {h_rfq}",
    )
    h_q_settled = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-HOST-Q-SET", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-PAID",
    })
    require(h_q_settled["order_stat"] == "6" and h_q_settled["ref_amt"] == "0.80", f"settled hosting queryorderinfo expected 6/0.80: {h_q_settled}")
    bad_h_rfq = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "DG-HOST-RFQ-BAD",
        "huifu_id": huifu_id, "org_req_date": "20000101", "org_req_seq_id": "DG-HOST-RF-1",
    })
    require(bad_h_rfq["resp_code"] == "LS000004", f"wrong org_req_date hosting queryRefundInfo expected LS000004: {bad_h_rfq}")

    # v8 DouGong checks: T_JSAPI idempotent replay preserves pay_info; A_MICROPAY query emits JSON-string method_expand without auth_code; hosting merge pay 0.30+0.70
    jsapi_req = {
        "req_seq_id": "DG-TJSAPI-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "T_JSAPI", "trans_amt": "0.18", "goods_desc": "t_jsapi replay check",
        "method_expand": json.dumps({"sub_appid": "wx_sub_app_e2e", "sub_openid": "wx_sub_open_e2e"}),
    }
    jsapi_1 = call("/v4/trade/payment/create", jsapi_req)
    jsapi_2 = call("/v4/trade/payment/create", jsapi_req)
    require(
        isinstance(jsapi_1.get("pay_info"), str) and jsapi_1["pay_info"] == jsapi_2.get("pay_info") and jsapi_1["hf_seq_id"] == jsapi_2["hf_seq_id"],
        f"T_JSAPI replay lost or changed pay_info: {jsapi_1} vs {jsapi_2}",
    )

    ali_micro = call("/v4/trade/payment/create", {
        "req_seq_id": "DG-AMICRO-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_MICROPAY", "trans_amt": "0.22", "goods_desc": "alipay micropay",
        "method_expand": json.dumps({"auth_code": "288812345678901234"}),
        "terminal_device_data": json.dumps({"device_ip": "192.0.2.37", "device_mac": "02:00:00:00:00:37", "location": "+37.12/-121.213"}),
        "acct_split_bunch": json.dumps({"acct_infos": [{"huifu_id": huifu_id, "div_amt": "0.22"}]}),
    })
    require(isinstance(ali_micro.get("tx_metadata"), str), f"1.6.0 tx_metadata must be JSON string: {ali_micro}")
    ali_micro_meta = json.loads(ali_micro["tx_metadata"])
    require(
        ali_micro_meta.get("terminal_device_data") == {"terminal_ip": "192.0.2.37", "terminal_location": "+37.12/-121.213"}
        and "acct_split_bunch" in ali_micro_meta,
        f"1.6.0 tx_metadata.terminal_device_data projection mismatch: {ali_micro_meta}",
    )
    ali_micro_p = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": ali_micro["hf_seq_id"]})
    require(
        ali_micro_p.get("trans_stat") == "P"
        and ali_micro_p.get("fund_freeze_stat") == "FREEZE"
        and ali_micro_p.get("unfreeze_amt") == "0.00"
        and len(str(ali_micro_p.get("freeze_time", ""))) == 14
        and len(str(ali_micro_p.get("unfreeze_time", ""))) == 14,
        f"scanpay/query P freeze/unfreeze fields invalid: {ali_micro_p}",
    )
    ali_micro_q = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": ali_micro["hf_seq_id"]})
    require(
        isinstance(ali_micro_q.get("method_expand"), str)
        and "auth_code" not in ali_micro_q["method_expand"]
        and json.loads(ali_micro_q["method_expand"]).get("buyer_logon_id"),
        f"A_MICROPAY query method_expand invalid: {ali_micro_q}",
    )
    for ali_q_stage, ali_q_row in (("query-P", ali_micro_p), ("query-S", ali_micro_q)):
        require(isinstance(ali_q_row.get("tx_metadata"), str), f"1.6.0 {ali_q_stage} tx_metadata must be str: {ali_q_row}")
        ali_q_meta = json.loads(ali_q_row["tx_metadata"])
        require(
            isinstance(ali_q_meta.get("terminal_device_data"), str)
            and json.loads(ali_q_meta["terminal_device_data"]) == {"terminal_ip": "192.0.2.37", "terminal_location": "+37.12/-121.213"}
            and isinstance(ali_q_meta.get("acct_split_bunch"), str)
            and isinstance(json.loads(ali_q_meta["acct_split_bunch"]).get("acct_infos"), list),
            f"1.6.0 {ali_q_stage} tx_metadata subfields must be String(JSON): {ali_q_meta}",
        )
    require(
        bool(ali_micro_q.get("freeze_time")) and ali_micro_q.get("unfreeze_amt") == "0.22" and len(str(ali_micro_q.get("unfreeze_time", ""))) == 14,
        f"scanpay/query missing freeze/unfreeze fields: {ali_micro_q}",
    )
    # v15: immediate payment with create-time split MUST reject confirm_acct_infos with 23000004/F and zero side effects
    bad_imm_cfm = call("/v4/trade/payment/scanpay/refund", {
        "req_date": today, "req_seq_id": "DG-AMICRO-PHANTOM-CFM", "huifu_id": huifu_id,
        "ord_amt": "0.10", "org_req_date": today, "org_req_seq_id": "DG-AMICRO-1",
        "acct_split_bunch": json.dumps({"confirm_acct_infos": [{"confirm_hf_seq_id": "NEVER-CREATED-E2E", "huifu_id": huifu_id, "div_amt": "0.10"}]}),
    })
    require(
        bad_imm_cfm.get("resp_code") == "23000004"
        and bad_imm_cfm.get("trans_stat") == "F"
        and bad_imm_cfm.get("product_id") == product_id,
        f"v15 immediate split confirm_acct_infos expected 23000004/F/{product_id}, got {bad_imm_cfm}",
    )
    bad_imm_cfm_q = call("/v4/trade/payment/scanpay/refundquery", {
        "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": "DG-AMICRO-PHANTOM-CFM",
    })
    require(bad_imm_cfm_q.get("resp_code") == "23000001", f"rejected phantom confirm should leave no refund record: {bad_imm_cfm_q}")

    # v10/v11 DouGong checks: aggregation subsidy wire types & result amounts (combinedpay_fee_amt, receivable/actual/allowance_fee_amt)
    sub_req = {
        "req_seq_id": "DG-SUBSIDY-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_MICROPAY", "trans_amt": "100.00", "goods_desc": "alipay subsidy check",
        "method_expand": json.dumps({"auth_code": "288812345678901235"}),
        "terminal_device_data": json.dumps({"device_ip": "192.0.2.73", "location": "+22.16/-42.32"}),
        "combinedpay_data": json.dumps([{"huifu_id": "6666000100000081", "user_type": "agent", "acct_id": "F00000081", "amount": "20.00"}]),
        "combinedpay_data_fee_info": json.dumps({"huifu_id": "6666000100000081", "acct_id": "F00000081"}),
        "trans_fee_allowance_info": json.dumps({"allowance_fee_amt": "0.08"}),
    }
    sub_c1 = call("/v4/trade/payment/create", sub_req)
    sub_c2 = call("/v4/trade/payment/create", sub_req)
    require(
        sub_c1.get("tx_metadata") == sub_c2.get("tx_metadata") and isinstance(sub_c1.get("tx_metadata"), str),
        f"subsidy create/replay tx_metadata mismatch: {sub_c1} vs {sub_c2}",
    )
    sub_qp = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "req_date": today, "req_seq_id": "DG-SUBSIDY-1"})
    sub_qs = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "req_date": today, "req_seq_id": "DG-SUBSIDY-1"})
    require(sub_qp.get("trans_stat") == "P" and sub_qs.get("trans_stat") == "S", f"subsidy query P->S failed: {sub_qp} vs {sub_qs}")
    for sub_stage, sub_row, sub_is_query in (("create", sub_c1, False), ("replay", sub_c2, False), ("query-P", sub_qp, True), ("query-S", sub_qs, True)):
        require(isinstance(sub_row.get("tx_metadata"), str), f"subsidy {sub_stage} tx_metadata must be str: {sub_row}")
        sub_meta = json.loads(sub_row["tx_metadata"])
        if sub_is_query:
            for k in ("terminal_device_data", "combinedpay_data", "combinedpay_data_fee_info", "trans_fee_allowance_info"):
                require(isinstance(sub_meta.get(k), str), f"subsidy {sub_stage} tx_metadata.{k} must be String(JSON): {sub_meta}")
            sub_td = json.loads(sub_meta["terminal_device_data"])
            sub_cp = json.loads(sub_meta["combinedpay_data"])
            sub_cf = json.loads(sub_meta["combinedpay_data_fee_info"])
            sub_al = json.loads(sub_meta["trans_fee_allowance_info"])
        else:
            require(
                isinstance(sub_meta.get("terminal_device_data"), dict)
                and isinstance(sub_meta.get("combinedpay_data"), list)
                and isinstance(sub_meta.get("combinedpay_data_fee_info"), dict)
                and isinstance(sub_meta.get("trans_fee_allowance_info"), dict),
                f"subsidy {sub_stage} create tx_metadata inner types invalid: {sub_meta}",
            )
            sub_td = sub_meta["terminal_device_data"]
            sub_cp = sub_meta["combinedpay_data"]
            sub_cf = sub_meta["combinedpay_data_fee_info"]
            sub_al = sub_meta["trans_fee_allowance_info"]
        require(
            sub_td == {"terminal_ip": "192.0.2.73", "terminal_location": "+22.16/-42.32"}
            and isinstance(sub_cp, list) and len(sub_cp) == 1
            and sub_cp[0] == {"huifu_id": "6666000100000081", "user_type": "agent", "acct_id": "F00000081", "amount": "20.00"},
            f"subsidy {sub_stage} terminal/combinedpay mismatch: td={sub_td} cp={sub_cp}",
        )
        require(
            sub_cf.get("huifu_id") == "6666000100000081"
            and sub_cf.get("acct_id") == "F00000081"
            and sub_cf.get("combinedpay_fee_amt") == "0.04",
            f"subsidy {sub_stage} combinedpay_data_fee_info mismatch: {sub_cf}",
        )
        require(
            sub_al.get("receivable_fee_amt") == "0.21"
            and sub_al.get("allowance_fee_amt") == "0.08"
            and sub_al.get("actual_fee_amt") == "0.13",
            f"subsidy {sub_stage} trans_fee_allowance_info mismatch: {sub_al}",
        )
        if sub_is_query:
            require(
                sub_al.get("allowance_type") == "2"
                and sub_al.get("no_allowance_desc") == ""
                and json.loads(sub_row["payment_fee"]).get("fee_amount") == "0.21",
                f"subsidy {sub_stage} query metadata/payment_fee mismatch: {sub_row}",
            )

    merge_subs = [
        {"sub_req_seq_id": "E2E-MSUB-1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30", "delay_acct_flag": "N", "sub_remark": "sub1"},
        {"sub_req_seq_id": "E2E-MSUB-2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70", "delay_acct_flag": "N", "sub_remark": "sub2"},
    ]
    merge_pre_req = {
        "req_date": today, "req_seq_id": "DG-MERGE-P1", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "merge pay e2e", "pre_order_type": "1",
        "merge_pay_flag": "Y", "sub_orders_request": json.dumps(merge_subs),
        "hosting_data": json.dumps({"project_title": "MergePayE2E", "project_id": "PJ_MERGE_E2E"}),
    }
    merge_pre_1 = call("/v2/trade/hosting/payment/preorder", merge_pre_req)
    merge_pre_2 = call("/v2/trade/hosting/payment/preorder", merge_pre_req)
    require(
        merge_pre_1["resp_code"] == "00000000"
        and bool(merge_pre_1.get("time_expire"))
        and merge_pre_1["time_expire"] == merge_pre_2.get("time_expire")
        and merge_pre_2.get("goods_desc") == "merge pay e2e"
        and bool(merge_pre_2.get("current_time")),
        f"merge pay preorder/replay mismatch: {merge_pre_1} vs {merge_pre_2}",
    )
    st, m_confirm = http_json(
        f"{control_url}/__admin/hosting/success",
        method="POST",
        body={"req_seq_id": "DG-MERGE-P1", "pre_order_id": merge_pre_1["pre_order_id"]},
        headers=admin_headers,
    )
    require(st == 200 and m_confirm.get("ok"), f"merge pay confirm failed: {m_confirm}")
    merge_q = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-MERGE-Q1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-MERGE-P1",
    })
    merge_q_subs = json.loads(merge_q["sub_orders_response"])
    require(len(merge_q_subs) == 2 and merge_q_subs[0]["sub_trans_amt"] == "0.30", f"merge query sub_orders_response mismatch: {merge_q}")
    bad_merge_sp = call("/v2/trade/hosting/payment/splitpay/query", {
        "req_date": today, "req_seq_id": "DG-MERGE-SP-BAD", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-MERGE-P1",
    })
    require(bad_merge_sp["resp_code"] != "00000000", f"splitpay/query on merge_pay_flag=Y should be rejected: {bad_merge_sp}")
    bad_merge_rf = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "DG-MERGE-RF-BAD", "huifu_id": huifu_id,
        "ord_amt": "0.30", "org_req_date": today, "org_req_seq_id": "DG-MERGE-P1",
    })
    require(bad_merge_rf["resp_code"] != "00000000", f"parent-only merge refund should be rejected: {bad_merge_rf}")
    merge_rf = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "DG-MERGE-RF-OK", "huifu_id": huifu_id,
        "ord_amt": "0.30", "org_req_date": today, "org_req_seq_id": "DG-MERGE-P1",
        "sub_orders_request": json.dumps([{
            "sub_req_date": today, "sub_req_seq_id": "E2E-MRF-1",
            "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.30",
            "org_sub_req_date": today, "org_sub_hf_seq_id": merge_q_subs[0]["sub_hf_seq_id"],
        }]),
    })
    require(
        merge_rf["resp_code"] == "00000000" and "sub_orders_response" not in merge_rf,
        f"merge child refund sync receipt should omit sub_orders_response per contract: {merge_rf}",
    )
    merge_rfq_p = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "DG-MERGE-RFQ-1", "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": "DG-MERGE-RF-OK",
    })
    merge_rfq_p_subs = json.loads(merge_rfq_p["sub_orders_response"])
    require(merge_rfq_p["trans_stat"] == "P" and len(merge_rfq_p_subs) == 1 and merge_rfq_p_subs[0]["fund_freeze_stat"] == "UNFREEZE", f"merge queryRefundInfo P mismatch: {merge_rfq_p}")
    merge_rfq = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "DG-MERGE-RFQ-2", "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": "DG-MERGE-RF-OK",
    })
    merge_rf_subs = json.loads(merge_rfq["sub_orders_response"])
    require(merge_rfq["trans_stat"] == "S" and len(merge_rf_subs) == 1 and merge_rf_subs[0]["sub_ord_amt"] == "0.30" and merge_rf_subs[0]["fund_freeze_stat"] == "UNFREEZE", f"merge queryRefundInfo mismatch: {merge_rfq}")

    # Splitpay (pre_order_type=3, split_pay_flag=Y) -> child refund via org_hf_seq_id & org_party_order_id -> queryRefundInfo
    sp_pre = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "DG-HOST-SP-P3", "huifu_id": huifu_id,
        "trans_amt": "0.15", "goods_desc": "wechat splitpay", "pre_order_type": "3", "split_pay_flag": "Y",
        "miniapp_data": json.dumps({"need_scheme": "Y", "seq_id": "E2E-SP"}),
    })
    require(sp_pre["resp_code"] == "00000000", f"splitpay preorder failed: {sp_pre}")
    st, sp_confirm = http_json(
        f"{control_url}/__admin/hosting/success",
        method="POST",
        body={"req_seq_id": "DG-HOST-SP-P3", "pre_order_id": sp_pre["pre_order_id"]},
        headers=admin_headers,
    )
    require(st == 200 and sp_confirm.get("ok"), f"splitpay confirm failed: {sp_confirm}")
    sp_q = call("/v2/trade/hosting/payment/splitpay/query", {
        "req_date": today, "req_seq_id": "DG-HOST-SP-QRY", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-SP-P3",
    })
    require(sp_q["resp_code"] == "00000000" and sp_q["order_stat"] == "1", f"splitpay query failed: {sp_q}")
    sp_children = json.loads(sp_q["trans_list"])
    require(
        len(sp_children) == 2
        and sp_children[0]["trans_amt"] == "0.10"
        and sp_children[0]["ref_amt"] == "0.10"
        and sp_children[1]["trans_amt"] == "0.05"
        and sp_children[1]["ref_amt"] == "0.05",
        f"splitpay children mismatch: {sp_children}",
    )
    # Default 1.6.0 splitpay rejects parent-only org_req_seq_id and dual same-child locators before reservation, allowing retry on same req_seq_id with a single child locator
    sp_bad_parent = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "DG-SP-RF-0", "huifu_id": huifu_id,
        "ord_amt": sp_children[0]["trans_amt"], "org_req_date": today, "org_req_seq_id": "DG-HOST-SP-P3",
    })
    require(sp_bad_parent["resp_code"] == "LS200009" and "hf_seq_id" not in sp_bad_parent, f"splitpay parent-only htRefund expected LS200009: {sp_bad_parent}")
    sp_bad_dual = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "DG-SP-RF-0", "huifu_id": huifu_id,
        "ord_amt": sp_children[0]["trans_amt"], "org_req_date": today,
        "org_hf_seq_id": sp_children[0]["org_hf_seq_id"],
        "org_party_order_id": sp_children[0]["party_order_id"],
    })
    require(sp_bad_dual["resp_code"] == "LS200009" and "hf_seq_id" not in sp_bad_dual, f"splitpay dual same-child htRefund expected LS200009: {sp_bad_dual}")
    sp_rf0 = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "DG-SP-RF-0", "huifu_id": huifu_id,
        "ord_amt": sp_children[0]["trans_amt"], "org_req_date": today, "org_hf_seq_id": sp_children[0]["org_hf_seq_id"],
    })
    require(sp_rf0["resp_code"] == "00000000" and sp_rf0["org_hf_seq_id"] == sp_children[0]["org_hf_seq_id"], f"splitpay child 0 refund failed: {sp_rf0}")
    sp_rf1 = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "DG-SP-RF-1", "huifu_id": huifu_id,
        "ord_amt": sp_children[1]["trans_amt"], "org_req_date": today, "org_party_order_id": sp_children[1]["party_order_id"],
    })
    require(sp_rf1["resp_code"] == "00000000" and sp_rf1["org_hf_seq_id"] == sp_children[1]["org_hf_seq_id"], f"splitpay child 1 refund failed: {sp_rf1}")
    sp_q_pend = call("/v2/trade/hosting/payment/splitpay/query", {
        "req_date": today, "req_seq_id": "DG-HOST-SP-QRY-PEND", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-SP-P3",
    })
    sp_pend_children = json.loads(sp_q_pend["trans_list"])
    require(sp_q_pend["order_stat"] == "1" and all(c["ref_amt"] == "0.00" for c in sp_pend_children), f"pending splitpay ref_amt expected 0.00: {sp_q_pend}")
    sp_parent_pend = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "DG-HOST-SP-PQ-PEND", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-SP-P3",
    })
    require(sp_parent_pend["order_stat"] == "1" and sp_parent_pend["ref_amt"] == "0.00", f"pending splitpay queryorderinfo expected 1/0.00: {sp_parent_pend}")
    for rf_seq, child in (("DG-SP-RF-0", sp_children[0]), ("DG-SP-RF-1", sp_children[1])):
        call("/v2/trade/hosting/payment/queryRefundInfo", {
            "req_date": today, "req_seq_id": f"Q1-{rf_seq}", "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": rf_seq,
        })
        rf_done = call("/v2/trade/hosting/payment/queryRefundInfo", {
            "req_date": today, "req_seq_id": f"Q2-{rf_seq}", "huifu_id": huifu_id, "org_req_date": today, "org_req_seq_id": rf_seq,
        })
        require(rf_done["trans_stat"] == "S" and rf_done["org_party_order_id"] == child["party_order_id"], f"splitpay child queryRefundInfo mismatch: {rf_done} vs {child}")
    sp_q_after = call("/v2/trade/hosting/payment/splitpay/query", {
        "req_date": today, "req_seq_id": "DG-HOST-SP-QRY-AFTER", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "DG-HOST-SP-P3",
    })
    sp_after_children = json.loads(sp_q_after["trans_list"])
    require(sp_q_after["order_stat"] == "3" and all(c["ref_amt"] == "0.00" for c in sp_after_children), f"splitpay order_stat expected 3 and ref_amt=0.00 after full child refunds: {sp_q_after}")

    # 13. /v2/trade/check/filequery (FP -> S + loopback ZIP download: CSV for TRADE_BILL/SETTLE_BILL, real XLSX for SETTLE_FUND_BILL, RECON_EMPTY, RECON_FAILED)
    def parse_xlsx_rows(xlsx_bytes: bytes) -> tuple[str, list[list[str]]]:
        with zipfile.ZipFile(io.BytesIO(xlsx_bytes)) as xzf:
            require(xzf.testzip() is None, "SETTLE_FUND_BILL inner xlsx CRC failed")
            names_set = set(xzf.namelist())
            for req_part in (
                "[Content_Types].xml",
                "_rels/.rels",
                "xl/workbook.xml",
                "xl/_rels/workbook.xml.rels",
                "xl/styles.xml",
                "xl/worksheets/sheet1.xml",
            ):
                require(req_part in names_set, f"SETTLE_FUND_BILL xlsx missing {req_part}")
            ns = {"m": "http://schemas.openxmlformats.org/spreadsheetml/2006/main"}
            wb_root = ET.fromstring(xzf.read("xl/workbook.xml"))
            sheets = wb_root.findall("m:sheets/m:sheet", ns)
            require(len(sheets) == 1 and bool(sheets[0].attrib.get("name")), "SETTLE_FUND_BILL xlsx missing sheet")
            ws_root = ET.fromstring(xzf.read("xl/worksheets/sheet1.xml"))
            parsed_rows: list[list[str]] = []
            for row_el in ws_root.findall("m:sheetData/m:row", ns):
                vals = [
                    (cell.findtext("m:is/m:t", default="", namespaces=ns) or "")
                    for cell in row_el.findall("m:c", ns)
                ]
                parsed_rows.append(vals)
            return sheets[0].attrib["name"], parsed_rows

    for btype, slug, prefix in (("TRADE_BILL", "order", "DG-FQ"), ("SETTLE_BILL", "settle", "DG-FQ-ST")):
        fq1 = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": f"{prefix}-1", "huifu_id": huifu_id, "file_date": today, "bill_type": btype})
        require(isinstance(fq1.get("task_details"), list) and fq1["task_details"][0]["task_stat"] == "FP", f"{btype} filequery #1 expected FP: {fq1}")
        fq2 = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": f"{prefix}-2", "huifu_id": huifu_id, "file_date": today, "bill_type": btype})
        require(isinstance(fq2.get("task_details"), list) and fq2["task_details"][0]["task_stat"] == "S", f"{btype} filequery #2 expected S: {fq2}")
        td = fq2["task_details"][0]
        fd = fq2["file_details"][0]
        for k in ("huifu_id", "data_date", "file_id", "file_name", "bill_type", "task_start_time", "task_end_time", "download_url", "task_stat"):
            require(bool(td.get(k)), f"{btype} task_details[0] missing {k}: {td}")
        require(fd.get("huifu_id") == huifu_id and fd.get("file_name", "").endswith(".zip"), f"{btype} file_details[0] invalid: {fd}")
        with urllib.request.urlopen(td["download_url"], timeout=10) as zip_resp:
            zip_bytes = zip_resp.read()
            require(zip_resp.status == 200 and zip_resp.headers.get("Content-Type", "").startswith("application/zip"), f"{btype} download headers invalid")
        with zipfile.ZipFile(io.BytesIO(zip_bytes)) as zf:
            require(zf.testzip() is None, f"{btype} zip CRC failed")
            names = zf.namelist()
            want_member = f"{today}_{huifu_id}_{slug}_1.csv"
            require(names == [want_member], f"{btype} zip members {names} != [{want_member}]")
            csv_text = zf.read(want_member).decode("utf-8")
            csv_lines = [ln for ln in csv_text.splitlines() if ln.strip()]
            require(len(csv_lines) == 2 and btype in csv_lines[1] and huifu_id in csv_lines[1], f"{btype} CSV content mismatch: {csv_lines}")

    # SETTLE_FUND_BILL -> ZIP containing real OOXML <date>_<huifu_id>_settlefund.xlsx
    sf1 = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-SF-1", "huifu_id": huifu_id, "file_date": today, "bill_type": "SETTLE_FUND_BILL"})
    require(isinstance(sf1.get("task_details"), list) and sf1["task_details"][0]["task_stat"] == "FP", f"SETTLE_FUND_BILL #1 expected FP: {sf1}")
    sf2 = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-SF-2", "huifu_id": huifu_id, "file_date": today, "bill_type": "SETTLE_FUND_BILL"})
    require(isinstance(sf2.get("task_details"), list) and sf2["task_details"][0]["task_stat"] == "S", f"SETTLE_FUND_BILL #2 expected S: {sf2}")
    sf_td = sf2["task_details"][0]
    sf_fd = sf2["file_details"][0]
    require(sf_fd.get("huifu_id") == huifu_id and sf_fd.get("file_name") == f"{today}_{huifu_id}_SETTLE_FUND_BILL.zip", f"SETTLE_FUND_BILL file_details invalid: {sf_fd}")
    with urllib.request.urlopen(sf_td["download_url"], timeout=10) as sf_resp1:
        sf_zip1 = sf_resp1.read()
        require(sf_resp1.status == 200 and sf_resp1.headers.get("Content-Type", "").startswith("application/zip"), "SETTLE_FUND_BILL download headers invalid")
    with urllib.request.urlopen(sf_td["download_url"], timeout=10) as sf_resp2:
        sf_zip2 = sf_resp2.read()
    require(sf_zip1 == sf_zip2, "SETTLE_FUND_BILL repeated download bytes diverged")
    with zipfile.ZipFile(io.BytesIO(sf_zip1)) as zf:
        require(zf.testzip() is None, "SETTLE_FUND_BILL outer zip CRC failed")
        want_xlsx = f"{today}_{huifu_id}_settlefund.xlsx"
        require(zf.namelist() == [want_xlsx], f"SETTLE_FUND_BILL zip members {zf.namelist()} != [{want_xlsx}]")
        sf_sheet, sf_rows = parse_xlsx_rows(zf.read(want_xlsx))
        require(
            sf_sheet == "settlefund"
            and len(sf_rows) == 2
            and sf_rows[0] == ["huifu_id", "file_date", "bill_type", "synthetic", "total_count", "total_amount"]
            and sf_rows[1] == [huifu_id, today, "SETTLE_FUND_BILL", "true", "1", "0.01"],
            f"SETTLE_FUND_BILL xlsx content mismatch: sheet={sf_sheet} rows={sf_rows}",
        )

    yesterday = (datetime.now() - timedelta(days=1)).strftime("%Y%m%d")
    call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-SFE-1", "huifu_id": huifu_id, "file_date": yesterday, "bill_type": "SETTLE_FUND_BILL"}, scenario="RECON_EMPTY")
    sf_empty = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-SFE-2", "huifu_id": huifu_id, "file_date": yesterday, "bill_type": "SETTLE_FUND_BILL"}, scenario="RECON_EMPTY")
    require(sf_empty["task_details"][0]["task_stat"] == "S" and sf_empty["file_details"][0]["record_count"] == 0, f"SETTLE_FUND_BILL RECON_EMPTY mismatch: {sf_empty}")
    with urllib.request.urlopen(sf_empty["file_details"][0]["download_url"], timeout=10) as sfe_resp:
        sfe_blob = sfe_resp.read()
        require(sfe_resp.status == 200 and sfe_resp.headers.get("Content-Type", "").startswith("application/zip"), "SETTLE_FUND_BILL RECON_EMPTY expected ZIP")
    with zipfile.ZipFile(io.BytesIO(sfe_blob)) as zf:
        require(zf.testzip() is None and zf.namelist() == [f"{yesterday}_{huifu_id}_settlefund.xlsx"], f"SETTLE_FUND_BILL RECON_EMPTY members invalid: {zf.namelist()}")
        sfe_sheet, sfe_rows = parse_xlsx_rows(zf.read(zf.namelist()[0]))
        require(
            sfe_sheet == "settlefund"
            and sfe_rows == [["huifu_id", "file_date", "bill_type", "synthetic", "total_count", "total_amount"]],
            f"SETTLE_FUND_BILL RECON_EMPTY xlsx expected header only: {sfe_rows}",
        )

    call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-E1", "huifu_id": huifu_id, "file_date": yesterday, "bill_type": "MERGE_BILL"}, scenario="RECON_EMPTY")
    fq_empty = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-E2", "huifu_id": huifu_id, "file_date": yesterday, "bill_type": "MERGE_BILL"}, scenario="RECON_EMPTY")
    require(fq_empty["task_details"][0]["task_stat"] == "S" and fq_empty["file_details"][0]["record_count"] == 0, f"RECON_EMPTY mismatch: {fq_empty}")
    with urllib.request.urlopen(fq_empty["file_details"][0]["download_url"], timeout=10) as empty_zip:
        empty_blob = empty_zip.read()
        require(empty_zip.status == 200 and empty_zip.headers.get("Content-Type", "").startswith("application/zip"), "RECON_EMPTY expected ZIP response")
    with zipfile.ZipFile(io.BytesIO(empty_blob)) as zf:
        require(len(zf.namelist()) == 1 and zf.namelist()[0].endswith(".csv"), f"RECON_EMPTY zip members invalid: {zf.namelist()}")
        empty_lines = [ln for ln in zf.read(zf.namelist()[0]).decode("utf-8").splitlines() if ln.strip()]
        require(len(empty_lines) == 1, f"RECON_EMPTY CSV expected header only, got {empty_lines}")

    call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-F1", "huifu_id": huifu_id, "file_date": yesterday}, scenario="RECON_FAILED")
    fq_fail = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-F2", "huifu_id": huifu_id, "file_date": yesterday}, scenario="RECON_FAILED")
    require(fq_fail["task_details"][0]["task_stat"] == "F" and "file_details" not in fq_fail, f"RECON_FAILED mismatch: {fq_fail}")
    st_adv, adv_fail = http_json(f"{control_url}/__admin/clock/advance", method="POST", body={"seconds": 600}, headers=admin_headers)
    require(st_adv == 200 and adv_fail.get("ok"), f"clock advance 600s for RECON_FAILED failed: {adv_fail}")
    fq_fail3 = call("/v2/trade/check/filequery", {"req_date": today, "req_seq_id": "DG-FQ-F3", "huifu_id": huifu_id, "file_date": yesterday}, scenario="RECON_FAILED")
    require(
        fq_fail3["task_details"][0]["task_stat"] == "F"
        and "file_details" not in fq_fail3
        and fq_fail3["task_details"][0]["file_id"] == fq_fail["task_details"][0]["file_id"]
        and fq_fail3["task_details"][0]["task_start_time"] == fq_fail["task_details"][0]["task_start_time"]
        and fq_fail3["task_details"][0]["task_end_time"] == fq_fail["task_details"][0]["task_end_time"],
        f"RECON_FAILED terminal metadata drifted after +600s: {fq_fail} vs {fq_fail3}",
    )

    # v24 checks (R24-02..08) through normal signed gateway & control endpoints (require() active under python3 -O)
    other_huifu = "6666000100000002"
    # R24-04 + R24-02 + R24-08: A_JSAPI buyer admission, cross-merchant equal-amount tradeNO isolation & buyer_id attribution
    r24_bad_ajs = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-AJS-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "missing buyer",
    })
    require(r24_bad_ajs.get("resp_code") == "LS200007" and not r24_bad_ajs.get("hf_seq_id"), f"R24-04 missing buyer expected LS200007: {r24_bad_ajs}")
    r24_ajs_a = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-AJS-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "buyer A",
        "method_expand": json.dumps({"buyer_id": "2088000000000100"}),
    })
    r24_ajs_b = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-AJS-1", "req_date": today, "huifu_id": other_huifu,
        "trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "buyer B",
        "method_expand": json.dumps({"buyer_id": "2088000000000101"}),
    })
    require(r24_ajs_a.get("resp_code") == "00000100" and r24_ajs_b.get("resp_code") == "00000100", f"R24-04/02 A_JSAPI create failed: {r24_ajs_a} {r24_ajs_b}")
    tno_a = json.loads(r24_ajs_a["pay_info"]).get("tradeNO", "")
    tno_b = json.loads(r24_ajs_b["pay_info"]).get("tradeNO", "")
    require(bool(tno_a) and bool(tno_b) and tno_a != tno_b, f"R24-02 A_JSAPI tradeNO collided: {tno_a} vs {tno_b}")
    for h_i, hf_i, want_bid in ((huifu_id, r24_ajs_a["hf_seq_id"], "2088000000000100"), (other_huifu, r24_ajs_b["hf_seq_id"], "2088000000000101")):
        call("/v4/trade/payment/scanpay/query", {"huifu_id": h_i, "hf_seq_id": hf_i})
        qa = call("/v4/trade/payment/scanpay/query", {"huifu_id": h_i, "hf_seq_id": hf_i})
        qme = json.loads(qa["method_expand"])
        require(qa.get("trans_stat") == "S" and qme.get("buyer_id") == want_bid, f"R24-08 buyer_id mismatch: {qme} want {want_bid}")
    r24_logon = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-AJS-LOGON", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "logon only",
        "method_expand": json.dumps({"buyer_logon_id": "alice.e2e@example.invalid"}),
    })
    require(r24_logon.get("resp_code") == "00000100", f"R24-04 logon-only A_JSAPI failed: {r24_logon}")
    call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": r24_logon["hf_seq_id"]})
    q_logon = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": r24_logon["hf_seq_id"]})
    q_logon_me = json.loads(q_logon["method_expand"])
    require("buyer_id" not in q_logon_me and "***" in str(q_logon_me.get("buyer_logon_id", "")), f"R24-08 logon-only leaked buyer_id: {q_logon_me}")

    # R24-02 (NATIVE qr_code & T_JSAPI prepay_id) + R24-07 (WeChat attach + notify wx_response Object + openid/bank_type)
    r24_nat_a = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-NAT-SAME", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "nat A",
    })
    r24_nat_b = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-NAT-SAME", "req_date": today, "huifu_id": other_huifu,
        "trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "nat B",
    })
    require(r24_nat_a.get("qr_code") and r24_nat_b.get("qr_code") and r24_nat_a["qr_code"] != r24_nat_b["qr_code"], f"R24-02 A_NATIVE qr_code collided: {r24_nat_a} vs {r24_nat_b}")

    r24_wx_att = "V24-WX-ATT+业务/%2B"
    r24_wx_a = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-WX-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "wx A",
        "method_expand": json.dumps({"sub_appid": "wx-e2e-app", "sub_openid": "sub-e2e-1", "attach": r24_wx_att}),
        "notify_url": dg_notify_url,
    })
    r24_wx_b = call("/v4/trade/payment/create", {
        "req_seq_id": "V24-E2E-WX-1", "req_date": today, "huifu_id": other_huifu,
        "trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "wx B",
        "method_expand": json.dumps({"sub_appid": "wx-e2e-app", "sub_openid": "sub-e2e-1"}),
    })
    require(json.loads(r24_wx_a["pay_info"])["package"] != json.loads(r24_wx_b["pay_info"])["package"], "R24-02 T_JSAPI package collided across merchants")
    call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": r24_wx_a["hf_seq_id"]})
    r24_wx_q = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": r24_wx_a["hf_seq_id"]})
    r24_wx_qme = json.loads(r24_wx_q["method_expand"])
    require(r24_wx_qme.get("attach") == r24_wx_att and "auth_code" not in r24_wx_qme, f"R24-07 query method_expand mismatch: {r24_wx_qme}")
    st_rd, rd_res = http_json(f"{control_url}/__admin/deliver", method="POST", body={
        "channel": "notify", "entity_type": "payment", "kind": "aggregation",
        "huifu_id": huifu_id, "req_date": today, "req_seq_id": "V24-E2E-WX-1", "outcome": "success",
    }, headers=admin_headers)
    require(st_rd == 200 and rd_res.get("ok"), f"R24-07 admin redelivery failed: {st_rd} {rd_res}")
    if dg_lock is not None and dg_notifies is not None and dg_notify_url:
        with dg_lock:
            wx_ns = [n for n in dg_notifies if n.get("req_seq_id") == "V24-E2E-WX-1"]
        require(len(wx_ns) >= 2, f"R24-07 expected auto+redelivery notifies, got {len(wx_ns)}")
        for wn in wx_ns:
            wxr = wn.get("wx_response")
            require(
                isinstance(wxr, dict) and bool(wxr.get("openid")) and bool(wxr.get("bank_type")) and wxr.get("attach") == r24_wx_att,
                f"R24-07 notify wx_response invalid: {wxr}",
            )

    # R24-05 (channel_no requires pay_scene) + R24-06 (type1 hosting_data & type3 miniapp_data 2001->2000) + R24-03 (hosting wx/dy openid/bank_type/attach)
    r24_rt_bad = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V24-E2E-ROUTE", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "route", "pre_order_type": "3",
        "miniapp_data": json.dumps({"need_scheme": "N"}), "channel_no": "10000001",
    })
    require(r24_rt_bad.get("resp_code") == "LS200009" and not r24_rt_bad.get("pre_order_id"), f"R24-05 missing pay_scene expected LS200009: {r24_rt_bad}")
    h1_base = '{"project_id":"PJ","project_title":"T1"}'
    h1_2001 = h1_base[:-1] + " " * (2001 - len(h1_base)) + "}"
    h1_2000 = h1_base[:-1] + " " * (2000 - len(h1_base)) + "}"
    r24_h1_over = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V24-E2E-H1-SIZE", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "h1 size", "pre_order_type": "1",
        "hosting_data": h1_2001,
    })
    require(r24_h1_over.get("resp_code") == "LS200009" and not r24_h1_over.get("pre_order_id"), f"R24-06 hosting_data 2001 expected LS200009: {r24_h1_over}")
    r24_h1_ok = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V24-E2E-H1-SIZE", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "h1 size", "pre_order_type": "1",
        "trans_type": "T_JSAPI", "channel_no": "10000001", "pay_scene": "02",
        "hosting_data": json.dumps({"project_id": "PJ", "project_title": "T1", "request_type": "M"}),
        "wx_data": json.dumps({"sub_appid": "wx-h1-e2e", "attach": "H1-ATT+业务"}),
        "notify_url": dg_notify_url,
    })
    require(r24_h1_ok.get("resp_code") == "00000000", f"R24-05/06/03 type1 recovery failed: {r24_h1_ok}")
    r24_h1_2000_only = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V24-E2E-H1-2000", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "h1 2000", "pre_order_type": "1",
        "hosting_data": h1_2000,
    })
    require(r24_h1_2000_only.get("resp_code") == "00000000", f"R24-06 hosting_data 2000 failed: {r24_h1_2000_only}")
    st_cf_h1, _ = http_json(f"{control_url}/__merchant/hosting/confirm", method="POST", body={"pre_order_id": r24_h1_ok["pre_order_id"]}, headers=admin_headers)
    require(st_cf_h1 == 200, "R24-03 type1 confirm failed")
    q_h1 = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V24-H1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V24-E2E-H1-SIZE",
    })
    require(isinstance(q_h1.get("wx_response"), str), f"R24-03 type1 query wx_response must be str: {q_h1}")
    q_h1_wx = json.loads(q_h1["wx_response"])
    require(bool(q_h1_wx.get("openid")) and bool(q_h1_wx.get("bank_type")) and q_h1_wx.get("attach") == "H1-ATT+业务", f"R24-03 type1 query wx_response invalid: {q_h1_wx}")
    if dg_lock is not None and dg_notifies is not None and dg_notify_url:
        with dg_lock:
            h1_ns = [n for n in dg_notifies if n.get("req_seq_id") == "V24-E2E-H1-SIZE"]
            dy_ns = [n for n in dg_notifies if n.get("req_seq_id") == "DG-HOST-DY-APP"]
        require(len(h1_ns) >= 1 and isinstance(h1_ns[0].get("wx_response"), dict) and h1_ns[0]["wx_response"].get("attach") == "H1-ATT+业务" and bool(h1_ns[0]["wx_response"].get("openid")) and bool(h1_ns[0]["wx_response"].get("bank_type")), f"R24-03 type1 notify wx_response invalid: {h1_ns}")
        require(len(dy_ns) >= 1 and isinstance(dy_ns[0].get("dy_response"), str), f"R24-03 type4 dy_response must be str: {dy_ns}")
        dy_obj = json.loads(dy_ns[0]["dy_response"])
        require(bool(dy_obj.get("openid")) and bool(dy_obj.get("bank_type")) and dy_obj.get("sub_appid") == "DY-E2E-APP", f"R24-03 type4 dy_response fields invalid: {dy_obj}")

    # v25 DouGong checks: R25-01/02 outer 4-key & channel objects, R25-03 wx H5 scheme_code, R25-04 multi-select trans_type, R25-05 micropay device_ip, R25-06 partial installment, R25-07 closed/pending funds, R25-08 long buyer_logon_id
    v25_ali = call("/v4/trade/payment/create", {
        "req_seq_id": "V25-E2E-ALI-1", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "v25+100%中文",
        "method_expand": json.dumps({"buyer_id": "2088000000000101"}),
        "notify_url": dg_notify_url,
    })
    v25_ali_p = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": v25_ali["hf_seq_id"]})
    v25_ali_pme = json.loads(v25_ali_p["method_expand"])
    require(
        v25_ali_p.get("trans_stat") == "P"
        and "fund_bill_list" not in v25_ali_pme
        and v25_ali_pme.get("buyer_pay_amount") == "0.00",
        f"R25-07 Alipay P query fabricated paid funds: {v25_ali_p}",
    )
    v25_ali_s = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": v25_ali["hf_seq_id"]})
    require(v25_ali_s.get("trans_stat") == "S", f"R25-02 Alipay S query failed: {v25_ali_s}")
    if dg_lock is not None and dg_notifies is not None and dg_notify_url:
        with dg_lock:
            ali_ns = [n for n in dg_notifies if n.get("req_seq_id") == "V25-E2E-ALI-1"]
        require(len(ali_ns) >= 1 and isinstance(ali_ns[0].get("alipay_response"), dict), f"R25-02 notify alipay_response must be dict: {ali_ns}")

    # R25-03: two type3 need_scheme=Y preorders across merchants get distinct <=64 scheme_codes
    v25_m1 = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V25-E2E-MINI", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "mini1", "pre_order_type": "3",
        "miniapp_data": json.dumps({"need_scheme": "Y", "seq_id": "E2E-APP"}),
    })
    v25_m2 = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V25-E2E-MINI", "huifu_id": other_huifu,
        "trans_amt": "1.00", "goods_desc": "mini2", "pre_order_type": "3",
        "miniapp_data": json.dumps({"need_scheme": "Y", "seq_id": "E2E-APP"}),
    })
    sc1 = json.loads(v25_m1["miniapp_data"]).get("scheme_code", "")
    sc2 = json.loads(v25_m2["miniapp_data"]).get("scheme_code", "")
    require(sc1 and sc2 and sc1 != sc2 and len(sc1) <= 64 and len(sc2) <= 64, f"R25-03 scheme_code invalid: {sc1} vs {sc2}")

    # R25-04: multi-select hosting H5 trans_type picks member inside set
    v25_multi = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V25-E2E-MULTI", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "multi", "pre_order_type": "1",
        "trans_type": "T_JSAPI,U_JSAPI",
        "hosting_data": json.dumps({"project_id": "PJ", "project_title": "T1", "request_type": "M"}),
        "notify_url": dg_notify_url,
    })
    st_ms, _ = http_json(f"{control_url}/__admin/hosting/success", method="POST", body={"pre_order_id": v25_multi["pre_order_id"]}, headers=admin_headers)
    require(st_ms == 200, "R25-04 admin hosting success failed")
    q_ms = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V25-MULTI", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V25-E2E-MULTI",
    })
    require(q_ms.get("pay_type") in ("T_JSAPI", "U_JSAPI"), f"R25-04 pay_type outside set: {q_ms}")

    # R25-05 & R25-06 & R25-08 spot checks
    v25_dev_bad = call("/v4/trade/payment/create", {
        "req_seq_id": "V25-E2E-DEV", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "T_MICROPAY", "trans_amt": "1.00", "goods_desc": "no dev",
        "method_expand": json.dumps({"auth_code": "131000000000000099"}),
    })
    require(v25_dev_bad.get("resp_code") == "LS200008" and not v25_dev_bad.get("hf_seq_id"), f"R25-05 expected reject: {v25_dev_bad}")
    v25_inst_bad = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V25-E2E-INST", "huifu_id": huifu_id,
        "trans_amt": "10.00", "goods_desc": "inst", "pre_order_type": "1",
        "hosting_data": json.dumps({"project_id": "PJ", "project_title": "T1", "request_type": "M"}),
        "alipay_data": json.dumps({"fq_mer_discount_flag": "P"}),
    })
    require(v25_inst_bad.get("resp_code") == "LS200009" and not v25_inst_bad.get("pre_order_id"), f"R25-06 expected reject: {v25_inst_bad}")
    long_logon = "a@" + "b" * 40 + "." + "c" * 49 + ".invalid"
    v25_lg = call("/v4/trade/payment/create", {
        "req_seq_id": "V25-E2E-LOGON100", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "logon100",
        "method_expand": json.dumps({"buyer_logon_id": long_logon}),
    })
    call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": v25_lg["hf_seq_id"]})
    v25_lg_s = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": v25_lg["hf_seq_id"]})
    v25_lg_val = json.loads(v25_lg_s["method_expand"]).get("buyer_logon_id", "")
    require(bool(v25_lg_val) and len(v25_lg_val) <= 100 and v25_lg_val.replace("*", "") != long_logon, f"R25-08 long logon mask invalid: {v25_lg_val}")

    # v27 spot-checks: R27-01 declared splitpay wx cash_fee=0.34, R27-03 invalid request_type rejected, R27-04 unpaid delayed F unconfirm_amt=0.00
    v27_bad_scene = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V27-E2E-BAD-SCENE", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "bad scene", "pre_order_type": "1",
        "trans_type": "ONLINE_PAY_B2C,U_JSAPI",
        "hosting_data": json.dumps({"project_id": "PJ", "project_title": "T1", "request_type": "X"}),
    })
    require(v27_bad_scene.get("resp_code") == "LS200009" and not v27_bad_scene.get("pre_order_id"), f"R27-03 invalid request_type expected LS200009: {v27_bad_scene}")
    v27_split_pre = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V27-E2E-SPLIT", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "v27 split", "pre_order_type": "3", "split_pay_flag": "Y",
        "miniapp_data": json.dumps({"need_scheme": "Y", "seq_id": "V27-E2E"}),
        "notify_url": dg_notify_url,
    })
    require(v27_split_pre.get("resp_code") == "00000000" and v27_split_pre.get("pre_order_id"), f"R27-01 split preorder failed: {v27_split_pre}")
    st_sp_cf, _ = http_json(f"{control_url}/__merchant/hosting/confirm", method="POST", body={"pre_order_id": v27_split_pre["pre_order_id"]}, headers=admin_headers)
    require(st_sp_cf == 200, "R27-01 split confirm failed")
    v27_split_q = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V27-SPLIT", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V27-E2E-SPLIT",
    })
    v27_split_wx = json.loads(v27_split_q["wx_response"])
    require(v27_split_q.get("trans_stat") == "S" and v27_split_wx.get("cash_fee") == "0.34", f"R27-01 split query wx cash_fee mismatch: {v27_split_q}")
    if dg_lock is not None and dg_notifies is not None and dg_notify_url:
        with dg_lock:
            sp_ns = [n for n in dg_notifies if n.get("req_seq_id") == "V27-E2E-SPLIT"]
        require(len(sp_ns) >= 1 and json.loads(sp_ns[0]["wx_response"]).get("cash_fee") == "0.34", f"R27-01 split notify wx cash_fee mismatch: {sp_ns}")
    v27_delay_req = {
        "req_seq_id": "V27-E2E-DELAY-F", "req_date": today, "huifu_id": huifu_id,
        "trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "v27 delay unpaid",
        "delay_acct_flag": "Y", "method_expand": json.dumps({"sub_openid": "sub-open-v27"}),
    }
    v27_dc = call("/v4/trade/payment/create", v27_delay_req)
    require(v27_dc.get("unconfirm_amt") == "0.00", f"R27-04 initial delayed P unconfirm_amt mismatch: {v27_dc}")
    st_adv27, _ = http_json(f"{control_url}/__admin/clock/advance", method="POST", body={"seconds": 65}, headers=admin_headers)
    require(st_adv27 == 200, "R27-04 clock advance failed")
    call("/v2/trade/payment/scanpay/close", {
        "huifu_id": huifu_id, "req_date": today, "req_seq_id": "CLS-V27-DELAY-F",
        "org_req_date": today, "org_req_seq_id": "V27-E2E-DELAY-F",
    })
    for ci in range(2):
        call("/v2/trade/payment/scanpay/closequery", {
            "huifu_id": huifu_id, "req_date": today, "req_seq_id": f"CLQ-V27-{ci}",
            "org_req_date": today, "org_req_seq_id": "V27-E2E-DELAY-F",
        })
    v27_dq = call("/v4/trade/payment/scanpay/query", {"huifu_id": huifu_id, "hf_seq_id": v27_dc["hf_seq_id"]})
    v27_dr = call("/v4/trade/payment/create", v27_delay_req)
    require(
        v27_dq.get("trans_stat") == "F" and v27_dr.get("trans_stat") == "F"
        and v27_dq.get("unconfirm_amt") == "0.00" and v27_dr.get("unconfirm_amt") == "0.00",
        f"R27-04 delayed F unconfirm_amt mismatch: q={v27_dq} replay={v27_dr}",
    )

    # v28 spot-checks: R28-01 hosting U refund channel/no wx leak, R28-02 pending omits actual/finish, R28-03 merge sub unconfirm_amt
    v28_u_pre = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V28-E2E-U-PAY", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "v28 u swap", "pre_order_type": "1",
        "trans_type": "U_JSAPI,T_JSAPI",
        "hosting_data": json.dumps({"project_id": "PJ28", "project_title": "V28", "request_type": "M"}),
        "wx_data": json.dumps({"attach": "v28"}),
        "notify_url": dg_notify_url,
    })
    require(v28_u_pre.get("resp_code") == "00000000" and v28_u_pre.get("pre_order_id"), f"R28-01 preorder failed: {v28_u_pre}")
    st_u_cf, _ = http_json(f"{control_url}/__merchant/hosting/confirm", method="POST", body={"pre_order_id": v28_u_pre["pre_order_id"]}, headers=admin_headers)
    require(st_u_cf == 200, "R28-01 confirm failed")
    v28_u_pq = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V28-U-PAY", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-U-PAY",
    })
    require(v28_u_pq.get("trans_stat") == "S" and v28_u_pq.get("pay_type") == "U_JSAPI", f"R28-01 pay query mismatch: {v28_u_pq}")
    v28_u_rf = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "V28-E2E-U-REF", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-U-PAY", "ord_amt": "0.40", "notify_url": dg_notify_url,
    })
    require(
        v28_u_rf.get("pay_channel") == "U" and "wx_response" not in v28_u_rf and "unionpay_response" not in v28_u_rf,
        f"R28-01/02 U refund accept mismatch: {v28_u_rf}",
    )
    v28_u_qp = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "Q1-V28-U-REF", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-U-REF",
    })
    require(
        v28_u_qp.get("trans_stat") == "P" and v28_u_qp.get("pay_channel") == "U"
        and "actual_ref_amt" not in v28_u_qp and "trans_finish_time" not in v28_u_qp
        and "wx_response" not in v28_u_qp and "unionpay_response" not in v28_u_qp,
        f"R28-01/02 U refund P query mismatch: {v28_u_qp}",
    )
    v28_u_qs = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "Q2-V28-U-REF", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-U-REF",
    })
    require(
        v28_u_qs.get("trans_stat") == "S" and v28_u_qs.get("pay_channel") == "U"
        and v28_u_qs.get("actual_ref_amt") == "0.40" and len(str(v28_u_qs.get("trans_finish_time", ""))) == 14
        and "wx_response" not in v28_u_qs
        and json.loads(v28_u_qs.get("unionpay_response", "{}")).get("refund_status") == "SUCCESS",
        f"R28-01/02 U refund S query mismatch: {v28_u_qs}",
    )
    v28_m_pre = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V28-E2E-MERGE", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "v28 merge", "pre_order_type": "1",
        "hosting_data": json.dumps({"project_id": "PJ28", "project_title": "V28"}),
        "merge_pay_flag": "Y",
        "sub_orders_request": json.dumps([
            {"sub_req_seq_id": "V28-E2E-M-Y", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30", "delay_acct_flag": "Y"},
            {"sub_req_seq_id": "V28-E2E-M-N", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70", "delay_acct_flag": "N"},
        ]),
    })
    require(v28_m_pre.get("resp_code") == "00000000", f"R28-03 merge preorder failed: {v28_m_pre}")
    v28_m_qu = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V28-M-P", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-MERGE",
    })
    v28_m_u_subs = {s["sub_req_seq_id"]: s for s in json.loads(v28_m_qu["sub_orders_response"])}
    require(
        v28_m_u_subs["V28-E2E-M-Y"]["unconfirm_amt"] == "0.00" and v28_m_u_subs["V28-E2E-M-N"]["unconfirm_amt"] == "0.00",
        f"R28-03 unpaid merge unconfirm_amt mismatch: {v28_m_u_subs}",
    )
    st_m_cf, _ = http_json(f"{control_url}/__merchant/hosting/confirm", method="POST", body={"pre_order_id": v28_m_pre["pre_order_id"]}, headers=admin_headers)
    require(st_m_cf == 200, "R28-03 merge confirm failed")
    v28_m_qp = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V28-M-PAID", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-MERGE",
    })
    v28_m_p_subs = {s["sub_req_seq_id"]: s for s in json.loads(v28_m_qp["sub_orders_response"])}
    require(
        v28_m_qp.get("trans_stat") == "S" and v28_m_p_subs["V28-E2E-M-Y"]["unconfirm_amt"] == "0.30"
        and v28_m_p_subs["V28-E2E-M-N"]["unconfirm_amt"] == "0.00",
        f"R28-03 paid merge unconfirm_amt mismatch: {v28_m_qp}",
    )
    v28_m_rf = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "V28-E2E-M-RF1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-MERGE", "ord_amt": "0.10",
        "sub_orders_request": json.dumps([
            {"sub_req_date": today, "sub_req_seq_id": "V28-E2E-MRF1-Y", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.10", "org_sub_req_date": today, "org_sub_req_seq_id": "V28-E2E-M-Y"},
        ]),
    })
    require(v28_m_rf.get("resp_code") == "00000000", f"R28-03 merge refund failed: {v28_m_rf}")
    v28_m_rq1 = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "Q1-V28-M-RF1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-M-RF1",
    })
    v28_m_rq1_sub = json.loads(v28_m_rq1["sub_orders_response"])[0]
    require(
        "sub_actual_ref_amt" not in v28_m_rq1_sub and "sub_total_ref_amt" not in v28_m_rq1_sub
        and "sub_org_fee_amt" not in v28_m_rq1_sub,
        f"R28-02/R29-02 merge P sub must omit actual/zero total/zero sub_org_fee_amt: {v28_m_rq1_sub}",
    )
    v28_m_rq2 = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "Q2-V28-M-RF1", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-M-RF1",
    })
    v28_m_rq2_sub = json.loads(v28_m_rq2["sub_orders_response"])[0]
    require(
        v28_m_rq2.get("trans_stat") == "S" and "sub_org_fee_amt" not in v28_m_rq2_sub
        and v28_m_rq2_sub.get("sub_actual_ref_amt") == "0.10",
        f"R29-02 merge S sub must omit ungrounded sub_org_fee_amt: {v28_m_rq2_sub}",
    )
    v28_m_qs = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V28-M-S", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V28-E2E-MERGE",
    })
    v28_m_s_subs = {s["sub_req_seq_id"]: s for s in json.loads(v28_m_qs["sub_orders_response"])}
    require(
        v28_m_s_subs["V28-E2E-M-Y"]["unconfirm_amt"] == "0.20" and v28_m_qs.get("ref_amt") == "0.90",
        f"R28-03 merge post-refund unconfirm_amt mismatch: {v28_m_qs}",
    )

    # v29 regression (R29-01): ordinary U_JSAPI 1.00 without wx_data refunded via compat splitpay/query demo T child
    v29_u_pre = call("/v2/trade/hosting/payment/preorder", {
        "req_date": today, "req_seq_id": "V29-E2E-U-ORD", "huifu_id": huifu_id,
        "trans_amt": "1.00", "goods_desc": "v29 ordinary U", "pre_order_type": "1",
        "trans_type": "U_JSAPI",
        "hosting_data": json.dumps({"project_id": "PJ29", "project_title": "V29", "request_type": "M"}),
    })
    require(v29_u_pre.get("resp_code") == "00000000", f"R29-01 preorder failed: {v29_u_pre}")
    st_29_cf, _ = http_json(f"{control_url}/__merchant/hosting/confirm", method="POST", body={"pre_order_id": v29_u_pre["pre_order_id"]}, headers=admin_headers)
    require(st_29_cf == 200, "R29-01 confirm failed")
    v29_u_paid = call("/v2/trade/hosting/payment/queryorderinfo", {
        "req_date": today, "req_seq_id": "Q-V29-U-PAID", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V29-E2E-U-ORD",
    })
    v29_u_sp = call("/v2/trade/hosting/payment/splitpay/query", {
        "req_date": today, "req_seq_id": "Q-V29-U-SP", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V29-E2E-U-ORD",
    })
    v29_t_demo = next(c for c in json.loads(v29_u_sp["trans_list"]) if c["pay_type"] == "T_MINIAPP")
    v29_u_rf = call("/v2/trade/hosting/payment/htRefund", {
        "req_date": today, "req_seq_id": "V29-E2E-U-RF", "huifu_id": huifu_id,
        "org_req_date": today, "org_hf_seq_id": v29_t_demo["org_hf_seq_id"], "ord_amt": "0.34",
    })
    require(
        v29_u_rf.get("resp_code") == "00000000" and v29_u_rf.get("pay_channel") == "U"
        and v29_u_rf.get("org_hf_seq_id") == v29_u_paid.get("org_hf_seq_id")
        and v29_u_rf.get("fee_amt") == "0.00" and "wx_response" not in v29_u_rf,
        f"R29-01 ordinary U demo T child accept mismatch: {v29_u_rf}",
    )
    v29_u_qp = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "Q1-V29-U-RF", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V29-E2E-U-RF",
    })
    v29_u_qs = call("/v2/trade/hosting/payment/queryRefundInfo", {
        "req_date": today, "req_seq_id": "Q2-V29-U-RF", "huifu_id": huifu_id,
        "org_req_date": today, "org_req_seq_id": "V29-E2E-U-RF",
    })
    require(
        v29_u_qp.get("trans_stat") == "P" and v29_u_qp.get("pay_channel") == "U" and "wx_response" not in v29_u_qp
        and v29_u_qs.get("trans_stat") == "S" and v29_u_qs.get("pay_channel") == "U"
        and v29_u_qs.get("fee_amt") == "0.00" and v29_u_qs.get("actual_ref_amt") == "0.34"
        and v29_u_qs.get("org_party_order_id") == v29_u_paid.get("party_order_id")
        and "wx_response" not in v29_u_qs
        and json.loads(v29_u_qs.get("unionpay_response", "{}")).get("refund_status") == "SUCCESS",
        f"R29-01 ordinary U demo T child full-row query mismatch: P={v29_u_qp} S={v29_u_qs}",
    )

    return [
        "/v4/trade/payment/create",
        "/v4/trade/payment/scanpay/query",
        "/v2/trade/payment/scanpay/close",
        "/v2/trade/payment/scanpay/closequery",
        "/v4/trade/payment/scanpay/refund",
        "/v4/trade/payment/scanpay/refundquery",
        "/v2/trade/hosting/payment/preorder",
        "/v2/trade/hosting/payment/queryorderinfo",
        "/v2/trade/hosting/payment/close",
        "/v2/trade/hosting/payment/htRefund",
        "/v2/trade/hosting/payment/queryRefundInfo",
        "/v2/trade/hosting/payment/splitpay/query",
        "/v2/trade/check/filequery",
    ]


def verify_v24_subscription_end_date(
    control_url: str,
    gateway_tls_url: str,
    ca_cert_path: str,
    admin_headers: dict,
    sys_id: str,
    merchant_priv_pem: str,
    gateway_pub_pem: str,
    project_no: str,
    template_id: str,
    received_lock: threading.Lock,
    received_notifies: list[dict],
) -> None:
    ctx = ssl.create_default_context(cafile=ca_cert_path)
    tls_netloc = urllib.parse.urlsplit(gateway_tls_url).netloc
    config = ConfigUtil(
        appId=sys_id,
        PRI_KEY=merchant_priv_pem,
        SYS_PUB_KEY=gateway_pub_pem,
        projectNo=project_no,
        templateId=template_id,
        huifuId=sys_id,
        host=tls_netloc,
    )
    client = SubscriptionClientUtil(config, HttpUtil(config.base_url(), context=ctx))

    st_now, now_res = http_json(f"{control_url}/__admin/clock/advance", method="POST", body={"seconds": 1}, headers=admin_headers)
    require(st_now == 200 and now_res.get("ok") and now_res.get("now"), f"R24-01 clock probe failed: {st_now} {now_res}")
    cur_local = datetime.fromisoformat(str(now_res["now"]).replace("Z", "+00:00")).astimezone()
    cur_day = cur_local.strftime("%Y%m%d")

    open_r = client.open_subscription(
        {
            "req_seq_id": "V24-E2E-END-OPEN",
            "req_date": cur_day,
            "project_no": project_no,
            "template_id": template_id,
            "multi_period_name": "V24截止日校验",
            "bind_card_method": "2",
            "bill_nos": "V24-END-B1",
            "card_name": "测试截止",
            "bank_id": "ICBC",
        },
        {"cert_no_rsa": "110101199001011234", "mobile_no_rsa": "13800138000"},
    )
    require(open_r.get("resp_code") == "00000000", f"R24-01 open failed: {open_r}")
    mp_no = open_r["multi_period_no"]
    st_b, bind_r = http_json(f"{control_url}/__admin/subscription/bind", method="POST", body={"multi_period_no": mp_no}, headers=admin_headers)
    require(st_b == 200 and bind_r.get("ok"), f"R24-01 bind failed: {st_b} {bind_r}")
    sms_r = client.record_sms(
        {
            "req_seq_id": "V24-E2E-END-SMS",
            "req_date": cur_day,
            "bill_no": "V24-END-B1",
            "send_time": cur_day + "120000",
            "sms_notification_type": "1",
            "status": "S",
            "msg_body": "扣款通知",
        },
        successful_receipt_id="SMS-RECEIPT-V24-END-B1",
        sensitive={"user_mobile_rsa": "13800138000"},
    )
    require(sms_r.get("resp_code") == "00000000", f"R24-01 sms failed: {sms_r}")
    mp_q = client.query_multiperiod({"req_seq_id": "V24-E2E-END-QMP", "req_date": cur_day, "multi_period_no": mp_no})
    details = mp_q.get("multi_period_info_details", [])
    require(isinstance(details, list) and len(details) == 1 and details[0].get("bill_end_date"), f"R24-01 multiperiod query missing bill_end_date: {mp_q}")
    bill_end_date = str(details[0]["bill_end_date"])

    # Initial partial 1.00 within window
    st_d1, d1_r = http_json(f"{control_url}/__admin/subscription/deliver", method="POST", body={
        "msg_type": "AutomaticDeduction", "bill_no": "V24-END-B1", "amount": "1.00", "req_seq_id": "V24-E2E-DED-1",
    }, headers=admin_headers)
    require(st_d1 == 200 and d1_r.get("ok"), f"R24-01 initial partial deduction failed: {st_d1} {d1_r}")

    # Advance to bill_end_date (inclusive): new partial 2.00 MUST succeed!
    target_end = datetime.strptime(bill_end_date, "%Y%m%d").replace(hour=12, tzinfo=cur_local.tzinfo)
    delta_end = max(1, int((target_end - cur_local).total_seconds()))
    st_a1, a1_r = http_json(f"{control_url}/__admin/clock/advance", method="POST", body={"seconds": delta_end}, headers=admin_headers)
    require(st_a1 == 200 and a1_r.get("ok"), f"R24-01 advance to bill_end_date failed: {st_a1} {a1_r}")
    st_d2, d2_r = http_json(f"{control_url}/__admin/subscription/deliver", method="POST", body={
        "msg_type": "AutomaticDeduction", "bill_no": "V24-END-B1", "amount": "2.00", "req_seq_id": "V24-E2E-DED-ONEND",
    }, headers=admin_headers)
    require(st_d2 == 200 and d2_r.get("ok"), f"R24-01 deduction on bill_end_date failed: {st_d2} {d2_r}")

    # Advance +1 day past bill_end_date: replay old 1.00 succeeds; new 7.00 & 0.01 MUST fail 400 with zero mutation!
    st_a2, a2_r = http_json(f"{control_url}/__admin/clock/advance", method="POST", body={"seconds": 86400}, headers=admin_headers)
    require(st_a2 == 200 and a2_r.get("ok"), f"R24-01 advance past bill_end_date failed: {st_a2} {a2_r}")
    st_rep, rep_r = http_json(f"{control_url}/__admin/subscription/deliver", method="POST", body={
        "msg_type": "AutomaticDeduction", "bill_no": "V24-END-B1", "amount": "1.00", "req_seq_id": "V24-E2E-DED-1", "duplicate": True,
    }, headers=admin_headers)
    require(st_rep == 200 and rep_r.get("ok"), f"R24-01 cross-day replay of old deduction failed: {st_rep} {rep_r}")

    with received_lock:
        before_late = len(received_notifies)
    for late_amt in ("7.00", "0.01"):
        require_http_error(
            lambda amt=late_amt: http_json(f"{control_url}/__admin/subscription/deliver", method="POST", body={
                "msg_type": "AutomaticDeduction", "bill_no": "V24-END-B1", "amount": amt, "req_seq_id": "V24-E2E-DED-LATE",
            }, headers=admin_headers),
            400,
            f"R24-01 new deduction {late_amt} after bill_end_date",
        )
    with received_lock:
        after_late = len(received_notifies)
    require(after_late == before_late, f"R24-01 rejected late deduction sent notification: {before_late} -> {after_late}")
    # R27-02 spot check: duplicate=true with unknown req_seq_id MUST reject 400 without changing bill ledger
    require_http_error(
        lambda: http_json(
            f"{control_url}/__admin/subscription/deliver",
            method="POST",
            body={"msg_type": "AutomaticDeduction", "bill_no": "V24-END-B1", "req_seq_id": "V27-E2E-UNKNOWN", "amount": "0.50", "duplicate": True},
            headers=admin_headers,
        ),
        400,
        "R27-02 duplicate=true unknown deduction must fail 400",
    )
    qb_after = client.query_bill({"req_seq_id": "V24-E2E-END-QB", "req_date": cur_day, "bill_no": "V24-END-B1"})
    require(
        qb_after.get("status") == "PORTION_CHARGE"
        and qb_after.get("charge_amt") == "3.00"
        and qb_after.get("wait_charge_amt") == "7.00",
        f"R24-01 rejected late deduction mutated bill state: {qb_after}",
    )

    # R28-04 spot check: background InPreRefund & IcsAutoRefund normalize "0.3" to "0.30" in notify & refund/query
    for msg_type, seq, hf_key, hf_val, amt_key in (
        ("InPreRefund", "V28-E2E-INPRE-1DEC", "hf_seq_id", "HF-V28-INPRE-1DEC", "pay_amt"),
        ("IcsAutoRefund", "V28-E2E-ICS-1DEC", "hf_req_id", "HF-V28-ICS-1DEC", "ord_amt"),
    ):
        st_rf, rf_res = http_json(
            f"{control_url}/__admin/subscription/deliver",
            method="POST",
            body={
                "msg_type": msg_type,
                "bill_no": "V24-END-B1",
                "req_seq_id": seq,
                hf_key: hf_val,
                "amount": "0.3",
            },
            headers=admin_headers,
        )
        require(st_rf == 200 and rf_res.get("ok"), f"R28-04 {msg_type} 0.3 deliver failed: {st_rf} {rf_res}")
        rq = client.query_refund({"req_seq_id": "Q-" + seq, "req_date": cur_day, "refund_seq_id": seq})
        require(
            rq.get("trans_stat") == "S" and rq.get("refund_amt") == "0.30",
            f"R28-04 {msg_type} refund/query must return 0.30: {rq}",
        )
        with received_lock:
            matched = [n for n in received_notifies if n.get("req_seq_id") == seq]
        require(
            len(matched) >= 1 and matched[-1].get(amt_key) == "0.30",
            f"R28-04 {msg_type} notify {amt_key} must be 0.30: {matched}",
        )


def main() -> int:
    parser = argparse.ArgumentParser(description="Verify subscription 9+5, local HTTPS CA, and DouGong 13 1.6.0 endpoints.")
    executable = parser.add_mutually_exclusive_group()
    executable.add_argument("--go-bin", help="Path to go >= 1.22 binary")
    executable.add_argument("--sandbox-bin", type=Path, help="Test an already-built local sandbox executable")
    parser.add_argument("--keep-temp", action="store_true", help="Preserve temporary sandbox workspace")
    args = parser.parse_args()

    tmp_root = Path(tempfile.mkdtemp(prefix="hf-sub-e2e-"))
    binary_name = "hf-payment-local-sandbox.exe" if os.name == "nt" else "hf-payment-local-sandbox"
    bin_path = args.sandbox_bin.resolve() if args.sandbox_bin else tmp_root / binary_name
    data_dir = tmp_root / "data"
    report_dir = tmp_root / "report"
    data_dir.mkdir()
    report_dir.mkdir()

    proc = None
    notify_server = None
    try:
        if args.sandbox_bin is None:
            subprocess.run([args.go_bin or find_go_binary(), "build", "-o", str(bin_path), "."], cwd=SANDBOX_DIR, check=True)

        proc = subprocess.Popen(
            [
                str(bin_path),
                "serve",
                "--control-port",
                "0",
                "--gateway-port",
                "0",
                "--gateway-tls-port",
                "0",
                "--credential-profile",
                "official-demo",
                "--print-json",
                "--data-dir",
                str(data_dir),
                "--report-dir",
                str(report_dir),
            ],
            cwd=SANDBOX_DIR,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
        )
        ready_line = proc.stdout.readline().strip()
        if not ready_line:
            stderr_out = proc.stderr.read() if proc.stderr else ""
            raise RuntimeError(f"sandbox failed to emit ready JSON: {stderr_out}")
        ready = json.loads(ready_line)
        control_url = ready["control_url"]
        gateway_http_url = ready["gateway_url"]
        gateway_tls_url = ready["gateway_tls_url"]
        ca_cert_path = ready["gateway_ca_cert"]
        admin_token = ready["admin_token"]
        csrf_token = ready["csrf_token"]

        exp = subprocess.run(
            [
                str(bin_path),
                "credentials",
                "export",
                "--credential-profile",
                "official-demo",
                "--allow-private-export",
                "--data-dir",
                str(data_dir),
                "--format",
                "json",
            ],
            cwd=SANDBOX_DIR,
            capture_output=True,
            text=True,
            check=True,
        )
        creds = json.loads(exp.stdout)
        sys_id = creds["sys_id"]
        product_id = creds["product_id"]
        merchant_priv = creds["merchant_private_key"]
        gateway_pub = creds["merchant_public_key"]
        project_no = "PJ2026E2E"
        template_id = "TPL2026E2E"
        today = datetime.now().strftime("%Y%m%d")

        # Configure environment for unmodified common_asyn_demo.py & SSL verification
        os.environ["SYS_PUB_KEY"] = gateway_pub
        os.environ["projectNo"] = project_no
        os.environ["huifuId"] = ""
        os.environ["SSL_CERT_FILE"] = ca_cert_path

        received_lock = threading.Lock()
        received_notifies: list[dict] = []
        raw_deliveries: list[tuple[str, str]] = []
        dg_lock = threading.Lock()
        dg_notifies: list[dict] = []
        dg_pub_obj = legacy_crypto.public_key(gateway_pub)

        class NotifyHandler(BaseHTTPRequestHandler):
            def do_POST(self):  # noqa: N802
                length = int(self.headers.get("Content-Length", "0"))
                raw_body = self.rfile.read(length).decode("utf-8")
                parsed = urllib.parse.parse_qs(raw_body, keep_blank_values=True)
                form = {k: v[0] if v else "" for k, v in parsed.items()}

                if self.path == "/dg/notify":
                    resp_raw = form.get("resp_data", "")
                    sign_val = form.get("sign", "")
                    if not legacy_crypto.verify(resp_raw, sign_val, dg_pub_obj):
                        self.send_response(400)
                        self.end_headers()
                        self.wfile.write(b"invalid dougong notify sign")
                        return
                    payload = json.loads(resp_raw)
                    # R25-01: aggregation payment notifications MUST carry outer resp_code=00000000 and non-empty resp_desc
                    if payload.get("out_ord_id") and not payload.get("pre_order_id") and not payload.get("close_stat") and payload.get("trans_type") != "TRANS_REFUND":
                        if form.get("resp_code") != "00000000" or not form.get("resp_desc", "").strip():
                            self.send_response(422)
                            self.end_headers()
                            self.wfile.write(b"missing aggregation outer envelope")
                            return
                    with dg_lock:
                        dg_notifies.append(payload)
                    ack = "RECV_ORD_ID_" + str(payload.get("req_seq_id", ""))
                    self.send_response(200)
                    self.send_header("Content-Type", "text/plain; charset=utf-8")
                    self.end_headers()
                    self.wfile.write(ack.encode("utf-8"))
                    return

                def on_business(data: dict) -> bool:
                    with received_lock:
                        received_notifies.append(data)
                        raw_deliveries.append((form.get("resp_data", ""), form.get("sign", "")))
                    return True

                try:
                    ack = process_asyn_result(form, on_business)
                except Exception as exc:  # pragma: no cover - surfaced in test assertion
                    self.send_response(400)
                    self.end_headers()
                    self.wfile.write(str(exc).encode("utf-8"))
                    return
                expected_ack = "RECV_ORD_ID_" + hashlib.sha256(form["resp_data"].encode("utf-8")).hexdigest()
                if ack != expected_ack:
                    self.send_response(500)
                    self.end_headers()
                    return
                self.send_response(200)
                self.send_header("Content-Type", "text/plain; charset=utf-8")
                self.end_headers()
                self.wfile.write(ack.encode("utf-8"))

            def log_message(self, format, *args):
                return

        notify_server = ThreadingHTTPServer(("127.0.0.1", 0), NotifyHandler)
        notify_port = notify_server.server_port
        threading.Thread(target=notify_server.serve_forever, daemon=True).start()
        notify_url = f"http://127.0.0.1:{notify_port}/kac/notify"
        dg_notify_url = f"http://127.0.0.1:{notify_port}/dg/notify"

        admin_headers = {
            "Authorization": f"Bearer {admin_token}",
            "X-Huifu-Sandbox-CSRF": csrf_token,
        }
        status, cfg_res = http_json(
            f"{control_url}/__admin/subscription/notify-target",
            method="POST",
            body={"target": notify_url},
            headers=admin_headers,
        )
        require(status == 200 and cfg_res.get("ok"), f"notify-target config failed: {cfg_res}")

        all_types, _ = verify_subscription_lifecycle(
            control_url, gateway_tls_url, ca_cert_path, admin_headers,
            sys_id, merchant_priv, gateway_pub, project_no, template_id, today,
            received_lock, received_notifies, raw_deliveries,
        )

        dougong_13 = verify_all_13_dougong_endpoints(
            control_url, gateway_http_url, admin_headers,
            sys_id, product_id, merchant_priv, gateway_pub, today,
            dg_notify_url=dg_notify_url, dg_lock=dg_lock, dg_notifies=dg_notifies,
        )

        verify_v24_subscription_end_date(
            control_url, gateway_tls_url, ca_cert_path, admin_headers,
            sys_id, merchant_priv, gateway_pub, project_no, template_id,
            received_lock, received_notifies,
        )

        http_json(f"{control_url}/__admin/shutdown", method="POST", body={}, headers=admin_headers)
        require(proc.wait(timeout=10) == 0, "sandbox exited with a report or shutdown error")
        proc = None

        # Verify sandbox report/notify-attempts.json recorded delivered status + matching ACK & sha256
        attempts_path = report_dir / "notify-attempts.json"
        require(attempts_path.is_file(), f"missing report/notify-attempts.json at {attempts_path}")
        attempts_doc = json.loads(attempts_path.read_text(encoding="utf-8"))
        deliveries_list = attempts_doc.get("deliveries", []) if isinstance(attempts_doc, dict) else attempts_doc
        kac_deliveries = [d for d in deliveries_list if "/kac/notify" in str(d.get("target_redacted", ""))]
        dg_deliveries = [d for d in deliveries_list if "/dg/notify" in str(d.get("target_redacted", ""))]
        require(len(kac_deliveries) >= 5, f"expected >=5 KAC delivery records in notify-attempts.json, got {len(kac_deliveries)}")
        for d in kac_deliveries:
            require(d.get("status") == "delivered", f"delivery not delivered: {d}")
            sha_hex = str(d.get("resp_data_sha256", "")).removeprefix("sha256:")
            require(len(sha_hex) == 64 and d.get("ack_body") == f"RECV_ORD_ID_{sha_hex}", f"delivery ACK/sha mismatch: {d}")
        require(len(dg_deliveries) >= 2, f"expected >=2 DouGong delivery records in notify-attempts.json, got {len(dg_deliveries)}")
        for d in dg_deliveries:
            require(d.get("status") == "delivered" and d.get("ack_body") == d.get("expected_ack"), f"DouGong delivery mismatch: {d}")

        events_path = report_dir / "events.ndjson"
        require(events_path.is_file(), f"missing report/events.ndjson at {events_path}")
        require("D08_simulated_without_sms" in events_path.read_text(encoding="utf-8"), "events.ndjson missing D08_simulated_without_sms marker")

        final_state_path = report_dir / "final-state.json"
        require(final_state_path.is_file(), f"missing report/final-state.json at {final_state_path}")
        final_state = json.loads(final_state_path.read_text(encoding="utf-8"))
        paid_key = f"aggregation|6666000100000001|{today}|DG-AGG-PAID-1"
        paid_rec = final_state.get("payments", {}).get(paid_key)
        require(
            paid_rec is not None
            and paid_rec.get("refundable_amount") == "0.75"
            and paid_rec.get("refundable_amount_fen") == 75
            and paid_rec.get("settled_refundable_amount_fen") == 75
            and paid_rec.get("pending_refund_amount_fen") == 0
            and paid_rec.get("refunded_amount_fen") == 25,
            f"v15 final-state.json payment balance mismatch: {paid_rec}",
        )

        print(json.dumps({
            "ok": True,
            "gateway_https_url": gateway_tls_url,
            "gateway_http_url": gateway_http_url,
            "ca_cert_verified": True,
            "apis_verified": 9,
            "notify_types_verified": all_types,
            "dougong_160_verified_count": len(dougong_13),
            "dougong_160_endpoints": dougong_13,
            "report_deliveries_verified": len(kac_deliveries),
        }, ensure_ascii=False, indent=2))
        return 0
    finally:
        if notify_server is not None:
            notify_server.shutdown()
            notify_server.server_close()
        if proc is not None and proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
        if not args.keep_temp:
            shutil.rmtree(tmp_root, ignore_errors=True)


if __name__ == "__main__":
    raise SystemExit(main())

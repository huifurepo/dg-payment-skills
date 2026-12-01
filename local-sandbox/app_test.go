package main

import (
	"archive/zip"
	"bytes"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

const r4ContractAssetsSHA256 = "0be7dc6263dcbbb8a1f48df6a472dd1a1fb612ba63444d1ec909eaa019862c16"

func TestR4ContractAssetsStayFrozen(t *testing.T) {
	root := filepath.Join("contracts", "huifu-pay-integration-1.3.0-r4")
	var files []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	hash := sha256.New()
	for _, path := range files {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(body)
		fmt.Fprintf(hash, "%s\n%x\n", filepath.ToSlash(rel), sum)
	}
	if got := fmt.Sprintf("%x", hash.Sum(nil)); got != r4ContractAssetsSHA256 {
		t.Fatalf("r4 contract assets changed: got %s want %s", got, r4ContractAssetsSHA256)
	}
}

func TestFrozenReferenceEvidenceUsesVersionedReportContract(t *testing.T) {
	if appVersion != "1.0.1" {
		t.Fatalf("frozen reference evidence requires app version 1.0.1, got %s", appVersion)
	}
	if reportSchema != "1.8" {
		t.Fatalf("frozen reference evidence requires report schema 1.8, got %s", reportSchema)
	}
	bundle, err := loadContractBundle()
	if err != nil {
		t.Fatal(err)
	}
	check := referenceDigestCheck(bundle)
	if check.Status != "frozen_snapshot" || check.Checked != len(bundle.ReferenceDigests.Files) || len(check.Problems) != 0 {
		t.Fatalf("unexpected frozen reference evidence: %+v", check)
	}
}

func TestContractCoverageIsBoundToFrozenSkillVersion(t *testing.T) {
	bundle, err := loadContractBundle()
	if err != nil {
		t.Fatal(err)
	}
	problems := validateContractBundle(bundle)
	if len(problems) > 0 {
		t.Fatalf("contract bundle has problems: %v", problems)
	}
	if bundle.References.SourceSkillVersion != skillVersion {
		t.Fatalf("reference coverage source version = %s, want frozen %s", bundle.References.SourceSkillVersion, skillVersion)
	}
	if bundle.ReferenceDigests.SourceSkillVersion != skillVersion {
		t.Fatalf("reference digest source version = %s, want frozen %s", bundle.ReferenceDigests.SourceSkillVersion, skillVersion)
	}
}

func TestSDKSortedJSONCanonicalization(t *testing.T) {
	data := map[string]any{
		"req_seq_id":    "REQ-SDK-001",
		"huifu_id":      "6666000100000001",
		"trade_type":    "A_NATIVE",
		"trans_amt":     "0.01",
		"goods_desc":    "测试/desc <tag>&value",
		"method_expand": `{"b":"2","a":"1"}`,
		"notify_url":    "http://127.0.0.1:18080/notify?a=1&b=2",
	}
	canonical, err := canonicalData(data)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"goods_desc":"测试/desc <tag>&value","huifu_id":"6666000100000001","method_expand":"{\"b\":\"2\",\"a\":\"1\"}","notify_url":"http://127.0.0.1:18080/notify?a=1&b=2","req_seq_id":"REQ-SDK-001","trade_type":"A_NATIVE","trans_amt":"0.01"}`
	if canonical != want {
		t.Fatalf("canonical data mismatch\ngot:  %s\nwant: %s", canonical, want)
	}

	app := newTestApp(t)
	signature, err := signData(data, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyData(data, signature, app.creds.MerchantPublic); err != nil {
		t.Fatalf("signature should verify over SDK sorted JSON canonical data: %v", err)
	}
}

func TestGatewayCoreEndpoints(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	control := app.controlHandler()

	createData := map[string]any{
		"req_seq_id": "REQ1001",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "local sandbox test",
	}
	createResp := postGateway(t, app, handler, "/v4/trade/payment/create", createData)
	assertDataCode(t, app, createResp, "00000100")
	assertNoTopLevelRespCode(t, createResp)
	hfSeqID := stringValue(createResp.Data["hf_seq_id"])
	if hfSeqID == "" || stringValue(createResp.Data["trans_stat"]) != "P" {
		t.Fatalf("unexpected create response: %+v", createResp.Data)
	}

	queryData := map[string]any{
		"huifu_id":  "6666000100000001",
		"hf_seq_id": hfSeqID,
	}
	queryResp1 := postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", queryData)
	assertDataCode(t, app, queryResp1, "00000000")
	if got := stringValue(queryResp1.Data["trans_stat"]); got != "P" {
		t.Fatalf("first query trans_stat = %s, want P", got)
	}
	queryResp2 := postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", queryData)
	if got := stringValue(queryResp2.Data["trans_stat"]); got != "S" {
		t.Fatalf("second query trans_stat = %s, want S", got)
	}

	hostingData := map[string]any{"project_title": "Sandbox Project", "project_id": "P123", "request_type": "P"}
	hostingRaw, _ := json.Marshal(hostingData)
	preorderData := map[string]any{
		"req_seq_id":     "HREQ1001",
		"req_date":       "20260624",
		"huifu_id":       "6666000100000001",
		"trans_amt":      "0.01",
		"goods_desc":     "hosting sandbox test",
		"pre_order_type": "1",
		"trans_type":     "A_NATIVE",
		"hosting_data":   string(hostingRaw),
	}
	preorderResp := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", preorderData)
	assertDataCode(t, app, preorderResp, "00000000")
	preOrderID := stringValue(preorderResp.Data["pre_order_id"])
	if preOrderID == "" || stringValue(preorderResp.Data["jump_url"]) == "" {
		t.Fatalf("unexpected preorder response: %+v", preorderResp.Data)
	}

	hostingQueryResp := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "QRY-HREQ1001-PENDING",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "HREQ1001",
	})
	assertDataCode(t, app, hostingQueryResp, "00000000")
	if got := stringValue(hostingQueryResp.Data["trans_stat"]); got != "P" {
		t.Fatalf("hosting query before confirm trans_stat = %s, want P", got)
	}

	callbackResp := getControlJSON(t, control, "/__merchant/hosting/callback?pre_order_id="+preOrderID)
	if got := stringValue(callbackResp["state"]); got != "P" {
		t.Fatalf("hosting callback state = %s, want P", got)
	}
	confirmResp := postControlJSON(t, app, control, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": preOrderID})
	if got := stringValue(confirmResp["state"]); got != "P" {
		t.Fatalf("hosting confirm state = %s, want P before query", got)
	}

	hostingQueryResp = postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "QRY-HREQ1001-SUCCESS",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "HREQ1001",
	})
	assertDataCode(t, app, hostingQueryResp, "00000000")
	if got := stringValue(hostingQueryResp.Data["pay_type"]); got == "" {
		t.Fatalf("hosting query missing pay_type: %+v", hostingQueryResp.Data)
	}
	if got := stringValue(hostingQueryResp.Data["trans_stat"]); got != "S" {
		t.Fatalf("hosting query trans_stat = %s, want S", got)
	}
}

func TestHostingMultipayPreorderProjection(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	preorder := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":         "REQ-HOST-MULTIPAY",
		"req_date":           "20260701",
		"huifu_id":           "6666000100000001",
		"pre_order_type":     "1",
		"trans_amt":          "0.05",
		"time_expire":        "20260720125858",
		"usage_type":         "P",
		"goods_desc":         "hosting multipay",
		"notify_url":         "https://example.invalid/notify",
		"delay_acct_flag":    "N",
		"acct_split_bunch":   `{"percentage_flag":"N","is_clean_split":"N","acct_infos":[{"div_amt":"0.02","huifu_id":"6666000100000002"},{"div_amt":"0.02","huifu_id":"6666000100000003"},{"div_amt":"0.01","huifu_id":"6666000100000001"}]}`,
		"hosting_data":       `{"request_type":"P","project_title":"local multipay","project_id":"PROJECT-HOST-MULTIPAY-001","private_info":"local private info","callback_url":"https://example.invalid/callback"}`,
		"app_data":           `{"app_schema":"https://example.invalid/app-callback","private_info":""}`,
		"miniapp_data":       `{"seq_id":"","need_scheme":"Y"}`,
		"dy_data":            `{"sub_appid":"dy-local-sandbox","h5_info":{"type":"Ios"},"scene_info":{"payer_client_ip":"127.0.0.1"}}`,
		"unionpay_data":      `{"addn_data":"{\"customData\":\"local\"}","pnr_ins_id_cd":"UP-INS-LOCAL","front_url":"https://example.invalid/unionpay","term_info":"UP-TERM-LOCAL","pid_info":"{\"pnr_order_id\":\"PNR-LOCAL-001\",\"pid_sct\":\"LOCAL\",\"trade_scene\":\"1\"}"}`,
		"multi_pay_way_flag": "Y",
	})
	assertDataCode(t, app, preorder, "00000000")
	for _, field := range []string{"pre_order_id", "jump_url", "current_time", "hosting_data", "app_data", "unionpay_response", "dy_response"} {
		if stringValue(preorder.Data[field]) == "" {
			t.Fatalf("multipay preorder missing %s: %+v", field, preorder.Data)
		}
	}
	if got := stringValue(preorder.Data["business_variant"]); got != "hosting.h5pc.multi-pay" {
		t.Fatalf("business_variant = %s, want hosting.h5pc.multi-pay", got)
	}
	if _, ok := preorder.Data["order_type"]; ok {
		t.Fatalf("preorder response should not include legacy order_type=HT: %+v", preorder.Data)
	}
	if got := stringValue(preorder.Data["usage_type"]); got != "P" {
		t.Fatalf("usage_type = %s, want P", got)
	}
	hostingData, err := parseJSONStringObject(stringValue(preorder.Data["hosting_data"]))
	if err != nil {
		t.Fatalf("hosting_data is not JSON object string: %v", err)
	}
	if got := stringValue(hostingData["request_type"]); got != "P" {
		t.Fatalf("hosting_data.request_type = %s, want P", got)
	}
	appData, err := parseJSONStringObject(stringValue(preorder.Data["app_data"]))
	if err != nil {
		t.Fatalf("app_data is not JSON object string: %v", err)
	}
	if got := stringValue(appData["app_schema"]); got != "https://example.invalid/app-callback" {
		t.Fatalf("app_data.app_schema = %s", got)
	}
}

func TestHostingAlipayMiniPreorderJumpURLProjection(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	control := app.controlHandler()
	preorder := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":       "REQ-HOST-ALI-MINI",
		"req_date":         "20260701",
		"huifu_id":         "6666000100000001",
		"pre_order_type":   "2",
		"trans_amt":        "0.05",
		"time_expire":      "20260720125858",
		"usage_type":       "P",
		"goods_desc":       "hosting alipay mini",
		"notify_url":       "https://example.invalid/notify",
		"hosting_data":     `{"request_type":"P","project_title":"local alipay mini","project_id":"PROJECT-HOST-ALI-MINI-001","private_info":"local private info","callback_url":"https://example.invalid/callback"}`,
		"app_data":         `{"app_schema":"https://example.invalid/app-callback","private_info":""}`,
		"miniapp_data":     `{"seq_id":"","need_scheme":"Y"}`,
		"dy_data":          `{"sub_appid":"dy-local-sandbox","h5_info":{"type":"Ios"},"scene_info":{"payer_client_ip":"127.0.0.1"}}`,
		"unionpay_data":    `{"addn_data":"{\"customData\":\"local\"}","pnr_ins_id_cd":"UP-INS-LOCAL","front_url":"https://example.invalid/unionpay"}`,
		"acct_split_bunch": `{"percentage_flag":"N","is_clean_split":"N","acct_infos":[{"div_amt":"0.02","huifu_id":"6666000100000002"},{"div_amt":"0.02","huifu_id":"6666000100000003"},{"div_amt":"0.01","huifu_id":"6666000100000001"}]}`,
	})
	assertDataCode(t, app, preorder, "00000000")
	if got := stringValue(preorder.Data["business_variant"]); got != "hosting.alipay-mini" {
		t.Fatalf("business_variant = %s, want hosting.alipay-mini", got)
	}
	jumpURL := stringValue(preorder.Data["jump_url"])
	if !strings.HasPrefix(jumpURL, "alipays://platformapi/startapp?") {
		t.Fatalf("jump_url = %s, want alipay scheme", jumpURL)
	}
	if !strings.Contains(jumpURL, "thirdPartSchema=https%3A%2F%2Fexample.invalid%2Fapp-callback") || !strings.Contains(jumpURL, "bank_switch=Y") {
		t.Fatalf("jump_url missing alipay mini parameters: %s", jumpURL)
	}
	if stringValue(preorder.Data["hosting_data"]) == "" || stringValue(preorder.Data["app_data"]) == "" || stringValue(preorder.Data["alipay_response"]) == "" {
		t.Fatalf("alipay mini response missing channel fields: %+v", preorder.Data)
	}
	if got := stringValue(preorder.Data["usage_type"]); got != "P" {
		t.Fatalf("usage_type = %s, want P", got)
	}
	preOrderID := stringValue(preorder.Data["pre_order_id"])
	getControlJSON(t, control, "/__merchant/hosting/callback?pre_order_id="+preOrderID)
	postControlJSON(t, app, control, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": preOrderID})
	query := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"product_id":     "YYZY",
		"req_date":       stringValue(preorder.Data["req_date"]),
		"req_seq_id":     "QRY-HOST-ALI-MINI",
		"huifu_id":       "6666000100000001",
		"org_req_date":   stringValue(preorder.Data["req_date"]),
		"org_req_seq_id": stringValue(preorder.Data["req_seq_id"]),
	})
	assertDataCode(t, app, query, "00000000")
	for key, want := range map[string]string{
		"pay_type":      "A_JSAPI",
		"bank_code":     "TRADE_SUCCESS",
		"bank_desc":     "TRADE_SUCCESS",
		"is_div":        "Y",
		"is_delay_acct": "N",
		"fee_amt":       "0.04",
		"ref_amt":       "0.05",
	} {
		if got := stringValue(query.Data[key]); got != want {
			t.Fatalf("alipay mini query %s = %s, want %s; data=%+v", key, got, want, query.Data)
		}
	}
	if stringValue(query.Data["org_hf_seq_id"]) == "" || stringValue(query.Data["out_trans_id"]) == "" || stringValue(query.Data["party_order_id"]) == "" {
		t.Fatalf("alipay mini query missing order identifiers: %+v", query.Data)
	}
	if _, err := parseJSONStringObject(stringValue(query.Data["acct_split_bunch"])); err != nil {
		t.Fatalf("alipay mini query acct_split_bunch is not JSON object string: %v", err)
	}
	if _, err := parseJSONStringObject(stringValue(query.Data["alipay_response"])); err != nil {
		t.Fatalf("alipay mini query alipay_response is not JSON object string: %v", err)
	}
}

func TestHostingWechatMiniPreorderProjection(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	preorder := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":       "REQ-HOST-WX-MINI",
		"req_date":         "20260701",
		"huifu_id":         "6666000100000001",
		"pre_order_type":   "3",
		"trans_amt":        "0.05",
		"time_expire":      "20260720125858",
		"usage_type":       "P",
		"goods_desc":       "hosting wechat mini",
		"notify_url":       "https://example.invalid/notify",
		"hosting_data":     `{"request_type":"P","project_title":"local wechat mini","project_id":"PROJECT-HOST-WX-MINI-001","private_info":"local private info","callback_url":"https://example.invalid/callback"}`,
		"app_data":         `{"app_schema":"https://example.invalid/app-callback","private_info":""}`,
		"miniapp_data":     `{"seq_id":"","need_scheme":"Y"}`,
		"dy_data":          `{"sub_appid":"dy-local-sandbox","h5_info":{"type":"Ios"},"scene_info":{"payer_client_ip":"127.0.0.1"}}`,
		"unionpay_data":    `{"addn_data":"{\"customData\":\"local\"}","pnr_ins_id_cd":"UP-INS-LOCAL","front_url":"https://example.invalid/unionpay"}`,
		"acct_split_bunch": `{"percentage_flag":"N","is_clean_split":"N","acct_infos":[{"div_amt":"0.02","huifu_id":"6666000100000002"},{"div_amt":"0.02","huifu_id":"6666000100000003"},{"div_amt":"0.01","huifu_id":"6666000100000001"}]}`,
	})
	assertDataCode(t, app, preorder, "00000000")
	if got := stringValue(preorder.Data["business_variant"]); got != "hosting.wechat-mini" {
		t.Fatalf("business_variant = %s, want hosting.wechat-mini", got)
	}
	if got := stringValue(preorder.Data["jump_url"]); got != "&bank_switch=Y" {
		t.Fatalf("jump_url = %s, want &bank_switch=Y", got)
	}
	miniappData, err := parseJSONStringObject(stringValue(preorder.Data["miniapp_data"]))
	if err != nil {
		t.Fatalf("miniapp_data is not JSON object string: %v", err)
	}
	if got := stringValue(miniappData["seq_id"]); got != "" {
		t.Fatalf("miniapp_data.seq_id = %s, want empty", got)
	}
	for key, want := range map[string]string{
		"need_scheme": "Y",
		"appid":       "wx-local-sandbox",
		"gh_id":       "gh_local_sandbox",
		"path":        "pages/cashier/cashier",
	} {
		if got := stringValue(miniappData[key]); got != want {
			t.Fatalf("miniapp_data.%s = %s, want %s", key, got, want)
		}
	}
	if !strings.HasPrefix(stringValue(miniappData["scheme_code"]), "weixin://dl/business/?t=") {
		t.Fatalf("miniapp_data.scheme_code = %s", stringValue(miniappData["scheme_code"]))
	}
	if stringValue(preorder.Data["hosting_data"]) == "" || stringValue(preorder.Data["app_data"]) == "" || stringValue(preorder.Data["wx_response"]) == "" {
		t.Fatalf("wechat mini response missing channel fields: %+v", preorder.Data)
	}
}

func TestHostingDouyinDirectPreorderWithoutHostingData(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	preorder := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":         "REQ-HOST-DY-DIRECT",
		"req_date":           "20260701",
		"huifu_id":           "6666000100000001",
		"pre_order_type":     "4",
		"trans_amt":          "0.05",
		"time_expire":        "20261229235959",
		"goods_desc":         "hosting douyin direct",
		"style_id":           "STYLE-LOCAL",
		"delay_acct_flag":    "Y",
		"dy_data":            `{"busi_scene":"H5","sub_appid":"dy-local-sandbox","h5_info":{"type":"Ios"},"scene_info":{"payer_client_ip":"127.0.0.1"}}`,
		"multi_pay_way_flag": "Y",
	})
	assertDataCode(t, app, preorder, "00000000")
	if got := stringValue(preorder.Data["business_variant"]); got != "hosting.douyin-direct" {
		t.Fatalf("business_variant = %s, want hosting.douyin-direct", got)
	}
	if jumpURL := stringValue(preorder.Data["jump_url"]); !strings.HasPrefix(jumpURL, "https://cashier.ulpay.com/bytepay-cashdesk/bytepay-invoke?prepay_id=DY-PREPAY-") {
		t.Fatalf("jump_url = %s, want douyin cashier", jumpURL)
	}
	if stringValue(preorder.Data["dy_response"]) == "" {
		t.Fatalf("douyin direct response missing dy_response: %+v", preorder.Data)
	}
	if got := stringValue(preorder.Data["time_expire"]); got != "20261229235959" {
		t.Fatalf("time_expire = %s, want 20261229235959", got)
	}
}

func TestAggregationWechatJSAPIQueryProjection(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	createData := map[string]any{
		"req_seq_id":       "REQ-WX-JSAPI-PROJECTION",
		"req_date":         "20260701",
		"huifu_id":         "6666000100000001",
		"trade_type":       "T_JSAPI",
		"trans_amt":        "825.00",
		"goods_desc":       "wechat jsapi projection",
		"method_expand":    `{"sub_appid":"wx-local-jsapi-appid","sub_openid":"sub-openid-wx-jsapi-001"}`,
		"acct_split_bunch": `{"acct_infos":[{"div_amt":"2.47","huifu_id":"6666000100000002"},{"div_amt":"822.53","huifu_id":"6666000100000001"}]}`,
	}
	createResp := postGateway(t, app, handler, "/v4/trade/payment/create", createData)
	assertDataCode(t, app, createResp, "00000100")
	if stringValue(createResp.Data["pay_info"]) == "" {
		t.Fatalf("T_JSAPI create response missing pay_info: %+v", createResp.Data)
	}

	queryData := map[string]any{
		"huifu_id":   "6666000100000001",
		"req_date":   "20260701",
		"req_seq_id": "REQ-WX-JSAPI-PROJECTION",
	}
	postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", queryData)
	queryResp := postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", queryData)
	if got := stringValue(queryResp.Data["trans_stat"]); got != "S" {
		t.Fatalf("query trans_stat = %s, want S", got)
	}
	if _, ok := queryResp.Data["wx_response"]; ok {
		t.Fatalf("T_JSAPI query should project method_expand, not wx_response: %+v", queryResp.Data)
	}
	methodExpand, err := parseJSONStringObject(stringValue(queryResp.Data["method_expand"]))
	if err != nil {
		t.Fatalf("method_expand is not a JSON object string: %v", err)
	}
	if got := stringValue(methodExpand["sub_appid"]); got != "wx-local-jsapi-appid" {
		t.Fatalf("method_expand.sub_appid = %s", got)
	}
	paymentFee, err := parseJSONStringObject(stringValue(queryResp.Data["payment_fee"]))
	if err != nil {
		t.Fatalf("payment_fee is not a JSON object string: %v", err)
	}
	if got := stringValue(paymentFee["fee_amount"]); got != "1.73" {
		t.Fatalf("payment_fee.fee_amount = %s, want 1.73", got)
	}
	split, err := parseJSONStringObject(stringValue(queryResp.Data["acct_split_bunch"]))
	if err != nil {
		t.Fatalf("acct_split_bunch is not a JSON object string: %v", err)
	}
	infos, ok := split["acct_infos"].([]any)
	if !ok || len(infos) != 2 {
		t.Fatalf("acct_split_bunch.acct_infos = %+v, want two split rows", split["acct_infos"])
	}
}

func TestAggregationUnionpayMicropayCreateProjectionFromLatestLog(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	create := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id":           "PAY-UP-MICROPAY-PROJECTION",
		"req_date":             "20260701",
		"huifu_id":             "6666000100000001",
		"trade_type":           "U_MICROPAY",
		"trans_amt":            "0.10",
		"goods_desc":           "测试商品",
		"method_expand":        `{"auth_code":"AUTHCODE-UP-MICROPAY-LOCAL"}`,
		"terminal_device_data": `{"device_ip":"10.10.0.1"}`,
		"notify_url":           "https://example.invalid/notify",
	})
	assertDataCode(t, app, create, "00000100")
	for key, want := range map[string]string{
		"resp_desc":       "下单成功",
		"trade_type":      "U_MICROPAY",
		"trans_stat":      "P",
		"acct_stat":       "I",
		"bank_message":    "成功[0000000]",
		"delay_acct_flag": "N",
		"settlement_amt":  "0.10",
		"unconfirm_amt":   "0.09",
	} {
		if got := stringValue(create.Data[key]); got != want {
			t.Fatalf("unionpay micropay create %s = %s, want %s; data=%+v", key, got, want, create.Data)
		}
	}
	paymentFee, err := parseJSONStringObject(stringValue(create.Data["payment_fee"]))
	if err != nil {
		t.Fatalf("payment_fee is not JSON object string: %v", err)
	}
	if got := stringValue(paymentFee["fee_flag"]); got != "2" {
		t.Fatalf("payment_fee.fee_flag = %s, want 2", got)
	}
	if got := stringValue(paymentFee["fee_huifu_id"]); got != "6666000100000001" {
		t.Fatalf("payment_fee.fee_huifu_id = %s", got)
	}
	txMetadata, err := parseJSONStringObject(stringValue(create.Data["tx_metadata"]))
	if err != nil {
		t.Fatalf("tx_metadata missing or not JSON object string: %+v (%v)", create.Data["tx_metadata"], err)
	}
	terminal, ok := txMetadata["terminal_device_data"].(map[string]any)
	if !ok {
		t.Fatalf("terminal_device_data missing or not object: %+v", txMetadata)
	}
	if got := stringValue(terminal["terminal_ip"]); got != "10.10.0.1" {
		t.Fatalf("terminal_device_data.terminal_ip = %s, want 10.10.0.1", got)
	}
	if _, leaked := terminal["device_ip"]; leaked {
		t.Fatalf("1.6.0 terminal_device_data must not echo request fingerprint device_ip: %+v", terminal)
	}
	unionpayResp, err := parseJSONStringObject(stringValue(create.Data["unionpay_response"]))
	if err != nil {
		t.Fatalf("unionpay_response is not JSON object string: %v", err)
	}
	if got := stringValue(unionpayResp["resp_msg"]); got != "成功[0000000]" {
		t.Fatalf("unionpay_response.resp_msg = %s", got)
	}
}

func TestGatewayLogKindLabels(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{"/v4/trade/payment/create", "聚合支付下单"},
		{"/v4/trade/payment/scanpay/query", "聚合查单"},
		{"/v4/trade/payment/scanpay/refundquery", "退款查询"},
		{"/v2/trade/payment/scanpay/closequery", "关单查询"},
		{"/v2/trade/hosting/payment/preorder", "托管预下单"},
		{"/v2/trade/hosting/payment/queryorderinfo", "托管查单"},
		{"/v2/trade/hosting/payment/queryRefundInfo", "退款查询"},
		{"/v2/trade/hosting/payment/splitpay/query", "拆单查询"},
		{"/v2/trade/check/filequery", "对账文件查询"},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			if got := gatewayLogKind(tc.path); got != tc.want {
				t.Fatalf("gatewayLogKind(%q) = %q, want %q", tc.path, got, tc.want)
			}
		})
	}
}

func TestGatewayRequestLogCapturesRequestAndResponseDetails(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	data := map[string]any{
		"req_seq_id": "REQ-LOG-001",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "request log test",
		"notify_url": "http://127.0.0.1:9000/notify?secret=value",
	}
	resp := postGateway(t, app, handler, "/v4/trade/payment/create", data)
	assertDataCode(t, app, resp, "00000100")

	app.mu.Lock()
	if len(app.requestLogs) != 1 {
		t.Fatalf("request log count = %d, want 1", len(app.requestLogs))
	}
	log := app.requestLogs[0]
	app.mu.Unlock()
	if log.Path != "/v4/trade/payment/create" || log.Kind != "聚合支付下单" {
		t.Fatalf("unexpected request log route metadata: %+v", log)
	}
	if log.SignatureStatus != "verified" {
		t.Fatalf("signature_status = %s, want verified", log.SignatureStatus)
	}
	if log.RequestDataStatus != "captured_verified" {
		t.Fatalf("request_data_status = %s, want captured_verified", log.RequestDataStatus)
	}
	if got := stringValue(log.RequestData["req_seq_id"]); got != "REQ-LOG-001" {
		t.Fatalf("request log req_seq_id = %s", got)
	}
	if got := stringValue(log.ResponseData["resp_code"]); got != "00000100" {
		t.Fatalf("response log resp_code = %s", got)
	}
	if _, ok := log.RequestEnvelope["sign"]; ok {
		t.Fatalf("request envelope leaked raw sign: %+v", log.RequestEnvelope)
	}
	if stringValue(log.RequestEnvelope["sign_sha256"]) == "" {
		t.Fatalf("request envelope missing sign digest: %+v", log.RequestEnvelope)
	}
	if got := stringValue(log.RequestEnvelope["status"]); got != "parsed" {
		t.Fatalf("request envelope status = %s, want parsed: %+v", got, log.RequestEnvelope)
	}
	if got := stringValue(log.RequestEnvelope["sign_status"]); got != "present" {
		t.Fatalf("request envelope sign_status = %s, want present: %+v", got, log.RequestEnvelope)
	}
	if stringValue(log.ResponseEnvelope["sign_sha256"]) == "" {
		t.Fatalf("response envelope missing sign digest: %+v", log.ResponseEnvelope)
	}
	if got := stringValue(log.ResponseEnvelope["status"]); got != "signed_response" {
		t.Fatalf("response envelope status = %s, want signed_response: %+v", got, log.ResponseEnvelope)
	}
	raw, err := json.Marshal(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "secret=value") {
		t.Fatalf("request log leaked URL query secret: %s", raw)
	}
	snapshot := app.uiSnapshot()
	counts := snapshot["counts"].(map[string]int)
	if got := counts["request_logs"]; got != 1 {
		t.Fatalf("UI request log count = %d, want 1", got)
	}
	rows := snapshot["request_logs"].([]map[string]any)
	if len(rows) != 1 || stringValue(rows[0]["actions"]) == "" {
		t.Fatalf("UI request log row missing action id: %+v", rows)
	}
	summarySnapshot := app.uiSnapshotFor(false)
	summaryRows := summarySnapshot["request_logs"].([]map[string]any)
	if _, ok := summaryRows[0]["request_data"]; ok {
		t.Fatalf("summary UI state exposed request data: %+v", summaryRows[0])
	}
	if got := summaryRows[0]["detail_available"]; got != false {
		t.Fatalf("summary detail_available = %v, want false", got)
	}
}

func TestGatewayRequestLogOmitsUnverifiedPayloadAndUsesStableIDs(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	data := map[string]any{
		"req_seq_id":  "REQ-UNVERIFIED-001",
		"huifu_id":    "6666000100000001",
		"trade_type":  "A_NATIVE",
		"trans_amt":   "0.01",
		"goods_desc":  strings.Repeat("x", 5000),
		"secret_note": "must-not-leak",
	}
	body, _ := json.Marshal(Envelope{SysID: "SYS", ProductID: "MYPAY", Sign: "bad", Data: data})
	req := httptest.NewRequest(http.MethodPost, "/v4/trade/payment/create", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("jpt-x-skill-source", sandboxSkillSource)
	req.Header.Set("jpt-x-skill-huifu_id", "6666000100000001")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	app.mu.Lock()
	if len(app.requestLogs) != 1 {
		t.Fatalf("request log count = %d, want 1", len(app.requestLogs))
	}
	log := app.requestLogs[0]
	app.mu.Unlock()
	if log.SignatureStatus != "failed" {
		t.Fatalf("signature status = %s, want failed", log.SignatureStatus)
	}
	if log.RequestData != nil {
		t.Fatalf("unverified request data was captured: %+v", log.RequestData)
	}
	if got := stringValue(log.RequestEnvelope["sign_status"]); got != "present" {
		t.Fatalf("unverified request envelope sign_status = %s, want present: %+v", got, log.RequestEnvelope)
	}
	if stringValue(log.RequestEnvelope["sign_sha256"]) == "" {
		t.Fatalf("unverified request envelope missing sign digest: %+v", log.RequestEnvelope)
	}
	if got := stringValue(log.ResponseEnvelope["status"]); got != "signed_response" {
		t.Fatalf("unverified response envelope status = %s, want signed_response: %+v", got, log.ResponseEnvelope)
	}
	raw, err := json.Marshal(log)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "must-not-leak") || strings.Contains(string(raw), strings.Repeat("x", 100)) {
		t.Fatalf("unverified request log leaked payload: %s", raw)
	}
	app.mu.Lock()
	app.requestLogSeq = 200
	app.requestLogs = make([]RequestLog, maxGatewayRequestLogs)
	for i := range app.requestLogs {
		app.requestLogs[i] = RequestLog{ID: fmt.Sprintf("REQLOG-%06d", i+1)}
	}
	app.mu.Unlock()
	postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-STABLE-ID",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "stable id",
	})
	app.mu.Lock()
	last := app.requestLogs[len(app.requestLogs)-1].ID
	app.mu.Unlock()
	if last != "REQLOG-000201" {
		t.Fatalf("last request log id = %s, want REQLOG-000201", last)
	}
}

func TestGatewayRequestLogExplainsMissingEnvelopeFields(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	raw, _ := json.Marshal(map[string]any{
		"req_seq_id": "REQ-DIRECT-BODY",
		"huifu_id":   "6666000100000001",
		"trans_amt":  "0.01",
	})
	req := httptest.NewRequest(http.MethodPost, "/v4/trade/payment/create", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("jpt-x-skill-source", sandboxSkillSource)
	req.Header.Set("jpt-x-skill-huifu_id", "6666000100000001")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	app.mu.Lock()
	if len(app.requestLogs) != 1 {
		t.Fatalf("request log count = %d, want 1", len(app.requestLogs))
	}
	log := app.requestLogs[0]
	app.mu.Unlock()
	if log.SignatureStatus != "invalid_envelope" {
		t.Fatalf("signature status = %s, want invalid_envelope", log.SignatureStatus)
	}
	if got := stringValue(log.RequestEnvelope["status"]); got != "invalid_envelope" {
		t.Fatalf("request envelope status = %s, want invalid_envelope: %+v", got, log.RequestEnvelope)
	}
	if got := stringValue(log.RequestEnvelope["sign_status"]); got != "missing" {
		t.Fatalf("request envelope sign_status = %s, want missing: %+v", got, log.RequestEnvelope)
	}
	missing := fmt.Sprint(log.RequestEnvelope["missing_fields"])
	for _, field := range []string{"sys_id", "product_id", "sign", "data"} {
		if !strings.Contains(missing, field) {
			t.Fatalf("missing_fields should include %s: %+v", field, log.RequestEnvelope)
		}
	}
	if stringValue(log.RequestEnvelope["body_sha256"]) == "" {
		t.Fatalf("request envelope missing body digest: %+v", log.RequestEnvelope)
	}
	if got := stringValue(log.ResponseEnvelope["status"]); got != "signed_response" {
		t.Fatalf("response envelope status = %s, want signed_response: %+v", got, log.ResponseEnvelope)
	}
}

func TestGatewayRejectsInvalidSignatureAndMissingHeaders(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()

	data := map[string]any{
		"req_seq_id": "REQ2001",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "local sandbox test",
	}
	body, _ := json.Marshal(Envelope{SysID: "SYS", ProductID: "MYPAY", Sign: "bad", Data: data})
	req := httptest.NewRequest(http.MethodPost, "/v4/trade/payment/create", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("jpt-x-skill-source", sandboxSkillSource)
	req.Header.Set("jpt-x-skill-huifu_id", "6666000100000001")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	var resp SignedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if got := stringValue(resp.Data["resp_code"]); got != "LS000003" {
		t.Fatalf("resp_code = %s, want LS000003", got)
	}
}

func TestOfficialDemoProfileSummaryRedactsKeyMaterial(t *testing.T) {
	creds, err := loadCredentialProfile(officialDemoProfileName, t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	if creds.ProfileName != officialDemoProfileName {
		t.Fatalf("profile = %s, want %s", creds.ProfileName, officialDemoProfileName)
	}
	if creds.SysID != officialDemoSysID || creds.ProductID != officialDemoProductID {
		t.Fatalf("profile ids = %s/%s, want %s/%s", creds.SysID, creds.ProductID, officialDemoSysID, officialDemoProductID)
	}
	if creds.SignatureModel != "dual_key_local_sandbox" {
		t.Fatalf("signature model = %s", creds.SignatureModel)
	}
	if creds.HuifuPublic == nil {
		t.Fatal("Huifu public key was not loaded")
	}
	if creds.GatewayPrivate == creds.MerchantPrivate {
		t.Fatal("official-demo should use separate merchant and sandbox private keys")
	}
	if publicKeyFingerprint(creds.HuifuPublic) != publicKeyFingerprint(creds.GatewayPublic) {
		t.Fatal("exported huifu public key should match the local sandbox response public key")
	}
	if creds.MerchantKeySource == "" {
		t.Fatal("merchant key source was not recorded")
	}
	data := map[string]any{"req_seq_id": "KEY-DIR-001", "huifu_id": "6666000100000001"}
	reqSig, err := signData(data, creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyData(data, reqSig, creds.MerchantPublic); err != nil {
		t.Fatalf("merchant request signature should verify with merchant public key: %v", err)
	}
	if err := verifyData(data, reqSig, creds.GatewayPublic); err == nil {
		t.Fatal("merchant request signature unexpectedly verified with sandbox public key")
	}
	respSig, err := signData(data, creds.GatewayPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyData(data, respSig, creds.HuifuPublic); err != nil {
		t.Fatalf("sandbox response signature should verify with exported huifu public key: %v", err)
	}
	if err := verifyData(data, respSig, creds.MerchantPublic); err == nil {
		t.Fatal("sandbox response signature unexpectedly verified with merchant public key")
	}
	summary := credentialProfileSummary(creds)
	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{"merchant_private", "PRIVATE KEY", "BEGIN " + "RSA PRIVATE KEY"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("profile summary leaked key material marker %q: %s", forbidden, text)
		}
	}
	if stringValue(summary["merchant_key_source"]) == "" {
		t.Fatalf("profile summary missing merchant_key_source: %s", text)
	}
	if stringValue(summary["sandbox_public_fingerprint"]) == "" {
		t.Fatalf("profile summary missing sandbox_public_fingerprint: %s", text)
	}
}

func TestOfficialDemoProfileExportRequiresExplicitPrivateOptIn(t *testing.T) {
	dataDir := t.TempDir()
	err := run([]string{"credentials", "export", "--credential-profile", officialDemoProfileName, "--data-dir", dataDir, "--format", "json"})
	if err == nil {
		t.Fatal("official-demo export unexpectedly succeeded without --allow-private-export")
	}
	if !strings.Contains(err.Error(), "--allow-private-export") {
		t.Fatalf("unexpected export error: %v", err)
	}

	out := filepath.Join(t.TempDir(), "creds.json")
	if err := run([]string{"credentials", "export", "--credential-profile", officialDemoProfileName, "--data-dir", dataDir, "--format", "json", "--allow-private-export", "--output", out}); err != nil {
		t.Fatalf("official-demo export with explicit opt-in failed: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "merchant_private_key") {
		t.Fatalf("export output missing official SDK private key field: %s", raw)
	}
	if !strings.Contains(string(raw), "merchant_public_key") {
		t.Fatalf("export output missing official SDK public key field: %s", raw)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("decode export output: %v body=%s", err, raw)
	}
	wantKeys := []string{"gateway_url", "sys_id", "product_id", "huifu_id", "skill_source", "merchant_private_key", "merchant_public_key", "signature_model", "usage"}
	if len(payload) != len(wantKeys) {
		t.Fatalf("export output should use flat project config keys only: %+v", payload)
	}
	for _, key := range wantKeys {
		if _, ok := payload[key]; !ok {
			t.Fatalf("export output missing flat key %s: %+v", key, payload)
		}
	}
	for _, key := range []string{"sys_id", "product_id", "huifu_id", "skill_source", "merchant_private_key", "merchant_public_key", "signature_model", "usage"} {
		if strings.TrimSpace(stringValue(payload[key])) == "" {
			t.Fatalf("export output empty %s: %+v", key, payload)
		}
	}
	if stringValue(payload["skill_source"]) != sandboxSkillSource {
		t.Fatalf("skill_source = %s, want %s", payload["skill_source"], sandboxSkillSource)
	}
	for _, forbidden := range []string{"merchant_config", "sandbox_config", "field_usage", "export_schema", "watermark", "profile", "huifu_public_key", "merchant_private_pem", "huifu_public_pem", "BEGIN RSA PRIVATE KEY", "BEGIN RSA PUBLIC KEY", "\\n", "商户项目配置", "沙箱侧信息"} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("export output contains unclean key material marker %q: %s", forbidden, raw)
		}
	}
	if strings.Contains(string(raw), "local_response_public_pem") {
		t.Fatalf("export output should not expose a separate local response key field: %s", raw)
	}
}

func TestOfficialDemoProfileEnvelopeEnforcement(t *testing.T) {
	app := newTestAppWithOptions(t, AppOptions{CredentialProfile: officialDemoProfileName})
	handler := app.gatewayHandler()
	okResp := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "OFFICIAL-DEMO-OK",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "official demo profile",
	})
	assertDataCode(t, app, okResp, "00000100")

	data := map[string]any{
		"req_seq_id": "OFFICIAL-DEMO-BAD-SYS",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "official demo profile mismatch",
	}
	signature, err := signData(data, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(Envelope{SysID: "SYS", ProductID: officialDemoProductID, Sign: signature, Data: data})
	req := httptest.NewRequest(http.MethodPost, "/v4/trade/payment/create", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("jpt-x-skill-source", sandboxSkillSource)
	req.Header.Set("jpt-x-skill-huifu_id", "6666000100000001")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mismatch status = %d body=%s", rec.Code, rec.Body.String())
	}
	var resp SignedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	assertDataCode(t, app, resp, "LS000008")
}

func TestOfficialDemoProfileReportMarksLocalSimulation(t *testing.T) {
	app := newTestAppWithOptions(t, AppOptions{CredentialProfile: officialDemoProfileName})
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(app.reportDir, "summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, forbidden := range []string{"merchant_private_pem", "PRIVATE KEY", "BEGIN " + "RSA PRIVATE KEY"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("summary leaked private key marker %q: %s", forbidden, text)
		}
	}
	var summary map[string]any
	if err := json.Unmarshal(raw, &summary); err != nil {
		t.Fatal(err)
	}
	if got := stringValue(summary["credential_profile"]); got != officialDemoProfileName {
		t.Fatalf("credential_profile = %s", got)
	}
	if got := stringValue(summary["signature_model"]); got != "dual_key_local_sandbox" {
		t.Fatalf("signature_model = %s", got)
	}
	if got := summary["official_signature"]; got != false {
		t.Fatalf("official_signature = %v, want false", got)
	}
	if stringValue(summary["huifu_public_fingerprint"]) == "" || stringValue(summary["merchant_public_fingerprint"]) == "" {
		t.Fatalf("summary missing fingerprints: %+v", summary)
	}
}

func TestOfficialProxyPassesThroughResponseWithoutResigning(t *testing.T) {
	upstreamCalled := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalled = true
		if r.URL.Path != "/v4/trade/payment/create" {
			t.Errorf("upstream path = %s", r.URL.Path)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upstream body: %v", err)
		}
		if !bytes.Contains(raw, []byte(`"sys_id":"`+officialDemoSysID+`"`)) {
			t.Errorf("upstream body missing official sys_id: %s", raw)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream-Trace", "official")
		_, _ = w.Write([]byte(`{"sign":"OFFICIAL_SIGN","data":{"resp_code":"00000000","resp_desc":"ok"}}`))
	}))
	defer upstream.Close()

	app := newTestAppWithOptions(t, AppOptions{
		CredentialProfile: officialDemoProfileName,
		Mode:              "official-proxy",
		OfficialGateway:   upstream.URL,
	})
	handler := app.gatewayHandler()
	data := map[string]any{
		"req_seq_id": "OFFICIAL-PROXY-001",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "official proxy",
	}
	signature, err := signData(data, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(Envelope{SysID: officialDemoSysID, ProductID: officialDemoProductID, Sign: signature, Data: data})
	req := httptest.NewRequest(http.MethodPost, "/v4/trade/payment/create", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("jpt-x-skill-source", sandboxSkillSource)
	req.Header.Set("jpt-x-skill-huifu_id", "6666000100000001")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("proxy status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !upstreamCalled {
		t.Fatal("upstream was not called")
	}
	if got := rec.Header().Get("X-Upstream-Trace"); got != "official" {
		t.Fatalf("upstream header = %s, want official", got)
	}
	var resp SignedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Sign != "OFFICIAL_SIGN" {
		t.Fatalf("proxy rewrote response sign = %s", resp.Sign)
	}
}

func TestValidateOfficialGatewayURLAllowlist(t *testing.T) {
	for _, raw := range []string{
		"https://paas.huifu.com/api",
		"https://api.huifu.com.cn/v2",
		"https://service.cloudpnr.com/gateway",
	} {
		if err := validateOfficialGatewayURL(raw); err != nil {
			t.Fatalf("official gateway URL %s was rejected: %v", raw, err)
		}
	}
	for _, raw := range []string{
		"http://paas.huifu.com/api",
		"https://example.com/api",
		"https://huifu.com.evil.test/api",
	} {
		if err := validateOfficialGatewayURL(raw); err == nil {
			t.Fatalf("official gateway URL %s unexpectedly passed", raw)
		}
	}
}

func TestAggregationRefundFlowAndAmountInvariant(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	payment := createPaidAggregationPayment(t, app, handler, "REQ-REFUND-AGG", "1.00")

	refund := postGateway(t, app, handler, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date":      "20260624",
		"req_seq_id":    "RF-AGG-1",
		"huifu_id":      payment.HuifuID,
		"ord_amt":       "0.40",
		"org_req_date":  payment.ReqDate,
		"org_hf_seq_id": payment.HFSeqID,
	})
	assertDataCode(t, app, refund, "00000100")
	if got := stringValue(refund.Data["trans_stat"]); got != "P" {
		t.Fatalf("refund accepted trans_stat = %s, want P", got)
	}
	if got := stringValue(refund.Data["trade_type"]); got != "TRANS_REFUND" {
		t.Fatalf("refund trade_type = %s, want TRANS_REFUND", got)
	}
	if got := stringValue(refund.Data["org_hf_seq_id"]); got != payment.HFSeqID {
		t.Fatalf("refund org_hf_seq_id = %s, want %s", got, payment.HFSeqID)
	}

	overPending := postGateway(t, app, handler, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date":      "20260624",
		"req_seq_id":    "RF-AGG-OVER-PENDING",
		"huifu_id":      payment.HuifuID,
		"ord_amt":       "0.70",
		"org_req_date":  payment.ReqDate,
		"org_hf_seq_id": payment.HFSeqID,
	})
	assertDataCode(t, app, overPending, "23000003")
	if got := stringValue(overPending.Data["trans_stat"]); got != "F" {
		t.Fatalf("over amount refund trans_stat = %s, want F", got)
	}

	query1 := postGateway(t, app, handler, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id":       payment.HuifuID,
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-AGG-1",
	})
	assertDataCode(t, app, query1, "00000000")
	if got := stringValue(query1.Data["trans_stat"]); got != "P" {
		t.Fatalf("first refund query trans_stat = %s, want P", got)
	}
	query2 := postGateway(t, app, handler, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id":       payment.HuifuID,
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-AGG-1",
	})
	if got := stringValue(query2.Data["trans_stat"]); got != "S" {
		t.Fatalf("second refund query trans_stat = %s, want S", got)
	}
	if got := stringValue(query2.Data["bank_message"]); got != "退款成功" {
		t.Fatalf("second refund query bank_message = %s, want 退款成功", got)
	}
	if _, ok := query2.Data["remark"]; !ok {
		t.Fatalf("second refund query missing remark: %+v", query2.Data)
	}

	app.mu.Lock()
	stored := *app.lookupPaymentByTupleLocked(payment.Kind, payment.HuifuID, payment.ReqDate, payment.ReqSeqID)
	app.mu.Unlock()
	if stored.State != "S" {
		t.Fatalf("payment state changed by refund = %s, want S", stored.State)
	}
	if stored.RefundableAmt != "0.60" || stored.RefundedAmt != "0.40" {
		t.Fatalf("refund summary = refunded %s refundable %s, want 0.40/0.60", stored.RefundedAmt, stored.RefundableAmt)
	}

	wrongLocator := postGateway(t, app, handler, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id":       payment.HuifuID,
		"org_req_date":   payment.ReqDate,
		"org_req_seq_id": payment.ReqSeqID,
	})
	assertDataCode(t, app, wrongLocator, "23000001")
	if got := stringValue(wrongLocator.Data["resp_desc"]); got != "原交易不存在" {
		t.Fatalf("wrong refund locator resp_desc = %s, want 原交易不存在", got)
	}
	if _, ok := wrongLocator.Data["trade_type"]; !ok {
		t.Fatalf("wrong refund locator missing trade_type: %+v", wrongLocator.Data)
	}
}

func TestAggregationOfficialLocators(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	create := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-AGG-LOCATOR",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.30",
		"goods_desc": "aggregation locator",
	})
	assertDataCode(t, app, create, "00000100")
	outOrdID := stringValue(create.Data["out_ord_id"])
	partyOrderID := stringValue(create.Data["party_order_id"])
	if outOrdID == "" || partyOrderID == "" {
		t.Fatalf("aggregation create missing official locators: %+v", create.Data)
	}

	query := postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id":   "6666000100000001",
		"out_ord_id": outOrdID,
	})
	assertDataCode(t, app, query, "00000000")
	if got := stringValue(query.Data["req_seq_id"]); got != "REQ-AGG-LOCATOR" {
		t.Fatalf("out_ord_id query req_seq_id = %s, want REQ-AGG-LOCATOR; data=%+v", got, query.Data)
	}

	postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id":   "6666000100000001",
		"out_ord_id": outOrdID,
	})
	refund := postGateway(t, app, handler, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date":           "20260624",
		"req_seq_id":         "RF-AGG-PARTY-1",
		"huifu_id":           "6666000100000001",
		"ord_amt":            "0.10",
		"org_req_date":       "20260624",
		"org_party_order_id": partyOrderID,
	})
	assertDataCode(t, app, refund, "00000100")
	if got := stringValue(refund.Data["org_req_seq_id"]); got != "REQ-AGG-LOCATOR" {
		t.Fatalf("org_party_order_id refund org_req_seq_id = %s, want REQ-AGG-LOCATOR; data=%+v", got, refund.Data)
	}
}

func TestAggregationCloseFlowAndPaidGuard(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	create := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-CLOSE-AGG",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.30",
		"goods_desc": "close aggregation",
	})
	assertDataCode(t, app, create, "00000100")
	app.advanceClock(61 * time.Second)

	closeResp := postGateway(t, app, handler, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CL-AGG-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-CLOSE-AGG",
	})
	assertDataCode(t, app, closeResp, "00000000")
	if got := stringValue(closeResp.Data["trans_stat"]); got != "P" {
		t.Fatalf("close trans_stat = %s, want P", got)
	}
	closeQuery1 := postGateway(t, app, handler, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date":       "20260701",
		"req_seq_id":     "CO-REQ-CLOSE-AGG-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-CLOSE-AGG",
	})
	if got := stringValue(closeQuery1.Data["trans_stat"]); got != "P" {
		t.Fatalf("first close query trans_stat = %s, want P", got)
	}
	if got := stringValue(closeQuery1.Data["orgTransStat"]); got != "P" {
		t.Fatalf("first close query orgTransStat = %s, want P", got)
	}
	closeQuery2 := postGateway(t, app, handler, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-CLOSE-AGG",
		"product_id":     "CLOSEPROD",
		"req_date":       "20260701",
		"req_seq_id":     "CO-REQ-CLOSE-AGG",
	})
	if got := stringValue(closeQuery2.Data["trans_stat"]); got != "S" {
		t.Fatalf("second close query trans_stat = %s, want S", got)
	}
	if got := stringValue(closeQuery2.Data["org_trans_stat"]); got != "F" {
		t.Fatalf("second close query org_trans_stat = %s, want F", got)
	}
	if got := stringValue(closeQuery2.Data["orgTransStat"]); got != "F" {
		t.Fatalf("second close query orgTransStat = %s, want F", got)
	}
	if got := stringValue(closeQuery2.Data["transStat"]); got != "S" {
		t.Fatalf("second close query transStat = %s, want S", got)
	}
	if got := stringValue(closeQuery2.Data["subRespCode"]); got != "00000000" {
		t.Fatalf("second close query subRespCode = %s, want 00000000", got)
	}
	if got := stringValue(closeQuery2.Data["subRespDesc"]); got != "查询成功" {
		t.Fatalf("second close query subRespDesc = %s, want 查询成功", got)
	}
	if got := stringValue(closeQuery2.Data["reqSeqId"]); got != "CO-REQ-CLOSE-AGG" {
		t.Fatalf("second close query reqSeqId = %s, want CO-REQ-CLOSE-AGG", got)
	}
	if got := stringValue(closeQuery2.Data["productId"]); got != "CLOSEPROD" {
		t.Fatalf("second close query productId = %s, want CLOSEPROD", got)
	}

	paid := createPaidAggregationPayment(t, app, handler, "REQ-CLOSE-PAID", "0.30")
	paidClose := postGateway(t, app, handler, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CL-AGG-PAID",
		"huifu_id":       paid.HuifuID,
		"org_req_date":   paid.ReqDate,
		"org_req_seq_id": paid.ReqSeqID,
	})
	assertDataCode(t, app, paidClose, "23000000")
}

func TestHostingRefundCloseAndSplitpay(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	control := app.controlHandler()
	hosting := createPaidHostingPayment(t, app, handler, control, "REQ-HOST-OPS", "1.20")

	refund := postGateway(t, app, handler, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "RF-HOST-1",
		"huifu_id":       hosting.HuifuID,
		"ord_amt":        "0.50",
		"org_req_date":   hosting.ReqDate,
		"org_req_seq_id": hosting.ReqSeqID,
	})
	assertDataCode(t, app, refund, "00000000")
	missingRefundQueryFields := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"huifu_id":       hosting.HuifuID,
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-HOST-1",
	})
	assertDataCode(t, app, missingRefundQueryFields, "LS000002")
	refundQueryReq := map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "QRY-RF-HOST-1",
		"huifu_id":       hosting.HuifuID,
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-HOST-1",
	}
	postGateway(t, app, handler, "/v2/trade/hosting/payment/queryRefundInfo", refundQueryReq)
	refundQuery2 := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryRefundInfo", refundQueryReq)
	if got := stringValue(refundQuery2.Data["trans_stat"]); got != "S" {
		t.Fatalf("hosting refund query trans_stat = %s, want S", got)
	}

	openHosting := createHostingPayment(t, app, handler, "REQ-HOST-CLOSE", "0.80")
	closeResp := postGateway(t, app, handler, "/v2/trade/hosting/payment/close", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CL-HOST-1",
		"huifu_id":       openHosting.HuifuID,
		"org_req_date":   openHosting.ReqDate,
		"org_req_seq_id": openHosting.ReqSeqID,
	})
	assertDataCode(t, app, closeResp, "00000000")
	for key, want := range map[string]string{
		"resp_desc":      "操作成功",
		"org_trans_stat": "F",
		"trans_stat":     "S",
		"close_stat":     "S",
	} {
		if got := stringValue(closeResp.Data[key]); got != want {
			t.Fatalf("hosting close %s = %s, want %s", key, got, want)
		}
	}
	closeQuery := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByOriginal(openHosting, "QRY-HOST-CLOSE-STATE"))
	if got := stringValue(closeQuery.Data["close_stat"]); got != "S" {
		t.Fatalf("hosting query close_stat = %s, want S", got)
	}
	if got := stringValue(closeQuery.Data["trans_stat"]); got != "F" {
		t.Fatalf("hosting query trans_stat = %s, want F", got)
	}
	if got := stringValue(closeQuery.Data["org_trans_stat"]); got != "F" {
		t.Fatalf("hosting query org_trans_stat = %s, want F", got)
	}
	if got := stringValue(closeQuery.Data["bank_code"]); got != "CLOSED" {
		t.Fatalf("hosting query bank_code = %s, want CLOSED", got)
	}
	if got := stringValue(closeQuery.Data["bank_desc"]); got != "交易已关单" {
		t.Fatalf("hosting query bank_desc = %s, want 交易已关单", got)
	}

	ordinaryQuery := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByOriginal(hosting, "QRY-HOST-SPLITPAY-ORDINARY"))
	if _, ok := ordinaryQuery.Data["trans_list"]; ok {
		t.Fatal("ordinary queryorderinfo unexpectedly returned trans_list")
	}
	missingSplitpayFields := postGateway(t, app, handler, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"huifu_id":       hosting.HuifuID,
		"org_req_date":   hosting.ReqDate,
		"org_req_seq_id": hosting.ReqSeqID,
	})
	assertDataCode(t, app, missingSplitpayFields, "LS000002")
	splitpay := postGateway(t, app, handler, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"huifu_id":       hosting.HuifuID,
		"req_date":       "20260630",
		"req_seq_id":     "REQ-HOST-SPLITPAY-QRY-TEST",
		"org_req_date":   hosting.ReqDate,
		"org_req_seq_id": hosting.ReqSeqID,
	})
	expectedProductID := firstNonEmpty(app.creds.ProductID, "MYPAY")
	for key, want := range map[string]string{
		"resp_desc":        "查询成功",
		"product_id":       expectedProductID,
		"req_date":         "20260630",
		"req_seq_id":       "REQ-HOST-SPLITPAY-QRY-TEST",
		"order_stat":       "6",
		"business_variant": "hosting.splitpay",
	} {
		if got := stringValue(splitpay.Data[key]); got != want {
			t.Fatalf("splitpay %s = %s, want %s; data=%+v", key, got, want, splitpay.Data)
		}
	}
	transListRaw := stringValue(splitpay.Data["trans_list"])
	if transListRaw == "" {
		t.Fatalf("splitpay response missing trans_list: %+v", splitpay.Data)
	}
	var transList []map[string]any
	if err := json.Unmarshal([]byte(transListRaw), &transList); err != nil {
		t.Fatalf("splitpay trans_list is not JSON array string: %v; raw=%s", err, transListRaw)
	}
	if len(transList) != 2 {
		t.Fatalf("splitpay trans_list length = %d, want 2; list=%+v", len(transList), transList)
	}
	if got := stringValue(transList[0]["pay_type"]); got != "A_NATIVE" {
		t.Fatalf("splitpay first pay_type = %s, want A_NATIVE", got)
	}
	if got := stringValue(transList[1]["pay_type"]); got != "T_MINIAPP" {
		t.Fatalf("splitpay second pay_type = %s, want T_MINIAPP", got)
	}
	for i, item := range transList {
		if got := stringValue(item["trans_stat"]); got != "S" {
			t.Fatalf("splitpay item %d trans_stat = %s, want S", i, got)
		}
	}
	if _, err := parseJSONStringObject(stringValue(transList[0]["alipay_response"])); err != nil {
		t.Fatalf("splitpay alipay_response is not JSON object string: %v", err)
	}
	if _, err := parseJSONStringObject(stringValue(transList[1]["wx_response"])); err != nil {
		t.Fatalf("splitpay wx_response is not JSON object string: %v", err)
	}
}

func TestHostingQueryOfficialOrderStatAndPartyOrderLocator(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	control := app.controlHandler()
	payment := createHostingPayment(t, app, handler, "REQ-HOST-ORDER-STAT", "1.00")

	preOrderQuery := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date":     payment.ReqDate,
		"req_seq_id":   "QRY-HOST-ORDER-STAT-PREORDER",
		"pre_order_id": payment.PreOrderID,
	})
	assertDataCode(t, app, preOrderQuery, "LS000004")
	missingHuifuQuery := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date":       payment.ReqDate,
		"req_seq_id":     "QRY-HOST-ORDER-STAT-NO-HUIFU",
		"org_req_date":   payment.ReqDate,
		"org_req_seq_id": payment.ReqSeqID,
	})
	assertDataCode(t, app, missingHuifuQuery, "LS000004")

	pending := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByOriginal(payment, "QRY-HOST-ORDER-STAT-PENDING"))
	assertDataCode(t, app, pending, "00000000")
	partyOrderID := stringValue(pending.Data["party_order_id"])
	if partyOrderID == "" {
		t.Fatalf("hosting query missing party_order_id: %+v", pending.Data)
	}
	if got := stringValue(pending.Data["order_stat"]); got != "2" {
		t.Fatalf("pending hosting order_stat = %s, want 2; data=%+v", got, pending.Data)
	}

	partyOnly := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByParty(payment, "QRY-HOST-ORDER-STAT-PARTY", partyOrderID))
	assertDataCode(t, app, partyOnly, "00000000")
	if got := stringValue(partyOnly.Data["req_seq_id"]); got == "" {
		t.Fatalf("party_order_id query missing req_seq_id: %+v", partyOnly.Data)
	}

	code, body := postAdminJSON(t, app, control, "/__admin/hosting/success", map[string]any{"pre_order_id": payment.PreOrderID})
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("/__admin/hosting/success status = %d body=%+v", code, body)
	}
	success := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByParty(payment, "QRY-HOST-ORDER-STAT-SUCCESS", partyOrderID))
	assertDataCode(t, app, success, "00000000")
	if got := stringValue(success.Data["trans_stat"]); got != "S" {
		t.Fatalf("success hosting trans_stat = %s, want S; data=%+v", got, success.Data)
	}
	if got := stringValue(success.Data["order_stat"]); got != "1" {
		t.Fatalf("success hosting order_stat = %s, want 1; data=%+v", got, success.Data)
	}
}

func TestHostingRefundChannelProjectionFromLatestLogs(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	control := app.controlHandler()
	preorder := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":     "REQ-HOST-RF-WX-ORIG",
		"req_date":       "20260701",
		"huifu_id":       "6666000100000001",
		"pre_order_type": "1",
		"trans_amt":      "0.05",
		"goods_desc":     "hosting refund channel original",
		"hosting_data":   `{"project_title":"local refund project","project_id":"PROJECT-HOST-RF-001","request_type":"P","private_info":"local refund private"}`,
		"wx_data":        `{"sub_appid":"wx-local-refund","body":"hosting refund channel original"}`,
	})
	assertDataCode(t, app, preorder, "00000000")
	preOrderID := stringValue(preorder.Data["pre_order_id"])
	getControlJSON(t, control, "/__merchant/hosting/callback?pre_order_id="+preOrderID)
	postControlJSON(t, app, control, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": preOrderID})
	query := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date":       "20260701",
		"req_seq_id":     "QRY-HOST-RF-WX-ORIG",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260701",
		"org_req_seq_id": "REQ-HOST-RF-WX-ORIG",
	})
	assertDataCode(t, app, query, "00000000")
	if got := stringValue(query.Data["trans_stat"]); got != "S" {
		t.Fatalf("original hosting query trans_stat = %s, want S", got)
	}

	refund := postGateway(t, app, handler, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"product_id":           "MYPAY",
		"req_seq_id":           "REQ-HOST-RF-WX",
		"req_date":             "20260701",
		"huifu_id":             "6666000100000001",
		"ord_amt":              "0.05",
		"org_req_date":         "20260701",
		"org_req_seq_id":       "REQ-HOST-RF-WX-ORIG",
		"terminal_device_data": `{"device_type":"4"}`,
		"risk_check_data":      `{"risk_mng_info":{"sub_trade_type":"4300"},"ip_address":"127.0.0.1"}`,
		"bank_info_data":       `{"card_acct_type":"P","bank_card_no":""}`,
		"notify_url":           "https://example.invalid/hosting-refund-notify",
	})
	assertDataCode(t, app, refund, "00000000")
	for key, want := range map[string]string{
		"product_id":   "MYPAY",
		"trans_stat":   "P",
		"bank_code":    "00000100",
		"bank_message": "交易正在处理中",
		"fee_amt":      "0.03",
		"pay_channel":  "T",
	} {
		if got := stringValue(refund.Data[key]); got != want {
			t.Fatalf("refund %s = %s, want %s; data=%+v", key, got, want, refund.Data)
		}
	}
	wxRefund, err := parseJSONStringObject(stringValue(refund.Data["wx_response"]))
	if err != nil {
		t.Fatalf("refund wx_response is not JSON object string: %v", err)
	}
	if got := stringValue(wxRefund["cash_refund_fee"]); got != "0.05" {
		t.Fatalf("refund wx_response.cash_refund_fee = %s, want 0.05", got)
	}

	queryReq := map[string]any{
		"product_id":     "MYPAY",
		"req_date":       "20260701",
		"req_seq_id":     "QRY-HOST-RF-WX",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260701",
		"org_req_seq_id": "REQ-HOST-RF-WX",
	}
	postGateway(t, app, handler, "/v2/trade/hosting/payment/queryRefundInfo", queryReq)
	refundQuery := postGateway(t, app, handler, "/v2/trade/hosting/payment/queryRefundInfo", queryReq)
	assertDataCode(t, app, refundQuery, "00000000")
	for key, want := range map[string]string{
		"product_id":     "MYPAY",
		"trans_stat":     "S",
		"bank_code":      "SUCCESS",
		"bank_message":   "退款成功",
		"fee_amt":        "0.03",
		"actual_ref_amt": "0.05",
		"pay_channel":    "T",
	} {
		if got := stringValue(refundQuery.Data[key]); got != want {
			t.Fatalf("refund query %s = %s, want %s; data=%+v", key, got, want, refundQuery.Data)
		}
	}
	if stringValue(refundQuery.Data["org_party_order_id"]) == "" || stringValue(refundQuery.Data["org_out_order_id"]) == "" || stringValue(refundQuery.Data["trans_finish_time"]) == "" {
		t.Fatalf("refund query missing original/order projection: %+v", refundQuery.Data)
	}
	if _, exists := refundQuery.Data["acct_split_bunch"]; exists {
		t.Fatalf("non-split 1.6.0 hosting refund query must not fabricate acct_split_bunch, got %v", refundQuery.Data["acct_split_bunch"])
	}
	splitFeeInfo, err := parseJSONStringObject(stringValue(refundQuery.Data["split_fee_info"]))
	if err != nil {
		t.Fatalf("refund query split_fee_info is not JSON object string: %v", err)
	}
	if details, ok := splitFeeInfo["split_fee_details"].([]any); !ok || len(details) != 0 {
		t.Fatalf("non-split hosting refund query split_fee_info.split_fee_details = %+v, want empty list", splitFeeInfo["split_fee_details"])
	}
}

func TestGatewayFaultInjectionAndIdempotency(t *testing.T) {
	app := newTestApp(t)
	app.faultTimeoutDelay = time.Millisecond
	handler := app.gatewayHandler()

	businessFail := map[string]any{
		"req_seq_id":       "REQ-FAULT-BIZ",
		"req_date":         "20260624",
		"huifu_id":         "6666000100000001",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "0.01",
		"goods_desc":       "fault business",
		"sandbox_scenario": "BUSINESS_FAIL",
	}
	failResp := postGateway(t, app, handler, "/v4/trade/payment/create", businessFail)
	assertDataCode(t, app, failResp, "LS200001")

	base := map[string]any{
		"req_seq_id": "REQ-IDEMP-1",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.01",
		"goods_desc": "idempotency",
	}
	first := postGateway(t, app, handler, "/v4/trade/payment/create", base)
	replay := postGateway(t, app, handler, "/v4/trade/payment/create", base)
	if stringValue(first.Data["hf_seq_id"]) != stringValue(replay.Data["hf_seq_id"]) {
		t.Fatalf("idempotent replay returned a different hf_seq_id: %v vs %v", first.Data, replay.Data)
	}
	conflictData := map[string]any{}
	for key, value := range base {
		conflictData[key] = value
	}
	conflictData["trans_amt"] = "0.02"
	conflict := postGateway(t, app, handler, "/v4/trade/payment/create", conflictData)
	assertDataCode(t, app, conflict, "LS000006")

	status, _ := postGatewayRaw(t, app, handler, "/v4/trade/payment/create", base, map[string]string{"jpt-x-sandbox-scenario": "FAULT-500"})
	if status != http.StatusInternalServerError {
		t.Fatalf("FAULT-500 status = %d, want 500", status)
	}
	status, _ = postGatewayRaw(t, app, handler, "/v4/trade/payment/create", base, map[string]string{"jpt-x-sandbox-scenario": "TIMEOUT"})
	if status != http.StatusGatewayTimeout {
		t.Fatalf("TIMEOUT status = %d, want 504", status)
	}
}

func TestControlSecurityRequiresCSRFAndLocalOrigin(t *testing.T) {
	app := newTestApp(t)
	handler := app.controlHandler()

	body, _ := json.Marshal(map[string]any{"pre_order_id": "PO-UNKNOWN"})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__merchant/hosting/confirm", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d, want 403", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__health/ready", nil)
	req.Header.Set("Origin", "https://example.com")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("external Origin status = %d, want 403", rec.Code)
	}
}

func TestHealthReadyRedactsControlSecrets(t *testing.T) {
	app := newTestApp(t)
	handler := app.controlHandler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__health/ready", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("ready status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, leaked := range []string{app.adminToken, app.csrfToken, app.webhookEndpointKey} {
		if leaked != "" && strings.Contains(body, leaked) {
			t.Fatalf("ready leaked control secret %q: %s", leaked, body)
		}
	}
}

func TestNextIDUsesLetterSeparator(t *testing.T) {
	id := nextID("HF")
	if strings.Contains(id, ".") {
		t.Fatalf("nextID contains dot: %s", id)
	}
	if !regexp.MustCompile(`^HF[0-9]{14}N[0-9]{9}$`).MatchString(id) {
		t.Fatalf("nextID format = %s, want prefix + yyyyMMddHHmmss + N + nanoseconds", id)
	}
}

func TestDeclarationDeclineStopsOnlyFromSameOrigin(t *testing.T) {
	app := newTestApp(t)
	stopped := make(chan struct{}, 1)
	app.shutdown = func() { stopped <- struct{}{} }
	handler := app.controlHandler()

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__ui/declaration/decline", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Origin", "http://127.0.0.1:9999")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-port decline status = %d, want 403", rec.Code)
	}
	select {
	case <-stopped:
		t.Fatal("cross-origin decline stopped service")
	default:
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__ui/declaration/decline", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Origin", "http://127.0.0.1")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("same-origin decline status = %d body=%s", rec.Code, rec.Body.String())
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("same-origin decline did not stop service")
	}
}

func TestUpdateCheckEndpointReportsAvailableVersion(t *testing.T) {
	sha := strings.Repeat("a", 64)
	var updateServer *httptest.Server
	updateServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"schema_version":       "1.0",
			"name":                 appName,
			"channel":              "preview",
			"latest_version":       "1.0.2",
			"contract_bundle":      contractBundle,
			"source_skill_version": skillVersion,
			"release_notes_url":    "https://paas.huifu.com/docs/devtools/#/skillsv1_0",
			"download_page_url":    "https://paas.huifu.com/docs/devtools/#/skillsv1_0",
			"downloads": map[string]any{
				updatePlatformKey(): map[string]any{
					"name":       "hf-payment-local-sandbox_1.0.2_" + strings.ReplaceAll(runtimeOSArch(), "/", "_") + ".tar.gz",
					"url":        updateServer.URL + "/hf-payment-local-sandbox.tar.gz",
					"sha256":     sha,
					"size_bytes": 12345,
				},
			},
		})
	}))
	defer updateServer.Close()

	app := newTestAppWithOptions(t, AppOptions{UpdateIndexURL: updateServer.URL + "/hf-payment-local-sandbox-latest.json"})
	handler := app.controlHandler()
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__ui/update/check", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("update check status = %d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, leaked := range []string{app.adminToken, app.csrfToken, app.webhookEndpointKey} {
		if leaked != "" && strings.Contains(body, leaked) {
			t.Fatalf("update check leaked control secret %q: %s", leaked, body)
		}
	}
	var result map[string]any
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatalf("decode update result: %v", err)
	}
	if result["update_available"] != true {
		t.Fatalf("update_available = %v, want true; body=%s", result["update_available"], body)
	}
	if result["platform_supported"] != true {
		t.Fatalf("platform_supported = %v, want true; body=%s", result["platform_supported"], body)
	}
	download, ok := result["download"].(map[string]any)
	if !ok {
		t.Fatalf("missing download: %+v", result)
	}
	if got := stringValue(download["sha256"]); got != sha {
		t.Fatalf("download sha256 = %s, want %s", got, sha)
	}
}

func TestControlUIDashboardAndStateRedaction(t *testing.T) {
	app := newTestApp(t)
	app.gatewayBaseURL = "http://127.0.0.1:8766"
	uiPay := &Payment{
		Kind:          "aggregation",
		HuifuID:       "6666000100000001",
		ReqDate:       "20260624",
		ReqSeqID:      "REQ-UI",
		HFSeqID:       "HF-UI",
		TradeType:     "A_NATIVE",
		TransAmt:      "0.01",
		GoodsDesc:     "ui test",
		NotifyURL:     "http://127.0.0.1:9000/notify?secret=value",
		RequestDigest: "sha256:test",
		State:         "P",
	}
	app.storePaymentLocked(uiPay)
	app.storeRefundLocked(&RefundOperation{
		Kind:            "aggregation",
		HuifuID:         "6666000100000001",
		ReqDate:         "20260624",
		ReqSeqID:        "RF-UI",
		PaymentReqSeqID: "REQ-UI",
		OrdAmt:          "0.01",
		State:           "S",
	})
	app.storeCloseLocked(uiPay, &CloseOperation{
		Kind:            "aggregation",
		HuifuID:         "6666000100000001",
		ReqDate:         "20260624",
		ReqSeqID:        "CL-UI",
		PaymentReqSeqID: "REQ-UI",
		State:           "P",
	})
	app.record("ui.test", "/test", "REQ-UI", map[string]any{
		"target": "http://127.0.0.1:9000/webhook?token=value",
	})
	app.events = append(app.events, Event{
		Time:       time.Now().UTC().Format(time.RFC3339Nano),
		Type:       "ui.secret_top_fields",
		Endpoint:   "http://127.0.0.1:9000/event?token=ui-top-leak",
		EntityID:   "Authorization: Bearer ui-top-leak",
		ScenarioID: "token: ui-top-leak",
		Details: map[string]any{
			"note": "top field redaction",
		},
	})
	app.notifications = append(app.notifications, NotificationDelivery{
		ID:              "ND-UI",
		PaymentReqSeqID: "REQ-UI",
		Target:          "http://127.0.0.1:9000/notify?token=value",
		TargetRedacted:  "http://127.0.0.1:9000/notify?REDACTED",
		Status:          "blocked",
		ExpectedACK:     expectedNotifyACK("REQ-UI"),
		Error:           "Authorization: Bearer ui-top-leak",
		Diagnosis:       "token: ui-top-leak",
	})
	app.webhooks = append(app.webhooks, WebhookDelivery{
		ID:             "WD-UI",
		EventType:      webhookEventPayment,
		EntityID:       "REQ-UI",
		Target:         "http://127.0.0.1:9000/webhook?token=value",
		TargetRedacted: "http://127.0.0.1:9000/webhook?REDACTED",
		Status:         "blocked",
		Error:          "-----BEGIN CERTIFICATE-----\nui-top-leak\n-----END CERTIFICATE-----",
		Diagnosis:      "Bearer ui-top-leak",
	})
	app.securityFindings = append(app.securityFindings, SecurityFinding{
		Type:           "notify_target_blocked",
		Severity:       "high",
		Target:         "http://127.0.0.1:9000/notify?token=value",
		TargetRedacted: "http://127.0.0.1:9000/notify?REDACTED",
		Reason:         "test",
	})
	handler := app.controlHandler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("control UI status = %d, want 200", rec.Code)
	}
	html := rec.Body.String()
	if !strings.Contains(html, "汇付支付本地沙箱服务") || !strings.Contains(html, "/__asset/huifu-logo.png") || !strings.Contains(html, "supportModal") {
		t.Fatalf("control UI did not render dashboard HTML: %s", rec.Body.String())
	}
	for _, want := range []string{"usageModal", "exportCredentialsBtn", "导出凭证", "使用说明", "workspaceTabs", "scrollTopBtn", "data-delivery-channel", "requestLogTable", "logDetailModal", "复制 JSON", "webhookTargetInput", "saveWebhookTargetBtn", "showWebhookKeyBtn", "webhook_endpoint_key", "hfps/1.3.1;sandbox/1.0.1"} {
		if !strings.Contains(html, want) {
			t.Fatalf("control UI missing %q: %s", want, html)
		}
	}
	for _, forbidden := range []string{"copyCredentialCommandBtn", "credentialCommand", "credentials export --credential-profile"} {
		if strings.Contains(html, forbidden) {
			t.Fatalf("control UI still contains command export affordance %q: %s", forbidden, html)
		}
	}

	for _, asset := range []string{"huifu-logo.png", "support-groups.png"} {
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__asset/"+asset, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("asset %s status = %d body=%s", asset, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Type"); got != "image/png" {
			t.Fatalf("asset %s content-type = %s, want image/png", asset, got)
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("asset %s response body is empty", asset)
		}
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__ui/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("UI state status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, leaked := range []string{"secret=value", "token=value", "ui-top-leak", app.adminToken, app.csrfToken, app.webhookEndpointKey} {
		if strings.Contains(body, leaked) {
			t.Fatalf("UI state leaked %q: %s", leaked, body)
		}
	}
	if !strings.Contains(body, "REDACTED") {
		t.Fatalf("UI state did not include redacted targets: %s", body)
	}
	var snapshot map[string]any
	if err := json.Unmarshal([]byte(body), &snapshot); err != nil {
		t.Fatalf("decode UI state: %v", err)
	}
	ready, ok := snapshot["ready"].(map[string]any)
	if !ok {
		t.Fatalf("UI state missing ready: %+v", snapshot)
	}
	if got := stringValue(ready["gateway_url"]); got != app.gatewayBaseURL {
		t.Fatalf("gateway_url = %s, want %s", got, app.gatewayBaseURL)
	}
	if got := stringValue(ready["sandbox_skill_source"]); got != sandboxSkillSource {
		t.Fatalf("sandbox_skill_source = %s, want %s", got, sandboxSkillSource)
	}
	if got := snapshot["refund_state_counts"].(map[string]any)["S"]; got != float64(1) {
		t.Fatalf("refund success count = %v, want 1", got)
	}
	refundRows, ok := snapshot["refunds"].([]any)
	if !ok || len(refundRows) != 1 {
		t.Fatalf("UI state refund rows = %+v, want one row", snapshot["refunds"])
	}
	refundRow, ok := refundRows[0].(map[string]any)
	if !ok {
		t.Fatalf("UI state refund row has unexpected shape: %+v", refundRows[0])
	}
	if got := stringValue(refundRow["settled_status"]); got != "已完成" {
		t.Fatalf("refund settled_status = %s, want 已完成", got)
	}
	if got := snapshot["close_state_counts"].(map[string]any)["P"]; got != float64(1) {
		t.Fatalf("close processing count = %v, want 1", got)
	}
}

func TestAdminCredentialExportRequiresAuthAndCSRF(t *testing.T) {
	app := newTestAppWithOptions(t, AppOptions{CredentialProfile: officialDemoProfileName})
	app.gatewayBaseURL = "http://127.0.0.1:8766"
	handler := app.controlHandler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/credentials/export", bytes.NewReader([]byte("{}"))))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized export status = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/credentials/export", bytes.NewReader([]byte("{}")))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF export status = %d, want 403", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__admin/credentials/export", nil)
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET export status = %d, want 405", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/credentials/export", bytes.NewReader([]byte("{}")))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized export status = %d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Content-Disposition"); !strings.Contains(got, `filename="sandbox-credentials.json"`) {
		t.Fatalf("Content-Disposition = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode credential export: %v body=%s", err, rec.Body.String())
	}
	wantKeys := []string{"gateway_url", "sys_id", "product_id", "huifu_id", "skill_source", "merchant_private_key", "merchant_public_key", "webhook_endpoint_key", "signature_model", "usage"}
	if len(payload) != len(wantKeys) {
		t.Fatalf("credential export should be flat project config keys only, got %+v", payload)
	}
	for _, field := range wantKeys {
		if strings.TrimSpace(stringValue(payload[field])) == "" {
			t.Fatalf("credential export missing %s: %+v", field, payload)
		}
	}
	if stringValue(payload["sys_id"]) != officialDemoSysID || stringValue(payload["product_id"]) != officialDemoProductID {
		t.Fatalf("official-demo ids mismatch: %+v", payload)
	}
	if stringValue(payload["gateway_url"]) != app.gatewayBaseURL {
		t.Fatalf("gateway_url = %s, want %s", payload["gateway_url"], app.gatewayBaseURL)
	}
	if stringValue(payload["huifu_id"]) != "6666000100000001" {
		t.Fatalf("huifu_id = %s", payload["huifu_id"])
	}
	if stringValue(payload["skill_source"]) != sandboxSkillSource {
		t.Fatalf("skill_source = %s, want %s", payload["skill_source"], sandboxSkillSource)
	}
	if stringValue(payload["webhook_endpoint_key"]) != app.webhookEndpointKey {
		t.Fatalf("webhook_endpoint_key mismatch")
	}
	merchantPrivateKey := stringValue(payload["merchant_private_key"])
	merchantPublicKey := stringValue(payload["merchant_public_key"])
	if strings.Contains(merchantPrivateKey, "BEGIN ") || strings.Contains(merchantPublicKey, "BEGIN ") || strings.Contains(merchantPrivateKey, "\n") || strings.Contains(merchantPublicKey, "\n") {
		t.Fatalf("official SDK key fields should be headerless Base64: %+v", payload)
	}
	if strings.Contains(rec.Body.String(), "merchant_private_pem") || strings.Contains(rec.Body.String(), "huifu_public_pem") {
		t.Fatalf("credential export should not contain PEM compatibility fields: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "merchant_config") || strings.Contains(rec.Body.String(), "sandbox_config") || strings.Contains(rec.Body.String(), "field_usage") || strings.Contains(rec.Body.String(), "export_schema") || strings.Contains(rec.Body.String(), "watermark") || strings.Contains(rec.Body.String(), "profile") {
		t.Fatalf("credential export should not contain duplicate metadata or nested sections: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "huifu_public_key") || strings.Contains(rec.Body.String(), "商户项目配置") || strings.Contains(rec.Body.String(), "沙箱侧信息") {
		t.Fatalf("credential export should use English keys and merchant_public_key naming: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "merchant_private_key_format") || strings.Contains(rec.Body.String(), "merchant_public_key_format") || strings.Contains(rec.Body.String(), "huifu_id_hint") {
		t.Fatalf("credential export should not contain removed helper fields: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "local_response_public_pem") {
		t.Fatalf("credential export should not contain local_response_public_pem: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "sandbox_public_pem") {
		t.Fatalf("credential export should not contain a second public key alias: %s", rec.Body.String())
	}
	responseData := map[string]any{"resp_code": "00000000", "req_seq_id": "EXPORT-SIGN-001"}
	responseSign, err := signData(responseData, app.creds.GatewayPrivate)
	if err != nil {
		t.Fatal(err)
	}
	exportedMerchantPrivate, err := parsePrivateKeyMaterial(merchantPrivateKey)
	if err != nil {
		t.Fatalf("parse exported merchant_private_key: %v", err)
	}
	requestData := map[string]any{"req_seq_id": "EXPORT-SIGN-REQ-001", "huifu_id": "6666000100000001"}
	requestSign, err := signData(requestData, exportedMerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyData(requestData, requestSign, app.creds.MerchantPublic); err != nil {
		t.Fatalf("exported merchant_private_key should sign requests verified by sandbox merchant public key: %v", err)
	}
	exportedMerchantPublicSDK, err := parsePublicKeyMaterial(merchantPublicKey)
	if err != nil {
		t.Fatalf("parse exported merchant_public_key: %v", err)
	}
	if err := verifyData(responseData, responseSign, exportedMerchantPublicSDK); err != nil {
		t.Fatalf("exported merchant_public_key should verify sandbox response signature: %v", err)
	}
}

func TestAdminWebhookTargetConfigurationRequiresAuthAndRedactsState(t *testing.T) {
	app := newTestApp(t)
	handler := app.controlHandler()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()
	target := receiver.URL + "/webhook?secret=value"

	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/webhook-targets", bytes.NewReader([]byte(`{"target":"`+target+`"}`)))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized webhook target status = %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/webhook-targets", bytes.NewReader([]byte(`{"target":"`+target+`"}`)))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF webhook target status = %d, want 403", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/webhook-targets", bytes.NewReader([]byte(`{"target":"http://example.com/webhook"}`)))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("external webhook target status = %d, want 400 body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/webhook-targets", bytes.NewReader([]byte(`{"target":"`+target+`"}`)))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("webhook target status = %d body=%s", rec.Code, rec.Body.String())
	}
	if len(app.webhookTargetsSnapshot()) != 1 {
		t.Fatalf("webhook target count = %d, want 1", len(app.webhookTargetsSnapshot()))
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__ui/state", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("UI state status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, "secret=value") {
		t.Fatalf("UI state leaked webhook target query: %s", body)
	}
	var snapshot map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &snapshot); err != nil {
		t.Fatalf("decode UI state: %v", err)
	}
	ready := snapshot["ready"].(map[string]any)
	if got := ready["webhook_target_count"]; got != float64(1) {
		t.Fatalf("webhook_target_count = %v, want 1", got)
	}
	targets, ok := ready["webhook_targets"].([]any)
	if !ok || len(targets) != 1 || !strings.Contains(stringValue(targets[0]), "REDACTED") {
		t.Fatalf("webhook_targets not redacted: %+v", ready["webhook_targets"])
	}
}

func TestAdminSessionAndReportRequireAuthAndCSRF(t *testing.T) {
	app := newTestApp(t)
	handler := app.controlHandler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__admin/session", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized session status = %d, want 401", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__admin/session", nil)
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized session status = %d body=%s", rec.Code, rec.Body.String())
	}
	var session map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if stringValue(session["csrf_token"]) != app.csrfToken {
		t.Fatalf("session csrf mismatch: %+v", session)
	}

	req = httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__admin/report", nil)
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET report status = %d, want 405", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/report", bytes.NewReader([]byte("{}")))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF report status = %d, want 403", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/report", bytes.NewReader([]byte("{}")))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("authorized report status = %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAdminManualDeliverySendsNotifyAndWebhook(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	handler := app.controlHandler()

	var notifyPayloads []map[string]any
	var webhookPayloads []map[string]any
	var webhookSigns []string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/notify":
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse notify form: %v", err)
			}
			respData := r.Form.Get("resp_data")
			sign := r.Form.Get("sign")
			if err := verifyRaw(respData, sign, app.creds.GatewayPublic); err != nil {
				t.Errorf("manual notify signature invalid: %v", err)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(respData), &payload); err != nil {
				t.Errorf("decode notify resp_data: %v", err)
			}
			notifyPayloads = append(notifyPayloads, payload)
			_, _ = w.Write([]byte(expectedNotifyACK(stringValue(payload["req_seq_id"]))))
		case "/webhook":
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read webhook body: %v", err)
			}
			webhookSigns = append(webhookSigns, r.URL.Query().Get("sign"))
			if got, want := r.URL.Query().Get("sign"), webhookSignature(raw, app.webhookEndpointKey); got != want {
				t.Errorf("manual webhook sign = %s, want %s", got, want)
			}
			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Errorf("decode webhook body: %v", err)
			}
			webhookPayloads = append(webhookPayloads, payload)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer receiver.Close()
	if err := app.addWebhookTarget(receiver.URL + "/webhook?secret=redact"); err != nil {
		t.Fatal(err)
	}
	app.storePaymentLocked(&Payment{
		Kind:      "aggregation",
		HuifuID:   "6666000100000001",
		ReqDate:   "20260624",
		ReqSeqID:  "REQ-MANUAL-DELIVERY",
		HFSeqID:   "HF-MANUAL-DELIVERY",
		TransAmt:  "0.01",
		GoodsDesc: "manual delivery",
		NotifyURL: receiver.URL + "/notify?secret=redact",
		State:     "P",
	})

	postAdminDeliver := func(payload map[string]any) (int, map[string]any) {
		raw, _ := json.Marshal(payload)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/deliver", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+app.adminToken)
		req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode admin delivery response: %v body=%s", err, rec.Body.String())
		}
		return rec.Code, body
	}

	code, body := postAdminDeliver(map[string]any{
		"channel":     "notify",
		"entity_type": "payment",
		"req_seq_id":  "REQ-MANUAL-DELIVERY",
		"outcome":     "failure",
	})
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("manual notify response = %d %+v", code, body)
	}
	if len(notifyPayloads) != 1 {
		t.Fatalf("notify payload count = %d, want 1", len(notifyPayloads))
	}
	if got := stringValue(notifyPayloads[0]["trans_stat"]); got != "F" {
		t.Fatalf("manual notify trans_stat = %s, want F", got)
	}
	if got := stringValue(notifyPayloads[0]["resp_code"]); got != "LS200099" {
		t.Fatalf("manual notify resp_code = %s, want LS200099", got)
	}
	notifyResponseRaw, _ := json.Marshal(body)
	if strings.Contains(string(notifyResponseRaw), "secret=redact") {
		t.Fatalf("manual notify response leaked raw target: %s", notifyResponseRaw)
	}

	code, body = postAdminDeliver(map[string]any{
		"channel":     "webhook",
		"entity_type": "payment",
		"req_seq_id":  "REQ-MANUAL-DELIVERY",
		"outcome":     "success",
	})
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("manual webhook response = %d %+v", code, body)
	}
	if len(webhookPayloads) != 1 {
		t.Fatalf("webhook payload count = %d, want 1", len(webhookPayloads))
	}
	if got := stringValue(webhookPayloads[0]["trans_stat"]); got != "S" {
		t.Fatalf("manual webhook trans_stat = %s, want S", got)
	}
	if got := stringValue(webhookPayloads[0]["sandbox_manual_outcome"]); got != "success" {
		t.Fatalf("manual webhook outcome = %s, want success", got)
	}
	webhookResponseRaw, _ := json.Marshal(body)
	if strings.Contains(string(webhookResponseRaw), "secret=redact") {
		t.Fatalf("manual webhook response leaked raw target: %s", webhookResponseRaw)
	}
	if strings.Contains(string(webhookResponseRaw), `"sign":`) {
		t.Fatalf("manual webhook response leaked full sign field: %s", webhookResponseRaw)
	}
	if len(webhookSigns) == 1 && webhookSigns[0] != "" && strings.Contains(string(webhookResponseRaw), webhookSigns[0]) {
		t.Fatalf("manual webhook response leaked full sign value: %s", webhookResponseRaw)
	}
}

func TestAdminHostingSuccessSettlesHostingPayment(t *testing.T) {
	app := newTestApp(t)
	control := app.controlHandler()
	gateway := app.gatewayHandler()
	payment := createHostingPayment(t, app, gateway, "REQ-HOST-ADMIN-SUCCESS", "0.20")

	code, body := postAdminJSON(t, app, control, "/__admin/hosting/success", map[string]any{
		"pre_order_id": payment.PreOrderID,
	})
	if code != http.StatusOK || body["ok"] != true {
		t.Fatalf("hosting success response = %d %+v", code, body)
	}
	app.mu.Lock()
	stored := *app.lookupPaymentByTupleLocked(payment.Kind, payment.HuifuID, payment.ReqDate, payment.ReqSeqID)
	app.mu.Unlock()
	if stored.State != "S" || !stored.HostingConfirmed || !stored.HostingCallbackSeen {
		t.Fatalf("hosting payment was not settled by admin success: %+v", stored)
	}
	query := postGateway(t, app, gateway, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByOriginal(payment, "QRY-HOST-ADMIN-SUCCESS"))
	if got := stringValue(query.Data["trans_stat"]); got != "S" {
		t.Fatalf("query trans_stat after admin success = %s, want S", got)
	}
}

func TestHostingPaymentNotifyUsesOfficialFields(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	control := app.controlHandler()
	gateway := app.gatewayHandler()

	var notifyPayloads []map[string]any
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse notify form: %v", err)
		}
		respData := r.Form.Get("resp_data")
		var payload map[string]any
		if err := json.Unmarshal([]byte(respData), &payload); err != nil {
			t.Errorf("decode hosting notify payload: %v body=%s", err, respData)
		}
		notifyPayloads = append(notifyPayloads, payload)
		_, _ = w.Write([]byte(expectedNotifyACK(stringValue(payload["req_seq_id"]))))
	}))
	defer receiver.Close()

	hostingData := `{"project_title":"Sandbox Project","project_id":"P123","request_type":"P"}`
	preorder := postGateway(t, app, gateway, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":     "REQ-HOST-NOTIFY-FIELDS",
		"req_date":       "20260624",
		"huifu_id":       "6666000100000001",
		"trans_amt":      "0.50",
		"goods_desc":     "hosting notify fields",
		"pre_order_type": "1",
		"trans_type":     "A_NATIVE",
		"hosting_data":   hostingData,
		"notify_url":     receiver.URL + "/notify",
	})
	assertDataCode(t, app, preorder, "00000000")
	postAdminJSON(t, app, control, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(preorder.Data["pre_order_id"])})

	if len(notifyPayloads) != 1 {
		t.Fatalf("hosting notify count = %d, want 1", len(notifyPayloads))
	}
	payload := notifyPayloads[0]
	for key, want := range map[string]string{
		"req_date":   "20260624",
		"req_seq_id": "REQ-HOST-NOTIFY-FIELDS",
		"huifu_id":   "6666000100000001",
		"trans_stat": "S",
		"trans_type": "A_NATIVE",
	} {
		if got := stringValue(payload[key]); got != want {
			t.Fatalf("hosting notify %s = %s, want %s; payload=%+v", key, got, want, payload)
		}
	}
	partyOrderID := stringValue(payload["party_order_id"])
	outTransID := stringValue(payload["out_trans_id"])
	if partyOrderID == "" || len(partyOrderID) > 64 {
		t.Fatalf("hosting notify invalid party_order_id %q", partyOrderID)
	}
	if outTransID == "" || len(outTransID) > 64 {
		t.Fatalf("hosting notify invalid out_trans_id %q", outTransID)
	}
	queried := postGateway(t, app, gateway, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "QRY-HOST-NOTIFY-PARTY",
		"party_order_id": partyOrderID,
	})
	assertDataCode(t, app, queried, "00000000")
	if stringValue(queried.Data["party_order_id"]) != partyOrderID || stringValue(queried.Data["out_trans_id"]) != outTransID || stringValue(queried.Data["pay_type"]) != "A_NATIVE" {
		t.Fatalf("hosting notify locators/pay_type mismatched queryorderinfo: notify=%+v query=%+v", payload, queried.Data)
	}
	if stringValue(payload["hf_seq_id"]) == "" {
		t.Fatalf("hosting notify missing hf_seq_id: %+v", payload)
	}
	if _, ok := payload["order_stat"]; ok {
		t.Fatalf("hosting notify should not include order_stat; payload=%+v", payload)
	}
}

func TestHostingRefundOfficialLocatorsInheritOriginalNotifyURL(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	control := app.controlHandler()
	gateway := app.gatewayHandler()

	var notifyPayloads []map[string]any
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse notify form: %v", err)
		}
		var payload map[string]any
		respData := r.Form.Get("resp_data")
		if err := json.Unmarshal([]byte(respData), &payload); err != nil {
			t.Errorf("decode notify payload: %v body=%s", err, respData)
		}
		notifyPayloads = append(notifyPayloads, payload)
		_, _ = w.Write([]byte(expectedNotifyACK(stringValue(payload["req_seq_id"]))))
	}))
	defer receiver.Close()

	hostingData := `{"project_title":"Sandbox Project","project_id":"P123","request_type":"P"}`
	preorder := postGateway(t, app, gateway, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":     "REQ-HOST-RF-HF",
		"req_date":       "20260624",
		"huifu_id":       "6666000100000001",
		"trans_amt":      "0.50",
		"goods_desc":     "hosting refund official locator",
		"pre_order_type": "1",
		"trans_type":     "A_NATIVE",
		"hosting_data":   hostingData,
		"notify_url":     receiver.URL + "/notify",
	})
	assertDataCode(t, app, preorder, "00000000")
	preOrderID := stringValue(preorder.Data["pre_order_id"])
	postAdminJSON(t, app, control, "/__admin/hosting/success", map[string]any{"pre_order_id": preOrderID})
	payment := postGateway(t, app, gateway, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "QRY-HOST-RF-HF",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-HOST-RF-HF",
	})
	assertDataCode(t, app, payment, "00000000")
	hfSeqID := stringValue(payment.Data["org_hf_seq_id"])
	partyOrderID := stringValue(payment.Data["party_order_id"])
	if hfSeqID == "" || partyOrderID == "" {
		t.Fatalf("hosting query missing official locators: %+v", payment.Data)
	}

	refund := postGateway(t, app, gateway, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date":           "20260624",
		"req_seq_id":         "RF-HOST-HF-1",
		"huifu_id":           "6666000100000001",
		"ord_amt":            "0.10",
		"org_req_date":       "20260624",
		"org_hf_seq_id":      hfSeqID,
		"org_party_order_id": partyOrderID,
	})
	assertDataCode(t, app, refund, "00000000")
	app.mu.Lock()
	refundRecord := *app.lookupRefundByTupleLocked("hosting", "6666000100000001", "20260624", "RF-HOST-HF-1")
	app.mu.Unlock()
	if refundRecord.NotifyURL == "" {
		t.Fatalf("hosting refund did not inherit original notify_url: %+v", refundRecord)
	}
	postGateway(t, app, gateway, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "QRY-RF-HOST-HF-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-HOST-HF-1",
	})
	query := postGateway(t, app, gateway, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "QRY-RF-HOST-HF-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-HOST-HF-1",
	})
	if got := stringValue(query.Data["trans_stat"]); got != "S" {
		t.Fatalf("hosting refund query trans_stat = %s, want S", got)
	}
	if len(notifyPayloads) == 0 {
		t.Fatal("hosting refund success did not notify inherited notify_url")
	}
	last := notifyPayloads[len(notifyPayloads)-1]
	if got := stringValue(last["req_seq_id"]); got != "RF-HOST-HF-1" {
		t.Fatalf("refund notify req_seq_id = %s, want RF-HOST-HF-1; payload=%+v", got, last)
	}
	for key, want := range map[string]string{
		"org_req_seq_id": "REQ-HOST-RF-HF",
		"org_hf_seq_id":  hfSeqID,
		"ord_amt":        "0.10",
		"actual_ref_amt": "0.10",
		"trans_type":     "TRANS_REFUND",
		"trade_type":     "TRANS_REFUND",
		"party_order_id": partyOrderID,
		"trans_stat":     "S",
	} {
		if got := stringValue(last[key]); got != want {
			t.Fatalf("refund notify %s = %s, want %s; payload=%+v", key, got, want, last)
		}
	}
}

func TestCloseNotifyUsesOriginalPaymentNotifyURL(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gateway := app.gatewayHandler()

	var notifyPayloads []map[string]any
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse notify form: %v", err)
		}
		respData := r.Form.Get("resp_data")
		var payload map[string]any
		if err := json.Unmarshal([]byte(respData), &payload); err != nil {
			t.Errorf("decode close notify payload: %v body=%s", err, respData)
		}
		notifyPayloads = append(notifyPayloads, payload)
		_, _ = w.Write([]byte(expectedNotifyACK(stringValue(payload["req_seq_id"]))))
	}))
	defer receiver.Close()

	create := postGateway(t, app, gateway, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-CLOSE-NOTIFY",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.30",
		"goods_desc": "close notify",
		"notify_url": receiver.URL + "/notify",
	})
	assertDataCode(t, app, create, "00000100")
	app.advanceClock(61 * time.Second)
	closeResp := postGateway(t, app, gateway, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CL-NOTIFY-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-CLOSE-NOTIFY",
	})
	assertDataCode(t, app, closeResp, "00000000")
	postGateway(t, app, gateway, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CQ-NOTIFY-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-CLOSE-NOTIFY",
	})
	closeQuery := postGateway(t, app, gateway, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CQ-NOTIFY-2",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-CLOSE-NOTIFY",
	})
	if got := stringValue(closeQuery.Data["trans_stat"]); got != "S" {
		t.Fatalf("close query trans_stat = %s, want S", got)
	}
	if len(notifyPayloads) != 1 {
		t.Fatalf("close notify count = %d, want 1", len(notifyPayloads))
	}
	if got := stringValue(notifyPayloads[0]["req_seq_id"]); got != "CL-NOTIFY-1" {
		t.Fatalf("close notify req_seq_id = %s, want CL-NOTIFY-1; payload=%+v", got, notifyPayloads[0])
	}
	if got := stringValue(notifyPayloads[0]["close_stat"]); got != "S" {
		t.Fatalf("close notify close_stat = %s, want S", got)
	}
}

func TestAdminManualDeliveryRejectsMissingTarget(t *testing.T) {
	app := newTestApp(t)
	handler := app.controlHandler()
	app.storePaymentLocked(&Payment{
		Kind:      "aggregation",
		HuifuID:   "6666000100000001",
		ReqDate:   "20260624",
		ReqSeqID:  "REQ-NO-NOTIFY",
		HFSeqID:   "HF-NO-NOTIFY",
		TransAmt:  "0.01",
		GoodsDesc: "manual delivery no target",
		State:     "P",
	})
	raw, _ := json.Marshal(map[string]any{
		"channel":     "notify",
		"entity_type": "payment",
		"req_seq_id":  "REQ-NO-NOTIFY",
		"outcome":     "success",
	})
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/deliver", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("manual notify without target status = %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "notify_url") {
		t.Fatalf("manual notify missing target error is unclear: %s", rec.Body.String())
	}
}

func TestDisableAdminRejectsEmptyBearer(t *testing.T) {
	app := newTestApp(t)
	app.adminDisabled = true
	app.adminToken = ""
	handler := app.controlHandler()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__admin/state", nil)
	req.Header.Set("Authorization", "Bearer ")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("disabled admin status = %d, want 401", rec.Code)
	}
}

func TestAdminStateDoesNotDeadlock(t *testing.T) {
	app := newTestApp(t)
	handler := app.controlHandler()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__admin/state", nil)
	req.Header.Set("Authorization", "Bearer "+app.adminToken)

	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		done <- rec
	}()

	select {
	case rec := <-done:
		if rec.Code != http.StatusOK {
			t.Fatalf("authorized admin state status = %d body=%s", rec.Code, rec.Body.String())
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("authorized admin state request timed out; possible lock re-entry deadlock")
	}

	uiDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__ui/state", nil))
		uiDone <- rec
	}()
	select {
	case rec := <-uiDone:
		if rec.Code != http.StatusOK {
			t.Fatalf("ui state after admin state status = %d body=%s", rec.Code, rec.Body.String())
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("ui state timed out after admin state; global lock may still be held")
	}
}

func TestNotifyDeliveryAckSuccessAndDuplicate(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	payment := Payment{
		Kind:      "aggregation",
		HuifuID:   "6666000100000001",
		ReqDate:   "20260624",
		ReqSeqID:  "REQ-NOTIFY-1",
		HFSeqID:   "HF-NOTIFY-1",
		TransAmt:  "0.01",
		GoodsDesc: "notify test",
		State:     "S",
	}
	received := 0
	var receivedSign string
	var receivedRespData string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if !strings.Contains(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
			t.Errorf("content-type = %s", r.Header.Get("Content-Type"))
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		receivedSign = r.Form.Get("sign")
		receivedRespData = r.Form.Get("resp_data")
		_, _ = w.Write([]byte(expectedNotifyACK(payment.ReqSeqID)))
	}))
	defer receiver.Close()

	delivery, err := app.deliverNotification(payment, receiver.URL+"/notify?token=secret", false)
	if err != nil {
		t.Fatal(err)
	}
	if delivery.Status != "delivered" || len(delivery.Attempts) != 1 {
		t.Fatalf("delivery = %+v", delivery)
	}
	if strings.Contains(delivery.TargetRedacted, "secret") {
		t.Fatalf("target was not redacted: %s", delivery.TargetRedacted)
	}
	if err := verifyRaw(receivedRespData, receivedSign, app.creds.GatewayPublic); err != nil {
		t.Fatalf("notify signature invalid over raw resp_data: %v", err)
	}
	var respData map[string]any
	if err := json.Unmarshal([]byte(receivedRespData), &respData); err != nil {
		t.Fatal(err)
	}
	if got := stringValue(respData["req_seq_id"]); got != payment.ReqSeqID {
		t.Fatalf("notify req_seq_id = %s, want %s", got, payment.ReqSeqID)
	}

	duplicate, err := app.deliverNotification(payment, receiver.URL+"/notify", true)
	if err != nil {
		t.Fatal(err)
	}
	if !duplicate.Duplicate || duplicate.Status != "delivered" {
		t.Fatalf("duplicate delivery = %+v", duplicate)
	}
	if received != 2 {
		t.Fatalf("received notify count = %d, want 2", received)
	}
}

func TestNotifyDeliveryRetriesOnBadAck(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	payment := Payment{Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20260624", ReqSeqID: "REQ-NOTIFY-2", HFSeqID: "HF-NOTIFY-2", TransAmt: "0.01", GoodsDesc: "notify retry", State: "S"}
	attempts := 0
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		_, _ = w.Write([]byte("BAD_ACK"))
	}))
	defer receiver.Close()

	delivery, err := app.deliverNotification(payment, receiver.URL+"/notify", false)
	if err == nil {
		t.Fatal("bad ACK delivery succeeded")
	}
	if delivery.Status != "failed" {
		t.Fatalf("delivery status = %s, want failed", delivery.Status)
	}
	if attempts != 4 || len(delivery.Attempts) != 4 {
		t.Fatalf("attempts = %d/%d, want 4", attempts, len(delivery.Attempts))
	}
}

func TestNotifyDeliveryDiagnosesUnsupportedContentType(t *testing.T) {
	app := newTestApp(t)
	app.notifyMaxAttempt = 1
	app.notifyRetryDelay = 0
	payment := Payment{Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20260624", ReqSeqID: "REQ-NOTIFY-JSON", HFSeqID: "HF-NOTIFY-JSON", TransAmt: "0.01", GoodsDesc: "notify json-only", State: "S"}
	var contentType string
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		contentType = r.Header.Get("Content-Type")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"success":false,"message":"Content type 'application/x-www-form-urlencoded;charset=UTF-8' not supported"}`))
	}))
	defer receiver.Close()

	delivery, err := app.deliverNotification(payment, receiver.URL+"/notify", false)
	if err == nil {
		t.Fatal("notify delivery unexpectedly succeeded")
	}
	if !strings.Contains(contentType, "application/x-www-form-urlencoded") {
		t.Fatalf("notify content-type = %s", contentType)
	}
	if !strings.Contains(contentType, "charset=UTF-8") {
		t.Fatalf("notify content-type missing charset: %s", contentType)
	}
	if !strings.Contains(delivery.Diagnosis, "表单参数 sign 和 resp_data") {
		t.Fatalf("diagnosis is unclear: %q", delivery.Diagnosis)
	}
	if len(delivery.Attempts) != 1 || !strings.Contains(delivery.Attempts[0].Diagnosis, "Webhook 才是 application/json") {
		t.Fatalf("attempt diagnosis missing: %+v", delivery.Attempts)
	}
}

func TestNotifyTargetBlockedAndReported(t *testing.T) {
	app := newTestApp(t)
	payment := Payment{Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20260624", ReqSeqID: "REQ-NOTIFY-3", HFSeqID: "HF-NOTIFY-3", TransAmt: "0.01", GoodsDesc: "notify blocked", State: "S"}
	delivery, err := app.deliverNotification(payment, "http://192.168.1.9/notify?secret=value", false)
	if err == nil {
		t.Fatal("private non-loopback notify target was accepted")
	}
	if delivery.Status != "blocked" {
		t.Fatalf("delivery status = %s, want blocked", delivery.Status)
	}
	if len(app.securityFindings) != 1 {
		t.Fatalf("security findings = %d, want 1", len(app.securityFindings))
	}
	if strings.Contains(app.securityFindings[0].TargetRedacted, "value") {
		t.Fatalf("finding target was not redacted: %+v", app.securityFindings[0])
	}
}

func TestWebhookDeliveryDiagnosesUnsupportedContentType(t *testing.T) {
	app := newTestApp(t)
	app.notifyMaxAttempt = 1
	app.notifyRetryDelay = 0
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		_, _ = w.Write([]byte(`{"success":false,"message":"Content type 'application/json' not supported"}`))
	}))
	defer receiver.Close()

	delivery, err := app.deliverWebhook(receiver.URL+"/webhook", webhookEventPayment, "REQ-WEBHOOK-JSON", map[string]any{
		"event_type": webhookEventPayment,
		"req_seq_id": "REQ-WEBHOOK-JSON",
	})
	if err == nil {
		t.Fatal("webhook delivery unexpectedly succeeded")
	}
	if !strings.Contains(delivery.Diagnosis, "application/json 原始请求体") {
		t.Fatalf("diagnosis is unclear: %q", delivery.Diagnosis)
	}
	if len(delivery.Attempts) != 1 || !strings.Contains(delivery.Attempts[0].Diagnosis, "URL query 读取 sign") {
		t.Fatalf("attempt diagnosis missing: %+v", delivery.Attempts)
	}
}

func TestWebhookDeliveryRawBodyAndFinalStateEvents(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	key := "12345678901234567890123456789012"
	if err := app.setWebhookEndpointKey(key); err != nil {
		t.Fatal(err)
	}
	handler := app.gatewayHandler()

	type receivedWebhook struct {
		eventType string
		sign      string
		raw       []byte
	}
	var received []receivedWebhook
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if !strings.Contains(r.Header.Get("Content-Type"), "application/json") {
			t.Errorf("content-type = %s", r.Header.Get("Content-Type"))
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read webhook body: %v", err)
		}
		sign := r.URL.Query().Get("sign")
		wantSign := webhookSignature(raw, key)
		if sign == "" || sign != wantSign {
			t.Errorf("webhook sign = %s, want %s", sign, wantSign)
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Errorf("decode webhook body: %v", err)
		}
		if strings.Contains(string(raw), "RECV_ORD_ID_") {
			t.Errorf("webhook body used notify ACK text: %s", raw)
		}
		received = append(received, receivedWebhook{eventType: stringValue(payload["event_type"]), sign: sign, raw: raw})
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()
	if err := app.addWebhookTarget(receiver.URL + "/webhook?secret=should-redact"); err != nil {
		t.Fatal(err)
	}

	payment := createPaidAggregationPayment(t, app, handler, "REQ-WEBHOOK-PAY", "1.00")
	refund := postGateway(t, app, handler, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "RF-WEBHOOK-1",
		"huifu_id":       payment.HuifuID,
		"ord_amt":        "0.20",
		"org_req_date":   payment.ReqDate,
		"org_req_seq_id": payment.ReqSeqID,
	})
	assertDataCode(t, app, refund, "00000100")
	postGateway(t, app, handler, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id":       payment.HuifuID,
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-WEBHOOK-1",
	})
	postGateway(t, app, handler, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id":       payment.HuifuID,
		"org_req_date":   "20260624",
		"org_req_seq_id": "RF-WEBHOOK-1",
	})

	postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-WEBHOOK-CLOSE",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.30",
		"goods_desc": "webhook close",
	})
	app.advanceClock(61 * time.Second)
	closeResp := postGateway(t, app, handler, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CL-WEBHOOK-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-WEBHOOK-CLOSE",
	})
	assertDataCode(t, app, closeResp, "00000000")
	postGateway(t, app, handler, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CQ-WEBHOOK-1",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-WEBHOOK-CLOSE",
	})
	postGateway(t, app, handler, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date":       "20260624",
		"req_seq_id":     "CQ-WEBHOOK-2",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20260624",
		"org_req_seq_id": "REQ-WEBHOOK-CLOSE",
	})

	seen := map[string]bool{}
	for _, item := range received {
		seen[item.eventType] = true
		sum := md5.Sum(append(append([]byte{}, item.raw...), []byte(key)...))
		if item.sign != strings.ToUpper(hex.EncodeToString(sum[:])) {
			t.Fatalf("captured webhook signature mismatch for %s", item.eventType)
		}
	}
	for _, eventType := range []string{webhookEventPayment, webhookEventRefund, webhookEventClose} {
		if !seen[eventType] {
			t.Fatalf("missing webhook event type %s; received=%+v", eventType, received)
		}
	}
	if len(app.webhooks) != 3 {
		t.Fatalf("webhook deliveries = %d, want 3", len(app.webhooks))
	}
	if strings.Contains(app.webhooks[0].TargetRedacted, "should-redact") {
		t.Fatalf("webhook target was not redacted: %+v", app.webhooks[0])
	}
}

func TestReconciliationFileQueryFlow(t *testing.T) {
	app := newTestApp(t)
	controlServer := httptest.NewServer(app.controlHandler())
	defer controlServer.Close()
	app.controlBaseURL = controlServer.URL
	handler := app.gatewayHandler()

	data := map[string]any{
		"req_date":   "20260624",
		"req_seq_id": "RC-REQ-1",
		"huifu_id":   "6666000100000001",
		"file_date":  "20260623",
	}
	first := postGateway(t, app, handler, "/v2/trade/check/filequery", data)
	assertDataCode(t, app, first, "00000000")
	if got := stringValue(first.Data["bill_type"]); got != "TRADE_BILL" {
		t.Fatalf("default bill_type = %s, want TRADE_BILL", got)
	}
	task1, ok := firstMapElement(first.Data["task_details"])
	if !ok {
		t.Fatalf("first task_details not array/object: %T %+v", first.Data["task_details"], first.Data["task_details"])
	}
	if _, isSlice := first.Data["task_details"].([]any); !isSlice {
		t.Fatalf("first task_details expected JSON array, got %T", first.Data["task_details"])
	}
	if got := stringValue(task1["task_stat"]); got != "FP" {
		t.Fatalf("first task_stat = %s, want FP", got)
	}
	if _, ok := first.Data["file_details"]; ok {
		t.Fatal("first filequery unexpectedly returned file_details")
	}

	second := postGateway(t, app, handler, "/v2/trade/check/filequery", data)
	assertDataCode(t, app, second, "00000000")
	task2, ok := firstMapElement(second.Data["task_details"])
	if !ok {
		t.Fatalf("second task_details not array/object: %T", second.Data["task_details"])
	}
	if got := stringValue(task2["task_stat"]); got != "S" {
		t.Fatalf("second task_stat = %s, want S", got)
	}
	if _, isSlice := second.Data["file_details"].([]any); !isSlice {
		t.Fatalf("second file_details expected JSON array, got %T", second.Data["file_details"])
	}
	fileDetails, ok := firstMapElement(second.Data["file_details"])
	if !ok {
		t.Fatalf("second file_details empty: %+v", second.Data["file_details"])
	}
	if stringValue(fileDetails["file_name"]) == "" || stringValue(fileDetails["file_Name"]) == "" {
		t.Fatalf("file details missing compatibility file names: %+v", fileDetails)
	}
	if !strings.HasSuffix(stringValue(fileDetails["file_name"]), ".zip") {
		t.Fatalf("file_name expected .zip suffix: %+v", fileDetails)
	}
	downloadURL := stringValue(fileDetails["download_url"])
	resp, err := http.Get(downloadURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	zipBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/zip") {
		t.Fatalf("download status/content-type = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	zr, err := zip.NewReader(bytes.NewReader(zipBody), int64(len(zipBody)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != "20260623_6666000100000001_order_1.csv" {
		t.Fatalf("reconciliation zip invalid: err=%v files=%d", err, len(zr.File))
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	csvBody, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !strings.Contains(string(csvBody), "TRADE_BILL") {
		t.Fatalf("reconciliation zip csv err=%v body=%s", err, csvBody)
	}

	badType := postGateway(t, app, handler, "/v2/trade/check/filequery", map[string]any{
		"req_date":   "20260624",
		"req_seq_id": "RC-REQ-BAD",
		"huifu_id":   "6666000100000001",
		"file_date":  "20260623",
		"bill_type":  "BAD_BILL",
	})
	assertDataCode(t, app, badType, "LS200006")
}

func TestReportWritesCoverageFiles(t *testing.T) {
	app := newTestApp(t)
	app.record("test.event", "/test", "E1", map[string]any{"ok": true})
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		"summary.json",
		"events.ndjson",
		"final-state.json",
		"contract-coverage.json",
		"endpoint-coverage.json",
		"fixture-coverage.json",
		"business-scenario-coverage.json",
		"sample-coverage.json",
		"sample-import-report.json",
		"sandbox-scope-boundaries.json",
		"scenario-results.json",
		"notify-attempts.json",
		"webhook-attempts.json",
		"request-logs.json",
		"reconciliation-files.json",
		"security-findings.json",
		"secret-scan.json",
		"report-manifest.json",
	} {
		if _, err := os.Stat(filepath.Join(app.reportDir, name)); err != nil {
			t.Fatalf("missing report file %s: %v", name, err)
		}
	}
	finalStateBytes, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var finalState map[string]any
	if err := json.Unmarshal(finalStateBytes, &finalState); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"payments", "refunds", "closes", "reconciliation_files"} {
		if _, ok := finalState[key]; !ok {
			t.Fatalf("final-state missing %s", key)
		}
	}
	endpointCoverageBytes, err := os.ReadFile(filepath.Join(app.reportDir, "endpoint-coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var endpointCoverage map[string]any
	if err := json.Unmarshal(endpointCoverageBytes, &endpointCoverage); err != nil {
		t.Fatal(err)
	}
	endpoints := endpointCoverage["endpoints"].([]any)
	for _, raw := range endpoints {
		endpoint := raw.(map[string]any)
		if got := stringValue(endpoint["status"]); got != "not_executed" {
			t.Fatalf("endpoint %s status = %s, want not_executed without scenario runner", endpoint["id"], got)
		}
	}
}

func TestScenarioValidationProducesExecutionCoverage(t *testing.T) {
	reportDir := filepath.Join(t.TempDir(), "scenario-report")
	report, err := runScenarioValidation(reportDir)
	if err != nil {
		t.Fatalf("scenario validation failed: %v report=%+v", err, report)
	}
	if !report.OK || report.ScenarioCount != 50 || report.Passed != 50 {
		t.Fatalf("unexpected scenario report: %+v", report)
	}
	if report.FixtureRunnerVersion != fixtureRunnerVersion {
		t.Fatalf("fixture runner version = %s, want %s", report.FixtureRunnerVersion, fixtureRunnerVersion)
	}
	if len(report.EndpointSummary) != 13 {
		t.Fatalf("endpoint summary count = %d, want 13", len(report.EndpointSummary))
	}
	for endpointID, status := range report.EndpointSummary {
		if status != "covered" {
			t.Fatalf("endpoint %s status = %s, want covered", endpointID, status)
		}
	}
	if len(report.FixtureSummary) != 92 {
		t.Fatalf("fixture summary count = %d, want 92", len(report.FixtureSummary))
	}
	for fixtureID, status := range report.FixtureSummary {
		if status != "covered" {
			t.Fatalf("fixture %s status = %s, want covered", fixtureID, status)
		}
	}
	if report.FixtureSummary["agg-close-channel-unpaid-order-query"] != "covered" {
		t.Fatalf("agg-close-channel-unpaid-order-query status = %s, want covered", report.FixtureSummary["agg-close-channel-unpaid-order-query"])
	}
	for _, name := range []string{"scenario-results.json", "endpoint-coverage.json", "fixture-coverage.json", "contract-coverage.json", "business-scenario-coverage.json", "sample-coverage.json", "sample-import-report.json", "sandbox-scope-boundaries.json"} {
		if _, err := os.Stat(filepath.Join(reportDir, name)); err != nil {
			t.Fatalf("missing scenario report file %s: %v", name, err)
		}
	}
	endpointCoverageBytes, err := os.ReadFile(filepath.Join(reportDir, "endpoint-coverage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var endpointCoverage map[string]any
	if err := json.Unmarshal(endpointCoverageBytes, &endpointCoverage); err != nil {
		t.Fatal(err)
	}
	for _, raw := range endpointCoverage["endpoints"].([]any) {
		endpoint := raw.(map[string]any)
		if got := stringValue(endpoint["status"]); got != "covered" {
			t.Fatalf("endpoint report %s status = %s, want covered", endpoint["id"], got)
		}
	}
}

func TestContractValidationCatchesManifestAndFixtureDrift(t *testing.T) {
	bundle, err := loadContractBundle()
	if err != nil {
		t.Fatal(err)
	}
	digestDrift := *bundle
	digestDrift.ReferenceDigests = bundle.ReferenceDigests
	digestDrift.ReferenceDigests.Files = append([]ReferenceDigestFile(nil), bundle.ReferenceDigests.Files...)
	digestDrift.ReferenceDigests.Files[0].SHA256 = strings.Repeat("0", 63)
	problems := validateContractBundle(&digestDrift)
	if !containsProblem(problems, "invalid reference digest entry") {
		t.Fatalf("invalid digest manifest was not detected: %v", problems)
	}

	missingFixture := *bundle
	missingFixture.Fixtures = map[string]FixtureDefinition{}
	for key, value := range bundle.Fixtures {
		missingFixture.Fixtures[key] = value
	}
	delete(missingFixture.Fixtures, bundle.Endpoints.Endpoints[0].PositiveFixture)
	problems = validateContractBundle(&missingFixture)
	if !containsProblem(problems, "references missing fixture") {
		t.Fatalf("missing fixture was not detected: %v", problems)
	}

	missingRequest := *bundle
	missingRequest.Fixtures = map[string]FixtureDefinition{}
	for key, value := range bundle.Fixtures {
		missingRequest.Fixtures[key] = value
	}
	fixtureID := bundle.Endpoints.Endpoints[0].PositiveFixture
	fixture := missingRequest.Fixtures[fixtureID]
	fixture.Request.Data = nil
	missingRequest.Fixtures[fixtureID] = fixture
	problems = validateContractBundle(&missingRequest)
	if !containsProblem(problems, "missing request.data") {
		t.Fatalf("missing fixture request data was not detected: %v", problems)
	}

	badSampleMeta := *bundle
	badSampleMeta.Fixtures = map[string]FixtureDefinition{}
	for key, value := range bundle.Fixtures {
		badSampleMeta.Fixtures[key] = value
	}
	fixture = badSampleMeta.Fixtures[fixtureID]
	fixture.SourceSampleID = "sample-without-digest"
	badSampleMeta.Fixtures[fixtureID] = fixture
	problems = validateContractBundle(&badSampleMeta)
	if !containsProblem(problems, "invalid sample_digest") {
		t.Fatalf("bad sample metadata was not detected: %v", problems)
	}
}

func TestReportCommandLoadsExistingReport(t *testing.T) {
	reportDir := filepath.Join(t.TempDir(), "scenario-report")
	if report, err := runScenarioValidation(reportDir); err != nil {
		t.Fatalf("scenario validation failed: %v report=%+v", err, report)
	}
	jsonOut := filepath.Join(t.TempDir(), "report.json")
	if err := run([]string{"report", "--report-dir", reportDir, "--format", "json", "--output", jsonOut}); err != nil {
		t.Fatalf("report json failed: %v", err)
	}
	content, err := os.ReadFile(jsonOut)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), "not_loaded") {
		t.Fatalf("report command returned placeholder content: %s", content)
	}
	var rendered map[string]any
	if err := json.Unmarshal(content, &rendered); err != nil {
		t.Fatalf("decode rendered report: %v", err)
	}
	if rendered["ok"] != true {
		t.Fatalf("rendered report ok = %v", rendered["ok"])
	}
	summary := rendered["summary"].(map[string]any)
	if got := stringValue(summary["version"]); got != appVersion {
		t.Fatalf("rendered version = %s, want %s", got, appVersion)
	}
	scenarioResults := rendered["scenario_results"].(map[string]any)
	if got := stringValue(scenarioResults["fixture_runner_version"]); got != fixtureRunnerVersion {
		t.Fatalf("fixture runner version = %s, want %s", got, fixtureRunnerVersion)
	}
	businessCoverage := rendered["business_scenario_coverage"].(map[string]any)
	if got := len(businessCoverage["scenarios"].([]any)); got != 25 {
		t.Fatalf("business scenario coverage count = %d, want 25", got)
	}
	sampleCoverage := rendered["sample_coverage"].(map[string]any)
	if got := stringValue(sampleCoverage["status"]); got != "sample_backed" {
		t.Fatalf("sample coverage status = %s, want sample_backed", got)
	}
	if got := len(sampleCoverage["sample_backed_fixtures"].([]any)); got != 19 {
		t.Fatalf("sample backed fixture count = %d, want 19", got)
	}
	coverageLevels := sampleCoverage["counts_by_level"].(map[string]any)
	if got := coverageLevels["deidentified_production_sample"]; got != float64(18) {
		t.Fatalf("production sample count = %v, want 18", got)
	}
	if got := coverageLevels["deidentified_joint_debug_sample"]; got != float64(1) {
		t.Fatalf("joint debug sample count = %v, want 1", got)
	}
	sampleImportReport := rendered["sample_import_report"].(map[string]any)
	if got := stringValue(sampleImportReport["status"]); got != "partial" {
		t.Fatalf("sample import status = %s, want partial", got)
	}
	if got := sampleImportReport["imported_sample_backed_fixtures"]; got != float64(19) {
		t.Fatalf("imported sample backed fixtures = %v, want 19", got)
	}
	if got := sampleImportReport["requires_production_sample_count"]; got != float64(12) {
		t.Fatalf("requires production sample count = %v, want 12", got)
	}
	scopeBoundaries := rendered["sandbox_scope_boundaries"].(map[string]any)
	if got := len(scopeBoundaries["boundaries"].([]any)); got == 0 {
		t.Fatalf("sandbox scope boundaries were not rendered")
	}
	for _, format := range []string{"md", "html"} {
		out := filepath.Join(t.TempDir(), "report."+format)
		if err := run([]string{"report", "--report-dir", reportDir, "--format", format, "--output", out}); err != nil {
			t.Fatalf("report %s failed: %v", format, err)
		}
		if info, err := os.Stat(out); err != nil || info.Size() == 0 {
			t.Fatalf("report %s output invalid: info=%v err=%v", format, info, err)
		}
	}
}

// TestConcurrentAggregationQueryNoDataRace 验证并发同键查询不会触发数据竞争。
// 配合 `go test -race` 使用，回归 P1：handleAggregationQuery 曾在 Unlock 后解引用 *payment。
func TestConcurrentAggregationQueryNoDataRace(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	create := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-RACE-AGG",
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "1.00",
		"goods_desc": "race",
	})
	assertDataCode(t, app, create, "00000100")
	hfSeqID := stringValue(create.Data["hf_seq_id"])
	queryData := map[string]any{"huifu_id": "6666000100000001", "hf_seq_id": hfSeqID}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", queryData)
		}()
	}
	wg.Wait()
}

// TestConcurrentHostingQueryNoDataRace 验证并发托管查单不会触发数据竞争。
func TestConcurrentHostingQueryNoDataRace(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	control := app.controlHandler()
	payment := createHostingPayment(t, app, handler, "REQ-RACE-HOST", "1.00")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByOriginal(payment, "QRY-RACE-HOST"))
		}()
	}
	wg.Wait()
	_ = control
}

func TestPurgeRunsSafely(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	runsDir := filepath.Join(dataDir, "runs")
	oldRun := filepath.Join(runsDir, "old-run")
	newRun := filepath.Join(runsDir, "new-run")
	if err := os.MkdirAll(oldRun, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newRun, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(oldRun, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	result, err := purgeRuns(dataDir, "", "24h", true)
	if err != nil {
		t.Fatalf("dry-run purge failed: %v", err)
	}
	if result.Matched != 1 || result.Deleted != 0 || !fileExists(oldRun) {
		t.Fatalf("unexpected dry-run result=%+v oldExists=%t", result, fileExists(oldRun))
	}
	result, err = purgeRuns(dataDir, "", "24h", false)
	if err != nil {
		t.Fatalf("older-than purge failed: %v", err)
	}
	if result.Deleted != 1 || fileExists(oldRun) || !fileExists(newRun) {
		t.Fatalf("unexpected purge result=%+v oldExists=%t newExists=%t", result, fileExists(oldRun), fileExists(newRun))
	}
	if _, err := purgeRuns(dataDir, "..\\escape", "", false); err == nil {
		t.Fatal("purge accepted path traversal run-id")
	}
	if _, err := purgeRuns(dataDir, "new-run", "not-a-duration", true); err == nil {
		t.Fatal("purge accepted invalid older-than")
	}
}

func TestReportRedactsSecretsBeforeWriting(t *testing.T) {
	app := newTestApp(t)
	app.storePaymentLocked(&Payment{
		Kind:          "aggregation",
		HuifuID:       "6666000100000001",
		ReqDate:       "20260624",
		ReqSeqID:      "REQ-SECRET",
		NotifyURL:     "http://127.0.0.1/notify?secret=report-leak",
		RequestDigest: "sha256:test",
		State:         "P",
	})
	app.notifications = append(app.notifications, NotificationDelivery{
		ID:              "ND-SECRET",
		PaymentReqSeqID: "REQ-SECRET",
		Target:          "http://127.0.0.1/notify?token=report-leak",
		TargetRedacted:  "http://127.0.0.1/notify?REDACTED",
		Status:          "blocked",
		ExpectedACK:     expectedNotifyACK("REQ-SECRET"),
		AckBody:         "-----BEGIN PRIVATE KEY-----\nMII-report-leak\n-----END PRIVATE KEY-----",
		Error:           `Post "http://127.0.0.1/notify?token=report-leak": connection refused`,
		Attempts: []NotificationAttempt{{
			Attempt: 1,
			Status:  "network_error",
			AckBody: "Authorization: Bearer report-leak",
			Error:   `Post "http://127.0.0.1/notify?token=report-leak": connection refused`,
		}},
	})
	app.webhooks = append(app.webhooks, WebhookDelivery{
		ID:             "WD-SECRET",
		EventType:      webhookEventPayment,
		EntityID:       "REQ-SECRET",
		Target:         "http://127.0.0.1/webhook?token=report-leak",
		TargetRedacted: "http://127.0.0.1/webhook?REDACTED",
		Status:         "blocked",
		Sign:           "full-sign-report-leak",
		Error:          `Post "http://127.0.0.1/webhook?token=report-leak&sign=full-sign-report-leak": connection refused`,
		Attempts: []WebhookAttempt{{
			Attempt: 1,
			Status:  "network_error",
			AckBody: "-----BEGIN CERTIFICATE-----\nMIIC-report-leak\n-----END CERTIFICATE-----\ntoken: report-leak",
			Error:   `Post "http://127.0.0.1/webhook?token=report-leak&sign=full-sign-report-leak": connection refused`,
		}},
	})
	app.requestLogs = append(app.requestLogs, RequestLog{
		ID:         "REQLOG-SECRET",
		Time:       time.Now().UTC().Format(time.RFC3339Nano),
		Method:     http.MethodPost,
		Path:       "/v4/trade/payment/create",
		HTTPStatus: http.StatusOK,
		RequestData: map[string]any{
			"notify_url": "http://127.0.0.1/notify?secret=report-leak",
			"message":    "Authorization: Bearer report-leak",
		},
		ResponseBody: "token=report-leak",
	})
	app.record("report.secret_event", "/notify?token=report-leak", "token=report-leak", map[string]any{
		"target": "http://127.0.0.1/webhook?token=report-leak",
		"sign":   "full-sign-report-leak",
	})
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"events.ndjson", "final-state.json", "notify-attempts.json", "webhook-attempts.json", "request-logs.json", "security-findings.json", "secret-scan.json"} {
		content, err := os.ReadFile(filepath.Join(app.reportDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "report-leak") {
			t.Fatalf("%s contains an unredacted secret: %s", name, content)
		}
		for _, marker := range []string{"BEGIN PRIVATE KEY", "BEGIN CERTIFICATE", "Authorization:", "Bearer "} {
			if strings.Contains(string(content), marker) {
				t.Fatalf("%s contains unredacted credential marker %q: %s", name, marker, content)
			}
		}
	}
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	previous := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	runErr := fn()
	if err := writer.Close(); err != nil && runErr == nil {
		runErr = err
	}
	os.Stdout = previous
	content, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	return string(content), runErr
}

func assertReplayPrintJSONRedacted(t *testing.T, output string, forbidden ...string) {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal([]byte(output), &decoded); err != nil {
		t.Fatalf("invalid replay json %q: %v", output, err)
	}
	for _, value := range forbidden {
		if value != "" && strings.Contains(output, value) {
			t.Fatalf("replay json leaked %q: %s", value, output)
		}
	}
	for _, rawField := range []string{`"target":`, `"sign":`} {
		if strings.Contains(output, rawField) {
			t.Fatalf("replay json contains raw field %s: %s", rawField, output)
		}
	}
	if !strings.Contains(output, "target_redacted") {
		t.Fatalf("replay json missing target_redacted: %s", output)
	}
}

func TestAdvisoryScanFindsRiskPatterns(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client.go")
	content := []byte("package demo\nvar token = \"super-secret-token\"\nvar _ = tls.Config{InsecureSkipVerify: true}\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	findings, err := scanCodeAdvisories(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings) < 2 {
		t.Fatalf("findings = %+v, want at least 2", findings)
	}
}

func TestReplayTargetSafety(t *testing.T) {
	if err := validateReplayTarget("http://127.0.0.1:8080/api/notify"); err != nil {
		t.Fatalf("loopback target rejected: %v", err)
	}
	if err := validateReplayTarget("http://example.com/api/notify"); err == nil {
		t.Fatal("external target accepted without allowlist")
	}
	if err := validateReplayTarget("http://169.254.169.254/latest/meta-data"); err == nil {
		t.Fatal("metadata target accepted")
	}
}

func TestReplayDeliversToLoopbackAndWritesReport(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	reportDir := filepath.Join(t.TempDir(), "report")
	received := 0
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received++
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
		}
		var respData map[string]any
		if err := json.Unmarshal([]byte(r.Form.Get("resp_data")), &respData); err != nil {
			t.Errorf("decode resp_data: %v", err)
		}
		_, _ = w.Write([]byte(expectedNotifyACK(stringValue(respData["req_seq_id"]))))
	}))
	defer receiver.Close()

	notifyOutput, err := captureStdout(t, func() error {
		return run([]string{"replay", "--target", receiver.URL + "/notify?token=replay-leak", "--retry-ms", "0", "--report-dir", reportDir, "--print-json"})
	})
	if err != nil {
		t.Fatalf("replay failed: %v", err)
	}
	assertReplayPrintJSONRedacted(t, notifyOutput, "replay-leak")
	if received != 1 {
		t.Fatalf("received replay count = %d, want 1", received)
	}
	for _, name := range []string{"summary.json", "events.ndjson", "notify-attempts.json", "security-findings.json", "secret-scan.json"} {
		if _, err := os.Stat(filepath.Join(reportDir, name)); err != nil {
			t.Fatalf("missing replay report file %s: %v", name, err)
		}
	}
	if err := run([]string{"replay", "--target", "http://example.com/notify", "--report-dir", filepath.Join(t.TempDir(), "blocked")}); err == nil {
		t.Fatal("external replay target accepted without allowlist")
	}

	failedNotifyReportDir := filepath.Join(t.TempDir(), "failed-notify-report")
	failedNotifyOutput, err := captureStdout(t, func() error {
		return run([]string{
			"replay",
			"--target", "http://127.0.0.1:1/notify?token=replay-leak",
			"--retry-ms", "0",
			"--attempts", "1",
			"--report-dir", failedNotifyReportDir,
			"--print-json",
		})
	})
	if err == nil {
		t.Fatal("failed notify replay unexpectedly succeeded")
	}
	assertReplayPrintJSONRedacted(t, failedNotifyOutput, "replay-leak")
	failedNotifyReport, err := os.ReadFile(filepath.Join(failedNotifyReportDir, "notify-attempts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(failedNotifyReport), "replay-leak") || strings.Contains(string(failedNotifyReport), "token=") {
		t.Fatalf("failed notify report leaked target query: %s", failedNotifyReport)
	}

	webhookReportDir := filepath.Join(t.TempDir(), "webhook-report")
	webhookKey := "abcdefghijklmnopqrstuvwx12345678"
	webhookReceived := 0
	webhookSign := ""
	webhookReceiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		webhookReceived++
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read webhook body: %v", err)
		}
		if got, want := r.URL.Query().Get("sign"), webhookSignature(raw, webhookKey); got != want {
			t.Errorf("webhook replay sign = %s, want %s", got, want)
		} else {
			webhookSign = got
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer webhookReceiver.Close()
	webhookOutput, err := captureStdout(t, func() error {
		return run([]string{
			"replay",
			"--kind", "webhook",
			"--target", webhookReceiver.URL + "/webhook?token=replay-leak",
			"--webhook-endpoint-key", webhookKey,
			"--retry-ms", "0",
			"--report-dir", webhookReportDir,
			"--print-json",
		})
	})
	if err != nil {
		t.Fatalf("webhook replay failed: %v", err)
	}
	assertReplayPrintJSONRedacted(t, webhookOutput, "replay-leak", webhookSign)
	if !strings.Contains(webhookOutput, "sign_sha256") {
		t.Fatalf("webhook replay json missing sign_sha256: %s", webhookOutput)
	}
	if webhookReceived != 1 {
		t.Fatalf("received webhook replay count = %d, want 1", webhookReceived)
	}
	if _, err := os.Stat(filepath.Join(webhookReportDir, "webhook-attempts.json")); err != nil {
		t.Fatalf("missing webhook replay report: %v", err)
	}
	if err := run([]string{"replay", "--kind", "webhook", "--target", "http://example.com/webhook", "--report-dir", filepath.Join(t.TempDir(), "blocked-webhook")}); err == nil {
		t.Fatal("external webhook replay target accepted without allowlist")
	}

	failedWebhookReportDir := filepath.Join(t.TempDir(), "failed-webhook-report")
	failedWebhookOutput, err := captureStdout(t, func() error {
		return run([]string{
			"replay",
			"--kind", "webhook",
			"--target", "http://127.0.0.1:1/webhook?token=replay-leak",
			"--webhook-endpoint-key", webhookKey,
			"--retry-ms", "0",
			"--attempts", "1",
			"--report-dir", failedWebhookReportDir,
			"--print-json",
		})
	})
	if err == nil {
		t.Fatal("failed webhook replay unexpectedly succeeded")
	}
	assertReplayPrintJSONRedacted(t, failedWebhookOutput, "replay-leak")
	failedWebhookReport, err := os.ReadFile(filepath.Join(failedWebhookReportDir, "webhook-attempts.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, leaked := range []string{"replay-leak", "token=", "sign="} {
		if strings.Contains(string(failedWebhookReport), leaked) {
			t.Fatalf("failed webhook report leaked %q: %s", leaked, failedWebhookReport)
		}
	}
}

func createPaidAggregationPayment(t *testing.T, app *App, handler http.Handler, reqSeqID, amount string) Payment {
	t.Helper()
	create := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": reqSeqID,
		"req_date":   "20260624",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  amount,
		"goods_desc": "paid aggregation",
	})
	assertDataCode(t, app, create, "00000100")
	hfSeqID := stringValue(create.Data["hf_seq_id"])
	postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id":  "6666000100000001",
		"hf_seq_id": hfSeqID,
	})
	postGateway(t, app, handler, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id":  "6666000100000001",
		"hf_seq_id": hfSeqID,
	})
	app.mu.Lock()
	defer app.mu.Unlock()
	return *app.lookupPaymentByTupleLocked("aggregation", "6666000100000001", "20260624", reqSeqID)
}

func postAdminJSON(t *testing.T, app *App, handler http.Handler, path string, payload map[string]any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(payload)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var body map[string]any
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode admin response: %v body=%s", err, rec.Body.String())
		}
	}
	return rec.Code, body
}

func createHostingPayment(t *testing.T, app *App, handler http.Handler, reqSeqID, amount string) Payment {
	t.Helper()
	hostingData := map[string]any{"project_title": "Sandbox Project", "project_id": "P123", "request_type": "P"}
	hostingRaw, _ := json.Marshal(hostingData)
	preorderResp := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id":     reqSeqID,
		"req_date":       "20260624",
		"huifu_id":       "6666000100000001",
		"trans_amt":      amount,
		"goods_desc":     "hosting operations",
		"pre_order_type": "1",
		"trans_type":     "A_NATIVE",
		"hosting_data":   string(hostingRaw),
	})
	assertDataCode(t, app, preorderResp, "00000000")
	app.mu.Lock()
	defer app.mu.Unlock()
	return *app.lookupPaymentByTupleLocked("hosting", "6666000100000001", "20260624", reqSeqID)
}

func hostingQueryByOriginal(payment Payment, reqSeqID string) map[string]any {
	return map[string]any{
		"req_date":       payment.ReqDate,
		"req_seq_id":     reqSeqID,
		"huifu_id":       payment.HuifuID,
		"org_req_date":   payment.ReqDate,
		"org_req_seq_id": payment.ReqSeqID,
	}
}

func hostingQueryByParty(payment Payment, reqSeqID, partyOrderID string) map[string]any {
	data := hostingQueryByOriginal(payment, reqSeqID)
	delete(data, "huifu_id")
	delete(data, "org_req_date")
	delete(data, "org_req_seq_id")
	data["party_order_id"] = partyOrderID
	return data
}

func createPaidHostingPayment(t *testing.T, app *App, handler http.Handler, control http.Handler, reqSeqID, amount string) Payment {
	t.Helper()
	payment := createHostingPayment(t, app, handler, reqSeqID, amount)
	getControlJSON(t, control, "/__merchant/hosting/callback?pre_order_id="+payment.PreOrderID)
	postControlJSON(t, app, control, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": payment.PreOrderID})
	postGateway(t, app, handler, "/v2/trade/hosting/payment/queryorderinfo", hostingQueryByOriginal(payment, "QRY-"+reqSeqID))
	app.mu.Lock()
	defer app.mu.Unlock()
	return *app.lookupPaymentByTupleLocked("hosting", "6666000100000001", "20260624", reqSeqID)
}

func newTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	app, err := NewApp(filepath.Join(dir, "data"), filepath.Join(dir, "report"), true)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func newTestAppWithOptions(t *testing.T, options AppOptions) *App {
	t.Helper()
	dir := t.TempDir()
	if options.DataDir == "" {
		options.DataDir = filepath.Join(dir, "data")
	}
	if options.ReportDir == "" {
		options.ReportDir = filepath.Join(dir, "report")
	}
	options.Ephemeral = true
	app, err := NewAppWithOptions(options)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func postGateway(t *testing.T, app *App, handler http.Handler, path string, data map[string]any) SignedResponse {
	t.Helper()
	return postGatewayWithHeaders(t, app, handler, path, data, nil)
}

func postGatewayWithHeaders(t *testing.T, app *App, handler http.Handler, path string, data map[string]any, headers map[string]string) SignedResponse {
	t.Helper()
	status, body := postGatewayRaw(t, app, handler, path, data, headers)
	if status != http.StatusOK {
		t.Fatalf("%s status = %d body=%s", path, status, body)
	}
	var resp SignedResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("decode response: %v body=%s", err, string(body))
	}
	if err := verifyData(resp.Data, resp.Sign, app.creds.GatewayPublic); err != nil {
		t.Fatalf("response signature invalid: %v", err)
	}
	return resp
}

func postGatewayRaw(t *testing.T, app *App, handler http.Handler, path string, data map[string]any, headers map[string]string) (int, []byte) {
	t.Helper()
	signature, err := signData(data, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(Envelope{
		SysID:     firstNonEmpty(app.creds.SysID, "SYS"),
		ProductID: firstNonEmpty(app.creds.ProductID, "MYPAY"),
		Sign:      signature,
		Data:      data,
	})
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("jpt-x-skill-source", sandboxSkillSource)
	if huifuID := stringValue(data["huifu_id"]); huifuID != "" {
		req.Header.Set("jpt-x-skill-huifu_id", huifuID)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec.Code, rec.Body.Bytes()
}

func getControlJSON(t *testing.T, handler http.Handler, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode control response: %v body=%s", err, rec.Body.String())
	}
	return resp
}

func postControlJSON(t *testing.T, app *App, handler http.Handler, path string, data map[string]any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(data)
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status = %d body=%s", path, rec.Code, rec.Body.String())
	}
	var resp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode control response: %v body=%s", err, rec.Body.String())
	}
	return resp
}

func assertDataCode(t *testing.T, app *App, resp SignedResponse, want string) {
	t.Helper()
	if err := verifyData(resp.Data, resp.Sign, app.creds.GatewayPublic); err != nil {
		t.Fatalf("response signature invalid: %v", err)
	}
	if got := stringValue(resp.Data["resp_code"]); got != want {
		t.Fatalf("resp_code = %s, want %s; data=%+v", got, want, resp.Data)
	}
}

func assertNoTopLevelRespCode(t *testing.T, resp SignedResponse) {
	t.Helper()
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]any
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	if _, ok := top["resp_code"]; ok {
		t.Fatal("resp_code appeared at top level")
	}
	if _, ok := top["data"]; !ok {
		t.Fatal("data missing at top level")
	}
	if _, ok := top["sign"]; !ok {
		t.Fatal("sign missing at top level")
	}
}

func containsProblem(problems []string, want string) bool {
	for _, problem := range problems {
		if strings.Contains(problem, want) {
			return true
		}
	}
	return false
}

func TestLegacy160AlignmentRegressions(t *testing.T) {
	app := newTestApp(t)
	handler := app.gatewayHandler()
	control := app.controlHandler()

	// 1. hosting/preorder: pre_order_type=2 & 3 do NOT require hosting_data (1.6.0),
	//    while pre_order_type=1 still requires hosting_data.
	for _, tc := range []struct {
		reqSeqID     string
		preOrderType string
		transType    string
		extraField   string
		extraValue   string
	}{
		{"REQ-PRE-ALI-160", "2", "A_JSAPI", "app_data", `{"app_schema":"https://example.com/ali"}`},
		{"REQ-PRE-WX-160", "3", "T_MINIAPP", "miniapp_data", `{"seq_id":"WX1","need_scheme":"N"}`},
	} {
		resp := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date":       "20261118",
			"req_seq_id":     tc.reqSeqID,
			"huifu_id":       "6666000100000001",
			"trans_amt":      "0.20",
			"goods_desc":     "miniapp optional hosting_data",
			"pre_order_type": tc.preOrderType,
			"trans_type":     tc.transType,
			tc.extraField:    tc.extraValue,
		})
		assertDataCode(t, app, resp, "00000000")
	}
	h5Missing := postGateway(t, app, handler, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date":       "20261118",
		"req_seq_id":     "REQ-PRE-H5-MISSING",
		"huifu_id":       "6666000100000001",
		"trans_amt":      "0.20",
		"goods_desc":     "h5 missing hosting_data",
		"pre_order_type": "1",
	})
	assertDataCode(t, app, h5Missing, "LS000002")

	// 2. hosting/close must reject already-paid (S) and already-closed (F) orders with 30000001 (1.6.0).
	paidHosting := createPaidHostingPayment(t, app, handler, control, "REQ-HOST-PAID-CLOSE", "0.50")
	closePaidHosting := postGateway(t, app, handler, "/v2/trade/hosting/payment/close", map[string]any{
		"req_date":       "20261118",
		"req_seq_id":     "CL-HOST-PAID",
		"huifu_id":       paidHosting.HuifuID,
		"org_req_date":   paidHosting.ReqDate,
		"org_req_seq_id": paidHosting.ReqSeqID,
	})
	assertDataCode(t, app, closePaidHosting, "30000001")

	// 3. aggregation/close: reject UnionPay U_* (23000004), reject F terminal state (23000000),
	//    and reject < 1 minute close by default (20000001) until test clock advances >= 60s.
	unionPay := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-AGG-UNION-CLOSE",
		"req_date":   "20261118",
		"huifu_id":   "6666000100000001",
		"trade_type": "U_NATIVE",
		"trans_amt":  "0.30",
		"goods_desc": "unionpay qr",
	})
	assertDataCode(t, app, unionPay, "00000100")
	app.advanceClock(61 * time.Second)
	closeUnion := postGateway(t, app, handler, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20261118",
		"req_seq_id":     "CL-AGG-UNION",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20261118",
		"org_req_seq_id": "REQ-AGG-UNION-CLOSE",
	})
	assertDataCode(t, app, closeUnion, "23000004")

	app.mu.Lock()
	app.storePaymentLocked(&Payment{
		Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20261118",
		ReqSeqID: "REQ-AGG-FAILED-CLOSE", HFSeqID: "HFFAIL01", TradeType: "A_NATIVE",
		TransAmt: "0.30", TransAmtFen: 30, GoodsDesc: "failed", State: "F",
	})
	app.mu.Unlock()
	closeFailedAgg := postGateway(t, app, handler, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20261118",
		"req_seq_id":     "CL-AGG-FAILED",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20261118",
		"org_req_seq_id": "REQ-AGG-FAILED-CLOSE",
	})
	assertDataCode(t, app, closeFailedAgg, "23000000")

	freshOrder := postGateway(t, app, handler, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "REQ-AGG-1MIN",
		"req_date":   "20261118",
		"huifu_id":   "6666000100000001",
		"trade_type": "A_NATIVE",
		"trans_amt":  "0.30",
		"goods_desc": "1min guard",
	})
	assertDataCode(t, app, freshOrder, "00000100")
	closeTooSoon := postGateway(t, app, handler, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20261118",
		"req_seq_id":     "CL-AGG-1MIN",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20261118",
		"org_req_seq_id": "REQ-AGG-1MIN",
	})
	assertDataCode(t, app, closeTooSoon, "20000001")

	// Advance test clock 61s -> close succeeds!
	app.advanceClock(61 * time.Second)
	closeAged := postGateway(t, app, handler, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date":       "20261118",
		"req_seq_id":     "CL-AGG-AGED",
		"huifu_id":       "6666000100000001",
		"org_req_date":   "20261118",
		"org_req_seq_id": "REQ-AGG-1MIN",
	})
	assertDataCode(t, app, closeAged, "00000000")
}

func TestPartC_160CloseQueryIsolationAndReconciliation(t *testing.T) {
	app := newTestApp(t)
	ctrl := app.controlHandler()
	controlSrv := httptest.NewServer(ctrl)
	defer controlSrv.Close()
	app.controlBaseURL = controlSrv.URL
	gw := app.gatewayHandler()

	// 1. CLOSE-WITHIN-ONE-MINUTE scenario header passes through applyGatewayFault -> 20000001
	aggCloseOrder := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "C160-AGG-CL", "req_date": "20261118", "huifu_id": "6666000100000001",
		"trade_type": "T_NATIVE", "trans_amt": "0.50", "goods_desc": "close test",
	})
	assertDataCode(t, app, aggCloseOrder, "00000000")
	aggCloseHF := stringValue(aggCloseOrder.Data["hf_seq_id"])

	closeScenario := postGatewayWithHeaders(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-CL-SCEN", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_req_seq_id": "C160-AGG-CL",
	}, map[string]string{"jpt-x-sandbox-scenario": "CLOSE-WITHIN-ONE-MINUTE"})
	assertDataCode(t, app, closeScenario, "20000001")

	// Advance clock past 1 minute -> close -> closequery 2x -> payment becomes F -> subsequent scanpay/query MUST stay F!
	app.advanceClock(61 * time.Second)
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-CL-OK", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_hf_seq_id": aggCloseHF,
	}), "00000000")
	postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-CQ-1",
		"huifu_id": "6666000100000001", "org_req_date": "20261118", "org_req_seq_id": "C160-AGG-CL",
	})
	cq2 := postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-CQ-2",
		"huifu_id": "6666000100000001", "org_req_date": "20261118", "org_hf_seq_id": aggCloseHF,
	})
	if stringValue(cq2.Data["trans_stat"]) != "S" || stringValue(cq2.Data["org_trans_stat"]) != "F" {
		t.Fatalf("expected close S and org F, got %+v", cq2.Data)
	}
	// Query 3 times after close -> MUST stay F (never F -> S)!
	for i := 0; i < 3; i++ {
		qAfter := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": "6666000100000001", "req_date": "20261118", "req_seq_id": "C160-AGG-CL",
		})
		if stringValue(qAfter.Data["trans_stat"]) != "F" {
			t.Fatalf("closed aggregation query #%d flipped from F to %s", i+1, stringValue(qAfter.Data["trans_stat"]))
		}
	}

	// 2. Paid aggregation & hosting orders for cross-kind, merchant, and wrong org_req_date checks
	aggPaid := createPaidAggregationPayment(t, app, gw, "C160-AGG-PAID", "1.00")
	hostPaid := createPaidHostingPayment(t, app, gw, ctrl, "C160-HOST-PAID", "1.00")

	// Cross-kind rejections
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": hostPaid.HuifuID, "hf_seq_id": hostPaid.HFSeqID,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": "20261118", "req_seq_id": "Q-X-1", "huifu_id": aggPaid.HuifuID,
		"org_req_date": aggPaid.ReqDate, "org_req_seq_id": aggPaid.ReqSeqID,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": "20261118", "req_seq_id": "CL-X-1", "huifu_id": hostPaid.HuifuID,
		"org_req_date": hostPaid.ReqDate, "org_hf_seq_id": hostPaid.HFSeqID,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/close", map[string]any{
		"req_date": "20261118", "req_seq_id": "CL-X-2", "huifu_id": aggPaid.HuifuID,
		"org_req_date": aggPaid.ReqDate, "org_req_seq_id": aggPaid.ReqSeqID,
	}), "LS000004")

	// Wrong org_req_date with valid org_hf_seq_id / org_party_order_id -> LS000004
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": "20261118", "req_seq_id": "RF-BADDATE-AGG", "huifu_id": aggPaid.HuifuID,
		"ord_amt": "0.10", "org_req_date": "20000101", "org_hf_seq_id": aggPaid.HFSeqID,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": "20261118", "req_seq_id": "RF-BADDATE-AGG-P", "huifu_id": aggPaid.HuifuID,
		"ord_amt": "0.10", "org_req_date": "20000101", "org_party_order_id": aggregationPartyOrderID(aggPaid),
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": "20261118", "req_seq_id": "RF-BADDATE-HOST", "huifu_id": hostPaid.HuifuID,
		"ord_amt": "0.10", "org_req_date": "20000101", "org_hf_seq_id": hostPaid.HFSeqID,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": "20261118", "req_seq_id": "CL-BADDATE-AGG", "huifu_id": aggPaid.HuifuID,
		"org_req_date": "20000101", "org_hf_seq_id": aggPaid.HFSeqID,
	}), "LS000004")

	// Multi-merchant isolation with identical req_seq_id
	m1Create := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "SHARED-SEQ-1", "req_date": "20261118", "huifu_id": "6666000100000001",
		"trade_type": "A_NATIVE", "trans_amt": "0.20", "goods_desc": "m1",
	})
	m2Create := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "SHARED-SEQ-1", "req_date": "20261118", "huifu_id": "6666000100000002",
		"trade_type": "A_NATIVE", "trans_amt": "0.50", "goods_desc": "m2",
	})
	assertDataCode(t, app, m1Create, "00000100")
	assertDataCode(t, app, m2Create, "00000100")
	m2Query := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000002", "req_date": "20261118", "req_seq_id": "SHARED-SEQ-1",
	})
	if stringValue(m2Query.Data["trans_amt"]) != "0.50" {
		t.Fatalf("multi-merchant query returned wrong trans_amt: %+v", m2Query.Data)
	}
	// Wrong merchant on hf_seq_id rejected
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000099", "hf_seq_id": stringValue(m2Create.Data["hf_seq_id"]),
	}), "LS000004")

	// 3. Valid refunds + wrong org_req_date / wrong merchant on refundquery
	rfAgg := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-RF-AGG", "huifu_id": aggPaid.HuifuID,
		"ord_amt": "0.10", "org_req_date": aggPaid.ReqDate, "org_hf_seq_id": aggPaid.HFSeqID, "mer_ord_id": "C160-MER-1",
	})
	assertDataCode(t, app, rfAgg, "00000100")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": aggPaid.HuifuID, "org_req_date": "20000101", "mer_ord_id": "C160-MER-1",
	}), "23000001")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": "6666000100000099", "org_req_date": "20261118", "mer_ord_id": "C160-MER-1",
	}), "23000001")

	// 4. Reconciliation aligned task_details & file_details + RECON_FAIL terminal F state
	postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-RC-1", "huifu_id": "6666000100000001", "file_date": "20261118",
	})
	rcReady := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-RC-2", "huifu_id": "6666000100000001", "file_date": "20261118",
	})
	taskReady, _ := firstMapElement(rcReady.Data["task_details"])
	fileReady, _ := firstMapElement(rcReady.Data["file_details"])
	for _, k := range []string{"data_date", "file_id", "file_name", "bill_type", "huifu_id", "task_start_time", "task_end_time", "download_url", "task_stat"} {
		if stringValue(taskReady[k]) == "" {
			t.Fatalf("task_details[0] missing %s: %+v", k, taskReady)
		}
	}
	if stringValue(taskReady["data_date"]) != "20261117" {
		t.Fatalf("expected data_date=20261117, got %s", stringValue(taskReady["data_date"]))
	}
	if stringValue(fileReady["huifu_id"]) != "6666000100000001" {
		t.Fatalf("file_details[0] missing huifu_id: %+v", fileReady)
	}
	// RECON_FAILED terminal F
	postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-RCF-1", "huifu_id": "6666000100000001", "file_date": "20261117",
	}, map[string]string{"jpt-x-sandbox-scenario": "RECON_FAILED"})
	rcFail := postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "C160-RCF-2", "huifu_id": "6666000100000001", "file_date": "20261117",
	}, map[string]string{"jpt-x-sandbox-scenario": "RECON_FAILED"})
	taskFail, _ := firstMapElement(rcFail.Data["task_details"])
	if stringValue(taskFail["task_stat"]) != "F" || rcFail.Data["file_details"] != nil {
		t.Fatalf("RECON_FAILED expected task_stat=F without file_details, got %+v", rcFail.Data)
	}

	// 5. Explicit r4BundleCompat keeps LS200004 for frozen bundle
	r4App := newTestApp(t)
	r4App.r4BundleCompat = true
	r4App.enforceCloseMinAge = false
	r4GW := r4App.gatewayHandler()
	r4Paid := createPaidAggregationPayment(t, r4App, r4GW, "R4-PAID", "0.30")
	assertDataCode(t, r4App, postGateway(t, r4App, r4GW, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": "20260624", "req_seq_id": "R4-CL-PAID", "huifu_id": r4Paid.HuifuID,
		"org_req_date": r4Paid.ReqDate, "org_req_seq_id": r4Paid.ReqSeqID,
	}), "LS200004")
}

func TestV3SameReqSeqIDFullLifecycleIsolation(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var mu sync.Mutex
	var notifies []map[string]any
	var webhooks []map[string]any
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		var data map[string]any
		_ = json.Unmarshal([]byte(r.Form.Get("resp_data")), &data)
		mu.Lock()
		notifies = append(notifies, map[string]any{"path": r.URL.Path, "data": data})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(data["req_seq_id"])))
	}))
	defer notifySrv.Close()
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var payload map[string]any
		_ = json.Unmarshal(raw, &payload)
		mu.Lock()
		webhooks = append(webhooks, payload)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()
	if _, err := app.setRuntimeWebhookTarget(whSrv.URL + "/wh"); err != nil {
		t.Fatal(err)
	}

	h1 := "6666000100000001"
	h2 := "6666000100000002"
	d1 := "20261118"
	d2 := "20261117"

	// 4 colliding payments with identical req_seq_id="COLLIDE-PAY"
	agg1 := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "COLLIDE-PAY", "req_date": d1, "huifu_id": h1,
		"trade_type": "A_NATIVE", "trans_amt": "1.11", "goods_desc": "agg1", "notify_url": notifySrv.URL + "/agg1",
	})
	host1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "COLLIDE-PAY", "req_date": d1, "huifu_id": h1,
		"trans_amt": "2.22", "goods_desc": "host1", "pre_order_type": "1",
		"hosting_data": `{"project_title":"H1","project_id":"PH1"}`, "notify_url": notifySrv.URL + "/host1",
	})
	host2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "COLLIDE-PAY", "req_date": d2, "huifu_id": h2,
		"trans_amt": "3.33", "goods_desc": "host2", "pre_order_type": "1",
		"hosting_data": `{"project_title":"H2","project_id":"PH2"}`, "notify_url": notifySrv.URL + "/host2",
	})
	agg2 := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "COLLIDE-PAY", "req_date": d2, "huifu_id": h2,
		"trade_type": "A_NATIVE", "trans_amt": "4.44", "goods_desc": "agg2", "notify_url": notifySrv.URL + "/agg2",
	})
	for _, r := range []SignedResponse{agg1, host1, host2, agg2} {
		if code := stringValue(r.Data["resp_code"]); code != "00000000" && code != "00000100" {
			t.Fatalf("unexpected create resp: %+v", r.Data)
		}
	}
	po1 := stringValue(host1.Data["pre_order_id"])
	po2 := stringValue(host2.Data["pre_order_id"])

	// Confirm host2 via callback/confirm/admin using po2; host1 must stay P!
	cbRec := httptest.NewRecorder()
	ctrl.ServeHTTP(cbRec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__merchant/hosting/callback?pre_order_id="+po2, nil))
	if cbRec.Code != http.StatusOK {
		t.Fatalf("callback po2 failed: %d %s", cbRec.Code, cbRec.Body.String())
	}
	var cbBody map[string]any
	_ = json.Unmarshal(cbRec.Body.Bytes(), &cbBody)
	if stringValue(cbBody["pre_order_id"]) != po2 || stringValue(cbBody["huifu_id"]) != h2 {
		t.Fatalf("callback po2 hit wrong entity: %+v", cbBody)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": po2}); code != http.StatusOK || body["pre_order_id"] != po2 || body["huifu_id"] != h2 {
		t.Fatalf("admin hosting success po2 failed: %d %+v", code, body)
	}
	// Ambiguous bare req_seq_id on callback/confirm must be rejected 409!
	ambRec := httptest.NewRecorder()
	ctrl.ServeHTTP(ambRec, httptest.NewRequest(http.MethodGet, "http://127.0.0.1/__merchant/hosting/callback?req_seq_id=COLLIDE-PAY", nil))
	if ambRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 for ambiguous hosting callback, got %d %s", ambRec.Code, ambRec.Body.String())
	}

	hq1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-1", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "COLLIDE-PAY",
	})
	hq2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-2", "huifu_id": h2, "org_req_date": d2, "org_req_seq_id": "COLLIDE-PAY",
	})
	if stringValue(hq1.Data["trans_stat"]) != "P" || stringValue(hq2.Data["trans_stat"]) != "S" {
		t.Fatalf("expected host1=P host2=S, got host1=%s host2=%s", stringValue(hq1.Data["trans_stat"]), stringValue(hq2.Data["trans_stat"]))
	}

	// Now confirm host1 via /__merchant/hosting/confirm?pre_order_id=po1 and query to S
	cfReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__merchant/hosting/confirm", strings.NewReader(`{"pre_order_id":"`+po1+`"}`))
	cfReq.Header.Set("Content-Type", "application/json")
	cfReq.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	cfRec := httptest.NewRecorder()
	ctrl.ServeHTTP(cfRec, cfReq)
	if cfRec.Code != http.StatusOK {
		t.Fatalf("confirm po1 failed: %d %s", cfRec.Code, cfRec.Body.String())
	}
	hq1b := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-1B", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "COLLIDE-PAY",
	})
	if stringValue(hq1b.Data["trans_stat"]) != "S" {
		t.Fatalf("expected host1=S after confirm, got %+v", hq1b.Data)
	}

	// Settle agg2 and agg1 independently -> both must send notify + webhook!
	for _, spec := range []struct{ h, d string }{{h2, d2}, {h1, d1}} {
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": spec.h, "req_date": spec.d, "req_seq_id": "COLLIDE-PAY"})
		q := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": spec.h, "req_date": spec.d, "req_seq_id": "COLLIDE-PAY"})
		if stringValue(q.Data["trans_stat"]) != "S" {
			t.Fatalf("agg settle %s/%s failed: %+v", spec.h, spec.d, q.Data)
		}
	}

	// Colliding refunds with identical req_seq_id="COLLIDE-RF"
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": d1, "req_seq_id": "COLLIDE-RF", "huifu_id": h1, "ord_amt": "0.11",
		"org_req_date": d1, "org_req_seq_id": "COLLIDE-PAY", "notify_url": notifySrv.URL + "/rf1",
	}), "00000100")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": d2, "req_seq_id": "COLLIDE-RF", "huifu_id": h2, "ord_amt": "0.22",
		"org_req_date": d2, "org_req_seq_id": "COLLIDE-PAY", "notify_url": notifySrv.URL + "/rf2",
	}), "00000100")
	for _, spec := range []struct{ h, d string }{{h2, d2}, {h1, d1}} {
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": spec.h, "org_req_date": spec.d, "org_req_seq_id": "COLLIDE-RF"})
		rq := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": spec.h, "org_req_date": spec.d, "org_req_seq_id": "COLLIDE-RF"})
		if stringValue(rq.Data["trans_stat"]) != "S" {
			t.Fatalf("refundquery %s/%s failed: %+v", spec.h, spec.d, rq.Data)
		}
	}

	// Colliding closes with identical req_seq_id="COLLIDE-CL" on two pending payments sharing req_seq_id="COLLIDE-TO-CL"
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "COLLIDE-TO-CL", "req_date": d1, "huifu_id": h1,
		"trade_type": "A_NATIVE", "trans_amt": "0.50", "goods_desc": "cl1", "notify_url": notifySrv.URL + "/cl1",
	}), "00000100")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "COLLIDE-TO-CL", "req_date": d2, "huifu_id": h2,
		"trade_type": "A_NATIVE", "trans_amt": "0.60", "goods_desc": "cl2", "notify_url": notifySrv.URL + "/cl2",
	}), "00000100")
	app.advanceClock(65 * time.Second)
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": d1, "req_seq_id": "COLLIDE-CL", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "COLLIDE-TO-CL",
	}), "00000000")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": d2, "req_seq_id": "COLLIDE-CL", "huifu_id": h2, "org_req_date": d2, "org_req_seq_id": "COLLIDE-TO-CL",
	}), "00000000")
	for _, spec := range []struct{ h, d string }{{h2, d2}, {h1, d1}} {
		postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
			"req_date": d1, "req_seq_id": "CQ-1-" + spec.h, "huifu_id": spec.h, "org_req_date": spec.d, "org_req_seq_id": "COLLIDE-TO-CL",
		})
		cq := postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
			"req_date": d1, "req_seq_id": "CQ-2-" + spec.h, "huifu_id": spec.h, "org_req_date": spec.d, "org_req_seq_id": "COLLIDE-TO-CL",
		})
		if stringValue(cq.Data["trans_stat"]) != "S" || stringValue(cq.Data["org_trans_stat"]) != "F" {
			t.Fatalf("closequery %s/%s expected S/F, got %+v", spec.h, spec.d, cq.Data)
		}
	}

	// Verify all 8 auto-notifies (4 payments + 2 refunds + 2 closes) and 8 webhooks arrived at their distinct receivers
	mu.Lock()
	gotNotifyPaths := map[string]string{}
	for _, n := range notifies {
		d := n["data"].(map[string]any)
		amt := firstNonEmpty(stringValue(d["trans_amt"]), stringValue(d["ord_amt"]), stringValue(d["close_stat"]))
		gotNotifyPaths[stringValue(n["path"])] = stringValue(d["huifu_id"]) + ":" + amt
	}
	whCount := len(webhooks)
	mu.Unlock()
	for path, want := range map[string]string{
		"/agg1":  h1 + ":1.11",
		"/host1": h1 + ":2.22",
		"/host2": h2 + ":3.33",
		"/agg2":  h2 + ":4.44",
		"/rf1":   h1 + ":0.11",
		"/rf2":   h2 + ":0.22",
		"/cl1":   h1 + ":S",
		"/cl2":   h2 + ":S",
	} {
		if gotNotifyPaths[path] != want {
			t.Fatalf("notify %s = %q, want %q; all=%+v", path, gotNotifyPaths[path], want, gotNotifyPaths)
		}
	}
	if whCount != 8 {
		t.Fatalf("expected 8 auto webhooks, got %d", whCount)
	}

	// Manual /__admin/deliver: ambiguous bare req_seq_id must fail 400; disambiguated must deliver to exact target!
	ambDelCode, _ := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
		"channel": "notify", "entity_type": "payment", "req_seq_id": "COLLIDE-PAY", "outcome": "success",
	})
	if ambDelCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for ambiguous manual payment delivery, got %d", ambDelCode)
	}
	okDelCode, okDelBody := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
		"channel": "notify", "entity_type": "close", "kind": "aggregation", "huifu_id": h2, "req_date": d2, "req_seq_id": "COLLIDE-CL", "outcome": "success",
	})
	if okDelCode != http.StatusOK || okDelBody["ok"] != true {
		t.Fatalf("disambiguated close manual delivery failed: %d %+v", okDelCode, okDelBody)
	}

	// UI snapshot and final-state.json must preserve ALL 6 payments, 2 refunds, 2 closes without dropping collisions!
	snap := app.uiSnapshotFor(true)
	counts := snap["counts"].(map[string]int)
	if counts["payments"] != 6 || counts["refunds"] != 2 || counts["closes"] != 2 {
		t.Fatalf("UI counts mismatch: %+v", counts)
	}
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	rawFinal, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var finalDoc map[string]any
	if err := json.Unmarshal(rawFinal, &finalDoc); err != nil {
		t.Fatal(err)
	}
	repPayments := finalDoc["payments"].(map[string]any)
	repRefunds := finalDoc["refunds"].(map[string]any)
	repCloses := finalDoc["closes"].(map[string]any)
	if len(repPayments) != 6 || len(repRefunds) != 2 || len(repCloses) != 2 {
		t.Fatalf("final-state counts mismatch: payments=%d refunds=%d closes=%d", len(repPayments), len(repRefunds), len(repCloses))
	}
}

func TestV3CloseQueryRequiredFieldsAndInterleavedCloseStability(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()

	// 1. closequery missing req_date or req_seq_id must reject LS000002 and NOT advance state
	p1 := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "CQ-REQ-1", "req_date": "20261118", "huifu_id": "6666000100000001",
		"trade_type": "A_NATIVE", "trans_amt": "0.50", "goods_desc": "cq req",
	})
	assertDataCode(t, app, p1, "00000100")
	app.advanceClock(65 * time.Second)
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": "20261118", "req_seq_id": "CL-REQ-1", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_req_seq_id": "CQ-REQ-1",
	}), "00000000")

	for _, bad := range []map[string]any{
		{"req_seq_id": "CQ-NO-DATE", "huifu_id": "6666000100000001", "org_req_date": "20261118", "org_req_seq_id": "CQ-REQ-1"},
		{"req_date": "20261118", "huifu_id": "6666000100000001", "org_req_date": "20261118", "org_req_seq_id": "CQ-REQ-1"},
		{"req_date": "20261118", "req_seq_id": "CQ-NO-ORGDATE", "huifu_id": "6666000100000001", "org_req_seq_id": "CQ-REQ-1"},
		{"req_date": "20261118", "req_seq_id": "CQ-NO-HUIFU", "org_req_date": "20261118", "org_req_seq_id": "CQ-REQ-1"},
	} {
		resp := postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", bad)
		assertDataCode(t, app, resp, "LS000002")
	}
	// Verify invalid closequeries did NOT advance query_count: 1st valid closequery is still P!
	cqValid1 := postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "CQ-V-1", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_req_seq_id": "CQ-REQ-1",
	})
	if stringValue(cqValid1.Data["trans_stat"]) != "P" || stringValue(cqValid1.Data["req_seq_id"]) != "CQ-V-1" || stringValue(cqValid1.Data["req_date"]) != "20261118" {
		t.Fatalf("first valid closequery should be P with echoed req_date/req_seq_id, got %+v", cqValid1.Data)
	}

	// 2. Interleaving A: pending close pauses simulated auto-pay-to-S on scanpay/query!
	for i := 0; i < 3; i++ {
		pq := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": "6666000100000001", "req_date": "20261118", "req_seq_id": "CQ-REQ-1",
		})
		if stringValue(pq.Data["trans_stat"]) != "P" {
			t.Fatalf("scanpay/query #%d while close pending promoted to %s, want P", i+1, stringValue(pq.Data["trans_stat"]))
		}
	}
	cqValid2 := postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "CQ-V-2", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_hf_seq_id": stringValue(p1.Data["hf_seq_id"]),
	})
	if stringValue(cqValid2.Data["trans_stat"]) != "S" || stringValue(cqValid2.Data["org_trans_stat"]) != "F" {
		t.Fatalf("expected close S and org F, got %+v", cqValid2.Data)
	}
	// Post-close scanpay/query stays F, refund rejected
	if got := stringValue(postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000001", "req_date": "20261118", "req_seq_id": "CQ-REQ-1",
	}).Data["trans_stat"]); got != "F" {
		t.Fatalf("post-close scanpay/query = %s, want F", got)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": "20261118", "req_seq_id": "RF-CLOSED-1", "huifu_id": "6666000100000001",
		"ord_amt": "0.10", "org_req_date": "20261118", "org_req_seq_id": "CQ-REQ-1",
	}), "LS200002")

	// 3. Interleaving B: if payment ALREADY reached terminal S, settling a pending close MUST mark close F and NEVER flip payment S -> F!
	app.mu.Lock()
	paidP := &Payment{
		Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20261118", ReqSeqID: "ALREADY-S-1",
		HFSeqID: "HF-ALREADYS-1", TradeType: "A_NATIVE", TransAmt: "0.80", TransAmtFen: 80,
		RefundableAmt: "0.80", RefundableFen: 80, State: "S",
	}
	app.storePaymentLocked(paidP)
	app.storeCloseLocked(paidP, &CloseOperation{
		Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20261118", ReqSeqID: "CL-ALREADYS-1",
		PaymentReqSeqID: "ALREADY-S-1", PaymentReqDate: "20261118", PaymentHFSeqID: "HF-ALREADYS-1", State: "P",
	})
	app.mu.Unlock()
	postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "CQ-AS-1", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_req_seq_id": "ALREADY-S-1",
	})
	cqAS2 := postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"req_date": "20261118", "req_seq_id": "CQ-AS-2", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_req_seq_id": "ALREADY-S-1",
	})
	if stringValue(cqAS2.Data["trans_stat"]) != "F" || stringValue(cqAS2.Data["org_trans_stat"]) != "S" {
		t.Fatalf("close on already-S payment must yield close F / org S, got %+v", cqAS2.Data)
	}
	if got := stringValue(postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000001", "req_date": "20261118", "req_seq_id": "ALREADY-S-1",
	}).Data["trans_stat"]); got != "S" {
		t.Fatalf("already-S payment flipped to %s after closequery", got)
	}
}

func TestV4AlternateLocatorUniquenessAndLookup(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var mu sync.Mutex
	var notifyPayloads []map[string]any
	var webhookPayloads []map[string]any
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/notify":
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse notify form: %v", err)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(r.Form.Get("resp_data")), &payload); err != nil {
				t.Errorf("decode notify resp_data: %v", err)
			}
			mu.Lock()
			notifyPayloads = append(notifyPayloads, payload)
			mu.Unlock()
			_, _ = w.Write([]byte(expectedNotifyACK(stringValue(payload["req_seq_id"]))))
		case "/webhook":
			raw, _ := io.ReadAll(r.Body)
			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Errorf("decode webhook payload: %v", err)
			}
			mu.Lock()
			webhookPayloads = append(webhookPayloads, payload)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer receiver.Close()
	if err := app.addWebhookTarget(receiver.URL + "/webhook"); err != nil {
		t.Fatal(err)
	}

	h1 := "6666000100000001"
	h2 := "6666000100000002"
	d1 := "20261118"
	d2 := "20261117"
	seq := "LOCATOR-REUSED"

	// 1. Hosting: same merchant, two dates, same req_seq_id, amounts 1.25 / 2.75 + second merchant same req_seq_id
	hostOrder1 := map[string]any{
		"req_seq_id": seq, "req_date": d1, "huifu_id": h1, "trans_amt": "1.25",
		"goods_desc": "host d1", "pre_order_type": "1",
		"hosting_data": `{"project_id":"LOCAL","project_title":"LOCAL"}`,
		"notify_url":   receiver.URL + "/notify",
	}
	hPre1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", hostOrder1)
	assertDataCode(t, app, hPre1, "00000000")
	// Query first order BEFORE second order is created to ensure issued ID does not change later
	hQry1Before := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-1", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": seq,
	})
	assertDataCode(t, app, hQry1Before, "00000000")
	hostParty1 := stringValue(hQry1Before.Data["party_order_id"])
	hostOutTrans1 := stringValue(hQry1Before.Data["out_trans_id"])
	if hostParty1 == "" || hostOutTrans1 == "" {
		t.Fatalf("hosting query missing alternate IDs: %+v", hQry1Before.Data)
	}

	// Idempotent replay on hosting preorder must preserve pre_order_id and party_order_id
	hPre1Replay := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", hostOrder1)
	assertDataCode(t, app, hPre1Replay, "00000000")
	if stringValue(hPre1Replay.Data["pre_order_id"]) != stringValue(hPre1.Data["pre_order_id"]) {
		t.Fatalf("hosting idempotent replay changed pre_order_id: %v vs %v", hPre1Replay.Data, hPre1.Data)
	}

	// Second hosting order: same merchant, different date, same req_seq_id, amount 2.75
	hPre2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": seq, "req_date": d2, "huifu_id": h1, "trans_amt": "2.75",
		"goods_desc": "host d2", "pre_order_type": "1",
		"hosting_data": `{"project_id":"LOCAL","project_title":"LOCAL"}`,
		"notify_url":   receiver.URL + "/notify",
	})
	assertDataCode(t, app, hPre2, "00000000")
	hQry2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-2", "huifu_id": h1, "org_req_date": d2, "org_req_seq_id": seq,
	})
	assertDataCode(t, app, hQry2, "00000000")
	hostParty2 := stringValue(hQry2.Data["party_order_id"])

	// Third hosting order: different merchant, same date & req_seq_id
	hPreM2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": seq, "req_date": d1, "huifu_id": h2, "trans_amt": "3.50",
		"goods_desc": "host m2", "pre_order_type": "1",
		"hosting_data": `{"project_id":"LOCAL","project_title":"LOCAL"}`,
	})
	assertDataCode(t, app, hPreM2, "00000000")
	hQryM2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-M2", "huifu_id": h2, "org_req_date": d1, "org_req_seq_id": seq,
	})
	assertDataCode(t, app, hQryM2, "00000000")
	hostPartyM2 := stringValue(hQryM2.Data["party_order_id"])

	if hostParty1 == hostParty2 || hostParty1 == hostPartyM2 || hostParty2 == hostPartyM2 {
		t.Fatalf("hosting party_order_id collided: %q, %q, %q", hostParty1, hostParty2, hostPartyM2)
	}
	// First order's ID must remain unchanged after creating colliding seq orders
	hQry1After := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-1-AFTER", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": seq,
	})
	if stringValue(hQry1After.Data["party_order_id"]) != hostParty1 {
		t.Fatalf("first hosting party_order_id mutated after second order: got %s want %s", hQry1After.Data["party_order_id"], hostParty1)
	}

	// Bare party_order_id lookup (no huifu_id, no org_req_date) resolves each order exactly
	for _, tc := range []struct {
		id, amt, wantHuifu, wantDate string
	}{
		{hostParty1, "1.25", h1, d1},
		{hostParty2, "2.75", h1, d2},
		{hostPartyM2, "3.50", h2, d1},
	} {
		got := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": d1, "req_seq_id": "HQ-BARE-" + tc.amt, "party_order_id": tc.id,
		})
		assertDataCode(t, app, got, "00000000")
		if stringValue(got.Data["trans_amt"]) != tc.amt || stringValue(got.Data["huifu_id"]) != tc.wantHuifu || stringValue(got.Data["org_req_date"]) != tc.wantDate {
			t.Fatalf("bare party_order_id=%s returned %+v, want amt=%s huifu=%s date=%s", tc.id, got.Data, tc.amt, tc.wantHuifu, tc.wantDate)
		}
	}
	// Wrong merchant or wrong org_req_date with valid party_order_id -> LS000004
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-BAD-MER", "huifu_id": h2, "party_order_id": hostParty1,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-BAD-DATE", "org_req_date": d2, "party_order_id": hostParty1,
	}), "LS000004")

	// Splitpay query on the two same-seq hosting orders must yield distinct sub-order IDs
	sp1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-1", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": seq,
	})
	sp2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-2", "huifu_id": h1, "org_req_date": d2, "org_req_seq_id": seq,
	})
	assertDataCode(t, app, sp1, "00000000")
	assertDataCode(t, app, sp2, "00000000")
	var spList1, spList2 []map[string]any
	if err := json.Unmarshal([]byte(stringValue(sp1.Data["trans_list"])), &spList1); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(stringValue(sp2.Data["trans_list"])), &spList2); err != nil {
		t.Fatal(err)
	}
	if stringValue(spList1[0]["party_order_id"]) == stringValue(spList2[0]["party_order_id"]) ||
		stringValue(spList1[0]["org_hf_seq_id"]) == stringValue(spList2[0]["org_hf_seq_id"]) {
		t.Fatalf("splitpay sub-order IDs collided across dates: %+v vs %+v", spList1, spList2)
	}

	// Settle both hosting orders and refund each via org_party_order_id -> verify queryRefundInfo, notify, webhook
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(hPre1.Data["pre_order_id"])})
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(hPre2.Data["pre_order_id"])})

	rfH2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-HOST-2", "huifu_id": h1, "ord_amt": "0.50",
		"org_req_date": d2, "org_party_order_id": hostParty2,
	})
	assertDataCode(t, app, rfH2, "00000000")
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": d1, "req_seq_id": "QRY-RF-H2-1", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-HOST-2",
	})
	rfH2Qry := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": d1, "req_seq_id": "QRY-RF-H2-2", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-HOST-2",
	})
	assertDataCode(t, app, rfH2Qry, "00000000")
	if got := stringValue(rfH2Qry.Data["org_party_order_id"]); got != hostParty2 {
		t.Fatalf("hosting refund query org_party_order_id = %s, want %s", got, hostParty2)
	}
	if got := stringValue(rfH2Qry.Data["org_out_order_id"]); got == "" || got == "ORDER-"+seq {
		t.Fatalf("hosting refund query org_out_order_id should come from original order, got %q", got)
	}

	// 2. Aggregation: same merchant, two dates, same req_seq_id, amounts 1.25 / 2.75 + second merchant
	aggOrder1 := map[string]any{
		"req_seq_id": seq, "req_date": d1, "huifu_id": h1, "trade_type": "A_NATIVE",
		"trans_amt": "1.25", "goods_desc": "agg d1", "notify_url": receiver.URL + "/notify",
	}
	aCre1 := postGateway(t, app, gw, "/v4/trade/payment/create", aggOrder1)
	assertDataCode(t, app, aCre1, "00000100")
	aggOut1 := stringValue(aCre1.Data["out_ord_id"])
	aggParty1 := stringValue(aCre1.Data["party_order_id"])
	if aggOut1 == "" || aggParty1 == "" {
		t.Fatalf("aggregation create missing alternate IDs: %+v", aCre1.Data)
	}
	// Idempotent replay must return identical out_ord_id and party_order_id
	aCre1Replay := postGateway(t, app, gw, "/v4/trade/payment/create", aggOrder1)
	assertDataCode(t, app, aCre1Replay, "00000000")
	if stringValue(aCre1Replay.Data["out_ord_id"]) != aggOut1 || stringValue(aCre1Replay.Data["party_order_id"]) != aggParty1 {
		t.Fatalf("aggregation idempotent replay changed alternate IDs: first=%+v replay=%+v", aCre1.Data, aCre1Replay.Data)
	}

	aCre2 := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": seq, "req_date": d2, "huifu_id": h1, "trade_type": "A_NATIVE",
		"trans_amt": "2.75", "goods_desc": "agg d2", "notify_url": receiver.URL + "/notify",
	})
	assertDataCode(t, app, aCre2, "00000100")
	aggOut2 := stringValue(aCre2.Data["out_ord_id"])
	aggParty2 := stringValue(aCre2.Data["party_order_id"])

	aCreM2 := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": seq, "req_date": d1, "huifu_id": h2, "trade_type": "A_NATIVE",
		"trans_amt": "4.50", "goods_desc": "agg m2",
	})
	assertDataCode(t, app, aCreM2, "00000100")
	aggOutM2 := stringValue(aCreM2.Data["out_ord_id"])
	aggPartyM2 := stringValue(aCreM2.Data["party_order_id"])

	if aggOut1 == aggOut2 || aggOut1 == aggOutM2 || aggOut2 == aggOutM2 {
		t.Fatalf("aggregation out_ord_id collided: %q, %q, %q", aggOut1, aggOut2, aggOutM2)
	}
	if aggParty1 == aggParty2 || aggParty1 == aggPartyM2 || aggParty2 == aggPartyM2 || aggParty1 == hostParty1 {
		t.Fatalf("aggregation party_order_id collided: %q, %q, %q, host=%q", aggParty1, aggParty2, aggPartyM2, hostParty1)
	}

	// huifu_id + out_ord_id (without req_date) locates exact order and stabilizes party_order_id & out_trans_id
	for _, tc := range []struct {
		huifu, outOrd, party, amt, wantDate string
	}{
		{h1, aggOut1, aggParty1, "1.25", d1},
		{h1, aggOut2, aggParty2, "2.75", d2},
		{h2, aggOutM2, aggPartyM2, "4.50", d1},
	} {
		q1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": tc.huifu, "out_ord_id": tc.outOrd,
		})
		assertDataCode(t, app, q1, "00000000")
		q2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": tc.huifu, "out_ord_id": tc.outOrd,
		})
		assertDataCode(t, app, q2, "00000000")
		if stringValue(q2.Data["trans_amt"]) != tc.amt || stringValue(q2.Data["req_date"]) != tc.wantDate || stringValue(q2.Data["trans_stat"]) != "S" {
			t.Fatalf("out_ord_id=%s query returned %+v, want amt=%s date=%s S", tc.outOrd, q2.Data, tc.amt, tc.wantDate)
		}
		if stringValue(q2.Data["party_order_id"]) != tc.party || stringValue(q2.Data["out_ord_id"]) != tc.outOrd {
			t.Fatalf("query response overwrote alternate IDs: got party=%s out=%s, want party=%s out=%s", q2.Data["party_order_id"], q2.Data["out_ord_id"], tc.party, tc.outOrd)
		}
		if got := stringValue(q2.Data["out_trans_id"]); got == "" || got == "OUT-"+seq {
			t.Fatalf("query response out_trans_id should be unique per order, got %q", got)
		}
	}

	// Cross-merchant, wrong-date, and cross-product negative checks
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": h2, "out_ord_id": aggOut1,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": h1, "req_date": d2, "out_ord_id": aggOut1,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "HQ-XPROD", "party_order_id": aggParty1,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-XPROD-AGG", "huifu_id": h1, "ord_amt": "0.10",
		"org_req_date": d1, "org_party_order_id": hostParty1,
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-XPROD-HOST", "huifu_id": h1, "ord_amt": "0.10",
		"org_req_date": d1, "org_party_order_id": aggParty1,
	}), "LS000004")

	// Refund aggregation order 2 via org_party_order_id and check notify & webhook party_order_id
	rfAgg2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-AGG-2", "huifu_id": h1, "ord_amt": "0.25",
		"org_req_date": d2, "org_party_order_id": aggParty2,
	})
	assertDataCode(t, app, rfAgg2, "00000100")
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-AGG-2",
	})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-AGG-2",
	})

	mu.Lock()
	var gotHostRFNotify, gotAggRFNotify string
	var gotHostRFWebhook, gotAggRFWebhook string
	for _, n := range notifyPayloads {
		switch stringValue(n["req_seq_id"]) {
		case "RF-HOST-2":
			gotHostRFNotify = stringValue(n["party_order_id"])
		case "RF-AGG-2":
			gotAggRFNotify = stringValue(n["party_order_id"])
		}
	}
	for _, wh := range webhookPayloads {
		if stringValue(wh["event_type"]) != webhookEventRefund {
			continue
		}
		switch stringValue(wh["req_seq_id"]) {
		case "RF-HOST-2":
			gotHostRFWebhook = stringValue(wh["party_order_id"])
		case "RF-AGG-2":
			gotAggRFWebhook = stringValue(wh["party_order_id"])
		}
	}
	mu.Unlock()
	if gotHostRFNotify != hostParty2 || gotHostRFWebhook != hostParty2 {
		t.Fatalf("hosting refund notify/webhook party_order_id = (%q, %q), want %q", gotHostRFNotify, gotHostRFWebhook, hostParty2)
	}
	if gotAggRFNotify != aggParty2 || gotAggRFWebhook != aggParty2 {
		t.Fatalf("aggregation refund notify/webhook party_order_id = (%q, %q), want %q", gotAggRFNotify, gotAggRFWebhook, aggParty2)
	}
}

func TestV4AlternateLocatorMaxSeqLenAndChannelProjection(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	// 1. Aggregation with max 128-char req_seq_id and U_MICROPAY channel projection
	aggMaxSeq := strings.Repeat("A", 128)
	uCreate := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": aggMaxSeq, "req_date": "20261118", "huifu_id": "6666000100000001",
		"trade_type": "U_MICROPAY", "trans_amt": "1.25", "goods_desc": "max seq unionpay",
		"method_expand":        `{"auth_code":"280000000000000001"}`,
		"terminal_device_data": `{"device_ip":"192.0.2.11","location":"+30.00/+120.00"}`,
	})
	assertDataCode(t, app, uCreate, "00000100")
	outOrdID := stringValue(uCreate.Data["out_ord_id"])
	partyOrderID := stringValue(uCreate.Data["party_order_id"])
	if len(outOrdID) == 0 || len(outOrdID) > 32 {
		t.Fatalf("out_ord_id length %d violates max 32 contract (%q)", len(outOrdID), outOrdID)
	}
	if len(partyOrderID) == 0 || len(partyOrderID) > 64 {
		t.Fatalf("party_order_id length %d violates max 64 contract (%q)", len(partyOrderID), partyOrderID)
	}
	upResp, err := parseJSONStringObject(stringValue(uCreate.Data["unionpay_response"]))
	if err != nil {
		t.Fatalf("unionpay_response parse failed: %v", err)
	}
	if stringValue(upResp["party_order_id"]) != partyOrderID {
		t.Fatalf("unionpay_response.party_order_id = %q, want %q", upResp["party_order_id"], partyOrderID)
	}

	// Second U_MICROPAY order on another date with same 128-char req_seq_id
	uCreate2 := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": aggMaxSeq, "req_date": "20261117", "huifu_id": "6666000100000001",
		"trade_type": "U_MICROPAY", "trans_amt": "2.75", "goods_desc": "max seq unionpay 2",
		"method_expand":        `{"auth_code":"280000000000000002"}`,
		"terminal_device_data": `{"device_ip":"192.0.2.12","location":"+30.00/+120.00"}`,
	})
	assertDataCode(t, app, uCreate2, "00000100")
	if stringValue(uCreate2.Data["out_ord_id"]) == outOrdID || stringValue(uCreate2.Data["party_order_id"]) == partyOrderID {
		t.Fatalf("max-len U_MICROPAY alternate IDs collided")
	}

	// Query by out_ord_id -> P -> S, check out_trans_id length <= 64, then refund by org_party_order_id
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000001", "out_ord_id": outOrdID,
	})
	uQry := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000001", "out_ord_id": outOrdID,
	})
	assertDataCode(t, app, uQry, "00000000")
	if outTrans := stringValue(uQry.Data["out_trans_id"]); len(outTrans) == 0 || len(outTrans) > 64 {
		t.Fatalf("out_trans_id length %d violates max 64 (%q)", len(outTrans), outTrans)
	}
	if stringValue(uQry.Data["trans_amt"]) != "1.25" || stringValue(uQry.Data["party_order_id"]) != partyOrderID {
		t.Fatalf("max-len out_ord_id query mismatch: %+v", uQry.Data)
	}
	uRf := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": "20261118", "req_seq_id": "RF-MAXLEN-AGG", "huifu_id": "6666000100000001",
		"ord_amt": "0.25", "org_req_date": "20261118", "org_party_order_id": partyOrderID,
	})
	assertDataCode(t, app, uRf, "00000100")

	// 2. Hosting with max 64-char req_seq_id
	hostMaxSeq := strings.Repeat("H", 64)
	hPre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": hostMaxSeq, "req_date": "20261118", "huifu_id": "6666000100000001",
		"trans_amt": "1.25", "goods_desc": "host max seq", "pre_order_type": "1",
		"hosting_data": `{"project_id":"LOCAL","project_title":"LOCAL"}`,
	})
	assertDataCode(t, app, hPre, "00000000")
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(hPre.Data["pre_order_id"])})
	hQry := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": "20261118", "req_seq_id": "HQ-MAX-1", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_req_seq_id": hostMaxSeq,
	})
	assertDataCode(t, app, hQry, "00000000")
	hParty := stringValue(hQry.Data["party_order_id"])
	hOutTrans := stringValue(hQry.Data["out_trans_id"])
	if len(hParty) == 0 || len(hParty) > 64 || len(hOutTrans) == 0 || len(hOutTrans) > 64 {
		t.Fatalf("hosting max-seq locators violate max 64: party=%q out_trans=%q", hParty, hOutTrans)
	}
	hBare := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": "20261118", "req_seq_id": "HQ-MAX-BARE", "party_order_id": hParty,
	})
	assertDataCode(t, app, hBare, "00000000")
	if stringValue(hBare.Data["trans_amt"]) != "1.25" {
		t.Fatalf("hosting max-seq bare query returned %+v", hBare.Data)
	}
	spMax := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": "20261118", "req_seq_id": "SP-MAX", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "org_req_seq_id": hostMaxSeq,
	})
	assertDataCode(t, app, spMax, "00000000")
	var spItems []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spMax.Data["trans_list"])), &spItems); err != nil {
		t.Fatal(err)
	}
	for _, item := range spItems {
		if p := stringValue(item["party_order_id"]); len(p) == 0 || len(p) > 64 {
			t.Fatalf("splitpay sub-order party_order_id exceeds max 64: %q", p)
		}
	}

	// 3. Guard: ChannelResponse cannot overwrite protected top-level order locators
	ext := addAggregationQueryExtensions(map[string]any{
		"out_ord_id": "AUTH-OUT-ORD",
	}, Payment{
		Kind:         "aggregation",
		HuifuID:      "6666000100000001",
		ReqDate:      "20261118",
		ReqSeqID:     "REQ-GUARD",
		OutOrdID:     "AUTH-OUT-ORD",
		OutTransID:   "AUTH-OUT-TRANS",
		PartyOrderID: "AUTH-PARTY",
		TransAmt:     "1.00",
		State:        "S",
		ChannelResponse: map[string]any{
			"party_order_id": "HIJACK-PARTY",
			"out_ord_id":     "HIJACK-OUT-ORD",
			"out_trans_id":   "HIJACK-OUT-TRANS",
			"wx_response":    `{"ok":true}`,
		},
	})
	if stringValue(ext["party_order_id"]) != "AUTH-PARTY" || stringValue(ext["out_ord_id"]) != "AUTH-OUT-ORD" || stringValue(ext["out_trans_id"]) != "AUTH-OUT-TRANS" {
		t.Fatalf("channel projection overwrote protected order locators: %+v", ext)
	}
	if stringValue(ext["wx_response"]) != `{"ok":true}` {
		t.Fatalf("legitimate channel projection field missing: %+v", ext)
	}
}

func TestV4LegacyAmbiguousFallbackRejected(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	// Legacy/synthetic records without allocated PartyOrderID / OutOrdID must reject ambiguity (never pick an arbitrary order)
	app.mu.Lock()
	app.storePaymentLocked(&Payment{
		Kind: "hosting", HuifuID: "6666000100000001", ReqDate: "20261117", ReqSeqID: "LEGACY-SEQ",
		HFSeqID: "HF-LEG-H1", PreOrderID: "PO-LEG-1", TransAmt: "1.25", TransAmtFen: 125, State: "S",
	})
	app.storePaymentLocked(&Payment{
		Kind: "hosting", HuifuID: "6666000100000001", ReqDate: "20261118", ReqSeqID: "LEGACY-SEQ",
		HFSeqID: "HF-LEG-H2", PreOrderID: "PO-LEG-2", TransAmt: "2.75", TransAmtFen: 275, State: "S",
	})
	app.storePaymentLocked(&Payment{
		Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20261117", ReqSeqID: "LEGACY-SEQ",
		HFSeqID: "HF-LEG-A1", TransAmt: "1.25", TransAmtFen: 125, State: "S",
	})
	app.storePaymentLocked(&Payment{
		Kind: "aggregation", HuifuID: "6666000100000001", ReqDate: "20261118", ReqSeqID: "LEGACY-SEQ",
		HFSeqID: "HF-LEG-A2", TransAmt: "2.75", TransAmtFen: 275, State: "S",
	})
	app.mu.Unlock()

	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": "20261118", "req_seq_id": "Q-LEG-H", "party_order_id": "PARTY-LEGACY-SEQ",
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000001", "out_ord_id": "OUT-LEGACY-SEQ",
	}), "LS000004")

	// Disambiguated with date still resolves cleanly for legacy records
	hLeg := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": "20261118", "req_seq_id": "Q-LEG-H-OK", "huifu_id": "6666000100000001",
		"org_req_date": "20261118", "party_order_id": "PARTY-LEGACY-SEQ",
	})
	assertDataCode(t, app, hLeg, "00000000")
	if stringValue(hLeg.Data["trans_amt"]) != "2.75" {
		t.Fatalf("disambiguated legacy hosting query mismatch: %+v", hLeg.Data)
	}
	aLeg := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": "6666000100000001", "req_date": "20261117", "out_ord_id": "OUT-LEGACY-SEQ",
	})
	assertDataCode(t, app, aLeg, "00000000")
	if stringValue(aLeg.Data["trans_amt"]) != "1.25" {
		t.Fatalf("disambiguated legacy aggregation query mismatch: %+v", aLeg.Data)
	}
}

func buildSignedGatewayBody(t *testing.T, app *App, data map[string]any) []byte {
	t.Helper()
	signature, err := signData(data, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(Envelope{
		SysID:     firstNonEmpty(app.creds.SysID, "SYS"),
		ProductID: firstNonEmpty(app.creds.ProductID, "MYPAY"),
		Sign:      signature,
		Data:      data,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func postLoopbackSigned(t *testing.T, client *http.Client, app *App, url, huifuID string, body []byte) SignedResponse {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	req.Header.Set("jpt-x-skill-source", "hfps/1.6.0")
	req.Header.Set("jpt-x-skill-huifu_id", huifuID)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("%s status=%d body=%s", url, res.StatusCode, string(raw))
	}
	var resp SignedResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("decode %s: %v body=%s", url, err, string(raw))
	}
	if err := verifyData(resp.Data, resp.Sign, app.creds.GatewayPublic); err != nil {
		t.Fatalf("verify %s: %v", url, err)
	}
	return resp
}

func TestV5ConcurrentCreateIdempotencyAndConflict(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	srv := httptest.NewServer(gw)
	defer srv.Close()

	const (
		huifu1 = "6666000100000001"
		huifu2 = "6666000100000002"
		d1     = "20261118"
		d2     = "20261117"
		burst  = 32
		rounds = 10
	)
	clients := make([]*http.Client, burst)
	for i := range clients {
		clients[i] = &http.Client{Timeout: 10 * time.Second}
	}

	// 1. Concurrent identical aggregation creates -> single entity, single set of IDs, all locators queryable
	for round := 0; round < rounds; round++ {
		seq := fmt.Sprintf("V5-AGG-BURST-%d", round)
		payload := map[string]any{
			"req_seq_id": seq, "req_date": d1, "huifu_id": huifu1,
			"trade_type": "A_NATIVE", "trans_amt": "2.75", "goods_desc": "concurrent agg",
		}
		raw := buildSignedGatewayBody(t, app, payload)
		results := make([]SignedResponse, burst)
		var ready, done sync.WaitGroup
		start := make(chan struct{})
		ready.Add(burst)
		done.Add(burst)
		for i := 0; i < burst; i++ {
			go func(idx int) {
				defer done.Done()
				ready.Done()
				<-start
				results[idx] = postLoopbackSigned(t, clients[idx], app, srv.URL+"/v4/trade/payment/create", huifu1, raw)
			}(i)
		}
		ready.Wait()
		close(start)
		done.Wait()

		var wantHF, wantOut, wantParty string
		acceptedCount := 0
		replayCount := 0
		for i, res := range results {
			code := stringValue(res.Data["resp_code"])
			if code != "00000100" && code != "00000000" {
				t.Fatalf("agg round=%d worker=%d unexpected resp_code=%s data=%+v", round, i, code, res.Data)
			}
			if code == "00000100" {
				acceptedCount++
			} else {
				replayCount++
			}
			hf := stringValue(res.Data["hf_seq_id"])
			out := stringValue(res.Data["out_ord_id"])
			party := stringValue(res.Data["party_order_id"])
			if hf == "" || out == "" || party == "" {
				t.Fatalf("agg round=%d worker=%d missing IDs: %+v", round, i, res.Data)
			}
			if i == 0 {
				wantHF, wantOut, wantParty = hf, out, party
			} else if hf != wantHF || out != wantOut || party != wantParty {
				t.Fatalf("agg round=%d worker=%d issued divergent IDs: got (%s,%s,%s) want (%s,%s,%s)", round, i, hf, out, party, wantHF, wantOut, wantParty)
			}
		}
		if acceptedCount != 1 || replayCount != burst-1 {
			t.Fatalf("agg round=%d accepted=%d replay=%d, want 1 and %d", round, acceptedCount, replayCount, burst-1)
		}
		for _, qry := range []map[string]any{
			{"huifu_id": huifu1, "out_ord_id": wantOut},
			{"huifu_id": huifu1, "hf_seq_id": wantHF},
			{"huifu_id": huifu1, "req_date": d1, "req_seq_id": seq},
		} {
			qResp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", qry)
			assertDataCode(t, app, qResp, "00000000")
			if stringValue(qResp.Data["hf_seq_id"]) != wantHF || stringValue(qResp.Data["out_ord_id"]) != wantOut ||
				stringValue(qResp.Data["party_order_id"]) != wantParty || stringValue(qResp.Data["trans_amt"]) != "2.75" {
				t.Fatalf("agg round=%d query %+v returned %+v", round, qry, qResp.Data)
			}
		}
	}

	// 2. Concurrent identical hosting preorders -> single entity, identical pre_order_id, party_order_id & queryable
	for round := 0; round < rounds; round++ {
		seq := fmt.Sprintf("V5-HOST-BURST-%d", round)
		payload := map[string]any{
			"req_seq_id": seq, "req_date": d1, "huifu_id": huifu1,
			"pre_order_type": "3", "split_pay_flag": "Y",
			"trans_amt": "1.25", "goods_desc": "concurrent hosting",
			"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
		}
		raw := buildSignedGatewayBody(t, app, payload)
		results := make([]SignedResponse, burst)
		var ready, done sync.WaitGroup
		start := make(chan struct{})
		ready.Add(burst)
		done.Add(burst)
		for i := 0; i < burst; i++ {
			go func(idx int) {
				defer done.Done()
				ready.Done()
				<-start
				results[idx] = postLoopbackSigned(t, clients[idx], app, srv.URL+"/v2/trade/hosting/payment/preorder", huifu1, raw)
			}(i)
		}
		ready.Wait()
		close(start)
		done.Wait()

		var wantPre string
		acceptedCount := 0
		replayCount := 0
		for i, res := range results {
			assertDataCode(t, app, res, "00000000")
			if stringValue(res.Data["resp_desc"]) == "idempotent replay" {
				replayCount++
			} else {
				acceptedCount++
			}
			pre := stringValue(res.Data["pre_order_id"])
			if pre == "" {
				t.Fatalf("hosting round=%d worker=%d missing pre_order_id", round, i)
			}
			if i == 0 {
				wantPre = pre
			} else if pre != wantPre {
				t.Fatalf("hosting round=%d worker=%d divergent pre_order_id: got %s want %s", round, i, pre, wantPre)
			}
		}
		if acceptedCount != 1 || replayCount != burst-1 {
			t.Fatalf("hosting round=%d accepted=%d replay=%d, want 1 and %d", round, acceptedCount, replayCount, burst-1)
		}
		hq := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": d1, "req_seq_id": "V5-HQ-" + seq, "huifu_id": huifu1, "org_req_date": d1, "org_req_seq_id": seq,
		})
		assertDataCode(t, app, hq, "00000000")
		if stringValue(hq.Data["pre_order_id"]) != wantPre || stringValue(hq.Data["trans_amt"]) != "1.25" {
			t.Fatalf("hosting round=%d query mismatch: %+v", round, hq.Data)
		}
		hqParty := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": d1, "req_seq_id": "V5-HQP-" + seq, "party_order_id": stringValue(hq.Data["party_order_id"]),
		})
		assertDataCode(t, app, hqParty, "00000000")
		if stringValue(hqParty.Data["pre_order_id"]) != wantPre {
			t.Fatalf("hosting round=%d party_order_id lookup mismatch: %+v", round, hqParty.Data)
		}
	}

	// 3. Concurrent conflicting payloads on same natural key -> exactly 1 winner, all others LS000006, zero pollution
	for round := 0; round < rounds; round++ {
		aggSeq := fmt.Sprintf("V5-CONFLICT-AGG-%d", round)
		hostSeq := fmt.Sprintf("V5-CONFLICT-HOST-%d", round)

		aggResults := make([]SignedResponse, burst)
		aggAmounts := make([]string, burst)
		for i := 0; i < burst; i++ {
			aggAmounts[i] = fmt.Sprintf("1.%02d", 10+i)
		}
		var ready, done sync.WaitGroup
		start := make(chan struct{})
		ready.Add(burst)
		done.Add(burst)
		for i := 0; i < burst; i++ {
			raw := buildSignedGatewayBody(t, app, map[string]any{
				"req_seq_id": aggSeq, "req_date": d1, "huifu_id": huifu1,
				"trade_type": "A_NATIVE", "trans_amt": aggAmounts[i], "goods_desc": "conflict-" + aggAmounts[i],
			})
			go func(idx int, body []byte) {
				defer done.Done()
				ready.Done()
				<-start
				aggResults[idx] = postLoopbackSigned(t, clients[idx], app, srv.URL+"/v4/trade/payment/create", huifu1, body)
			}(i, raw)
		}
		ready.Wait()
		close(start)
		done.Wait()

		winnerIdx := -1
		conflictCount := 0
		for i, res := range aggResults {
			code := stringValue(res.Data["resp_code"])
			if code == "00000100" {
				if winnerIdx != -1 {
					t.Fatalf("agg conflict round=%d had multiple winners: %d and %d", round, winnerIdx, i)
				}
				winnerIdx = i
			} else if code == "LS000006" {
				conflictCount++
			} else {
				t.Fatalf("agg conflict round=%d worker=%d unexpected code %s", round, i, code)
			}
		}
		if winnerIdx == -1 || conflictCount != burst-1 {
			t.Fatalf("agg conflict round=%d winner=%d conflicts=%d", round, winnerIdx, conflictCount)
		}
		aggQ := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": huifu1, "out_ord_id": stringValue(aggResults[winnerIdx].Data["out_ord_id"]),
		})
		assertDataCode(t, app, aggQ, "00000000")
		if stringValue(aggQ.Data["trans_amt"]) != aggAmounts[winnerIdx] || stringValue(aggQ.Data["goods_desc"]) != "conflict-"+aggAmounts[winnerIdx] {
			t.Fatalf("agg conflict round=%d stored state polluted: %+v vs winner %s", round, aggQ.Data, aggAmounts[winnerIdx])
		}

		hostResults := make([]SignedResponse, burst)
		hostAmounts := make([]string, burst)
		for i := 0; i < burst; i++ {
			hostAmounts[i] = fmt.Sprintf("2.%02d", 10+i)
		}
		var hReady, hDone sync.WaitGroup
		hStart := make(chan struct{})
		hReady.Add(burst)
		hDone.Add(burst)
		for i := 0; i < burst; i++ {
			raw := buildSignedGatewayBody(t, app, map[string]any{
				"req_seq_id": hostSeq, "req_date": d1, "huifu_id": huifu1,
				"pre_order_type": "3", "split_pay_flag": "Y",
				"trans_amt": hostAmounts[i], "goods_desc": "hconflict-" + hostAmounts[i],
				"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
			})
			go func(idx int, body []byte) {
				defer hDone.Done()
				hReady.Done()
				<-hStart
				hostResults[idx] = postLoopbackSigned(t, clients[idx], app, srv.URL+"/v2/trade/hosting/payment/preorder", huifu1, body)
			}(i, raw)
		}
		hReady.Wait()
		close(hStart)
		hDone.Wait()

		hWinner := -1
		hConflicts := 0
		for i, res := range hostResults {
			code := stringValue(res.Data["resp_code"])
			if code == "00000000" {
				if hWinner != -1 {
					t.Fatalf("hosting conflict round=%d had multiple winners: %d and %d", round, hWinner, i)
				}
				hWinner = i
			} else if code == "LS000006" {
				hConflicts++
			} else {
				t.Fatalf("hosting conflict round=%d worker=%d unexpected code %s", round, i, code)
			}
		}
		if hWinner == -1 || hConflicts != burst-1 {
			t.Fatalf("hosting conflict round=%d winner=%d conflicts=%d", round, hWinner, hConflicts)
		}
		hQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": d1, "req_seq_id": "V5-HQ-C-" + hostSeq, "huifu_id": huifu1, "org_req_date": d1, "org_req_seq_id": hostSeq,
		})
		assertDataCode(t, app, hQ, "00000000")
		if stringValue(hQ.Data["pre_order_id"]) != stringValue(hostResults[hWinner].Data["pre_order_id"]) ||
			stringValue(hQ.Data["trans_amt"]) != hostAmounts[hWinner] ||
			stringValue(hQ.Data["goods_desc"]) != "hconflict-"+hostAmounts[hWinner] {
			t.Fatalf("hosting conflict round=%d stored state polluted: %+v vs winner %s", round, hQ.Data, hostAmounts[hWinner])
		}
	}

	// 4. Independent orders sharing req_seq_id across product, merchant, and date all succeed independently
	sharedSeq := "V5-SHARED-SEQ"
	for _, tc := range []struct {
		path string
		data map[string]any
		want string
	}{
		{"/v4/trade/payment/create", map[string]any{"req_seq_id": sharedSeq, "req_date": d1, "huifu_id": huifu1, "trade_type": "A_NATIVE", "trans_amt": "1.01", "goods_desc": "a1"}, "00000100"},
		{"/v4/trade/payment/create", map[string]any{"req_seq_id": sharedSeq, "req_date": d2, "huifu_id": huifu1, "trade_type": "A_NATIVE", "trans_amt": "1.02", "goods_desc": "a2"}, "00000100"},
		{"/v4/trade/payment/create", map[string]any{"req_seq_id": sharedSeq, "req_date": d1, "huifu_id": huifu2, "trade_type": "A_NATIVE", "trans_amt": "1.03", "goods_desc": "a3"}, "00000100"},
		{"/v2/trade/hosting/payment/preorder", map[string]any{"req_seq_id": sharedSeq, "req_date": d1, "huifu_id": huifu1, "pre_order_type": "1", "hosting_data": `{"project_id":"P","project_title":"T"}`, "trans_amt": "2.01", "goods_desc": "h1"}, "00000000"},
		{"/v2/trade/hosting/payment/preorder", map[string]any{"req_seq_id": sharedSeq, "req_date": d2, "huifu_id": huifu1, "pre_order_type": "1", "hosting_data": `{"project_id":"P","project_title":"T"}`, "trans_amt": "2.02", "goods_desc": "h2"}, "00000000"},
		{"/v2/trade/hosting/payment/preorder", map[string]any{"req_seq_id": sharedSeq, "req_date": d1, "huifu_id": huifu2, "pre_order_type": "1", "hosting_data": `{"project_id":"P","project_title":"T"}`, "trans_amt": "2.03", "goods_desc": "h3"}, "00000000"},
	} {
		assertDataCode(t, app, postGateway(t, app, gw, tc.path, tc.data), tc.want)
	}
}

func TestV5HostingSplitpayChildRefundAndBudget(t *testing.T) {
	app := newTestAppWithOptions(t, AppOptions{Ephemeral: true, ReportDir: t.TempDir()})
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var mu sync.Mutex
	var notifyPayloads []map[string]any
	var webhookPayloads []map[string]any
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/notify":
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse notify: %v", err)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(r.Form.Get("resp_data")), &payload); err != nil {
				t.Errorf("decode notify: %v", err)
			}
			mu.Lock()
			notifyPayloads = append(notifyPayloads, payload)
			mu.Unlock()
			_, _ = w.Write([]byte(expectedNotifyACK(stringValue(payload["req_seq_id"]))))
		case "/webhook":
			raw, _ := io.ReadAll(r.Body)
			var payload map[string]any
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Errorf("decode webhook: %v", err)
			}
			mu.Lock()
			webhookPayloads = append(webhookPayloads, payload)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer receiver.Close()
	if err := app.addWebhookTarget(receiver.URL + "/webhook"); err != nil {
		t.Fatal(err)
	}

	const (
		h1 = "6666000100000001"
		h2 = "6666000100000002"
		d1 = "20261118"
		d2 = "20261117"
	)

	// 1. Create splitpay order (pre_order_type=3, split_pay_flag=Y) -> unpaid P rejects child refund
	spCreate := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "SP-UNPAID-1", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "splitpay order", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`, "notify_url": receiver.URL + "/notify",
	})
	assertDataCode(t, app, spCreate, "00000000")
	spUnpaidQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-Q-UNPAID", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-UNPAID-1",
	})
	assertDataCode(t, app, spUnpaidQ, "00000000")
	if stringValue(spUnpaidQ.Data["order_stat"]) != "2" {
		t.Fatalf("unpaid splitpay order_stat = %s, want 2", spUnpaidQ.Data["order_stat"])
	}
	var unpaidChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spUnpaidQ.Data["trans_list"])), &unpaidChildren); err != nil {
		t.Fatal(err)
	}
	if len(unpaidChildren) != 2 || stringValue(unpaidChildren[0]["trans_stat"]) != "P" || stringValue(unpaidChildren[0]["ref_amt"]) != "0.00" {
		t.Fatalf("unpaid splitpay children mismatch: %+v", unpaidChildren)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-SP-UNPAID", "huifu_id": h1, "ord_amt": "0.01",
		"org_req_date": d1, "org_hf_seq_id": stringValue(unpaidChildren[0]["org_hf_seq_id"]),
	}), "LS200002")

	// Confirm payment to S -> verify splitpay child amounts sum to parent 0.15 (0.10 + 0.05)
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(spCreate.Data["pre_order_id"])})
	parentQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "SP-PARENT-Q", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-UNPAID-1",
	})
	assertDataCode(t, app, parentQ, "00000000")
	spPaidQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-Q-PAID", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-UNPAID-1",
	})
	assertDataCode(t, app, spPaidQ, "00000000")
	var children []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spPaidQ.Data["trans_list"])), &children); err != nil {
		t.Fatal(err)
	}
	if stringValue(children[0]["trans_amt"]) != "0.10" || stringValue(children[1]["trans_amt"]) != "0.05" {
		t.Fatalf("splitpay child amounts = (%s, %s), want (0.10, 0.05)", children[0]["trans_amt"], children[1]["trans_amt"])
	}
	if stringValue(children[0]["ref_amt"]) != "0.10" || stringValue(children[1]["ref_amt"]) != "0.05" {
		t.Fatalf("splitpay child ref_amt = (%s, %s), want (0.10, 0.05)", children[0]["ref_amt"], children[1]["ref_amt"])
	}
	c0HF, c0Party := stringValue(children[0]["org_hf_seq_id"]), stringValue(children[0]["party_order_id"])
	c1HF, c1Party := stringValue(children[1]["org_hf_seq_id"]), stringValue(children[1]["party_order_id"])

	// 2. Negative checks (cross-merchant, wrong date, cross-product, conflicting locators, mixing child+parent) -> zero side effects
	for _, neg := range []struct {
		path string
		data map[string]any
	}{
		{"/v2/trade/hosting/payment/htRefund", map[string]any{"req_date": d1, "req_seq_id": "NEG-MER", "huifu_id": h2, "ord_amt": "0.01", "org_req_date": d1, "org_hf_seq_id": c0HF}},
		{"/v2/trade/hosting/payment/htRefund", map[string]any{"req_date": d1, "req_seq_id": "NEG-DATE", "huifu_id": h1, "ord_amt": "0.01", "org_req_date": d2, "org_party_order_id": c0Party}},
		{"/v4/trade/payment/scanpay/refund", map[string]any{"req_date": d1, "req_seq_id": "NEG-XPROD-HF", "huifu_id": h1, "ord_amt": "0.01", "org_req_date": d1, "org_hf_seq_id": c0HF}},
		{"/v4/trade/payment/scanpay/refund", map[string]any{"req_date": d1, "req_seq_id": "NEG-XPROD-PTY", "huifu_id": h1, "ord_amt": "0.01", "org_req_date": d1, "org_party_order_id": c1Party}},
		{"/v2/trade/hosting/payment/htRefund", map[string]any{"req_date": d1, "req_seq_id": "NEG-MIX-CHILD", "huifu_id": h1, "ord_amt": "0.01", "org_req_date": d1, "org_hf_seq_id": c0HF, "org_party_order_id": c1Party}},
		{"/v2/trade/hosting/payment/htRefund", map[string]any{"req_date": d1, "req_seq_id": "NEG-MIX-CP", "huifu_id": h1, "ord_amt": "0.01", "org_req_date": d1, "org_hf_seq_id": c0HF, "org_party_order_id": stringValue(parentQ.Data["party_order_id"])}},
		{"/v2/trade/hosting/payment/htRefund", map[string]any{"req_date": d1, "req_seq_id": "NEG-MIX-PC", "huifu_id": h1, "ord_amt": "0.01", "org_req_date": d1, "org_hf_seq_id": stringValue(parentQ.Data["org_hf_seq_id"]), "org_party_order_id": c0Party}},
	} {
		assertDataCode(t, app, postGateway(t, app, gw, neg.path, neg.data), "LS000004")
	}
	// Over-refund on child 0 (> 0.10) rejected with LS200003 and leaves zero reservation; retry same req_seq_id with valid 0.04 succeeds
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-C0-RETRY", "huifu_id": h1, "ord_amt": "0.11",
		"org_req_date": d1, "org_hf_seq_id": c0HF,
	}), "LS200003")

	// 3. Partial refund on child 0 via org_hf_seq_id (0.04), idempotent replay, conflict LS000006, settle -> queryRefundInfo & notify/webhook
	rfC0A := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-C0-RETRY", "huifu_id": h1, "ord_amt": "0.04",
		"org_req_date": d1, "org_hf_seq_id": c0HF,
	})
	assertDataCode(t, app, rfC0A, "00000000")
	if stringValue(rfC0A.Data["org_hf_seq_id"]) != c0HF || stringValue(rfC0A.Data["pay_channel"]) != "A" {
		t.Fatalf("child 0 htRefund mismatch: %+v", rfC0A.Data)
	}
	rfC0Replay := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-C0-RETRY", "huifu_id": h1, "ord_amt": "0.04",
		"org_req_date": d1, "org_hf_seq_id": c0HF,
	})
	if stringValue(rfC0Replay.Data["hf_seq_id"]) != stringValue(rfC0A.Data["hf_seq_id"]) {
		t.Fatalf("child 0 refund replay changed hf_seq_id: %+v vs %+v", rfC0Replay.Data, rfC0A.Data)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-C0-RETRY", "huifu_id": h1, "ord_amt": "0.05",
		"org_req_date": d1, "org_hf_seq_id": c0HF,
	}), "LS000006")

	// While 0.04 is pending on child 0, 0.07 on child 0 exceeds child 0 remaining 0.06 -> LS200003
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-C0-OVER-PEND", "huifu_id": h1, "ord_amt": "0.07",
		"org_req_date": d1, "org_party_order_id": c0Party,
	}), "LS200003")
	spPend4 := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-Q-PEND4", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-UNPAID-1",
	})
	var pend4Children []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spPend4.Data["trans_list"])), &pend4Children); err != nil {
		t.Fatal(err)
	}
	if stringValue(spPend4.Data["order_stat"]) != "1" || stringValue(pend4Children[0]["ref_amt"]) != "0.06" || stringValue(pend4Children[1]["ref_amt"]) != "0.05" {
		t.Fatalf("pending 0.04 splitpay state mismatch: order_stat=%s children=%+v", spPend4.Data["order_stat"], pend4Children)
	}

	// Refund remaining 0.06 on child 0 via org_party_order_id, and 0.05 on child 1 via org_party_order_id (and test org_hf_seq_id on a second order)
	rfC0B := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-C0-PART2", "huifu_id": h1, "ord_amt": "0.06",
		"org_req_date": d1, "org_party_order_id": c0Party,
	})
	assertDataCode(t, app, rfC0B, "00000000")
	if stringValue(rfC0B.Data["org_hf_seq_id"]) != c0HF {
		t.Fatalf("child 0 party_order_id refund org_hf_seq_id = %s, want %s", rfC0B.Data["org_hf_seq_id"], c0HF)
	}

	// Settle child 0 first partial refund while 0.06 remains in-flight -> splitpay/query shows order_stat=6, child0 ref_amt=0.00
	for _, rqSeq := range []string{"Q-C0A-1", "Q-C0A-2"} {
		postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": d1, "req_seq_id": rqSeq, "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-C0-RETRY",
		})
	}
	qC0A := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": d1, "req_seq_id": "Q-C0A-3", "huifu_id": h1, "org_req_date": d1, "org_hf_seq_id": stringValue(rfC0A.Data["hf_seq_id"]),
	})
	if stringValue(qC0A.Data["trans_stat"]) != "S" || stringValue(qC0A.Data["org_party_order_id"]) != c0Party || stringValue(qC0A.Data["pay_channel"]) != "A" {
		t.Fatalf("queryRefundInfo child 0 mismatch: %+v", qC0A.Data)
	}
	spPartial := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-Q-PART", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-UNPAID-1",
	})
	var partChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spPartial.Data["trans_list"])), &partChildren); err != nil {
		t.Fatal(err)
	}
	if stringValue(spPartial.Data["order_stat"]) != "6" || stringValue(partChildren[0]["ref_amt"]) != "0.00" || stringValue(partChildren[1]["ref_amt"]) != "0.05" {
		t.Fatalf("partial splitpay state mismatch: order_stat=%s children=%+v", spPartial.Data["order_stat"], partChildren)
	}

	// Settle child 0 part 2 and refund child 1 via org_hf_seq_id & settle
	for _, rqSeq := range []string{"Q-C0B-1", "Q-C0B-2"} {
		postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": d1, "req_seq_id": rqSeq, "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-C0-PART2",
		})
	}
	rfC1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-C1-FULL", "huifu_id": h1, "ord_amt": "0.05",
		"org_req_date": d1, "org_hf_seq_id": c1HF,
	})
	assertDataCode(t, app, rfC1, "00000000")
	if stringValue(rfC1.Data["org_hf_seq_id"]) != c1HF || stringValue(rfC1.Data["pay_channel"]) != "T" {
		t.Fatalf("child 1 htRefund mismatch: %+v", rfC1.Data)
	}
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": d1, "req_seq_id": "Q-C1-1", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-C1-FULL",
	})
	qC1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": d1, "req_seq_id": "Q-C1-2", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "RF-C1-FULL",
	})
	if stringValue(qC1.Data["trans_stat"]) != "S" || stringValue(qC1.Data["org_party_order_id"]) != c1Party || stringValue(qC1.Data["pay_channel"]) != "T" {
		t.Fatalf("queryRefundInfo child 1 mismatch: %+v", qC1.Data)
	}
	spFull := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-Q-FULL", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-UNPAID-1",
	})
	var fullChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spFull.Data["trans_list"])), &fullChildren); err != nil {
		t.Fatal(err)
	}
	if stringValue(spFull.Data["order_stat"]) != "3" || stringValue(fullChildren[0]["ref_amt"]) != "0.00" || stringValue(fullChildren[1]["ref_amt"]) != "0.00" {
		t.Fatalf("full refund splitpay state mismatch: order_stat=%s children=%+v", spFull.Data["order_stat"], fullChildren)
	}

	// Verify notify & webhook carried exact child org_hf_seq_id & party_order_id & org_ord_amt
	mu.Lock()
	var gotNotifyC0, gotNotifyC1 map[string]any
	for _, n := range notifyPayloads {
		switch stringValue(n["req_seq_id"]) {
		case "RF-C0-RETRY":
			gotNotifyC0 = n
		case "RF-C1-FULL":
			gotNotifyC1 = n
		}
	}
	var gotWHC1 map[string]any
	for _, wh := range webhookPayloads {
		if stringValue(wh["event_type"]) == webhookEventRefund && stringValue(wh["req_seq_id"]) == "RF-C1-FULL" {
			gotWHC1 = wh
		}
	}
	mu.Unlock()
	if stringValue(gotNotifyC0["org_hf_seq_id"]) != c0HF || stringValue(gotNotifyC0["party_order_id"]) != c0Party || stringValue(gotNotifyC0["org_ord_amt"]) != "0.10" {
		t.Fatalf("child 0 refund notify mismatch: %+v", gotNotifyC0)
	}
	if stringValue(gotNotifyC1["org_hf_seq_id"]) != c1HF || stringValue(gotNotifyC1["party_order_id"]) != c1Party || stringValue(gotNotifyC1["org_ord_amt"]) != "0.05" {
		t.Fatalf("child 1 refund notify mismatch: %+v", gotNotifyC1)
	}
	if stringValue(gotWHC1["org_hf_seq_id"]) != c1HF || stringValue(gotWHC1["party_order_id"]) != c1Party {
		t.Fatalf("child 1 refund webhook mismatch: %+v", gotWHC1)
	}

	// 4. Default 1.6.0 splitpay rejects parent locators (zero side effects), accepts retry on child,
	// enforces shared parent+child budget & dual-child concurrency, and exposes exact balances on control plane.
	spConc := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "SP-CONC-1", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "splitpay concurrent", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(spConc.Data["pre_order_id"])})
	spConcParentQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "SP-CONC-PQ", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-CONC-1",
	})
	assertDataCode(t, app, spConcParentQ, "00000000")
	spConcQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-CONC-Q", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-CONC-1",
	})
	var concChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spConcQ.Data["trans_list"])), &concChildren); err != nil {
		t.Fatal(err)
	}
	// Default 1.6.0 rejects parent org_req_seq_id, parent org_hf_seq_id, and parent org_party_order_id with LS200009
	for _, parentLoc := range []map[string]any{
		{"org_req_seq_id": "SP-CONC-1"},
		{"org_hf_seq_id": stringValue(spConcParentQ.Data["org_hf_seq_id"])},
		{"org_party_order_id": stringValue(spConcParentQ.Data["party_order_id"])},
	} {
		req := map[string]any{
			"req_date": d1, "req_seq_id": "RF-SP-PARENT-PART", "huifu_id": h1, "ord_amt": "0.06", "org_req_date": d1,
		}
		for k, v := range parentLoc {
			req[k] = v
		}
		assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", req), "LS200009")
	}
	// Same req_seq_id succeeds once retried with child 0 org_party_order_id (0.06 of 0.10 -> remaining 0.04 on child 0, 0.09 shared)
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-SP-PARENT-PART", "huifu_id": h1, "ord_amt": "0.06",
		"org_req_date": d1, "org_party_order_id": stringValue(concChildren[0]["party_order_id"]),
	}), "00000000")
	// Control plane (/ __ui/state and /__admin/state) reflects 0.06 pending / 0.09 refundable positively
	for _, cpPath := range []string{"/__ui/state", "/__admin/state"} {
		var cp map[string]any
		if cpPath == "/__ui/state" {
			cp = getControlJSON(t, ctrl, cpPath)
		} else {
			cp = getAdminJSON(t, app, ctrl, cpPath)
		}
		paymentsList, _ := cp["payments"].([]any)
		foundCP := false
		for _, item := range paymentsList {
			row, _ := item.(map[string]any)
			if stringValue(row["req_seq_id"]) == "SP-CONC-1" {
				foundCP = true
				if int64(row["pending_refund_amount_fen"].(float64)) != 6 || int64(row["refundable_amount_fen"].(float64)) != 9 {
					t.Fatalf("%s SP-CONC-1 budget mismatch: %+v", cpPath, row)
				}
			}
		}
		if !foundCP {
			t.Fatalf("%s missing SP-CONC-1 payment row", cpPath)
		}
	}
	// Trying to refund 0.05 on child 0 fails because child 0 remaining is 0.04
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-SP-CHILD0-CAP", "huifu_id": h1, "ord_amt": "0.05",
		"org_req_date": d1, "org_party_order_id": stringValue(concChildren[0]["party_order_id"]),
	}), "LS200003")

	// Launch 10 concurrent 0.04 refunds on child 1 (max 0.05): exactly 1 can succeed!
	concSrv := httptest.NewServer(gw)
	defer concSrv.Close()
	const rfWorkers = 10
	rfRes := make([]SignedResponse, rfWorkers)
	var rReady, rDone sync.WaitGroup
	rStart := make(chan struct{})
	rReady.Add(rfWorkers)
	rDone.Add(rfWorkers)
	for i := 0; i < rfWorkers; i++ {
		c := &http.Client{Timeout: 10 * time.Second}
		raw := buildSignedGatewayBody(t, app, map[string]any{
			"req_date": d1, "req_seq_id": fmt.Sprintf("RF-C1-CONC-%d", i), "huifu_id": h1, "ord_amt": "0.04",
			"org_req_date": d1, "org_party_order_id": stringValue(concChildren[1]["party_order_id"]),
		})
		go func(idx int, cl *http.Client, body []byte) {
			defer rDone.Done()
			rReady.Done()
			<-rStart
			rfRes[idx] = postLoopbackSigned(t, cl, app, concSrv.URL+"/v2/trade/hosting/payment/htRefund", h1, body)
		}(i, c, raw)
	}
	rReady.Wait()
	close(rStart)
	rDone.Wait()
	okCount, overCount := 0, 0
	for _, r := range rfRes {
		switch stringValue(r.Data["resp_code"]) {
		case "00000000":
			okCount++
		case "LS200003":
			overCount++
		default:
			t.Fatalf("unexpected concurrent splitpay refund code: %+v", r.Data)
		}
	}
	if okCount != 1 || overCount != rfWorkers-1 {
		t.Fatalf("concurrent child refunds ok=%d over=%d, want 1 and %d", okCount, overCount, rfWorkers-1)
	}

	// Dual-child concurrent reservation + shared budget: 6 workers on child0 (0.04 each, cap 0.10 -> 2 win)
	// and 6 workers on child1 (0.04 each, cap 0.05 -> 1 win) simultaneously -> total reserved 0.12, parent ref_amt 0.03
	spDual := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "SP-DUAL-CONC", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "splitpay dual child concurrent", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(spDual.Data["pre_order_id"])})
	spDualQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-DUAL-Q", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-DUAL-CONC",
	})
	var dualChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spDualQ.Data["trans_list"])), &dualChildren); err != nil {
		t.Fatal(err)
	}
	const dualPerChild = 6
	dualRes := make([]SignedResponse, dualPerChild*2)
	var dReady, dDone sync.WaitGroup
	dStart := make(chan struct{})
	dReady.Add(dualPerChild * 2)
	dDone.Add(dualPerChild * 2)
	for i := 0; i < dualPerChild; i++ {
		c0Client := &http.Client{Timeout: 10 * time.Second}
		c0Body := buildSignedGatewayBody(t, app, map[string]any{
			"req_date": d1, "req_seq_id": fmt.Sprintf("RF-DUAL-C0-%d", i), "huifu_id": h1, "ord_amt": "0.04",
			"org_req_date": d1, "org_hf_seq_id": stringValue(dualChildren[0]["org_hf_seq_id"]),
		})
		go func(idx int, cl *http.Client, body []byte) {
			defer dDone.Done()
			dReady.Done()
			<-dStart
			dualRes[idx] = postLoopbackSigned(t, cl, app, concSrv.URL+"/v2/trade/hosting/payment/htRefund", h1, body)
		}(i, c0Client, c0Body)

		c1Client := &http.Client{Timeout: 10 * time.Second}
		c1Body := buildSignedGatewayBody(t, app, map[string]any{
			"req_date": d1, "req_seq_id": fmt.Sprintf("RF-DUAL-C1-%d", i), "huifu_id": h1, "ord_amt": "0.04",
			"org_req_date": d1, "org_party_order_id": stringValue(dualChildren[1]["party_order_id"]),
		})
		go func(idx int, cl *http.Client, body []byte) {
			defer dDone.Done()
			dReady.Done()
			<-dStart
			dualRes[idx] = postLoopbackSigned(t, cl, app, concSrv.URL+"/v2/trade/hosting/payment/htRefund", h1, body)
		}(dualPerChild+i, c1Client, c1Body)
	}
	dReady.Wait()
	close(dStart)
	dDone.Wait()
	c0OK, c1OK := 0, 0
	for i, r := range dualRes {
		code := stringValue(r.Data["resp_code"])
		if code == "00000000" {
			if i < dualPerChild {
				c0OK++
			} else {
				c1OK++
			}
		} else if code != "LS200003" {
			t.Fatalf("dual concurrent worker %d unexpected code: %+v", i, r.Data)
		}
	}
	if c0OK != 2 || c1OK != 1 {
		t.Fatalf("dual concurrent wins c0=%d c1=%d, want 2 and 1", c0OK, c1OK)
	}
	spDualAfter := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-DUAL-Q-AFTER", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-DUAL-CONC",
	})
	var dualAfterChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spDualAfter.Data["trans_list"])), &dualAfterChildren); err != nil {
		t.Fatal(err)
	}
	if stringValue(dualAfterChildren[0]["ref_amt"]) != "0.02" || stringValue(dualAfterChildren[1]["ref_amt"]) != "0.01" {
		t.Fatalf("dual concurrent remaining ref_amt mismatch: %+v", dualAfterChildren)
	}

	// 4b. Retain legacy parent-level shared-budget simulation under explicit --legacy-r4-compat
	legacyApp := newTestAppWithOptions(t, AppOptions{Ephemeral: true, ReportDir: t.TempDir(), LegacyR4Compat: true})
	legacyGW := legacyApp.gatewayHandler()
	legacyCtrl := legacyApp.controlHandler()
	spLegacy := postGateway(t, legacyApp, legacyGW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "SP-CONC-LEGACY", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "splitpay legacy parent budget", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	postAdminJSON(t, legacyApp, legacyCtrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(spLegacy.Data["pre_order_id"])})
	spLegacyQ := postGateway(t, legacyApp, legacyGW, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-CONC-LEG-Q", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-CONC-LEGACY",
	})
	var legacyChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spLegacyQ.Data["trans_list"])), &legacyChildren); err != nil {
		t.Fatal(err)
	}
	assertDataCode(t, legacyApp, postGateway(t, legacyApp, legacyGW, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-SP-LEG-PARENT", "huifu_id": h1, "ord_amt": "0.08",
		"org_req_date": d1, "org_req_seq_id": "SP-CONC-LEGACY",
	}), "00000000")
	assertDataCode(t, legacyApp, postGateway(t, legacyApp, legacyGW, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-SP-LEG-CAP", "huifu_id": h1, "ord_amt": "0.08",
		"org_req_date": d1, "org_party_order_id": stringValue(legacyChildren[0]["party_order_id"]),
	}), "LS200003")

	// 5. Minimum 0.01 splitpay order has 1 child totaling 0.01; closed splitpay order rejects child refund
	spMin := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "SP-MIN-1", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.01", "goods_desc": "min split", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(spMin.Data["pre_order_id"])})
	spMinQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": d1, "req_seq_id": "SP-MIN-Q", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "SP-MIN-1",
	})
	var minChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spMinQ.Data["trans_list"])), &minChildren); err != nil {
		t.Fatal(err)
	}
	if len(minChildren) != 1 || stringValue(minChildren[0]["trans_amt"]) != "0.01" {
		t.Fatalf("0.01 splitpay children = %+v, want 1 child with 0.01", minChildren)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-MIN-CHILD", "huifu_id": h1, "ord_amt": "0.01",
		"org_req_date": d1, "org_party_order_id": stringValue(minChildren[0]["party_order_id"]),
	}), "00000000")

	// 6. Report output expresses child & parent original transaction identifiers cleanly
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	finalRaw, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(finalRaw), `"split_child_hf_seq_id": "`+c0HF+`"`) || !strings.Contains(string(finalRaw), `"split_child_party_order_id": "`+c1Party+`"`) {
		t.Fatalf("final-state.json missing split child original transaction markers")
	}
}

func TestV6HostingRefAmtAvailabilityAndPendingReservation(t *testing.T) {
	app := newTestAppWithOptions(t, AppOptions{Ephemeral: true, ReportDir: t.TempDir()})
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	const (
		h1 = "6666000100000001"
		d1 = "20261118"
	)

	queryParent := func(qSeq, orgSeq, partyID string) (string, string) {
		body := map[string]any{"req_date": d1, "req_seq_id": qSeq, "huifu_id": h1}
		if partyID != "" {
			body["party_order_id"] = partyID
		} else {
			body["org_req_date"] = d1
			body["org_req_seq_id"] = orgSeq
		}
		res := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", body)
		assertDataCode(t, app, res, "00000000")
		return stringValue(res.Data["order_stat"]), stringValue(res.Data["ref_amt"])
	}

	querySplit := func(qSeq, orgSeq string) (string, []map[string]any) {
		res := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
			"req_date": d1, "req_seq_id": qSeq, "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": orgSeq,
		})
		assertDataCode(t, app, res, "00000000")
		var items []map[string]any
		if err := json.Unmarshal([]byte(stringValue(res.Data["trans_list"])), &items); err != nil {
			t.Fatal(err)
		}
		return stringValue(res.Data["order_stat"]), items
	}

	settleRefund := func(rfSeq string) {
		for i := 1; i <= 2; i++ {
			q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
				"req_date": d1, "req_seq_id": fmt.Sprintf("Q-%s-%d", rfSeq, i), "huifu_id": h1,
				"org_req_date": d1, "org_req_seq_id": rfSeq,
			})
			assertDataCode(t, app, q, "00000000")
		}
	}

	// 1. Splitpay 0.15 (0.10 + 0.05): child0 0.04 pending, idempotent replay, rejected requests, settle P->S
	sp1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "V6-SP-1", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "v6 split 1", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	assertDataCode(t, app, sp1, "00000000")
	// Unpaid P -> 0.00 on both queryorderinfo & splitpay/query
	if st, ra := queryParent("Q-V6-UNPAID-P", "V6-SP-1", ""); st != "2" || ra != "0.00" {
		t.Fatalf("unpaid queryorderinfo = (%s, %s), want (2, 0.00)", st, ra)
	}
	if st, items := querySplit("Q-V6-UNPAID-SP", "V6-SP-1"); st != "2" || stringValue(items[0]["ref_amt"]) != "0.00" || stringValue(items[1]["ref_amt"]) != "0.00" {
		t.Fatalf("unpaid splitpay = (%s, %+v), want (2, 0.00/0.00)", st, items)
	}

	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(sp1.Data["pre_order_id"])})
	qPaid1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": d1, "req_seq_id": "Q-V6-PAID-1", "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": "V6-SP-1",
	})
	assertDataCode(t, app, qPaid1, "00000000")
	party1 := stringValue(qPaid1.Data["party_order_id"])
	if stringValue(qPaid1.Data["order_stat"]) != "1" || stringValue(qPaid1.Data["ref_amt"]) != "0.15" {
		t.Fatalf("paid queryorderinfo = (%s, %s), want (1, 0.15)", qPaid1.Data["order_stat"], qPaid1.Data["ref_amt"])
	}
	if st, ra := queryParent("Q-V6-PAID-1-PTY", "", party1); st != "1" || ra != "0.15" {
		t.Fatalf("paid queryorderinfo by party_order_id = (%s, %s), want (1, 0.15)", st, ra)
	}
	stInit, itemsInit := querySplit("Q-V6-SP-INIT", "V6-SP-1")
	if stInit != "1" || stringValue(itemsInit[0]["ref_amt"]) != "0.10" || stringValue(itemsInit[1]["ref_amt"]) != "0.05" {
		t.Fatalf("initial splitpay = (%s, %+v), want (1, 0.10/0.05)", stInit, itemsInit)
	}

	// Child 0 reserves 0.04 -> parent=0.11, children=0.06/0.05, order_stat stays 1
	rfC0Req := map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-C0-04", "huifu_id": h1, "ord_amt": "0.04",
		"org_req_date": d1, "org_hf_seq_id": stringValue(itemsInit[0]["org_hf_seq_id"]),
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfC0Req), "00000000")
	// Same idempotent replay & rejected requests must keep parent=0.11, children=0.06/0.05
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfC0Req), "00000000")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-C0-04", "huifu_id": h1, "ord_amt": "0.05",
		"org_req_date": d1, "org_hf_seq_id": stringValue(itemsInit[0]["org_hf_seq_id"]),
	}), "LS000006")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-C0-REJECT", "huifu_id": h1, "ord_amt": "0.07",
		"org_req_date": d1, "org_party_order_id": stringValue(itemsInit[0]["party_order_id"]),
	}), "LS200003")

	for _, pty := range []string{"", party1} {
		if st, ra := queryParent("Q-V6-PEND-04-"+pty, "V6-SP-1", pty); st != "1" || ra != "0.11" {
			t.Fatalf("pending 0.04 parent query(%q) = (%s, %s), want (1, 0.11)", pty, st, ra)
		}
	}
	if st, items := querySplit("Q-V6-SP-PEND04", "V6-SP-1"); st != "1" || stringValue(items[0]["ref_amt"]) != "0.06" || stringValue(items[1]["ref_amt"]) != "0.05" {
		t.Fatalf("pending 0.04 splitpay = (%s, %+v), want (1, 0.06/0.05)", st, items)
	}

	// Settle 0.04 P->S -> no double deduction; order_stat transitions 1 -> 6
	settleRefund("RF-V6-C0-04")
	if st, ra := queryParent("Q-V6-SETTLED-04", "V6-SP-1", ""); st != "6" || ra != "0.11" {
		t.Fatalf("settled 0.04 parent query = (%s, %s), want (6, 0.11)", st, ra)
	}
	if st, items := querySplit("Q-V6-SP-SET04", "V6-SP-1"); st != "6" || stringValue(items[0]["ref_amt"]) != "0.06" || stringValue(items[1]["ref_amt"]) != "0.05" {
		t.Fatalf("settled 0.04 splitpay = (%s, %+v), want (6, 0.06/0.05)", st, items)
	}

	// 2. Default 1.6.0 rejects parent locator on splitpay order with zero ref_amt mutation,
	// while dual-child reservations (0.07 on child0 + 0.05 on child1 -> remaining 0.03 on child0) zero all cleanly.
	sp2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "V6-SP-2", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "v6 split 2", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	assertDataCode(t, app, sp2, "00000000")
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(sp2.Data["pre_order_id"])})
	_, items2 := querySplit("Q-V6-SP2-INIT", "V6-SP-2")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-P2-12", "huifu_id": h1, "ord_amt": "0.12",
		"org_req_date": d1, "org_req_seq_id": "V6-SP-2",
	}), "LS200009")
	if st, ra := queryParent("Q-V6-P2-UNTOUCHED", "V6-SP-2", ""); st != "1" || ra != "0.15" {
		t.Fatalf("rejected parent locator mutated ref_amt = (%s, %s), want (1, 0.15)", st, ra)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-P2-12", "huifu_id": h1, "ord_amt": "0.07",
		"org_req_date": d1, "org_hf_seq_id": stringValue(items2[0]["org_hf_seq_id"]),
	}), "00000000")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-P2-C1-05", "huifu_id": h1, "ord_amt": "0.05",
		"org_req_date": d1, "org_party_order_id": stringValue(items2[1]["party_order_id"]),
	}), "00000000")
	if st, ra := queryParent("Q-V6-P2-12", "V6-SP-2", ""); st != "1" || ra != "0.03" {
		t.Fatalf("dual-child 0.12 reserved query = (%s, %s), want (1, 0.03)", st, ra)
	}
	if st, items := querySplit("Q-V6-SP2-12", "V6-SP-2"); st != "1" || stringValue(items[0]["ref_amt"]) != "0.03" || stringValue(items[1]["ref_amt"]) != "0.00" {
		t.Fatalf("dual-child 0.12 reserved splitpay = (%s, %+v), want (1, 0.03/0.00)", st, items)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-P2-C0-OVER", "huifu_id": h1, "ord_amt": "0.04",
		"org_req_date": d1, "org_hf_seq_id": stringValue(items2[0]["org_hf_seq_id"]),
	}), "LS200003")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-P2-C0-03", "huifu_id": h1, "ord_amt": "0.03",
		"org_req_date": d1, "org_hf_seq_id": stringValue(items2[0]["org_hf_seq_id"]),
	}), "00000000")
	if st, ra := queryParent("Q-V6-P2-ZERO", "V6-SP-2", ""); st != "1" || ra != "0.00" {
		t.Fatalf("exhausted pending parent = (%s, %s), want (1, 0.00)", st, ra)
	}
	if st, items := querySplit("Q-V6-SP2-ZERO", "V6-SP-2"); st != "1" || stringValue(items[0]["ref_amt"]) != "0.00" || stringValue(items[1]["ref_amt"]) != "0.00" {
		t.Fatalf("exhausted pending splitpay = (%s, %+v), want (1, 0.00/0.00)", st, items)
	}
	for idx, loc := range []map[string]any{
		{"org_hf_seq_id": stringValue(items2[0]["org_hf_seq_id"])},
		{"org_party_order_id": stringValue(items2[1]["party_order_id"])},
	} {
		req := map[string]any{"req_date": d1, "req_seq_id": fmt.Sprintf("RF-V6-P2-CENT-%d", idx), "huifu_id": h1, "ord_amt": "0.01", "org_req_date": d1}
		for k, v := range loc {
			req[k] = v
		}
		assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", req), "LS200003")
	}
	settleRefund("RF-V6-P2-12")
	settleRefund("RF-V6-P2-C1-05")
	settleRefund("RF-V6-P2-C0-03")
	if st, ra := queryParent("Q-V6-P2-DONE", "V6-SP-2", ""); st != "3" || ra != "0.00" {
		t.Fatalf("settled full parent = (%s, %s), want (3, 0.00)", st, ra)
	}
	if st, items := querySplit("Q-V6-SP2-DONE", "V6-SP-2"); st != "3" || stringValue(items[0]["ref_amt"]) != "0.00" || stringValue(items[1]["ref_amt"]) != "0.00" {
		t.Fatalf("settled full splitpay = (%s, %+v), want (3, 0.00/0.00)", st, items)
	}

	// 3. Full reservation via both children (0.10 + 0.05) -> 0.00, 0.01 rejected LS200003, settle -> order_stat=3
	{
		seq := "V6-FULL-children-full"
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_seq_id": seq, "req_date": d1, "huifu_id": h1,
			"trans_amt": "0.15", "goods_desc": seq, "pre_order_type": "3", "split_pay_flag": "Y",
			"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
		})
		assertDataCode(t, app, pre, "00000000")
		postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(pre.Data["pre_order_id"])})
		_, children := querySplit("Q-INIT-"+seq, seq)
		var rfSeqs []string
		for i, ch := range children {
			rfSeq := fmt.Sprintf("RF-%s-C%d", seq, i)
			assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
				"req_date": d1, "req_seq_id": rfSeq, "huifu_id": h1, "ord_amt": stringValue(ch["trans_amt"]),
				"org_req_date": d1, "org_hf_seq_id": stringValue(ch["org_hf_seq_id"]),
			}), "00000000")
			rfSeqs = append(rfSeqs, rfSeq)
		}
		if st, ra := queryParent("Q-PEND-"+seq, seq, ""); st != "1" || ra != "0.00" {
			t.Fatalf("children-full pending parent = (%s, %s), want (1, 0.00)", st, ra)
		}
		if st, items := querySplit("Q-SP-PEND-"+seq, seq); st != "1" || stringValue(items[0]["ref_amt"]) != "0.00" || stringValue(items[1]["ref_amt"]) != "0.00" {
			t.Fatalf("children-full pending splitpay = (%s, %+v), want (1, 0.00/0.00)", st, items)
		}
		for i, ch := range children {
			assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
				"req_date": d1, "req_seq_id": fmt.Sprintf("RF-OVER-%s-%d", seq, i), "huifu_id": h1, "ord_amt": "0.01",
				"org_req_date": d1, "org_party_order_id": stringValue(ch["party_order_id"]),
			}), "LS200003")
		}
		for _, rfSeq := range rfSeqs {
			settleRefund(rfSeq)
		}
		if st, ra := queryParent("Q-DONE-"+seq, seq, ""); st != "3" || ra != "0.00" {
			t.Fatalf("children-full settled parent = (%s, %s), want (3, 0.00)", st, ra)
		}
		if st, items := querySplit("Q-SP-DONE-"+seq, seq); st != "3" || stringValue(items[0]["ref_amt"]) != "0.00" || stringValue(items[1]["ref_amt"]) != "0.00" {
			t.Fatalf("children-full settled splitpay = (%s, %+v), want (3, 0.00/0.00)", st, items)
		}
	}

	// 3b. Retain historical parent-level splitpay reservation (0.12 -> 0.03/0.03 non-additive, and parent-full 0.15)
	// under explicit --legacy-r4-compat without losing legacy coverage.
	r4App := newTestAppWithOptions(t, AppOptions{Ephemeral: true, ReportDir: t.TempDir(), LegacyR4Compat: true})
	r4GW := r4App.gatewayHandler()
	r4Ctrl := r4App.controlHandler()
	r4QueryParent := func(qSeq, orgSeq string) (string, string) {
		res := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": d1, "req_seq_id": qSeq, "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": orgSeq,
		})
		assertDataCode(t, r4App, res, "00000000")
		return stringValue(res.Data["order_stat"]), stringValue(res.Data["ref_amt"])
	}
	r4QuerySplit := func(qSeq, orgSeq string) (string, []map[string]any) {
		res := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
			"req_date": d1, "req_seq_id": qSeq, "huifu_id": h1, "org_req_date": d1, "org_req_seq_id": orgSeq,
		})
		assertDataCode(t, r4App, res, "00000000")
		var items []map[string]any
		if err := json.Unmarshal([]byte(stringValue(res.Data["trans_list"])), &items); err != nil {
			t.Fatal(err)
		}
		return stringValue(res.Data["order_stat"]), items
	}
	r4SettleRefund := func(rfSeq string) {
		for i := 1; i <= 2; i++ {
			q := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
				"req_date": d1, "req_seq_id": fmt.Sprintf("R4Q-%s-%d", rfSeq, i), "huifu_id": h1,
				"org_req_date": d1, "org_req_seq_id": rfSeq,
			})
			assertDataCode(t, r4App, q, "00000000")
		}
	}
	r4Sp2 := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "V6-R4-SP2", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "r4 legacy parent split", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	postAdminJSON(t, r4App, r4Ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(r4Sp2.Data["pre_order_id"])})
	_, r4Items2 := r4QuerySplit("Q-R4-SP2-INIT", "V6-R4-SP2")
	assertDataCode(t, r4App, postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-R4-P2-12", "huifu_id": h1, "ord_amt": "0.12",
		"org_req_date": d1, "org_req_seq_id": "V6-R4-SP2",
	}), "00000000")
	if st, items := r4QuerySplit("Q-R4-SP2-12", "V6-R4-SP2"); st != "1" || stringValue(items[0]["ref_amt"]) != "0.03" || stringValue(items[1]["ref_amt"]) != "0.03" {
		t.Fatalf("r4 parent 0.12 reserved splitpay = (%s, %+v), want (1, 0.03/0.03)", st, items)
	}
	assertDataCode(t, r4App, postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-R4-P2-C0-03", "huifu_id": h1, "ord_amt": "0.03",
		"org_req_date": d1, "org_hf_seq_id": stringValue(r4Items2[0]["org_hf_seq_id"]),
	}), "00000000")
	r4SettleRefund("RF-R4-P2-12")
	r4SettleRefund("RF-R4-P2-C0-03")
	if st, ra := r4QueryParent("Q-R4-P2-DONE", "V6-R4-SP2"); st != "3" || ra != "0.00" {
		t.Fatalf("r4 settled full parent = (%s, %s), want (3, 0.00)", st, ra)
	}
	r4Full := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "V6-R4-FULL", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.15", "goods_desc": "r4 legacy parent full", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	postAdminJSON(t, r4App, r4Ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(r4Full.Data["pre_order_id"])})
	assertDataCode(t, r4App, postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-R4-FULL", "huifu_id": h1, "ord_amt": "0.15",
		"org_req_date": d1, "org_req_seq_id": "V6-R4-FULL",
	}), "00000000")
	r4SettleRefund("RF-R4-FULL")
	if st, ra := r4QueryParent("Q-R4-FULL-DONE", "V6-R4-FULL"); st != "3" || ra != "0.00" {
		t.Fatalf("r4 full parent = (%s, %s), want (3, 0.00)", st, ra)
	}

	// 4. Ordinary (non-split) hosting queryorderinfo: unpaid P, paid S, partial P/S, full P/S, closed F
	ordPre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "V6-ORD-1", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.25", "goods_desc": "ordinary hosting", "pre_order_type": "1",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Ordinary"}`,
	})
	assertDataCode(t, app, ordPre, "00000000")
	if st, ra := queryParent("Q-ORD-P", "V6-ORD-1", ""); st != "2" || ra != "0.00" {
		t.Fatalf("ordinary unpaid = (%s, %s), want (2, 0.00)", st, ra)
	}
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(ordPre.Data["pre_order_id"])})
	if st, ra := queryParent("Q-ORD-S0", "V6-ORD-1", ""); st != "1" || ra != "0.25" {
		t.Fatalf("ordinary paid no refund = (%s, %s), want (1, 0.25)", st, ra)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-ORD-10", "huifu_id": h1, "ord_amt": "0.10",
		"org_req_date": d1, "org_req_seq_id": "V6-ORD-1",
	}), "00000000")
	if st, ra := queryParent("Q-ORD-P10", "V6-ORD-1", ""); st != "1" || ra != "0.15" {
		t.Fatalf("ordinary partial pending = (%s, %s), want (1, 0.15)", st, ra)
	}
	settleRefund("RF-ORD-10")
	if st, ra := queryParent("Q-ORD-S10", "V6-ORD-1", ""); st != "6" || ra != "0.15" {
		t.Fatalf("ordinary partial settled = (%s, %s), want (6, 0.15)", st, ra)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-ORD-15", "huifu_id": h1, "ord_amt": "0.15",
		"org_req_date": d1, "org_req_seq_id": "V6-ORD-1",
	}), "00000000")
	if st, ra := queryParent("Q-ORD-P25", "V6-ORD-1", ""); st != "6" || ra != "0.00" {
		t.Fatalf("ordinary full pending = (%s, %s), want (6, 0.00)", st, ra)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-ORD-OVER", "huifu_id": h1, "ord_amt": "0.01",
		"org_req_date": d1, "org_req_seq_id": "V6-ORD-1",
	}), "LS200003")
	settleRefund("RF-ORD-15")
	if st, ra := queryParent("Q-ORD-S25", "V6-ORD-1", ""); st != "3" || ra != "0.00" {
		t.Fatalf("ordinary full settled = (%s, %s), want (3, 0.00)", st, ra)
	}

	ordClosed := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_seq_id": "V6-ORD-CL", "req_date": d1, "huifu_id": h1,
		"trans_amt": "0.30", "goods_desc": "ordinary closed", "pre_order_type": "1",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Closed"}`,
	})
	assertDataCode(t, app, ordClosed, "00000000")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/close", map[string]any{
		"req_date": d1, "req_seq_id": "CL-V6-ORD", "huifu_id": h1,
		"org_req_date": d1, "org_req_seq_id": "V6-ORD-CL",
	}), "00000000")
	if st, ra := queryParent("Q-ORD-F", "V6-ORD-CL", ""); st != "5" || ra != "0.00" {
		t.Fatalf("ordinary closed = (%s, %s), want (5, 0.00)", st, ra)
	}

	// 5. ChannelResponse cannot override ref_amt; failed refund state F releases reservation
	app.mu.Lock()
	p := app.lookupPaymentByTupleLocked("hosting", h1, d1, "V6-ORD-1")
	p2 := app.lookupPaymentByTupleLocked("hosting", h1, d1, "V6-SP-1")
	if p.ChannelResponse == nil {
		p.ChannelResponse = map[string]any{}
	}
	p.ChannelResponse["ref_amt"] = "999.99"
	app.ensureHostingSplitChildrenLocked(p2)
	if p2.SplitChildren[0].ChannelResponse == nil {
		p2.SplitChildren[0].ChannelResponse = map[string]any{}
	}
	p2.SplitChildren[0].ChannelResponse["ref_amt"] = "888.88"
	// Store a failed RefundOperation (State="F") against V6-SP-1 child 0; it must NOT reserve budget
	app.storeRefundLocked(&RefundOperation{
		Kind:              "hosting",
		HuifuID:           h1,
		ReqDate:           d1,
		ReqSeqID:          "RF-V6-FAILED-REL",
		HFSeqID:           "HF-V6-FAILED-REL",
		PaymentReqDate:    d1,
		PaymentReqSeqID:   "V6-SP-1",
		SplitChildHFSeqID: p2.SplitChildren[0].OrgHFSeqID,
		OrdAmt:            "0.05",
		OrdAmtFen:         5,
		State:             "F",
	})
	app.mu.Unlock()
	if st, ra := queryParent("Q-ORD-PROTECT", "V6-ORD-1", ""); st != "3" || ra != "0.00" {
		t.Fatalf("channel_response overwrote ref_amt: (%s, %s)", st, ra)
	}
	if _, items := querySplit("Q-SP-FAIL-REL", "V6-SP-1"); stringValue(items[0]["ref_amt"]) != "0.06" {
		t.Fatalf("failed refund or channel override corrupted child0 ref_amt: %+v", items[0])
	}
	// Remaining 0.06 on child 0 is still fully refundable after failed F refund
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": d1, "req_seq_id": "RF-V6-C0-REMAIN-06", "huifu_id": h1, "ord_amt": "0.06",
		"org_req_date": d1, "org_hf_seq_id": p2.SplitChildren[0].OrgHFSeqID,
	}), "00000000")
}

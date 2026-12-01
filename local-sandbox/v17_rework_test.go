package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func getAdminJSON(t *testing.T, app *App, handler http.Handler, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil)
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status=%d body=%s", path, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("GET %s invalid JSON: %v", path, err)
	}
	return out
}

func TestV17AHostingH5PrivateInfoRemarkMapping(t *testing.T) {
	app, err := NewAppWithOptions(AppOptions{
		DataDir:           t.TempDir(),
		ReportDir:         t.TempDir(),
		CredentialProfile: "official-demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)

	merchantA := "6666000100000001"
	day := "20261118"

	findNotify := func(reqSeqID string) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == reqSeqID {
				return n
			}
		}
		return nil
	}

	// 1. Official hosting_data.private_info ("原单附言 / case-16") echoed verbatim in P/S queryorderinfo & payment notify
	privateInfo := "原单附言 / case-16"
	hData := compactJSONString(map[string]any{
		"project_id":    "LOCAL",
		"project_title": "Local",
		"private_info":  privateInfo,
	})
	preReq := map[string]any{
		"req_date":        day,
		"req_seq_id":      "V17-A-OFFICIAL",
		"huifu_id":        merchantA,
		"pre_order_type":  "1",
		"trans_amt":       "100.00",
		"goods_desc":      "documentation H5",
		"delay_acct_flag": "Y",
		"hosting_data":    hData,
		"notify_url":      srv.URL,
	}
	pre, qP, qS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", preReq)
	if _, hasTopRemark := pre.Data["remark"]; hasTopRemark {
		t.Fatalf("preorder sync response must not invent top-level remark: %+v", pre.Data)
	}
	if stringValue(qP.Data["remark"]) != privateInfo || stringValue(qS.Data["remark"]) != privateInfo {
		t.Fatalf("queryorderinfo P/S remark=%q/%q, want %q", qP.Data["remark"], qS.Data["remark"], privateInfo)
	}
	payNotify := findNotify("V17-A-OFFICIAL")
	if payNotify == nil || stringValue(payNotify["remark"]) != privateInfo {
		t.Fatalf("payment notify remark mismatch: %+v, want %q", payNotify, privateInfo)
	}

	// Replay protection: identical replay keeps remark & omits top-level remark; conflicting private_info returns LS000006 without overwriting
	rep := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", preReq)
	assertDataCode(t, app, rep, "00000000")
	if _, hasTopRemark := rep.Data["remark"]; hasTopRemark {
		t.Fatalf("preorder replay response must not invent top-level remark: %+v", rep.Data)
	}
	conflictReq := deepCopyJSONMap(preReq)
	conflictReq["hosting_data"] = compactJSONString(map[string]any{
		"project_id":    "LOCAL",
		"project_title": "Local",
		"private_info":  "篡改附言",
	})
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", conflictReq), "LS000006")
	qAfterConflict := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-A-QA", "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "V17-A-OFFICIAL",
	})
	if stringValue(qAfterConflict.Data["remark"]) != privateInfo {
		t.Fatalf("conflict replay mutated remark to %q, want %q", qAfterConflict.Data["remark"], privateInfo)
	}

	// htRefund remark isolation: refund without remark does NOT inherit payment private_info; refund with own remark stays isolated
	rfNoRem := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-A-RF-NONE", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V17-A-OFFICIAL", "ord_amt": "10.00", "notify_url": srv.URL,
	})
	assertDataCode(t, app, rfNoRem, "00000000")
	if _, has := rfNoRem.Data["remark"]; has {
		t.Fatalf("htRefund without remark must not inherit payment private_info: %+v", rfNoRem.Data)
	}
	for _, seq := range []string{"V17-A-RF-NONE-Q1", "V17-A-RF-NONE-Q2"} {
		rq := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "V17-A-RF-NONE",
		})
		if _, has := rq.Data["remark"]; has {
			t.Fatalf("queryRefundInfo without remark must not inherit payment private_info: %+v", rq.Data)
		}
	}
	if n := findNotify("V17-A-RF-NONE"); n == nil {
		t.Fatalf("missing refund notify for V17-A-RF-NONE")
	} else if _, has := n["remark"]; has {
		t.Fatalf("refund notify without remark must not inherit payment private_info: %+v", n)
	}

	rfOwn := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-A-RF-OWN", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V17-A-OFFICIAL", "ord_amt": "10.00",
		"remark": "退款独立备注\"\\n", "notify_url": srv.URL,
	})
	assertDataCode(t, app, rfOwn, "00000000")
	if stringValue(rfOwn.Data["remark"]) != "退款独立备注\"\\n" {
		t.Fatalf("htRefund own remark mismatch: %q", rfOwn.Data["remark"])
	}

	// 2. Escape chars, Chinese, 255-rune boundary, and precedence over top-level remark
	escRemark := "中文\"引号\"\\反斜杠\n换行 / 边界"
	_, escQP, escQS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-A-PRECEDENCE", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "20.00", "goods_desc": "precedence test",
		"hosting_data": compactJSONString(map[string]any{
			"project_id": "LOCAL", "project_title": "Local", "private_info": escRemark,
		}),
		"remark":     "local-top-should-lose",
		"notify_url": srv.URL,
	})
	if stringValue(escQP.Data["remark"]) != escRemark || stringValue(escQS.Data["remark"]) != escRemark {
		t.Fatalf("nested private_info must win over top-level remark: P=%q S=%q want=%q", escQP.Data["remark"], escQS.Data["remark"], escRemark)
	}
	if n := findNotify("V17-A-PRECEDENCE"); n == nil || stringValue(n["remark"]) != escRemark {
		t.Fatalf("precedence notify remark mismatch: %+v", n)
	}

	// Exact 255 Chinese runes accepted
	max255 := strings.Repeat("附", 255)
	_, q255P, q255S := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-A-255", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "boundary 255",
		"hosting_data": compactJSONString(map[string]any{
			"project_id": "LOCAL", "project_title": "Local", "private_info": max255,
		}),
		"notify_url": srv.URL,
	})
	if stringValue(q255P.Data["remark"]) != max255 || stringValue(q255S.Data["remark"]) != max255 {
		t.Fatalf("255-rune private_info mismatch")
	}

	// Local top-level fallback when hosting_data.private_info is omitted or empty string
	for _, tc := range []struct {
		seq   string
		hData map[string]any
	}{
		{"V17-A-FALLBACK-OMIT", map[string]any{"project_id": "LOCAL", "project_title": "Local"}},
		{"V17-A-FALLBACK-EMPTY", map[string]any{"project_id": "LOCAL", "project_title": "Local", "private_info": ""}},
	} {
		_, fqP, fqS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "fallback",
			"hosting_data": compactJSONString(tc.hData),
			"remark":       "local-fallback-note",
			"notify_url":   srv.URL,
		})
		if stringValue(fqP.Data["remark"]) != "local-fallback-note" || stringValue(fqS.Data["remark"]) != "local-fallback-note" {
			t.Fatalf("%s fallback mismatch: P=%q S=%q", tc.seq, fqP.Data["remark"], fqS.Data["remark"])
		}
		if n := findNotify(tc.seq); n == nil || stringValue(n["remark"]) != "local-fallback-note" {
			t.Fatalf("%s notify fallback mismatch: %+v", tc.seq, n)
		}
	}

	// 3. Invalid private_info type / length > 255 / non-string hosting_data rejected with zero state side effects
	invalidCases := []struct {
		name     string
		hData    any
		wantCode string
	}{
		{"over-255", compactJSONString(map[string]any{"project_id": "LOCAL", "project_title": "Local", "private_info": strings.Repeat("超", 256)}), "LS200009"},
		{"int-private-info", `{"project_id":"LOCAL","project_title":"Local","private_info":12345}`, "LS200009"},
		{"bool-private-info", `{"project_id":"LOCAL","project_title":"Local","private_info":true}`, "LS200009"},
		{"obj-private-info", `{"project_id":"LOCAL","project_title":"Local","private_info":{"a":1}}`, "LS200009"},
		{"arr-private-info", `{"project_id":"LOCAL","project_title":"Local","private_info":["x"]}`, "LS200009"},
		{"bare-obj-hosting-data", map[string]any{"project_id": "LOCAL", "project_title": "Local", "private_info": "ok"}, "LS000005"},
	}
	for _, tc := range invalidCases {
		rej := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V17-A-BAD", "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": tc.name,
			"hosting_data": tc.hData,
		})
		assertDataCode(t, app, rej, tc.wantCode)
		app.mu.Lock()
		if got := app.lookupPaymentByTupleLocked("hosting", merchantA, day, "V17-A-BAD"); got != nil {
			app.mu.Unlock()
			t.Fatalf("%s must not create payment record", tc.name)
		}
		app.mu.Unlock()
	}
}

func TestV17BSplitpayStrictChildLocatorAndScopeBalance(t *testing.T) {
	app, err := NewAppWithOptions(AppOptions{
		DataDir:           t.TempDir(),
		ReportDir:         t.TempDir(),
		CredentialProfile: "official-demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)

	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	day := "20261118"
	otherDay := "20261117"

	// 1. Real splitpay order (pre_order_type=3, split_pay_flag=Y, 100.00 -> ALI 66.66/0.04, WX 33.34/0.03)
	_, _, parentS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-SP", "huifu_id": merchantA,
		"pre_order_type": "3", "split_pay_flag": "Y", "trans_amt": "100.00",
		"goods_desc": "splitpay strict test", "miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
		"notify_url": srv.URL,
	})
	spQ := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-SPQ", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V17-B-SP",
	})
	assertDataCode(t, app, spQ, "00000000")
	var children []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spQ.Data["trans_list"])), &children); err != nil {
		t.Fatal(err)
	}
	aliChild := children[0]
	wxChild := children[1]

	// First child refund 33.33 via org_hf_seq_id -> settles S with fee_amt=0.02
	c1 := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-C1", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": stringValue(aliChild["org_hf_seq_id"]),
		"ord_amt": "33.33", "notify_url": srv.URL,
	})
	assertDataCode(t, app, c1, "00000000")
	for _, qSeq := range []string{"V17-B-C1-Q1", "V17-B-C1-Q2"} {
		v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": qSeq, "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "V17-B-C1",
		})
	}
	mu.Lock()
	notifiesBeforeRej := len(*notes)
	mu.Unlock()

	// Parent locators (org_req_seq_id, parent org_hf_seq_id, parent org_party_order_id, child+parent org_req_seq_id) MUST reject LS200009 with ZERO side effects
	parentLocCases := []struct {
		name string
		loc  map[string]any
		want string
	}{
		{"parent-req-seq", map[string]any{"org_req_seq_id": "V17-B-SP"}, "LS200009"},
		{"parent-hf-seq", map[string]any{"org_hf_seq_id": stringValue(parentS.Data["org_hf_seq_id"])}, "LS200009"},
		{"parent-party", map[string]any{"org_party_order_id": stringValue(parentS.Data["party_order_id"])}, "LS200009"},
		{"child-hf-plus-parent-req", map[string]any{"org_hf_seq_id": stringValue(aliChild["org_hf_seq_id"]), "org_req_seq_id": "V17-B-SP"}, "LS200009"},
		{"child-party-plus-parent-req", map[string]any{"org_party_order_id": stringValue(aliChild["party_order_id"]), "org_req_seq_id": "V17-B-SP"}, "LS200009"},
		{"cross-child-mix", map[string]any{"org_hf_seq_id": stringValue(aliChild["org_hf_seq_id"]), "org_party_order_id": stringValue(wxChild["party_order_id"])}, "LS000004"},
		{"child-hf-plus-parent-party", map[string]any{"org_hf_seq_id": stringValue(aliChild["org_hf_seq_id"]), "org_party_order_id": stringValue(parentS.Data["party_order_id"])}, "LS000004"},
		{"parent-hf-plus-child-party", map[string]any{"org_hf_seq_id": stringValue(parentS.Data["org_hf_seq_id"]), "org_party_order_id": stringValue(aliChild["party_order_id"])}, "LS000004"},
		{"wrong-date", map[string]any{"org_req_date": otherDay, "org_hf_seq_id": stringValue(aliChild["org_hf_seq_id"])}, "LS000004"},
		{"wrong-merchant", map[string]any{"huifu_id": merchantB, "org_hf_seq_id": stringValue(aliChild["org_hf_seq_id"])}, "LS000004"},
	}
	for _, tc := range parentLocCases {
		body := map[string]any{
			"req_date": day, "req_seq_id": "V17-B-RETRY-SEQ", "huifu_id": merchantA,
			"org_req_date": day, "ord_amt": "33.33", "notify_url": srv.URL,
		}
		for k, v := range tc.loc {
			body[k] = v
		}
		res := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", body)
		assertDataCode(t, app, res, tc.want)
	}
	app.mu.Lock()
	if got := app.lookupRefundByTupleLocked("hosting", merchantA, day, "V17-B-RETRY-SEQ"); got != nil {
		app.mu.Unlock()
		t.Fatalf("rejected splitpay locator must not create refund record")
	}
	pObj := app.lookupPaymentByTupleLocked("hosting", merchantA, day, "V17-B-SP")
	if pObj.RefundedFen != 3333 || app.availableRefundFenLocked(pObj) != 6667 {
		app.mu.Unlock()
		t.Fatalf("rejected splitpay locator mutated ledger: refunded=%d avail=%d", pObj.RefundedFen, app.availableRefundFenLocked(pObj))
	}
	app.mu.Unlock()
	mu.Lock()
	if len(*notes) != notifiesBeforeRej {
		mu.Unlock()
		t.Fatalf("rejected splitpay locator emitted unexpected notification")
	}
	mu.Unlock()

	// Retry the SAME req_seq_id ("V17-B-RETRY-SEQ") with valid ALI child org_party_order_id -> succeeds & settles second half (0.02 + 0.02 = 0.04)
	c2 := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-RETRY-SEQ", "huifu_id": merchantA,
		"org_req_date": day, "org_party_order_id": stringValue(aliChild["party_order_id"]),
		"ord_amt": "33.33", "notify_url": srv.URL,
	})
	assertDataCode(t, app, c2, "00000000")
	v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-C2-Q1", "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "V17-B-RETRY-SEQ",
	})
	c2QS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-C2-Q2", "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "V17-B-RETRY-SEQ",
	})
	if stringValue(c2QS.Data["trans_stat"]) != "S" || stringValue(c2QS.Data["fee_amt"]) != "0.02" {
		t.Fatalf("second ALI child refund settle mismatch: %+v", c2QS.Data)
	}
	mu.Lock()
	var nC1, nC2 map[string]any
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V17-B-C1" {
			nC1 = n
		}
		if stringValue(n["req_seq_id"]) == "V17-B-RETRY-SEQ" {
			nC2 = n
		}
	}
	mu.Unlock()
	if nC1 == nil || stringValue(nC1["fee_amt"]) != "0.02" || stringValue(nC1["total_ref_fee_amt"]) != "0.02" || stringValue(nC1["total_ref_amt"]) != "33.33" || stringValue(nC1["ref_cut"]) != "1" {
		t.Fatalf("first ALI child notify mismatch: %+v", nC1)
	}
	if nC2 == nil || stringValue(nC2["org_fee_amt"]) != "0.04" || stringValue(nC2["fee_amt"]) != "0.02" || stringValue(nC2["total_ref_fee_amt"]) != "0.04" || stringValue(nC2["total_ref_amt"]) != "66.66" || stringValue(nC2["ref_cut"]) != "2" {
		t.Fatalf("second ALI child notify mismatch: %+v", nC2)
	}

	// Verify report & control-plane state match settled ledger
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	finalRaw, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ledger map[string]any
	if err := json.Unmarshal(finalRaw, &ledger); err != nil {
		t.Fatal(err)
	}
	payMap := ledger["payments"].(map[string]any)
	spLedger := payMap["hosting|"+merchantA+"|"+day+"|V17-B-SP"].(map[string]any)
	if int64(spLedger["refunded_amount_fen"].(float64)) != 6666 || int64(spLedger["refundable_amount_fen"].(float64)) != 3334 {
		t.Fatalf("ledger balance mismatch: %+v", spLedger)
	}

	// 2. Ordinary hosting order (NO split_pay_flag=Y): calling read-only splitpay/query MUST NOT block parent org_req_seq_id refund!
	v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-ORD", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "ordinary after splitpay query",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
		"wx_data":      `{"sub_appid":"wx-local","body":"wx"}`,
		"notify_url":   srv.URL,
	})
	ordSPQ := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-ORD-SPQ", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V17-B-ORD",
	})
	assertDataCode(t, app, ordSPQ, "00000000")
	var ordDemoChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(ordSPQ.Data["trans_list"])), &ordDemoChildren); err != nil {
		t.Fatal(err)
	}
	// If a demo child refund AND a parent refund both settle on an ordinary order, parent scope remains self-consistent (fee, total_fee, total_amt, ref_cut)
	demoC := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-ORD-DC", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": stringValue(ordDemoChildren[0]["org_hf_seq_id"]),
		"ord_amt": "33.33", "notify_url": srv.URL,
	})
	assertDataCode(t, app, demoC, "00000000")
	for _, q := range []string{"V17-B-ORD-DC-Q1", "V17-B-ORD-DC-Q2"} {
		v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": q, "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "V17-B-ORD-DC",
		})
	}
	ordParentRF := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V17-B-ORD-P", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V17-B-ORD", "ord_amt": "33.33", "notify_url": srv.URL,
	})
	assertDataCode(t, app, ordParentRF, "00000000")
	for _, q := range []string{"V17-B-ORD-P-Q1", "V17-B-ORD-P-Q2"} {
		v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": q, "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "V17-B-ORD-P",
		})
	}
	mu.Lock()
	var nOrdP map[string]any
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V17-B-ORD-P" {
			nOrdP = n
		}
	}
	mu.Unlock()
	// Parent scope only counts parent-level refund (33.33 / 100.00 * 0.03 = 0.00, total_ref_amt=33.33, total_ref_fee_amt=0.00, ref_cut=1)
	if nOrdP == nil ||
		stringValue(nOrdP["fee_amt"]) != "0.00" ||
		stringValue(nOrdP["total_ref_fee_amt"]) != "0.00" ||
		stringValue(nOrdP["total_ref_amt"]) != "33.33" ||
		stringValue(nOrdP["ref_cut"]) != "1" {
		t.Fatalf("ordinary order parent scope mismatch after demo child refund: %+v", nOrdP)
	}
}

func TestV17CLegacyR4HostingRefundCompatAndSplitParent(t *testing.T) {
	merchantA := "6666000100000001"
	day := "20261118"

	runCase := func(r4Compat bool) (SignedResponse, SignedResponse, SignedResponse, SignedResponse, map[string]any) {
		app, err := NewAppWithOptions(AppOptions{
			DataDir:            t.TempDir(),
			ReportDir:          t.TempDir(),
			CredentialProfile:  "official-demo",
			LegacyR4Compat:     r4Compat,
			EnforceCloseMinAge: !r4Compat,
		})
		if err != nil {
			t.Fatal(err)
		}
		app.notifyRetryDelay = 0
		gw := app.gatewayHandler()
		ctrl := app.controlHandler()
		srv, mu, notes, _ := v13StartNotifyReceiver(t, app)

		v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "HOST-ONE", "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "single local",
			"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
		})
		rfReq := map[string]any{
			"req_date": day, "req_seq_id": "H-ONE-RF", "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "HOST-ONE", "ord_amt": "100.00",
			"notify_url": srv.URL, "remark": "hosted-note",
			"risk_check_data": `{"ip_addr":"127.0.0.1"}`, "terminal_device_data": `{"device_type":"4"}`,
		}
		acc := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", rfReq)
		assertDataCode(t, app, acc, "00000000")
		qP := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "H-RF-Q0", "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "H-ONE-RF",
		})
		qS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "H-RF-Q1", "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": "H-ONE-RF",
		})
		replayS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", rfReq)
		mu.Lock()
		var notify map[string]any
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == "H-ONE-RF" {
				notify = n
			}
		}
		mu.Unlock()
		if notify == nil {
			t.Fatalf("r4Compat=%v missing refund notify", r4Compat)
		}
		return acc, qP, qS, replayS, notify
	}

	// Explicit r4 compat must reproduce exact v15 historical response & callback shapes
	r4Acc, r4QP, r4QS, r4RepS, r4Notify := runCase(true)
	if _, has := r4Acc.Data["remark"]; has {
		t.Fatalf("r4 htRefund accept must not emit remark: %+v", r4Acc.Data)
	}
	if _, has := r4QP.Data["remark"]; has {
		t.Fatalf("r4 queryRefundInfo P must not emit remark: %+v", r4QP.Data)
	}
	if _, has := r4QS.Data["remark"]; has {
		t.Fatalf("r4 queryRefundInfo S must not emit remark: %+v", r4QS.Data)
	}
	if stringValue(r4QS.Data["fee_amt"]) != "0.03" || !strings.Contains(stringValue(r4QS.Data["acct_split_bunch"]), "-SPLIT-01") {
		t.Fatalf("r4 queryRefundInfo S historical fields mismatch: %+v", r4QS.Data)
	}
	if stringValue(r4RepS.Data["trans_stat"]) != "S" ||
		stringValue(r4RepS.Data["bank_code"]) != "00000100" ||
		stringValue(r4RepS.Data["bank_message"]) != "交易正在处理中" {
		t.Fatalf("r4 S replay bank_code/bank_message mismatch: %+v", r4RepS.Data)
	}
	if _, has := r4RepS.Data["remark"]; has {
		t.Fatalf("r4 S replay must not emit remark: %+v", r4RepS.Data)
	}
	if stringValue(r4Notify["org_fee_amt"]) != "0.00" || stringValue(r4Notify["total_ref_fee_amt"]) != "0.00" {
		t.Fatalf("r4 notify org_fee_amt/total_ref_fee_amt=%q/%q, want 0.00/0.00", r4Notify["org_fee_amt"], r4Notify["total_ref_fee_amt"])
	}
	for _, forbidden := range []string{"fee_amt", "acct_split_bunch", "remark"} {
		if _, has := r4Notify[forbidden]; has {
			t.Fatalf("r4 hosting refund notify must not include %s: %+v", forbidden, r4Notify)
		}
	}

	// Default 1.6.0 keeps balanced 0.04 fee, empty String(JSON) acct_split_bunch, remark, and SUCCESS S-replay
	v16Acc, _, v16QS, v16RepS, v16Notify := runCase(false)
	if stringValue(v16Acc.Data["fee_amt"]) != "0.04" || stringValue(v16Acc.Data["remark"]) != "hosted-note" {
		t.Fatalf("1.6.0 accept mismatch: %+v", v16Acc.Data)
	}
	if stringValue(v16QS.Data["fee_amt"]) != "0.04" || stringValue(v16QS.Data["remark"]) != "hosted-note" {
		t.Fatalf("1.6.0 query S mismatch: %+v", v16QS.Data)
	}
	if stringValue(v16RepS.Data["bank_code"]) != "SUCCESS" || stringValue(v16RepS.Data["bank_message"]) != "退款成功" {
		t.Fatalf("1.6.0 S replay mismatch: %+v", v16RepS.Data)
	}
	if stringValue(v16Notify["org_fee_amt"]) != "0.04" ||
		stringValue(v16Notify["fee_amt"]) != "0.04" ||
		stringValue(v16Notify["total_ref_fee_amt"]) != "0.04" ||
		stringValue(v16Notify["acct_split_bunch"]) != `{"acct_infos":[],"fee_amt":"0.04"}` ||
		stringValue(v16Notify["remark"]) != "hosted-note" {
		t.Fatalf("1.6.0 notify mismatch: %+v", v16Notify)
	}
}

func TestV17DLegacyR4AggregationRefundAmountCompat(t *testing.T) {
	merchantA := "6666000100000001"
	day := "20261118"

	// 1. Explicit r4 compat reproduces historical v15 aggregation refund ord_amt parsing ("1.+1" -> 101, 1 -> 100, "0.5" -> 50)
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir:            t.TempDir(),
		ReportDir:          t.TempDir(),
		CredentialProfile:  "official-demo",
		LegacyR4Compat:     true,
		EnforceCloseMinAge: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4App.notifyRetryDelay = 0
	r4GW := r4App.gatewayHandler()
	r4Srv, r4Mu, r4Notes, _ := v13StartNotifyReceiver(t, r4App)

	v14CreatePaidAggWithProduct(t, r4App, r4GW, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "AMT-PAY",
		"trade_type": "A_NATIVE", "trans_amt": "10.00", "goods_desc": "r4 money test",
	})

	legacyCases := []struct {
		seq          string
		ordAmt       any
		wantTotalRef string
		wantCut      string
	}{
		{"AMT-RF-0", "1.+1", "1.01", "1"},
		{"AMT-RF-1", 1, "2.01", "2"},
		{"AMT-RF-2", "0.5", "2.51", "3"},
	}
	for _, tc := range legacyCases {
		rf := v14PostGatewayWithProduct(t, r4App, r4GW, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
			"huifu_id": merchantA, "req_date": day, "req_seq_id": tc.seq,
			"org_req_date": day, "org_req_seq_id": "AMT-PAY", "ord_amt": tc.ordAmt, "notify_url": r4Srv.URL,
		})
		assertDataCode(t, r4App, rf, "00000100")
		hf := stringValue(rf.Data["hf_seq_id"])
		for _, wantStat := range []string{"P", "S"} {
			q := v14PostGatewayWithProduct(t, r4App, r4GW, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{
				"huifu_id": merchantA, "org_hf_seq_id": hf,
			})
			if stringValue(q.Data["trans_stat"]) != wantStat {
				t.Fatalf("r4 %s refundquery trans_stat=%q, want %q", tc.seq, q.Data["trans_stat"], wantStat)
			}
		}
		r4Mu.Lock()
		var gotN map[string]any
		for _, n := range *r4Notes {
			if stringValue(n["req_seq_id"]) == tc.seq {
				gotN = n
			}
		}
		r4Mu.Unlock()
		if gotN == nil || stringValue(gotN["total_ref_amt"]) != tc.wantTotalRef || stringValue(gotN["ref_cut"]) != tc.wantCut {
			t.Fatalf("r4 %s notify=%+v, want total_ref_amt=%s ref_cut=%s", tc.seq, gotN, tc.wantTotalRef, tc.wantCut)
		}
	}

	// Range & overflow protection MUST still reject invalid inputs even under explicit r4 compat
	for _, bad := range []any{"0.00", "-1.00", "+1.00", "1.-1", "1.a0", "9000000000000001.00"} {
		rej := v14PostGatewayWithProduct(t, r4App, r4GW, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
			"huifu_id": merchantA, "req_date": day, "req_seq_id": "AMT-R4-GUARD",
			"org_req_date": day, "org_req_seq_id": "AMT-PAY", "ord_amt": bad,
		})
		assertDataCode(t, r4App, rej, "LS000005")
	}

	// 2. Default 1.6.0 strictly rejects all three ("1.+1", 1, "0.5") with LS000005 and zero ledger/notify side effects,
	// and hosting htRefund also keeps strict parseAmountFen (rejects "1.+1")
	strictApp, err := NewAppWithOptions(AppOptions{
		DataDir:           t.TempDir(),
		ReportDir:         t.TempDir(),
		CredentialProfile: "official-demo",
	})
	if err != nil {
		t.Fatal(err)
	}
	strictGW := strictApp.gatewayHandler()
	strictCtrl := strictApp.controlHandler()
	v14CreatePaidAggWithProduct(t, strictApp, strictGW, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "AMT-STRICT-PAY",
		"trade_type": "A_NATIVE", "trans_amt": "10.00", "goods_desc": "strict money test",
	})
	for _, val := range []any{"1.+1", 1, "0.5"} {
		rej := v14PostGatewayWithProduct(t, strictApp, strictGW, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
			"huifu_id": merchantA, "req_date": day, "req_seq_id": "AMT-STRICT-RF",
			"org_req_date": day, "org_req_seq_id": "AMT-STRICT-PAY", "ord_amt": val,
		})
		assertDataCode(t, strictApp, rej, "LS000005")
	}
	strictApp.mu.Lock()
	if len(strictApp.allRefundsLocked()) != 0 {
		strictApp.mu.Unlock()
		t.Fatalf("default 1.6.0 rejected refunds must leave zero refund records")
	}
	strictApp.mu.Unlock()

	v16CreatePaidHosting(t, strictApp, strictGW, strictCtrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "AMT-HOST-PAY", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "strict hosting money",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
	})
	assertDataCode(t, strictApp, v14PostGatewayWithProduct(t, strictApp, strictGW, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "AMT-HOST-BAD",
		"org_req_date": day, "org_req_seq_id": "AMT-HOST-PAY", "ord_amt": "1.+1",
	}), "LS000005")
}

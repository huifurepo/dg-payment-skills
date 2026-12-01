package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func v18PostGatewayWithSource(t *testing.T, app *App, handler http.Handler, path, productID, skillSource string, data map[string]any) SignedResponse {
	t.Helper()
	signature, err := signData(data, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(Envelope{
		SysID:     firstNonEmpty(app.creds.SysID, "SYS"),
		ProductID: productID,
		Sign:      signature,
		Data:      data,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("jpt-x-skill-source", skillSource)
	if huifuID := stringValue(data["huifu_id"]); huifuID != "" {
		req.Header.Set("jpt-x-skill-huifu_id", huifuID)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST %s status=%d body=%s", path, rec.Code, rec.Body.String())
	}
	var out SignedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("POST %s invalid JSON: %v", path, err)
	}
	if err := verifyData(out.Data, out.Sign, app.creds.GatewayPublic); err != nil {
		t.Fatalf("POST %s response verify failed: %v", path, err)
	}
	return out
}

func TestV18AHostingRefundStrictOrdAmtAndR4Compat(t *testing.T) {
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	day := "20261118"

	// 1. Default 1.6.0 mode: ordinary, merge, and splitpay htRefund all enforce strict ord_amt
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

	// 1a. Ordinary H5 hosting payment (100.00)
	v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-AMT-ORD", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "v18 ordinary hosting",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
		"notify_url":   srv.URL,
	})

	mu.Lock()
	notifiesBefore := len(*notes)
	mu.Unlock()
	app.mu.Lock()
	eventsBefore := len(app.events)
	app.mu.Unlock()

	invalidAmounts := []struct {
		name string
		val  any
	}{
		{"json-int-1", 1},
		{"json-float-0.5", 0.5},
		{"json-bool", true},
		{"json-obj", map[string]any{"v": "1.00"}},
		{"json-arr", []any{"1.00"}},
		{"short-1-dec", "0.5"},
		{"no-dec", "1"},
		{"three-dec", "1.000"},
		{"zero", "0.00"},
		{"negative", "-1.00"},
		{"plus-prefix", "+1.00"},
		{"legacy-plus-fen", "1.+1"},
		{"leading-space", " 1.00"},
		{"trailing-space", "1.00 "},
		{"leading-zero", "01.00"},
		{"leading-dot", ".50"},
		{"over-len-14", "100000000000.00"},
	}
	for _, tc := range invalidAmounts {
		res := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V18-AMT-RETRY", "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V18-AMT-ORD", "ord_amt": tc.val, "notify_url": srv.URL,
		})
		assertDataCode(t, app, res, "LS000005")
		if _, hasHF := res.Data["hf_seq_id"]; hasHF {
			t.Fatalf("%s must not return hf_seq_id: %+v", tc.name, res.Data)
		}
	}

	// Legacy source header alone MUST NOT bypass default strict mode
	for _, val := range []any{1, "0.5"} {
		res := v18PostGatewayWithSource(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", "hfps/1.3.1;sandbox/1.0.1", map[string]any{
			"req_date": day, "req_seq_id": "V18-AMT-RETRY", "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V18-AMT-ORD", "ord_amt": val, "notify_url": srv.URL,
		})
		assertDataCode(t, app, res, "LS000005")
		if _, hasHF := res.Data["hf_seq_id"]; hasHF {
			t.Fatalf("legacy header bypass detected for %v: %+v", val, res.Data)
		}
	}

	// Verify ZERO side effects: queryRefundInfo returns LS000004, no refund record, no events, no notifies, balance untouched
	qMissing := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-AMT-QMISS", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-AMT-RETRY",
	})
	assertDataCode(t, app, qMissing, "LS000004")

	app.mu.Lock()
	if got := app.lookupRefundByTupleLocked("hosting", merchantA, day, "V18-AMT-RETRY"); got != nil {
		app.mu.Unlock()
		t.Fatalf("rejected ord_amt must not store refund record")
	}
	pOrd := app.lookupPaymentByTupleLocked("hosting", merchantA, day, "V18-AMT-ORD")
	if pOrd.RefundedFen != 0 || app.pendingRefundFenLocked(pOrd) != 0 || app.availableRefundFenLocked(pOrd) != 10000 {
		app.mu.Unlock()
		t.Fatalf("rejected ord_amt mutated balance: refunded=%d pending=%d avail=%d", pOrd.RefundedFen, app.pendingRefundFenLocked(pOrd), app.availableRefundFenLocked(pOrd))
	}
	for _, ev := range app.events[eventsBefore:] {
		if ev.EntityID == "V18-AMT-RETRY" {
			app.mu.Unlock()
			t.Fatalf("rejected ord_amt emitted unexpected event: %+v", ev)
		}
	}
	app.mu.Unlock()
	mu.Lock()
	if len(*notes) != notifiesBefore {
		mu.Unlock()
		t.Fatalf("rejected ord_amt emitted unexpected notify")
	}
	mu.Unlock()

	// Exact length-14 boundary "99999999999.99" passes format validation and fails on refundable balance (LS200003), not LS000005
	maxLen14 := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-AMT-RETRY", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-AMT-ORD", "ord_amt": "99999999999.99", "notify_url": srv.URL,
	})
	assertDataCode(t, app, maxLen14, "LS200003")

	// Retry the SAME failed req_seq_id with canonical "1.00", plus "0.50" and minimum "0.01" -> all settle once with exact ord_amt
	for _, tc := range []struct {
		seq string
		amt string
		fen int64
	}{
		{"V18-AMT-RETRY", "1.00", 100},
		{"V18-AMT-HALF", "0.50", 50},
		{"V18-AMT-MIN", "0.01", 1},
	} {
		acc := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V18-AMT-ORD", "ord_amt": tc.amt, "notify_url": srv.URL,
		})
		assertDataCode(t, app, acc, "00000000")
		if stringValue(acc.Data["ord_amt"]) != tc.amt || stringValue(acc.Data["trans_stat"]) != "P" {
			t.Fatalf("%s accept mismatch: %+v", tc.seq, acc.Data)
		}
		for i, wantStat := range []string{"P", "S"} {
			q := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
				"req_date": day, "req_seq_id": tc.seq + "-Q" + string(rune('1'+i)), "huifu_id": merchantA,
				"org_req_date": day, "org_hf_seq_id": stringValue(acc.Data["hf_seq_id"]),
			})
			assertDataCode(t, app, q, "00000000")
			if stringValue(q.Data["trans_stat"]) != wantStat || stringValue(q.Data["ord_amt"]) != tc.amt {
				t.Fatalf("%s query %s mismatch: %+v", tc.seq, wantStat, q.Data)
			}
		}
		mu.Lock()
		nCount := 0
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == tc.seq {
				nCount++
				if stringValue(n["ord_amt"]) != tc.amt {
					mu.Unlock()
					t.Fatalf("%s notify ord_amt=%q, want %q", tc.seq, n["ord_amt"], tc.amt)
				}
			}
		}
		mu.Unlock()
		if nCount != 1 {
			t.Fatalf("%s notify count=%d, want 1", tc.seq, nCount)
		}
	}

	// Sending invalid ord_amt against an ALREADY ACCEPTED req_seq_id must reject LS000005 BEFORE idempotency replay
	for _, bad := range []any{1, "1.0", "100000000000.00"} {
		rejReplay := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V18-AMT-RETRY", "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V18-AMT-ORD", "ord_amt": bad, "notify_url": srv.URL,
		})
		assertDataCode(t, app, rejReplay, "LS000005")
		if _, hasHF := rejReplay.Data["hf_seq_id"]; hasHF {
			t.Fatalf("invalid ord_amt replay %v must not return hf_seq_id: %+v", bad, rejReplay.Data)
		}
	}

	app.mu.Lock()
	if pOrd.RefundedFen != 151 || app.availableRefundFenLocked(pOrd) != 9849 {
		app.mu.Unlock()
		t.Fatalf("ordinary hosting cumulative balance mismatch: refunded=%d avail=%d", pOrd.RefundedFen, app.availableRefundFenLocked(pOrd))
	}
	app.mu.Unlock()

	// 1b. Merge hosting payment (merge_pay_flag=Y): strict ord_amt enforced on shared htRefund entry
	mergeSubs := compactJSONString([]map[string]any{
		{"sub_req_seq_id": "V18-M-SUB1", "sub_huifu_id": merchantA, "sub_trans_amt": "60.00", "delay_acct_flag": "N"},
		{"sub_req_seq_id": "V18-M-SUB2", "sub_huifu_id": merchantB, "sub_trans_amt": "40.00", "delay_acct_flag": "N"},
	})
	v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-AMT-MERGE", "huifu_id": merchantA,
		"pre_order_type": "1", "merge_pay_flag": "Y", "trans_amt": "100.00",
		"goods_desc": "v18 merge hosting", "hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
		"sub_orders_request": mergeSubs, "notify_url": srv.URL,
	})
	mergeRefSubs := compactJSONString([]map[string]any{
		{
			"sub_req_date": day, "sub_req_seq_id": "V18-MRF-SUB1", "sub_huifu_id": merchantA,
			"sub_ord_amt": "1.00", "org_sub_req_date": day, "org_sub_req_seq_id": "V18-M-SUB1",
		},
	})
	for _, bad := range []any{1, "1.0"} {
		res := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V18-MRF-1", "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V18-AMT-MERGE", "ord_amt": bad,
			"sub_orders_request": mergeRefSubs, "notify_url": srv.URL,
		})
		assertDataCode(t, app, res, "LS000005")
	}
	mergeOK := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-MRF-1", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-AMT-MERGE", "ord_amt": "1.00",
		"sub_orders_request": mergeRefSubs, "notify_url": srv.URL,
	})
	assertDataCode(t, app, mergeOK, "00000000")

	// 1c. Splitpay hosting payment (split_pay_flag=Y): strict ord_amt enforced on shared htRefund entry
	v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-AMT-SPLIT", "huifu_id": merchantA,
		"pre_order_type": "3", "split_pay_flag": "Y", "trans_amt": "100.00",
		"goods_desc": "v18 split hosting", "miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
		"notify_url": srv.URL,
	})
	spQ := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-AMT-SPQ", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-AMT-SPLIT",
	})
	var spChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spQ.Data["trans_list"])), &spChildren); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []any{1, "0.5"} {
		res := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V18-SPRF-1", "huifu_id": merchantA,
			"org_req_date": day, "org_hf_seq_id": stringValue(spChildren[0]["org_hf_seq_id"]),
			"ord_amt": bad, "notify_url": srv.URL,
		})
		assertDataCode(t, app, res, "LS000005")
	}
	spOK := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-SPRF-1", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": stringValue(spChildren[0]["org_hf_seq_id"]),
		"ord_amt": "0.50", "notify_url": srv.URL,
	})
	assertDataCode(t, app, spOK, "00000000")

	// 2. Explicit --legacy-r4-compat: hosting htRefund keeps its own historical parseAmountFen rule
	// (accepts JSON number 1 and "0.5", still rejects "1.+1", "0.00", "-1.00")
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
	r4Ctrl := r4App.controlHandler()
	r4Srv, r4Mu, r4Notes, _ := v13StartNotifyReceiver(t, r4App)

	v16CreatePaidHosting(t, r4App, r4GW, r4Ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-R4-HOST", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "r4 hosting amount",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
		"notify_url":   r4Srv.URL,
	})
	// r4 hosting must NOT adopt aggregation's special "1.+1" parser
	for _, bad := range []any{"1.+1", "0.00", "-1.00"} {
		rej := v14PostGatewayWithProduct(t, r4App, r4GW, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V18-R4-BAD", "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V18-R4-HOST", "ord_amt": bad, "notify_url": r4Srv.URL,
		})
		assertDataCode(t, r4App, rej, "LS000005")
	}
	for _, tc := range []struct {
		seq     string
		val     any
		wantStr string
	}{
		{"V18-R4-NUM", 1, "1"},
		{"V18-R4-SHORT", "0.5", "0.5"},
		{"V18-R4-WHOLE", "1.00", "1.00"},
		{"V18-R4-FRAC", "0.50", "0.50"},
	} {
		acc := v14PostGatewayWithProduct(t, r4App, r4GW, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V18-R4-HOST", "ord_amt": tc.val, "notify_url": r4Srv.URL,
		})
		assertDataCode(t, r4App, acc, "00000000")
		if stringValue(acc.Data["ord_amt"]) != tc.wantStr {
			t.Fatalf("r4 %s ord_amt=%q, want %q", tc.seq, acc.Data["ord_amt"], tc.wantStr)
		}
		for i := 0; i < 2; i++ {
			v14PostGatewayWithProduct(t, r4App, r4GW, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
				"req_date": day, "req_seq_id": tc.seq + "-Q" + string(rune('1'+i)), "huifu_id": merchantA,
				"org_req_date": day, "org_hf_seq_id": stringValue(acc.Data["hf_seq_id"]),
			})
		}
	}
	r4App.mu.Lock()
	r4Pay := r4App.lookupPaymentByTupleLocked("hosting", merchantA, day, "V18-R4-HOST")
	if r4Pay.RefundedFen != 300 || r4App.availableRefundFenLocked(r4Pay) != 9700 {
		r4App.mu.Unlock()
		t.Fatalf("r4 hosting settled mismatch: refunded=%d avail=%d", r4Pay.RefundedFen, r4App.availableRefundFenLocked(r4Pay))
	}
	r4App.mu.Unlock()
	r4Mu.Lock()
	r4RefundNotifies := 0
	for _, n := range *r4Notes {
		if strings.HasPrefix(stringValue(n["req_seq_id"]), "V18-R4-") && stringValue(n["req_seq_id"]) != "V18-R4-HOST" {
			r4RefundNotifies++
		}
	}
	r4Mu.Unlock()
	if r4RefundNotifies != 4 {
		t.Fatalf("r4 hosting refund notify count=%d, want 4", r4RefundNotifies)
	}
}

func TestV18BSplitpayStrictSingleChildLocatorAndR4Compat(t *testing.T) {
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	day := "20261118"
	otherDay := "20261117"

	// 1. Default 1.6.0 mode: declared split_pay_flag=Y requires exactly one child locator (either org_hf_seq_id or org_party_order_id)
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

	_, _, parentS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-SP-PAY", "huifu_id": merchantA,
		"pre_order_type": "3", "split_pay_flag": "Y", "trans_amt": "100.00",
		"goods_desc": "v18 split single child locator", "miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
		"notify_url": srv.URL,
	})
	spQ := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-SP-Q0", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-SP-PAY",
	})
	var children []map[string]any
	if err := json.Unmarshal([]byte(stringValue(spQ.Data["trans_list"])), &children); err != nil {
		t.Fatal(err)
	}
	ali := children[0]
	wx := children[1]

	// 1a. Single child org_hf_seq_id (with explicit empty org_party_order_id) succeeds
	cHF := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-SP-HF", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": stringValue(wx["org_hf_seq_id"]), "org_party_order_id": "",
		"ord_amt": "0.01", "notify_url": srv.URL,
	})
	assertDataCode(t, app, cHF, "00000000")
	for _, q := range []string{"V18-SP-HF-Q1", "V18-SP-HF-Q2"} {
		v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": q, "huifu_id": merchantA, "org_req_date": day, "org_hf_seq_id": stringValue(cHF.Data["hf_seq_id"]),
		})
	}

	// 1b. Single child org_party_order_id succeeds
	cParty := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-SP-PARTY", "huifu_id": merchantA,
		"org_req_date": day, "org_party_order_id": stringValue(wx["party_order_id"]),
		"ord_amt": "0.01", "notify_url": srv.URL,
	})
	assertDataCode(t, app, cParty, "00000000")
	for _, q := range []string{"V18-SP-PARTY-Q1", "V18-SP-PARTY-Q2"} {
		v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": q, "huifu_id": merchantA, "org_req_date": day, "org_hf_seq_id": stringValue(cParty.Data["hf_seq_id"]),
		})
	}

	mu.Lock()
	notifiesBeforeRej := len(*notes)
	mu.Unlock()
	app.mu.Lock()
	eventsBeforeRej := len(app.events)
	app.mu.Unlock()

	// 1c. Same-child dual locators, parent locators, missing/conflicting locators all reject with exact error classification and zero side effects
	rejCases := []struct {
		name string
		loc  map[string]any
		want string
	}{
		{"same-child-both-wx", map[string]any{"org_hf_seq_id": stringValue(wx["org_hf_seq_id"]), "org_party_order_id": stringValue(wx["party_order_id"])}, "LS200009"},
		{"same-child-both-ali", map[string]any{"org_hf_seq_id": stringValue(ali["org_hf_seq_id"]), "org_party_order_id": stringValue(ali["party_order_id"])}, "LS200009"},
		{"same-child-both-plus-parent-req", map[string]any{"org_hf_seq_id": stringValue(wx["org_hf_seq_id"]), "org_party_order_id": stringValue(wx["party_order_id"]), "org_req_seq_id": "V18-SP-PAY"}, "LS200009"},
		{"parent-req-seq", map[string]any{"org_req_seq_id": "V18-SP-PAY"}, "LS200009"},
		{"parent-hf-seq", map[string]any{"org_hf_seq_id": stringValue(parentS.Data["org_hf_seq_id"])}, "LS200009"},
		{"parent-party", map[string]any{"org_party_order_id": stringValue(parentS.Data["party_order_id"])}, "LS200009"},
		{"missing-all-locators", map[string]any{}, "LS000004"},
		{"cross-child-mix", map[string]any{"org_hf_seq_id": stringValue(ali["org_hf_seq_id"]), "org_party_order_id": stringValue(wx["party_order_id"])}, "LS000004"},
		{"child-hf-parent-party", map[string]any{"org_hf_seq_id": stringValue(wx["org_hf_seq_id"]), "org_party_order_id": stringValue(parentS.Data["party_order_id"])}, "LS000004"},
		{"parent-hf-child-party", map[string]any{"org_hf_seq_id": stringValue(parentS.Data["org_hf_seq_id"]), "org_party_order_id": stringValue(wx["party_order_id"])}, "LS000004"},
		{"wrong-date", map[string]any{"org_req_date": otherDay, "org_hf_seq_id": stringValue(wx["org_hf_seq_id"])}, "LS000004"},
		{"wrong-merchant", map[string]any{"huifu_id": merchantB, "org_hf_seq_id": stringValue(wx["org_hf_seq_id"])}, "LS000004"},
	}
	for _, tc := range rejCases {
		req := map[string]any{
			"req_date": day, "req_seq_id": "V18-SP-BOTH-RETRY", "huifu_id": merchantA,
			"org_req_date": day, "ord_amt": "0.01", "notify_url": srv.URL,
		}
		for k, v := range tc.loc {
			req[k] = v
		}
		res := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", req)
		assertDataCode(t, app, res, tc.want)
		if _, hasHF := res.Data["hf_seq_id"]; hasHF {
			t.Fatalf("%s must not return hf_seq_id: %+v", tc.name, res.Data)
		}
	}

	// Legacy source header alone MUST NOT bypass default single-child-locator rule
	legacyHdrRej := v18PostGatewayWithSource(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", "hfps/1.3.1;sandbox/1.0.1", map[string]any{
		"req_date": day, "req_seq_id": "V18-SP-BOTH-RETRY", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": stringValue(wx["org_hf_seq_id"]), "org_party_order_id": stringValue(wx["party_order_id"]),
		"ord_amt": "0.01", "notify_url": srv.URL,
	})
	assertDataCode(t, app, legacyHdrRej, "LS200009")

	// Verify ZERO side effects before retry
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-SP-QMISS", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-SP-BOTH-RETRY",
	}), "LS000004")

	app.mu.Lock()
	if got := app.lookupRefundByTupleLocked("hosting", merchantA, day, "V18-SP-BOTH-RETRY"); got != nil {
		app.mu.Unlock()
		t.Fatalf("rejected dual-locator refund must not store refund record")
	}
	pSP := app.lookupPaymentByTupleLocked("hosting", merchantA, day, "V18-SP-PAY")
	if pSP.RefundedFen != 2 || app.pendingRefundFenLocked(pSP) != 0 || app.availableRefundFenLocked(pSP) != 9998 {
		app.mu.Unlock()
		t.Fatalf("rejected dual-locator mutated ledger: refunded=%d pending=%d avail=%d", pSP.RefundedFen, app.pendingRefundFenLocked(pSP), app.availableRefundFenLocked(pSP))
	}
	for _, ev := range app.events[eventsBeforeRej:] {
		if ev.EntityID == "V18-SP-BOTH-RETRY" {
			app.mu.Unlock()
			t.Fatalf("rejected dual-locator emitted unexpected event: %+v", ev)
		}
	}
	app.mu.Unlock()
	mu.Lock()
	if len(*notes) != notifiesBeforeRej {
		mu.Unlock()
		t.Fatalf("rejected dual-locator emitted unexpected notify")
	}
	mu.Unlock()

	// 1d. Retry SAME req_seq_id ("V18-SP-BOTH-RETRY") with a single valid child locator -> settles once with 1 notify
	repaired := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-SP-BOTH-RETRY", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": stringValue(wx["org_hf_seq_id"]),
		"ord_amt": "0.01", "notify_url": srv.URL,
	})
	assertDataCode(t, app, repaired, "00000000")
	for i, wantStat := range []string{"P", "S"} {
		q := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V18-SP-BR-Q" + string(rune('1'+i)), "huifu_id": merchantA,
			"org_req_date": day, "org_hf_seq_id": stringValue(repaired.Data["hf_seq_id"]),
		})
		if stringValue(q.Data["trans_stat"]) != wantStat {
			t.Fatalf("repaired splitpay query %s mismatch: %+v", wantStat, q.Data)
		}
	}
	mu.Lock()
	repairedNotifies := 0
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V18-SP-BOTH-RETRY" {
			repairedNotifies++
		}
	}
	mu.Unlock()
	if repairedNotifies != 1 {
		t.Fatalf("repaired splitpay notify count=%d, want 1", repairedNotifies)
	}
	app.mu.Lock()
	if pSP.RefundedFen != 3 || app.availableRefundFenLocked(pSP) != 9997 {
		app.mu.Unlock()
		t.Fatalf("after repaired splitpay refund: refunded=%d avail=%d, want 3/9997", pSP.RefundedFen, app.availableRefundFenLocked(pSP))
	}
	app.mu.Unlock()

	// 1e. Synthetic multi-product cross-product check stays LS000008 even with dual same-child locators
	synApp, err := NewAppWithOptions(AppOptions{
		DataDir:           t.TempDir(),
		ReportDir:         t.TempDir(),
		CredentialProfile: "synthetic",
	})
	if err != nil {
		t.Fatal(err)
	}
	synGW := synApp.gatewayHandler()
	synCtrl := synApp.controlHandler()
	v16CreatePaidHosting(t, synApp, synGW, synCtrl, "SIM_A", map[string]any{
		"req_date": day, "req_seq_id": "V18-SYN-SP", "huifu_id": merchantA,
		"pre_order_type": "3", "split_pay_flag": "Y", "trans_amt": "10.00",
		"goods_desc": "synthetic split", "miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
	})
	synSPQ := v14PostGatewayWithProduct(t, synApp, synGW, "/v2/trade/hosting/payment/splitpay/query", "SIM_A", map[string]any{
		"req_date": day, "req_seq_id": "V18-SYN-SPQ", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-SYN-SP",
	})
	var synChildren []map[string]any
	if err := json.Unmarshal([]byte(stringValue(synSPQ.Data["trans_list"])), &synChildren); err != nil {
		t.Fatal(err)
	}
	assertDataCode(t, synApp, v14PostGatewayWithProduct(t, synApp, synGW, "/v2/trade/hosting/payment/htRefund", "SIM_B", map[string]any{
		"req_date": day, "req_seq_id": "V18-SYN-XPROD", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": stringValue(synChildren[0]["org_hf_seq_id"]),
		"org_party_order_id": stringValue(synChildren[0]["party_order_id"]), "ord_amt": "0.01",
	}), "LS000008")

	// 2. Explicit --legacy-r4-compat: accepts consistent dual same-child locators AND parent locator simulation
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
	r4Ctrl := r4App.controlHandler()
	r4Srv, r4Mu, r4Notes, _ := v13StartNotifyReceiver(t, r4App)

	v16CreatePaidHosting(t, r4App, r4GW, r4Ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-R4-SP", "huifu_id": merchantA,
		"pre_order_type": "3", "split_pay_flag": "Y", "trans_amt": "100.00",
		"goods_desc": "r4 split dual locator", "miniapp_data": `{"need_scheme":"Y","seq_id":"LOCAL"}`,
		"notify_url": r4Srv.URL,
	})
	r4SPQ := v14PostGatewayWithProduct(t, r4App, r4GW, "/v2/trade/hosting/payment/splitpay/query", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V18-R4-SPQ", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V18-R4-SP",
	})
	var r4Children []map[string]any
	if err := json.Unmarshal([]byte(stringValue(r4SPQ.Data["trans_list"])), &r4Children); err != nil {
		t.Fatal(err)
	}
	r4WX := r4Children[1]

	for _, tc := range []struct {
		seq string
		loc map[string]any
	}{
		{"V18-R4-HF", map[string]any{"org_hf_seq_id": stringValue(r4WX["org_hf_seq_id"])}},
		{"V18-R4-PARTY", map[string]any{"org_party_order_id": stringValue(r4WX["party_order_id"])}},
		{"V18-R4-BOTH", map[string]any{"org_hf_seq_id": stringValue(r4WX["org_hf_seq_id"]), "org_party_order_id": stringValue(r4WX["party_order_id"])}},
		{"V18-R4-PARENT", map[string]any{"org_req_seq_id": "V18-R4-SP"}},
	} {
		req := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": merchantA,
			"org_req_date": day, "ord_amt": "0.01", "notify_url": r4Srv.URL,
		}
		for k, v := range tc.loc {
			req[k] = v
		}
		acc := v14PostGatewayWithProduct(t, r4App, r4GW, "/v2/trade/hosting/payment/htRefund", "YYZY", req)
		assertDataCode(t, r4App, acc, "00000000")
		for i := 0; i < 2; i++ {
			v14PostGatewayWithProduct(t, r4App, r4GW, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
				"req_date": day, "req_seq_id": tc.seq + "-Q" + string(rune('1'+i)), "huifu_id": merchantA,
				"org_req_date": day, "org_hf_seq_id": stringValue(acc.Data["hf_seq_id"]),
			})
		}
	}
	r4App.mu.Lock()
	r4SP := r4App.lookupPaymentByTupleLocked("hosting", merchantA, day, "V18-R4-SP")
	if r4SP.RefundedFen != 4 || r4App.availableRefundFenLocked(r4SP) != 9996 {
		r4App.mu.Unlock()
		t.Fatalf("r4 splitpay settled mismatch: refunded=%d avail=%d", r4SP.RefundedFen, r4App.availableRefundFenLocked(r4SP))
	}
	r4App.mu.Unlock()
	r4Mu.Lock()
	r4SPNotifies := 0
	for _, n := range *r4Notes {
		if strings.HasPrefix(stringValue(n["req_seq_id"]), "V18-R4-") && stringValue(n["req_seq_id"]) != "V18-R4-SP" {
			r4SPNotifies++
		}
	}
	r4Mu.Unlock()
	if r4SPNotifies != 4 {
		t.Fatalf("r4 splitpay refund notify count=%d, want 4", r4SPNotifies)
	}
}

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

func TestV15ImmediatePaymentRejectsConfirmAcctInfos(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)

	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	merchantC := "6666000100000003"
	reqDate := "20261118"

	// 1. Immediate payments (omitted default N and explicit N), WITH split (single B and multi B+C) and WITHOUT split, across synthetic products.
	cases := []struct {
		name      string
		product   string
		delayFlag string
		origSplit string
		retryB    bool
		badMixed  string
	}{
		{
			name:      "default-N-split-B-SOL_CONFIRM",
			product:   "SOL_CONFIRM",
			delayFlag: "",
			origSplit: `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"30.00"}]}`,
			retryB:    true,
			badMixed:  `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"6.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"NEVER-CREATED-002","huifu_id":"` + merchantB + `","div_amt":"4.00"}]}`,
		},
		{
			name:      "explicit-N-split-BC-SPIN_V15",
			product:   "SPIN_V15",
			delayFlag: "N",
			origSplit: `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"40.00"},{"huifu_id":"` + merchantC + `","div_amt":"60.00"}]}`,
			retryB:    true,
			badMixed:  `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"4.00"},{"huifu_id":"` + merchantB + `","div_amt":"2.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"NEVER-CREATED-003","huifu_id":"` + merchantB + `","div_amt":"4.00"}]}`,
		},
		{
			name:      "explicit-N-no-split-YYZY",
			product:   "YYZY",
			delayFlag: "N",
			origSplit: "",
			retryB:    false,
			badMixed:  `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"6.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"NEVER-CREATED-004","huifu_id":"` + merchantB + `","div_amt":"4.00"}]}`,
		},
	}

	for _, tc := range cases {
		paySeq := "V15-IMM-PAY-" + tc.name
		rfSeq := "V15-IMM-RF-" + tc.name
		createReq := map[string]any{
			"huifu_id":   merchantA,
			"req_date":   reqDate,
			"req_seq_id": paySeq,
			"trade_type": "A_NATIVE",
			"trans_amt":  "100.00",
			"goods_desc": "v15 immediate confirm boundary " + tc.name,
			"notify_url": srv.URL,
		}
		if tc.delayFlag != "" {
			createReq["delay_acct_flag"] = tc.delayFlag
		}
		if tc.origSplit != "" {
			createReq["acct_split_bunch"] = tc.origSplit
		}
		cResp := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", tc.product, createReq)
		assertDataCode(t, app, cResp, "00000100")
		qLoc := map[string]any{"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": paySeq}
		v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", tc.product, qLoc)
		qS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", tc.product, qLoc)
		if stringValue(qS.Data["trans_stat"]) != "S" || stringValue(qS.Data["delay_acct_flag"]) != "N" || stringValue(qS.Data["fund_freeze_stat"]) != "UNFREEZE" {
			t.Fatalf("%s paid query mismatch: %+v", tc.name, qS.Data)
		}

		mu.Lock()
		notesBefore := len(*notes)
		mu.Unlock()

		// Pure confirm_acct_infos with exact sum 10.00 -> 23000004/F + product_id, zero side effects
		pureConfirm := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", tc.product, map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       rfSeq,
			"org_req_date":     reqDate,
			"org_req_seq_id":   paySeq,
			"ord_amt":          "10.00",
			"notify_url":       srv.URL,
			"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"NEVER-CREATED-001","huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
		})
		assertDataCode(t, app, pureConfirm, "23000004")
		if stringValue(pureConfirm.Data["trans_stat"]) != "F" || stringValue(pureConfirm.Data["product_id"]) != tc.product {
			t.Fatalf("%s pure confirm receipt mismatch: %+v", tc.name, pureConfirm.Data)
		}
		if !strings.Contains(stringValue(pureConfirm.Data["resp_desc"]), "分账串信息与原交易不匹配") {
			t.Fatalf("%s pure confirm resp_desc=%q", tc.name, pureConfirm.Data["resp_desc"])
		}
		rqMissing := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", tc.product, map[string]any{
			"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": rfSeq,
		})
		assertDataCode(t, app, rqMissing, "23000001")
		v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, paySeq, rfSeq, 0, 10000, notesBefore, mu, notes)

		// Mixed acct_infos + confirm_acct_infos with exact sum 10.00 -> 23000004/F + product_id, zero side effects
		mixedConfirm := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", tc.product, map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       rfSeq,
			"org_req_date":     reqDate,
			"org_req_seq_id":   paySeq,
			"ord_amt":          "10.00",
			"notify_url":       srv.URL,
			"acct_split_bunch": tc.badMixed,
		})
		assertDataCode(t, app, mixedConfirm, "23000004")
		if stringValue(mixedConfirm.Data["trans_stat"]) != "F" || stringValue(mixedConfirm.Data["product_id"]) != tc.product {
			t.Fatalf("%s mixed confirm receipt mismatch: %+v", tc.name, mixedConfirm.Data)
		}
		v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, paySeq, rfSeq, 0, 10000, notesBefore, mu, notes)

		// Shape error (LS200008) & sum mismatch (23000003) catalog codes preserved
		badShape := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", tc.product, map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       rfSeq,
			"org_req_date":     reqDate,
			"org_req_seq_id":   paySeq,
			"ord_amt":          "10.00",
			"acct_split_bunch": `{"confirm_acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
		})
		assertDataCode(t, app, badShape, "LS200008")
		badSum := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", tc.product, map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       rfSeq,
			"org_req_date":     reqDate,
			"org_req_seq_id":   paySeq,
			"ord_amt":          "10.00",
			"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"NEVER-CREATED-001","huifu_id":"` + merchantB + `","div_amt":"9.99"}]}`,
		})
		assertDataCode(t, app, badSum, "23000003")
		if stringValue(badSum.Data["product_id"]) != tc.product {
			t.Fatalf("%s badSum product_id=%q, want %q", tc.name, badSum.Data["product_id"], tc.product)
		}
		v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, paySeq, rfSeq, 0, 10000, notesBefore, mu, notes)

		// Retry SAME req_seq_id with valid normal split (or non-split for no-split payment) -> accept, idempotent replay, settle once
		goodReq := map[string]any{
			"huifu_id":       merchantA,
			"req_date":       reqDate,
			"req_seq_id":     rfSeq,
			"org_req_date":   reqDate,
			"org_req_seq_id": paySeq,
			"ord_amt":        "10.00",
			"notify_url":     srv.URL,
		}
		if tc.retryB {
			goodReq["acct_split_bunch"] = `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`
		}
		acc := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", tc.product, goodReq)
		assertDataCode(t, app, acc, "00000100")
		if stringValue(acc.Data["trans_stat"]) != "P" || stringValue(acc.Data["product_id"]) != tc.product {
			t.Fatalf("%s retry accept mismatch: %+v", tc.name, acc.Data)
		}
		repP := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", tc.product, goodReq)
		if stringValue(repP.Data["hf_seq_id"]) != stringValue(acc.Data["hf_seq_id"]) || stringValue(repP.Data["trans_stat"]) != "P" {
			t.Fatalf("%s retry P replay mismatch: %+v", tc.name, repP.Data)
		}
		rq1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", tc.product, map[string]any{
			"huifu_id": merchantA, "org_hf_seq_id": acc.Data["hf_seq_id"],
		})
		rq2 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", tc.product, map[string]any{
			"huifu_id": merchantA, "org_hf_seq_id": acc.Data["hf_seq_id"],
		})
		if stringValue(rq1.Data["trans_stat"]) != "P" || stringValue(rq2.Data["trans_stat"]) != "S" {
			t.Fatalf("%s retry query P->S mismatch: %v -> %v", tc.name, rq1.Data["trans_stat"], rq2.Data["trans_stat"])
		}
		repS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", tc.product, goodReq)
		if stringValue(repS.Data["hf_seq_id"]) != stringValue(acc.Data["hf_seq_id"]) || stringValue(repS.Data["trans_stat"]) != "S" {
			t.Fatalf("%s retry S replay mismatch: %+v", tc.name, repS.Data)
		}

		// Verify settled once in report & notifications
		status, _ := v13PostAdmin(t, app, ctrl, "/__admin/report", map[string]any{})
		if status != http.StatusOK {
			t.Fatalf("admin report status=%d", status)
		}
		mu.Lock()
		rfNotifyCount := 0
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == rfSeq {
				rfNotifyCount++
			}
		}
		mu.Unlock()
		if rfNotifyCount != 1 {
			t.Fatalf("%s refund notify count=%d, want 1", tc.name, rfNotifyCount)
		}
	}

	// 2. Delayed payment (delay_acct_flag=Y) WITH split B+C supports pure confirm & combined acct_infos + confirm_acct_infos (local simulation boundary)
	delaySeq := "V15-DELAY-SPLIT-BC"
	v14CreatePaidAggWithProduct(t, app, gw, "SOL_CONFIRM", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       delaySeq,
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "delayed split BC",
		"delay_acct_flag":  "Y",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"40.00"},{"huifu_id":"` + merchantC + `","div_amt":"60.00"}]}`,
	})
	delayCombined := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SOL_CONFIRM", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V15-DELAY-RF-COMB",
		"org_req_date":     reqDate,
		"org_req_seq_id":   delaySeq,
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"3.50"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-SIM-1","huifu_id":"` + merchantB + `","div_amt":"6.50"}]}`,
	})
	assertDataCode(t, app, delayCombined, "00000100")
	delayBadRecip := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SOL_CONFIRM", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V15-DELAY-RF-BAD-D",
		"org_req_date":     reqDate,
		"org_req_seq_id":   delaySeq,
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"6.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-SIM-2","huifu_id":"6666000100000004","div_amt":"4.00"}]}`,
	})
	assertDataCode(t, app, delayBadRecip, "23000004")
}

func v15AssertReportAndUIBalance(
	t *testing.T,
	app *App,
	ctrl http.Handler,
	label, kind, huifuID, reqDate, reqSeqID, wantState string,
	wantRefundedFen, wantPendingFen, wantSettledRefFen, wantAvailFen int64,
) {
	t.Helper()
	// 1. Check in-lock availableRefundFenLocked matches wantAvailFen
	app.mu.Lock()
	pay := app.lookupPaymentByTupleLocked(kind, huifuID, reqDate, reqSeqID)
	if pay == nil {
		app.mu.Unlock()
		t.Fatalf("[%s] missing payment %s|%s|%s|%s", label, kind, huifuID, reqDate, reqSeqID)
	}
	inLockAvail := app.availableRefundFenLocked(pay)
	inLockState := pay.State
	inLockRefunded := pay.RefundedFen
	app.mu.Unlock()
	if inLockState != wantState || inLockRefunded != wantRefundedFen || inLockAvail != wantAvailFen {
		t.Fatalf("[%s] in-lock state=%s refunded=%d avail=%d, want %s/%d/%d",
			label, inLockState, inLockRefunded, inLockAvail, wantState, wantRefundedFen, wantAvailFen)
	}

	// 2. Write report via control API and inspect final-state.json
	code, _ := v13PostAdmin(t, app, ctrl, "/__admin/report", map[string]any{})
	if code != http.StatusOK {
		t.Fatalf("[%s] /__admin/report status=%d", label, code)
	}
	rawFinal, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatalf("[%s] read final-state.json: %v", label, err)
	}
	var state map[string]any
	if err := json.Unmarshal(rawFinal, &state); err != nil {
		t.Fatalf("[%s] decode final-state.json: %v", label, err)
	}
	paymentsMap, _ := state["payments"].(map[string]any)
	tupleKey := paymentTupleKey(kind, huifuID, reqDate, reqSeqID)
	rec, _ := paymentsMap[tupleKey].(map[string]any)
	if rec == nil {
		t.Fatalf("[%s] final-state.json missing %s", label, tupleKey)
	}
	checkInt := func(source, field string, got any, want int64) {
		t.Helper()
		f, ok := got.(float64)
		if !ok || int64(f) != want {
			t.Fatalf("[%s] %s %s=%v, want %d (row=%+v)", label, source, field, got, want, rec)
		}
	}
	checkStr := func(source, field string, got any, want string) {
		t.Helper()
		if stringValue(got) != want {
			t.Fatalf("[%s] %s %s=%q, want %q (row=%+v)", label, source, field, got, want, rec)
		}
	}
	checkStr("final-state", "state", rec["state"], wantState)
	checkInt("final-state", "refunded_amount_fen", rec["refunded_amount_fen"], wantRefundedFen)
	checkStr("final-state", "refunded_amount", rec["refunded_amount"], formatFen(wantRefundedFen))
	checkInt("final-state", "pending_refund_amount_fen", rec["pending_refund_amount_fen"], wantPendingFen)
	checkStr("final-state", "pending_refund_amount", rec["pending_refund_amount"], formatFen(wantPendingFen))
	checkInt("final-state", "settled_refundable_amount_fen", rec["settled_refundable_amount_fen"], wantSettledRefFen)
	checkStr("final-state", "settled_refundable_amount", rec["settled_refundable_amount"], formatFen(wantSettledRefFen))
	checkInt("final-state", "refundable_amount_fen", rec["refundable_amount_fen"], wantAvailFen)
	checkStr("final-state", "refundable_amount", rec["refundable_amount"], formatFen(wantAvailFen))

	// 3. Check both /__ui/state and /__admin/state return the exact same balances
	for _, endpoint := range []string{"/__ui/state", "/__admin/state"} {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+endpoint, nil)
		req.Host = "127.0.0.1"
		if endpoint == "/__admin/state" {
			req.Header.Set("Authorization", "Bearer "+app.adminToken)
		}
		httpRec := httptest.NewRecorder()
		ctrl.ServeHTTP(httpRec, req)
		if httpRec.Code != http.StatusOK {
			t.Fatalf("[%s] GET %s status=%d", label, endpoint, httpRec.Code)
		}
		var uiResp map[string]any
		if err := json.Unmarshal(httpRec.Body.Bytes(), &uiResp); err != nil {
			t.Fatalf("[%s] decode %s: %v", label, endpoint, err)
		}
		rows, _ := uiResp["payments"].([]any)
		var found map[string]any
		for _, item := range rows {
			m, _ := item.(map[string]any)
			if stringValue(m["kind"]) == kind && stringValue(m["huifu_id"]) == huifuID && stringValue(m["req_date"]) == reqDate && stringValue(m["req_seq_id"]) == reqSeqID {
				found = m
				break
			}
		}
		if found == nil {
			t.Fatalf("[%s] %s missing payment %s", label, endpoint, tupleKey)
		}
		checkStr(endpoint, "refundable_amt", found["refundable_amt"], formatFen(wantAvailFen))
		checkInt(endpoint, "refundable_amount_fen", found["refundable_amount_fen"], wantAvailFen)
		checkStr(endpoint, "settled_refundable_amt", found["settled_refundable_amt"], formatFen(wantSettledRefFen))
		checkInt(endpoint, "settled_refundable_amount_fen", found["settled_refundable_amount_fen"], wantSettledRefFen)
		checkStr(endpoint, "pending_refund_amt", found["pending_refund_amt"], formatFen(wantPendingFen))
		checkInt(endpoint, "pending_refund_amount_fen", found["pending_refund_amount_fen"], wantPendingFen)
		checkStr(endpoint, "refunded_amt", found["refunded_amt"], formatFen(wantRefundedFen))
		checkInt(endpoint, "refunded_amount_fen", found["refunded_amount_fen"], wantRefundedFen)
	}
}

func TestV15ReportAndUIRealTimeRefundableBalance(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, _, _, _ := v13StartNotifyReceiver(t, app)

	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	merchantC := "6666000100000003"
	day1 := "20261118"
	day2 := "20261119"

	// 1. Primary 100.00 lifecycle: P -> S -> rejected -> 10.00 P -> replay P -> 90.01 rejected -> S -> replay S
	c1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", "SOL_SPIN", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         day1,
		"req_seq_id":       "V15-BAL-MAIN",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "balance lifecycle",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"30.00"}]}`,
	})
	assertDataCode(t, app, c1, "00000100")
	// Unpaid P payment: available=0, settled_refundable=0
	v15AssertReportAndUIBalance(t, app, ctrl, "main-unpaid-P", "aggregation", merchantA, day1, "V15-BAL-MAIN", "P", 0, 0, 0, 0)

	// Settle payment to S -> 100.00 refundable
	qMain := map[string]any{"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-MAIN"}
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "SOL_SPIN", qMain)
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "SOL_SPIN", qMain)
	v15AssertReportAndUIBalance(t, app, ctrl, "main-paid-S", "aggregation", merchantA, day1, "V15-BAL-MAIN", "S", 0, 0, 10000, 10000)

	// Rejections (23000003 short, 23000004 wrong receiver, 23000004 phantom confirm, LS200008 bad shape) -> still 100.00
	for _, rej := range []struct {
		code  string
		bunch string
	}{
		{"23000003", `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"7.00"}]}`},
		{"23000004", `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"10.00"}]}`},
		{"23000004", `{"confirm_acct_infos":[{"confirm_hf_seq_id":"NEVER-001","huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`},
		{"LS200008", `{}`},
	} {
		r := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SOL_SPIN", map[string]any{
			"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-RF-1",
			"org_req_date": day1, "org_req_seq_id": "V15-BAL-MAIN", "ord_amt": "10.00",
			"notify_url": srv.URL, "acct_split_bunch": rej.bunch,
		})
		assertDataCode(t, app, r, rej.code)
	}
	v15AssertReportAndUIBalance(t, app, ctrl, "main-after-rejects", "aggregation", merchantA, day1, "V15-BAL-MAIN", "S", 0, 0, 10000, 10000)

	// Accept 10.00 P refund -> refunded=0, pending=1000, settled_refundable=10000, refundable=9000
	rf1Req := map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-RF-1",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-MAIN", "ord_amt": "10.00",
		"notify_url": srv.URL, "acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	}
	rf1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SOL_SPIN", rf1Req)
	assertDataCode(t, app, rf1, "00000100")
	v15AssertReportAndUIBalance(t, app, ctrl, "main-10-P", "aggregation", merchantA, day1, "V15-BAL-MAIN", "S", 0, 1000, 10000, 9000)

	// In-memory Payment.RefundableFen remains 10000 (settled semantics preserved, no double-deduction on settlement)
	app.mu.Lock()
	if stored := app.lookupPaymentByTupleLocked("aggregation", merchantA, day1, "V15-BAL-MAIN"); stored.RefundableFen != 10000 || stored.RefundedFen != 0 {
		app.mu.Unlock()
		t.Fatalf("in-memory Payment mutated prematurely during P refund: %+v", stored)
	}
	app.mu.Unlock()

	// Replay P refund -> still pending=1000, refundable=9000
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SOL_SPIN", rf1Req)
	v15AssertReportAndUIBalance(t, app, ctrl, "main-10-P-replay", "aggregation", merchantA, day1, "V15-BAL-MAIN", "S", 0, 1000, 10000, 9000)

	// Attempt 90.01 while 10.00 is P -> rejected 23000003/F, zero side effects
	overP := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SOL_SPIN", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-RF-OVER",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-MAIN", "ord_amt": "90.01",
	})
	assertDataCode(t, app, overP, "23000003")
	v15AssertReportAndUIBalance(t, app, ctrl, "main-after-90.01-rej", "aggregation", merchantA, day1, "V15-BAL-MAIN", "S", 0, 1000, 10000, 9000)

	// Settle 10.00 P -> S: refunded=1000, pending=0, settled_refundable=9000, refundable=9000 (not double-deducted!)
	qRF1 := map[string]any{"huifu_id": merchantA, "org_hf_seq_id": rf1.Data["hf_seq_id"]}
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "SOL_SPIN", qRF1)
	qRF1S := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "SOL_SPIN", qRF1)
	if stringValue(qRF1S.Data["trans_stat"]) != "S" || stringValue(qRF1S.Data["fee_amount"]) != "0.02" {
		t.Fatalf("rf1 settle mismatch: %+v", qRF1S.Data)
	}
	v15AssertReportAndUIBalance(t, app, ctrl, "main-10-settled", "aggregation", merchantA, day1, "V15-BAL-MAIN", "S", 1000, 0, 9000, 9000)
	// Replay settled S -> unchanged
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SOL_SPIN", rf1Req)
	v15AssertReportAndUIBalance(t, app, ctrl, "main-10-settled-replay", "aggregation", merchantA, day1, "V15-BAL-MAIN", "S", 1000, 0, 9000, 9000)

	// 2. Multiple P refunds + legal last 1 fen + reverse-order settlement
	v14CreatePaidAggWithProduct(t, app, gw, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-MULTI",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "multi pending reverse settle", "notify_url": srv.URL,
	})
	mR1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-M-R1",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-MULTI", "ord_amt": "30.00",
	})
	assertDataCode(t, app, mR1, "00000100")
	v15AssertReportAndUIBalance(t, app, ctrl, "multi-after-30-P", "aggregation", merchantA, day1, "V15-BAL-MULTI", "S", 0, 3000, 10000, 7000)

	mR2 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-M-R2",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-MULTI", "ord_amt": "69.99",
	})
	assertDataCode(t, app, mR2, "00000100")
	v15AssertReportAndUIBalance(t, app, ctrl, "multi-after-69.99-P", "aggregation", merchantA, day1, "V15-BAL-MULTI", "S", 0, 9999, 10000, 1)

	// 0.02 rejected, 0.01 legal last fen accepted
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-M-OVER2",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-MULTI", "ord_amt": "0.02",
	}), "23000003")
	v15AssertReportAndUIBalance(t, app, ctrl, "multi-after-0.02-rej", "aggregation", merchantA, day1, "V15-BAL-MULTI", "S", 0, 9999, 10000, 1)

	mR3 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-M-R3",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-MULTI", "ord_amt": "0.01",
	})
	assertDataCode(t, app, mR3, "00000100")
	v15AssertReportAndUIBalance(t, app, ctrl, "multi-after-last-1-fen-P", "aggregation", merchantA, day1, "V15-BAL-MULTI", "S", 0, 10000, 10000, 0)

	// Reverse-order settlement: R3 (0.01) -> R2 (69.99) -> R1 (30.00)
	for _, step := range []struct {
		label                                       string
		hfSeq                                       any
		wantRef, wantPend, wantSettledRef, wantAvil int64
	}{
		{"reverse-settle-R3", mR3.Data["hf_seq_id"], 1, 9999, 9999, 0},
		{"reverse-settle-R2", mR2.Data["hf_seq_id"], 7000, 3000, 3000, 0},
		{"reverse-settle-R1", mR1.Data["hf_seq_id"], 10000, 0, 0, 0},
	} {
		v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": step.hfSeq})
		v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": step.hfSeq})
		v15AssertReportAndUIBalance(t, app, ctrl, step.label, "aggregation", merchantA, day1, "V15-BAL-MULTI", "S", step.wantRef, step.wantPend, step.wantSettledRef, step.wantAvil)
	}
	app.mu.Lock()
	multiPay := app.lookupPaymentByTupleLocked("aggregation", merchantA, day1, "V15-BAL-MULTI")
	if multiPay.RefundedFeeFen != 21 || multiPay.State != "S" {
		app.mu.Unlock()
		t.Fatalf("multiPay final fee=%d state=%s, want 21/S", multiPay.RefundedFeeFen, multiPay.State)
	}
	app.mu.Unlock()

	// 3. Failed refund (P -> F) releases reservation immediately in both report/UI and gateway acceptance
	v14CreatePaidAggWithProduct(t, app, gw, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-FAILREL",
		"trade_type": "A_NATIVE", "trans_amt": "50.00", "goods_desc": "failed refund release",
	})
	rfFail := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-RF-WILL-FAIL",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-FAILREL", "ord_amt": "20.00",
	})
	assertDataCode(t, app, rfFail, "00000100")
	v15AssertReportAndUIBalance(t, app, ctrl, "failrel-while-P", "aggregation", merchantA, day1, "V15-BAL-FAILREL", "S", 0, 2000, 5000, 3000)

	// Transition P -> F under lock (constructible failure state)
	app.mu.Lock()
	app.lookupRefundByTupleLocked("aggregation", merchantA, day1, "V15-RF-WILL-FAIL").State = "F"
	app.mu.Unlock()
	v15AssertReportAndUIBalance(t, app, ctrl, "failrel-after-F", "aggregation", merchantA, day1, "V15-BAL-FAILREL", "S", 0, 0, 5000, 5000)
	// Full 50.00 can now be accepted
	rfFullAfterFail := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-RF-AFTER-FAIL",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-FAILREL", "ord_amt": "50.00",
	})
	assertDataCode(t, app, rfFullAfterFail, "00000100")
	v15AssertReportAndUIBalance(t, app, ctrl, "failrel-full-50-P", "aggregation", merchantA, day1, "V15-BAL-FAILREL", "S", 0, 5000, 5000, 0)

	// 4. Delayed payment unconfirm_amt retains settled semantics during P refund while report/UI show both balances accurately
	v14CreatePaidAggWithProduct(t, app, gw, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-DELAY",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "delayed balance semantics", "delay_acct_flag": "Y",
	})
	rfDel := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-RF-DELAY-10",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-DELAY", "ord_amt": "10.00",
	})
	assertDataCode(t, app, rfDel, "00000100")
	v15AssertReportAndUIBalance(t, app, ctrl, "delay-while-P", "aggregation", merchantA, day1, "V15-BAL-DELAY", "S", 0, 1000, 10000, 9000)
	qDelP := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-DELAY",
	})
	if stringValue(qDelP.Data["unconfirm_amt"]) != "100.00" {
		t.Fatalf("delayed unconfirm_amt during P refund=%v, want 100.00", qDelP.Data["unconfirm_amt"])
	}
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": rfDel.Data["hf_seq_id"]})
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": rfDel.Data["hf_seq_id"]})
	v15AssertReportAndUIBalance(t, app, ctrl, "delay-after-S", "aggregation", merchantA, day1, "V15-BAL-DELAY", "S", 1000, 0, 9000, 9000)
	qDelS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-DELAY",
	})
	if stringValue(qDelS.Data["unconfirm_amt"]) != "90.00" {
		t.Fatalf("delayed unconfirm_amt after S refund=%v, want 90.00", qDelS.Data["unconfirm_amt"])
	}

	// 5. Isolation across same req_seq_id on other merchant, other date, and hosting kind (also tests hosting ref_amt & order_stat consistency)
	sameSeq := "V15-ISO-SAME"
	v14CreatePaidAggWithProduct(t, app, gw, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": sameSeq,
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "iso A day1",
	})
	v14CreatePaidAggWithProduct(t, app, gw, "YYZY", map[string]any{
		"huifu_id": merchantB, "req_date": day1, "req_seq_id": sameSeq,
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "iso B day1",
	})
	v14CreatePaidAggWithProduct(t, app, gw, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day2, "req_seq_id": sameSeq,
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "iso A day2",
	})
	// Hosting payment with identical (merchantA, day1, sameSeq)
	preResp := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": sameSeq,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "iso hosting A day1",
		"hosting_data": `{"project_title":"v15","project_id":"P1","callback_url":"http://127.0.0.1/cb"}`,
	})
	assertDataCode(t, app, preResp, "00000000")
	// Mark hosting succeeded via admin hosting success
	stMock, _ := v13PostAdmin(t, app, ctrl, "/__admin/hosting/success", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": sameSeq,
	})
	if stMock != http.StatusOK {
		t.Fatalf("hosting/success status=%d", stMock)
	}

	// Accept 10.00 P refund ONLY on (aggregation, merchantA, day1, sameSeq)
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-ISO-RF-A1",
		"org_req_date": day1, "org_req_seq_id": sameSeq, "ord_amt": "10.00",
	}), "00000100")

	v15AssertReportAndUIBalance(t, app, ctrl, "iso-agg-A-day1", "aggregation", merchantA, day1, sameSeq, "S", 0, 1000, 10000, 9000)
	v15AssertReportAndUIBalance(t, app, ctrl, "iso-agg-B-day1", "aggregation", merchantB, day1, sameSeq, "S", 0, 0, 10000, 10000)
	v15AssertReportAndUIBalance(t, app, ctrl, "iso-agg-A-day2", "aggregation", merchantA, day2, sameSeq, "S", 0, 0, 10000, 10000)
	v15AssertReportAndUIBalance(t, app, ctrl, "iso-host-A-day1", "hosting", merchantA, day1, sameSeq, "S", 0, 0, 10000, 10000)

	// Accept 25.00 P refund on hosting payment -> order_stat stays "1", ref_amt=="75.00", report & UI show 7500 / settled 10000 / pending 2500
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-ISO-HRF-1",
		"org_req_date": day1, "org_req_seq_id": sameSeq, "ord_amt": "25.00",
	}), "00000000")
	hq := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-ISO-HQ-1", "org_req_date": day1, "org_req_seq_id": sameSeq,
	})
	if stringValue(hq.Data["order_stat"]) != "1" || stringValue(hq.Data["ref_amt"]) != "75.00" {
		t.Fatalf("hosting query during P refund: order_stat=%v ref_amt=%v, want 1/75.00", hq.Data["order_stat"], hq.Data["ref_amt"])
	}
	v15AssertReportAndUIBalance(t, app, ctrl, "iso-host-A-day1-after-25P", "hosting", merchantA, day1, sameSeq, "S", 0, 2500, 10000, 7500)
	// Aggregation A day1 unaffected by hosting P refund
	v15AssertReportAndUIBalance(t, app, ctrl, "iso-agg-A-day1-unaffected", "aggregation", merchantA, day1, sameSeq, "S", 0, 1000, 10000, 9000)

	// 6. Closed payment (state F) reports 0 refundable and 0 settled_refundable
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-BAL-CLOSED",
		"trade_type": "A_NATIVE", "trans_amt": "50.00", "goods_desc": "to close",
	})
	app.clockOffset += 2 * 60 * 1e9 // 2 minutes so close succeeds
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/payment/scanpay/close", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-CL-1",
		"org_req_date": day1, "org_req_seq_id": "V15-BAL-CLOSED",
	}), "00000000")
	for i := 0; i < 2; i++ {
		v14PostGatewayWithProduct(t, app, gw, "/v2/trade/payment/scanpay/closequery", "YYZY", map[string]any{
			"huifu_id": merchantA, "req_date": day1, "req_seq_id": "V15-CLQ-" + string(rune('1'+i)),
			"org_req_date": day1, "org_req_seq_id": "V15-BAL-CLOSED",
		})
	}
	v15AssertReportAndUIBalance(t, app, ctrl, "closed-F", "aggregation", merchantA, day1, "V15-BAL-CLOSED", "F", 0, 0, 0, 0)

	// 7. Report bundle manifest & validation still pass cleanly
	if _, err := loadReportBundle(app.reportDir); err != nil {
		t.Fatalf("loadReportBundle failed: %v", err)
	}
}

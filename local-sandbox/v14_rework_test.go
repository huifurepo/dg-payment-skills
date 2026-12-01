package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func v14PostGatewayWithProduct(t *testing.T, app *App, handler http.Handler, path, productID string, data map[string]any) SignedResponse {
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
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("jpt-x-skill-source", "hfps/1.6.0")
	if huifuID := stringValue(data["huifu_id"]); huifuID != "" {
		req.Header.Set("jpt-x-skill-huifu_id", huifuID)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s status=%d body=%s", path, rec.Code, rec.Body.String())
	}
	var resp SignedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	if err := verifyData(resp.Data, resp.Sign, app.creds.GatewayPublic); err != nil {
		t.Fatalf("response signature invalid on %s: %v", path, err)
	}
	return resp
}

func v14CreatePaidAggWithProduct(t *testing.T, app *App, gw http.Handler, productID string, data map[string]any) map[string]any {
	t.Helper()
	c1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", productID, data)
	assertDataCode(t, app, c1, "00000100")
	c2 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", productID, data)
	assertDataCode(t, app, c2, "00000000")
	qReq := map[string]any{
		"huifu_id":   data["huifu_id"],
		"req_date":   data["req_date"],
		"req_seq_id": data["req_seq_id"],
	}
	if stringValue(c1.Data["trans_stat"]) != "S" {
		q1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", productID, qReq)
		assertDataCode(t, app, q1, "00000000")
		if stringValue(q1.Data["trans_stat"]) != "P" {
			t.Fatalf("expected P on first query, got %+v", q1.Data)
		}
	}
	q2 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", productID, qReq)
	assertDataCode(t, app, q2, "00000000")
	if stringValue(q2.Data["trans_stat"]) != "S" {
		t.Fatalf("expected S on second query, got %+v", q2.Data)
	}
	return q2.Data
}

func v14AssertZeroRefundSideEffects(t *testing.T, app *App, huifuID, reqDate, paySeq, rfSeq string, wantRefundedFen int64, wantAvailFen int64, wantNotifyCount int, notesMu *sync.Mutex, notes *[]map[string]any) {
	t.Helper()
	app.mu.Lock()
	if got := app.lookupRefundByTupleLocked("aggregation", huifuID, reqDate, rfSeq); got != nil {
		app.mu.Unlock()
		t.Fatalf("rejected refund %s must not be stored in ledger: %+v", rfSeq, got)
	}
	pay := app.lookupPaymentByTupleLocked("aggregation", huifuID, reqDate, paySeq)
	if pay == nil {
		app.mu.Unlock()
		t.Fatalf("missing parent payment %s", paySeq)
	}
	if pay.RefundedFen != wantRefundedFen {
		app.mu.Unlock()
		t.Fatalf("parent %s RefundedFen=%d, want %d", paySeq, pay.RefundedFen, wantRefundedFen)
	}
	if avail := app.availableRefundFenLocked(pay); avail != wantAvailFen {
		app.mu.Unlock()
		t.Fatalf("parent %s availableRefundFen=%d, want %d", paySeq, avail, wantAvailFen)
	}
	for _, ev := range app.events {
		if ev.EntityID == rfSeq && (ev.Type == "refund.accepted" || ev.Type == "refund.settled") {
			app.mu.Unlock()
			t.Fatalf("rejected refund %s must not emit event %s", rfSeq, ev.Type)
		}
	}
	app.mu.Unlock()

	notesMu.Lock()
	gotNotes := len(*notes)
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == rfSeq {
			notesMu.Unlock()
			t.Fatalf("rejected refund %s must not trigger async notify: %+v", rfSeq, n)
		}
	}
	notesMu.Unlock()
	if gotNotes != wantNotifyCount {
		t.Fatalf("notify count=%d, want %d after rejected refund %s", gotNotes, wantNotifyCount, rfSeq)
	}
}

func TestV14Item1And2AggregationSplitRefundContract(t *testing.T) {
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
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)

	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	merchantC := "6666000100000003"
	merchantD := "6666000100000004"
	reqDate := "20261118"

	// --- 1. Exact Sol repro 1: REV-DOC-RF-SHORT (A pays 100.00 splitting 30.00 to B, refund 10.00 with B 7.00 -> 23000003) ---
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-SHORT",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "v14 short split repro",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"30.00"}]}`,
	})
	mu.Lock()
	notesAfterShortPay := len(*notes)
	mu.Unlock()

	shortResp := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-RF-SHORT",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-SHORT",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"7.00"}]}`,
	})
	assertDataCode(t, app, shortResp, "23000003")
	if stringValue(shortResp.Data["trans_stat"]) != "F" {
		t.Fatalf("REV-DOC-RF-SHORT trans_stat=%v, want F", shortResp.Data["trans_stat"])
	}
	if !strings.Contains(stringValue(shortResp.Data["resp_desc"]), "退款分账金额总和必须等于退款订单金额") {
		t.Fatalf("REV-DOC-RF-SHORT resp_desc=%q", shortResp.Data["resp_desc"])
	}
	if stringValue(shortResp.Data["product_id"]) != "YYZY" {
		t.Fatalf("REV-DOC-RF-SHORT product_id=%q, want YYZY", shortResp.Data["product_id"])
	}
	v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-SHORT", "REV-DOC-RF-SHORT", 0, 10000, notesAfterShortPay, mu, notes)

	// Off-by-1-fen less (9.99), off-by-1-fen more (10.01), and large over (15.00) must all return 23000003 (not LS200008).
	for _, tc := range []struct {
		name  string
		bunch string
	}{
		{"minus-1-fen", `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"9.99"}]}`},
		{"plus-1-fen", `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.01"}]}`},
		{"over-15", `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"15.00"}]}`},
		{"confirm-minus-1-fen", `{"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-1","huifu_id":"` + merchantB + `","div_amt":"9.99"}]}`},
		{"confirm-plus-1-fen", `{"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-1","huifu_id":"` + merchantB + `","div_amt":"10.01"}]}`},
		{"combined-double-count-20", `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-1","huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`},
		{"combined-short-9", `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"5.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-1","huifu_id":"` + merchantB + `","div_amt":"4.00"}]}`},
	} {
		res := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       "REV-DOC-RF-SHORT",
			"org_req_date":     reqDate,
			"org_req_seq_id":   "REV-DOC-SHORT",
			"ord_amt":          "10.00",
			"notify_url":       srv.URL,
			"acct_split_bunch": tc.bunch,
		})
		assertDataCode(t, app, res, "23000003")
		if stringValue(res.Data["product_id"]) != "YYZY" {
			t.Fatalf("%s product_id=%q, want YYZY", tc.name, res.Data["product_id"])
		}
		v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-SHORT", "REV-DOC-RF-SHORT", 0, 10000, notesAfterShortPay, mu, notes)
	}

	// Shape/type errors must remain LS200008 (distinct from 23000003).
	for _, badShape := range []any{
		`not-json`,
		`{}`,
		`{"acct_infos":[]}`,
		`{"confirm_acct_infos":[]}`,
		`{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"0.00"}]}`,
		`{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.0"}]}`,
		`{"acct_infos":[{"div_amt":"10.00"}]}`,
		`{"confirm_acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
		map[string]any{"acct_infos": []any{map[string]any{"huifu_id": merchantB, "div_amt": "10.00"}}},
	} {
		res := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       "REV-DOC-RF-SHORT",
			"org_req_date":     reqDate,
			"org_req_seq_id":   "REV-DOC-SHORT",
			"ord_amt":          "10.00",
			"notify_url":       srv.URL,
			"acct_split_bunch": badShape,
		})
		assertDataCode(t, app, res, "LS200008")
		v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-SHORT", "REV-DOC-RF-SHORT", 0, 10000, notesAfterShortPay, mu, notes)
	}

	// Retrying SAME req_seq_id "REV-DOC-RF-SHORT" with corrected exact 10.00 split to B must now succeed and settle!
	shortFixed := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-RF-SHORT",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-SHORT",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, shortFixed, "00000100")
	if stringValue(shortFixed.Data["product_id"]) != "YYZY" {
		t.Fatalf("shortFixed product_id=%q, want YYZY", shortFixed.Data["product_id"])
	}
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": shortFixed.Data["hf_seq_id"]})
	shortQS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": shortFixed.Data["hf_seq_id"]})
	if stringValue(shortQS.Data["trans_stat"]) != "S" {
		t.Fatalf("shortQS trans_stat=%v, want S", shortQS.Data["trans_stat"])
	}

	// Immediate payment (delay_acct_flag=N/default) CANNOT have delayed-transaction confirm_acct_infos,
	// even when create-time split exists and sum equals ord_amt (both mixed and pure confirm -> 23000004/F, zero side effects).
	mu.Lock()
	notesBeforeImmConfirm := len(*notes)
	mu.Unlock()
	combinedImmReject := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-COMBINED-IMM-REJ",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-SHORT",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"6.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-001","huifu_id":"` + merchantB + `","div_amt":"4.00"}]}`,
	})
	assertDataCode(t, app, combinedImmReject, "23000004")
	if stringValue(combinedImmReject.Data["trans_stat"]) != "F" || stringValue(combinedImmReject.Data["product_id"]) != "YYZY" {
		t.Fatalf("combinedImmReject mismatch: %+v", combinedImmReject.Data)
	}
	v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-SHORT", "V14-RF-COMBINED-IMM-REJ", 1000, 9000, notesBeforeImmConfirm, mu, notes)

	pureImmConfirmReject := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-PURE-CFM-IMM-REJ",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-SHORT",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"NEVER-CREATED-001","huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, pureImmConfirmReject, "23000004")
	if stringValue(pureImmConfirmReject.Data["trans_stat"]) != "F" || stringValue(pureImmConfirmReject.Data["product_id"]) != "YYZY" {
		t.Fatalf("pureImmConfirmReject mismatch: %+v", pureImmConfirmReject.Data)
	}
	v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-SHORT", "V14-RF-PURE-CFM-IMM-REJ", 1000, 9000, notesBeforeImmConfirm, mu, notes)

	// Duplicate receiver rows [B: 3.50, B: 6.50] == 10.00 succeeds!
	dupRowsOK := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-DUP-B-OK",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-SHORT",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"3.50"},{"huifu_id":"` + merchantB + `","div_amt":"6.50"}]}`,
	})
	assertDataCode(t, app, dupRowsOK, "00000100")

	// --- 2. Exact Sol repro 2: REV-DOC-RF-OTHER (original splits only to B, refund gives 10.00 to C -> 23000004) ---
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-OTHER",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "v14 other receiver repro",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"30.00"}]}`,
	})
	mu.Lock()
	notesAfterOtherPay := len(*notes)
	mu.Unlock()

	otherResp := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-RF-OTHER",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-OTHER",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, otherResp, "23000004")
	if stringValue(otherResp.Data["trans_stat"]) != "F" {
		t.Fatalf("REV-DOC-RF-OTHER trans_stat=%v, want F", otherResp.Data["trans_stat"])
	}
	if !strings.Contains(stringValue(otherResp.Data["resp_desc"]), "分账串信息与原交易不匹配") {
		t.Fatalf("REV-DOC-RF-OTHER resp_desc=%q", otherResp.Data["resp_desc"])
	}
	if stringValue(otherResp.Data["product_id"]) != "YYZY" {
		t.Fatalf("REV-DOC-RF-OTHER product_id=%q, want YYZY", otherResp.Data["product_id"])
	}
	v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-OTHER", "REV-DOC-RF-OTHER", 0, 10000, notesAfterOtherPay, mu, notes)

	// Mixed valid+invalid receiver [B: 6.00, C: 4.00] on B-only payment -> 23000004
	mixedOther := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-RF-OTHER",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-OTHER",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"6.00"},{"huifu_id":"` + merchantC + `","div_amt":"4.00"}]}`,
	})
	assertDataCode(t, app, mixedOther, "23000004")
	v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-OTHER", "REV-DOC-RF-OTHER", 0, 10000, notesAfterOtherPay, mu, notes)

	// Cross-order isolation for SAME merchant A: another payment has C, must NOT allow REV-DOC-OTHER (which only has B) to refund C!
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-PAY-ONLY-C",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "same merchant C-only split",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"30.00"}]}`,
	})
	mu.Lock()
	notesAfterCPay := len(*notes)
	mu.Unlock()

	borrowFromOtherOrder := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-RF-OTHER",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-OTHER",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, borrowFromOtherOrder, "23000004")
	v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "REV-DOC-OTHER", "REV-DOC-RF-OTHER", 0, 10000, notesAfterCPay, mu, notes)

	// And C-only payment cannot borrow B from REV-DOC-OTHER
	borrowBOnCOrder := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-BORROW-B",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-ONLY-C",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, borrowBOnCOrder, "23000004")
	v14AssertZeroRefundSideEffects(t, app, merchantA, reqDate, "V14-PAY-ONLY-C", "V14-RF-BORROW-B", 0, 10000, notesAfterCPay, mu, notes)

	// Retrying SAME req_seq_id "REV-DOC-RF-OTHER" with corrected B 10.00 succeeds and settles!
	otherFixed := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "REV-DOC-RF-OTHER",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "REV-DOC-OTHER",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, otherFixed, "00000100")
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": otherFixed.Data["hf_seq_id"]})
	otherQS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": otherFixed.Data["hf_seq_id"]})
	if stringValue(otherQS.Data["trans_stat"]) != "S" {
		t.Fatalf("otherQS trans_stat=%v, want S", otherQS.Data["trans_stat"])
	}

	// --- 3. Two-recipient original payment (reversed order & partial amounts) + Percentage-split original payment ---
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-PAY-BC",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "two receivers B+C",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"40.00"},{"huifu_id":"` + merchantC + `","div_amt":"60.00"}]}`,
	})
	rfBCReversed := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-BC-REV",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-BC",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"4.00"},{"huifu_id":"` + merchantB + `","div_amt":"6.00"}]}`,
	})
	assertDataCode(t, app, rfBCReversed, "00000100")
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": rfBCReversed.Data["hf_seq_id"]})
	rfBCQS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{"huifu_id": merchantA, "org_hf_seq_id": rfBCReversed.Data["hf_seq_id"]})
	if stringValue(rfBCQS.Data["trans_stat"]) != "S" {
		t.Fatalf("rfBCQS trans_stat=%v, want S", rfBCQS.Data["trans_stat"])
	}

	// Percentage-split original payment (percentage_flag=Y, percentage_div without div_amt)
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-PAY-PCT",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "percentage split",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"percentage_flag":"Y","acct_infos":[{"huifu_id":"` + merchantB + `","percentage_div":"30.00"},{"huifu_id":"` + merchantC + `","percentage_div":"70.00"}]}`,
	})
	rfPctOK := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-PCT-OK",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-PCT",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"3.00"},{"huifu_id":"` + merchantC + `","div_amt":"7.00"}]}`,
	})
	assertDataCode(t, app, rfPctOK, "00000100")
	rfPctBad := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-PCT-BAD",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-PCT",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantD + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, rfPctBad, "23000004")

	// --- 4. Non-split immediate payment & delayed payment confirm_acct_infos boundary ---
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":   merchantA,
		"req_date":   reqDate,
		"req_seq_id": "V14-PAY-PLAIN",
		"trade_type": "A_NATIVE",
		"trans_amt":  "100.00",
		"goods_desc": "plain immediate payment",
		"notify_url": srv.URL,
	})
	plainSplitReject := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-PLAIN-SPLIT",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-PLAIN",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, plainSplitReject, "23000004")
	plainConfirmReject := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-PLAIN-CFM",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-PLAIN",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-9","huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, plainConfirmReject, "23000004")
	// Regular non-split refund on plain payment still works cleanly
	plainOK := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":       merchantA,
		"req_date":       reqDate,
		"req_seq_id":     "V14-RF-PLAIN-OK",
		"org_req_date":   reqDate,
		"org_req_seq_id": "V14-PAY-PLAIN",
		"ord_amt":        "10.00",
		"notify_url":     srv.URL,
	})
	assertDataCode(t, app, plainOK, "00000100")
	if _, hasSplit := plainOK.Data["acct_split_bunch"]; hasSplit {
		t.Fatalf("non-split refund must not fabricate acct_split_bunch: %+v", plainOK.Data)
	}

	// Delayed payment WITHOUT create-time split: confirm_acct_infos with exact sum allowed (no fabricated confirm API), short sum rejected 23000003, non-confirm acct_infos rejected 23000004.
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":        merchantA,
		"req_date":        reqDate,
		"req_seq_id":      "V14-PAY-DELAY-NOSPLIT",
		"trade_type":      "A_NATIVE",
		"trans_amt":       "100.00",
		"goods_desc":      "delay without create-time split",
		"delay_acct_flag": "Y",
	})
	delayConfirmShort := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-DELAY-CFM-SHORT",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-DELAY-NOSPLIT",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-D1","huifu_id":"` + merchantB + `","div_amt":"7.00"}]}`,
	})
	assertDataCode(t, app, delayConfirmShort, "23000003")
	delayAcctInfosReject := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-DELAY-ACCT-BAD",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-DELAY-NOSPLIT",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, delayAcctInfosReject, "23000004")
	delayConfirmOK := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-DELAY-CFM-OK",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-DELAY-NOSPLIT",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-D1","huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, delayConfirmOK, "00000100")

	// Delayed payment WITH create-time split [B]: confirm_acct_infos checked against B
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-PAY-DELAY-SPLITB",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "delay with create-time split B",
		"delay_acct_flag":  "Y",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"30.00"}]}`,
	})
	delayConfirmBadC := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-DELAY-SPLITB-C",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-DELAY-SPLITB",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-D2","huifu_id":"` + merchantC + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, delayConfirmBadC, "23000004")
	delayConfirmGoodB := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-DELAY-SPLITB-B",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-DELAY-SPLITB",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-D2","huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, delayConfirmGoodB, "00000100")

	// Combined acct_infos (6.00) + confirm_acct_infos (4.00) == 10.00 positive integer-fen sum test
	// belongs on a delayed payment (delay_acct_flag="Y") with create-time split B; local sandbox does not implement
	// delaytrans/confirm, so confirm_hf_seq_id ownership remains a real-integration boundary.
	delayCombinedOK := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-RF-DELAY-COMBINED-OK",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-PAY-DELAY-SPLITB",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"6.00"}],"confirm_acct_infos":[{"confirm_hf_seq_id":"CFM-D3","huifu_id":"` + merchantB + `","div_amt":"4.00"}]}`,
	})
	assertDataCode(t, app, delayCombinedOK, "00000100")
}

func TestV14Item3AggregationRefundProductIDAndSignature(t *testing.T) {
	// 1. Synthetic profile (creds.ProductID == "") allows verifying multiple distinct product_id values dynamically (never hardcoded to YYZY).
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	merchantC := "6666000100000003"
	reqDate := "20261118"

	for _, prod := range []string{"YYZY", "SPIN", "MYPAY", "CUSTOM_PROD_42"} {
		paySeq := "V14-PROD-PAY-" + prod
		v14CreatePaidAggWithProduct(t, app, gw, prod, map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       paySeq,
			"trade_type":       "A_NATIVE",
			"trans_amt":        "100.00",
			"goods_desc":       "product id check " + prod,
			"notify_url":       srv.URL,
			"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"50.00"}]}`,
		})

		// Ordinary non-split refund
		ordReq := map[string]any{
			"huifu_id":       merchantA,
			"req_date":       reqDate,
			"req_seq_id":     "V14-PROD-RF-PLAIN-" + prod,
			"org_req_date":   reqDate,
			"org_req_seq_id": paySeq,
			"ord_amt":        "20.00",
			"notify_url":     srv.URL,
		}
		rAcc := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, ordReq)
		assertDataCode(t, app, rAcc, "00000100")
		if got := stringValue(rAcc.Data["product_id"]); got != prod {
			t.Fatalf("plain accept product_id=%q, want %q", got, prod)
		}
		// Replay while P
		rReplayP := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, ordReq)
		assertDataCode(t, app, rReplayP, "00000100")
		if got := stringValue(rReplayP.Data["product_id"]); got != prod {
			t.Fatalf("plain replay-P product_id=%q, want %q", got, prod)
		}
		// Query P -> S (scanpay/refundquery follows its own contract without fabricating extra product_id)
		rqP := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", prod, map[string]any{
			"huifu_id": merchantA, "org_hf_seq_id": rAcc.Data["hf_seq_id"],
		})
		assertDataCode(t, app, rqP, "00000000")
		if _, has := rqP.Data["product_id"]; has {
			t.Fatalf("aggregation refundquery should not invent product_id outside its own contract: %+v", rqP.Data)
		}
		rqS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", prod, map[string]any{
			"huifu_id": merchantA, "org_hf_seq_id": rAcc.Data["hf_seq_id"],
		})
		assertDataCode(t, app, rqS, "00000000")
		if stringValue(rqS.Data["trans_stat"]) != "S" {
			t.Fatalf("rqS state=%v, want S", rqS.Data["trans_stat"])
		}
		// Replay after S
		rReplayS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, ordReq)
		assertDataCode(t, app, rReplayS, "00000100")
		if got := stringValue(rReplayS.Data["product_id"]); got != prod || stringValue(rReplayS.Data["trans_stat"]) != "S" {
			t.Fatalf("plain replay-S product_id=%q trans_stat=%q, want %q/S", got, rReplayS.Data["trans_stat"], prod)
		}

		// Split refund
		splitReq := map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       "V14-PROD-RF-SPLIT-" + prod,
			"org_req_date":     reqDate,
			"org_req_seq_id":   paySeq,
			"ord_amt":          "10.00",
			"notify_url":       srv.URL,
			"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
		}
		rsAcc := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, splitReq)
		assertDataCode(t, app, rsAcc, "00000100")
		if got := stringValue(rsAcc.Data["product_id"]); got != prod {
			t.Fatalf("split accept product_id=%q, want %q", got, prod)
		}
		rsReplay := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, splitReq)
		if got := stringValue(rsReplay.Data["product_id"]); got != prod {
			t.Fatalf("split replay product_id=%q, want %q", got, prod)
		}

		// Business rejections (23000003 split sum, 23000004 receiver mismatch, 23000003 over refundable balance) all echo product_id
		rejShort := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, map[string]any{
			"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": "V14-PROD-REJ-SHORT-" + prod,
			"org_req_date": reqDate, "org_req_seq_id": paySeq, "ord_amt": "10.00",
			"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"7.00"}]}`,
		})
		assertDataCode(t, app, rejShort, "23000003")
		if got := stringValue(rejShort.Data["product_id"]); got != prod {
			t.Fatalf("rejShort product_id=%q, want %q", got, prod)
		}
		rejOther := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, map[string]any{
			"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": "V14-PROD-REJ-OTHER-" + prod,
			"org_req_date": reqDate, "org_req_seq_id": paySeq, "ord_amt": "10.00",
			"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"10.00"}]}`,
		})
		assertDataCode(t, app, rejOther, "23000004")
		if got := stringValue(rejOther.Data["product_id"]); got != prod {
			t.Fatalf("rejOther product_id=%q, want %q", got, prod)
		}
		rejOver := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", prod, map[string]any{
			"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": "V14-PROD-REJ-OVER-" + prod,
			"org_req_date": reqDate, "org_req_seq_id": paySeq, "ord_amt": "95.00",
		})
		assertDataCode(t, app, rejOver, "23000003")
		if got := stringValue(rejOver.Data["product_id"]); got != prod {
			t.Fatalf("rejOver product_id=%q, want %q", got, prod)
		}

		// Verify async notification echoed same product_id
		mu.Lock()
		foundNotify := false
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == "V14-PROD-RF-PLAIN-"+prod {
				if got := stringValue(n["product_id"]); got != prod {
					mu.Unlock()
					t.Fatalf("notify product_id=%q, want %q", got, prod)
				}
				foundNotify = true
			}
		}
		mu.Unlock()
		if !foundNotify {
			t.Fatalf("missing notify for V14-PROD-RF-PLAIN-%s", prod)
		}
	}

	// Verify final-state.json preserves distinct per-refund product_id
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	rawFinal, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(rawFinal, &state); err != nil {
		t.Fatal(err)
	}
	refundsMap, _ := state["refunds"].(map[string]any)
	for _, prod := range []string{"YYZY", "SPIN", "MYPAY", "CUSTOM_PROD_42"} {
		key := paymentTupleKey("aggregation", merchantA, reqDate, "V14-PROD-RF-PLAIN-"+prod)
		rec, _ := refundsMap[key].(map[string]any)
		if rec == nil || stringValue(rec["product_id"]) != prod {
			t.Fatalf("ledger %s product_id=%v, want %s", key, rec, prod)
		}
	}
}

func TestV14ConcurrentSplitRefundValidationAndReplay(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	merchantC := "6666000100000003"
	merchantD := "6666000100000004"
	reqDate := "20261118"

	v14CreatePaidAggWithProduct(t, app, gw, "SPIN", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-CONC-PAY",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "30.00",
		"goods_desc":       "concurrent split refund",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"20.00"},{"huifu_id":"` + merchantC + `","div_amt":"10.00"}]}`,
	})

	// Pre-accept one 10.00 refund to test concurrent replay alongside concurrent competing refunds & rejects
	replayReq := map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V14-CONC-REPLAY",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V14-CONC-PAY",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"6.00"},{"huifu_id":"` + merchantC + `","div_amt":"4.00"}]}`,
	}
	first := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SPIN", replayReq)
	assertDataCode(t, app, first, "00000100")
	wantHF := stringValue(first.Data["hf_seq_id"])

	// Remaining refundable budget is 20.00 -> launch 6 distinct valid 10.00 split refunds (exactly 2 must win!),
	// plus 6 short-split (23000003), 6 bad-receiver-D (23000004), and 6 replays of V14-CONC-REPLAY.
	var wg sync.WaitGroup
	var mu sync.Mutex
	validAccepted := 0
	validOver := 0
	shortRejected := 0
	otherRejected := 0
	replayOK := 0
	var errs []string

	for i := 0; i < 6; i++ {
		idx := i
		// Competing valid 10.00 split refund
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SPIN", map[string]any{
				"huifu_id":         merchantA,
				"req_date":         reqDate,
				"req_seq_id":       fmt.Sprintf("V14-CONC-VALID-%d", idx),
				"org_req_date":     reqDate,
				"org_req_seq_id":   "V14-CONC-PAY",
				"ord_amt":          "10.00",
				"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantC + `","div_amt":"3.00"},{"huifu_id":"` + merchantB + `","div_amt":"7.00"}]}`,
			})
			mu.Lock()
			defer mu.Unlock()
			if stringValue(r.Data["product_id"]) != "SPIN" {
				errs = append(errs, fmt.Sprintf("valid-%d product_id=%v", idx, r.Data["product_id"]))
			}
			switch stringValue(r.Data["resp_code"]) {
			case "00000100":
				validAccepted++
			case "23000003":
				validOver++
			default:
				errs = append(errs, fmt.Sprintf("valid-%d unexpected code %v", idx, r.Data["resp_code"]))
			}
		}()

		// Concurrent short split -> must always be 23000003
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SPIN", map[string]any{
				"huifu_id":         merchantA,
				"req_date":         reqDate,
				"req_seq_id":       fmt.Sprintf("V14-CONC-SHORT-%d", idx),
				"org_req_date":     reqDate,
				"org_req_seq_id":   "V14-CONC-PAY",
				"ord_amt":          "10.00",
				"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"9.99"}]}`,
			})
			mu.Lock()
			defer mu.Unlock()
			if stringValue(r.Data["resp_code"]) == "23000003" && stringValue(r.Data["product_id"]) == "SPIN" {
				shortRejected++
			} else {
				errs = append(errs, fmt.Sprintf("short-%d unexpected %+v", idx, r.Data))
			}
		}()

		// Concurrent invalid receiver D -> must always be 23000004
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SPIN", map[string]any{
				"huifu_id":         merchantA,
				"req_date":         reqDate,
				"req_seq_id":       fmt.Sprintf("V14-CONC-OTHER-%d", idx),
				"org_req_date":     reqDate,
				"org_req_seq_id":   "V14-CONC-PAY",
				"ord_amt":          "10.00",
				"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantD + `","div_amt":"10.00"}]}`,
			})
			mu.Lock()
			defer mu.Unlock()
			if stringValue(r.Data["resp_code"]) == "23000004" && stringValue(r.Data["product_id"]) == "SPIN" {
				otherRejected++
			} else {
				errs = append(errs, fmt.Sprintf("other-%d unexpected %+v", idx, r.Data))
			}
		}()

		// Concurrent replay of pre-accepted refund
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SPIN", replayReq)
			mu.Lock()
			defer mu.Unlock()
			if stringValue(r.Data["resp_code"]) == "00000100" && stringValue(r.Data["hf_seq_id"]) == wantHF && stringValue(r.Data["product_id"]) == "SPIN" {
				replayOK++
			} else {
				errs = append(errs, fmt.Sprintf("replay-%d drift: %+v", idx, r.Data))
			}
		}()
	}
	wg.Wait()

	if len(errs) > 0 {
		t.Fatalf("concurrent errors: %v", errs)
	}
	if validAccepted != 2 || validOver != 4 || shortRejected != 6 || otherRejected != 6 || replayOK != 6 {
		t.Fatalf("counts: validAccepted=%d validOver=%d short=%d other=%d replay=%d, want 2/4/6/6/6",
			validAccepted, validOver, shortRejected, otherRejected, replayOK)
	}

	// Verify ledger has exactly 3 refunds totaling 3000 fen, and zero rejected records
	app.mu.Lock()
	pay := app.lookupPaymentByTupleLocked("aggregation", merchantA, reqDate, "V14-CONC-PAY")
	pending := app.pendingRefundFenLocked(pay)
	avail := app.availableRefundFenLocked(pay)
	totalStored := len(app.allRefundsLocked())
	app.mu.Unlock()
	if totalStored != 3 || pending != 3000 || avail != 0 {
		t.Fatalf("ledger after concurrent run: stored=%d pending=%d avail=%d, want 3/3000/0", totalStored, pending, avail)
	}
}

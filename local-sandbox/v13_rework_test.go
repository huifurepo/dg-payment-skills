package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"testing"
	"time"
)

func v13PostAdmin(t *testing.T, app *App, control http.Handler, path string, body map[string]any) (int, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, bytes.NewReader(raw))
	req.Host = "127.0.0.1"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+app.adminToken)
	req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	rec := httptest.NewRecorder()
	control.ServeHTTP(rec, req)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("admin %s status=%d non-json body=%q: %v", path, rec.Code, rec.Body.String(), err)
	}
	return rec.Code, out
}

func v13StartNotifyReceiver(t *testing.T, app *App) (*httptest.Server, *sync.Mutex, *[]map[string]any, *[]string) {
	t.Helper()
	var mu sync.Mutex
	var parsed []map[string]any
	var raws []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vals, err := url.ParseQuery(string(body))
		if err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		respData := vals.Get("resp_data")
		sign := vals.Get("sign")
		if err := verifyRaw(respData, sign, app.creds.GatewayPublic); err != nil {
			http.Error(w, "bad sig: "+err.Error(), http.StatusBadRequest)
			return
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(respData), &obj); err != nil {
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		mu.Lock()
		parsed = append(parsed, obj)
		raws = append(raws, respData)
		mu.Unlock()
		ack := "RECV_ORD_ID_" + stringValue(obj["req_seq_id"])
		if _, isKAC := obj["msg_type"]; isKAC {
			sum := sha256.Sum256([]byte(respData))
			ack = "RECV_ORD_ID_" + hex.EncodeToString(sum[:])
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(ack))
	}))
	t.Cleanup(srv.Close)
	return srv, &mu, &parsed, &raws
}

func v13CreatePaidAgg(t *testing.T, app *App, gw http.Handler, data map[string]any) map[string]any {
	t.Helper()
	c1 := postGateway(t, app, gw, "/v4/trade/payment/create", data)
	assertDataCode(t, app, c1, "00000100")
	c2 := postGateway(t, app, gw, "/v4/trade/payment/create", data)
	assertDataCode(t, app, c2, "00000000")
	qReq := map[string]any{
		"huifu_id":   data["huifu_id"],
		"req_date":   data["req_date"],
		"req_seq_id": data["req_seq_id"],
	}
	if stringValue(c1.Data["trans_stat"]) != "S" {
		q1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", qReq)
		assertDataCode(t, app, q1, "00000000")
		if stringValue(q1.Data["trans_stat"]) != "P" {
			t.Fatalf("expected P on first query, got %+v", q1.Data)
		}
	}
	q2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", qReq)
	assertDataCode(t, app, q2, "00000000")
	if stringValue(q2.Data["trans_stat"]) != "S" {
		t.Fatalf("expected S on second query, got %+v", q2.Data)
	}
	return q2.Data
}

func TestV13Item1AggregationSplitRefund(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)

	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	merchantC := "6666000100000003"
	reqDate := "20261118"

	// 1. Original Astra repro: 100.00 payment splitting 30.00 to B, refund 10.00 explicitly to B.
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V13-SPLIT-PAY-1",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "split refund test",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"30.00"}]}`,
	})

	rf1Req := map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V13-SPLIT-RF-1",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V13-SPLIT-PAY-1",
		"ord_amt":          "10.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00","acct_id":"F00000002"}]}`,
	}
	rf1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", rf1Req)
	assertDataCode(t, app, rf1, "00000100")

	assertSplitString := func(stage string, raw any, wantPairs [][2]string, wantAcct0 string, wantFee string) {
		t.Helper()
		str, ok := raw.(string)
		if !ok || str == "" {
			t.Fatalf("%s acct_split_bunch want String(JSON), got %T %v", stage, raw, raw)
		}
		obj, err := parseJSONStringObject(str)
		if err != nil {
			t.Fatalf("%s decode acct_split_bunch: %v", stage, err)
		}
		if wantFee != "" && stringValue(obj["fee_amount"]) != wantFee {
			t.Fatalf("%s acct_split_bunch.fee_amount = %q, want %q", stage, obj["fee_amount"], wantFee)
		}
		infos, ok := obj["acct_infos"].([]any)
		if !ok || len(infos) != len(wantPairs) {
			t.Fatalf("%s acct_infos len mismatch: %+v", stage, obj)
		}
		for i, want := range wantPairs {
			row, _ := infos[i].(map[string]any)
			if stringValue(row["huifu_id"]) != want[0] || stringValue(row["div_amt"]) != want[1] {
				t.Fatalf("%s acct_infos[%d] = %+v, want %v", stage, i, row, want)
			}
			if i == 0 && wantAcct0 != "" && stringValue(row["acct_id"]) != wantAcct0 {
				t.Fatalf("%s acct_infos[0].acct_id = %q, want %q", stage, row["acct_id"], wantAcct0)
			}
		}
	}

	assertSplitString("rf1-accept", rf1.Data["acct_split_bunch"], [][2]string{{merchantB, "10.00"}}, "F00000002", "0.02")

	// Replay before settlement
	rf1ReplayP := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", rf1Req)
	assertDataCode(t, app, rf1ReplayP, "00000100")
	assertSplitString("rf1-replay-P", rf1ReplayP.Data["acct_split_bunch"], [][2]string{{merchantB, "10.00"}}, "F00000002", "0.02")

	// Query P and S
	rf1QP := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-SPLIT-RF-1",
	})
	assertDataCode(t, app, rf1QP, "00000000")
	if stringValue(rf1QP.Data["trans_stat"]) != "P" {
		t.Fatalf("rf1QP state=%v", rf1QP.Data["trans_stat"])
	}
	assertSplitString("rf1-query-P", rf1QP.Data["acct_split_bunch"], [][2]string{{merchantB, "10.00"}}, "F00000002", "")

	rf1QS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-SPLIT-RF-1",
	})
	assertDataCode(t, app, rf1QS, "00000000")
	if stringValue(rf1QS.Data["trans_stat"]) != "S" {
		t.Fatalf("rf1QS state=%v", rf1QS.Data["trans_stat"])
	}
	assertSplitString("rf1-query-S", rf1QS.Data["acct_split_bunch"], [][2]string{{merchantB, "10.00"}}, "F00000002", "")

	// Replay after settlement
	rf1ReplayS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", rf1Req)
	assertDataCode(t, app, rf1ReplayS, "00000100")
	assertSplitString("rf1-replay-S", rf1ReplayS.Data["acct_split_bunch"], [][2]string{{merchantB, "10.00"}}, "F00000002", "0.02")

	// 2. Mismatched recipient C on B-only payment must be rejected with 23000004 and zero side effects.
	rfMismatch := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V13-SPLIT-RF-MISMATCH-C",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V13-SPLIT-PAY-1",
		"ord_amt":          "20.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"15.00"},{"huifu_id":"` + merchantC + `","div_amt":"5.00"}]}`,
	})
	assertDataCode(t, app, rfMismatch, "23000004")
	if stringValue(rfMismatch.Data["product_id"]) != firstNonEmpty(app.creds.ProductID, "MYPAY") {
		t.Fatalf("rfMismatch product_id=%q, want %q", rfMismatch.Data["product_id"], firstNonEmpty(app.creds.ProductID, "MYPAY"))
	}
	app.mu.Lock()
	if app.lookupRefundByTupleLocked("aggregation", merchantA, reqDate, "V13-SPLIT-RF-MISMATCH-C") != nil {
		app.mu.Unlock()
		t.Fatalf("mismatched split refund must not store refund record")
	}
	app.mu.Unlock()

	// Valid two-recipient original payment (B + C) -> multi-recipient refund succeeds cleanly.
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V13-SPLIT-PAY-BC",
		"trade_type":       "A_NATIVE",
		"trans_amt":        "100.00",
		"goods_desc":       "two-recipient split refund test",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"30.00"},{"huifu_id":"` + merchantC + `","div_amt":"20.00"}]}`,
	})
	rf2Req := map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V13-SPLIT-RF-2",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V13-SPLIT-PAY-BC",
		"ord_amt":          "20.00",
		"notify_url":       srv.URL,
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"15.00"},{"huifu_id":"` + merchantC + `","div_amt":"5.00"}]}`,
	}
	rf2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", rf2Req)
	assertDataCode(t, app, rf2, "00000100")
	if stringValue(rf2.Data["product_id"]) != firstNonEmpty(app.creds.ProductID, "MYPAY") {
		t.Fatalf("rf2 product_id=%q, want %q", rf2.Data["product_id"], firstNonEmpty(app.creds.ProductID, "MYPAY"))
	}
	assertSplitString("rf2-accept", rf2.Data["acct_split_bunch"], [][2]string{{merchantB, "15.00"}, {merchantC, "5.00"}}, "", "0.04")
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-SPLIT-RF-2"})
	rf2QS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-SPLIT-RF-2"})
	assertSplitString("rf2-query-S", rf2QS.Data["acct_split_bunch"], [][2]string{{merchantB, "15.00"}, {merchantC, "5.00"}}, "", "")

	// Re-check RF-1 wasn't mutated by RF-2
	rf1ReCheck := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-SPLIT-RF-1"})
	assertSplitString("rf1-after-rf2", rf1ReCheck.Data["acct_split_bunch"], [][2]string{{merchantB, "10.00"}}, "F00000002", "")

	// 3. Non-split refund control: must NOT fabricate acct_infos for merchantA!
	rf3 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id":       merchantA,
		"req_date":       reqDate,
		"req_seq_id":     "V13-NOSPLIT-RF-3",
		"org_req_date":   reqDate,
		"org_req_seq_id": "V13-SPLIT-PAY-1",
		"ord_amt":        "10.00",
		"notify_url":     srv.URL,
	})
	assertDataCode(t, app, rf3, "00000100")
	if _, exists := rf3.Data["acct_split_bunch"]; exists {
		t.Fatalf("non-split 1.6.0 refund accept must not fabricate acct_split_bunch, got %v", rf3.Data["acct_split_bunch"])
	}
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-NOSPLIT-RF-3"})
	rf3QS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-NOSPLIT-RF-3"})
	if _, exists := rf3QS.Data["acct_split_bunch"]; exists {
		t.Fatalf("non-split 1.6.0 refund query must not fabricate acct_split_bunch, got %v", rf3QS.Data["acct_split_bunch"])
	}

	// Verify async refund notifications: Object type, exact recipients, non-split has fee_amt only without fabricated acct_infos
	mu.Lock()
	notifiesBySeq := map[string]map[string]any{}
	for _, n := range *notes {
		notifiesBySeq[stringValue(n["req_seq_id"])] = n
	}
	mu.Unlock()
	n1 := notifiesBySeq["V13-SPLIT-RF-1"]
	if n1 == nil {
		t.Fatalf("missing notify for V13-SPLIT-RF-1")
	}
	n1Split, ok := n1["acct_split_bunch"].(map[string]any)
	if !ok {
		t.Fatalf("V13-SPLIT-RF-1 notify acct_split_bunch want Object, got %T %v", n1["acct_split_bunch"], n1["acct_split_bunch"])
	}
	n1Infos, _ := n1Split["acct_infos"].([]any)
	if len(n1Infos) != 1 || stringValue(n1Infos[0].(map[string]any)["huifu_id"]) != merchantB || stringValue(n1Infos[0].(map[string]any)["div_amt"]) != "10.00" || stringValue(n1Infos[0].(map[string]any)["acct_id"]) != "F00000002" {
		t.Fatalf("V13-SPLIT-RF-1 notify acct_infos mismatch: %+v", n1Split)
	}
	if stringValue(n1Split["fee_amt"]) != "0.02" {
		t.Fatalf("V13-SPLIT-RF-1 notify fee_amt=%v, want 0.02", n1Split["fee_amt"])
	}

	n2 := notifiesBySeq["V13-SPLIT-RF-2"]
	n2Split, ok := n2["acct_split_bunch"].(map[string]any)
	if !ok {
		t.Fatalf("V13-SPLIT-RF-2 notify acct_split_bunch want Object, got %T", n2["acct_split_bunch"])
	}
	n2Infos, _ := n2Split["acct_infos"].([]any)
	if len(n2Infos) != 2 || stringValue(n2Infos[1].(map[string]any)["huifu_id"]) != merchantC || stringValue(n2Infos[1].(map[string]any)["div_amt"]) != "5.00" {
		t.Fatalf("V13-SPLIT-RF-2 notify acct_infos mismatch: %+v", n2Split)
	}

	n3 := notifiesBySeq["V13-NOSPLIT-RF-3"]
	n3Split, ok := n3["acct_split_bunch"].(map[string]any)
	if !ok {
		t.Fatalf("V13-NOSPLIT-RF-3 notify acct_split_bunch want Object, got %T", n3["acct_split_bunch"])
	}
	if _, hasInfos := n3Split["acct_infos"]; hasInfos {
		t.Fatalf("non-split notify must not fabricate acct_infos: %+v", n3Split)
	}
	if stringValue(n3Split["fee_amt"]) != "0.02" {
		t.Fatalf("non-split notify fee_amt=%v, want 0.02", n3Split["fee_amt"])
	}

	// 4. Invalid split refund requests must be rejected with zero ledger mutation, then same req_seq_id retries cleanly
	// Shape/type errors -> LS200008
	badShapeCases := []any{
		`not-json`,
		`{}`,
		`{"acct_infos":[]}`,
		`{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"0.00"}]}`,
		`{"acct_infos":[{"div_amt":"10.00"}]}`,                                                        // missing huifu_id
		map[string]any{"acct_infos": []any{map[string]any{"huifu_id": merchantB, "div_amt": "10.00"}}}, // raw object not string
	}
	for i, bad := range badShapeCases {
		res := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       "V13-BAD-SPLIT-RETRY",
			"org_req_date":     reqDate,
			"org_req_seq_id":   "V13-SPLIT-PAY-1",
			"ord_amt":          "10.00",
			"acct_split_bunch": bad,
		})
		assertDataCode(t, app, res, "LS200008")
		if i == 0 {
			app.mu.Lock()
			if app.lookupRefundByTupleLocked("aggregation", merchantA, reqDate, "V13-BAD-SPLIT-RETRY") != nil {
				app.mu.Unlock()
				t.Fatalf("rejected split refund must not store refund record")
			}
			app.mu.Unlock()
		}
	}
	// Amount sum != ord_amt -> 23000003 (zero side effects)
	for _, badSum := range []string{
		`{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"15.00"}]}`, // exceeds ord_amt 10.00
		`{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"5.00"}]}`,  // short of ord_amt 10.00
	} {
		res := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
			"huifu_id":         merchantA,
			"req_date":         reqDate,
			"req_seq_id":       "V13-BAD-SPLIT-RETRY",
			"org_req_date":     reqDate,
			"org_req_seq_id":   "V13-SPLIT-PAY-1",
			"ord_amt":          "10.00",
			"acct_split_bunch": badSum,
		})
		assertDataCode(t, app, res, "23000003")
	}
	// Now valid retry with same req_seq_id and exact sum == ord_amt succeeds
	retryOK := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id":         merchantA,
		"req_date":         reqDate,
		"req_seq_id":       "V13-BAD-SPLIT-RETRY",
		"org_req_date":     reqDate,
		"org_req_seq_id":   "V13-SPLIT-PAY-1",
		"ord_amt":          "10.00",
		"acct_split_bunch": `{"acct_infos":[{"huifu_id":"` + merchantB + `","div_amt":"10.00"}]}`,
	})
	assertDataCode(t, app, retryOK, "00000100")
	if stringValue(retryOK.Data["product_id"]) != firstNonEmpty(app.creds.ProductID, "MYPAY") {
		t.Fatalf("retryOK product_id=%q, want %q", retryOK.Data["product_id"], firstNonEmpty(app.creds.ProductID, "MYPAY"))
	}

	// 5. Concurrent reads/replays on RF-1 and RF-2 must not race or cross-contaminate
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if idx%2 == 0 {
				r := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", rf1Req)
				assertSplitString("conc-rf1", r.Data["acct_split_bunch"], [][2]string{{merchantB, "10.00"}}, "F00000002", "0.02")
			} else {
				r := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-SPLIT-RF-2"})
				assertSplitString("conc-rf2", r.Data["acct_split_bunch"], [][2]string{{merchantB, "15.00"}, {merchantC, "5.00"}}, "", "")
			}
		}(g)
	}
	wg.Wait()

	// 6. Report final-state.json preserves per-refund acct_split_bunch
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	rawFinal, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var finalState map[string]any
	if err := json.Unmarshal(rawFinal, &finalState); err != nil {
		t.Fatal(err)
	}
	refundsMap, _ := finalState["refunds"].(map[string]any)
	rf1Key := paymentTupleKey("aggregation", merchantA, reqDate, "V13-SPLIT-RF-1")
	rf1Rec, _ := refundsMap[rf1Key].(map[string]any)
	if rf1Rec == nil {
		t.Fatalf("missing %s in final-state.json", rf1Key)
	}
	rf1ReportSplit, _ := rf1Rec["acct_split_bunch"].(map[string]any)
	if rf1ReportSplit == nil {
		t.Fatalf("final-state.json missing acct_split_bunch for RF-1: %+v", rf1Rec)
	}
	rf3Key := paymentTupleKey("aggregation", merchantA, reqDate, "V13-NOSPLIT-RF-3")
	rf3Rec, _ := refundsMap[rf3Key].(map[string]any)
	if _, has := rf3Rec["acct_split_bunch"]; has {
		t.Fatalf("final-state.json non-split RF-3 should not have acct_split_bunch: %+v", rf3Rec)
	}
}

func TestV13Item2AggregationDelayAcctFlag(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)
	merchant := "6666000100000001"
	reqDate := "20261118"
	digits14 := regexp.MustCompile(`^\d{14}$`)

	// Invalid delay_acct_flag rejected with zero side effects
	for _, bad := range []any{"X", "y", 1, true} {
		res := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
			"huifu_id":        merchant,
			"req_date":        reqDate,
			"req_seq_id":      "V13-BAD-DELAY",
			"trade_type":      "A_NATIVE",
			"trans_amt":       "100.00",
			"goods_desc":      "bad delay",
			"delay_acct_flag": bad,
		})
		assertDataCode(t, app, res, "LS200008")
	}

	// Delayed orders: positive scan (A_NATIVE) + micropay (T_MICROPAY initial S, A_MICROPAY P->S, U_MICROPAY P->S)
	delayedCases := []struct {
		seq          string
		tradeType    string
		methodExpand string
		initS        bool
	}{
		{"V13-DELAY-ANATIVE", "A_NATIVE", "", false},
		{"V13-DELAY-TMICRO", "T_MICROPAY", `{"auth_code":"134567890123456789"}`, true},
		{"V13-DELAY-AMICRO", "A_MICROPAY", `{"auth_code":"284567890123456789"}`, false},
		{"V13-DELAY-UMICRO", "U_MICROPAY", `{"auth_code":"624567890123456789"}`, false},
	}
	for _, tc := range delayedCases {
		req := map[string]any{
			"huifu_id":        merchant,
			"req_date":        reqDate,
			"req_seq_id":      tc.seq,
			"trade_type":      tc.tradeType,
			"trans_amt":       "100.00",
			"goods_desc":      "delayed test",
			"delay_acct_flag": "Y",
			"notify_url":      srv.URL,
		}
		if tc.methodExpand != "" {
			req["method_expand"] = tc.methodExpand
		}
		if isAggregationMicropay(tc.tradeType) {
			req["terminal_device_data"] = `{"device_ip":"192.0.2.11","location":"+30.00/+120.00"}`
		}
		c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		if stringValue(c1.Data["delay_acct_flag"]) != "Y" {
			t.Fatalf("%s create delay_acct_flag=%v, want Y", tc.seq, c1.Data["delay_acct_flag"])
		}
		c2 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		if stringValue(c2.Data["delay_acct_flag"]) != "Y" {
			t.Fatalf("%s replay delay_acct_flag=%v, want Y", tc.seq, c2.Data["delay_acct_flag"])
		}
		qReq := map[string]any{"huifu_id": merchant, "req_date": reqDate, "req_seq_id": tc.seq}
		if !tc.initS {
			qp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", qReq)
			if stringValue(qp.Data["trans_stat"]) != "P" || stringValue(qp.Data["delay_acct_flag"]) != "Y" ||
				stringValue(qp.Data["fund_freeze_stat"]) != "FREEZE" || stringValue(qp.Data["unfreeze_amt"]) != "0.00" ||
				!digits14.MatchString(stringValue(qp.Data["freeze_time"])) || !digits14.MatchString(stringValue(qp.Data["unfreeze_time"])) {
				t.Fatalf("%s P query mismatch: %+v", tc.seq, qp.Data)
			}
		}
		qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", qReq)
		if stringValue(qs.Data["trans_stat"]) != "S" || stringValue(qs.Data["delay_acct_flag"]) != "Y" ||
			stringValue(qs.Data["fund_freeze_stat"]) != "FREEZE" || stringValue(qs.Data["unfreeze_amt"]) != "0.00" ||
			stringValue(qs.Data["unconfirm_amt"]) != "100.00" ||
			!digits14.MatchString(stringValue(qs.Data["freeze_time"])) || !digits14.MatchString(stringValue(qs.Data["unfreeze_time"])) {
			t.Fatalf("%s S query mismatch (must stay FREEZE with unfreeze_amt=0.00 before confirm): %+v", tc.seq, qs.Data)
		}
	}

	// Immediate controls: omitted -> default N, and explicit N
	for _, tc := range []struct {
		seq  string
		flag string
	}{
		{"V13-IMM-DEFAULT", ""},
		{"V13-IMM-EXPLICIT-N", "N"},
	} {
		req := map[string]any{
			"huifu_id":   merchant,
			"req_date":   reqDate,
			"req_seq_id": tc.seq,
			"trade_type": "A_NATIVE",
			"trans_amt":  "100.00",
			"goods_desc": "immediate control",
			"notify_url": srv.URL,
		}
		if tc.flag != "" {
			req["delay_acct_flag"] = tc.flag
		}
		c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		if stringValue(c1.Data["delay_acct_flag"]) != "N" {
			t.Fatalf("%s create delay_acct_flag=%v, want N", tc.seq, c1.Data["delay_acct_flag"])
		}
		qReq := map[string]any{"huifu_id": merchant, "req_date": reqDate, "req_seq_id": tc.seq}
		qp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", qReq)
		if stringValue(qp.Data["delay_acct_flag"]) != "N" || stringValue(qp.Data["fund_freeze_stat"]) != "FREEZE" || stringValue(qp.Data["unfreeze_amt"]) != "0.00" {
			t.Fatalf("%s P query mismatch: %+v", tc.seq, qp.Data)
		}
		qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", qReq)
		if stringValue(qs.Data["trans_stat"]) != "S" || stringValue(qs.Data["delay_acct_flag"]) != "N" ||
			stringValue(qs.Data["fund_freeze_stat"]) != "UNFREEZE" || stringValue(qs.Data["unfreeze_amt"]) != "100.00" {
			t.Fatalf("%s S query mismatch: %+v", tc.seq, qs.Data)
		}
	}

	// Check notifications
	mu.Lock()
	bySeq := map[string]map[string]any{}
	for _, n := range *notes {
		bySeq[stringValue(n["req_seq_id"])] = n
	}
	mu.Unlock()
	for _, tc := range delayedCases {
		n := bySeq[tc.seq]
		if n == nil || stringValue(n["is_delay_acct"]) != "1" || stringValue(n["fund_freeze_stat"]) != "FREEZE" {
			t.Fatalf("%s notify mismatch: %+v", tc.seq, n)
		}
	}
	for _, seq := range []string{"V13-IMM-DEFAULT", "V13-IMM-EXPLICIT-N"} {
		n := bySeq[seq]
		if n == nil || stringValue(n["is_delay_acct"]) != "0" {
			t.Fatalf("%s notify mismatch: %+v", seq, n)
		}
	}
}

func TestV13Item3AggregationRefundFeeConsistency(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)
	merchant := "6666000100000001"
	reqDate := "20261118"

	// 1. Ordinary 100.00 full refund -> orgFee=0.21, refund fee=0.21, total_ref_fee_amt=0.21
	payFull := v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-FEE-FULL",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "full fee", "notify_url": srv.URL,
	})
	pf, _ := parseJSONStringObject(stringValue(payFull["payment_fee"]))
	if stringValue(pf["fee_amount"]) != "0.21" {
		t.Fatalf("payment_fee=%+v, want 0.21", pf)
	}
	rfFull := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-FEE-FULL-RF",
		"org_req_date": reqDate, "org_req_seq_id": "V13-FEE-FULL", "ord_amt": "100.00", "notify_url": srv.URL,
	})
	if stringValue(rfFull.Data["fee_amount"]) != "0.21" {
		t.Fatalf("full refund accept fee_amount=%v, want 0.21", rfFull.Data["fee_amount"])
	}
	rfFullQP := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchant, "org_hf_seq_id": rfFull.Data["hf_seq_id"],
	})
	if stringValue(rfFullQP.Data["fee_amount"]) != "0.21" {
		t.Fatalf("full refund P query fee_amount=%v, want 0.21", rfFullQP.Data["fee_amount"])
	}
	rfFullQS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchant, "org_hf_seq_id": rfFull.Data["hf_seq_id"],
	})
	if stringValue(rfFullQS.Data["fee_amount"]) != "0.21" {
		t.Fatalf("full refund S query fee_amount=%v, want 0.21", rfFullQS.Data["fee_amount"])
	}
	// Repeat S query must not double-count
	rfFullQS2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchant, "org_hf_seq_id": rfFull.Data["hf_seq_id"],
	})
	if stringValue(rfFullQS2.Data["fee_amount"]) != "0.21" {
		t.Fatalf("full refund repeat S query fee_amount=%v, want 0.21", rfFullQS2.Data["fee_amount"])
	}

	// 2. Partial refunds (33.33 + 33.33 + 33.34 = 100.00) settled in REVERSE order (R3 -> R1 -> R2)
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-FEE-PART",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "partial reverse", "notify_url": srv.URL,
	})
	for _, r := range []struct{ seq, amt string }{
		{"V13-FP-1", "33.33"},
		{"V13-FP-2", "33.33"},
		{"V13-FP-3", "33.34"},
	} {
		res := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
			"huifu_id": merchant, "req_date": reqDate, "req_seq_id": r.seq,
			"org_req_date": reqDate, "org_req_seq_id": "V13-FEE-PART", "ord_amt": r.amt, "notify_url": srv.URL,
		})
		assertDataCode(t, app, res, "00000100")
	}
	// Settle R3, then R1, then R2
	wantOrder := []struct {
		seq        string
		wantFee    string
		wantCumFee string
		wantCumAmt string
	}{
		{"V13-FP-3", "0.07", "0.07", "33.34"},
		{"V13-FP-1", "0.07", "0.14", "66.67"},
		{"V13-FP-2", "0.07", "0.21", "100.00"},
	}
	for _, st := range wantOrder {
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": st.seq})
		qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": st.seq})
		if stringValue(qs.Data["fee_amount"]) != st.wantFee {
			t.Fatalf("%s S query fee_amount=%v, want %s", st.seq, qs.Data["fee_amount"], st.wantFee)
		}
		// Extra S query must not change anything
		qsAgain := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": st.seq})
		if stringValue(qsAgain.Data["fee_amount"]) != st.wantFee {
			t.Fatalf("%s repeat S query fee_amount=%v, want %s", st.seq, qsAgain.Data["fee_amount"], st.wantFee)
		}
	}
	// Manual replay of R3 notification must keep R3's settlement snapshot (0.07), not drift or exceed 0.21
	status, _ := v13PostAdmin(t, app, ctrl, "/__admin/deliver", map[string]any{
		"channel": "notify", "entity_type": "refund", "kind": "aggregation",
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-FP-3", "outcome": "success",
	})
	if status != http.StatusOK {
		t.Fatalf("admin deliver R3 status=%d", status)
	}

	// 3. Final residual fen: 50.00 + 50.00 on 100.00 (0.10 + 0.11 = 0.21)
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-FEE-HALF",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "half fee", "notify_url": srv.URL,
	})
	for _, seq := range []string{"V13-FH-1", "V13-FH-2"} {
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
			"huifu_id": merchant, "req_date": reqDate, "req_seq_id": seq,
			"org_req_date": reqDate, "org_req_seq_id": "V13-FEE-HALF", "ord_amt": "50.00", "notify_url": srv.URL,
		})
	}
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-FH-2"})
	fh2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-FH-2"})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-FH-1"})
	fh1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-FH-1"})
	if stringValue(fh2.Data["fee_amount"]) != "0.10" || stringValue(fh1.Data["fee_amount"]) != "0.11" {
		t.Fatalf("half refunds reverse order fees got (%v, %v), want (0.10, 0.11)", fh2.Data["fee_amount"], fh1.Data["fee_amount"])
	}

	// 4. Zero-fee payment (1.00 -> 0.00)
	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-FEE-ZERO",
		"trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "zero fee", "notify_url": srv.URL,
	})
	rfZero := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-FEE-ZERO-RF",
		"org_req_date": reqDate, "org_req_seq_id": "V13-FEE-ZERO", "ord_amt": "1.00", "notify_url": srv.URL,
	})
	if stringValue(rfZero.Data["fee_amount"]) != "0.00" {
		t.Fatalf("zero-fee accept=%v, want 0.00", rfZero.Data["fee_amount"])
	}
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-FEE-ZERO-RF"})
	rfZeroQS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-FEE-ZERO-RF"})
	if stringValue(rfZeroQS.Data["fee_amount"]) != "0.00" {
		t.Fatalf("zero-fee S query=%v, want 0.00", rfZeroQS.Data["fee_amount"])
	}

	// Check notifications
	mu.Lock()
	notifies := map[string][]map[string]any{}
	for _, n := range *notes {
		k := stringValue(n["req_seq_id"])
		notifies[k] = append(notifies[k], n)
	}
	mu.Unlock()

	checkNotify := func(seq, wantOrgFee, wantCumFee, wantThisFee, wantCumAmt string) {
		t.Helper()
		list := notifies[seq]
		if len(list) == 0 {
			t.Fatalf("missing notify for %s", seq)
		}
		for idx, n := range list {
			if stringValue(n["org_fee_amt"]) != wantOrgFee || stringValue(n["total_ref_fee_amt"]) != wantCumFee || stringValue(n["total_ref_amt"]) != wantCumAmt {
				t.Fatalf("%s notify[%d] amounts mismatch: org_fee=%v total_ref_fee=%v total_ref=%v, want (%s, %s, %s)",
					seq, idx, n["org_fee_amt"], n["total_ref_fee_amt"], n["total_ref_amt"], wantOrgFee, wantCumFee, wantCumAmt)
			}
			bunch, _ := n["acct_split_bunch"].(map[string]any)
			if stringValue(bunch["fee_amt"]) != wantThisFee {
				t.Fatalf("%s notify[%d] acct_split_bunch.fee_amt=%v, want %s", seq, idx, bunch["fee_amt"], wantThisFee)
			}
		}
	}
	checkNotify("V13-FEE-FULL-RF", "0.21", "0.21", "0.21", "100.00")
	checkNotify("V13-FP-3", "0.21", "0.07", "0.07", "33.34")
	checkNotify("V13-FP-1", "0.21", "0.14", "0.07", "66.67")
	checkNotify("V13-FP-2", "0.21", "0.21", "0.07", "100.00")
	checkNotify("V13-FH-2", "0.21", "0.10", "0.10", "50.00")
	checkNotify("V13-FH-1", "0.21", "0.21", "0.11", "100.00")
	checkNotify("V13-FEE-ZERO-RF", "0.00", "0.00", "0.00", "1.00")
}

func TestV13Item4AggregationRefundQueryDateValidation(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	reqDate := "20261118"

	v13CreatePaidAgg(t, app, gw, map[string]any{
		"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": "V13-DATE-PAY",
		"trade_type": "A_NATIVE", "trans_amt": "50.00", "goods_desc": "date check", "notify_url": srv.URL,
	})
	rf := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": "V13-DATE-RF",
		"org_req_date": reqDate, "org_req_seq_id": "V13-DATE-PAY", "ord_amt": "10.00",
		"mer_ord_id": "V13-MER-01", "notify_url": srv.URL,
	})
	assertDataCode(t, app, rf, "00000100")
	rfHF := stringValue(rf.Data["hf_seq_id"])

	// Repeated missing-date queries (org_req_seq_id and mer_ord_id) MUST be rejected and NOT advance QueryCount/State/Notify
	for i := 0; i < 3; i++ {
		r1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
			"huifu_id": merchantA, "org_req_seq_id": "V13-DATE-RF",
		})
		assertDataCode(t, app, r1, "LS000002")
		r2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
			"huifu_id": merchantA, "mer_ord_id": "V13-MER-01",
		})
		assertDataCode(t, app, r2, "LS000002")
	}

	// Wrong date, cross-merchant, and conflicting locators MUST also NOT advance state
	badQueries := []map[string]any{
		{"huifu_id": merchantA, "org_req_date": "20260101", "org_req_seq_id": "V13-DATE-RF"},
		{"huifu_id": merchantA, "org_req_date": "20260101", "mer_ord_id": "V13-MER-01"},
		{"huifu_id": merchantA, "org_req_date": "20260101", "org_hf_seq_id": rfHF},
		{"huifu_id": merchantB, "org_hf_seq_id": rfHF},
		{"huifu_id": merchantB, "org_req_date": reqDate, "org_req_seq_id": "V13-DATE-RF"},
		{"huifu_id": merchantA, "org_hf_seq_id": rfHF, "org_req_seq_id": "WRONG-SEQ"},
		{"huifu_id": merchantA, "org_hf_seq_id": rfHF, "mer_ord_id": "WRONG-MER"},
		{"huifu_id": merchantA, "org_req_date": reqDate, "mer_ord_id": "V13-MER-01", "org_req_seq_id": "WRONG-SEQ"},
	}
	for idx, q := range badQueries {
		res := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", q)
		assertDataCode(t, app, res, "23000001")
		_ = idx
	}

	// Confirm QueryCount is still 0, State is still P, and NO refund notification was sent
	app.mu.Lock()
	stored := *app.lookupRefundByTupleLocked("aggregation", merchantA, reqDate, "V13-DATE-RF")
	app.mu.Unlock()
	if stored.QueryCount != 0 || stored.State != "P" || stored.Settled {
		t.Fatalf("illegal/non-matching queries mutated refund state: %+v", stored)
	}
	mu.Lock()
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V13-DATE-RF" {
			mu.Unlock()
			t.Fatalf("unexpected refund notify before valid queries: %+v", n)
		}
	}
	mu.Unlock()

	// 1st valid query: org_hf_seq_id omitting org_req_date -> P (QueryCount=1)
	ok1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchantA, "org_hf_seq_id": rfHF,
	})
	assertDataCode(t, app, ok1, "00000000")
	if stringValue(ok1.Data["trans_stat"]) != "P" {
		t.Fatalf("first valid query expected P, got %+v", ok1.Data)
	}

	// 2nd valid query: org_req_date + mer_ord_id -> S (QueryCount=2)
	ok2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchantA, "org_req_date": reqDate, "mer_ord_id": "V13-MER-01",
	})
	assertDataCode(t, app, ok2, "00000000")
	if stringValue(ok2.Data["trans_stat"]) != "S" {
		t.Fatalf("second valid query expected S, got %+v", ok2.Data)
	}

	// 3rd valid query: org_req_date + org_req_seq_id -> S
	ok3 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchantA, "org_req_date": reqDate, "org_req_seq_id": "V13-DATE-RF",
	})
	assertDataCode(t, app, ok3, "00000000")
	if stringValue(ok3.Data["trans_stat"]) != "S" {
		t.Fatalf("third valid query expected S, got %+v", ok3.Data)
	}

	// Frozen r4BundleCompat keeps historical org_req_seq_id-only refundquery working
	r4App := newTestApp(t)
	r4App.r4BundleCompat = true
	r4GW := r4App.gatewayHandler()
	v13CreatePaidAgg(t, r4App, r4GW, map[string]any{
		"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": "V13-R4-PAY",
		"trade_type": "A_NATIVE", "trans_amt": "10.00", "goods_desc": "r4 compat",
	})
	postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": merchantA, "req_date": reqDate, "req_seq_id": "V13-R4-RF",
		"org_req_date": reqDate, "org_req_seq_id": "V13-R4-PAY", "ord_amt": "5.00",
	})
	r4Q1 := postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchantA, "org_req_seq_id": "V13-R4-RF",
	})
	r4Q2 := postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": merchantA, "org_req_seq_id": "V13-R4-RF",
	})
	assertDataCode(t, r4App, r4Q1, "00000000")
	assertDataCode(t, r4App, r4Q2, "00000000")
	if stringValue(r4Q2.Data["trans_stat"]) != "S" {
		t.Fatalf("r4 compat refundquery expected S, got %+v", r4Q2.Data)
	}
}

func TestV13Item5KacFinishedContractAppendBill(t *testing.T) {
	app := newSubscriptionAppAtFirstRelease(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, _, _, _ := v13StartNotifyReceiver(t, app)
	if _, err := app.setRuntimeSubscriptionNotifyTarget(srv.URL); err != nil {
		t.Fatal(err)
	}
	reqDate := "20261118"

	openSub := func(mp string) {
		res := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id":      mp + "-OPEN",
			"req_date":        reqDate,
			"project_no":      "PJV13",
			"template_id":     "TPLV13",
			"multi_period_no": mp,
			"bill_nos":        mp + "-B1",
			"card_name":       "合成用户",
			"bank_id":         "ICBC",
			"mobile_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
			"cert_no_rsa":     encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		}, nil, false)
		if stringValue(res.Data["resp_code"]) != "00000000" {
			t.Fatalf("open %s failed: %+v", mp, res.Data)
		}
	}
	recordSMS := func(seq, billNo string) {
		res := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
			"req_seq_id":            seq,
			"req_date":              reqDate,
			"bill_no":               billNo,
			"send_time":             reqDate + "120000",
			"sms_notification_type": "1",
			"status":                "S",
			"msg_body":              "扣款提醒",
			"user_mobile_rsa":       encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
		}, nil, false)
		if stringValue(res.Data["resp_code"]) != "00000000" {
			t.Fatalf("sms %s failed: %+v", seq, res.Data)
		}
	}
	queryMP := func(seq, mp string) map[string]any {
		res := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
			"req_seq_id": seq, "req_date": reqDate, "multi_period_no": mp,
		}, nil, false)
		if stringValue(res.Data["resp_code"]) != "00000000" {
			t.Fatalf("queryMP %s failed: %+v", seq, res.Data)
		}
		return res.Data
	}

	// 1. Main lifecycle: FINISH (10.00/1) -> invalid/duplicate fails -> append 4.00 -> PROCESS (14.00/2) -> pay 4.00 -> FINISH (14.00/2)
	mp := "V13-MP-1"
	openSub(mp)
	st, _ := v13PostAdmin(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": mp})
	if st != http.StatusOK {
		t.Fatalf("bind status=%d", st)
	}
	recordSMS("V13-SMS-1", mp+"-B1")
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": mp + "-B1", "amount": "10.00", "req_seq_id": "V13-DED-1",
	})
	if st != http.StatusOK {
		t.Fatalf("deduct 1 status=%d", st)
	}
	q1 := queryMP("V13-MQ-1", mp)
	if stringValue(q1["multi_period_status"]) != "FINISH" || stringValue(q1["multi_period_total_amt"]) != "10.00" || stringValue(q1["size"]) != "00000001" {
		t.Fatalf("expected FINISH/10.00/00000001, got %+v", q1)
	}

	// Validation failure & duplicate non-existent must keep FINISH/10.00/00000001
	for _, bad := range []map[string]any{
		{"msg_type": "BillRelease", "multi_period_no": mp, "bill_no": "V13-BAD-0", "amount": "0.00"},
		{"msg_type": "BillRelease", "multi_period_no": mp, "bill_no": "V13-BAD-DUP", "amount": "4.00", "duplicate": true},
	} {
		code, _ := v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", bad)
		if code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %+v, got %d", bad, code)
		}
	}
	qAfterBad := queryMP("V13-MQ-BAD", mp)
	if stringValue(qAfterBad["multi_period_status"]) != "FINISH" || stringValue(qAfterBad["multi_period_total_amt"]) != "10.00" || stringValue(qAfterBad["size"]) != "00000001" {
		t.Fatalf("invalid BillRelease mutated contract: %+v", qAfterBad)
	}

	// Append valid 4.00 bill on its release date (20261218) -> WAIT_CHARGE, PROCESS / 14.00 / 00000002
	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mp, "bill_no": "V13-NEW-1", "amount": "4.00",
	})
	if st != http.StatusOK {
		t.Fatalf("append BillRelease status=%d", st)
	}
	q2 := queryMP("V13-MQ-2", mp)
	if stringValue(q2["multi_period_status"]) != "PROCESS" || stringValue(q2["multi_period_total_amt"]) != "14.00" || stringValue(q2["size"]) != "00000002" {
		t.Fatalf("expected PROCESS/14.00/00000002 after append, got %+v", q2)
	}

	// Non-duplicate repeat rejected; duplicate=true replays cleanly without altering state
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mp, "bill_no": "V13-NEW-1", "amount": "4.00",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("non-duplicate repeat BillRelease expected 400, got %d", st)
	}
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mp, "bill_no": "V13-NEW-1", "amount": "4.00", "duplicate": true,
	})
	if st != http.StatusOK {
		t.Fatalf("duplicate=true replay BillRelease expected 200, got %d", st)
	}

	// Partial deduction 2.00 stays PROCESS; final 2.00 returns to FINISH
	recordSMS("V13-SMS-2", "V13-NEW-1")
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V13-NEW-1", "amount": "2.00", "req_seq_id": "V13-DED-2A",
	})
	if st != http.StatusOK {
		t.Fatalf("partial deduct status=%d", st)
	}
	q3 := queryMP("V13-MQ-3", mp)
	if stringValue(q3["multi_period_status"]) != "PROCESS" {
		t.Fatalf("after partial deduct expected PROCESS, got %+v", q3)
	}
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V13-NEW-1", "amount": "2.00", "req_seq_id": "V13-DED-2B",
	})
	if st != http.StatusOK {
		t.Fatalf("final deduct status=%d", st)
	}
	q4 := queryMP("V13-MQ-4", mp)
	if stringValue(q4["multi_period_status"]) != "FINISH" || stringValue(q4["multi_period_total_amt"]) != "14.00" || stringValue(q4["size"]) != "00000002" {
		t.Fatalf("after paying appended bill expected FINISH/14.00/00000002, got %+v", q4)
	}

	// 2. STOP respected: stop contract -> cannot append bill, stays STOP
	stopRes := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "V13-STOP-1", "req_date": reqDate, "multi_period_no": mp,
	}, nil, false)
	if stringValue(stopRes.Data["resp_code"]) != "00000000" {
		t.Fatalf("stop failed: %+v", stopRes.Data)
	}
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mp, "bill_no": "V13-AFTER-STOP", "amount": "3.00",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("BillRelease after STOP expected 400, got %d", st)
	}
	qStop := queryMP("V13-MQ-STOP", mp)
	if stringValue(qStop["multi_period_status"]) != "STOP" || stringValue(qStop["size"]) != "00000002" {
		t.Fatalf("STOP contract mutated: %+v", qStop)
	}

	// 3. Unbound contract control: BindStatus stays empty, status stays PROCESS
	mpUnbound := "V13-MP-UNBOUND"
	openSub(mpUnbound)
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mpUnbound, "bill_no": "V13-UB-NEW", "amount": "5.00",
	})
	if st != http.StatusOK {
		t.Fatalf("unbound BillRelease status=%d", st)
	}
	qUB := queryMP("V13-MQ-UB", mpUnbound)
	if stringValue(qUB["multi_period_status"]) != "PROCESS" || stringValue(qUB["bind_status"]) != "" {
		t.Fatalf("unbound contract status/bind_status overwritten: %+v", qUB)
	}
}

func TestV13Item6KacInPreRefundReplayImmutability(t *testing.T) {
	app := newSubscriptionAppAtFirstRelease(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, mu, notes, raws := v13StartNotifyReceiver(t, app)
	if _, err := app.setRuntimeSubscriptionNotifyTarget(srv.URL); err != nil {
		t.Fatal(err)
	}
	reqDate := "20261118"
	mp := "V13-KRF-MP"
	bill := mp + "-B1"

	openRes := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": mp + "-OPEN", "req_date": reqDate, "project_no": "PJV13", "template_id": "TPLV13",
		"multi_period_no": mp, "bill_nos": bill, "card_name": "合成用户", "bank_id": "ICBC",
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
	}, nil, false)
	if stringValue(openRes.Data["resp_code"]) != "00000000" {
		t.Fatalf("open failed: %+v", openRes.Data)
	}
	v13PostAdmin(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": mp})
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "V13-KRF-SMS", "req_date": reqDate, "bill_no": bill, "send_time": reqDate + "120000",
		"sms_notification_type": "1", "status": "S", "msg_body": "提醒",
		"user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
	}, nil, false)
	if status, reply := v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": bill, "amount": "10.00", "req_seq_id": "V13-KRF-DED",
	}); status != http.StatusOK {
		t.Fatalf("deduction before refund failed: %d %+v", status, reply)
	}

	// 1. Active refund settled via refund/query -> auto InPreRefund -> cross-second duplicate:true replay
	kr := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "V13-KRF-1", "req_date": reqDate, "bill_no": bill, "refund_amt": "1.00", "remark": "原样回放",
	}, nil, false)
	if stringValue(kr.Data["trans_stat"]) != "P" {
		t.Fatalf("refund expected P: %+v", kr.Data)
	}
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "V13-KRQ-1", "req_date": reqDate, "refund_seq_id": "V13-KRF-1",
	}, nil, false)
	rq2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "V13-KRQ-2", "req_date": reqDate, "refund_seq_id": "V13-KRF-1",
	}, nil, false)
	if stringValue(rq2.Data["trans_stat"]) != "S" {
		t.Fatalf("refund query 2 expected S: %+v", rq2.Data)
	}

	// Cross real second + advance clock to be 100% sure wall clock and sandbox clock moved
	app.advanceClock(3 * time.Second)
	time.Sleep(1100 * time.Millisecond)

	st, dupResp := v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "refund_seq_id": "V13-KRF-1", "duplicate": true,
	})
	if st != http.StatusOK || dupResp["ok"] != true {
		t.Fatalf("duplicate InPreRefund failed: %d %+v", st, dupResp)
	}

	mu.Lock()
	var krf1Notes []map[string]any
	var krf1Raws []string
	for i, n := range *notes {
		if stringValue(n["msg_type"]) == "InPreRefund" && stringValue(n["req_seq_id"]) == "V13-KRF-1" {
			krf1Notes = append(krf1Notes, n)
			krf1Raws = append(krf1Raws, (*raws)[i])
		}
	}
	mu.Unlock()
	if len(krf1Notes) != 2 {
		t.Fatalf("expected 2 InPreRefund deliveries for V13-KRF-1, got %d", len(krf1Notes))
	}
	if stringValue(krf1Notes[0]["finish_time"]) != stringValue(krf1Notes[1]["finish_time"]) {
		t.Fatalf("finish_time drifted across replay: %q vs %q", krf1Notes[0]["finish_time"], krf1Notes[1]["finish_time"])
	}
	if krf1Raws[0] != krf1Raws[1] {
		t.Fatalf("raw InPreRefund payload bytes differed across replay:\n1=%s\n2=%s", krf1Raws[0], krf1Raws[1])
	}
	// Verify ledger didn't double-refund
	app.mu.Lock()
	if app.subBills[bill].RefundedFen != 100 {
		app.mu.Unlock()
		t.Fatalf("bill refunded fen=%d, want 100", app.subBills[bill].RefundedFen)
	}
	app.mu.Unlock()

	// 2. First delivery later than settlement: settle without notify target at T1, deliver at T2=T1+5s, replay at T3=T2+5s
	app.mu.Lock()
	app.subNotifyTargets = nil
	app.mu.Unlock()
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "V13-KRF-LATE", "req_date": reqDate, "bill_no": bill, "refund_amt": "1.50", "remark": "延迟投递",
	}, nil, false)
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "V13-KLQ-1", "req_date": reqDate, "refund_seq_id": "V13-KRF-LATE",
	}, nil, false)
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "V13-KLQ-2", "req_date": reqDate, "refund_seq_id": "V13-KRF-LATE",
	}, nil, false)
	app.mu.Lock()
	settledFinishTime := app.subRefunds["V13-KRF-LATE"].FinishTime
	app.mu.Unlock()
	if settledFinishTime == "" {
		t.Fatalf("expected FinishTime frozen at settlement")
	}

	app.advanceClock(5 * time.Second)
	if _, err := app.setRuntimeSubscriptionNotifyTarget(srv.URL); err != nil {
		t.Fatal(err)
	}
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "refund_seq_id": "V13-KRF-LATE",
	})
	if st != http.StatusOK {
		t.Fatalf("delayed first deliver failed: %d", st)
	}
	app.advanceClock(5 * time.Second)
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "refund_seq_id": "V13-KRF-LATE", "duplicate": true,
	})
	if st != http.StatusOK {
		t.Fatalf("delayed replay deliver failed: %d", st)
	}

	mu.Lock()
	var lateNotes []map[string]any
	var lateRaws []string
	for i, n := range *notes {
		if stringValue(n["msg_type"]) == "InPreRefund" && stringValue(n["req_seq_id"]) == "V13-KRF-LATE" {
			lateNotes = append(lateNotes, n)
			lateRaws = append(lateRaws, (*raws)[i])
		}
	}
	mu.Unlock()
	if len(lateNotes) != 2 || stringValue(lateNotes[0]["finish_time"]) != settledFinishTime || lateRaws[0] != lateRaws[1] {
		t.Fatalf("delayed delivery mismatch: settledFinish=%q notes=%+v", settledFinishTime, lateNotes)
	}

	// 3. Ownership isolation: gateway refund rejected on background req_seq_id path; ICS refund rejected on InPreRefund path
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "req_seq_id": "V13-KRF-1", "bill_no": bill, "amount": "1.00",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("background path using active refund req_seq_id expected 400, got %d", st)
	}
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "req_seq_id": "V13-ICS-1", "bill_no": bill, "amount": "1.00", "trans_stat": "S",
	})
	if st != http.StatusOK {
		t.Fatalf("ICS deliver failed: %d", st)
	}
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "refund_seq_id": "V13-ICS-1",
	})
	if st != http.StatusBadRequest {
		t.Fatalf("InPreRefund path using ICS refund expected 400, got %d", st)
	}

	// 4. Background InPreRefund cross-second replay preserves exact bytes & zero extra balance change
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "req_seq_id": "V13-BG-1", "bill_no": bill, "amount": "0.50", "remark": "后台退",
	})
	if st != http.StatusOK {
		t.Fatalf("background InPreRefund failed: %d", st)
	}
	app.advanceClock(4 * time.Second)
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "req_seq_id": "V13-BG-1", "bill_no": bill, "amount": "0.50", "duplicate": true,
	})
	if st != http.StatusOK {
		t.Fatalf("background InPreRefund replay failed: %d", st)
	}
	mu.Lock()
	var bgRaws []string
	for i, n := range *notes {
		if stringValue(n["msg_type"]) == "InPreRefund" && stringValue(n["req_seq_id"]) == "V13-BG-1" {
			bgRaws = append(bgRaws, (*raws)[i])
		}
	}
	mu.Unlock()
	if len(bgRaws) != 2 || bgRaws[0] != bgRaws[1] {
		t.Fatalf("background InPreRefund replay bytes differed: %+v", bgRaws)
	}
	app.mu.Lock()
	// Total refunded on bill: 1.00 + 1.50 + 1.00 (ICS) + 0.50 (BG) = 4.00 (400 fen)
	if app.subBills[bill].RefundedFen != 400 {
		app.mu.Unlock()
		t.Fatalf("bill total refunded fen=%d, want 400", app.subBills[bill].RefundedFen)
	}
	app.mu.Unlock()
}

func TestV13Item7AggregationPaymentAndRefundRemark(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)
	merchant := "6666000100000001"
	reqDate := "20261118"

	payRemark := "支付备注：「中文」\"quoted\" \\path & 100%"
	rf1Remark := "退款1：「客服工单#42」\"esc\" \\ok"
	rf3Remark := "退款3：独立备注"

	// Non-string remark rejected without side effects
	badPay := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-BAD",
		"trade_type": "A_NATIVE", "trans_amt": "10.00", "goods_desc": "bad remark", "remark": 12345,
	})
	assertDataCode(t, app, badPay, "LS200008")

	// Payment 1 WITH Chinese/escaped remark
	pay1Req := map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-PAY-1",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "remark test",
		"notify_url": srv.URL, "remark": payRemark,
	}
	c1 := postGateway(t, app, gw, "/v4/trade/payment/create", pay1Req)
	c2 := postGateway(t, app, gw, "/v4/trade/payment/create", pay1Req)
	qp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-PAY-1"})
	qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-PAY-1"})
	for label, resp := range map[string]map[string]any{"create": c1.Data, "replay": c2.Data, "query-P": qp.Data, "query-S": qs.Data} {
		if stringValue(resp["remark"]) != payRemark {
			t.Fatalf("pay1 %s remark=%q, want %q", label, resp["remark"], payRemark)
		}
	}

	// Payment 2 WITHOUT remark (control: must not leak pay1's remark)
	pay2Req := map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-PAY-2",
		"trade_type": "A_NATIVE", "trans_amt": "50.00", "goods_desc": "no remark", "notify_url": srv.URL,
	}
	p2c := postGateway(t, app, gw, "/v4/trade/payment/create", pay2Req)
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-PAY-2"})
	p2qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-PAY-2"})
	if stringValue(p2c.Data["remark"]) != "" || stringValue(p2qs.Data["remark"]) != "" {
		t.Fatalf("pay2 leaked remark: create=%q query=%q", p2c.Data["remark"], p2qs.Data["remark"])
	}

	// Non-string refund remark rejected
	badRf := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-RF-BAD",
		"org_req_date": reqDate, "org_req_seq_id": "V13-REM-PAY-1", "ord_amt": "5.00", "remark": []string{"x"},
	})
	assertDataCode(t, app, badRf, "LS200008")

	// Refund 1 on pay1 WITH its own remark
	rf1Req := map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-RF-1",
		"org_req_date": reqDate, "org_req_seq_id": "V13-REM-PAY-1", "ord_amt": "10.00",
		"notify_url": srv.URL, "remark": rf1Remark,
	}
	rf1a := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", rf1Req)
	rf1r := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", rf1Req)
	rf1qp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-REM-RF-1"})
	rf1qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-REM-RF-1"})
	for label, resp := range map[string]map[string]any{"accept": rf1a.Data, "replay": rf1r.Data, "query-P": rf1qp.Data, "query-S": rf1qs.Data} {
		if stringValue(resp["remark"]) != rf1Remark {
			t.Fatalf("rf1 %s remark=%q, want %q", label, resp["remark"], rf1Remark)
		}
	}

	// Refund 2 on SAME pay1 WITHOUT remark -> must be "" (must NOT inherit pay1Remark or rf1Remark!)
	rf2a := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-RF-2",
		"org_req_date": reqDate, "org_req_seq_id": "V13-REM-PAY-1", "ord_amt": "10.00", "notify_url": srv.URL,
	})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-REM-RF-2"})
	rf2qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-REM-RF-2"})
	if stringValue(rf2a.Data["remark"]) != "" || stringValue(rf2qs.Data["remark"]) != "" {
		t.Fatalf("rf2 leaked remark: accept=%q query=%q", rf2a.Data["remark"], rf2qs.Data["remark"])
	}

	// Refund 3 on SAME pay1 WITH distinct remark -> must not overwrite RF-1 or RF-2
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": merchant, "req_date": reqDate, "req_seq_id": "V13-REM-RF-3",
		"org_req_date": reqDate, "org_req_seq_id": "V13-REM-PAY-1", "ord_amt": "10.00",
		"notify_url": srv.URL, "remark": rf3Remark,
	})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-REM-RF-3"})
	rf3qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-REM-RF-3"})
	if stringValue(rf3qs.Data["remark"]) != rf3Remark {
		t.Fatalf("rf3 query-S remark=%q, want %q", rf3qs.Data["remark"], rf3Remark)
	}
	rf1Recheck := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": merchant, "org_req_date": reqDate, "org_req_seq_id": "V13-REM-RF-1"})
	if stringValue(rf1Recheck.Data["remark"]) != rf1Remark {
		t.Fatalf("rf1 remark mutated after rf3: %q", rf1Recheck.Data["remark"])
	}

	// Verify async notifications
	mu.Lock()
	bySeq := map[string]map[string]any{}
	for _, n := range *notes {
		bySeq[stringValue(n["req_seq_id"])] = n
	}
	mu.Unlock()
	if stringValue(bySeq["V13-REM-PAY-1"]["remark"]) != payRemark {
		t.Fatalf("pay1 notify remark=%q, want %q", bySeq["V13-REM-PAY-1"]["remark"], payRemark)
	}
	if _, has := bySeq["V13-REM-PAY-2"]["remark"]; has {
		t.Fatalf("pay2 notify leaked remark: %+v", bySeq["V13-REM-PAY-2"])
	}
	if stringValue(bySeq["V13-REM-RF-1"]["remark"]) != rf1Remark {
		t.Fatalf("rf1 notify remark=%q, want %q", bySeq["V13-REM-RF-1"]["remark"], rf1Remark)
	}
	if _, has := bySeq["V13-REM-RF-2"]["remark"]; has {
		t.Fatalf("rf2 notify leaked remark: %+v", bySeq["V13-REM-RF-2"])
	}
	if stringValue(bySeq["V13-REM-RF-3"]["remark"]) != rf3Remark {
		t.Fatalf("rf3 notify remark=%q, want %q", bySeq["V13-REM-RF-3"]["remark"], rf3Remark)
	}
	_ = fmt.Sprintf("verified %d notifications", len(bySeq))
}

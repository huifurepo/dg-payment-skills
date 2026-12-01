package main

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestV27_R01_HostingSplitpayWeChatCashAndConcurrency(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261120"

	type preOrderRec struct {
		PreOrderID string
		Declared   bool
	}
	var mu sync.Mutex
	preOrders := map[string]preOrderRec{}
	ledger := map[string]int{}
	notices := map[string][]map[string]any{}

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		sig := r.Form.Get("sign")
		if err := verifyRaw(raw, sig, app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("bad-sig"))
			return
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("bad-json"))
			return
		}
		// Locate local preorder using ONLY the 7 required string fields from hosting-wechat-mini splitpay notify table.
		req7 := []string{"resp_code", "resp_desc", "huifu_id", "req_date", "req_seq_id", "trans_stat"}
		key := stringValue(d["huifu_id"]) + "|" + stringValue(d["req_date"]) + "|" + stringValue(d["req_seq_id"])
		mu.Lock()
		rec, known := preOrders[key]
		mu.Unlock()
		if known && rec.Declared && stringValue(d["trans_stat"]) == "S" {
			for _, f := range append(req7, "sys_id") {
				if s, ok := d[f].(string); !ok || strings.TrimSpace(s) == "" {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte("missing required string " + f))
					return
				}
			}
			// Reconcile via signed splitpay/query using merchant's local preorder and 7-field identity.
			sq := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
				"huifu_id":     d["huifu_id"],
				"req_date":     day,
				"req_seq_id":   nextID("SQ"),
				"org_req_date": d["req_date"],
				"org_req_seq_id": d["req_seq_id"],
			})
			if stringValue(sq.Data["resp_code"]) != "00000000" || stringValue(sq.Data["pre_order_id"]) != rec.PreOrderID {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("splitpay query mismatch"))
				return
			}
			var children []map[string]any
			if err := json.Unmarshal([]byte(stringValue(sq.Data["trans_list"])), &children); err != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("bad trans_list"))
				return
			}
			var wxFen int64
			for _, c := range children {
				if strings.HasPrefix(strings.ToUpper(stringValue(c["pay_type"])), "T_") && stringValue(c["trans_stat"]) == "S" {
					f, err := parseAmountFen(stringValue(c["trans_amt"]))
					if err == nil {
						wxFen += f
					}
				}
			}
			if rawWx, hasWx := d["wx_response"]; hasWx {
				wxStr, isStr := rawWx.(string)
				if !isStr {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte("type3 wx_response must be JSON string"))
					return
				}
				wxObj, err := parseJSONStringObject(wxStr)
				if err != nil {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte("bad wx_response"))
					return
				}
				if stringValue(wxObj["openid"]) == "" || stringValue(wxObj["bank_type"]) == "" {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte("missing openid or bank_type"))
					return
				}
				if cf, hasCF := wxObj["cash_fee"]; hasCF {
					if stringValue(cf) != formatFen(wxFen) {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte(fmt.Sprintf("wx cash_fee %v != %s", cf, formatFen(wxFen))))
						return
					}
				}
			}
		}
		mu.Lock()
		notices[stringValue(d["req_seq_id"])] = append(notices[stringValue(d["req_seq_id"])], d)
		if stringValue(d["trans_stat"]) == "S" && stringValue(d["sandbox_manual_outcome"]) == "" {
			ledger[key]++
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(d["req_seq_id"])))
	}))
	defer receiver.Close()

	parseWx := func(t *testing.T, v any) map[string]any {
		t.Helper()
		s, ok := v.(string)
		if !ok {
			t.Fatalf("expected wx_response string, got %T (%v)", v, v)
		}
		obj, err := parseJSONStringObject(s)
		if err != nil {
			t.Fatalf("parse wx_response %q: %v", s, err)
		}
		return obj
	}

	// 1. Mixed 1.00 declared splitpay (confirm & admin success), single-child 0.01 splitpay, and plain 1.00 WeChat
	cases := []struct {
		seq       string
		amt       string
		declared  bool
		viaAdmin  bool
		wantCash  string
		wantChild int
	}{
		{"V27-R01-MIX-CFM", "1.00", true, false, "0.34", 2},
		{"V27-R01-MIX-ADM", "1.00", true, true, "0.34", 2},
		{"V27-R01-TINY", "0.01", true, false, "0.01", 1},
		{"V27-R01-PLAIN", "1.00", false, false, "1.00", 2},
	}

	for _, tc := range cases {
		req := map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq,
			"pre_order_type": "3", "trans_amt": tc.amt, "goods_desc": tc.seq,
			"miniapp_data": `{"need_scheme":"Y","seq_id":"V27-APP"}`,
			"notify_url":   receiver.URL,
		}
		if tc.declared {
			req["split_pay_flag"] = "Y"
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, pre, "00000000")
		pid := stringValue(pre.Data["pre_order_id"])
		key := h + "|" + day + "|" + tc.seq
		mu.Lock()
		preOrders[key] = preOrderRec{PreOrderID: pid, Declared: tc.declared}
		mu.Unlock()

		// P state: preorder, replay, query must all report cash_fee == 0.00
		repP := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		qp := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "QP-" + tc.seq,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		for tag, d := range map[string]map[string]any{"pre": pre.Data, "repP": repP.Data, "qp": qp.Data} {
			wx := parseWx(t, d["wx_response"])
			if stringValue(wx["cash_fee"]) != "0.00" {
				t.Fatalf("%s %s P cash_fee=%q want 0.00", tc.seq, tag, wx["cash_fee"])
			}
		}

		// For plain order, also call compat splitpay/query BEFORE confirming to verify lazy SplitChildren does NOT alter plain cash_fee!
		if !tc.declared {
			sqPlain := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
				"huifu_id": h, "req_date": day, "req_seq_id": "SQ-PLAIN-" + tc.seq,
				"org_req_date": day, "org_req_seq_id": tc.seq,
			})
			assertDataCode(t, app, sqPlain, "00000000")
		}

		// Settle to S
		if tc.viaAdmin {
			if c, b := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s admin success failed: %d %+v", tc.seq, c, b)
			}
		} else {
			if c, b := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s confirm failed: %d %+v", tc.seq, c, b)
			}
		}

		qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "QS-" + tc.seq,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		repS := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		for tag, d := range map[string]map[string]any{"qs": qs.Data, "repS": repS.Data} {
			wx := parseWx(t, d["wx_response"])
			if stringValue(wx["cash_fee"]) != tc.wantCash || stringValue(wx["openid"]) == "" || stringValue(wx["bank_type"]) == "" {
				t.Fatalf("%s %s S wx_response mismatch: %+v want cash_fee=%s", tc.seq, tag, wx, tc.wantCash)
			}
		}

		// Manual resend success & failure outcomes
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "hosting",
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq, "outcome": "success",
		}); c != 200 || b["ok"] != true {
			t.Fatalf("%s manual success resend failed: %d %+v", tc.seq, c, b)
		}
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "hosting",
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq, "outcome": "failure",
		}); c != 200 || b["ok"] != true {
			t.Fatalf("%s manual failure resend failed: %d %+v", tc.seq, c, b)
		}

		mu.Lock()
		nList := append([]map[string]any(nil), notices[tc.seq]...)
		credCount := ledger[key]
		mu.Unlock()
		if credCount != 1 || len(nList) != 3 {
			t.Fatalf("%s want 1 ledger credit & 3 notices (auto+manS+manF), got cred=%d notices=%d", tc.seq, credCount, len(nList))
		}
		if cf := stringValue(parseWx(t, nList[0]["wx_response"])["cash_fee"]); cf != tc.wantCash {
			t.Fatalf("%s auto notify cash_fee=%q want %q", tc.seq, cf, tc.wantCash)
		}
		if cf := stringValue(parseWx(t, nList[1]["wx_response"])["cash_fee"]); cf != tc.wantCash {
			t.Fatalf("%s manual S notify cash_fee=%q want %q", tc.seq, cf, tc.wantCash)
		}
		if cf := stringValue(parseWx(t, nList[2]["wx_response"])["cash_fee"]); cf != "0.00" {
			t.Fatalf("%s manual F notify cash_fee=%q want 0.00", tc.seq, cf)
		}
	}

	// 2. Unpaid closed F declared splitpay must stay 0.00 across query and replay
	unpaidReq := map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V27-R01-UNPAID-F",
		"pre_order_type": "3", "split_pay_flag": "Y", "trans_amt": "1.00", "goods_desc": "unpaid",
		"miniapp_data": `{"need_scheme":"N"}`,
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", unpaidReq), "00000000")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/close", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "CL-V27-R01-F",
		"org_req_date": day, "org_req_seq_id": "V27-R01-UNPAID-F",
	}), "00000000")
	qf := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "QF-V27-R01",
		"org_req_date": day, "org_req_seq_id": "V27-R01-UNPAID-F",
	})
	repF := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", unpaidReq)
	if stringValue(qf.Data["trans_stat"]) != "F" || stringValue(parseWx(t, qf.Data["wx_response"])["cash_fee"]) != "0.00" || stringValue(parseWx(t, repF.Data["wx_response"])["cash_fee"]) != "0.00" {
		t.Fatalf("unpaid F splitpay mismatch: qf=%+v repF=%+v", qf.Data, repF.Data)
	}

	// 3. Child refund reduces ref_amt while historical wx cash_fee remains 0.34; plus concurrent reads/refunds/resends
	sqMix := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "SQ-REF-MIX",
		"org_req_date": day, "org_req_seq_id": "V27-R01-MIX-CFM",
	})
	var mixChildren []map[string]any
	_ = json.Unmarshal([]byte(stringValue(sqMix.Data["trans_list"])), &mixChildren)
	var wxChildHF string
	for _, c := range mixChildren {
		if stringValue(c["pay_type"]) == "T_MINIAPP" {
			wxChildHF = stringValue(c["org_hf_seq_id"])
		}
	}
	if wxChildHF == "" {
		t.Fatalf("missing T_MINIAPP child in %+v", mixChildren)
	}
	rf := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "RF-V27-R01-WX",
		"org_req_date": day, "org_hf_seq_id": wxChildHF, "ord_amt": "0.10",
	})
	assertDataCode(t, app, rf, "00000000")
	for i := 0; i < 2; i++ {
		postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": fmt.Sprintf("RFQ-V27-R01-%d", i),
			"org_req_date": day, "org_req_seq_id": "RF-V27-R01-WX",
		})
	}
	qsAfterRef := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "QS-AFTER-REF",
		"org_req_date": day, "org_req_seq_id": "V27-R01-MIX-CFM",
	})
	if stringValue(qsAfterRef.Data["ref_amt"]) != "0.90" || stringValue(parseWx(t, qsAfterRef.Data["wx_response"])["cash_fee"]) != "0.34" {
		t.Fatalf("after child refund want ref_amt=0.90 & historical cash_fee=0.34, got %+v", qsAfterRef.Data)
	}
	sqAfterRef := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "SQ-AFTER-REF",
		"org_req_date": day, "org_req_seq_id": "V27-R01-MIX-CFM",
	})
	var afterChildren []map[string]any
	_ = json.Unmarshal([]byte(stringValue(sqAfterRef.Data["trans_list"])), &afterChildren)
	for _, c := range afterChildren {
		if stringValue(c["pay_type"]) == "T_MINIAPP" && stringValue(c["ref_amt"]) != "0.24" {
			t.Fatalf("wx child ref_amt=%q want 0.24", c["ref_amt"])
		}
	}

	// Concurrent snapshot safety (queryorderinfo + splitpay/query + manual resend + child refund)
	var wg sync.WaitGroup
	errCh := make(chan error, 20)
	for i := 0; i < 6; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
				"huifu_id": h, "req_date": day, "req_seq_id": fmt.Sprintf("CONC-Q-%d", idx),
				"org_req_date": day, "org_req_seq_id": "V27-R01-MIX-CFM",
			})
			wx, err := parseJSONStringObject(stringValue(q.Data["wx_response"]))
			if err != nil || stringValue(wx["cash_fee"]) != "0.34" {
				errCh <- fmt.Errorf("conc query %d cash_fee=%v err=%v", idx, wx["cash_fee"], err)
			}
		}()
	}
	for i := 0; i < 4; i++ {
		idx := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, b := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
				"channel": "notify", "entity_type": "payment", "kind": "hosting",
				"huifu_id": h, "req_date": day, "req_seq_id": "V27-R01-MIX-CFM", "outcome": "success",
			})
			if c != 200 || b["ok"] != true {
				errCh <- fmt.Errorf("conc deliver %d failed: %d %+v", idx, c, b)
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}
}

func TestV27_R02_SubscriptionDuplicateReadOnlyAndLocators(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var clockMu sync.Mutex
	cur := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	app.mu.Lock()
	app.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return cur
	}
	app.mu.Unlock()
	setUTC := func(ts time.Time) {
		clockMu.Lock()
		cur = ts.UTC()
		clockMu.Unlock()
	}

	var recvMu sync.Mutex
	var failNext int32
	type noticeRec struct {
		msgType string
		seq     string
		raw     string
		sha     string
		payload map[string]any
	}
	var allNotices []noticeRec
	ledger := map[string]string{} // project|msgType|reqSeqID -> sha

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		sig := r.Form.Get("sign")
		if err := verifyRaw(raw, sig, app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		if atomic.CompareAndSwapInt32(&failNext, 1, 0) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("fail-first-delivery"))
			return
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		sum := sha256.Sum256([]byte(raw))
		hSum := hex.EncodeToString(sum[:])
		evKey := stringValue(d["project_no"]) + "|" + stringValue(d["msg_type"]) + "|" + stringValue(d["req_seq_id"])
		recvMu.Lock()
		if prev, exists := ledger[evKey]; exists && prev != hSum {
			recvMu.Unlock()
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("conflicting-replay-payload"))
			return
		}
		ledger[evKey] = hSum
		allNotices = append(allNotices, noticeRec{
			msgType: stringValue(d["msg_type"]),
			seq:     stringValue(d["req_seq_id"]),
			raw:     raw,
			sha:     hSum,
			payload: d,
		})
		recvMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + hSum))
	}))
	defer srv.Close()

	d1 := "20261120"
	openSub := func(seq, mp, bills string) {
		r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id": seq, "req_date": d1, "project_no": "PJ-R02", "template_id": "TPL-R02",
			"multi_period_no": mp, "bill_nos": bills, "card_name": "测试用户",
			"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
			"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
			"bank_id":       "ICBC",
		}, nil, false)
		if stringValue(r.Data["resp_code"]) != "00000000" {
			t.Fatalf("open %s failed: %+v", mp, r.Data)
		}
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": mp, "target": srv.URL}); c != 200 {
			t.Fatalf("bind %s failed: %d %+v", mp, c, b)
		}
	}
	openSub("OPEN-A", "MP-A", "B-A1;B-A2")
	openSub("OPEN-B", "MP-B", "B-B1")
	for _, bno := range []string{"B-A1", "B-B1"} {
		r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
			"req_seq_id": "SMS-" + bno, "req_date": d1, "bill_no": bno,
			"send_time": d1 + "090000", "sms_notification_type": "1", "status": "S", "msg_body": "通知",
			"user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		}, nil, false)
		if stringValue(r.Data["resp_code"]) != "00000000" {
			t.Fatalf("sms %s failed: %+v", bno, r.Data)
		}
	}

	billSnapshot := func(bno string) (int64, int64, int64) {
		app.mu.Lock()
		defer app.mu.Unlock()
		b := app.subBills[bno]
		return b.ChargeAmtFen, b.RefundedFen, app.pendingSubRefundFenLocked(bno, "")
	}

	// 1. Create deductions: D1 (3.00 S), two equal-amount 1.00 S deductions (D2A, D2B), and one F deduction (D-FAIL, first delivery fails)
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "amount": "3.00", "req_seq_id": "D1", "target": srv.URL,
	}); c != 200 || b["ok"] != true {
		t.Fatalf("D1 failed: %d %+v", c, b)
	}
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "amount": "1.00", "req_seq_id": "D2A", "target": srv.URL,
	}); c != 200 {
		t.Fatalf("D2A failed: %d %+v", c, b)
	}
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "amount": "1.00", "req_seq_id": "D2B", "target": srv.URL,
	}); c != 200 {
		t.Fatalf("D2B failed: %d %+v", c, b)
	}
	// First delivery fails (503) for D-FAIL; historical event MUST still exist and be replayable!
	app.notifyMaxAttempt = 1
	atomic.StoreInt32(&failNext, 1)
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "amount": "0.50", "req_seq_id": "D-FAIL", "pay_status": "F", "target": srv.URL,
	}); c != 200 || b["ok"] != false {
		t.Fatalf("D-FAIL initial failed-delivery expected 200 ok=false, got %d %+v", c, b)
	}

	app.mu.Lock()
	d1Rec := *app.subDeductions["D1"]
	d2aRec := *app.subDeductions["D2A"]
	d2bRec := *app.subDeductions["D2B"]
	app.mu.Unlock()

	// Replay D1 via sys_seq_id only and hf_seq_id only; replay D-FAIL with omitted pay_status (must replay F!)
	for _, req := range []map[string]any{
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "sys_seq_id": d1Rec.SysSeqID, "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "hf_seq_id": d1Rec.HFSeqID, "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "req_seq_id": "D-FAIL", "duplicate": true, "target": srv.URL},
	} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", req); c != 200 || b["ok"] != true {
			t.Fatalf("valid deduction replay %+v failed: %d %+v", req, c, b)
		}
	}
	recvMu.Lock()
	lastDFail := allNotices[len(allNotices)-1]
	recvMu.Unlock()
	if lastDFail.seq != "D-FAIL" || stringValue(lastDFail.payload["pay_status"]) != "F" {
		t.Fatalf("D-FAIL omitted pay_status replay drifted: %+v", lastDFail.payload)
	}

	// Negative duplicate AutomaticDeduction cases: empty, unknown, mismatched, cross-bill, contradictory F vs S
	chBefore, rfBefore, pendBefore := billSnapshot("B-A1")
	recvMu.Lock()
	nBefore := len(allNotices)
	recvMu.Unlock()
	for _, bad := range []map[string]any{
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "amount": "1.00", "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "amount": "1.00", "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "req_seq_id": "D-UNKNOWN", "amount": "0.50", "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "req_seq_id": "D2A", "sys_seq_id": d2bRec.SysSeqID, "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "req_seq_id": "D2A", "hf_seq_id": "HF-NOPE", "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-B1", "req_seq_id": "D1", "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "req_seq_id": "D-FAIL", "pay_status": "S", "duplicate": true, "target": srv.URL},
		{"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "req_seq_id": "D1", "pay_status": "F", "duplicate": true, "target": srv.URL},
	} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", bad); c != 400 {
			t.Fatalf("invalid duplicate deduction %+v expected 400, got %d %+v", bad, c, b)
		}
	}
	chAfter, rfAfter, pendAfter := billSnapshot("B-A1")
	recvMu.Lock()
	nAfter := len(allNotices)
	recvMu.Unlock()
	if chAfter != chBefore || rfAfter != rfBefore || pendAfter != pendBefore || nAfter != nBefore {
		t.Fatalf("rejected duplicate deductions mutated state: (%d,%d,%d,%d) -> (%d,%d,%d,%d)", chBefore, rfBefore, pendBefore, nBefore, chAfter, rfAfter, pendAfter, nAfter)
	}
	// Rejected D-UNKNOWN did NOT occupy sequence index -> real first deduction with D-UNKNOWN succeeds!
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "B-A1", "req_seq_id": "D-UNKNOWN", "amount": "0.50", "target": srv.URL,
	}); c != 200 || b["ok"] != true {
		t.Fatalf("first deduction using previously rejected D-UNKNOWN failed: %d %+v", c, b)
	}

	// 2. InPreRefund: two equal-amount background refunds (BG1, BG2), settled unnotified gateway refund (GW-S), pending gateway refund (GW-P)
	for _, seq := range []string{"BG1", "BG2"} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "InPreRefund", "bill_no": "B-A1", "req_seq_id": seq, "amount": "0.20", "org_hf_req_id": d1Rec.HFSeqID, "target": srv.URL,
		}); c != 200 {
			t.Fatalf("%s failed: %d %+v", seq, c, b)
		}
	}
	// Gateway GW-S settled via 2x refund/query with NO global target configured -> Settled=true, Payload=nil, Notified=false
	if r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "GW-S", "req_date": d1, "bill_no": "B-A1", "refund_amt": "0.30",
	}, nil, false); stringValue(r.Data["trans_stat"]) != "P" {
		t.Fatalf("GW-S refund failed: %+v", r.Data)
	}
	for i := 0; i < 2; i++ {
		postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
			"req_seq_id": fmt.Sprintf("Q-GWS-%d", i), "req_date": d1, "refund_seq_id": "GW-S",
		}, nil, false)
	}
	// Gateway GW-P stays strictly P (unsettled reservation!)
	if r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "GW-P", "req_date": d1, "bill_no": "B-A1", "refund_amt": "0.40",
	}, nil, false); stringValue(r.Data["trans_stat"]) != "P" {
		t.Fatalf("GW-P refund failed: %+v", r.Data)
	}

	app.mu.Lock()
	bg1HF := app.subRefunds["BG1"].HFSeqID
	bg2HF := app.subRefunds["BG2"].HFSeqID
	gwSFinish := app.subRefunds["GW-S"].FinishTime
	app.mu.Unlock()

	// Advance clock by 5s -> late first delivery of settled GW-S via duplicate=true MUST preserve frozen FinishTime!
	setUTC(cur.Add(5 * time.Second))
	for _, okReq := range []map[string]any{
		{"msg_type": "InPreRefund", "hf_seq_id": bg1HF, "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "refund_seq_id": "BG1", "req_seq_id": "BG1", "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "refund_seq_id": "GW-S", "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "refund_seq_id": "GW-S", "duplicate": true, "target": srv.URL},
	} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", okReq); c != 200 || b["ok"] != true {
			t.Fatalf("valid InPreRefund replay %+v failed: %d %+v", okReq, c, b)
		}
	}
	recvMu.Lock()
	gwsLast := allNotices[len(allNotices)-1]
	recvMu.Unlock()
	if gwsLast.seq != "GW-S" || stringValue(gwsLast.payload["finish_time"]) != gwSFinish {
		t.Fatalf("GW-S late duplicate delivery drifted finish_time: got %q want %q", gwsLast.payload["finish_time"], gwSFinish)
	}

	// Negative duplicate InPreRefund cases (including GW-P MUST NOT settle!)
	chBefore, rfBefore, pendBefore = billSnapshot("B-A1")
	recvMu.Lock()
	nBefore = len(allNotices)
	recvMu.Unlock()
	for _, bad := range []map[string]any{
		{"msg_type": "InPreRefund", "bill_no": "B-A1", "amount": "0.20", "org_hf_req_id": d1Rec.HFSeqID, "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "bill_no": "B-A1", "req_seq_id": "R-UNKNOWN", "amount": "0.20", "org_hf_req_id": d1Rec.HFSeqID, "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "refund_seq_id": "BG1", "req_seq_id": "BG2", "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "req_seq_id": "BG1", "hf_seq_id": bg2HF, "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "refund_seq_id": "GW-P", "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "req_seq_id": "GW-S", "duplicate": true, "target": srv.URL},
		{"msg_type": "InPreRefund", "bill_no": "B-B1", "req_seq_id": "BG1", "duplicate": true, "target": srv.URL},
	} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", bad); c != 400 {
			t.Fatalf("invalid duplicate InPreRefund %+v expected 400, got %d %+v", bad, c, b)
		}
	}
	chAfter, rfAfter, pendAfter = billSnapshot("B-A1")
	app.mu.Lock()
	gwPState, gwPSettled := app.subRefunds["GW-P"].TransStat, app.subRefunds["GW-P"].Settled
	app.mu.Unlock()
	recvMu.Lock()
	nAfter = len(allNotices)
	recvMu.Unlock()
	if chAfter != chBefore || rfAfter != rfBefore || pendAfter != pendBefore || nAfter != nBefore || gwPState != "P" || gwPSettled {
		t.Fatalf("rejected duplicate InPreRefund mutated state: gwp=(%s,%v) bal=(%d,%d,%d)->(%d,%d,%d)", gwPState, gwPSettled, chBefore, rfBefore, pendBefore, chAfter, rfAfter, pendAfter)
	}
	// Rejected R-UNKNOWN did not occupy index -> real first background InPreRefund succeeds!
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "bill_no": "B-A1", "req_seq_id": "R-UNKNOWN", "amount": "0.10", "org_hf_req_id": d1Rec.HFSeqID, "target": srv.URL,
	}); c != 200 || b["ok"] != true {
		t.Fatalf("first InPreRefund using rejected R-UNKNOWN failed: %d %+v", c, b)
	}

	// 3. IcsAutoRefund: two equal-amount 0.25 S refunds (ICS1, ICS2) and one F refund (ICS-F)
	for _, seq := range []string{"ICS1", "ICS2"} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "IcsAutoRefund", "bill_no": "B-A1", "req_seq_id": seq, "amount": "0.25", "org_hf_req_id": d1Rec.HFSeqID, "target": srv.URL,
		}); c != 200 {
			t.Fatalf("%s failed: %d %+v", seq, c, b)
		}
	}
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "B-A1", "req_seq_id": "ICS-F", "amount": "0.25", "trans_stat": "F", "org_hf_req_id": d1Rec.HFSeqID, "target": srv.URL,
	}); c != 200 {
		t.Fatalf("ICS-F failed: %d %+v", c, b)
	}
	app.mu.Lock()
	ics1HFR := app.subRefunds["ICS1"].HFReqID
	ics1Ticket := app.subRefunds["ICS1"].TicketID
	ics2HFR := app.subRefunds["ICS2"].HFReqID
	app.mu.Unlock()

	// Replay ICS1 by hf_req_id only; replay ICS-F with trans_stat omitted (must replay F!)
	for _, okReq := range []map[string]any{
		{"msg_type": "IcsAutoRefund", "hf_req_id": ics1HFR, "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "req_seq_id": "ICS-F", "duplicate": true, "target": srv.URL},
	} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", okReq); c != 200 || b["ok"] != true {
			t.Fatalf("valid ICS replay %+v failed: %d %+v", okReq, c, b)
		}
	}
	recvMu.Lock()
	icsFLast := allNotices[len(allNotices)-1]
	recvMu.Unlock()
	if icsFLast.seq != "ICS-F" || stringValue(icsFLast.payload["trans_stat"]) != "F" {
		t.Fatalf("ICS-F omitted trans_stat replay drifted: %+v", icsFLast.payload)
	}

	// Negative duplicate IcsAutoRefund cases
	chBefore, rfBefore, pendBefore = billSnapshot("B-A1")
	recvMu.Lock()
	nBefore = len(allNotices)
	recvMu.Unlock()
	for _, bad := range []map[string]any{
		{"msg_type": "IcsAutoRefund", "bill_no": "B-A1", "amount": "0.25", "org_hf_req_id": d1Rec.HFSeqID, "ticket_id": ics1Ticket, "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "bill_no": "B-A1", "req_seq_id": "I-UNKNOWN", "amount": "0.25", "org_hf_req_id": d1Rec.HFSeqID, "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "req_seq_id": "ICS1", "hf_req_id": ics2HFR, "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "req_seq_id": "ICS1", "ticket_id": "TK-WRONG", "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "req_seq_id": "ICS1", "org_hf_req_id": d2aRec.HFSeqID, "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "req_seq_id": "ICS-F", "trans_stat": "S", "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "req_seq_id": "ICS1", "trans_stat": "F", "duplicate": true, "target": srv.URL},
		{"msg_type": "IcsAutoRefund", "req_seq_id": "BG1", "duplicate": true, "target": srv.URL},
	} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", bad); c != 400 {
			t.Fatalf("invalid duplicate ICS %+v expected 400, got %d %+v", bad, c, b)
		}
	}
	chAfter, rfAfter, pendAfter = billSnapshot("B-A1")
	recvMu.Lock()
	nAfter = len(allNotices)
	recvMu.Unlock()
	if chAfter != chBefore || rfAfter != rfBefore || pendAfter != pendBefore || nAfter != nBefore {
		t.Fatalf("rejected duplicate ICS mutated state")
	}
	// Rejected I-UNKNOWN did not occupy index -> real first ICS succeeds!
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "B-A1", "req_seq_id": "I-UNKNOWN", "amount": "0.10", "org_hf_req_id": d1Rec.HFSeqID, "target": srv.URL,
	}); c != 200 || b["ok"] != true {
		t.Fatalf("first ICS using rejected I-UNKNOWN failed: %d %+v", c, b)
	}

	// 4. Concurrency: simultaneous duplicate replays + simultaneous first deduction with same req_seq_id
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
				"msg_type": "AutomaticDeduction", "bill_no": "B-B1", "req_seq_id": "CONC-DED", "amount": "1.00", "target": srv.URL,
			})
			if c != 200 || b["ok"] != true {
				t.Errorf("concurrent same-seq deduction failed: %d %+v", c, b)
			}
		}()
	}
	wg.Wait()
	bBCharge, _, _ := billSnapshot("B-B1")
	if bBCharge != 100 {
		t.Fatalf("concurrent same-seq deduction charged %d fen, want 100", bBCharge)
	}
}

func TestV27_R03_HostingType1RequestTypeStrictnessAndR4Compat(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	m1, m2 := "6666000100000001", "6666000100000002"
	day1, day2 := "20261120", "20261121"

	var mu sync.Mutex
	ledger := map[string]int{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		if err := verifyRaw(raw, r.Form.Get("sign"), app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		mu.Lock()
		ledger[stringValue(d["huifu_id"])+"|"+stringValue(d["req_date"])+"|"+stringValue(d["req_seq_id"])]++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(d["req_seq_id"])))
	}))
	defer receiver.Close()

	// 1. Explicit invalid request_type MUST be rejected BOTH with and without trans_type before allocating order
	badScenes := []struct {
		label string
		val   any
	}{
		{"X", "X"},
		{"int7", 7},
		{"null", nil},
		{"empty", ""},
		{"bool", false},
		{"array", []any{"M"}},
		{"object", map[string]any{"v": "M"}},
		{"lower-m", "m"},
		{"lower-p", "p"},
		{"pad-P", " P "},
		{"pad-M", " M "},
	}

	for _, withChan := range []bool{true, false} {
		for idx, bs := range badScenes {
			seq := fmt.Sprintf("V27-R03-%t-%d-%s", withChan, idx, bs.label)
			hData, _ := json.Marshal(map[string]any{"project_id": "P", "project_title": "T", "request_type": bs.val})
			req := map[string]any{
				"huifu_id": m1, "req_date": day1, "req_seq_id": seq,
				"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": seq,
				"hosting_data": string(hData),
				"notify_url":   receiver.URL,
			}
			if withChan {
				req["trans_type"] = "ONLINE_PAY_B2C,U_JSAPI"
			}
			bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
			assertDataCode(t, app, bad, "LS200009")
			if stringValue(bad.Data["pre_order_id"]) != "" {
				t.Fatalf("%s allocated pre_order_id: %+v", seq, bad.Data)
			}
			qMiss := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
				"huifu_id": m1, "req_date": day1, "req_seq_id": "QM-" + seq,
				"org_req_date": day1, "org_req_seq_id": seq,
			})
			assertDataCode(t, app, qMiss, "LS000004")

			// Same req_seq_id corrected to valid M succeeds!
			fixReq := copyMap(req)
			fixReq["hosting_data"] = `{"project_id":"P","project_title":"T","request_type":"M"}`
			okRes := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", fixReq)
			assertDataCode(t, app, okRes, "00000000")
			pid := stringValue(okRes.Data["pre_order_id"])
			// Replay preserves pre_order_id; mutating back to bad scene returns LS000006 without corrupting order
			rep := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", fixReq)
			if stringValue(rep.Data["pre_order_id"]) != pid {
				t.Fatalf("%s replay pre_order_id changed", seq)
			}
			assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req), "LS000006")
			if c, _ := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s confirm failed", seq)
			}
			qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
				"huifu_id": m1, "req_date": day1, "req_seq_id": "QS-" + seq,
				"org_req_date": day1, "org_req_seq_id": seq,
			})
			wantPay := "A_JSAPI"
			if withChan {
				wantPay = "U_JSAPI"
			}
			if stringValue(qs.Data["trans_stat"]) != "S" || stringValue(qs.Data["pay_type"]) != wantPay {
				t.Fatalf("%s query got stat=%q pay=%q want S/%s", seq, qs.Data["trans_stat"], qs.Data["pay_type"], wantPay)
			}
		}
	}

	// 2. Positive controls: omitted request_type + omitted trans_type (plain -> A_JSAPI, with wx_data -> T_JSAPI), P -> ONLINE_PAY_B2C, cross-merchant & cross-date isolation
	for _, tc := range []struct {
		seq     string
		mid     string
		day     string
		hData   string
		chanVal string
		wxData  string
		wantPay string
	}{
		{"V27-R03-POS-OMIT", m1, day1, `{"project_id":"P","project_title":"T"}`, "", "", "A_JSAPI"},
		{"V27-R03-POS-OMIT", m2, day1, `{"project_id":"P","project_title":"T"}`, "", `{"attach":"wx"}`, "T_JSAPI"},
		{"V27-R03-POS-OMIT", m1, day2, `{"project_id":"P","project_title":"T","request_type":"P"}`, "ONLINE_PAY_B2C,U_JSAPI", "", "ONLINE_PAY_B2C"},
	} {
		req := map[string]any{
			"huifu_id": tc.mid, "req_date": tc.day, "req_seq_id": tc.seq,
			"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": tc.seq,
			"hosting_data": tc.hData, "notify_url": receiver.URL,
		}
		if tc.chanVal != "" {
			req["trans_type"] = tc.chanVal
		}
		if tc.wxData != "" {
			req["wx_data"] = tc.wxData
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, pre, "00000000")
		if c, _ := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pre.Data["pre_order_id"]}); c != 200 {
			t.Fatalf("confirm failed")
		}
		qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": tc.mid, "req_date": tc.day, "req_seq_id": "Q-" + tc.mid + "-" + tc.day,
			"org_req_date": tc.day, "org_req_seq_id": tc.seq,
		})
		if stringValue(qs.Data["pay_type"]) != tc.wantPay {
			t.Fatalf("%s/%s/%s pay_type=%q want %q", tc.mid, tc.day, tc.seq, qs.Data["pay_type"], tc.wantPay)
		}
	}

	// 3. Explicit legacy r4 mode retains historical behavior
	r4App, err := NewAppWithOptions(AppOptions{DataDir: t.TempDir(), Ephemeral: true, LegacyR4Compat: true})
	if err != nil {
		t.Fatal(err)
	}
	r4GW := r4App.gatewayHandler()
	r4Res := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"huifu_id": m1, "req_date": day1, "req_seq_id": "V27-R03-R4-COMPAT",
		"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": "r4",
		"hosting_data": `{"project_id":"P","project_title":"T","request_type":"X"}`,
		"trans_type":   "ONLINE_PAY_B2C,U_JSAPI",
	})
	assertDataCode(t, r4App, r4Res, "00000000")
}

func TestV27_R04_AggregationDelayedFundsConsistency(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261120"

	var mu sync.Mutex
	payNotices := map[string]int{}
	closeNotices := map[string]int{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		if err := verifyRaw(raw, r.Form.Get("sign"), app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		seq := stringValue(d["req_seq_id"])
		mu.Lock()
		if stringValue(d["close_stat"]) != "" {
			closeNotices[seq]++
		} else if stringValue(d["trans_type"]) != "TRANS_REFUND" {
			payNotices[seq]++
		}
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
	}))
	defer receiver.Close()

	// 1. Delayed Y unpaid close F: create(P), query(P), query(F), create-replay(F) must ALL report unconfirm_amt="0.00"
	unpaidReq := map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V27-R04-DELAY-F",
		"trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "delay unpaid",
		"delay_acct_flag": "Y", "method_expand": `{"sub_openid":"sub-r04-f"}`, "notify_url": receiver.URL,
	}
	c1 := postGateway(t, app, gw, "/v4/trade/payment/create", unpaidReq)
	assertDataCode(t, app, c1, "00000100")
	hfF := stringValue(c1.Data["hf_seq_id"])
	payInfoF := stringValue(c1.Data["pay_info"])
	qpF := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hfF})
	if stringValue(c1.Data["unconfirm_amt"]) != "0.00" || stringValue(qpF.Data["unconfirm_amt"]) != "0.00" {
		t.Fatalf("P delayed unconfirm_amt mismatch: create=%q query=%q", c1.Data["unconfirm_amt"], qpF.Data["unconfirm_amt"])
	}
	postAdminJSON(t, app, ctrl, "/__admin/clock/advance", map[string]any{"seconds": 65})
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "CL-V27-R04-F",
		"org_req_date": day, "org_req_seq_id": "V27-R04-DELAY-F",
	}), "00000000")
	for i := 0; i < 2; i++ {
		postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": fmt.Sprintf("CLQ-R04-%d", i),
			"org_req_date": day, "org_req_seq_id": "V27-R04-DELAY-F",
		})
	}
	qf := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hfF})
	repF := postGateway(t, app, gw, "/v4/trade/payment/create", unpaidReq)
	if stringValue(qf.Data["trans_stat"]) != "F" || stringValue(repF.Data["trans_stat"]) != "F" ||
		stringValue(qf.Data["unconfirm_amt"]) != "0.00" || stringValue(repF.Data["unconfirm_amt"]) != "0.00" ||
		stringValue(qf.Data["unfreeze_amt"]) != "0.00" || stringValue(repF.Data["hf_seq_id"]) != hfF || stringValue(repF.Data["pay_info"]) != payInfoF {
		t.Fatalf("F delayed mismatch: qf=%+v repF=%+v", qf.Data, repF.Data)
	}
	mu.Lock()
	if payNotices["V27-R04-DELAY-F"] != 0 || closeNotices["CL-V27-R04-F"] != 1 {
		mu.Unlock()
		t.Fatalf("F notice counts wrong: pay=%d close=%d", payNotices["V27-R04-DELAY-F"], closeNotices["CL-V27-R04-F"])
	}
	mu.Unlock()

	// 2. Delayed Y paid S -> partial refund P (1.00) -> partial refund S (0.60) -> full refund S (0.00)
	paidReq := map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V27-R04-DELAY-S",
		"trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "delay paid",
		"delay_acct_flag": "Y", "method_expand": `{"sub_openid":"sub-r04-s"}`, "notify_url": receiver.URL,
	}
	cS := postGateway(t, app, gw, "/v4/trade/payment/create", paidReq)
	hfS := stringValue(cS.Data["hf_seq_id"])
	payInfoS := stringValue(cS.Data["pay_info"])
	if stringValue(cS.Data["unconfirm_amt"]) != "0.00" {
		t.Fatalf("initial P create unconfirm_amt=%q want 0.00", cS.Data["unconfirm_amt"])
	}
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hfS})
	qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hfS})
	repS := postGateway(t, app, gw, "/v4/trade/payment/create", paidReq)
	if stringValue(qs.Data["trans_stat"]) != "S" || stringValue(qs.Data["unconfirm_amt"]) != "1.00" ||
		stringValue(repS.Data["unconfirm_amt"]) != "1.00" || stringValue(repS.Data["pay_info"]) != payInfoS {
		t.Fatalf("S delayed mismatch: qs=%+v repS=%+v", qs.Data, repS.Data)
	}
	// Refund 0.40 -> P keeps unconfirm_amt 1.00; S lowers both query & replay to 0.60
	rf1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "RF-R04-1",
		"org_req_date": day, "org_req_seq_id": "V27-R04-DELAY-S", "ord_amt": "0.40",
	})
	assertDataCode(t, app, rf1, "00000100")
	qRP := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hfS})
	repRP := postGateway(t, app, gw, "/v4/trade/payment/create", paidReq)
	if stringValue(qRP.Data["unconfirm_amt"]) != "1.00" || stringValue(repRP.Data["unconfirm_amt"]) != "1.00" {
		t.Fatalf("during P refund unconfirm_amt mismatch: q=%q rep=%q", qRP.Data["unconfirm_amt"], repRP.Data["unconfirm_amt"])
	}
	for i := 0; i < 2; i++ {
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": h, "org_hf_seq_id": rf1.Data["hf_seq_id"]})
	}
	qRS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hfS})
	repRS := postGateway(t, app, gw, "/v4/trade/payment/create", paidReq)
	if stringValue(qRS.Data["unconfirm_amt"]) != "0.60" || stringValue(repRS.Data["unconfirm_amt"]) != "0.60" {
		t.Fatalf("after 0.40 S refund unconfirm_amt mismatch: q=%q rep=%q", qRS.Data["unconfirm_amt"], repRS.Data["unconfirm_amt"])
	}
	// Refund remaining 0.60 -> S lowers both query & replay to 0.00
	rf2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "RF-R04-2",
		"org_req_date": day, "org_req_seq_id": "V27-R04-DELAY-S", "ord_amt": "0.60",
	})
	assertDataCode(t, app, rf2, "00000100")
	for i := 0; i < 2; i++ {
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": h, "org_hf_seq_id": rf2.Data["hf_seq_id"]})
	}
	qFull := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hfS})
	repFull := postGateway(t, app, gw, "/v4/trade/payment/create", paidReq)
	if stringValue(qFull.Data["unconfirm_amt"]) != "0.00" || stringValue(repFull.Data["unconfirm_amt"]) != "0.00" {
		t.Fatalf("after full refund unconfirm_amt mismatch: q=%q rep=%q", qFull.Data["unconfirm_amt"], repFull.Data["unconfirm_amt"])
	}

	// 3. Immediate N control & U_MICROPAY special projection preserved
	immReq := map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V27-R04-IMM-N",
		"trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "imm",
		"delay_acct_flag": "N", "method_expand": `{"sub_openid":"sub-r04-n"}`,
	}
	cN := postGateway(t, app, gw, "/v4/trade/payment/create", immReq)
	if _, has := cN.Data["unconfirm_amt"]; has {
		t.Fatalf("immediate N T_JSAPI should omit unconfirm_amt: %+v", cN.Data)
	}
	upMicro := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V27-R04-UPM",
		"trade_type": "U_MICROPAY", "trans_amt": "0.10", "goods_desc": "upm",
		"method_expand": `{"auth_code":"281000000000000099"}`, "terminal_device_data": `{"device_ip":"10.0.0.1"}`,
	})
	if stringValue(upMicro.Data["unconfirm_amt"]) != "0.09" {
		t.Fatalf("instant U_MICROPAY unconfirm_amt=%q want 0.09", upMicro.Data["unconfirm_amt"])
	}
}

func TestV27_R05_KACRawByteZeroPrefixACKAndRetry(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "xdg"))
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	app.notifyMaxAttempt = 2

	// 1. Direct KAC delivery across all 5 msg_types: bad leading byte (space/newline/BOM) -> good 2nd attempt => 2 real hits, identical signed bytes, 1 ledger credit!
	msgTypes := []string{subNotifyMsgBindCard, subNotifyMsgRelease, subNotifyMsgDeduction, subNotifyMsgInPreRef, subNotifyMsgIcsRef}
	badFirstBodies := []string{" RECV_ORD_ID", "\nRECV_ORD_ID", " \nRECV_ORD_IDaccepted", "\xef\xbb\xbfRECV_ORD_ID", "recv_ord_id"}

	for idx, mt := range msgTypes {
		payload, entityID, err := app.replaySubscriptionNotifyPayload(mt)
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		var seenRaw, seenSig []string
		ledger := map[string]int{}
		badFirst := badFirstBodies[idx]
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			raw := r.Form.Get("resp_data")
			sig := r.Form.Get("sign")
			if err := verifyRaw(raw, sig, app.creds.GatewayPublic); err != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			sum := sha256.Sum256([]byte(raw))
			evKey := mt + "|" + hex.EncodeToString(sum[:])
			mu.Lock()
			seenRaw = append(seenRaw, raw)
			seenSig = append(seenSig, sig)
			attemptNo := len(seenRaw)
			if ledger[evKey] == 0 {
				ledger[evKey] = 1
			}
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			if attemptNo == 1 {
				_, _ = w.Write([]byte(badFirst))
				return
			}
			_, _ = w.Write([]byte("RECV_ORD_IDaccepted\n"))
		}))
		deliv, derr := app.deliverKACNotification(entityID, srv.URL, payload, false)
		srv.Close()
		if derr != nil || deliv.Status != "delivered" || len(deliv.Attempts) != 2 {
			t.Fatalf("%s bad-then-good failed: err=%v status=%s attempts=%d (%+v)", mt, derr, deliv.Status, len(deliv.Attempts), deliv.Attempts)
		}
		if deliv.Attempts[0].Status != "ack_mismatch" || deliv.Attempts[1].Status != "ack" || deliv.Attempts[0].Diagnosis == "" {
			t.Fatalf("%s attempt transitions unexpected: %+v", mt, deliv.Attempts)
		}
		if len(seenRaw) != 2 || seenRaw[0] != seenRaw[1] || seenSig[0] != seenSig[1] || len(ledger) != 1 {
			t.Fatalf("%s receiver trace mismatch: hits=%d ledger=%d", mt, len(seenRaw), len(ledger))
		}
	}

	// 2. Persistent bad leading whitespace/BOM/case/non-200 MUST fail delivery and CLI must exit non-zero
	dataDir := filepath.Join(tmp, "cli-data")
	for _, tc := range []struct {
		label  string
		code   int
		body   string
		wantOK bool
	}{
		{"bare", 200, "RECV_ORD_ID", true},
		{"suffix", 200, "RECV_ORD_IDaccepted", true},
		{"trailing-nl", 200, "RECV_ORD_IDaccepted\n", true},
		{"leading-sp-nl", 200, " \nRECV_ORD_IDaccepted", false},
		{"bom", 200, "\xef\xbb\xbfRECV_ORD_ID", false},
		{"lowercase", 200, "recv_ord_id", false},
		{"ok", 200, "OK", false},
		{"http-503", 503, "RECV_ORD_ID", false},
		{"http-201", 201, "RECV_ORD_ID", false},
	} {
		var hits int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&hits, 1)
			w.WriteHeader(tc.code)
			_, _ = w.Write([]byte(tc.body))
		}))
		repDir := filepath.Join(tmp, "cli-rep-"+tc.label)
		err := run([]string{
			"replay", "--kind", "subscription-notify", "--msg-type", "AutomaticDeduction",
			"--data-dir", dataDir, "--target", srv.URL, "--attempts", "2", "--retry-ms", "0", "--report-dir", repDir,
		})
		srv.Close()
		if tc.wantOK {
			if err != nil || atomic.LoadInt32(&hits) != 1 {
				t.Fatalf("CLI %s expected ok in 1 attempt, got err=%v hits=%d", tc.label, err, hits)
			}
		} else {
			if err == nil || atomic.LoadInt32(&hits) != 2 {
				t.Fatalf("CLI %s expected failure after 2 attempts, got err=%v hits=%d", tc.label, err, hits)
			}
		}
	}

	// 3. Preserve DouGong exact ACK (reject bare prefix & trailing newline) and Webhook 2xx
	for _, dgCase := range []struct {
		label  string
		fmtAck func(seq string) string
		wantOK bool
	}{
		{"dg-bare", func(seq string) string { return "RECV_ORD_ID" }, false},
		{"dg-trailing-nl", func(seq string) string { return "RECV_ORD_ID_" + seq + "\n" }, false},
		{"dg-exact", func(seq string) string { return "RECV_ORD_ID_" + seq }, true},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = r.ParseForm()
			var d map[string]any
			_ = json.Unmarshal([]byte(r.Form.Get("resp_data")), &d)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(dgCase.fmtAck(stringValue(d["req_seq_id"]))))
		}))
		err := run([]string{
			"replay", "--kind", "notify", "--data-dir", dataDir, "--target", srv.URL,
			"--attempts", "2", "--retry-ms", "0", "--report-dir", filepath.Join(tmp, "dg-"+dgCase.label),
		})
		srv.Close()
		if dgCase.wantOK && err != nil {
			t.Fatalf("%s expected ok, got %v", dgCase.label, err)
		}
		if !dgCase.wantOK && err == nil {
			t.Fatalf("%s expected failure", dgCase.label)
		}
	}

	whKey := "local-sandbox-webhook-key-000032"
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		sum := md5.Sum(append(body, []byte(whKey)...))
		if r.URL.Query().Get("sign") != strings.ToUpper(hex.EncodeToString(sum[:])) {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}))
	defer whSrv.Close()
	if err := run([]string{
		"replay", "--kind", "webhook", "--target", whSrv.URL, "--webhook-endpoint-key", whKey,
		"--report-dir", filepath.Join(tmp, "wh-202"),
	}); err != nil {
		t.Fatalf("webhook 202 expected ok, got %v", err)
	}
}

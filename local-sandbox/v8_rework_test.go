package main

import (
	"crypto/rsa"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func verifyRsaPayload(t *testing.T, pub *rsa.PublicKey, respDataStr, signStr string) map[string]any {
	t.Helper()
	if err := verifyRaw(respDataStr, signStr, pub); err != nil {
		t.Fatalf("signature verify failed: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(respDataStr), &out); err != nil {
		t.Fatalf("unmarshal resp_data: %v", err)
	}
	return out
}

func TestV8HostingMergePayEndToEndAndValidation(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var notifyMu sync.Mutex
	var notifyPayloads []map[string]any
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		respData := r.FormValue("resp_data")
		sign := r.FormValue("sign")
		var decoded map[string]any
		if err := verifyRaw(respData, sign, app.creds.GatewayPublic); err != nil {
			http.Error(w, "bad sign", http.StatusBadRequest)
			return
		}
		_ = json.Unmarshal([]byte(respData), &decoded)
		notifyMu.Lock()
		notifyPayloads = append(notifyPayloads, decoded)
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	huifuID := "6666000100000001"
	reqDate := "20261118"

	// Negative validations on merge preorder
	badCases := []struct {
		name string
		data map[string]any
	}{
		{
			name: "missing_sub_orders",
			data: map[string]any{
				"req_date": reqDate, "req_seq_id": "MP-BAD-1", "huifu_id": huifuID,
				"trans_amt": "1.00", "goods_desc": "bad merge", "pre_order_type": "1",
				"merge_pay_flag": "Y",
				"hosting_data":   `{"project_title":"M","project_id":"PJ_M"}`,
			},
		},
		{
			name: "single_sub_order_rejected",
			data: map[string]any{
				"req_date": reqDate, "req_seq_id": "MP-BAD-2", "huifu_id": huifuID,
				"trans_amt": "1.00", "goods_desc": "bad merge", "pre_order_type": "1",
				"merge_pay_flag": "Y",
				"sub_orders_request": compactJSONString([]map[string]any{
					{"sub_req_seq_id": "S1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "1.00"},
				}),
				"hosting_data": `{"project_title":"M","project_id":"PJ_M"}`,
			},
		},
		{
			name: "sum_mismatch_rejected",
			data: map[string]any{
				"req_date": reqDate, "req_seq_id": "MP-BAD-3", "huifu_id": huifuID,
				"trans_amt": "1.00", "goods_desc": "bad merge", "pre_order_type": "1",
				"merge_pay_flag": "Y",
				"sub_orders_request": compactJSONString([]map[string]any{
					{"sub_req_seq_id": "S1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30"},
					{"sub_req_seq_id": "S2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.69"},
				}),
				"hosting_data": `{"project_title":"M","project_id":"PJ_M"}`,
			},
		},
		{
			name: "multi_pay_way_incompatible",
			data: map[string]any{
				"req_date": reqDate, "req_seq_id": "MP-BAD-4", "huifu_id": huifuID,
				"trans_amt": "1.00", "goods_desc": "bad merge", "pre_order_type": "1",
				"merge_pay_flag": "Y", "multi_pay_way_flag": "Y",
				"sub_orders_request": compactJSONString([]map[string]any{
					{"sub_req_seq_id": "S1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30"},
					{"sub_req_seq_id": "S2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
				}),
				"hosting_data": `{"project_title":"M","project_id":"PJ_M"}`,
			},
		},
		{
			name: "douyin_pre_order_type_4_rejected",
			data: map[string]any{
				"req_date": reqDate, "req_seq_id": "MP-BAD-5", "huifu_id": huifuID,
				"trans_amt": "1.00", "goods_desc": "bad merge", "pre_order_type": "4",
				"merge_pay_flag": "Y", "dy_data": `{"sub_appid":"dy1"}`,
				"sub_orders_request": compactJSONString([]map[string]any{
					{"sub_req_seq_id": "S1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30"},
					{"sub_req_seq_id": "S2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
				}),
			},
		},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", tc.data)
			if stringValue(resp.Data["resp_code"]) == "00000000" {
				t.Fatalf("%s unexpectedly succeeded: %+v", tc.name, resp.Data)
			}
		})
	}

	// Valid 0.30 + 0.70 merge preorder
	subsJSON := compactJSONString([]map[string]any{
		{"sub_req_seq_id": "MSUB-01", "sub_huifu_id": "6666000100000011", "sub_acct_id": "A000011", "sub_trans_amt": "0.30", "delay_acct_flag": "N", "sub_remark": "child-one"},
		{"sub_req_seq_id": "MSUB-02", "sub_huifu_id": "6666000100000012", "sub_acct_id": "A000012", "sub_trans_amt": "0.70", "delay_acct_flag": "N", "sub_remark": "child-two"},
	})
	preReq := map[string]any{
		"req_date": reqDate, "req_seq_id": "MP-OK-1", "huifu_id": huifuID,
		"trans_amt": "1.00", "goods_desc": "merge goods", "pre_order_type": "1",
		"merge_pay_flag": "Y", "sub_orders_request": subsJSON,
		"notify_url":   notifySrv.URL,
		"hosting_data": `{"project_title":"Merge","project_id":"PJ_MERGE"}`,
	}
	pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", preReq)
	assertDataCode(t, app, pre, "00000000")
	preOrderID := stringValue(pre.Data["pre_order_id"])

	// Concurrent reuse of same sub_req_seq_id on a different merge parent must allow at most once (actually 0 here since MSUB-01 already taken!)
	dupSub := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": reqDate, "req_seq_id": "MP-DUP-SUB", "huifu_id": huifuID,
		"trans_amt": "1.00", "goods_desc": "dup sub", "pre_order_type": "1",
		"merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "MSUB-01", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30"},
			{"sub_req_seq_id": "MSUB-03", "sub_huifu_id": "6666000100000013", "sub_trans_amt": "0.70"},
		}),
		"hosting_data": `{"project_title":"Merge","project_id":"PJ_MERGE"}`,
	})
	if stringValue(dupSub.Data["resp_code"]) == "00000000" {
		t.Fatalf("reusing sub_req_seq_id across different merge parent must fail: %+v", dupSub.Data)
	}

	// Confirm payment success via admin endpoint
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"req_seq_id": "MP-OK-1", "pre_order_id": preOrderID}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("confirm failed %d: %+v", code, body)
	}

	// Queryorderinfo -> verify sub_orders_response + trigger payment notify
	q1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": reqDate, "req_seq_id": "MP-Q1", "huifu_id": huifuID,
		"org_req_date": reqDate, "org_req_seq_id": "MP-OK-1",
	})
	assertDataCode(t, app, q1, "00000000")
	var qSubs []map[string]any
	if err := json.Unmarshal([]byte(stringValue(q1.Data["sub_orders_response"])), &qSubs); err != nil {
		t.Fatalf("decode query sub_orders_response: %v (%v)", err, q1.Data["sub_orders_response"])
	}
	if len(qSubs) != 2 || stringValue(qSubs[0]["sub_trans_amt"]) != "0.30" || stringValue(qSubs[1]["sub_trans_amt"]) != "0.70" || stringValue(qSubs[0]["sub_hf_seq_id"]) == "" {
		t.Fatalf("unexpected query sub_orders_response: %+v", qSubs)
	}

	// Check payment notify carried sub_orders_response with sub_trams_amt and is_div="0"
	notifyMu.Lock()
	var payNotify map[string]any
	for _, n := range notifyPayloads {
		if stringValue(n["req_seq_id"]) == "MP-OK-1" {
			payNotify = n
		}
	}
	notifyMu.Unlock()
	if payNotify == nil {
		t.Fatalf("expected payment notify for MP-OK-1")
	}
	var pnSubs []map[string]any
	if err := json.Unmarshal([]byte(stringValue(payNotify["sub_orders_response"])), &pnSubs); err != nil {
		t.Fatalf("decode notify sub_orders_response: %v", err)
	}
	if len(pnSubs) != 2 || stringValue(pnSubs[0]["sub_trams_amt"]) != "0.30" || stringValue(pnSubs[0]["is_div"]) != "0" {
		t.Fatalf("payment notify sub_orders_response mismatch: %+v", pnSubs)
	}

	// Parent-only htRefund MUST be rejected without side effects
	parentOnlyRf := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": reqDate, "req_seq_id": "MP-RF-PARENT-ONLY", "huifu_id": huifuID,
		"ord_amt": "0.30", "org_req_date": reqDate, "org_req_seq_id": "MP-OK-1",
	})
	if stringValue(parentOnlyRf.Data["resp_code"]) == "00000000" {
		t.Fatalf("parent-only merge refund must be rejected: %+v", parentOnlyRf.Data)
	}

	// Valid partial refund on sub1 (0.20 of 0.30) + idempotent replay
	sub1HF := stringValue(qSubs[0]["sub_hf_seq_id"])
	sub2HF := stringValue(qSubs[1]["sub_hf_seq_id"])
	rf1Req := map[string]any{
		"req_date": reqDate, "req_seq_id": "MP-RF-1", "huifu_id": huifuID,
		"ord_amt": "0.20", "org_req_date": reqDate, "org_req_seq_id": "MP-OK-1",
		"notify_url": notifySrv.URL,
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "MRF-S1-1", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.20", "org_sub_req_date": reqDate, "org_sub_hf_seq_id": sub1HF, "sub_remark": "p1"},
		}),
	}
	rf1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rf1Req)
	assertDataCode(t, app, rf1, "00000000")
	rf1Replay := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rf1Req)
	assertDataCode(t, app, rf1Replay, "00000000")

	// Over sub-order remaining balance (0.20 pending + 0.15 > 0.30) MUST fail without affecting balance!
	overSub := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": reqDate, "req_seq_id": "MP-RF-OVER", "huifu_id": huifuID,
		"ord_amt": "0.15", "org_req_date": reqDate, "org_req_seq_id": "MP-OK-1",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "MRF-S1-OVER", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.15", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "MSUB-01"},
		}),
	})
	if stringValue(overSub.Data["resp_code"]) == "00000000" {
		t.Fatalf("over sub-order balance refund must fail: %+v", overSub.Data)
	}

	// Remaining 0.10 on sub1 + 0.70 on sub2 in another refund succeeds
	rf2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": reqDate, "req_seq_id": "MP-RF-2", "huifu_id": huifuID,
		"ord_amt": "0.80", "org_req_date": reqDate, "org_req_seq_id": "MP-OK-1",
		"notify_url": notifySrv.URL,
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "MRF-S1-2", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.10", "org_sub_req_date": reqDate, "org_sub_hf_seq_id": sub1HF},
			{"sub_req_date": reqDate, "sub_req_seq_id": "MRF-S2-1", "sub_huifu_id": "6666000100000012", "sub_ord_amt": "0.70", "org_sub_req_date": reqDate, "org_sub_hf_seq_id": sub2HF},
		}),
	})
	assertDataCode(t, app, rf2, "00000000")

	// Settle rf1 and rf2 via queryRefundInfo x2 -> verify sub_orders_response + refund notify
	for _, rfSeq := range []string{"MP-RF-1", "MP-RF-2"} {
		postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": reqDate, "req_seq_id": "Q1-" + rfSeq, "huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": rfSeq,
		})
		rfq := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": reqDate, "req_seq_id": "Q2-" + rfSeq, "huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": rfSeq,
		})
		assertDataCode(t, app, rfq, "00000000")
		if stringValue(rfq.Data["trans_stat"]) != "S" {
			t.Fatalf("%s expected trans_stat S: %+v", rfSeq, rfq.Data)
		}
		var rfSubs []map[string]any
		if err := json.Unmarshal([]byte(stringValue(rfq.Data["sub_orders_response"])), &rfSubs); err != nil || len(rfSubs) == 0 {
			t.Fatalf("%s missing refund sub_orders_response: %v %+v", rfSeq, err, rfq.Data)
		}
	}
	notifyMu.Lock()
	var rf1Notify map[string]any
	for _, n := range notifyPayloads {
		if stringValue(n["req_seq_id"]) == "MP-RF-1" {
			rf1Notify = n
		}
	}
	notifyMu.Unlock()
	if rf1Notify == nil || stringValue(rf1Notify["sub_orders_response"]) == "" {
		t.Fatalf("expected refund notify with sub_orders_response for MP-RF-1, got %+v", rf1Notify)
	}

	// Concurrent same sub_req_seq_id collision check across separate merge orders
	var wg sync.WaitGroup
	var okCount int
	var okMu sync.Mutex
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
				"req_date": reqDate, "req_seq_id": fmt.Sprintf("MP-CONC-%d", idx), "huifu_id": huifuID,
				"trans_amt": "1.00", "goods_desc": "conc merge", "pre_order_type": "1",
				"merge_pay_flag": "Y",
				"sub_orders_request": compactJSONString([]map[string]any{
					{"sub_req_seq_id": "CONC-SUB-SAME", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.40"},
					{"sub_req_seq_id": fmt.Sprintf("CONC-SUB-B-%d", idx), "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.60"},
				}),
				"hosting_data": `{"project_title":"Conc","project_id":"PJ_CONC"}`,
			})
			if stringValue(r.Data["resp_code"]) == "00000000" {
				okMu.Lock()
				okCount++
				okMu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if okCount != 1 {
		t.Fatalf("concurrent duplicate sub_req_seq_id allowed %d times, want 1", okCount)
	}
}

func TestV8AggregationReplayAndHostingTimeExpireStability(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	// P1 #2: T_JSAPI replay preserves pay_info & hf_seq_id
	jsapiReq := map[string]any{
		"req_seq_id": "V8-TJSAPI-1", "req_date": reqDate, "huifu_id": huifuID,
		"trade_type": "T_JSAPI", "trans_amt": "0.88", "goods_desc": "jsapi replay",
		"method_expand": `{"sub_appid":"wx123","sub_openid":"op123"}`,
	}
	first := postGateway(t, app, gw, "/v4/trade/payment/create", jsapiReq)
	replay := postGateway(t, app, gw, "/v4/trade/payment/create", jsapiReq)
	if stringValue(replay.Data["resp_desc"]) != "idempotent replay" {
		t.Fatalf("expected idempotent replay desc, got %+v", replay.Data)
	}
	if stringValue(first.Data["pay_info"]) == "" || stringValue(replay.Data["pay_info"]) != stringValue(first.Data["pay_info"]) || stringValue(replay.Data["hf_seq_id"]) != stringValue(first.Data["hf_seq_id"]) {
		t.Fatalf("T_JSAPI replay lost pay_info or stability: first=%+v replay=%+v", first.Data, replay.Data)
	}

	// P2 #5: Hosting H5 preorder omitted time_expire -> 10 min default, never resets after clock advance
	hReq := map[string]any{
		"req_date": reqDate, "req_seq_id": "V8-H5-EXPIRE", "huifu_id": huifuID,
		"trans_amt": "1.50", "goods_desc": "h5 expire check", "pre_order_type": "1",
		"hosting_data": `{"project_title":"H5","project_id":"PJ_H5","request_type":"M"}`,
	}
	h1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", hReq)
	assertDataCode(t, app, h1, "00000000")
	expire1 := stringValue(h1.Data["time_expire"])
	if len(expire1) != 14 || stringValue(h1.Data["goods_desc"]) != "h5 expire check" || len(stringValue(h1.Data["current_time"])) != 14 {
		t.Fatalf("hosting preorder missing default time_expire/goods_desc/current_time: %+v", h1.Data)
	}
	advCode, _ := postAdminJSON(t, app, ctrl, "/__admin/clock/advance", map[string]any{"seconds": 120})
	if advCode != http.StatusOK {
		t.Fatalf("clock advance failed: %d", advCode)
	}

	h2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", hReq)
	assertDataCode(t, app, h2, "00000000")
	if stringValue(h2.Data["time_expire"]) != expire1 || stringValue(h2.Data["goods_desc"]) != "h5 expire check" || stringValue(h2.Data["current_time"]) == "" {
		t.Fatalf("hosting preorder replay shifted time_expire or lost fields: h1=%+v h2=%+v", h1.Data, h2.Data)
	}
}

func TestV8BillReleaseExplicitTargetVsFallback(t *testing.T) {
	app := newTestApp(t)
	// Calibrate sandbox clock past RV-NEW's release date (20270118) for due-bill release semantics.
	app.nowFn = func() time.Time { return time.Date(2027, 1, 20, 12, 0, 0, 0, time.Local) }
	gw := app.gatewayHandler()
	var pushes []string
	var pushMu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		data := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		pushMu.Lock()
		pushes = append(pushes, stringValue(data["bill_no"])+"="+stringValue(data["bill_amt"]))
		pushMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_REL"))
	}))
	defer srv.Close()
	app.subNotifyTargets = []string{srv.URL}

	open := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "RV-OPEN", "req_date": "20261118", "project_no": "PJ_SUB_V8", "template_id": "TPL1",
		"bind_card_method": "2", "bill_nos": "RV-B1;RV-B2", "card_name": "张三", "bank_id": "ICBC",
		"cert_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
	}, nil, false)
	if stringValue(open.Data["resp_code"]) != "00000000" {
		t.Fatalf("subscription/open failed: %+v", open.Data)
	}
	mpNo := stringValue(open.Data["multi_period_no"])
	if _, _, err := app.applyAndBuildBillRelease(mpNo, "RV-B1", "", false); err != nil {
		t.Fatalf("release RV-B1: %v", err)
	}

	// Explicit bill_no="RV-NEW", amount="4.00" MUST create/release RV-NEW and NOT touch RV-B2 (10.00 WAIT_RELEASE)
	payload, entityID, err := app.applyAndBuildBillRelease(mpNo, "RV-NEW", "4.00", false)
	if err != nil {
		t.Fatalf("explicit BillRelease RV-NEW failed: %v", err)
	}
	if entityID != "RV-NEW" || stringValue(payload["bill_no"]) != "RV-NEW" || stringValue(payload["bill_amt"]) != "4.00" {
		t.Fatalf("unexpected explicit BillRelease payload: %+v", payload)
	}
	if _, err := app.deliverKACToTargets(entityID, []string{srv.URL}, payload, false); err != nil {
		t.Fatalf("deliver explicit BillRelease: %v", err)
	}

	qB2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "RV-QB2", "req_date": "20261118", "bill_no": "RV-B2",
	}, nil, false)
	qNew := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "RV-QNEW", "req_date": "20261118", "bill_no": "RV-NEW",
	}, nil, false)
	if stringValue(qB2.Data["status"]) != "WAIT_RELEASE" || stringValue(qB2.Data["bill_amt"]) != "10.00" {
		t.Fatalf("RV-B2 was mutated unexpectedly: %+v", qB2.Data)
	}
	if stringValue(qNew.Data["status"]) != "WAIT_CHARGE" || stringValue(qNew.Data["bill_amt"]) != "4.00" {
		t.Fatalf("RV-NEW mismatch: %+v", qNew.Data)
	}

	// Conflicting amount & duplicate without duplicate=true rejected
	if _, _, err := app.applyAndBuildBillRelease(mpNo, "RV-B2", "5.00", false); err == nil {
		t.Fatalf("expected conflicting amount rejection")
	}
	if _, _, err := app.applyAndBuildBillRelease(mpNo, "RV-NEW", "4.00", false); err == nil {
		t.Fatalf("expected duplicate BillRelease without duplicate=true rejection")
	}
	// Omitted bill_no still finds RV-B2
	_, relB2, err := app.applyAndBuildBillRelease(mpNo, "", "", false)
	if err != nil || relB2 != "RV-B2" {
		t.Fatalf("omitted bill_no fallback = %s, err=%v", relB2, err)
	}
}

func TestV8AggregationMethodExpandTxMetadataAndFreezeFields(t *testing.T) {
	// 1.6.0 default: tx_metadata and method_expand are JSON strings; auth_code never leaked; freeze/unfreeze present
	app := newTestApp(t)
	gw := app.gatewayHandler()
	reqDate := "20261118"
	huifuID := "6666000100000001"
	create := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "V8-AMICRO-1", "req_date": reqDate, "huifu_id": huifuID,
		"trade_type": "A_MICROPAY", "trans_amt": "0.55", "goods_desc": "ali micro",
		"method_expand":        `{"auth_code":"2899000011112222"}`,
		"terminal_device_data": `{"device_ip":"192.0.2.11"}`,
		"acct_split_bunch":     `{"acct_infos":[{"huifu_id":"6666000100000001","div_amt":"0.55"}]}`,
	})
	if _, isStr := create.Data["tx_metadata"].(string); !isStr {
		t.Fatalf("1.6.0 tx_metadata must be JSON string, got %T", create.Data["tx_metadata"])
	}
	if meStr, ok := create.Data["method_expand"].(string); !ok || strings.Contains(meStr, "auth_code") {
		t.Fatalf("create method_expand leaked auth_code or not string: %+v", create.Data["method_expand"])
	}
	qPend := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V8-AMICRO-1",
	})
	if stringValue(qPend.Data["unfreeze_amt"]) != "0.00" || stringValue(qPend.Data["freeze_time"]) == "" || stringValue(qPend.Data["fund_freeze_stat"]) != "FREEZE" {
		t.Fatalf("pending query freeze fields mismatch: %+v", qPend.Data)
	}
	qDone := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V8-AMICRO-1",
	})
	if stringValue(qDone.Data["trans_stat"]) != "S" || stringValue(qDone.Data["unfreeze_amt"]) != "0.55" || stringValue(qDone.Data["unfreeze_time"]) == "" || stringValue(qDone.Data["fund_freeze_stat"]) != "UNFREEZE" {
		t.Fatalf("settled query freeze fields mismatch: %+v", qDone.Data)
	}
	meStr, ok := qDone.Data["method_expand"].(string)
	if !ok || strings.Contains(meStr, "auth_code") || strings.Contains(meStr, `"A_MICROPAY"`) {
		t.Fatalf("query method_expand must be single-layer JSON string without auth_code: %+v", qDone.Data["method_expand"])
	}
	meObj, err := parseJSONStringObject(meStr)
	if err != nil || stringValue(meObj["buyer_logon_id"]) == "" {
		t.Fatalf("query method_expand missing Alipay channel fields: %v %+v", err, meObj)
	}

	// Frozen 1.3.0-r4 version evidence: tx_metadata remains object
	appR4 := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true, EnforceCloseMinAge: false})
	gwR4 := appR4.gatewayHandler()
	createR4 := postGateway(t, appR4, gwR4, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "R4-TXM-1", "req_date": reqDate, "huifu_id": huifuID,
		"trade_type": "U_MICROPAY", "trans_amt": "0.10", "goods_desc": "r4 compat",
		"method_expand":        `{"auth_code":"6221000011112222"}`,
		"terminal_device_data": `{"device_ip":"10.0.0.1"}`,
	})
	if _, isMap := createR4.Data["tx_metadata"].(map[string]any); !isMap {
		t.Fatalf("LegacyR4Compat must preserve tx_metadata as object, got %T", createR4.Data["tx_metadata"])
	}
}

func TestV8RefundQueryConflictNoMutationAndReqEcho(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": reqDate, "req_seq_id": "V8-RQ-PAY", "huifu_id": huifuID,
		"trans_amt": "1.00", "goods_desc": "rq", "pre_order_type": "1",
		"hosting_data": `{"project_title":"RQ","project_id":"PJ_RQ"}`,
	})
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{
		"req_seq_id": "V8-RQ-PAY", "pre_order_id": stringValue(pre.Data["pre_order_id"]),
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("confirm V8-RQ-PAY failed %d: %+v", code, body)
	}

	rfA := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": reqDate, "req_seq_id": "V8-RF-A", "huifu_id": huifuID,
		"ord_amt": "0.07", "org_req_date": reqDate, "org_req_seq_id": "V8-RQ-PAY",
	})
	assertDataCode(t, app, rfA, "00000000")
	rfB := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": reqDate, "req_seq_id": "V8-RF-B", "huifu_id": huifuID,
		"ord_amt": "0.09", "org_req_date": reqDate, "org_req_seq_id": "V8-RQ-PAY",
	})
	assertDataCode(t, app, rfB, "00000000")

	// Repeated conflicting queries mixing rfA org_hf_seq_id and rfB org_req_seq_id must NOT advance either refund
	for i := 0; i < 3; i++ {
		bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": "20261119", "req_seq_id": fmt.Sprintf("Q-CONF-%d", i),
			"huifu_id": huifuID, "org_req_date": reqDate,
			"org_hf_seq_id": stringValue(rfA.Data["hf_seq_id"]), "org_req_seq_id": "V8-RF-B",
		})
		if stringValue(bad.Data["resp_code"]) != "LS000004" {
			t.Fatalf("conflicting refund locators expected LS000004: %+v", bad.Data)
		}
	}
	if app.refundByTuple["hosting|"+huifuID+"|"+reqDate+"|V8-RF-A"].QueryCount != 0 ||
		app.refundByTuple["hosting|"+huifuID+"|"+reqDate+"|V8-RF-B"].QueryCount != 0 {
		t.Fatalf("conflicting queries mutated refund QueryCount")
	}

	// Valid query echoes its own req_date/req_seq_id distinct from org_*
	okQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": "20261119", "req_seq_id": "MY-OWN-RQ-SEQ",
		"huifu_id": huifuID, "org_req_date": reqDate,
		"org_hf_seq_id": stringValue(rfA.Data["hf_seq_id"]), "org_req_seq_id": stringValue(rfB.Data[""]),
	})
	if stringValue(okQ.Data["req_date"]) != "20261119" || stringValue(okQ.Data["req_seq_id"]) != "MY-OWN-RQ-SEQ" || stringValue(okQ.Data["org_req_seq_id"]) != "V8-RF-A" {
		t.Fatalf("hosting queryRefundInfo did not echo query req_date/req_seq_id: %+v", okQ.Data)
	}
}

func TestV8SubscriptionUnicodeBillNosConcurrencyAckAndIcs(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	// 11 Chinese characters bill_no (33 UTF-8 bytes)
	cnBill := "测试中文账单编号一二三"
	open := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "CN-OPEN-1", "req_date": "20261118", "project_no": "PJ_CN", "template_id": "TPL1",
		"bind_card_method": "2", "bill_nos": cnBill + ";CN-B2", "card_name": "张三", "bank_id": "ICBC",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
	}, nil, false)
	if stringValue(open.Data["resp_code"]) != "00000000" {
		t.Fatalf("11-Chinese-char bill_nos rejected: %+v", open.Data)
	}
	qCN := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "CN-Q1", "req_date": "20261118", "bill_no": cnBill,
	}, nil, false)
	if stringValue(qCN.Data["resp_code"]) != "00000000" || stringValue(qCN.Data["bill_no"]) != cnBill {
		t.Fatalf("query 11-Chinese-char bill failed: %+v", qCN.Data)
	}

	// deliverKACToTargets -> postKACNotificationAttempt: exact "RECV_ORD_ID" & "RECV_ORD_ID_*" succeed; bad prefix / HTTP 500 fail
	ackExactSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("RECV_ORD_ID"))
	}))
	defer ackExactSrv.Close()
	ackPrefixSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("RECV_ORD_ID_abc"))
	}))
	defer ackPrefixSrv.Close()
	ackBadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("BAD_RECV_ORD_ID"))
	}))
	defer ackBadSrv.Close()
	ack500Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "RECV_ORD_ID", http.StatusInternalServerError)
	}))
	defer ack500Srv.Close()

	samplePayload := map[string]any{"msg_type": subNotifyMsgRelease, "bill_no": cnBill}
	for _, tc := range []struct {
		url    string
		wantOK bool
	}{
		{ackExactSrv.URL, true},
		{ackPrefixSrv.URL, true},
		{ackBadSrv.URL, false},
		{ack500Srv.URL, false},
	} {
		delivs, derr := app.deliverKACToTargets(cnBill, []string{tc.url}, samplePayload, false)
		if tc.wantOK && (derr != nil || len(delivs) == 0 || delivs[0].Status != "delivered") {
			t.Fatalf("deliver to %s expected delivered, got err=%v delivs=%+v", tc.url, derr, delivs)
		}
		if !tc.wantOK && len(delivs) > 0 && delivs[0].Status == "delivered" {
			t.Fatalf("deliver to %s expected rejection, got %+v", tc.url, delivs)
		}
	}

	// Concurrent SMS + deduction race check (bill.SmsCount) and Refund + query race check (rf.TransStat)
	app.mu.Lock()
	app.subscriptions[stringValue(open.Data["multi_period_no"])].BindStatus = "S"
	app.nowFn = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	if _, _, err := app.applyAndBuildBillRelease(stringValue(open.Data["multi_period_no"]), "CN-B2", "", false); err != nil {
		t.Fatal(err)
	}
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "SMS-RACE-0", "req_date": "20261118", "bill_no": "CN-B2",
		"send_time": "20261118100000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款",
	}, nil, false)
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(2)
		go func(idx int) {
			defer wg.Done()
			postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
				"req_seq_id": fmt.Sprintf("SMS-CONC-%d", idx), "req_date": "20261118", "bill_no": "CN-B2",
				"send_time": "20261118100001", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
				"sms_notification_type": "1", "status": "S", "msg_body": "扣款",
			}, nil, false)
		}(i)
		go func(idx int) {
			defer wg.Done()
			_, _ = app.applyAndDeliverDeductionWithOpts(subDeductionOpts{
				ReqSeqID: fmt.Sprintf("DED-CONC-%d", idx), BillNo: "CN-B2", Amount: "1.00", PayStatus: "S",
			}, nil)
		}(i)
	}
	wg.Wait()

	// Concurrent KAC refund + query
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "KAC-RF-RACE", "req_date": "20261118", "bill_no": "CN-B2", "refund_amt": "1.00",
	}, nil, false)
	var rwg sync.WaitGroup
	for i := 0; i < 4; i++ {
		rwg.Add(2)
		go func() {
			defer rwg.Done()
			postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
				"req_seq_id": "KAC-RF-RACE", "req_date": "20261118", "bill_no": "CN-B2", "refund_amt": "1.00",
			}, nil, false)
		}()
		go func(idx int) {
			defer rwg.Done()
			postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
				"req_seq_id": fmt.Sprintf("KAC-RFQ-%d", idx), "req_date": "20261118", "refund_seq_id": "KAC-RF-RACE",
			}, nil, false)
		}(i)
	}
	rwg.Wait()

	// IcsAutoRefund TransStat="F" with custom remark AND empty remark must both fail resp_code/resp_desc
	for _, rmk := range []string{"custom fail remark", ""} {
		icsPayload, icsReqSeq, err := app.applyAndBuildIcsRefundWithOpts(subIcsRefundOpts{
			BillNo: "CN-B2", Amount: "1.00", TransStat: "F", Remark: rmk,
		})
		if err != nil {
			t.Fatalf("ICS fail build error: %v", err)
		}
		if stringValue(icsPayload["resp_code"]) == "00000000" || strings.Contains(stringValue(icsPayload["resp_desc"]), "成功") {
			t.Fatalf("ICS TransStat=F with remark=%q emitted success desc: %+v", rmk, icsPayload)
		}
		icsQ := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
			"req_seq_id": "Q-" + icsReqSeq, "req_date": "20261118", "refund_seq_id": icsReqSeq,
		}, nil, false)
		if stringValue(icsQ.Data["trans_stat"]) != "F" {
			t.Fatalf("ICS failed refund query expected F: %+v", icsQ.Data)
		}
	}
}

func TestV8TerminalSettledEventsRecordedOnce(t *testing.T) {
	reportDir := t.TempDir()
	app, err := NewAppWithOptions(AppOptions{
		ReportDir:          reportDir,
		EnforceCloseMinAge: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	gw := app.gatewayHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	// 1. Refund settled event recorded only once across 4 queries
	ord := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "ONCE-ORD-1", "req_date": reqDate, "huifu_id": huifuID,
		"trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "once",
	})
	hf := stringValue(ord.Data["hf_seq_id"])
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": huifuID, "hf_seq_id": hf})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": huifuID, "hf_seq_id": hf})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": reqDate, "req_seq_id": "ONCE-RF-1", "huifu_id": huifuID,
		"ord_amt": "0.10", "org_req_date": reqDate, "org_hf_seq_id": hf,
	})
	for i := 0; i < 4; i++ {
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
			"huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": "ONCE-RF-1",
		})
	}

	// 2. Close settled event recorded only once across 4 queries
	clOrd := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_seq_id": "ONCE-CL-ORD", "req_date": reqDate, "huifu_id": huifuID,
		"trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "once close",
	})
	app.advanceClock(65 * time.Second)
	postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"req_date": reqDate, "req_seq_id": "ONCE-CL-1", "huifu_id": huifuID,
		"org_req_date": reqDate, "org_hf_seq_id": stringValue(clOrd.Data["hf_seq_id"]),
	})
	for i := 0; i < 4; i++ {
		postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
			"req_date": reqDate, "req_seq_id": fmt.Sprintf("ONCE-CQ-%d", i),
			"huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": "ONCE-CL-ORD",
		})
	}

	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(reportDir, "events.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	counts := map[string]int{}
	for _, ln := range lines {
		var ev Event
		if err := json.Unmarshal([]byte(ln), &ev); err != nil {
			t.Fatal(err)
		}
		counts[ev.Type]++
	}
	if counts["refund.settled"] != 1 || counts["refund.query"] != 4 {
		t.Fatalf("refund events mismatch: %+v", counts)
	}
	if counts["close.settled"] != 1 || counts["close.query"] != 4 {
		t.Fatalf("close events mismatch: %+v", counts)
	}
}

package main

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestV28_R01_HostingRefundOriginChannelAndExtensions(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261120"

	type refundExpect struct {
		WantChannel string
		AllowWx     bool
	}
	var mu sync.Mutex
	expected := map[string]refundExpect{}
	refundNotifyCount := map[string]int{}
	refundLedgerFen := map[string]int64{}
	refundNotifies := map[string][]map[string]any{}
	webhookEvents := map[string][]map[string]any{}

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/notify":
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
			seq := stringValue(d["req_seq_id"])
			if stringValue(d["trans_type"]) == "TRANS_REFUND" && stringValue(d["trans_stat"]) == "S" {
				mu.Lock()
				exp, ok := expected[seq]
				mu.Unlock()
				if ok {
					gotCh := stringValue(d["pay_channel"])
					if exp.WantChannel == "" {
						if _, has := d["pay_channel"]; has {
							w.WriteHeader(http.StatusUnprocessableEntity)
							_, _ = w.Write([]byte("unexpected pay_channel " + gotCh))
							return
						}
					} else if gotCh != exp.WantChannel {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte(fmt.Sprintf("channel mismatch got=%q want=%q", gotCh, exp.WantChannel)))
						return
					}
					if !exp.AllowWx {
						if _, hasWx := d["wx_response"]; hasWx {
							w.WriteHeader(http.StatusUnprocessableEntity)
							_, _ = w.Write([]byte("unexpected wx_response on non-wechat refund"))
							return
						}
					}
					fen, err := parseAmountFen(stringValue(d["actual_ref_amt"]))
					if err != nil {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte("bad actual_ref_amt"))
						return
					}
					mu.Lock()
					refundNotifyCount[seq]++
					refundNotifies[seq] = append(refundNotifies[seq], d)
					if _, seen := refundLedgerFen[seq]; !seen {
						refundLedgerFen[seq] = fen
					}
					mu.Unlock()
				}
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
		case "/webhook":
			raw, _ := io.ReadAll(r.Body)
			wantSig := strings.ToUpper(fmt.Sprintf("%x", md5.Sum(append(append([]byte(nil), raw...), []byte(app.webhookEndpointKey)...))))
			if r.URL.Query().Get("sign") != wantSig {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			var d map[string]any
			if err := json.Unmarshal(raw, &d); err != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			mu.Lock()
			if stringValue(d["event_type"]) == webhookEventRefund {
				seq := stringValue(d["req_seq_id"])
				webhookEvents[seq] = append(webhookEvents[seq], d)
			}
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

	// 1. Swapped U_JSAPI,T_JSAPI vs T_JSAPI,U_JSAPI with identical wx_data
	for _, tc := range []struct {
		label       string
		types       string
		wantPayType string
		wantChannel string
		allowWx     bool
	}{
		{"U", "U_JSAPI,T_JSAPI", "U_JSAPI", "U", false},
		{"T", "T_JSAPI,U_JSAPI", "T_JSAPI", "T", true},
	} {
		paySeq := "V28-R01-PAY-" + tc.label
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": paySeq, "huifu_id": h,
			"trans_amt": "1.00", "goods_desc": "r28-01 swap " + tc.label, "pre_order_type": "1",
			"trans_type":   tc.types,
			"hosting_data": `{"project_title":"R28","project_id":"PJ28","request_type":"M"}`,
			"wx_data":      `{"attach":"test"}`,
			"notify_url":   receiver.URL + "/notify",
		})
		assertDataCode(t, app, pre, "00000000")
		if body := postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(pre.Data["pre_order_id"])}); body["ok"] != true {
			t.Fatalf("%s confirm failed: %+v", tc.label, body)
		}
		pq := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + paySeq, "huifu_id": h,
			"org_req_date": day, "org_req_seq_id": paySeq,
		})
		if stringValue(pq.Data["pay_type"]) != tc.wantPayType || stringValue(pq.Data["trans_stat"]) != "S" {
			t.Fatalf("%s queryorderinfo mismatch: %+v", tc.label, pq.Data)
		}

		refSeq := "V28-R01-REF-" + tc.label
		mu.Lock()
		expected[refSeq] = refundExpect{WantChannel: tc.wantChannel, AllowWx: tc.allowWx}
		mu.Unlock()
		rfReq := map[string]any{
			"req_date": day, "req_seq_id": refSeq, "huifu_id": h,
			"org_req_date": day, "org_req_seq_id": paySeq,
			"ord_amt": "0.40", "notify_url": receiver.URL + "/notify",
		}
		rf1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
		rfReplayP := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
		rqP := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": day, "req_seq_id": "RQ1-" + refSeq, "huifu_id": h, "org_req_date": day, "org_req_seq_id": refSeq,
		})
		rqS := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": day, "req_seq_id": "RQ2-" + refSeq, "huifu_id": h, "org_req_date": day, "org_req_seq_id": refSeq,
		})
		rfReplayS := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)

		for _, outlet := range []struct {
			name string
			data map[string]any
		}{
			{"accept", rf1.Data},
			{"replayP", rfReplayP.Data},
			{"queryP", rqP.Data},
			{"queryS", rqS.Data},
			{"replayS", rfReplayS.Data},
		} {
			if stringValue(outlet.data["pay_channel"]) != tc.wantChannel {
				t.Fatalf("%s %s pay_channel=%q want %q; data=%+v", tc.label, outlet.name, outlet.data["pay_channel"], tc.wantChannel, outlet.data)
			}
			if !tc.allowWx {
				if _, hasWx := outlet.data["wx_response"]; hasWx {
					t.Fatalf("%s %s must not emit wx_response: %+v", tc.label, outlet.name, outlet.data)
				}
			} else {
				wxObj, err := parseJSONStringObject(stringValue(outlet.data["wx_response"]))
				if err != nil || stringValue(wxObj["cash_refund_fee"]) != "0.40" {
					t.Fatalf("%s %s expected valid wx_response: %v %+v", tc.label, outlet.name, err, outlet.data)
				}
			}
		}
		if tc.label == "U" {
			if _, hasUP := rf1.Data["unionpay_response"]; hasUP {
				t.Fatalf("U accept P must not emit unionpay_response SUCCESS: %+v", rf1.Data)
			}
			upObj, err := parseJSONStringObject(stringValue(rqS.Data["unionpay_response"]))
			if err != nil || stringValue(upObj["refund_status"]) != "SUCCESS" || stringValue(upObj["refund_amount"]) != "0.40" {
				t.Fatalf("U query S unionpay_response mismatch: %v %+v", err, rqS.Data)
			}
		}
		// Manual success replay must keep exact channel and not double-credit merchant book
		if code, body := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "refund", "kind": "hosting",
			"huifu_id": h, "req_date": day, "req_seq_id": refSeq, "outcome": "success",
		}); code != http.StatusOK || body["ok"] != true {
			t.Fatalf("%s manual notify replay failed: %d %+v", tc.label, code, body)
		}
		mu.Lock()
		cnt := refundNotifyCount[refSeq]
		credited := refundLedgerFen[refSeq]
		whs := append([]map[string]any(nil), webhookEvents[refSeq]...)
		mu.Unlock()
		if cnt != 2 || credited != 40 {
			t.Fatalf("%s expected 2 verified notifies and single 40 fen credit, got cnt=%d credit=%d", tc.label, cnt, credited)
		}
		if len(whs) != 1 {
			t.Fatalf("%s expected 1 auto refund webhook, got %d", tc.label, len(whs))
		}
		if !tc.allowWx {
			if _, hasWx := whs[0]["wx_response"]; hasWx {
				t.Fatalf("%s webhook leaked wx_response: %+v", tc.label, whs[0])
			}
		}
		app.mu.Lock()
		p := app.lookupPaymentByTupleLocked("hosting", h, day, paySeq)
		if p.RefundedFen != 40 || p.RefundableFen != 60 {
			app.mu.Unlock()
			t.Fatalf("%s server balance mismatch: refunded=%d refundable=%d", tc.label, p.RefundedFen, p.RefundableFen)
		}
		app.mu.Unlock()
	}

	// 2. ONLINE_PAY_B2C with wx_data: must omit pay_channel and must NOT emit wx_response
	preBank := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V28-R01-BANK", "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "b2c with wx_data", "pre_order_type": "1",
		"trans_type":   "ONLINE_PAY_B2C",
		"hosting_data": `{"project_title":"R28","project_id":"PJ28","request_type":"P"}`,
		"wx_data":      `{}`,
		"notify_url":   receiver.URL + "/notify",
	})
	assertDataCode(t, app, preBank, "00000000")
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(preBank.Data["pre_order_id"])})
	mu.Lock()
	expected["V28-R01-BANK-RF"] = refundExpect{WantChannel: "", AllowWx: false}
	mu.Unlock()
	rfBank := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V28-R01-BANK-RF", "huifu_id": h,
		"org_req_date": day, "org_req_seq_id": "V28-R01-BANK", "ord_amt": "0.20", "notify_url": receiver.URL + "/notify",
	})
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ1-BANK", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R01-BANK-RF",
	})
	rqBankS := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ2-BANK", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R01-BANK-RF",
	})
	for _, d := range []map[string]any{rfBank.Data, rqBankS.Data} {
		if _, hasCh := d["pay_channel"]; hasCh {
			t.Fatalf("ONLINE_PAY_B2C refund must omit pay_channel: %+v", d)
		}
		for _, k := range []string{"wx_response", "alipay_response", "unionpay_response"} {
			if _, has := d[k]; has {
				t.Fatalf("ONLINE_PAY_B2C refund must not emit %s: %+v", k, d)
			}
		}
	}
	mu.Lock()
	if refundLedgerFen["V28-R01-BANK-RF"] != 20 {
		mu.Unlock()
		t.Fatalf("ONLINE_PAY_B2C refund merchant credit=%d want 20", refundLedgerFen["V28-R01-BANK-RF"])
	}
	mu.Unlock()

	// 3. Single U_JSAPI without unionpay_data, default omitted trans_type (A), and normal order after compat splitpay/query
	for _, tc := range []struct {
		seq         string
		transType   string
		scene       string
		wantChannel string
		compatSplit bool
	}{
		{"V28-R01-ONE-U", "U_JSAPI", "M", "U", false},
		{"V28-R01-DEF-A", "", "P", "A", true},
	} {
		req := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": h,
			"trans_amt": "1.00", "goods_desc": tc.seq, "pre_order_type": "1",
			"hosting_data": fmt.Sprintf(`{"project_title":"R28","project_id":"PJ28","request_type":"%s"}`, tc.scene),
		}
		if tc.transType != "" {
			req["trans_type"] = tc.transType
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, pre, "00000000")
		postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(pre.Data["pre_order_id"])})
		if tc.compatSplit {
			sq := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
				"req_date": day, "req_seq_id": "SQ-" + tc.seq, "huifu_id": h, "org_req_date": day, "org_req_seq_id": tc.seq,
			})
			assertDataCode(t, app, sq, "00000000")
		}
		rf := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
			"req_date": day, "req_seq_id": "RF-" + tc.seq, "huifu_id": h,
			"org_req_date": day, "org_req_seq_id": tc.seq, "ord_amt": "0.10",
		})
		assertDataCode(t, app, rf, "00000000")
		if stringValue(rf.Data["pay_channel"]) != tc.wantChannel {
			t.Fatalf("%s pay_channel=%q want %q", tc.seq, rf.Data["pay_channel"], tc.wantChannel)
		}
	}

	// 4. Merge pay inherits parent actual payment channel (U_JSAPI,T_JSAPI + wx_data -> U)
	preMerge := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V28-R01-MERGE", "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "merge parent channel", "pre_order_type": "1",
		"trans_type":     "U_JSAPI,T_JSAPI",
		"hosting_data":   `{"project_title":"R28","project_id":"PJ28","request_type":"M"}`,
		"wx_data":        `{"attach":"merge"}`,
		"merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "V28-M-S1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30", "delay_acct_flag": "Y"},
			{"sub_req_seq_id": "V28-M-S2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70", "delay_acct_flag": "N"},
		}),
	})
	assertDataCode(t, app, preMerge, "00000000")
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(preMerge.Data["pre_order_id"])})
	rfMerge := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V28-R01-MERGE-RF", "huifu_id": h,
		"org_req_date": day, "org_req_seq_id": "V28-R01-MERGE", "ord_amt": "0.10",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": day, "sub_req_seq_id": "V28-MRF-1", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.10", "org_sub_req_date": day, "org_sub_req_seq_id": "V28-M-S1"},
		}),
	})
	assertDataCode(t, app, rfMerge, "00000000")
	if stringValue(rfMerge.Data["pay_channel"]) != "U" {
		t.Fatalf("merge refund pay_channel=%q want U", rfMerge.Data["pay_channel"])
	}
	if _, hasWx := rfMerge.Data["wx_response"]; hasWx {
		t.Fatalf("merge U refund leaked wx_response: %+v", rfMerge.Data)
	}
}

func TestV28_R02_RefundLifecycleAmountsClockAndManualFailure(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	baseNow := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	app.nowFn = func() time.Time { return baseNow }
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261120"

	var mu sync.Mutex
	var notifyEvents []map[string]any
	var webhookEvents []map[string]any
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/notify":
			_ = r.ParseForm()
			d := verifyRsaPayload(t, app.creds.GatewayPublic, r.Form.Get("resp_data"), r.Form.Get("sign"))
			mu.Lock()
			notifyEvents = append(notifyEvents, d)
			mu.Unlock()
			_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(d["req_seq_id"])))
		case "/webhook":
			raw, _ := io.ReadAll(r.Body)
			var d map[string]any
			_ = json.Unmarshal(raw, &d)
			mu.Lock()
			webhookEvents = append(webhookEvents, d)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer receiver.Close()
	if err := app.addWebhookTarget(receiver.URL + "/webhook"); err != nil {
		t.Fatal(err)
	}

	// 1. Aggregation excess 1.01 rejected synchronously -> query 23000001 -> zero reservation -> same seq 0.20 P -> next-day S
	aggPre := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_date": day, "req_seq_id": "V28-R02-AGG-P", "huifu_id": h,
		"trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "agg r28-02",
		"method_expand": `{"sub_openid":"sub-v28"}`, "notify_url": receiver.URL + "/notify",
	})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": aggPre.Data["hf_seq_id"]})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": aggPre.Data["hf_seq_id"]})

	aggRej := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": day, "req_seq_id": "V28-R02-AGG-R", "huifu_id": h,
		"org_req_date": day, "org_req_seq_id": "V28-R02-AGG-P", "ord_amt": "1.01", "notify_url": receiver.URL + "/notify",
	})
	if stringValue(aggRej.Data["resp_code"]) != "23000003" || stringValue(aggRej.Data["trans_stat"]) != "F" {
		t.Fatalf("expected 23000003/F for excess aggregation refund: %+v", aggRej.Data)
	}
	aggNF := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R02-AGG-R",
	})
	if stringValue(aggNF.Data["resp_code"]) != "23000001" {
		t.Fatalf("expected 23000001 after rejected aggregation refund: %+v", aggNF.Data)
	}
	// Retry same req_seq_id with 0.20
	aggAcc := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": day, "req_seq_id": "V28-R02-AGG-R", "huifu_id": h,
		"org_req_date": day, "org_req_seq_id": "V28-R02-AGG-P", "ord_amt": "0.20", "notify_url": receiver.URL + "/notify",
	})
	if stringValue(aggAcc.Data["trans_stat"]) != "P" {
		t.Fatalf("expected P on corrected aggregation refund: %+v", aggAcc.Data)
	}
	aggQP := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": h, "org_hf_seq_id": aggAcc.Data["hf_seq_id"],
	})
	if stringValue(aggQP.Data["trans_stat"]) != "P" {
		t.Fatalf("expected P on first aggregation refundquery: %+v", aggQP.Data)
	}
	if _, hasActual := aggQP.Data["actual_ref_amt"]; hasActual {
		t.Fatalf("aggregation P refundquery must omit actual_ref_amt: %+v", aggQP.Data)
	}
	if _, hasFinish := aggQP.Data["trans_finish_time"]; hasFinish {
		t.Fatalf("aggregation P refundquery must omit trans_finish_time: %+v", aggQP.Data)
	}

	// 2. Pure UnionPay hosting refund: P omits actual/finish/unionpay SUCCESS; manual F notify & webhook do not touch ledger; next-day S freezes finish time
	uPre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V28-R02-PURE-U", "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "pure union", "pre_order_type": "1",
		"trans_type": "U_JSAPI", "hosting_data": `{"project_title":"P","project_id":"P","request_type":"M"}`,
		"unionpay_data": `{}`, "notify_url": receiver.URL + "/notify",
	})
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(uPre.Data["pre_order_id"])})
	uRf := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V28-R02-PURE-R", "huifu_id": h,
		"org_req_date": day, "org_req_seq_id": "V28-R02-PURE-U", "ord_amt": "0.20", "notify_url": receiver.URL + "/notify",
	})
	if _, hasUP := uRf.Data["unionpay_response"]; hasUP {
		t.Fatalf("hosting P htRefund must not claim unionpay_response SUCCESS: %+v", uRf.Data)
	}
	uQP := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ1-PURE", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R02-PURE-R",
	})
	for _, forbidden := range []string{"actual_ref_amt", "trans_finish_time", "unionpay_response"} {
		if _, has := uQP.Data[forbidden]; has {
			t.Fatalf("hosting P queryRefundInfo must omit %s: %+v", forbidden, uQP.Data)
		}
	}
	// Manual F notify & webhook while P
	for _, ch := range []string{"notify", "webhook"} {
		if code, body := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": ch, "entity_type": "refund", "kind": "hosting",
			"huifu_id": h, "req_date": day, "req_seq_id": "V28-R02-PURE-R", "outcome": "failure",
		}); code != http.StatusOK || body["ok"] != true {
			t.Fatalf("manual F %s failed: %d %+v", ch, code, body)
		}
	}
	mu.Lock()
	var gotFNotify, gotFWebhook map[string]any
	for _, n := range notifyEvents {
		if stringValue(n["req_seq_id"]) == "V28-R02-PURE-R" && stringValue(n["trans_stat"]) == "F" {
			gotFNotify = n
		}
	}
	for _, wh := range webhookEvents {
		if stringValue(wh["req_seq_id"]) == "V28-R02-PURE-R" && stringValue(wh["trans_stat"]) == "F" {
			gotFWebhook = wh
		}
	}
	mu.Unlock()
	if gotFNotify == nil || gotFWebhook == nil {
		t.Fatalf("missing manual F deliveries: notify=%+v webhook=%+v", gotFNotify, gotFWebhook)
	}
	for _, k := range []string{"actual_ref_amt", "trans_finish_time", "unionpay_response"} {
		if _, has := gotFNotify[k]; has {
			t.Fatalf("manual F notify must omit %s: %+v", k, gotFNotify)
		}
	}
	for _, k := range []string{"actual_ref_amt", "unionpay_response"} {
		if _, has := gotFWebhook[k]; has {
			t.Fatalf("manual F webhook must omit %s: %+v", k, gotFWebhook)
		}
	}
	// Source payment still has 20 fen reserved, 0 refunded
	app.mu.Lock()
	pu := app.lookupPaymentByTupleLocked("hosting", h, day, "V28-R02-PURE-U")
	if pu.RefundedFen != 0 || app.pendingRefundFenLocked(pu) != 20 {
		app.mu.Unlock()
		t.Fatalf("manual F mutated ledger: refunded=%d pending=%d", pu.RefundedFen, app.pendingRefundFenLocked(pu))
	}
	app.mu.Unlock()

	// Advance clock by 1 day -> settle both aggregation and hosting refunds
	app.advanceClock(24 * time.Hour)
	aggQS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{
		"huifu_id": h, "org_hf_seq_id": aggAcc.Data["hf_seq_id"],
	})
	uQS := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": "20261121", "req_seq_id": "RQ2-PURE", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R02-PURE-R",
	})
	wantFinish := "20261121100000"
	if stringValue(aggQS.Data["trans_stat"]) != "S" || stringValue(aggQS.Data["actual_ref_amt"]) != "0.20" || stringValue(aggQS.Data["trans_finish_time"]) != wantFinish {
		t.Fatalf("aggregation S mismatch: %+v", aggQS.Data)
	}
	if stringValue(uQS.Data["trans_stat"]) != "S" || stringValue(uQS.Data["actual_ref_amt"]) != "0.20" || stringValue(uQS.Data["trans_finish_time"]) != wantFinish {
		t.Fatalf("hosting S mismatch: %+v", uQS.Data)
	}
	// Advance another day -> re-query & manual success replay keep frozen finish time, no second settlement
	app.advanceClock(24 * time.Hour)
	uQS2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": "20261122", "req_seq_id": "RQ3-PURE", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R02-PURE-R",
	})
	if stringValue(uQS2.Data["trans_finish_time"]) != wantFinish {
		t.Fatalf("cross-day re-query drifted finish_time: got %q want %q", uQS2.Data["trans_finish_time"], wantFinish)
	}
	postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
		"channel": "notify", "entity_type": "refund", "kind": "hosting",
		"huifu_id": h, "req_date": day, "req_seq_id": "V28-R02-PURE-R", "outcome": "success",
	})
	// Post-settlement manual F must NOT roll back ledger
	postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
		"channel": "notify", "entity_type": "refund", "kind": "hosting",
		"huifu_id": h, "req_date": day, "req_seq_id": "V28-R02-PURE-R", "outcome": "failure",
	})
	app.mu.Lock()
	pu = app.lookupPaymentByTupleLocked("hosting", h, day, "V28-R02-PURE-U")
	if pu.RefundedFen != 20 || pu.RefundableFen != 80 {
		app.mu.Unlock()
		t.Fatalf("post-settlement ledger drifted: refunded=%d refundable=%d", pu.RefundedFen, pu.RefundableFen)
	}
	app.mu.Unlock()
	mu.Lock()
	sNotifyTimes := []string{}
	for _, n := range notifyEvents {
		if stringValue(n["req_seq_id"]) == "V28-R02-PURE-R" && stringValue(n["trans_stat"]) == "S" {
			sNotifyTimes = append(sNotifyTimes, stringValue(n["trans_finish_time"]))
		}
	}
	mu.Unlock()
	if len(sNotifyTimes) != 2 || sNotifyTimes[0] != wantFinish || sNotifyTimes[1] != wantFinish {
		t.Fatalf("S notify finish_time mismatch: %+v want %q", sNotifyTimes, wantFinish)
	}

	// 3. Explicit --legacy-r4-compat retains legacy P actual_ref_amt & ReqDate+"120000"
	r4App := newTestAppWithOptions(t, AppOptions{Ephemeral: true, ReportDir: t.TempDir(), LegacyR4Compat: true})
	r4GW := r4App.gatewayHandler()
	r4Pre := postGateway(t, r4App, r4GW, "/v4/trade/payment/create", map[string]any{
		"req_date": day, "req_seq_id": "V28-R4-P", "huifu_id": h, "trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "r4",
	})
	postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": r4Pre.Data["hf_seq_id"]})
	postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": r4Pre.Data["hf_seq_id"]})
	r4Rf := postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/refund", map[string]any{
		"req_date": day, "req_seq_id": "V28-R4-R", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R4-P", "ord_amt": "0.20",
	})
	r4QP := postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": h, "org_hf_seq_id": r4Rf.Data["hf_seq_id"]})
	if stringValue(r4QP.Data["actual_ref_amt"]) != "0.20" || stringValue(r4QP.Data["trans_finish_time"]) != day+"120000" {
		t.Fatalf("r4 compat P query changed unexpectedly: %+v", r4QP.Data)
	}
}

func TestV28_R03_MergeSubOrderUnconfirmAmtAndConcurrency(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261120"
	midY, midN := "6666000100000011", "6666000100000012"

	var mu sync.Mutex
	payNotifies := map[string]map[string]any{}
	refundCreditsFen := int64(0)
	seenRefunds := map[string]bool{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		d := verifyRsaPayload(t, app.creds.GatewayPublic, r.Form.Get("resp_data"), r.Form.Get("sign"))
		seq := stringValue(d["req_seq_id"])
		mu.Lock()
		if stringValue(d["trans_type"]) == "TRANS_REFUND" && stringValue(d["trans_stat"]) == "S" {
			if !seenRefunds[seq] {
				seenRefunds[seq] = true
				if fen, err := parseAmountFen(stringValue(d["actual_ref_amt"])); err == nil {
					refundCreditsFen += fen
				}
			}
		} else if stringValue(d["trans_stat"]) == "S" {
			payNotifies[seq] = d
		}
		mu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
	}))
	defer receiver.Close()

	findSub := func(raw string, subSeq string) map[string]any {
		t.Helper()
		var subs []map[string]any
		if err := json.Unmarshal([]byte(raw), &subs); err != nil {
			t.Fatalf("unmarshal sub_orders_response: %v", err)
		}
		for _, s := range subs {
			if stringValue(s["sub_req_seq_id"]) == subSeq {
				return s
			}
		}
		t.Fatalf("sub %s not found in %s", subSeq, raw)
		return nil
	}

	// 1. Unpaid P -> Closed F: both Y and N must have unconfirm_amt="0.00"
	closePre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V28-R03-CLOSE", "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "merge close", "pre_order_type": "1",
		"hosting_data": `{"project_title":"M","project_id":"M"}`, "merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "V28-R03-CLOSE-Y", "sub_huifu_id": midY, "sub_trans_amt": "0.30", "delay_acct_flag": "Y"},
			{"sub_req_seq_id": "V28-R03-CLOSE-N", "sub_huifu_id": midN, "sub_trans_amt": "0.70", "delay_acct_flag": "N"},
		}),
	})
	assertDataCode(t, app, closePre, "00000000")
	qUnpaid := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-CLOSE-P", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-CLOSE",
	})
	postGateway(t, app, gw, "/v2/trade/hosting/payment/close", map[string]any{
		"req_date": day, "req_seq_id": "CLS-V28-R03", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-CLOSE",
	})
	qClosed := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-CLOSE-F", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-CLOSE",
	})
	for _, q := range []SignedResponse{qUnpaid, qClosed} {
		sy := findSub(stringValue(q.Data["sub_orders_response"]), "V28-R03-CLOSE-Y")
		sn := findSub(stringValue(q.Data["sub_orders_response"]), "V28-R03-CLOSE-N")
		if stringValue(sy["unconfirm_amt"]) != "0.00" || stringValue(sn["unconfirm_amt"]) != "0.00" || stringValue(q.Data["ref_amt"]) != "0.00" {
			t.Fatalf("unpaid/closed merge unconfirm mismatch: ref_amt=%v sy=%+v sn=%+v", q.Data["ref_amt"], sy, sn)
		}
	}

	// 2. Five-step timeline on paid merge order: S -> P(0.10) -> S(0.10) -> P(0.20) -> S(0.20)
	paySeq := "V28-R03-PAY"
	payPre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": paySeq, "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "merge timeline", "pre_order_type": "1",
		"hosting_data": `{"project_title":"M","project_id":"M"}`, "merge_pay_flag": "Y",
		"notify_url": receiver.URL + "/notify",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "V28-R03-Y", "sub_huifu_id": midY, "sub_trans_amt": "0.30", "delay_acct_flag": "Y"},
			{"sub_req_seq_id": "V28-R03-N", "sub_huifu_id": midN, "sub_trans_amt": "0.70", "delay_acct_flag": "N"},
		}),
	})
	assertDataCode(t, app, payPre, "00000000")
	postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(payPre.Data["pre_order_id"])})

	assertTimeline := func(step, wantYUnconf, wantParentRef string) {
		t.Helper()
		q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + step, "huifu_id": h, "org_req_date": day, "org_req_seq_id": paySeq,
		})
		sy := findSub(stringValue(q.Data["sub_orders_response"]), "V28-R03-Y")
		sn := findSub(stringValue(q.Data["sub_orders_response"]), "V28-R03-N")
		if stringValue(sy["unconfirm_amt"]) != wantYUnconf || stringValue(sn["unconfirm_amt"]) != "0.00" || stringValue(q.Data["ref_amt"]) != wantParentRef {
			t.Fatalf("%s mismatch: parent ref_amt=%q (want %q), Y unconfirm=%q (want %q), N unconfirm=%q",
				step, q.Data["ref_amt"], wantParentRef, sy["unconfirm_amt"], wantYUnconf, sn["unconfirm_amt"])
		}
		if stringValue(sy["sub_trans_amt"]) != "0.30" || stringValue(sn["sub_trans_amt"]) != "0.70" || stringValue(sn["confirmed_amt"]) != "0.70" {
			t.Fatalf("%s face/confirmed drifted: sy=%+v sn=%+v", step, sy, sn)
		}
	}
	assertTimeline("PAID", "0.30", "1.00")

	yRefund := func(refSeq, amt string) SignedResponse {
		return postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
			"req_date": day, "req_seq_id": refSeq, "huifu_id": h,
			"org_req_date": day, "org_req_seq_id": paySeq, "ord_amt": amt, "notify_url": receiver.URL + "/notify",
			"sub_orders_request": compactJSONString([]map[string]any{
				{"sub_req_date": day, "sub_req_seq_id": refSeq + "-Y", "sub_huifu_id": midY, "sub_ord_amt": amt, "org_sub_req_date": day, "org_sub_req_seq_id": "V28-R03-Y"},
			}),
		})
	}

	assertDataCode(t, app, yRefund("V28-R03-R1", "0.10"), "00000000")
	r1P := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ1-R1", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-R1",
	})
	var r1PSubs []map[string]any
	_ = json.Unmarshal([]byte(stringValue(r1P.Data["sub_orders_response"])), &r1PSubs)
	if _, hasA := r1PSubs[0]["sub_actual_ref_amt"]; hasA {
		t.Fatalf("R1 P must omit sub_actual_ref_amt: %+v", r1PSubs[0])
	}
	if _, hasT := r1PSubs[0]["sub_total_ref_amt"]; hasT {
		t.Fatalf("R1 P must omit sub_total_ref_amt: %+v", r1PSubs[0])
	}
	assertTimeline("R1-P", "0.30", "0.90")
	// Over-request 0.21 while 0.10 is reserved must be rejected even though Y unconfirm_amt is still 0.30
	assertDataCode(t, app, yRefund("V28-R03-OVER", "0.21"), "LS200003")

	// Settle R1 + repeated query
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ2-R1", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-R1",
	})
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ3-R1", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-R1",
	})
	assertTimeline("R1-S", "0.20", "0.90")

	// R2: 0.20 P -> S
	assertDataCode(t, app, yRefund("V28-R03-R2", "0.20"), "00000000")
	r2P := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ1-R2", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-R2",
	})
	var r2PSubs []map[string]any
	_ = json.Unmarshal([]byte(stringValue(r2P.Data["sub_orders_response"])), &r2PSubs)
	if _, hasA := r2PSubs[0]["sub_actual_ref_amt"]; hasA {
		t.Fatalf("R2 P must omit sub_actual_ref_amt: %+v", r2PSubs[0])
	}
	if stringValue(r2PSubs[0]["sub_total_ref_amt"]) != "0.10" {
		t.Fatalf("R2 P must show historical settled sub_total_ref_amt=0.10: %+v", r2PSubs[0])
	}
	assertTimeline("R2-P", "0.20", "0.70")

	r2S := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ2-R2", "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-R2",
	})
	var r2SSubs []map[string]any
	_ = json.Unmarshal([]byte(stringValue(r2S.Data["sub_orders_response"])), &r2SSubs)
	if stringValue(r2SSubs[0]["sub_actual_ref_amt"]) != "0.20" || stringValue(r2SSubs[0]["sub_total_ref_amt"]) != "0.30" {
		t.Fatalf("R2 S sub amounts mismatch: %+v", r2SSubs[0])
	}
	assertTimeline("R2-S", "0.00", "0.70")

	mu.Lock()
	if refundCreditsFen != 30 {
		mu.Unlock()
		t.Fatalf("merchant merge refund total=%d fen, want 30", refundCreditsFen)
	}
	pn := payNotifies[paySeq]
	mu.Unlock()
	if pn == nil || !strings.Contains(stringValue(pn["sub_orders_response"]), `"sub_trams_amt":"0.30"`) {
		t.Fatalf("historical payment notify snapshot drifted: %+v", pn)
	}

	// 3. Concurrency check under -race: concurrent queryorderinfo while N-sub refund settles
	nRf := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V28-R03-RN", "huifu_id": h,
		"org_req_date": day, "org_req_seq_id": paySeq, "ord_amt": "0.25",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": day, "sub_req_seq_id": "V28-R03-RN-S", "sub_huifu_id": midN, "sub_ord_amt": "0.25", "org_sub_req_date": day, "org_sub_req_seq_id": "V28-R03-N"},
		}),
	})
	assertDataCode(t, app, nRf, "00000000")
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_ = postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
				"req_date": day, "req_seq_id": fmt.Sprintf("Q-CONC-%d", idx), "huifu_id": h, "org_req_date": day, "org_req_seq_id": paySeq,
			})
			_ = postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
				"req_date": day, "req_seq_id": fmt.Sprintf("RQ-CONC-%d", idx), "huifu_id": h, "org_req_date": day, "org_req_seq_id": "V28-R03-RN",
			})
		}(i)
	}
	wg.Wait()
	assertTimeline("AFTER-N-REFUND", "0.00", "0.45")
}

func TestV28_R04_SubscriptionRefundTwoDecimalNormalizationAndHistory(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	baseNow := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	app.nowFn = func() time.Time { return baseNow }
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	day := "20261120"
	twoDec := regexp.MustCompile(`^(?:0|[1-9][0-9]*)\.[0-9]{2}$`)

	type kacReceipt struct {
		Raw string
		Sig string
		Msg string
		Seq string
		Amt string
	}
	var mu sync.Mutex
	receipts := map[string][]kacReceipt{}
	bookFen := map[string]int64{}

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
		msg := stringValue(d["msg_type"])
		seq := stringValue(d["req_seq_id"])
		if msg == subNotifyMsgInPreRef || msg == subNotifyMsgIcsRef {
			amt := stringValue(d["pay_amt"])
			stat := stringValue(d["pay_status"])
			if msg == subNotifyMsgIcsRef {
				amt = stringValue(d["ord_amt"])
				stat = stringValue(d["trans_stat"])
			}
			if !twoDec.MatchString(amt) {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("non-2dec:" + amt))
				return
			}
			mu.Lock()
			receipts[seq] = append(receipts[seq], kacReceipt{Raw: raw, Sig: sig, Msg: msg, Seq: seq, Amt: amt})
			if stat == "S" {
				if _, seen := bookFen[seq]; !seen {
					if fen, err := parseAmountFen(amt); err == nil {
						bookFen[seq] = fen
					}
				}
			}
			mu.Unlock()
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
	}))
	defer receiver.Close()
	if err := app.addSubscriptionNotifyTarget(receiver.URL); err != nil {
		t.Fatal(err)
	}

	mp := "MP-V28-R04"
	bill := "BILL-V28-R04"
	certEnc := encryptKACRSA(t, app.creds.GatewayPublic, "110101199001010011")
	mobEnc := encryptKACRSA(t, app.creds.GatewayPublic, "13900000000")
	postKAC := func(path string, data map[string]any) map[string]any {
		t.Helper()
		resp := postGatewayKAC(t, app, gw, path, data, nil, false)
		verifyKACSignedResponse(t, app, resp)
		return resp.Data
	}
	openResp := postKAC("/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "OPEN-V28-R04", "req_date": day, "multi_period_no": mp, "bill_nos": bill,
		"project_no": "PJ28", "template_id": "TPL28", "bank_id": "ICBC", "card_name": "测试",
		"cert_no_rsa": certEnc, "mobile_no_rsa": mobEnc,
	})
	if stringValue(openResp["resp_code"]) != "00000000" {
		t.Fatalf("open failed: %+v", openResp)
	}
	postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{"msg_type": "BindCard", "multi_period_no": mp})
	postKAC("/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "SMS-V28-R04", "req_date": day, "bill_no": bill, "send_time": day + "090000",
		"sms_notification_type": "1", "status": "S", "msg_body": "ok", "user_mobile_rsa": mobEnc,
	})
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": bill, "req_seq_id": "DED-V28-R04", "hf_seq_id": "HF-DED-V28", "amount": "2.00",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("deduction failed: %d %+v", code, body)
	}

	// 1. Four valid events (InPreRefund & IcsAutoRefund x "0.3" & "0.30") -> all "0.30", total 120 fen
	for _, tc := range []struct {
		msg    string
		seq    string
		hfKey  string
		hfVal  string
		amount string
	}{
		{"InPreRefund", "V28-INPRE-1", "hf_seq_id", "HF-INPRE-1", "0.3"},
		{"InPreRefund", "V28-INPRE-2", "hf_seq_id", "HF-INPRE-2", "0.30"},
		{"IcsAutoRefund", "V28-ICS-1", "hf_req_id", "HF-ICS-1", "0.3"},
		{"IcsAutoRefund", "V28-ICS-2", "hf_req_id", "HF-ICS-2", "0.30"},
	} {
		req := map[string]any{
			"msg_type": tc.msg, "bill_no": bill, "req_seq_id": tc.seq,
			tc.hfKey: tc.hfVal, "org_hf_req_id": "HF-DED-V28", "amount": tc.amount,
		}
		if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", req); code != http.StatusOK || body["ok"] != true {
			t.Fatalf("%s initial deliver failed: %d %+v", tc.seq, code, body)
		}
		q := postKAC("/kac-institutepay-ser/api/refund/query", map[string]any{
			"req_seq_id": "Q-" + tc.seq, "req_date": day, "refund_seq_id": tc.seq,
		})
		if stringValue(q["trans_stat"]) != "S" || stringValue(q["refund_amt"]) != "0.30" {
			t.Fatalf("%s refund/query mismatch: %+v", tc.seq, q)
		}
	}

	// 2. Cross-day equivalent retry ("0.3" <-> "0.30") & explicit duplicate=true reuse exact bytes & signature; 0.31 conflict rejected
	app.advanceClock(24 * time.Hour)
	for _, tc := range []struct {
		msg    string
		seq    string
		hfKey  string
		hfVal  string
		altAmt string
	}{
		{"InPreRefund", "V28-INPRE-1", "hf_seq_id", "HF-INPRE-1", "0.30"},
		{"IcsAutoRefund", "V28-ICS-1", "hf_req_id", "HF-ICS-1", "0.30"},
	} {
		// Normal retry with equivalent spelling
		if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": tc.msg, "bill_no": bill, "req_seq_id": tc.seq,
			tc.hfKey: tc.hfVal, "org_hf_req_id": "HF-DED-V28", "amount": tc.altAmt,
		}); code != http.StatusOK || body["ok"] != true {
			t.Fatalf("%s equivalent retry failed: %d %+v", tc.seq, code, body)
		}
		// Explicit duplicate by hf id
		if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": tc.msg, tc.hfKey: tc.hfVal, "duplicate": true, "amount": tc.altAmt,
		}); code != http.StatusOK || body["ok"] != true {
			t.Fatalf("%s explicit duplicate failed: %d %+v", tc.seq, code, body)
		}
		// Conflicting amount 0.31 rejected
		if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": tc.msg, "bill_no": bill, "req_seq_id": tc.seq,
			tc.hfKey: tc.hfVal, "amount": "0.31", "duplicate": true,
		}); code != http.StatusBadRequest {
			t.Fatalf("%s 0.31 conflict expected 400, got %d", tc.seq, code)
		}
		mu.Lock()
		recs := append([]kacReceipt(nil), receipts[tc.seq]...)
		mu.Unlock()
		if len(recs) != 3 || recs[0].Raw != recs[1].Raw || recs[0].Raw != recs[2].Raw || recs[0].Sig != recs[1].Sig || recs[0].Sig != recs[2].Sig {
			t.Fatalf("%s replay bytes/sig drifted: count=%d", tc.seq, len(recs))
		}
	}

	// Cross-event ID conflict rejected
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": bill, "req_seq_id": "V28-XCONF", "hf_req_id": "HF-INPRE-1", "amount": "0.10",
	}); code != http.StatusBadRequest {
		t.Fatalf("cross-event hf conflict expected 400, got %d", code)
	}

	// 3. ICS F with "0.3" -> "0.30", zero credit, F->S rejected, duplicate preserves bytes
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": bill, "req_seq_id": "V28-ICS-F",
		"hf_req_id": "HF-ICS-F", "org_hf_req_id": "HF-DED-V28", "trans_stat": "F", "amount": "0.3",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("ICS F failed: %d %+v", code, body)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "hf_req_id": "HF-ICS-F", "duplicate": true, "amount": "0.30",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("ICS F duplicate failed: %d %+v", code, body)
	}
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "hf_req_id": "HF-ICS-F", "trans_stat": "S", "duplicate": true,
	}); code != http.StatusBadRequest {
		t.Fatalf("ICS F->S expected 400, got %d", code)
	}
	qF := postKAC("/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "Q-ICS-F", "req_date": "20261121", "refund_seq_id": "V28-ICS-F",
	})
	if stringValue(qF["trans_stat"]) != "F" || stringValue(qF["refund_amt"]) != "0.30" {
		t.Fatalf("ICS F query mismatch: %+v", qF)
	}

	// Verify 4 valid events total exactly 120 fen on both server and merchant book
	mu.Lock()
	var merchantTotal int64
	for _, v := range bookFen {
		merchantTotal += v
	}
	fRecs := append([]kacReceipt(nil), receipts["V28-ICS-F"]...)
	mu.Unlock()
	if merchantTotal != 120 || len(bookFen) != 4 {
		t.Fatalf("merchant book mismatch: total=%d entries=%+v", merchantTotal, bookFen)
	}
	if len(fRecs) != 2 || fRecs[0].Amt != "0.30" || fRecs[0].Raw != fRecs[1].Raw || fRecs[0].Sig != fRecs[1].Sig {
		t.Fatalf("ICS F receipts mismatch: %+v", fRecs)
	}
	app.mu.Lock()
	if app.subBills[bill].RefundedFen != 120 {
		app.mu.Unlock()
		t.Fatalf("server bill refunded_fen=%d want 120", app.subBills[bill].RefundedFen)
	}
	app.mu.Unlock()

	// 4. Preserve 0.01, active refund settled -> late first InPreRefund, and untouched legacy historical snapshot replay
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "bill_no": bill, "req_seq_id": "V28-CENT", "hf_seq_id": "HF-CENT", "org_hf_req_id": "HF-DED-V28", "amount": "0.01",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("0.01 InPreRefund failed: %d %+v", code, body)
	}
	act := postKAC("/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "V28-ACT-RF", "req_date": "20261121", "bill_no": bill, "refund_amt": "0.19",
	})
	if stringValue(act["resp_code"]) != "00000000" {
		t.Fatalf("active refund failed: %+v", act)
	}
	// Temporarily detach targets so settlement via refund/query leaves Notified=false, then deliver late first InPreRefund
	app.mu.Lock()
	savedTargets := append([]string(nil), app.subNotifyTargets...)
	app.subNotifyTargets = nil
	app.mu.Unlock()
	postKAC("/kac-institutepay-ser/api/refund/query", map[string]any{"req_seq_id": "Q-ACT-1", "req_date": "20261121", "refund_seq_id": "V28-ACT-RF"})
	postKAC("/kac-institutepay-ser/api/refund/query", map[string]any{"req_seq_id": "Q-ACT-2", "req_date": "20261121", "refund_seq_id": "V28-ACT-RF"})
	app.mu.Lock()
	app.subNotifyTargets = savedTargets
	app.mu.Unlock()
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "refund_seq_id": "V28-ACT-RF", "duplicate": true,
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("late first InPreRefund failed: %d %+v", code, body)
	}
	mu.Lock()
	if bookFen["V28-ACT-RF"] != 19 {
		mu.Unlock()
		t.Fatalf("late active refund merchant credit=%d want 19", bookFen["V28-ACT-RF"])
	}
	mu.Unlock()

	// Pre-existing historical snapshot is replayed verbatim without re-normalizing
	legacyPayload := map[string]any{
		"msg_type": subNotifyMsgInPreRef, "resp_code": "00000000", "resp_desc": "退款成功",
		"req_seq_id": "V28-HIST-OLD", "req_date": day, "project_no": "PJ28", "user_no": app.subBills[bill].UserNo,
		"pay_status": "S", "pay_amt": "0.3", "hf_seq_id": "HF-HIST-OLD", "finish_time": day + "090000",
	}
	app.mu.Lock()
	app.subRefunds["V28-HIST-OLD"] = &SubscriptionRefund{
		ReqSeqID: "V28-HIST-OLD", ReqDate: day, ProjectNo: "PJ28", UserNo: app.subBills[bill].UserNo,
		MultiPeriodNo: mp, BillNo: bill, RefundAmt: "0.3", RefundAmtFen: 30, TransStat: "S",
		Source: "background_inpre", HFSeqID: "HF-HIST-OLD", Settled: true, Notified: true,
		Payload: deepCopyJSONMap(legacyPayload),
	}
	app.subRefundHFIdx["HF-HIST-OLD"] = "V28-HIST-OLD"
	app.mu.Unlock()
	gotPayload, _, err := app.applyAndBuildInPreRefundWithOpts(subInPreRefundOpts{HFSeqID: "HF-HIST-OLD", Duplicate: true, Amount: "0.30"})
	if err != nil {
		t.Fatalf("historical snapshot replay failed: %v", err)
	}
	rawA, _ := canonicalKACJSON(legacyPayload)
	rawB, _ := canonicalKACJSON(gotPayload)
	if rawA != rawB {
		t.Fatalf("historical snapshot was altered: got %s want %s", rawB, rawA)
	}
}

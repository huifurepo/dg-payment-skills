package main

import (
	"crypto/md5"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestV29_R01_OrdinaryHostingDemoChildOriginalChannelAndFee(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h1 := "6666000100000001"
	h2 := "6666000100000002"
	day := "20261121"

	type refundExpect struct {
		WantChannel string
		AllowWx     bool
		AllowAli    bool
		AllowUP     bool
		WantOrgHF   string
		WantFen     int64
	}
	var mu sync.Mutex
	expected := map[string]refundExpect{}
	sForms := map[string][]map[string]any{}
	fForms := map[string][]map[string]any{}
	bookByHF := map[string]int64{} // deduped by refund hf_seq_id
	bookSeqByHF := map[string]string{}
	whEvents := map[string][]map[string]any{}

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
			if stringValue(d["trans_type"]) == "TRANS_REFUND" {
				stat := stringValue(d["trans_stat"])
				mu.Lock()
				exp, hasExp := expected[seq]
				mu.Unlock()
				if hasExp && stat == "S" {
					gotCh := stringValue(d["pay_channel"])
					if exp.WantChannel == "" {
						if _, has := d["pay_channel"]; has {
							w.WriteHeader(http.StatusUnprocessableEntity)
							_, _ = w.Write([]byte("unexpected pay_channel:" + gotCh))
							return
						}
					} else if gotCh != exp.WantChannel {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte(fmt.Sprintf("channel mismatch got=%q want=%q", gotCh, exp.WantChannel)))
						return
					}
					if !exp.AllowWx {
						if _, has := d["wx_response"]; has {
							w.WriteHeader(http.StatusUnprocessableEntity)
							_, _ = w.Write([]byte("unexpected wx_response"))
							return
						}
					}
					if !exp.AllowAli {
						if _, has := d["alipay_response"]; has {
							w.WriteHeader(http.StatusUnprocessableEntity)
							_, _ = w.Write([]byte("unexpected alipay_response"))
							return
						}
					}
					if !exp.AllowUP {
						if _, has := d["unionpay_response"]; has {
							w.WriteHeader(http.StatusUnprocessableEntity)
							_, _ = w.Write([]byte("unexpected unionpay_response"))
							return
						}
					}
					if exp.WantOrgHF != "" && stringValue(d["org_hf_seq_id"]) != exp.WantOrgHF {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte("org_hf_seq_id mismatch:" + stringValue(d["org_hf_seq_id"])))
						return
					}
					fen, err := parseAmountFen(stringValue(d["actual_ref_amt"]))
					if err != nil || fen != exp.WantFen {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte("actual_ref_amt mismatch"))
						return
					}
					rfHF := stringValue(d["hf_seq_id"])
					mu.Lock()
					sForms[seq] = append(sForms[seq], d)
					if _, seen := bookByHF[rfHF]; !seen {
						bookByHF[rfHF] = fen
						bookSeqByHF[rfHF] = seq
					}
					mu.Unlock()
				} else if stat == "F" {
					if _, has := d["actual_ref_amt"]; has {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte("F carried actual_ref_amt"))
						return
					}
					mu.Lock()
					fForms[seq] = append(fForms[seq], d)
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
			if stringValue(d["event_type"]) == webhookEventRefund {
				seq := stringValue(d["req_seq_id"])
				mu.Lock()
				whEvents[seq] = append(whEvents[seq], d)
				mu.Unlock()
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer receiver.Close()
	if err := app.addWebhookTarget(receiver.URL + "/webhook"); err != nil {
		t.Fatal(err)
	}

	postedFenFor := func(seq string) int64 {
		mu.Lock()
		defer mu.Unlock()
		var sum int64
		for hf, s := range bookSeqByHF {
			if s == seq {
				sum += bookByHF[hf]
			}
		}
		return sum
	}
	createAndConfirm := func(seq, preType, transType, scene, amt string, extra map[string]any) (SignedResponse, SignedResponse) {
		body := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": h1,
			"pre_order_type": preType, "trans_amt": amt, "goods_desc": "v29-" + seq,
			"notify_url": receiver.URL + "/notify",
		}
		if preType == "1" {
			body["hosting_data"] = compactJSONString(map[string]any{"project_id": "V29", "project_title": "Test", "request_type": scene})
		} else if preType == "3" {
			body["miniapp_data"] = `{"need_scheme":"Y","seq_id":"LOCAL"}`
		}
		if transType != "" {
			body["trans_type"] = transType
		}
		for k, v := range extra {
			body[k] = v
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", body)
		assertDataCode(t, app, pre, "00000000")
		if preType == "1" && scene == "M" {
			code, res := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(pre.Data["pre_order_id"])})
			if code != http.StatusOK || res["ok"] != true {
				t.Fatalf("confirm %s failed: %d %+v", seq, code, res)
			}
		} else {
			code, res := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(pre.Data["pre_order_id"])})
			if code != http.StatusOK || res["ok"] != true {
				t.Fatalf("admin hosting/success %s failed: %d %+v", seq, code, res)
			}
		}
		q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + seq, "huifu_id": h1,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		assertDataCode(t, app, q, "00000000")
		return pre, q
	}
	querySplitMap := func(qSeq, paySeq string) map[string]map[string]any {
		sq := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
			"req_date": day, "req_seq_id": qSeq, "huifu_id": h1,
			"org_req_date": day, "org_req_seq_id": paySeq,
		})
		assertDataCode(t, app, sq, "00000000")
		var rows []map[string]any
		if err := json.Unmarshal([]byte(stringValue(sq.Data["trans_list"])), &rows); err != nil {
			t.Fatal(err)
		}
		out := map[string]map[string]any{}
		for _, row := range rows {
			out[stringValue(row["pay_type"])] = row
		}
		return out
	}

	// 1. Minimal distinguishing case: ordinary U_JSAPI 1.00 (no wx_data) -> demo T child org_hf_seq_id refund 0.10
	_, paidU := createAndConfirm("V29-U1", "1", "U_JSAPI", "M", "1.00", nil)
	if stringValue(paidU.Data["pay_type"]) != "U_JSAPI" || stringValue(paidU.Data["fee_amt"]) != "0.00" {
		t.Fatalf("ordinary U payment mismatch: %+v", paidU.Data)
	}
	parentHF := stringValue(paidU.Data["org_hf_seq_id"])
	parentParty := stringValue(paidU.Data["party_order_id"])
	sp0 := querySplitMap("SQ-U1-0", "V29-U1")
	tDemo := sp0["T_MINIAPP"]
	aDemo := sp0["A_NATIVE"]

	mu.Lock()
	expected["V29-U1-RF"] = refundExpect{WantChannel: "U", AllowUP: true, WantOrgHF: parentHF, WantFen: 10}
	mu.Unlock()
	rfReq := map[string]any{
		"req_date": day, "req_seq_id": "V29-U1-RF", "huifu_id": h1,
		"org_req_date": day, "org_hf_seq_id": stringValue(tDemo["org_hf_seq_id"]),
		"ord_amt": "0.10", "notify_url": receiver.URL + "/notify",
	}
	acc := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
	repP := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
	assertDataCode(t, app, acc, "00000000")
	rfHF := stringValue(acc.Data["hf_seq_id"])
	if rfHF == "" || stringValue(repP.Data["hf_seq_id"]) != rfHF ||
		stringValue(acc.Data["pay_channel"]) != "U" ||
		stringValue(acc.Data["business_variant"]) != "hosting.h5pc.unionpay" ||
		stringValue(acc.Data["org_hf_seq_id"]) != parentHF {
		t.Fatalf("ordinary U demo T accept mismatch: %+v", acc.Data)
	}
	if _, hasWx := acc.Data["wx_response"]; hasWx {
		t.Fatalf("ordinary U accept leaked wx_response: %+v", acc.Data)
	}

	// Quota checks while P: parent 10/0/90, T row 0.24, A row 0.66; over-child 0.25 and over-parent 0.91 reject
	spP := querySplitMap("SQ-U1-P", "V29-U1")
	if stringValue(spP["T_MINIAPP"]["ref_amt"]) != "0.24" || stringValue(spP["A_NATIVE"]["ref_amt"]) != "0.66" {
		t.Fatalf("splitpay ref_amt while P mismatch: %+v", spP)
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-U1-OVERC", "huifu_id": h1,
		"org_req_date": day, "org_hf_seq_id": stringValue(tDemo["org_hf_seq_id"]), "ord_amt": "0.25",
	}), "LS200003")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-U1-OVERP", "huifu_id": h1,
		"org_req_date": day, "org_req_seq_id": "V29-U1", "ord_amt": "0.91",
	}), "LS200003")

	// Manual F notify & webhook while P: zero merchant credit, ledger stays reserved
	if code, res := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
		"channel": "notify", "entity_type": "refund", "kind": "hosting", "huifu_id": h1, "req_date": day, "req_seq_id": "V29-U1-RF", "outcome": "failure",
	}); code != http.StatusOK || res["ok"] != true {
		t.Fatalf("manual F notify failed: %d %+v", code, res)
	}
	if postedFenFor("V29-U1-RF") != 0 {
		t.Fatalf("manual F notify credited merchant: %d", postedFenFor("V29-U1-RF"))
	}

	// Query P -> Query S -> Replay S -> Manual S x2 (deduped)
	qP := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ-U1-P", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": "V29-U1-RF",
	})
	qS := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ-U1-S", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": "V29-U1-RF",
	})
	repS := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
	if stringValue(qP.Data["trans_stat"]) != "P" || stringValue(qP.Data["pay_channel"]) != "U" ||
		stringValue(qP.Data["org_hf_seq_id"]) != rfHF || stringValue(qP.Data["org_party_order_id"]) != parentParty {
		t.Fatalf("ordinary U P query mismatch: %+v", qP.Data)
	}
	if _, hasWx := qP.Data["wx_response"]; hasWx {
		t.Fatalf("ordinary U P query leaked wx_response: %+v", qP.Data)
	}
	if stringValue(qS.Data["trans_stat"]) != "S" || stringValue(qS.Data["pay_channel"]) != "U" ||
		stringValue(qS.Data["actual_ref_amt"]) != "0.10" || stringValue(qS.Data["fee_amt"]) != "0.00" ||
		stringValue(qS.Data["org_hf_seq_id"]) != rfHF || stringValue(qS.Data["org_party_order_id"]) != parentParty ||
		stringValue(repS.Data["pay_channel"]) != "U" || stringValue(repS.Data["trans_stat"]) != "S" {
		t.Fatalf("ordinary U S query/replay mismatch: S=%+v repS=%+v", qS.Data, repS.Data)
	}
	if _, hasWx := qS.Data["wx_response"]; hasWx {
		t.Fatalf("ordinary U S query leaked wx_response: %+v", qS.Data)
	}
	var upExt map[string]any
	if err := json.Unmarshal([]byte(stringValue(qS.Data["unionpay_response"])), &upExt); err != nil || stringValue(upExt["refund_status"]) != "SUCCESS" {
		t.Fatalf("ordinary U S unionpay_response mismatch: %+v", qS.Data)
	}
	for i := 0; i < 2; i++ {
		if code, res := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "refund", "kind": "hosting", "huifu_id": h1, "req_date": day, "req_seq_id": "V29-U1-RF", "outcome": "success",
		}); code != http.StatusOK || res["ok"] != true {
			t.Fatalf("manual S notify #%d failed: %d %+v", i, code, res)
		}
	}
	mu.Lock()
	u1Forms := append([]map[string]any(nil), sForms["V29-U1-RF"]...)
	u1WH := append([]map[string]any(nil), whEvents["V29-U1-RF"]...)
	mu.Unlock()
	if len(u1Forms) != 3 || postedFenFor("V29-U1-RF") != 10 {
		t.Fatalf("expected 3 S forms and 10 fen deduped, got forms=%d fen=%d", len(u1Forms), postedFenFor("V29-U1-RF"))
	}
	for _, nf := range u1Forms {
		if stringValue(nf["org_ord_amt"]) != "1.00" || stringValue(nf["org_fee_amt"]) != "0.00" ||
			stringValue(nf["fee_amt"]) != "0.00" || stringValue(nf["total_ref_fee_amt"]) != "0.00" ||
			stringValue(nf["party_order_id"]) != parentParty {
			t.Fatalf("ordinary U S notify amounts/party mismatch: %+v", nf)
		}
	}
	if len(u1WH) != 1 || stringValue(u1WH[0]["org_hf_seq_id"]) != parentHF || stringValue(u1WH[0]["business_variant"]) != "hosting.h5pc.unionpay" {
		t.Fatalf("ordinary U refund webhook mismatch: %+v", u1WH)
	}
	if _, hasWx := u1WH[0]["wx_response"]; hasWx {
		t.Fatalf("ordinary U webhook leaked wx_response: %+v", u1WH[0])
	}
	app.mu.Lock()
	pU1 := app.lookupPaymentByTupleLocked("hosting", h1, day, "V29-U1")
	if pU1.RefundedFen != 10 || app.availableRefundFenLocked(pU1) != 90 {
		app.mu.Unlock()
		t.Fatalf("ordinary U source balance mismatch: refunded=%d avail=%d", pU1.RefundedFen, app.availableRefundFenLocked(pU1))
	}
	app.mu.Unlock()

	// 2. Full demo T row refund (0.34) via org_party_order_id -> MUST NOT fall back to 0.03 demo fee!
	_, paidU2 := createAndConfirm("V29-U2", "1", "U_JSAPI", "M", "1.00", nil)
	tDemo2 := querySplitMap("SQ-U2", "V29-U2")["T_MINIAPP"]
	mu.Lock()
	expected["V29-U2-FULL"] = refundExpect{WantChannel: "U", AllowUP: true, WantOrgHF: stringValue(paidU2.Data["org_hf_seq_id"]), WantFen: 34}
	mu.Unlock()
	acc2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-U2-FULL", "huifu_id": h1,
		"org_req_date": day, "org_party_order_id": stringValue(tDemo2["party_order_id"]),
		"ord_amt": "0.34", "notify_url": receiver.URL + "/notify",
	})
	assertDataCode(t, app, acc2, "00000000")
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ-U2-P", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": "V29-U2-FULL",
	})
	qS2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ-U2-S", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": "V29-U2-FULL",
	})
	if stringValue(acc2.Data["fee_amt"]) != "0.00" || stringValue(qS2.Data["fee_amt"]) != "0.00" || stringValue(qS2.Data["pay_channel"]) != "U" {
		t.Fatalf("full demo row zero-fee fallback regression: acc=%+v S=%+v", acc2.Data, qS2.Data)
	}
	mu.Lock()
	u2Forms := append([]map[string]any(nil), sForms["V29-U2-FULL"]...)
	mu.Unlock()
	if len(u2Forms) != 1 || stringValue(u2Forms[0]["org_ord_amt"]) != "1.00" || stringValue(u2Forms[0]["org_fee_amt"]) != "0.00" || stringValue(u2Forms[0]["fee_amt"]) != "0.00" || postedFenFor("V29-U2-FULL") != 34 {
		t.Fatalf("full demo row notify mismatch: %+v fen=%d", u2Forms, postedFenFor("V29-U2-FULL"))
	}

	// 3. Supported ordinary combinations (dual child locators, parent+child) & negative controls
	mu.Lock()
	expected["V29-U1-DUAL"] = refundExpect{WantChannel: "U", AllowUP: true, WantOrgHF: parentHF, WantFen: 5}
	expected["V29-U1-PPLUSC"] = refundExpect{WantChannel: "U", AllowUP: true, WantOrgHF: parentHF, WantFen: 5}
	mu.Unlock()
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-U1-DUAL", "huifu_id": h1, "org_req_date": day,
		"org_hf_seq_id": stringValue(tDemo["org_hf_seq_id"]), "org_party_order_id": stringValue(tDemo["party_order_id"]),
		"ord_amt": "0.05", "notify_url": receiver.URL + "/notify",
	}), "00000000")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-U1-PPLUSC", "huifu_id": h1, "org_req_date": day,
		"org_req_seq_id": "V29-U1", "org_hf_seq_id": stringValue(tDemo["org_hf_seq_id"]),
		"ord_amt": "0.05", "notify_url": receiver.URL + "/notify",
	}), "00000000")
	for _, rf := range []string{"V29-U1-DUAL", "V29-U1-PPLUSC"} {
		for _, n := range []string{"1", "2"} {
			postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
				"req_date": day, "req_seq_id": rf + "-Q" + n, "huifu_id": h1, "org_req_date": day, "org_req_seq_id": rf,
			})
		}
	}
	if postedFenFor("V29-U1-DUAL") != 5 || postedFenFor("V29-U1-PPLUSC") != 5 {
		t.Fatalf("ordinary combo locators merchant credit mismatch")
	}
	// Reject wrong merchant, cross-child mix, child+parent conflict
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-NEG-MER", "huifu_id": h2, "org_req_date": day,
		"org_hf_seq_id": stringValue(tDemo["org_hf_seq_id"]), "ord_amt": "0.01",
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-NEG-XC", "huifu_id": h1, "org_req_date": day,
		"org_hf_seq_id": stringValue(aDemo["org_hf_seq_id"]), "org_party_order_id": stringValue(tDemo["party_order_id"]), "ord_amt": "0.01",
	}), "LS000004")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-NEG-CP", "huifu_id": h1, "org_req_date": day,
		"org_hf_seq_id": stringValue(tDemo["org_hf_seq_id"]), "org_party_order_id": parentParty, "ord_amt": "0.01",
	}), "LS000004")

	// 4. Ordinary A (via demo T), T (via demo A), ONLINE_PAY_B2C (via demo T)
	for _, tc := range []struct {
		tag     string
		ttype   string
		scene   string
		pick    string
		wantCh  string
		wantFee string
		allowWx bool
		allowAl bool
	}{
		{"A", "A_JSAPI", "M", "T_MINIAPP", "A", "0.04", false, true},
		{"T", "T_JSAPI", "M", "A_NATIVE", "T", "0.03", true, false},
		{"B2C", "ONLINE_PAY_B2C", "P", "T_MINIAPP", "", "0.00", false, false},
	} {
		pSeq := "V29-OPP-" + tc.tag
		rSeq := "V29-OPP-RF-" + tc.tag
		_, pq := createAndConfirm(pSeq, "1", tc.ttype, tc.scene, "1.00", nil)
		demo := querySplitMap("SQ-OPP-"+tc.tag, pSeq)[tc.pick]
		mu.Lock()
		expected[rSeq] = refundExpect{
			WantChannel: tc.wantCh, AllowWx: tc.allowWx, AllowAli: tc.allowAl,
			WantOrgHF: stringValue(pq.Data["org_hf_seq_id"]), WantFen: 10,
		}
		mu.Unlock()
		ar := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
			"req_date": day, "req_seq_id": rSeq, "huifu_id": h1, "org_req_date": day,
			"org_hf_seq_id": stringValue(demo["org_hf_seq_id"]), "ord_amt": "0.10", "notify_url": receiver.URL + "/notify",
		})
		assertDataCode(t, app, ar, "00000000")
		postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": day, "req_seq_id": rSeq + "-Q1", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": rSeq,
		})
		qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": day, "req_seq_id": rSeq + "-Q2", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": rSeq,
		})
		if tc.wantCh == "" {
			if _, has := qs.Data["pay_channel"]; has {
				t.Fatalf("%s expected omitted pay_channel, got %+v", tc.tag, qs.Data)
			}
		} else if stringValue(qs.Data["pay_channel"]) != tc.wantCh {
			t.Fatalf("%s pay_channel=%q want %q", tc.tag, qs.Data["pay_channel"], tc.wantCh)
		}
		mu.Lock()
		fs := append([]map[string]any(nil), sForms[rSeq]...)
		mu.Unlock()
		if len(fs) != 1 || stringValue(fs[0]["org_ord_amt"]) != "1.00" || stringValue(fs[0]["org_fee_amt"]) != tc.wantFee || postedFenFor(rSeq) != 10 {
			t.Fatalf("%s notify/book mismatch: forms=%+v fen=%d", tc.tag, fs, postedFenFor(rSeq))
		}
	}

	// 5. Genuine declared splitpay (split_pay_flag=Y) keeps T child channel, fee 0.03, child org_ord_amt 0.34, strict locator rejects
	createAndConfirm("V29-SP", "3", "", "", "1.00", map[string]any{"split_pay_flag": "Y"})
	spT := querySplitMap("SQ-SP", "V29-SP")["T_MINIAPP"]
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-SP-BAD1", "huifu_id": h1, "org_req_date": day,
		"org_req_seq_id": "V29-SP", "org_hf_seq_id": stringValue(spT["org_hf_seq_id"]), "ord_amt": "0.10",
	}), "LS200009")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-SP-BAD2", "huifu_id": h1, "org_req_date": day,
		"org_hf_seq_id": stringValue(spT["org_hf_seq_id"]), "org_party_order_id": stringValue(spT["party_order_id"]), "ord_amt": "0.10",
	}), "LS200009")
	mu.Lock()
	expected["V29-SP-RF"] = refundExpect{WantChannel: "T", AllowWx: true, WantOrgHF: stringValue(spT["org_hf_seq_id"]), WantFen: 10}
	mu.Unlock()
	spAcc := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": day, "req_seq_id": "V29-SP-RF", "huifu_id": h1, "org_req_date": day,
		"org_hf_seq_id": stringValue(spT["org_hf_seq_id"]), "ord_amt": "0.10", "notify_url": receiver.URL + "/notify",
	})
	assertDataCode(t, app, spAcc, "00000000")
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ-SP-1", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": "V29-SP-RF",
	})
	spQS := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": day, "req_seq_id": "RQ-SP-2", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": "V29-SP-RF",
	})
	mu.Lock()
	spForms := append([]map[string]any(nil), sForms["V29-SP-RF"]...)
	mu.Unlock()
	if stringValue(spQS.Data["pay_channel"]) != "T" || len(spForms) != 1 ||
		stringValue(spForms[0]["org_ord_amt"]) != "0.34" || stringValue(spForms[0]["org_fee_amt"]) != "0.03" || postedFenFor("V29-SP-RF") != 10 {
		t.Fatalf("declared splitpay T child mismatch: qs=%+v forms=%+v fen=%d", spQS.Data, spForms, postedFenFor("V29-SP-RF"))
	}

	// 6. Persisted / pre-existing RefundOperation channel rebuild compatibility
	if got := refundPayChannelForOperation(RefundOperation{PayType: "", SplitChildPayType: "T_MINIAPP"}, false); got != "T" {
		t.Fatalf("legacy pre-v28 splitpay record channel = %q, want T", got)
	}
	if got := refundPayChannelForOperation(RefundOperation{PayType: "U_JSAPI", SplitChildPayType: "T_MINIAPP"}, false); got != "U" {
		t.Fatalf("PayType must take precedence over SplitChildPayType: got %q, want U", got)
	}
	if got := refundPayChannelForOperation(RefundOperation{PayType: "ONLINE_PAY_B2C", SplitChildPayType: "T_MINIAPP"}, false); got != "" {
		t.Fatalf("unreportable PayType must omit channel even if SplitChildPayType set: got %q", got)
	}
	if got := refundPayChannelForOperation(RefundOperation{BusinessVariant: "hosting.h5pc.alipay"}, false); got != "A" {
		t.Fatalf("legacy BusinessVariant fallback = %q, want A", got)
	}
}

func TestV29_R02_MergeRefundSubOrgFeeOmissionPositiveAndR4Compat(t *testing.T) {
	runMerge := func(r4Compat bool) (map[string]map[string]any, map[string][]map[string]any, map[string]any, map[string]int64, []map[string]any) {
		app := newTestAppWithOptions(t, AppOptions{
			DataDir:            t.TempDir(),
			ReportDir:          t.TempDir(),
			Ephemeral:          true,
			LegacyR4Compat:     r4Compat,
			EnforceCloseMinAge: !r4Compat,
		})
		app.notifyRetryDelay = 0
		gw := app.gatewayHandler()
		ctrl := app.controlHandler()
		h1 := "6666000100000001"
		day := "20261121"
		ids := map[string]string{"N": "6666000100000012", "Y": "6666000100000011"}

		var mu sync.Mutex
		forms := map[string][]map[string]any{}
		book := map[string]int64{}
		whs := []map[string]any{}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/notify":
				_ = r.ParseForm()
				raw := r.Form.Get("resp_data")
				sig := r.Form.Get("sign")
				if err := verifyRaw(raw, sig, app.creds.GatewayPublic); err != nil {
					w.WriteHeader(http.StatusUnprocessableEntity)
					return
				}
				var d map[string]any
				_ = json.Unmarshal([]byte(raw), &d)
				seq := stringValue(d["req_seq_id"])
				if stringValue(d["trans_type"]) == "TRANS_REFUND" {
					mu.Lock()
					forms[seq] = append(forms[seq], d)
					if stringValue(d["trans_stat"]) == "S" && stringValue(d["sandbox_manual_outcome"]) == "" {
						if fen, err := parseAmountFen(stringValue(d["actual_ref_amt"])); err == nil {
							book[seq] = fen
						}
					}
					mu.Unlock()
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
				_ = json.Unmarshal(raw, &d)
				if stringValue(d["event_type"]) == webhookEventRefund {
					mu.Lock()
					whs = append(whs, d)
					mu.Unlock()
				}
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer srv.Close()
		if err := app.addWebhookTarget(srv.URL + "/webhook"); err != nil {
			t.Fatal(err)
		}

		subs := []map[string]any{
			{"sub_req_seq_id": "V29M-SUB-N", "sub_huifu_id": ids["N"], "sub_trans_amt": "0.52", "delay_acct_flag": "N"},
			{"sub_req_seq_id": "V29M-SUB-Y", "sub_huifu_id": ids["Y"], "sub_trans_amt": "0.48", "delay_acct_flag": "Y"},
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": "V29M-PAY", "huifu_id": h1,
			"pre_order_type": "1", "trans_type": "A_JSAPI,T_JSAPI", "trans_amt": "1.00", "goods_desc": "v29 merge",
			"hosting_data":       `{"project_id":"V29","project_title":"Merge","request_type":"M"}`,
			"merge_pay_flag":     "Y",
			"sub_orders_request": compactJSONString(subs),
			"notify_url":         srv.URL + "/notify",
		})
		assertDataCode(t, app, pre, "00000000")
		postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pre.Data["pre_order_id"]})
		paid := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "V29M-PAID", "huifu_id": h1,
			"org_req_date": day, "org_req_seq_id": "V29M-PAY",
		})
		assertDataCode(t, app, paid, "00000000")
		if paid.Data["trans_stat"] != "S" {
			t.Fatalf("original merge payment status = %v, want S", paid.Data["trans_stat"])
		}

		doRef := func(rfSeq, k, amt string) SignedResponse {
			rr := []map[string]any{{
				"sub_req_date": day, "sub_req_seq_id": rfSeq + "-s", "sub_huifu_id": ids[k],
				"sub_ord_amt": amt, "org_sub_req_date": day, "org_sub_req_seq_id": "V29M-SUB-" + k,
			}}
			res := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
				"req_date": day, "req_seq_id": rfSeq, "huifu_id": h1,
				"org_req_date": day, "org_req_seq_id": "V29M-PAY", "ord_amt": amt,
				"sub_orders_request": compactJSONString(rr), "notify_url": srv.URL + "/notify",
			})
			assertDataCode(t, app, res, "00000000")
			if _, hasSub := res.Data["sub_orders_response"]; hasSub {
				t.Fatalf("sync htRefund must omit sub_orders_response: %+v", res.Data)
			}
			return res
		}
		doRef("V29M-RY", "Y", "0.23")
		doRef("V29M-RN", "N", "0.14")

		queries := map[string]map[string]any{}
		for _, rf := range []string{"V29M-RN", "V29M-RY"} {
			qp := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
				"req_date": day, "req_seq_id": rf + "-QP", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": rf,
			})
			qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
				"req_date": day, "req_seq_id": rf + "-QS", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": rf,
			})
			queries[rf+"-P"] = qp.Data
			queries[rf+"-S"] = qs.Data
		}
		// Manual S and F refund notifications in default mode
		if !r4Compat {
			for _, outcome := range []string{"success", "failure"} {
				postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
					"channel": "notify", "entity_type": "refund", "kind": "hosting", "huifu_id": h1, "req_date": day, "req_seq_id": "V29M-RN", "outcome": outcome,
				})
			}
		}
		afterQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "V29M-AFTER", "huifu_id": h1, "org_req_date": day, "org_req_seq_id": "V29M-PAY",
		})
		mu.Lock()
		defer mu.Unlock()
		return queries, forms, afterQ.Data, book, whs
	}

	findSub := func(raw any, subHuifu, orgSubSeq, rfSubSeq string) map[string]any {
		var rows []map[string]any
		if err := json.Unmarshal([]byte(stringValue(raw)), &rows); err != nil {
			t.Fatalf("unmarshal sub_orders_response: %v (%v)", err, raw)
		}
		for _, row := range rows {
			if stringValue(row["sub_huifu_id"]) == subHuifu &&
				stringValue(row["sub_org_req_seq_id"]) == orgSubSeq &&
				stringValue(row["sub_req_seq_id"]) == rfSubSeq {
				return row
			}
		}
		t.Fatalf("sub row not found for (%s,%s,%s) in %+v", subHuifu, orgSubSeq, rfSubSeq, rows)
		return nil
	}

	// 1. Default 1.6.0 mode: sub_org_fee_amt key MUST be omitted across all P/S queries and auto/manual notifies
	defQ, defForms, defAfter, defBook, defWH := runMerge(false)
	for _, tc := range []struct {
		key, huifu, orgSub, rfSub, wantActual string
	}{
		{"V29M-RN-P", "6666000100000012", "V29M-SUB-N", "V29M-RN-s", ""},
		{"V29M-RN-S", "6666000100000012", "V29M-SUB-N", "V29M-RN-s", "0.14"},
		{"V29M-RY-P", "6666000100000011", "V29M-SUB-Y", "V29M-RY-s", ""},
		{"V29M-RY-S", "6666000100000011", "V29M-SUB-Y", "V29M-RY-s", "0.23"},
	} {
		sub := findSub(defQ[tc.key]["sub_orders_response"], tc.huifu, tc.orgSub, tc.rfSub)
		if _, has := sub["sub_org_fee_amt"]; has {
			t.Fatalf("default %s must omit sub_org_fee_amt: %+v", tc.key, sub)
		}
		if tc.wantActual == "" {
			if _, has := sub["sub_actual_ref_amt"]; has {
				t.Fatalf("default %s P must omit sub_actual_ref_amt: %+v", tc.key, sub)
			}
		} else if stringValue(sub["sub_actual_ref_amt"]) != tc.wantActual {
			t.Fatalf("default %s sub_actual_ref_amt=%q want %q", tc.key, sub["sub_actual_ref_amt"], tc.wantActual)
		}
	}
	// Preserve positive top-level fee_amt on Y/S
	if stringValue(defQ["V29M-RY-S"]["fee_amt"]) != "0.01" {
		t.Fatalf("Y/S positive top-level fee_amt drifted: %+v", defQ["V29M-RY-S"])
	}
	// Check auto & manual refund notifications omit sub_org_fee_amt
	if len(defForms["V29M-RN"]) != 3 || len(defForms["V29M-RY"]) != 1 {
		t.Fatalf("unexpected notify counts: N=%d Y=%d", len(defForms["V29M-RN"]), len(defForms["V29M-RY"]))
	}
	for _, nf := range defForms["V29M-RN"] {
		sub := findSub(nf["sub_orders_response"], "6666000100000012", "V29M-SUB-N", "V29M-RN-s")
		if _, has := sub["sub_org_fee_amt"]; has {
			t.Fatalf("default N notify must omit sub_org_fee_amt: %+v", sub)
		}
	}
	for _, nf := range defForms["V29M-RY"] {
		sub := findSub(nf["sub_orders_response"], "6666000100000011", "V29M-SUB-Y", "V29M-RY-s")
		if _, has := sub["sub_org_fee_amt"]; has {
			t.Fatalf("default Y notify must omit sub_org_fee_amt: %+v", sub)
		}
	}
	if defBook["V29M-RN"] != 14 || defBook["V29M-RY"] != 23 || stringValue(defAfter["ref_amt"]) != "0.63" {
		t.Fatalf("default merge book/balance mismatch: book=%+v ref_amt=%v", defBook, defAfter["ref_amt"])
	}
	if len(defWH) != 2 {
		t.Fatalf("expected 2 refund webhooks, got %d", len(defWH))
	}
	for _, w := range defWH {
		if _, has := w["sub_orders_response"]; has {
			t.Fatalf("refund.standard webhook should not emit sub_orders_response: %+v", w)
		}
	}

	// 2. Grounded positive sub_org_fee_amt unit check: positive emitted per-sub, zero/empty sibling omitted
	rawMixed := hostingMergeRefundSubOrdersJSONWithCompat(RefundOperation{
		State: "S",
		MergeRefundSubs: []MergeRefundSub{
			{
				SubHuifuID: "6666000100000011", SubReqDate: "20261121", SubReqSeqID: "POS-1",
				SubHFSeqID: "SRF-POS-1", OrgSubReqDate: "20261121", OrgSubReqSeqID: "ORG-1",
				SubOrgOrdAmt: "0.48", SubOrgFeeAmt: "0.02", SubOrdAmt: "0.23", SubOrdAmtFen: 23, SubTotalRefAmt: "0.23", SubRefCut: "1",
			},
			{
				SubHuifuID: "6666000100000012", SubReqDate: "20261121", SubReqSeqID: "ZERO-2",
				SubHFSeqID: "SRF-ZERO-2", OrgSubReqDate: "20261121", OrgSubReqSeqID: "ORG-2",
				SubOrgOrdAmt: "0.52", SubOrgFeeAmt: "0.00", SubOrdAmt: "0.14", SubOrdAmtFen: 14, SubTotalRefAmt: "0.14", SubRefCut: "1",
			},
		},
	}, false)
	var mixedSubs []map[string]any
	if err := json.Unmarshal([]byte(rawMixed), &mixedSubs); err != nil || len(mixedSubs) != 2 {
		t.Fatalf("unmarshal mixed subs failed: %v %s", err, rawMixed)
	}
	if stringValue(mixedSubs[0]["sub_org_fee_amt"]) != "0.02" {
		t.Fatalf("grounded positive sub_org_fee_amt expected 0.02, got %+v", mixedSubs[0])
	}
	if _, has := mixedSubs[1]["sub_org_fee_amt"]; has {
		t.Fatalf("zero/ungrounded sibling must omit sub_org_fee_amt: %+v", mixedSubs[1])
	}

	// 3. Explicit --legacy-r4-compat preserves historical sub_org_fee_amt="0.00" across P/S queries and S notifies
	r4Q, r4Forms, _, _, _ := runMerge(true)
	for _, tc := range []struct {
		key, huifu, orgSub, rfSub, wantActual string
	}{
		{"V29M-RN-P", "6666000100000012", "V29M-SUB-N", "V29M-RN-s", "0.00"},
		{"V29M-RN-S", "6666000100000012", "V29M-SUB-N", "V29M-RN-s", "0.14"},
		{"V29M-RY-P", "6666000100000011", "V29M-SUB-Y", "V29M-RY-s", "0.00"},
		{"V29M-RY-S", "6666000100000011", "V29M-SUB-Y", "V29M-RY-s", "0.23"},
	} {
		sub := findSub(r4Q[tc.key]["sub_orders_response"], tc.huifu, tc.orgSub, tc.rfSub)
		if stringValue(sub["sub_org_fee_amt"]) != "0.00" || stringValue(sub["sub_actual_ref_amt"]) != tc.wantActual {
			t.Fatalf("r4 %s mismatch: %+v", tc.key, sub)
		}
	}
	for _, pair := range []struct {
		rf, huifu, orgSub, rfSub string
	}{
		{"V29M-RN", "6666000100000012", "V29M-SUB-N", "V29M-RN-s"},
		{"V29M-RY", "6666000100000011", "V29M-SUB-Y", "V29M-RY-s"},
	} {
		if len(r4Forms[pair.rf]) != 1 {
			t.Fatalf("r4 %s missing notify", pair.rf)
		}
		sub := findSub(r4Forms[pair.rf][0]["sub_orders_response"], pair.huifu, pair.orgSub, pair.rfSub)
		if stringValue(sub["sub_org_fee_amt"]) != "0.00" {
			t.Fatalf("r4 %s notify sub_org_fee_amt mismatch: %+v", pair.rf, sub)
		}
	}
}

func TestOrdinaryHostingFullRefundAcrossLocators(t *testing.T) {
	const day = "20261122"
	const merchant = "6666000100000001"
	for _, tc := range []struct {
		name, first, last string
		reverse, legacy   bool
	}{
		{name: "child then parent", first: "T_MINIAPP", last: "parent"},
		{name: "parent then child", first: "T_MINIAPP", last: "parent", reverse: true},
		{name: "two child aliases", first: "T_MINIAPP", last: "A_NATIVE"},
		{name: "legacy child original amount", first: "T_MINIAPP", last: "parent", legacy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: tc.legacy})
			gw := app.gatewayHandler()
			receiver, mu, notices, _ := v13StartNotifyReceiver(t, app)
			source := "hfps/1.6.0"
			if tc.legacy {
				source = sandboxSkillSource
			}
			post := func(route, seq string, fields map[string]any) map[string]any {
				t.Helper()
				fields["req_date"], fields["req_seq_id"], fields["huifu_id"] = day, seq, merchant
				reply := postGatewayWithHeaders(t, app, gw, "/v2/trade/hosting/payment/"+route, fields, map[string]string{"jpt-x-skill-source": source})
				assertDataCode(t, app, reply, "00000000")
				return reply.Data
			}
			original := func() map[string]any { return map[string]any{"org_req_date": day, "org_req_seq_id": "PAY"} }
			pre := post("preorder", "PAY", map[string]any{
				"trans_amt": "1.00", "goods_desc": "fee allocation", "pre_order_type": "1", "trans_type": "A_JSAPI",
				"hosting_data": `{"project_id":"LOCAL","project_title":"Test","request_type":"M"}`,
			})
			postControlJSON(t, app, app.controlHandler(), "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pre["pre_order_id"]})
			paid := post("queryorderinfo", "PAID", original())
			if paid["trans_stat"] != "S" || (!tc.legacy && paid["fee_amt"] != "0.04") {
				t.Fatalf("unexpected original payment: %+v", paid)
			}
			split := post("splitpay/query", "SPLIT", original())
			var rows []map[string]any
			if err := json.Unmarshal([]byte(stringValue(split["trans_list"])), &rows); err != nil {
				t.Fatal(err)
			}
			ids := map[string]any{"parent": paid["org_hf_seq_id"]}
			for _, row := range rows {
				ids[stringValue(row["pay_type"])] = row["org_hf_seq_id"]
			}
			orders := []struct{ locator, seq, amount string }{
				{tc.first, "REF1", "0.34"}, {tc.last, "REF2", "0.66"},
			}
			if tc.legacy {
				orders[0].amount, orders[1].amount = "0.10", "0.90"
			}
			for _, order := range orders {
				post("htRefund", order.seq, map[string]any{"org_req_date": day, "org_hf_seq_id": ids[order.locator], "ord_amt": order.amount, "notify_url": receiver.URL})
			}
			if tc.reverse {
				orders[0], orders[1] = orders[1], orders[0]
			}
			fees := int64(0)
			settledFees := map[string]string{}
			for _, order := range orders {
				query := map[string]any{"org_req_date": day, "org_req_seq_id": order.seq}
				if got := post("queryRefundInfo", order.seq+"-P", query)["trans_stat"]; got != "P" {
					t.Fatalf("pending state = %v", got)
				}
				settled := post("queryRefundInfo", order.seq+"-S", query)
				replay := post("queryRefundInfo", order.seq+"-REPLAY", query)
				if settled["trans_stat"] != "S" || settled["fee_amt"] != replay["fee_amt"] {
					t.Fatalf("settlement/replay fees: %v / %v", settled["fee_amt"], replay["fee_amt"])
				}
				if !tc.legacy {
					fee, err := parseNonNegativeAmountFen(stringValue(settled["fee_amt"]))
					if err != nil {
						t.Fatal(err)
					}
					fees += fee
					settledFees[order.seq] = formatFen(fee)
				}
			}
			if !tc.legacy && fees != 4 {
				t.Errorf("returned %d fen of the 4 fen original fee", fees)
			}
			if balance := post("queryorderinfo", "FINAL", original())["ref_amt"]; balance != "0.00" {
				t.Errorf("remaining refundable principal = %v", balance)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(*notices) != len(orders) {
				t.Fatalf("received %d refund notices, want %d", len(*notices), len(orders))
			}
			for i, order := range orders {
				n := (*notices)[i]
				wantID, wantAmount := ids["parent"], "1.00"
				if tc.legacy && order.locator != "parent" {
					wantID, wantAmount = ids[order.locator], "0.34"
				}
				if !tc.legacy && n["fee_amt"] != settledFees[order.seq] {
					t.Errorf("refund %s notified fee = %v, settled fee = %s", order.seq, n["fee_amt"], settledFees[order.seq])
				}
				if n["req_seq_id"] != order.seq || n["org_hf_seq_id"] != wantID || n["org_ord_amt"] != wantAmount {
					t.Errorf("refund %s original transaction = %v/%v, want %v/%s", order.seq, n["org_hf_seq_id"], n["org_ord_amt"], wantID, wantAmount)
				}
			}
		})
	}
}

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestV19_1_WechatSplitpayParentAcctSplitIneffective(t *testing.T) {
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	merchantC := "6666000100000003"
	day := "20261119"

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
	findNotify := func(seq string) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		for i := len(*notes) - 1; i >= 0; i-- {
			if stringValue((*notes)[i]["req_seq_id"]) == seq {
				return (*notes)[i]
			}
		}
		return nil
	}

	parentSplit := compactJSONString(map[string]any{
		"acct_infos": []map[string]any{
			{"huifu_id": merchantB, "div_amt": "30.00"},
			{"huifu_id": merchantC, "div_amt": "70.00"},
		},
	})
	refundSplitB1 := compactJSONString(map[string]any{
		"acct_infos": []map[string]any{
			{"huifu_id": merchantB, "div_amt": "1.00"},
		},
	})

	for _, tc := range []struct {
		seq       string
		withBunch bool
	}{
		{"V19-SP-YES", true},
		{"V19-SP-NONE", false},
	} {
		req := map[string]any{
			"req_date":       day,
			"req_seq_id":     tc.seq,
			"huifu_id":       merchantA,
			"pre_order_type": "3",
			"split_pay_flag": "Y",
			"trans_amt":      "100.00",
			"goods_desc":     "declared split " + tc.seq,
			"miniapp_data":   `{"need_scheme":"Y","seq_id":"LOCAL"}`,
			"notify_url":     srv.URL,
		}
		if tc.withBunch {
			req["acct_split_bunch"] = parentSplit
		}
		pre, qP, qS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", req)
		rep := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", req)
		assertDataCode(t, app, rep, "00000000")
		if stringValue(pre.Data["pre_order_id"]) != stringValue(rep.Data["pre_order_id"]) {
			t.Fatalf("%s replay pre_order_id mismatch", tc.seq)
		}
		for _, stage := range []struct {
			name string
			data map[string]any
		}{
			{"preorder", pre.Data},
			{"replay", rep.Data},
			{"queryP", qP.Data},
			{"queryS", qS.Data},
		} {
			if _, has := stage.data["acct_split_bunch"]; has {
				t.Fatalf("%s %s must not expose ineffective parent acct_split_bunch: %+v", tc.seq, stage.name, stage.data)
			}
		}
		if stringValue(qP.Data["is_div"]) != "N" || stringValue(qS.Data["is_div"]) != "N" {
			t.Fatalf("%s query is_div P=%q S=%q, want N/N", tc.seq, qP.Data["is_div"], qS.Data["is_div"])
		}
		payNote := findNotify(tc.seq)
		if payNote == nil {
			t.Fatalf("%s missing payment notify", tc.seq)
		}
		if _, has := payNote["acct_split_bunch"]; has {
			t.Fatalf("%s notify must not expose ineffective parent acct_split_bunch: %+v", tc.seq, payNote)
		}
		if stringValue(payNote["is_div"]) != "0" {
			t.Fatalf("%s notify is_div=%q, want 0", tc.seq, payNote["is_div"])
		}
		if stringValue(payNote["sys_id"]) != app.creds.SysID || stringValue(payNote["sys_id"]) == merchantA {
			t.Fatalf("%s split notify sys_id=%q, want %q (not huifu_id %q)", tc.seq, payNote["sys_id"], app.creds.SysID, merchantA)
		}

		// Query split children and extract WX child
		spq := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": tc.seq + "-SPQ", "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		assertDataCode(t, app, spq, "00000000")
		var children []map[string]any
		if err := json.Unmarshal([]byte(stringValue(spq.Data["trans_list"])), &children); err != nil {
			t.Fatalf("%s trans_list unmarshal: %v", tc.seq, err)
		}
		var wxChild map[string]any
		for _, c := range children {
			if stringValue(c["pay_type"]) == "T_MINIAPP" {
				wxChild = c
				break
			}
		}
		if wxChild == nil {
			t.Fatalf("%s missing T_MINIAPP split child", tc.seq)
		}

		// Record state before invalid child refund with B 1.00
		mu.Lock()
		notesBefore := len(*notes)
		mu.Unlock()
		app.mu.Lock()
		eventsBefore := len(app.events)
		refundsBefore := len(app.refundByTuple)
		app.mu.Unlock()

		rfSeq := tc.seq + "-RF"
		badRF := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date":         day,
			"req_seq_id":       rfSeq,
			"huifu_id":         merchantA,
			"org_req_date":     day,
			"org_hf_seq_id":    stringValue(wxChild["org_hf_seq_id"]),
			"ord_amt":          "1.00",
			"acct_split_bunch": refundSplitB1,
			"notify_url":       srv.URL,
		})
		assertDataCode(t, app, badRF, "LS200009")
		if stringValue(badRF.Data["hf_seq_id"]) != "" {
			t.Fatalf("%s rejected split refund must not return hf_seq_id: %+v", tc.seq, badRF.Data)
		}

		// Zero side effects check
		mu.Lock()
		notesAfter := len(*notes)
		mu.Unlock()
		app.mu.Lock()
		eventsAfter := len(app.events)
		refundsAfter := len(app.refundByTuple)
		storedPay := app.lookupPaymentByTupleLocked("hosting", merchantA, day, tc.seq)
		availAfterReject := app.availableRefundFenLocked(storedPay)
		app.mu.Unlock()
		if notesAfter != notesBefore || eventsAfter != eventsBefore || refundsAfter != refundsBefore || availAfterReject != 10000 {
			t.Fatalf("%s rejected refund leaked state: notes %d->%d events %d->%d refunds %d->%d avail=%d",
				tc.seq, notesBefore, notesAfter, eventsBefore, eventsAfter, refundsBefore, refundsAfter, availAfterReject)
		}

		// Same req_seq_id without acct_split_bunch succeeds and settles 1.00
		goodRF := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date":      day,
			"req_seq_id":    rfSeq,
			"huifu_id":      merchantA,
			"org_req_date":  day,
			"org_hf_seq_id": stringValue(wxChild["org_hf_seq_id"]),
			"ord_amt":       "1.00",
			"notify_url":    srv.URL,
		})
		assertDataCode(t, app, goodRF, "00000000")
		rfHF := stringValue(goodRF.Data["hf_seq_id"])
		if rfHF == "" {
			t.Fatalf("%s valid child refund missing hf_seq_id", tc.seq)
		}
		for i := 1; i <= 2; i++ {
			rq := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
				"req_date": day, "req_seq_id": fmt.Sprintf("%s-RQ-%d", tc.seq, i),
				"huifu_id": merchantA, "org_req_date": day, "org_hf_seq_id": rfHF,
			})
			assertDataCode(t, app, rq, "00000000")
			if i == 2 && stringValue(rq.Data["trans_stat"]) != "S" {
				t.Fatalf("%s child refund did not settle to S: %+v", tc.seq, rq.Data)
			}
		}
		if rfNote := findNotify(rfSeq); rfNote == nil || stringValue(rfNote["trans_stat"]) != "S" {
			t.Fatalf("%s missing settled child refund notify: %+v", tc.seq, rfNote)
		}
		app.mu.Lock()
		pFinal := app.lookupPaymentByTupleLocked("hosting", merchantA, day, tc.seq)
		if pFinal.RefundedFen != 100 || app.availableRefundFenLocked(pFinal) != 9900 {
			app.mu.Unlock()
			t.Fatalf("%s unexpected final parent balance: refunded=%d avail=%d", tc.seq, pFinal.RefundedFen, app.availableRefundFenLocked(pFinal))
		}
		app.mu.Unlock()
	}

	// Effective child-level split config control: if a split child itself carries effective acct_split_bunch,
	// matching child receiver succeeds while mismatched receiver rejects.
	app.mu.Lock()
	spNone := app.lookupPaymentByTupleLocked("hosting", merchantA, day, "V19-SP-NONE")
	var childWithSplitHF string
	for i := range spNone.SplitChildren {
		if spNone.SplitChildren[i].PayType == "A_NATIVE" {
			spNone.SplitChildren[i].ChannelResponse["acct_split_bunch"] = compactJSONString(map[string]any{
				"acct_infos": []map[string]any{{"huifu_id": merchantB, "div_amt": "66.66"}},
			})
			childWithSplitHF = spNone.SplitChildren[i].OrgHFSeqID
			break
		}
	}
	app.mu.Unlock()
	if childWithSplitHF == "" {
		t.Fatalf("missing A_NATIVE child on V19-SP-NONE")
	}
	badChildSplit := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-SP-CHILD-SPLIT", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": childWithSplitHF, "ord_amt": "1.00",
		"acct_split_bunch": compactJSONString(map[string]any{"acct_infos": []map[string]any{{"huifu_id": merchantC, "div_amt": "1.00"}}}),
	})
	assertDataCode(t, app, badChildSplit, "LS200009")
	goodChildSplit := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-SP-CHILD-SPLIT", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": childWithSplitHF, "ord_amt": "1.00",
		"acct_split_bunch": refundSplitB1,
	})
	assertDataCode(t, app, goodChildSplit, "00000000")

	// Positive control: normal H5 hosting order with acct_split_bunch keeps is_div=Y (query), is_div="1" (notify), and valid split refund
	_, h5QP, h5QS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-H5-DIV-CTRL", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "H5 split control",
		"hosting_data":     `{"project_id":"LOCAL","project_title":"Local"}`,
		"acct_split_bunch": parentSplit,
		"notify_url":       srv.URL,
	})
	if stringValue(h5QP.Data["is_div"]) != "Y" || stringValue(h5QS.Data["is_div"]) != "Y" {
		t.Fatalf("normal H5 split query is_div P=%q S=%q, want Y/Y", h5QP.Data["is_div"], h5QS.Data["is_div"])
	}
	if n := findNotify("V19-H5-DIV-CTRL"); n == nil || stringValue(n["is_div"]) != "1" {
		t.Fatalf("normal H5 split notify is_div mismatch: %+v", n)
	}
	h5SplitRF := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-H5-DIV-RF", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V19-H5-DIV-CTRL", "ord_amt": "1.00",
		"acct_split_bunch": refundSplitB1,
	})
	assertDataCode(t, app, h5SplitRF, "00000000")
}

func TestV19_2_AggregationRefundCombinedPayDataValidation(t *testing.T) {
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	day := "20261119"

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
	findNotify := func(seq string) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		for i := len(*notes) - 1; i >= 0; i-- {
			if stringValue((*notes)[i]["req_seq_id"]) == seq {
				return (*notes)[i]
			}
		}
		return nil
	}

	origCombined := compactJSONString([]map[string]any{
		{"huifu_id": merchantB, "user_type": "channel", "acct_id": "F00598600", "amount": "10.00"},
	})
	createResp := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-SUB-ORIG", "huifu_id": merchantA,
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "subsidy orig",
		"combinedpay_data": origCombined, "notify_url": srv.URL,
	})
	assertDataCode(t, app, createResp, "00000100")
	origHF := stringValue(createResp.Data["hf_seq_id"])
	for i := 0; i < 2; i++ {
		q := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "YYZY", map[string]any{
			"huifu_id": merchantA, "hf_seq_id": origHF,
		})
		assertDataCode(t, app, q, "00000000")
	}

	mu.Lock()
	notesBefore := len(*notes)
	mu.Unlock()
	app.mu.Lock()
	eventsBefore := len(app.events)
	refundsBefore := len(app.refundByTuple)
	app.mu.Unlock()

	invalidCombined := []struct {
		name string
		raw  any
	}{
		{"native-array", []map[string]any{{"huifu_id": merchantB, "user_type": "channel", "acct_id": "F00598600", "amount": "1.00"}}},
		{"native-object", map[string]any{"amount": "1.00"}},
		{"json-object-string", `{"huifu_id":"` + merchantB + `","user_type":"channel","acct_id":"F00598600","amount":"1.00"}`},
		{"empty-array-string", `[]`},
		{"invalid-json", `[{bad`},
		{"zero-amount", compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "channel", "acct_id": "F00598600", "amount": "0.00"}})},
		{"one-decimal-amount", compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "channel", "acct_id": "F00598600", "amount": "1.0"}})},
		{"numeric-amount", `[{"huifu_id":"` + merchantB + `","user_type":"channel","acct_id":"F00598600","amount":1.00}]`},
		{"15char-amount", compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "channel", "acct_id": "F00598600", "amount": "100000000000.00"}})},
		{"missing-identities", compactJSONString([]map[string]any{{"amount": "1.00"}})},
		{"missing-huifu_id", compactJSONString([]map[string]any{{"user_type": "channel", "acct_id": "F00598600", "amount": "1.00"}})},
		{"missing-user_type", compactJSONString([]map[string]any{{"huifu_id": merchantB, "acct_id": "F00598600", "amount": "1.00"}})},
		{"invalid-user_type", compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "other", "acct_id": "F00598600", "amount": "1.00"}})},
		{"missing-acct_id", compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "channel", "amount": "1.00"}})},
		{"missing-amount", compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "channel", "acct_id": "F00598600"}})},
		{"non-string-huifu_id", `[{"huifu_id":123,"user_type":"channel","acct_id":"F00598600","amount":"1.00"}]`},
		{"overlen-huifu_id", compactJSONString([]map[string]any{{"huifu_id": strings.Repeat("6", 33), "user_type": "channel", "acct_id": "F00598600", "amount": "1.00"}})},
		{"overlen-acct_id", compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "channel", "acct_id": strings.Repeat("F", 33), "amount": "1.00"}})},
	}

	rfSeq := "V19-SUB-RF-RETRY"
	for _, tc := range invalidCombined {
		rej := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
			"req_date":         day,
			"req_seq_id":       rfSeq,
			"huifu_id":         merchantA,
			"org_req_date":     day,
			"org_hf_seq_id":    origHF,
			"ord_amt":          "10.00",
			"combinedpay_data": tc.raw,
			"notify_url":       srv.URL,
		})
		assertDataCode(t, app, rej, "LS200008")
		if stringValue(rej.Data["hf_seq_id"]) != "" {
			t.Fatalf("%s rejected refund returned hf_seq_id: %+v", tc.name, rej.Data)
		}
	}

	mu.Lock()
	notesAfterReject := len(*notes)
	mu.Unlock()
	app.mu.Lock()
	eventsAfterReject := len(app.events)
	refundsAfterReject := len(app.refundByTuple)
	origPay := app.lookupPaymentByTupleLocked("aggregation", merchantA, day, "V19-SUB-ORIG")
	availBefore := app.availableRefundFenLocked(origPay)
	pendingBefore := app.pendingRefundFenLocked(origPay)
	app.mu.Unlock()
	if notesAfterReject != notesBefore || eventsAfterReject != eventsBefore || refundsAfterReject != refundsBefore || availBefore != 10000 || pendingBefore != 0 {
		t.Fatalf("rejected combinedpay_data refunds mutated state: notes %d->%d events %d->%d refunds %d->%d avail=%d pending=%d",
			notesBefore, notesAfterReject, eventsBefore, eventsAfterReject, refundsBefore, refundsAfterReject, availBefore, pendingBefore)
	}

	// Same req_seq_id corrected to valid B / channel / F00598600 / 1.00 succeeds for 10.00 partial refund
	validReq := map[string]any{
		"req_date":         day,
		"req_seq_id":       rfSeq,
		"huifu_id":         merchantA,
		"org_req_date":     day,
		"org_hf_seq_id":    origHF,
		"ord_amt":          "10.00",
		"combinedpay_data": compactJSONString([]map[string]any{{"huifu_id": merchantB, "user_type": "channel", "acct_id": "F00598600", "amount": "1.00"}}),
		"notify_url":       srv.URL,
	}
	goodRF := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", validReq)
	assertDataCode(t, app, goodRF, "00000100")
	rfHF := stringValue(goodRF.Data["hf_seq_id"])
	if rfHF == "" {
		t.Fatalf("valid combinedpay_data refund missing hf_seq_id")
	}
	// Replay idempotency
	repRF := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", validReq)
	assertDataCode(t, app, repRF, "00000100")
	if stringValue(repRF.Data["hf_seq_id"]) != rfHF {
		t.Fatalf("replay hf_seq_id mismatch: %q vs %q", repRF.Data["hf_seq_id"], rfHF)
	}
	// Settle P -> S
	for i := 0; i < 2; i++ {
		rq := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{
			"huifu_id": merchantA, "org_hf_seq_id": rfHF,
		})
		assertDataCode(t, app, rq, "00000000")
		if i == 1 && stringValue(rq.Data["trans_stat"]) != "S" {
			t.Fatalf("refund query did not settle to S: %+v", rq.Data)
		}
	}
	if rfNote := findNotify(rfSeq); rfNote == nil || stringValue(rfNote["trans_stat"]) != "S" || stringValue(rfNote["total_ref_amt"]) != "10.00" {
		t.Fatalf("refund notify mismatch: %+v", rfNote)
	}

	// Omitting optional combinedpay_data stays supported
	omitRF := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-SUB-RF-OMIT", "huifu_id": merchantA,
		"org_req_date": day, "org_hf_seq_id": origHF, "ord_amt": "5.00", "notify_url": srv.URL,
	})
	assertDataCode(t, app, omitRF, "00000100")
	omitHF := stringValue(omitRF.Data["hf_seq_id"])
	for i := 0; i < 2; i++ {
		v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{
			"huifu_id": merchantA, "org_hf_seq_id": omitHF,
		})
	}
	app.mu.Lock()
	origFinal := app.lookupPaymentByTupleLocked("aggregation", merchantA, day, "V19-SUB-ORIG")
	if origFinal.RefundedFen != 1500 || app.availableRefundFenLocked(origFinal) != 8500 || app.pendingRefundFenLocked(origFinal) != 0 {
		app.mu.Unlock()
		t.Fatalf("unexpected final balance: refunded=%d avail=%d pending=%d",
			origFinal.RefundedFen, app.availableRefundFenLocked(origFinal), app.pendingRefundFenLocked(origFinal))
	}
	app.mu.Unlock()
}

func TestV19_3_CreateAndPreorderStrictTransAmtAndR4Compat(t *testing.T) {
	merchantA := "6666000100000001"
	day := "20261119"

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
	findNotify := func(seq string) map[string]any {
		mu.Lock()
		defer mu.Unlock()
		for i := len(*notes) - 1; i >= 0; i-- {
			if stringValue((*notes)[i]["req_seq_id"]) == seq {
				return (*notes)[i]
			}
		}
		return nil
	}

	badValues := []any{
		1, 0.5, true, map[string]any{"v": "1.00"}, []any{"1.00"},
		"0.5", "1", "1.0", "1.000", "0.00", "-1.00", "+1.00", "01.00", " 1.00", "1.00 ", "100000000000.00",
	}

	for _, route := range []struct {
		kind        string
		path        string
		successCode string
		extra       map[string]any
	}{
		{"aggregation", "/v4/trade/payment/create", "00000100", map[string]any{"trade_type": "A_NATIVE"}},
		{"hosting", "/v2/trade/hosting/payment/preorder", "00000000", map[string]any{"pre_order_type": "1", "hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`}},
	} {
		seq := "V19-AMT-" + route.kind
		app.mu.Lock()
		eventsBefore := len(app.events)
		paymentsBefore := len(app.paymentByTuple)
		app.mu.Unlock()
		for _, bad := range badValues {
			req := map[string]any{
				"req_date": day, "req_seq_id": seq, "huifu_id": merchantA,
				"trans_amt": bad, "goods_desc": "strict amount", "notify_url": srv.URL,
			}
			for k, v := range route.extra {
				req[k] = v
			}
			rej := v14PostGatewayWithProduct(t, app, gw, route.path, "YYZY", req)
			assertDataCode(t, app, rej, "LS000005")
		}
		app.mu.Lock()
		if len(app.events) != eventsBefore || len(app.paymentByTuple) != paymentsBefore {
			app.mu.Unlock()
			t.Fatalf("%s invalid trans_amt leaked events or payments", route.kind)
		}
		app.mu.Unlock()

		// Corrected same req_seq_id with "1.00" succeeds, settles, and retains "1.00" in query & notify
		okReq := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": merchantA,
			"trans_amt": "1.00", "goods_desc": "strict amount", "notify_url": srv.URL,
		}
		for k, v := range route.extra {
			okReq[k] = v
		}
		created := v14PostGatewayWithProduct(t, app, gw, route.path, "YYZY", okReq)
		assertDataCode(t, app, created, route.successCode)
		if stringValue(created.Data["trans_amt"]) != "1.00" {
			t.Fatalf("%s created trans_amt=%q, want 1.00", route.kind, created.Data["trans_amt"])
		}
		// Invalid replay of already-created seq returns LS000005 before conflict
		badReplay := deepCopyJSONMap(okReq)
		badReplay["trans_amt"] = 1
		assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, route.path, "YYZY", badReplay), "LS000005")
		// Valid replay with different amount returns LS000006
		conflictReplay := deepCopyJSONMap(okReq)
		conflictReplay["trans_amt"] = "2.00"
		assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, route.path, "YYZY", conflictReplay), "LS000006")
		// Valid identical replay returns 00000000
		assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, route.path, "YYZY", okReq), "00000000")

		if route.kind == "aggregation" {
			for i := 0; i < 2; i++ {
				q := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "YYZY", map[string]any{
					"huifu_id": merchantA, "hf_seq_id": stringValue(created.Data["hf_seq_id"]),
				})
				if i == 1 && (stringValue(q.Data["trans_stat"]) != "S" || stringValue(q.Data["trans_amt"]) != "1.00") {
					t.Fatalf("agg query mismatch: %+v", q.Data)
				}
			}
		} else {
			st, _ := v13PostAdmin(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(created.Data["pre_order_id"])})
			if st != http.StatusOK {
				t.Fatalf("hosting confirm status=%d", st)
			}
			q := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", "YYZY", map[string]any{
				"req_date": day, "req_seq_id": seq + "-Q", "huifu_id": merchantA,
				"org_req_date": day, "org_req_seq_id": seq,
			})
			if stringValue(q.Data["trans_stat"]) != "S" || stringValue(q.Data["trans_amt"]) != "1.00" {
				t.Fatalf("hosting query mismatch: %+v", q.Data)
			}
		}
		if note := findNotify(seq); note == nil || stringValue(note["trans_amt"]) != "1.00" {
			t.Fatalf("%s notify trans_amt mismatch: %+v", route.kind, note)
		}

		// Boundary values: "0.01" and 14-char "99999999999.99"
		for _, bAmt := range []string{"0.01", "99999999999.99"} {
			bReq := map[string]any{
				"req_date": day, "req_seq_id": seq + "-" + bAmt, "huifu_id": merchantA,
				"trans_amt": bAmt, "goods_desc": "boundary",
			}
			for k, v := range route.extra {
				bReq[k] = v
			}
			bResp := v14PostGatewayWithProduct(t, app, gw, route.path, "YYZY", bReq)
			assertDataCode(t, app, bResp, route.successCode)
			if stringValue(bResp.Data["trans_amt"]) != bAmt {
				t.Fatalf("%s boundary %s got %q", route.kind, bAmt, bResp.Data["trans_amt"])
			}
		}

		// Concurrency: 8 goroutines racing on same req_seq_id produce single payment ID
		concSeq := seq + "-CONC"
		var wg sync.WaitGroup
		ids := make([]string, 8)
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				cReq := map[string]any{
					"req_date": day, "req_seq_id": concSeq, "huifu_id": merchantA,
					"trans_amt": "1.00", "goods_desc": "concurrent",
				}
				for k, v := range route.extra {
					cReq[k] = v
				}
				resp := v14PostGatewayWithProduct(t, app, gw, route.path, "YYZY", cReq)
				if route.kind == "aggregation" {
					ids[idx] = stringValue(resp.Data["hf_seq_id"])
				} else {
					ids[idx] = stringValue(resp.Data["pre_order_id"])
				}
			}(i)
		}
		wg.Wait()
		for i := 1; i < len(ids); i++ {
			if ids[i] == "" || ids[i] != ids[0] {
				t.Fatalf("%s concurrent ids diverged: %v", route.kind, ids)
			}
		}
	}

	// Explicit --legacy-r4-compat preserves historical trans_amt parsing (number 1 and "0.5" accepted)
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir:           t.TempDir(),
		ReportDir:         t.TempDir(),
		CredentialProfile: "official-demo",
		LegacyR4Compat:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4GW := r4App.gatewayHandler()
	for i, v := range []any{1, "0.5"} {
		aResp := v18PostGatewayWithSource(t, r4App, r4GW, "/v4/trade/payment/create", "YYZY", "hfps/1.3.1;sandbox/1.0.1", map[string]any{
			"req_date": day, "req_seq_id": fmt.Sprintf("V19-R4-A-%d", i), "huifu_id": merchantA,
			"trade_type": "A_NATIVE", "trans_amt": v, "goods_desc": "r4 agg",
		})
		assertDataCode(t, r4App, aResp, "00000100")
		hResp := v18PostGatewayWithSource(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", "YYZY", "hfps/1.3.1;sandbox/1.0.1", map[string]any{
			"req_date": day, "req_seq_id": fmt.Sprintf("V19-R4-H-%d", i), "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": v, "goods_desc": "r4 host",
			"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
		})
		assertDataCode(t, r4App, hResp, "00000000")
	}
}

func TestV19_4_KACSubscriptionOpenDateScopedIdempotencyAndDisambiguation(t *testing.T) {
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

	var nmu sync.Mutex
	var kacNotices []map[string]any
	kacSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.FormValue("resp_data")
		sig := r.FormValue("sign")
		if err := verifyRaw(raw, sig, app.creds.GatewayPublic); err != nil {
			http.Error(w, "bad sign: "+err.Error(), http.StatusBadRequest)
			return
		}
		var parsed map[string]any
		_ = json.Unmarshal([]byte(raw), &parsed)
		nmu.Lock()
		kacNotices = append(kacNotices, parsed)
		nmu.Unlock()
		sum := sha256.Sum256([]byte(raw))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + hex.EncodeToString(sum[:])))
	}))
	defer kacSrv.Close()

	openSub := func(reqSeq, reqDate, mpNo, billNos string) kacTestResponse {
		data := map[string]any{
			"req_seq_id":       reqSeq,
			"req_date":         reqDate,
			"project_no":       "PJ_LOCAL",
			"template_id":      "TPL_LOCAL",
			"card_name":        "测试用户",
			"bank_id":          "ICBC",
			"bind_card_method": "2",
			"cert_no_rsa":      encryptKACRSA(t, app.creds.GatewayPublic, "310101199001011234"),
			"mobile_no_rsa":    encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		}
		if mpNo != "" {
			data["multi_period_no"] = mpNo
		}
		if billNos != "" {
			data["bill_nos"] = billNos
		}
		resp := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", data, nil, false)
		verifyKACSignedResponse(t, app, resp)
		return resp
	}

	dayA := "20261118"
	dayB := "20261119"
	seq := "DAILY-OPEN-001"

	// 1. Open FIRST on dayA, replay with fresh randomized RSA encryption (same plaintext) -> identical result
	first := openSub(seq, dayA, "FIRST", "BILL-FIRST")
	if stringValue(first.Data["resp_code"]) != "00000000" || stringValue(first.Data["multi_period_no"]) != "FIRST" {
		t.Fatalf("open FIRST failed: %+v", first.Data)
	}
	replayFirst := openSub(seq, dayA, "FIRST", "BILL-FIRST")
	if stringValue(replayFirst.Data["resp_code"]) != "00000000" || stringValue(replayFirst.Data["multi_period_no"]) != "FIRST" {
		t.Fatalf("same-day re-encrypted replay failed: %+v", replayFirst.Data)
	}
	// Same-day different payload conflicts
	conflictFirst := openSub(seq, dayA, "FIRST-CONFLICT", "BILL-FIRST-C")
	if stringValue(conflictFirst.Data["resp_code"]) != "22000004" {
		t.Fatalf("same-day conflict expected 22000004, got %+v", conflictFirst.Data)
	}

	// Stop FIRST
	stopFirst := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "STOP-FIRST", "req_date": dayA, "multi_period_no": "FIRST",
	}, nil, false)
	verifyKACSignedResponse(t, app, stopFirst)
	if stringValue(stopFirst.Data["resp_code"]) != "00000000" {
		t.Fatalf("stop FIRST failed: %+v", stopFirst.Data)
	}

	// 2. Open SECOND on dayB with the SAME req_seq_id -> succeeds!
	second := openSub(seq, dayB, "SECOND", "BILL-SECOND")
	if stringValue(second.Data["resp_code"]) != "00000000" || stringValue(second.Data["multi_period_no"]) != "SECOND" {
		t.Fatalf("cross-day same req_seq_id open SECOND failed: %+v", second.Data)
	}
	// Replay SECOND on dayB with fresh RSA ciphertext -> identical
	replaySecond := openSub(seq, dayB, "SECOND", "BILL-SECOND")
	if stringValue(replaySecond.Data["resp_code"]) != "00000000" || stringValue(replaySecond.Data["multi_period_no"]) != "SECOND" {
		t.Fatalf("replay SECOND failed: %+v", replaySecond.Data)
	}

	// Verify both FIRST (STOP) and SECOND (PROCESS) coexist independently
	q1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id": "MPQ-1", "req_date": dayB, "multi_period_no": "FIRST",
	}, nil, false)
	q2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id": "MPQ-2", "req_date": dayB, "multi_period_no": "SECOND",
	}, nil, false)
	if stringValue(q1.Data["multi_period_status"]) != "STOP" || stringValue(q2.Data["multi_period_status"]) != "PROCESS" {
		t.Fatalf("two contracts status mismatch: FIRST=%+v SECOND=%+v", q1.Data, q2.Data)
	}

	// 3. Auto-generated bill_nos across two dates with same req_seq_id do NOT collide
	auto1 := openSub("DAILY-AUTO-001", dayA, "", "")
	auto2 := openSub("DAILY-AUTO-001", dayB, "", "")
	if stringValue(auto1.Data["resp_code"]) != "00000000" || stringValue(auto2.Data["resp_code"]) != "00000000" {
		t.Fatalf("auto bill_nos cross-day failed: auto1=%+v auto2=%+v", auto1.Data, auto2.Data)
	}
	if stringValue(auto1.Data["multi_period_no"]) == stringValue(auto2.Data["multi_period_no"]) {
		t.Fatalf("auto cross-day produced identical multi_period_no")
	}

	// 4. T47/R3 subscription/query with ambiguous org_req_seq_id returns explicit 22000004 ambiguity error
	ambigQ := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/query", map[string]any{
		"req_seq_id": "SUBQ-AMBIG", "req_date": dayB, "org_req_seq_id": seq,
	}, nil, false)
	verifyKACSignedResponse(t, app, ambigQ)
	if stringValue(ambigQ.Data["resp_code"]) != "22000004" || !strings.Contains(stringValue(ambigQ.Data["resp_desc"]), "歧义") {
		t.Fatalf("ambiguous subscription/query must reject explicitly, got %+v", ambigQ.Data)
	}

	// 5. Admin bind & BindCard deliver with only ambiguous org_req_seq_id must reject HTTP 400 and emit no notify
	stBind, bodyBind := v13PostAdmin(t, app, ctrl, "/__admin/subscription/bind", map[string]any{
		"org_req_seq_id": seq, "target": kacSrv.URL,
	})
	if stBind != http.StatusBadRequest {
		t.Fatalf("ambiguous admin bind want 400, got %d %+v", stBind, bodyBind)
	}
	stDeliv, bodyDeliv := v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BindCard", "req_seq_id": seq, "target": kacSrv.URL,
	})
	if stDeliv != http.StatusBadRequest {
		t.Fatalf("ambiguous admin BindCard deliver want 400, got %d %+v", stDeliv, bodyDeliv)
	}
	nmu.Lock()
	if len(kacNotices) != 0 {
		nmu.Unlock()
		t.Fatalf("ambiguous admin calls must not deliver notifications, got %d", len(kacNotices))
	}
	nmu.Unlock()

	// Explicit multi_period_no binds SECOND cleanly and sends BindCard for SECOND only
	stBind2, _ := v13PostAdmin(t, app, ctrl, "/__admin/subscription/bind", map[string]any{
		"multi_period_no": "SECOND", "target": kacSrv.URL,
	})
	if stBind2 != http.StatusOK {
		t.Fatalf("explicit bind SECOND failed: %d", stBind2)
	}
	nmu.Lock()
	if len(kacNotices) != 1 || stringValue(kacNotices[0]["multi_period_no"]) != "SECOND" {
		nmu.Unlock()
		t.Fatalf("expected 1 BindCard for SECOND, got %+v", kacNotices)
	}
	nmu.Unlock()

	// 6. Single-candidate subscription/query still works as before
	single := openSub("SINGLE-OPEN-001", dayB, "SINGLE-MP", "BILL-SINGLE")
	if stringValue(single.Data["resp_code"]) != "00000000" {
		t.Fatalf("single open failed: %+v", single.Data)
	}
	singleQ := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/query", map[string]any{
		"req_seq_id": "SUBQ-SINGLE", "req_date": dayB, "org_req_seq_id": "SINGLE-OPEN-001",
	}, nil, false)
	if stringValue(singleQ.Data["resp_code"]) != "00000000" || stringValue(singleQ.Data["multi_period_no"]) != "SINGLE-MP" {
		t.Fatalf("single subscription/query failed: %+v", singleQ.Data)
	}

	// 7. Same-day concurrent open race creates only 1 contract
	var wg sync.WaitGroup
	concMPs := make([]string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r := openSub("CONC-OPEN-001", dayB, "CONC-MP", "BILL-CONC")
			concMPs[idx] = stringValue(r.Data["multi_period_no"])
		}(i)
	}
	wg.Wait()
	for i := 0; i < len(concMPs); i++ {
		if concMPs[i] != "CONC-MP" {
			t.Fatalf("concurrent open diverged: %v", concMPs)
		}
	}

	// 8. Single-candidate admin bind by org_req_seq_id still works, and bill/stop is NOT globally relaxed across dates
	stSingleBind, _ := v13PostAdmin(t, app, ctrl, "/__admin/subscription/bind", map[string]any{
		"org_req_seq_id": "SINGLE-OPEN-001", "target": kacSrv.URL,
	})
	if stSingleBind != http.StatusOK {
		t.Fatalf("single-candidate admin bind by org_req_seq_id failed: %d", stSingleBind)
	}
	bs1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_seq_id": "BS-CROSS-001", "req_date": dayA, "bill_no": "BILL-SINGLE",
	}, nil, false)
	if stringValue(bs1.Data["resp_code"]) != "00000000" {
		t.Fatalf("bill/stop dayA failed: %+v", bs1.Data)
	}
	bs2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_seq_id": "BS-CROSS-001", "req_date": dayB, "bill_no": "BILL-SECOND",
	}, nil, false)
	if stringValue(bs2.Data["resp_code"]) != "22000004" {
		t.Fatalf("bill/stop must NOT be globally relaxed across dates, got %+v", bs2.Data)
	}
}

func TestV19_5_6_7_8_HostingNotifyFeeFlagPrivateInfoNeedScheme(t *testing.T) {
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	day := "20261119"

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
	allNotifies := func(seq string) []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		var out []map[string]any
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == seq {
				out = append(out, n)
			}
		}
		return out
	}

	// Item 7 & 8: WX plugin (need_scheme=N, no seq_id, private_info=W-CORRELATE), ALI mini (A-CORRELATE),
	// H5 control (H-CORRELATE), WX scheme (need_scheme=Y, Y-CORRELATE), plus Chinese & spaces & 255-rune boundary
	cases := []struct {
		seq         string
		preType     string
		field       string
		container   map[string]any
		wantRemark  string
		wantScheme  *bool
		wantNotifyD string
	}{
		{"V19-WX-PLUG", "3", "miniapp_data", map[string]any{"need_scheme": "N", "private_info": "W-CORRELATE"}, "W-CORRELATE", boolPtr(false), "0"},
		{"V19-ALI-MINI", "2", "app_data", map[string]any{"app_schema": "localapp://return", "private_info": "A-CORRELATE"}, "A-CORRELATE", nil, "0"},
		{"V19-H5-CTRL", "1", "hosting_data", map[string]any{"project_id": "LOCAL", "project_title": "Local", "private_info": "H-CORRELATE"}, "H-CORRELATE", nil, "0"},
		{"V19-WX-SCHEME", "3", "miniapp_data", map[string]any{"need_scheme": "Y", "seq_id": "LOCAL", "private_info": " 中文 空白 W-Y "}, " 中文 空白 W-Y ", boolPtr(true), "0"},
		{"V19-ALI-255", "2", "app_data", map[string]any{"app_schema": "localapp://return", "private_info": strings.Repeat("支", 255)}, strings.Repeat("支", 255), nil, "0"},
		{"V19-WX-255", "3", "miniapp_data", map[string]any{"need_scheme": "N", "private_info": strings.Repeat("微", 255)}, strings.Repeat("微", 255), boolPtr(false), "0"},
	}

	for _, tc := range cases {
		req := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": merchantA,
			"pre_order_type": tc.preType, "trans_amt": "100.00", "goods_desc": "v19 channel test",
			tc.field:     compactJSONString(tc.container),
			"notify_url": srv.URL,
		}
		pre, qP, qS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", req)
		rep := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", req)
		assertDataCode(t, app, rep, "00000000")
		if _, has := pre.Data["remark"]; has {
			t.Fatalf("%s preorder must not set top-level remark", tc.seq)
		}
		if _, has := rep.Data["remark"]; has {
			t.Fatalf("%s replay must not set top-level remark", tc.seq)
		}
		if stringValue(qP.Data["remark"]) != tc.wantRemark || stringValue(qS.Data["remark"]) != tc.wantRemark {
			t.Fatalf("%s query P/S remark=%q/%q, want %q", tc.seq, qP.Data["remark"], qS.Data["remark"], tc.wantRemark)
		}
		ns := allNotifies(tc.seq)
		if len(ns) != 1 || stringValue(ns[0]["remark"]) != tc.wantRemark {
			t.Fatalf("%s notify remark mismatch: %+v", tc.seq, ns)
		}
		if gotDiv, ok := ns[0]["is_div"].(string); !ok || gotDiv != tc.wantNotifyD {
			t.Fatalf("%s notify is_div=%T %v, want string %q", tc.seq, ns[0]["is_div"], ns[0]["is_div"], tc.wantNotifyD)
		}
		// Replay notification via admin and verify ACK & identical is_div/remark
		stRep, repBody := v13PostAdmin(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "req_seq_id": tc.seq, "outcome": "success",
		})
		if stRep != http.StatusOK || repBody["ok"] != true {
			t.Fatalf("%s admin notify replay failed: %d %+v", tc.seq, stRep, repBody)
		}
		ns = allNotifies(tc.seq)
		if len(ns) != 2 || stringValue(ns[1]["is_div"]) != tc.wantNotifyD || stringValue(ns[1]["remark"]) != tc.wantRemark {
			t.Fatalf("%s replayed notify mismatch: %+v", tc.seq, ns)
		}
		if tc.wantScheme != nil {
			for _, pair := range []struct {
				name string
				data map[string]any
			}{{"first", pre.Data}, {"replay", rep.Data}} {
				mini, err := parseJSONStringObject(stringValue(pair.data["miniapp_data"]))
				if err != nil {
					t.Fatalf("%s %s miniapp_data parse: %v", tc.seq, pair.name, err)
				}
				sc := stringValue(mini["scheme_code"])
				if *tc.wantScheme && sc == "" {
					t.Fatalf("%s %s expected non-empty scheme_code, got %+v", tc.seq, pair.name, mini)
				}
				if !*tc.wantScheme {
					if sc != "" {
						t.Fatalf("%s %s expected empty scheme_code when need_scheme=N, got %q", tc.seq, pair.name, sc)
					}
					if _, hasSeq := mini["seq_id"]; hasSeq {
						t.Fatalf("%s %s plugin need_scheme=N without seq_id must not fabricate seq_id: %+v", tc.seq, pair.name, mini)
					}
				}
			}
		}
	}

	// Refund on WX-PLUG must NOT inherit W-CORRELATE
	rfWX := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-WX-PLUG-RF", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V19-WX-PLUG", "ord_amt": "1.00", "notify_url": srv.URL,
	})
	assertDataCode(t, app, rfWX, "00000000")
	if _, has := rfWX.Data["remark"]; has {
		t.Fatalf("refund must not inherit WX miniapp private_info: %+v", rfWX.Data)
	}

	// Cross-channel isolation: pre_order_type=2 ignores hosting_data.private_info; invalid >255 & non-string rejected
	_, crossQP, crossQS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-CROSS-ISO", "huifu_id": merchantA,
		"pre_order_type": "2", "trans_amt": "10.00", "goods_desc": "cross iso",
		"app_data":     `{"app_schema":"localapp://return"}`,
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local","private_info":"SHOULD-NOT-LEAK"}`,
		"notify_url":   srv.URL,
	})
	if _, has := crossQP.Data["remark"]; has || crossQS.Data["remark"] != nil {
		t.Fatalf("pre_order_type=2 leaked hosting_data.private_info: P=%+v S=%+v", crossQP.Data, crossQS.Data)
	}
	for _, bad := range []struct {
		name    string
		preType string
		field   string
		val     any
		code    string
	}{
		{"wx-over255", "3", "miniapp_data", compactJSONString(map[string]any{"need_scheme": "N", "private_info": strings.Repeat("超", 256)}), "LS200009"},
		{"ali-over255", "2", "app_data", compactJSONString(map[string]any{"app_schema": "localapp://r", "private_info": strings.Repeat("超", 256)}), "LS200009"},
		{"wx-int-pi", "3", "miniapp_data", `{"need_scheme":"N","private_info":123}`, "LS200009"},
		{"ali-arr-pi", "2", "app_data", `{"app_schema":"localapp://r","private_info":["x"]}`, "LS200009"},
		{"wx-raw-obj", "3", "miniapp_data", map[string]any{"need_scheme": "N"}, "LS000005"},
		{"ali-raw-obj", "2", "app_data", map[string]any{"app_schema": "localapp://r"}, "LS000005"},
	} {
		rej := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V19-PI-BAD", "huifu_id": merchantA,
			"pre_order_type": bad.preType, "trans_amt": "10.00", "goods_desc": bad.name,
			bad.field: bad.val,
		})
		assertDataCode(t, app, rej, bad.code)
	}

	// Item 6: fee_flag="1" -> query P/S int 1; fee_flag="2" and omitted -> query P/S int 2; invalid rejected before occupying seq
	for _, badFlag := range []any{"3", 1, true} {
		rej := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V19-FEE-1", "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "bad fee flag",
			"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
			"fee_flag":     badFlag,
		})
		assertDataCode(t, app, rej, "LS200009")
	}
	for _, ftc := range []struct {
		seq      string
		flag     any
		wantFlag float64
	}{
		{"V19-FEE-1", "1", 1},
		{"V19-FEE-2", "2", 2},
		{"V19-FEE-OMIT", nil, 2},
	} {
		req := map[string]any{
			"req_date": day, "req_seq_id": ftc.seq, "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "fee flag " + ftc.seq,
			"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
			"notify_url":   srv.URL,
		}
		if ftc.flag != nil {
			req["fee_flag"] = ftc.flag
		}
		_, qP, qS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", req)
		rep := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", req)
		assertDataCode(t, app, rep, "00000000")
		for _, stage := range []struct {
			name string
			data map[string]any
		}{{"P", qP.Data}, {"S", qS.Data}} {
			got, ok := stage.data["fee_flag"].(float64)
			if !ok || got != ftc.wantFlag {
				t.Fatalf("%s %s fee_flag=%T %v, want int %.0f", ftc.seq, stage.name, stage.data["fee_flag"], stage.data["fee_flag"], ftc.wantFlag)
			}
		}
		// Local fee calculation remains unchanged (A_JSAPI -> 0.04)
		if stringValue(qS.Data["fee_amt"]) != "0.04" {
			t.Fatalf("%s fee_amt=%q, want 0.04", ftc.seq, qS.Data["fee_amt"])
		}
		if ns := allNotifies(ftc.seq); len(ns) != 1 || ns[0]["fee_flag"] != ftc.wantFlag {
			t.Fatalf("%s notify fee_flag mismatch: %+v", ftc.seq, ns)
		}
	}

	// Item 5: merge pay retains sub_orders_response alongside is_div="0", and r4 compat omits 1.6.0 hosting notify additions
	_, _, _ = v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-MERGE-NOTIFY", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "merge notify",
		"hosting_data":   `{"project_id":"LOCAL","project_title":"Local"}`,
		"merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "V19-MS-1", "sub_huifu_id": merchantA, "sub_trans_amt": "6.00"},
			{"sub_req_seq_id": "V19-MS-2", "sub_huifu_id": merchantB, "sub_trans_amt": "4.00"},
		}),
		"notify_url": srv.URL,
	})
	if mns := allNotifies("V19-MERGE-NOTIFY"); len(mns) != 1 || stringValue(mns[0]["is_div"]) != "0" || stringValue(mns[0]["sub_orders_response"]) == "" {
		t.Fatalf("merge pay notify mismatch: %+v", mns)
	}

	// Explicit r4 compat: hosting notify omits 1.6.0 is_div/sys_id/fee_flag, query keeps fee_flag=2, need_scheme=N keeps legacy scheme_code
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir:           t.TempDir(),
		ReportDir:         t.TempDir(),
		CredentialProfile: "official-demo",
		LegacyR4Compat:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4App.notifyRetryDelay = 0
	r4GW := r4App.gatewayHandler()
	r4Ctrl := r4App.controlHandler()
	r4Srv, r4Mu, r4Notes, _ := v13StartNotifyReceiver(t, r4App)
	r4Pre, _, r4QS := v16CreatePaidHosting(t, r4App, r4GW, r4Ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V19-R4-HOST", "huifu_id": merchantA,
		"pre_order_type": "3", "split_pay_flag": "Y", "trans_amt": "10.00", "goods_desc": "r4 host",
		"miniapp_data": `{"need_scheme":"N"}`, "fee_flag": "1", "notify_url": r4Srv.URL,
	})
	r4Mini, _ := parseJSONStringObject(stringValue(r4Pre.Data["miniapp_data"]))
	if stringValue(r4Mini["scheme_code"]) == "" {
		t.Fatalf("r4 compat must keep legacy non-empty scheme_code")
	}
	if got, ok := r4QS.Data["fee_flag"].(float64); !ok || got != 2 {
		t.Fatalf("r4 compat query fee_flag=%v, want 2", r4QS.Data["fee_flag"])
	}
	r4Mu.Lock()
	defer r4Mu.Unlock()
	if len(*r4Notes) != 1 {
		t.Fatalf("expected 1 r4 notify, got %d", len(*r4Notes))
	}
	for _, absent := range []string{"is_div", "sys_id", "fee_flag"} {
		if _, has := (*r4Notes)[0][absent]; has {
			t.Fatalf("r4 compat hosting notify must omit %s: %+v", absent, (*r4Notes)[0])
		}
	}
}

func boolPtr(v bool) *bool { return &v }

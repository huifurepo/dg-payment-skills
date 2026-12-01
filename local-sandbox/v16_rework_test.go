package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func v16CreatePaidHosting(t *testing.T, app *App, gw, ctrl http.Handler, productID string, data map[string]any) (SignedResponse, SignedResponse, SignedResponse) {
	t.Helper()
	pre := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", productID, data)
	assertDataCode(t, app, pre, "00000000")
	reqDate := stringValue(data["req_date"])
	reqSeqID := stringValue(data["req_seq_id"])
	huifuID := stringValue(data["huifu_id"])

	qP := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", productID, map[string]any{
		"req_date":       reqDate,
		"req_seq_id":     "QP-" + reqSeqID,
		"huifu_id":       huifuID,
		"org_req_date":   reqDate,
		"org_req_seq_id": reqSeqID,
	})
	assertDataCode(t, app, qP, "00000000")
	if stringValue(qP.Data["trans_stat"]) != "P" {
		t.Fatalf("hosting query before confirm trans_stat=%v, want P", qP.Data["trans_stat"])
	}
	postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pre.Data["pre_order_id"]})
	qS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", productID, map[string]any{
		"req_date":       reqDate,
		"req_seq_id":     "QS-" + reqSeqID,
		"huifu_id":       huifuID,
		"org_req_date":   reqDate,
		"org_req_seq_id": reqSeqID,
	})
	assertDataCode(t, app, qS, "00000000")
	if stringValue(qS.Data["trans_stat"]) != "S" {
		t.Fatalf("hosting query after confirm trans_stat=%v, want S", qS.Data["trans_stat"])
	}
	return pre, qP, qS
}

func TestV16H1AndH4AndH5HostingRefundSplitRemarkAndSReplay(t *testing.T) {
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
	merchantC := "6666000100000003"
	merchantD := "6666000100000004"
	day := "20261118"

	// 1. Hosting 100.00 split B 30.00 / C 70.00 with payment remark
	_, _, payS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date":         day,
		"req_seq_id":       "V16-H1-SPLIT",
		"huifu_id":         merchantA,
		"pre_order_type":   "1",
		"trans_amt":        "100.00",
		"goods_desc":       "hosted H5 split",
		"hosting_data":     `{"project_id":"LOCAL","project_title":"Local"}`,
		"delay_acct_flag":  "N",
		"remark":           "host-pay-note",
		"acct_split_bunch": `{"acct_infos":[{"div_amt":"30.00","huifu_id":"` + merchantB + `"},{"div_amt":"70.00","huifu_id":"` + merchantC + `"}]}`,
		"notify_url":       srv.URL,
	})
	if stringValue(payS.Data["remark"]) != "host-pay-note" {
		t.Fatalf("hosting payment query remark=%q, want host-pay-note", payS.Data["remark"])
	}

	// Reject invalid hosting refund split (sum mismatch, unknown receiver D, non-string remark) with zero side effects
	for _, bad := range []struct {
		name string
		data map[string]any
	}{
		{
			name: "sum-mismatch",
			data: map[string]any{
				"req_date": day, "req_seq_id": "V16-H1-BAD", "huifu_id": merchantA,
				"org_req_date": day, "org_req_seq_id": "V16-H1-SPLIT", "ord_amt": "10.00",
				"acct_split_bunch": `{"acct_infos":[{"div_amt":"7.00","huifu_id":"` + merchantB + `"}]}`,
			},
		},
		{
			name: "unknown-receiver-D",
			data: map[string]any{
				"req_date": day, "req_seq_id": "V16-H1-BAD", "huifu_id": merchantA,
				"org_req_date": day, "org_req_seq_id": "V16-H1-SPLIT", "ord_amt": "10.00",
				"acct_split_bunch": `{"acct_infos":[{"div_amt":"10.00","huifu_id":"` + merchantD + `"}]}`,
			},
		},
		{
			name: "non-string-remark",
			data: map[string]any{
				"req_date": day, "req_seq_id": "V16-H1-BAD", "huifu_id": merchantA,
				"org_req_date": day, "org_req_seq_id": "V16-H1-SPLIT", "ord_amt": "10.00",
				"remark": 12345,
			},
		},
	} {
		rej := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", bad.data)
		assertDataCode(t, app, rej, "LS200009")
		app.mu.Lock()
		if got := app.lookupRefundByTupleLocked("hosting", merchantA, day, "V16-H1-BAD"); got != nil {
			app.mu.Unlock()
			t.Fatalf("%s must not store rejected refund", bad.name)
		}
		app.mu.Unlock()
	}

	// Valid hosting split refund: only B 10.00 with remark="local-ref-note"
	rfReq := map[string]any{
		"req_date":             day,
		"req_seq_id":           "V16-H1-RF",
		"huifu_id":             merchantA,
		"org_req_date":         day,
		"org_req_seq_id":       "V16-H1-SPLIT",
		"ord_amt":              "10.00",
		"acct_split_bunch":     `{"acct_infos":[{"div_amt":"10.00","huifu_id":"` + merchantB + `"}]}`,
		"remark":               "local-ref-note",
		"risk_check_data":      `{"ip_addr":"127.0.0.1"}`,
		"terminal_device_data": `{"device_type":"4"}`,
		"notify_url":           srv.URL,
	}
	acc := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", rfReq)
	assertDataCode(t, app, acc, "00000000")
	if stringValue(acc.Data["trans_stat"]) != "P" || stringValue(acc.Data["bank_code"]) != "00000100" || stringValue(acc.Data["bank_message"]) != "交易正在处理中" {
		t.Fatalf("accept P bank semantics mismatch: %+v", acc.Data)
	}
	repP := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", rfReq)
	assertDataCode(t, app, repP, "00000000")
	if stringValue(repP.Data["hf_seq_id"]) != stringValue(acc.Data["hf_seq_id"]) || stringValue(repP.Data["bank_code"]) != "00000100" {
		t.Fatalf("replay P mismatch: %+v", repP.Data)
	}

	qP := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H1-QP", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H1-RF",
	})
	assertDataCode(t, app, qP, "00000000")
	if stringValue(qP.Data["trans_stat"]) != "P" {
		t.Fatalf("qP trans_stat=%v, want P", qP.Data["trans_stat"])
	}
	qS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H1-QS", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H1-RF",
	})
	assertDataCode(t, app, qS, "00000000")
	if stringValue(qS.Data["trans_stat"]) != "S" || stringValue(qS.Data["bank_code"]) != "SUCCESS" || stringValue(qS.Data["bank_message"]) != "退款成功" {
		t.Fatalf("qS mismatch: %+v", qS.Data)
	}

	// Count settled events & notifies BEFORE S replay (H4)
	app.mu.Lock()
	settledBefore := 0
	for _, ev := range app.events {
		if ev.Type == "refund.settled" && ev.EntityID == "V16-H1-RF" {
			settledBefore++
		}
	}
	app.mu.Unlock()
	mu.Lock()
	notifiesBefore := len(*notes)
	mu.Unlock()

	repS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", rfReq)
	assertDataCode(t, app, repS, "00000000")
	if stringValue(repS.Data["hf_seq_id"]) != stringValue(acc.Data["hf_seq_id"]) ||
		stringValue(repS.Data["trans_stat"]) != "S" ||
		stringValue(repS.Data["bank_code"]) != "SUCCESS" ||
		stringValue(repS.Data["bank_message"]) != "退款成功" {
		t.Fatalf("H4 replay S mismatch: %+v", repS.Data)
	}
	app.mu.Lock()
	settledAfter := 0
	for _, ev := range app.events {
		if ev.Type == "refund.settled" && ev.EntityID == "V16-H1-RF" {
			settledAfter++
		}
	}
	app.mu.Unlock()
	mu.Lock()
	notifiesAfter := len(*notes)
	var rfNotify map[string]any
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V16-H1-RF" {
			rfNotify = n
		}
	}
	mu.Unlock()
	if settledBefore != 1 || settledAfter != 1 || notifiesAfter != notifiesBefore {
		t.Fatalf("H4 replay caused side effects: settled %d->%d, notifies %d->%d", settledBefore, settledAfter, notifiesBefore, notifiesAfter)
	}
	if rfNotify == nil {
		t.Fatalf("missing hosting refund async notify for V16-H1-RF")
	}

	// Assert H1 (exact B 10.00 String(JSON) everywhere) and H5 (remark everywhere)
	assertHostedSplitB10 := func(stage string, payload map[string]any) {
		t.Helper()
		rawSplit, ok := payload["acct_split_bunch"].(string)
		if !ok || rawSplit == "" {
			t.Fatalf("%s acct_split_bunch must be JSON string, got %T %v", stage, payload["acct_split_bunch"], payload["acct_split_bunch"])
		}
		obj, err := parseJSONStringObject(rawSplit)
		if err != nil {
			t.Fatalf("%s parse acct_split_bunch: %v", stage, err)
		}
		infos, ok := obj["acct_infos"].([]any)
		if !ok || len(infos) != 1 {
			t.Fatalf("%s acct_infos=%+v, want exactly 1 row (B 10.00)", stage, obj["acct_infos"])
		}
		row, _ := infos[0].(map[string]any)
		if stringValue(row["huifu_id"]) != merchantB || stringValue(row["div_amt"]) != "10.00" {
			t.Fatalf("%s acct_infos[0]=%+v, want B 10.00", stage, row)
		}
		if stringValue(payload["remark"]) != "local-ref-note" {
			t.Fatalf("%s remark=%q, want local-ref-note", stage, payload["remark"])
		}
	}
	assertHostedSplitB10("accept", acc.Data)
	assertHostedSplitB10("replay-P", repP.Data)
	assertHostedSplitB10("query-P", qP.Data)
	assertHostedSplitB10("query-S", qS.Data)
	assertHostedSplitB10("replay-S", repS.Data)
	assertHostedSplitB10("notify", rfNotify)

	// Second refund without remark on same payment must NOT inherit payment remark or first refund remark
	rfNoRem := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H5-NOREM", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H1-SPLIT", "ord_amt": "5.00",
		"notify_url": srv.URL,
	})
	assertDataCode(t, app, rfNoRem, "00000000")
	if stringValue(rfNoRem.Data["remark"]) != "" {
		t.Fatalf("refund without remark must not inherit payment/other remark, got %q", rfNoRem.Data["remark"])
	}

	// 2. Ordinary non-split hosting refund: sync/query omit acct_split_bunch (no fabricated receivers),
	// required async notify acct_split_bunch is String(JSON) with empty acct_infos & matching fee_amt.
	v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H1-PLAIN", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "plain hosted",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`, "notify_url": srv.URL,
	})
	// Passing acct_split_bunch on non-split original hosting payment rejected
	plainSplitRej := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H1-PLAIN-BAD", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H1-PLAIN", "ord_amt": "10.00",
		"acct_split_bunch": `{"acct_infos":[{"div_amt":"10.00","huifu_id":"` + merchantB + `"}]}`,
	})
	assertDataCode(t, app, plainSplitRej, "LS200009")

	plainRF := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H1-PLAIN-RF", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H1-PLAIN", "ord_amt": "100.00",
		"remark": "hosted-note", "notify_url": srv.URL,
	})
	assertDataCode(t, app, plainRF, "00000000")
	if _, has := plainRF.Data["acct_split_bunch"]; has {
		t.Fatalf("non-split hosting htRefund must not fabricate acct_split_bunch: %+v", plainRF.Data)
	}
	v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H1-PQP", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H1-PLAIN-RF",
	})
	plainQS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H1-PQS", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H1-PLAIN-RF",
	})
	if _, has := plainQS.Data["acct_split_bunch"]; has {
		t.Fatalf("non-split hosting queryRefundInfo must not fabricate acct_split_bunch: %+v", plainQS.Data)
	}
	mu.Lock()
	var plainNotify map[string]any
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V16-H1-PLAIN-RF" {
			plainNotify = n
		}
	}
	mu.Unlock()
	if plainNotify == nil {
		t.Fatalf("missing plain hosting refund notify")
	}
	plainSplitStr, ok := plainNotify["acct_split_bunch"].(string)
	if !ok || plainSplitStr == "" {
		t.Fatalf("plain hosting refund notify acct_split_bunch must be String(JSON), got %T %v", plainNotify["acct_split_bunch"], plainNotify["acct_split_bunch"])
	}
	plainSplitObj, err := parseJSONStringObject(plainSplitStr)
	if err != nil {
		t.Fatalf("parse plain notify acct_split_bunch: %v", err)
	}
	if infos, ok := plainSplitObj["acct_infos"].([]any); !ok || len(infos) != 0 {
		t.Fatalf("plain hosting notify acct_infos=%+v, want empty []", plainSplitObj["acct_infos"])
	}
	if stringValue(plainSplitObj["fee_amt"]) != stringValue(plainQS.Data["fee_amt"]) {
		t.Fatalf("plain hosting notify acct_split_bunch.fee_amt=%q != sync fee_amt=%q", plainSplitObj["fee_amt"], plainQS.Data["fee_amt"])
	}
	if stringValue(plainNotify["remark"]) != "hosted-note" {
		t.Fatalf("plain hosting notify remark=%q, want hosted-note", plainNotify["remark"])
	}
}

func TestV16H2HostingDelayAcctFlagQueryAndNotify(t *testing.T) {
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

	// Invalid delay_acct_flag rejected before creation
	for _, badFlag := range []any{"X", 1, true} {
		rej := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "V16-H2-BAD", "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "bad delay",
			"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`, "delay_acct_flag": badFlag,
		})
		assertDataCode(t, app, rej, "LS200009")
	}

	cases := []struct {
		seq        string
		delay      string
		includeKey bool
		wantQuery  string
		wantNotify string
	}{
		{"V16-H2-Y", "Y", true, "Y", "1"},
		{"V16-H2-N", "N", true, "N", "0"},
		{"V16-H2-OMIT", "", false, "N", "0"},
	}
	for _, tc := range cases {
		req := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "delay test " + tc.seq,
			"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`, "notify_url": srv.URL,
		}
		if tc.includeKey {
			req["delay_acct_flag"] = tc.delay
		}
		pre, qP, qS := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", req)
		// Replay preorder succeeds with same pre_order_id; changing delay_acct_flag conflicts LS000006
		rep := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", req)
		assertDataCode(t, app, rep, "00000000")
		if stringValue(rep.Data["pre_order_id"]) != stringValue(pre.Data["pre_order_id"]) {
			t.Fatalf("%s replay pre_order_id drift", tc.seq)
		}
		conflictReq := deepCopyJSONMap(req)
		if tc.wantQuery == "Y" {
			conflictReq["delay_acct_flag"] = "N"
		} else {
			conflictReq["delay_acct_flag"] = "Y"
		}
		conflict := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "YYZY", conflictReq)
		assertDataCode(t, app, conflict, "LS000006")

		if stringValue(qP.Data["is_delay_acct"]) != tc.wantQuery || stringValue(qS.Data["is_delay_acct"]) != tc.wantQuery {
			t.Fatalf("%s query P/S is_delay_acct=%q/%q, want %q", tc.seq, qP.Data["is_delay_acct"], qS.Data["is_delay_acct"], tc.wantQuery)
		}
		mu.Lock()
		var gotNotify map[string]any
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == tc.seq {
				gotNotify = n
			}
		}
		mu.Unlock()
		if gotNotify == nil {
			t.Fatalf("%s missing hosting payment notify", tc.seq)
		}
		if got, ok := gotNotify["is_delay_acct"].(string); !ok || got != tc.wantNotify {
			t.Fatalf("%s notify is_delay_acct=%T %v, want string %q", tc.seq, gotNotify["is_delay_acct"], gotNotify["is_delay_acct"], tc.wantNotify)
		}
	}
}

func TestV16H3HostingRefundFeeReconciliation(t *testing.T) {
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

	// 1. Single full refund on 100.00 default H5 (A_JSAPI -> fee_amt 0.04)
	_, _, payOne := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H3-ONE", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "full fee check",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
	})
	if stringValue(payOne.Data["fee_amt"]) != "0.04" {
		t.Fatalf("payOne fee_amt=%q, want 0.04", payOne.Data["fee_amt"])
	}
	rfOne := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H3-ONE-RF", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H3-ONE", "ord_amt": "100.00", "notify_url": srv.URL,
	})
	assertDataCode(t, app, rfOne, "00000000")
	if stringValue(rfOne.Data["fee_amt"]) != "0.04" {
		t.Fatalf("rfOne accept fee_amt=%q, want 0.04", rfOne.Data["fee_amt"])
	}
	v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H3-ONE-QP", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H3-ONE-RF",
	})
	qOneS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H3-ONE-QS", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "V16-H3-ONE-RF",
	})
	if stringValue(qOneS.Data["fee_amt"]) != "0.04" {
		t.Fatalf("qOneS fee_amt=%q, want 0.04", qOneS.Data["fee_amt"])
	}
	mu.Lock()
	var nOne map[string]any
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V16-H3-ONE-RF" {
			nOne = n
		}
	}
	mu.Unlock()
	if nOne == nil || stringValue(nOne["org_fee_amt"]) != "0.04" || stringValue(nOne["total_ref_fee_amt"]) != "0.04" || stringValue(nOne["fee_amt"]) != "0.04" {
		t.Fatalf("H3 single full refund notify fee mismatch: %+v", nOne)
	}

	// 2. Multi-part partial refunds (WeChat H5 fee_amt 0.03: 30.00 + 30.00 + 40.00) settled in REVERSE order
	_, _, payWx := v16CreatePaidHosting(t, app, gw, ctrl, "YYZY", map[string]any{
		"req_date": day, "req_seq_id": "V16-H3-WX", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "100.00", "goods_desc": "wx multi partial",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
		"wx_data":      `{"sub_appid":"wx-local","body":"wx"}`,
	})
	if stringValue(payWx.Data["fee_amt"]) != "0.03" {
		t.Fatalf("payWx fee_amt=%q, want 0.03", payWx.Data["fee_amt"])
	}
	partials := []struct {
		seq string
		amt string
	}{
		{"V16-H3-WX-R1", "30.00"},
		{"V16-H3-WX-R2", "30.00"},
		{"V16-H3-WX-R3", "40.00"},
	}
	for _, p := range partials {
		r := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/htRefund", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": p.seq, "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": "V16-H3-WX", "ord_amt": p.amt, "notify_url": srv.URL,
		})
		assertDataCode(t, app, r, "00000000")
	}
	// Settle R3 -> R2 -> R1 (reverse order)
	settleExpect := []struct {
		seq          string
		wantFee      string
		wantTotalFee string
		wantCut      string
	}{
		{"V16-H3-WX-R3", "0.01", "0.01", "1"},
		{"V16-H3-WX-R2", "0.01", "0.02", "2"},
		{"V16-H3-WX-R1", "0.01", "0.03", "3"},
	}
	for _, st := range settleExpect {
		v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "QP-" + st.seq, "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": st.seq,
		})
		qS := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "QS-" + st.seq, "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": st.seq,
		})
		if stringValue(qS.Data["fee_amt"]) != st.wantFee {
			t.Fatalf("%s settled fee_amt=%q, want %q", st.seq, qS.Data["fee_amt"], st.wantFee)
		}
		// Extra query and replay must not double-accumulate
		qS2 := v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", "YYZY", map[string]any{
			"req_date": day, "req_seq_id": "QS2-" + st.seq, "huifu_id": merchantA,
			"org_req_date": day, "org_req_seq_id": st.seq,
		})
		if stringValue(qS2.Data["fee_amt"]) != st.wantFee {
			t.Fatalf("%s repeat query fee_amt=%q, want %q", st.seq, qS2.Data["fee_amt"], st.wantFee)
		}
		mu.Lock()
		var gotN map[string]any
		for _, n := range *notes {
			if stringValue(n["req_seq_id"]) == st.seq {
				gotN = n
			}
		}
		mu.Unlock()
		if gotN == nil || stringValue(gotN["org_fee_amt"]) != "0.03" || stringValue(gotN["total_ref_fee_amt"]) != st.wantTotalFee || stringValue(gotN["ref_cut"]) != st.wantCut {
			t.Fatalf("%s notify=%+v, want org_fee=0.03 total_ref_fee=%s ref_cut=%s", st.seq, gotN, st.wantTotalFee, st.wantCut)
		}
	}
}

func TestV16K1BindCardFirstEventSnapshotAndDuplicateSafety(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	srv, mu, _, raws := v13StartNotifyReceiver(t, app)
	day := "20261118"

	openSub := func(mp string) {
		t.Helper()
		resp := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id":       "V16-K1-OPEN-" + mp,
			"req_date":         day,
			"project_no":       "PJ_LOCAL",
			"template_id":      "TPL_LOCAL",
			"multi_period_no":  mp,
			"bill_nos":         "V16-K1-BILL-" + mp,
			"card_name":        "测试用户",
			"bank_id":          "ICBC",
			"bind_card_method": "2",
			"cert_no_rsa":      encryptKACRSA(t, app.creds.GatewayPublic, "310101199001011234"),
			"mobile_no_rsa":    encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		}, nil, false)
		if stringValue(resp.Data["resp_code"]) != "00000000" {
			t.Fatalf("open %s failed: %+v", mp, resp.Data)
		}
	}

	// 1. Fresh contract: bind -> advance clock -> release extra bill -> duplicate=true BindCard
	openSub("V16-K1-FRESH")
	st, body := v13PostAdmin(t, app, ctrl, "/__admin/subscription/bind", map[string]any{
		"multi_period_no": "V16-K1-FRESH",
		"target":          srv.URL,
	})
	if st != http.StatusOK || body["ok"] != true {
		t.Fatalf("bind failed: %d %+v", st, body)
	}
	app.mu.Lock()
	app.clockOffset += 5 * time.Second
	app.mu.Unlock()
	st, body = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"multi_period_no": "V16-K1-FRESH",
		"bill_no":         "V16-K1-EXTRA",
		"msg_type":        "BillRelease",
		"amount":          "3.00",
		"target":          srv.URL,
	})
	if st != http.StatusOK || body["ok"] != true {
		t.Fatalf("BillRelease failed: %d %+v", st, body)
	}
	st, body = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"multi_period_no": "V16-K1-FRESH",
		"msg_type":        "BindCard",
		"duplicate":       true,
		"target":          srv.URL,
	})
	if st != http.StatusOK || body["ok"] != true {
		t.Fatalf("BindCard duplicate replay failed: %d %+v", st, body)
	}
	mu.Lock()
	var bindRaws []string
	for _, raw := range *raws {
		var m map[string]any
		_ = json.Unmarshal([]byte(raw), &m)
		if stringValue(m["msg_type"]) == "BindCard" && stringValue(m["multi_period_no"]) == "V16-K1-FRESH" {
			bindRaws = append(bindRaws, raw)
		}
	}
	mu.Unlock()
	if len(bindRaws) != 2 {
		t.Fatalf("want 2 BindCard notifies for V16-K1-FRESH, got %d", len(bindRaws))
	}
	if bindRaws[0] != bindRaws[1] {
		t.Fatalf("K1 BindCard duplicate raw changed:\nfirst:  %s\nreplay: %s", bindRaws[0], bindRaws[1])
	}

	// Concurrent BindCard duplicate replays under -race
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			code, resp := v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
				"multi_period_no": "V16-K1-FRESH",
				"msg_type":        "BindCard",
				"duplicate":       true,
				"target":          srv.URL,
			})
			if code != http.StatusOK || resp["ok"] != true {
				t.Errorf("concurrent BindCard replay failed: %d %+v", code, resp)
			}
		}()
	}
	wg.Wait()

	// Stopping an ALREADY-BOUND contract still allows legal historical BindCard replay
	stopBound := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "V16-K1-STOP-FRESH", "req_date": day, "multi_period_no": "V16-K1-FRESH",
	}, nil, false)
	if stringValue(stopBound.Data["resp_code"]) != "00000000" {
		t.Fatalf("stop bound failed: %+v", stopBound.Data)
	}
	st, body = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"multi_period_no": "V16-K1-FRESH",
		"msg_type":        "BindCard",
		"duplicate":       true,
		"target":          srv.URL,
	})
	if st != http.StatusOK || body["ok"] != true {
		t.Fatalf("legal replay of previously bound stopped contract failed: %d %+v", st, body)
	}

	// 2. Never-bound STOP contract MUST reject duplicate=true BindCard with zero state mutation & zero notify
	openSub("V16-K1-UNBOUND-STOP")
	stopUnbound := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "V16-K1-STOP-UNBOUND", "req_date": day, "multi_period_no": "V16-K1-UNBOUND-STOP",
	}, nil, false)
	if stringValue(stopUnbound.Data["resp_code"]) != "00000000" {
		t.Fatalf("stop unbound failed: %+v", stopUnbound.Data)
	}
	qBefore := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/query", map[string]any{
		"req_seq_id": "V16-K1-QB", "req_date": day, "org_req_seq_id": "V16-K1-OPEN-V16-K1-UNBOUND-STOP",
	}, nil, false)
	if stringValue(qBefore.Data["bind_status"]) != "" || stringValue(qBefore.Data["multi_period_status"]) != "STOP" {
		t.Fatalf("unexpected before state: %+v", qBefore.Data)
	}
	mu.Lock()
	rawCountBefore := len(*raws)
	mu.Unlock()

	for _, dup := range []bool{true, false} {
		st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"multi_period_no": "V16-K1-UNBOUND-STOP",
			"msg_type":        "BindCard",
			"duplicate":       dup,
			"target":          srv.URL,
		})
		if st != http.StatusBadRequest {
			t.Fatalf("never-bound STOP BindCard (duplicate=%v) status=%d, want 400", dup, st)
		}
	}
	qAfter := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/query", map[string]any{
		"req_seq_id": "V16-K1-QA", "req_date": day, "org_req_seq_id": "V16-K1-OPEN-V16-K1-UNBOUND-STOP",
	}, nil, false)
	if stringValue(qAfter.Data["bind_status"]) != "" || stringValue(qAfter.Data["multi_period_status"]) != "STOP" {
		t.Fatalf("never-bound STOP mutated after duplicate BindCard: %+v", qAfter.Data)
	}
	mu.Lock()
	rawCountAfter := len(*raws)
	mu.Unlock()
	if rawCountAfter != rawCountBefore {
		t.Fatalf("never-bound STOP emitted %d unexpected notifies", rawCountAfter-rawCountBefore)
	}

	// 3. Never-bound PROCESS contract with duplicate=true also rejected with zero mutation
	openSub("V16-K1-UNBOUND-PROC")
	st, _ = v13PostAdmin(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"multi_period_no": "V16-K1-UNBOUND-PROC",
		"msg_type":        "BindCard",
		"duplicate":       true,
		"target":          srv.URL,
	})
	if st != http.StatusBadRequest {
		t.Fatalf("never-bound PROCESS duplicate BindCard status=%d, want 400", st)
	}
	qProc := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/query", map[string]any{
		"req_seq_id": "V16-K1-QPROC", "req_date": day, "org_req_seq_id": "V16-K1-OPEN-V16-K1-UNBOUND-PROC",
	}, nil, false)
	if stringValue(qProc.Data["bind_status"]) != "" {
		t.Fatalf("never-bound PROCESS mutated to bind_status=%q", qProc.Data["bind_status"])
	}
}

func TestV16K2MultiperiodStopPerDayIdempotency(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	day1 := "20261117"
	day2 := "20261118"
	openContract := func(mp, day string) {
		t.Helper()
		r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id":       "V16-K2-OPEN-" + mp,
			"req_date":         day,
			"project_no":       "PJ_LOCAL",
			"template_id":      "TPL_LOCAL",
			"multi_period_no":  mp,
			"bill_nos":         "V16-K2-BILL-" + mp,
			"card_name":        "测试用户",
			"bank_id":          "ICBC",
			"bind_card_method": "2",
			"cert_no_rsa":      encryptKACRSA(t, app.creds.GatewayPublic, "310101199001011234"),
			"mobile_no_rsa":    encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		}, nil, false)
		if stringValue(r.Data["resp_code"]) != "00000000" {
			t.Fatalf("open %s failed: %+v", mp, r.Data)
		}
	}
	openContract("V16-K2-MP-A", day1)
	openContract("V16-K2-MP-B", day2)
	openContract("V16-K2-MP-C", day2)

	// Day 1 stop A with DAILY-STOP-001 -> 00000000
	s1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "DAILY-STOP-001", "req_date": day1, "multi_period_no": "V16-K2-MP-A",
	}, nil, false)
	if stringValue(s1.Data["resp_code"]) != "00000000" {
		t.Fatalf("day1 stop failed: %+v", s1.Data)
	}
	// Day 2 stop B with SAME req_seq_id DAILY-STOP-001 -> 00000000!
	s2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "DAILY-STOP-001", "req_date": day2, "multi_period_no": "V16-K2-MP-B",
	}, nil, false)
	if stringValue(s2.Data["resp_code"]) != "00000000" {
		t.Fatalf("day2 stop with same req_seq_id failed: %+v", s2.Data)
	}
	qB := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id": "V16-K2-QB", "req_date": day2, "multi_period_no": "V16-K2-MP-B",
	}, nil, false)
	if stringValue(qB.Data["multi_period_status"]) != "STOP" {
		t.Fatalf("MP-B status=%v, want STOP", qB.Data["multi_period_status"])
	}

	// Same-day idempotent replay (day2, DAILY-STOP-001, MP-B) -> 00000000
	s2Replay := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "DAILY-STOP-001", "req_date": day2, "multi_period_no": "V16-K2-MP-B",
	}, nil, false)
	if stringValue(s2Replay.Data["resp_code"]) != "00000000" || stringValue(s2Replay.Data["multi_period_no"]) != "V16-K2-MP-B" {
		t.Fatalf("same-day replay failed: %+v", s2Replay.Data)
	}

	// Same-day conflict (day2, DAILY-STOP-001, MP-C) -> 22000004, MP-C stays PROCESS
	s2Conflict := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "DAILY-STOP-001", "req_date": day2, "multi_period_no": "V16-K2-MP-C",
	}, nil, false)
	if stringValue(s2Conflict.Data["resp_code"]) != "22000004" {
		t.Fatalf("same-day conflict resp_code=%v, want 22000004", s2Conflict.Data["resp_code"])
	}
	qC := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id": "V16-K2-QC", "req_date": day2, "multi_period_no": "V16-K2-MP-C",
	}, nil, false)
	if stringValue(qC.Data["multi_period_status"]) != "PROCESS" {
		t.Fatalf("MP-C status=%v, want PROCESS after conflict", qC.Data["multi_period_status"])
	}
}

func TestV16A1AggregationRefundStrictOrdAmt(t *testing.T) {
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
	day := "20261118"
	v14CreatePaidAggWithProduct(t, app, gw, "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "V16-A1-PAY",
		"trade_type": "A_NATIVE", "trans_amt": "10.00", "goods_desc": "a1 money test", "notify_url": srv.URL,
	})
	mu.Lock()
	payNotifies := len(*notes)
	mu.Unlock()

	invalidAmounts := []any{
		"1.+1",
		1,
		1.00,
		"0.5",
		"1",
		"0.00",
		"-1.00",
		"+1.00",
		" 1.00",
		"01.00",
		"1.000",
		"123456789012.34", // 15 chars > official max len 14
		true,
		[]any{"1.00"},
	}
	for i, bad := range invalidAmounts {
		seq := fmt.Sprintf("V16-A1-RF-%d", i)
		resp := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
			"huifu_id": merchantA, "req_date": day, "req_seq_id": seq,
			"org_req_date": day, "org_req_seq_id": "V16-A1-PAY", "ord_amt": bad, "notify_url": srv.URL,
		})
		assertDataCode(t, app, resp, "LS000005")
		if _, hasHF := resp.Data["hf_seq_id"]; hasHF {
			t.Fatalf("bad ord_amt=%#v must not allocate hf_seq_id: %+v", bad, resp.Data)
		}
		v14AssertZeroRefundSideEffects(t, app, merchantA, day, "V16-A1-PAY", seq, 0, 1000, payNotifies, mu, notes)
	}

	// Retry SAME req_seq_id "V16-A1-RF-0" with valid "1.00" succeeds & settles cleanly
	okResp := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "YYZY", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "V16-A1-RF-0",
		"org_req_date": day, "org_req_seq_id": "V16-A1-PAY", "ord_amt": "1.00", "notify_url": srv.URL,
	})
	assertDataCode(t, app, okResp, "00000100")
	v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{
		"huifu_id": merchantA, "org_hf_seq_id": okResp.Data["hf_seq_id"],
	})
	qS := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "YYZY", map[string]any{
		"huifu_id": merchantA, "org_hf_seq_id": okResp.Data["hf_seq_id"],
	})
	if stringValue(qS.Data["trans_stat"]) != "S" {
		t.Fatalf("valid retry refund trans_stat=%v, want S", qS.Data["trans_stat"])
	}
}

func TestV16A2SyntheticMultiProductIsolationAndConflict(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	merchantA := "6666000100000001"
	day := "20261118"

	// 1. SIM_A creates aggregation payment and advances to S
	payData := map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "PROFILE-REVIEW",
		"trade_type": "A_NATIVE", "goods_desc": "local", "trans_amt": "100.00",
	}
	first := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", "SIM_A", payData)
	assertDataCode(t, app, first, "00000100")

	// SIM_B querying SIM_A's payment before S must be rejected without advancing QueryCount/State
	crossQ := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "SIM_B", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "PROFILE-REVIEW",
	})
	assertDataCode(t, app, crossQ, "LS000008")
	// SIM_A first query must still see P, second S
	q1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "SIM_A", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "PROFILE-REVIEW",
	})
	q2 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/query", "SIM_A", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "PROFILE-REVIEW",
	})
	if stringValue(q1.Data["trans_stat"]) != "P" || stringValue(q2.Data["trans_stat"]) != "S" {
		t.Fatalf("SIM_A queries=%v/%v, want P/S", q1.Data["trans_stat"], q2.Data["trans_stat"])
	}

	// SIM_B create with same tuple+data must be rejected LS000006 (never reuse SIM_A hf_seq_id)
	sameCreateB := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", "SIM_B", payData)
	assertDataCode(t, app, sameCreateB, "LS000006")
	if stringValue(sameCreateB.Data["hf_seq_id"]) != "" {
		t.Fatalf("SIM_B cross-product create leaked hf_seq_id: %+v", sameCreateB.Data)
	}
	// SIM_A same-product replay still succeeds
	replayCreateA := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/create", "SIM_A", payData)
	assertDataCode(t, app, replayCreateA, "00000000")
	if stringValue(replayCreateA.Data["hf_seq_id"]) != stringValue(first.Data["hf_seq_id"]) {
		t.Fatalf("SIM_A create replay hf_seq_id mismatch")
	}

	// 2. SIM_A submits refund PROFILE-RF; SIM_B replaying same data MUST be rejected LS000006
	rfData := map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "PROFILE-RF",
		"org_req_date": day, "org_req_seq_id": "PROFILE-REVIEW", "ord_amt": "10.00",
	}
	accA := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SIM_A", rfData)
	assertDataCode(t, app, accA, "00000100")
	if stringValue(accA.Data["product_id"]) != "SIM_A" {
		t.Fatalf("accA product_id=%q, want SIM_A", accA.Data["product_id"])
	}
	replayB := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SIM_B", rfData)
	assertDataCode(t, app, replayB, "LS000006")
	if stringValue(replayB.Data["product_id"]) == "SIM_A" || stringValue(replayB.Data["hf_seq_id"]) != "" {
		t.Fatalf("SIM_B cross-product refund replay leaked SIM_A state: %+v", replayB.Data)
	}

	// SIM_B new refund seq targeting SIM_A payment -> rejected LS000008, no ledger/reservation
	newRFB := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SIM_B", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "PROFILE-RF-NEW-B",
		"org_req_date": day, "org_req_seq_id": "PROFILE-REVIEW", "ord_amt": "10.00",
	})
	assertDataCode(t, app, newRFB, "LS000008")

	// SIM_B refundquery on SIM_A refund -> rejected LS000008, does not advance SIM_A refund to S
	crossRQ := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "SIM_B", map[string]any{
		"huifu_id": merchantA, "org_hf_seq_id": accA.Data["hf_seq_id"],
	})
	assertDataCode(t, app, crossRQ, "LS000008")
	rqA1 := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refundquery", "SIM_A", map[string]any{
		"huifu_id": merchantA, "org_hf_seq_id": accA.Data["hf_seq_id"],
	})
	if stringValue(rqA1.Data["trans_stat"]) != "P" {
		t.Fatalf("SIM_B cross-product refundquery must not advance SIM_A refund, got %+v", rqA1.Data)
	}

	// 3. SIM_B independent order + refund with its own seq succeeds with product_id=SIM_B (no hardcoding!)
	v14CreatePaidAggWithProduct(t, app, gw, "SIM_B", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "SIM-B-OWN-PAY",
		"trade_type": "A_NATIVE", "goods_desc": "b own", "trans_amt": "20.00",
	})
	rfOwnB := v14PostGatewayWithProduct(t, app, gw, "/v4/trade/payment/scanpay/refund", "SIM_B", map[string]any{
		"huifu_id": merchantA, "req_date": day, "req_seq_id": "SIM-B-OWN-RF",
		"org_req_date": day, "org_req_seq_id": "SIM-B-OWN-PAY", "ord_amt": "5.00",
	})
	assertDataCode(t, app, rfOwnB, "00000100")
	if stringValue(rfOwnB.Data["product_id"]) != "SIM_B" {
		t.Fatalf("SIM_B own refund product_id=%q, want SIM_B", rfOwnB.Data["product_id"])
	}

	// 4. Hosting and reconciliation cross-product protection
	v16CreatePaidHosting(t, app, gw, ctrl, "SIM_A", map[string]any{
		"req_date": day, "req_seq_id": "SIM-A-HOST", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "host a",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
	})
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/preorder", "SIM_B", map[string]any{
		"req_date": day, "req_seq_id": "SIM-A-HOST", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "host a",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Local"}`,
	}), "LS000006")
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", "SIM_B", map[string]any{
		"req_date": day, "req_seq_id": "Q-CROSS-B", "huifu_id": merchantA,
		"org_req_date": day, "org_req_seq_id": "SIM-A-HOST",
	}), "LS000008")
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/check/filequery", "SIM_A", map[string]any{
		"req_date": day, "req_seq_id": "RC-A-1", "huifu_id": merchantA, "file_date": day,
	}), "00000000")
	assertDataCode(t, app, v14PostGatewayWithProduct(t, app, gw, "/v2/trade/check/filequery", "SIM_B", map[string]any{
		"req_date": day, "req_seq_id": "RC-B-1", "huifu_id": merchantA, "file_date": day,
	}), "LS000008")

	// Verify final-state.json has only valid refunds (SIM_A's PROFILE-RF and SIM_B's SIM-B-OWN-RF)
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var ledger map[string]any
	if err := json.Unmarshal(raw, &ledger); err != nil {
		t.Fatal(err)
	}
	refundsMap, _ := ledger["refunds"].(map[string]any)
	if len(refundsMap) != 2 {
		t.Fatalf("ledger refunds count=%d, want 2; keys=%+v", len(refundsMap), refundsMap)
	}
}

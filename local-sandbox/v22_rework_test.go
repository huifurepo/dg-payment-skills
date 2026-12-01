package main

import (
	"archive/zip"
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
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestV22_1_SubscriptionOrdinaryDeductionScheduleAndIdempotency(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	baseTime := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	app.mu.Lock()
	app.nowFn = func() time.Time { return baseTime }
	app.mu.Unlock()
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var mu sync.Mutex
	var pushed []map[string]any
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		sig := r.Form.Get("sign")
		if err := verifyRaw(raw, sig, app.creds.GatewayPublic); err != nil {
			http.Error(w, "bad sig", http.StatusBadRequest)
			return
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		mu.Lock()
		pushed = append(pushed, d)
		mu.Unlock()
		sum := sha256.Sum256([]byte(raw))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + hex.EncodeToString(sum[:])))
	}))
	defer recv.Close()
	if _, err := app.setRuntimeSubscriptionNotifyTarget(recv.URL); err != nil {
		t.Fatal(err)
	}

	adminPost := func(path string, body map[string]any) (int, map[string]any) {
		return postAdminJSON(t, app, ctrl, path, body)
	}
	queryBill := func(seq, billNo string) map[string]any {
		res := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
			"req_seq_id": seq, "req_date": "20261119", "bill_no": billNo,
		}, nil, false)
		verifyKACSignedResponse(t, app, res)
		if stringValue(res.Data["resp_code"]) != "00000000" {
			t.Fatalf("bill/query %s failed: %+v", billNo, res.Data)
		}
		return res.Data
	}
	recordSMS := func(seq, billNo string) {
		res := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
			"req_seq_id": seq, "req_date": "20261119", "bill_no": billNo,
			"send_time": "20261119100500", "sms_notification_type": "2", "status": "S",
			"msg_body":        "合成商户提醒，账单将扣款10.00元。",
			"user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
		}, nil, false)
		verifyKACSignedResponse(t, app, res)
		if stringValue(res.Data["resp_code"]) != "00000000" {
			t.Fatalf("sms %s failed: %+v", seq, res.Data)
		}
	}
	deductNoticeCount := func(billNo string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, item := range pushed {
			if stringValue(item["msg_type"]) == subNotifyMsgDeduction && stringValue(item["bill_no"]) == billNo {
				n++
			}
		}
		return n
	}

	// Open contract on 20261119 with 3 periods:
	// V22-B1: release 20261119 / due 20261124
	// V22-B2: release 20261219 / due 20261224
	// V22-B3: release 20270119 / due 20270124
	rOpen := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "V22-SCH-OPEN", "req_date": "20261119", "project_no": "PJ_V22", "template_id": "TPL_V22",
		"multi_period_no": "V22-MP-SCH", "bill_nos": "V22-B1;V22-B2;V22-B3",
		"card_name": "时序测试", "bank_id": "ICBC", "bind_card_method": "2",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
	}, nil, false)
	verifyKACSignedResponse(t, app, rOpen)
	if stringValue(rOpen.Data["resp_code"]) != "00000000" {
		t.Fatalf("open failed: %+v", rOpen.Data)
	}
	if st, _ := adminPost("/__admin/subscription/bind", map[string]any{"multi_period_no": "V22-MP-SCH"}); st != http.StatusOK {
		t.Fatalf("bind status=%d", st)
	}

	// Phase 1: Before bill_release_date (20261119 < 20261219) on V22-B2
	// Advance notice BillRelease + SMS must NOT enable early ordinary deduction (full or partial).
	if st, _ := adminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "V22-B2"}); st != http.StatusOK {
		t.Fatalf("advance BillRelease on V22-B2 status=%d", st)
	}
	recordSMS("V22-SMS-B2", "V22-B2")
	recordSMS("V22-SMS-B3", "V22-B3")

	for _, attempt := range []struct {
		label  string
		reqSeq string
		amount string
	}{
		{"early_partial", "V22-DED-B2-RETRY", "4.00"},
		{"early_full", "V22-DED-B2-FULL", "10.00"},
	} {
		st, body := adminPost("/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V22-B2",
			"req_seq_id": attempt.reqSeq, "sys_seq_id": "SYS-" + attempt.reqSeq, "hf_seq_id": "HF-" + attempt.reqSeq,
			"amount": attempt.amount, "pay_status": "S",
		})
		if st != http.StatusBadRequest {
			t.Fatalf("%s expected HTTP 400, got %d (%+v)", attempt.label, st, body)
		}
	}
	b2Before := queryBill("V22-QB2-EARLY", "V22-B2")
	if stringValue(b2Before["status"]) != "WAIT_RELEASE" || stringValue(b2Before["charge_amt"]) != "0.00" || stringValue(b2Before["wait_charge_amt"]) != "10.00" {
		t.Fatalf("early rejected deductions mutated V22-B2: %+v", b2Before)
	}
	if got := deductNoticeCount("V22-B2"); got != 0 {
		t.Fatalf("early rejected deductions emitted %d notifications, want 0", got)
	}
	app.mu.Lock()
	_, seqOccupied := app.subDeductions["V22-DED-B2-RETRY"]
	app.mu.Unlock()
	if seqOccupied {
		t.Fatalf("early rejected deduction occupied req_seq_id V22-DED-B2-RETRY")
	}
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	reportRaw, err := os.ReadFile(filepath.Join(app.reportDir, "final-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	var reportState map[string]any
	if err := json.Unmarshal(reportRaw, &reportState); err != nil {
		t.Fatal(err)
	}
	subBillsMap := reportState["subscription_bills"].(map[string]any)
	b2Rep := subBillsMap["V22-B2"].(map[string]any)
	if stringValue(b2Rep["status"]) != "WAIT_RELEASE" || stringValue(b2Rep["charge_amt"]) != "0.00" {
		t.Fatalf("report final-state.json mismatch after early reject: %+v", b2Rep)
	}

	// Phase 2: On bill_release_date (20261219, between release date and due date 20261224).
	// Before actual BillRelease (still WAIT_RELEASE) -> still rejected HTTP 400.
	app.advanceClock(30 * 24 * time.Hour) // 2026-12-19
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B2",
		"req_seq_id": "V22-DED-B2-RETRY", "sys_seq_id": "SYS-V22-DED-B2-RETRY", "hf_seq_id": "HF-V22-DED-B2-RETRY",
		"amount": "4.00", "pay_status": "S",
	}); st != http.StatusBadRequest {
		t.Fatalf("unreleased WAIT_RELEASE bill on release date expected HTTP 400, got %d (%+v)", st, body)
	}

	// Actual BillRelease on 20261219 transitions WAIT_RELEASE -> WAIT_CHARGE.
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V22-B2",
	}); st != http.StatusOK {
		t.Fatalf("actual BillRelease on release date failed %d: %+v", st, body)
	}
	b2Released := queryBill("V22-QB2-REL", "V22-B2")
	if stringValue(b2Released["status"]) != "WAIT_CHARGE" {
		t.Fatalf("expected WAIT_CHARGE after actual BillRelease, got %+v", b2Released)
	}

	// Retry with the SAME req_seq_id/sys_seq_id/hf_seq_id after release -> succeeds once, replay counts once!
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B2",
		"req_seq_id": "V22-DED-B2-RETRY", "sys_seq_id": "SYS-V22-DED-B2-RETRY", "hf_seq_id": "HF-V22-DED-B2-RETRY",
		"amount": "4.00", "pay_status": "S",
	}); st != http.StatusOK {
		t.Fatalf("same-seq retry after release failed %d: %+v", st, body)
	}
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B2",
		"req_seq_id": "V22-DED-B2-RETRY", "sys_seq_id": "SYS-V22-DED-B2-RETRY", "hf_seq_id": "HF-V22-DED-B2-RETRY",
		"amount": "4.00", "pay_status": "S", "duplicate": true,
	}); st != http.StatusOK {
		t.Fatalf("idempotent replay failed %d: %+v", st, body)
	}
	b2Partial := queryBill("V22-QB2-PART", "V22-B2")
	if stringValue(b2Partial["status"]) != "PORTION_CHARGE" || stringValue(b2Partial["charge_amt"]) != "4.00" || stringValue(b2Partial["wait_charge_amt"]) != "6.00" {
		t.Fatalf("partial deduction / replay accounting mismatch: %+v", b2Partial)
	}
	// Over-remaining amount rejected without mutating balance.
	if st, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B2",
		"req_seq_id": "V22-DED-B2-OVER", "amount": "6.01", "pay_status": "S",
	}); st != http.StatusBadRequest {
		t.Fatalf("over-amount deduction expected HTTP 400, got %d", st)
	}
	// Finish remaining 6.00
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B2",
		"req_seq_id": "V22-DED-B2-REM", "amount": "6.00", "pay_status": "S",
	}); st != http.StatusOK {
		t.Fatalf("remaining deduction failed %d: %+v", st, body)
	}
	b2Paid := queryBill("V22-QB2-PAID", "V22-B2")
	if stringValue(b2Paid["status"]) != "ALREADY_CHARGE" || stringValue(b2Paid["charge_amt"]) != "10.00" || stringValue(b2Paid["wait_charge_amt"]) != "0.00" {
		t.Fatalf("full paid V22-B2 mismatch: %+v", b2Paid)
	}

	// Phase 3: On payment_due_date (20270124) for V22-B3 (release 20270119, due 20270124).
	app.advanceClock(36 * 24 * time.Hour) // 2027-01-24
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V22-B3",
	}); st != http.StatusOK {
		t.Fatalf("BillRelease on due date for V22-B3 failed %d: %+v", st, body)
	}
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B3",
		"req_seq_id": "V22-DED-B3-DUE", "amount": "10.00", "pay_status": "S",
	}); st != http.StatusOK {
		t.Fatalf("deduction on due date for V22-B3 failed %d: %+v", st, body)
	}
	b3Paid := queryBill("V22-QB3-PAID", "V22-B3")
	if stringValue(b3Paid["status"]) != "ALREADY_CHARGE" || stringValue(b3Paid["charge_amt"]) != "10.00" {
		t.Fatalf("due-date V22-B3 mismatch: %+v", b3Paid)
	}

	// Preserved STOP, historical replay, and D08 first-force simulation:
	// STOP V22-B1 (released on bind, no SMS yet) -> rejects new deduction; historical replay of V22-DED-B3-DUE still works even after contract STOP.
	stopMP := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "V22-STOP-SCH", "req_date": "20261119", "multi_period_no": "V22-MP-SCH",
	}, nil, false)
	if stringValue(stopMP.Data["resp_code"]) != "00000000" {
		t.Fatalf("stop contract failed: %+v", stopMP.Data)
	}
	if st, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B1", "req_seq_id": "V22-DED-STOPPED", "amount": "10.00",
	}); st != http.StatusBadRequest {
		t.Fatalf("stopped bill deduction expected 400, got %d", st)
	}
	if st, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V22-B3",
		"req_seq_id": "V22-DED-B3-DUE", "amount": "10.00", "pay_status": "S", "duplicate": true,
	}); st != http.StatusOK {
		t.Fatalf("historical replay after stop failed %d: %+v", st, body)
	}

	// D08 explicit first-force bind simulation still works without SMS even on a future req_date.
	d08Open := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "V22-D08-OPEN", "req_date": "20270201", "project_no": "PJ_V22", "template_id": "TPL_V22",
		"multi_period_no": "V22-MP-D08", "bill_nos": "V22-D08-B1",
		"deduction_first_force": "Y",
		"card_name":             "首扣测试", "bank_id": "ICBC", "bind_card_method": "2",
		"cert_no_rsa":           encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa":         encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
	}, nil, false)
	if stringValue(d08Open.Data["resp_code"]) != "00000000" {
		t.Fatalf("D08 open failed: %+v", d08Open.Data)
	}
	if st, body := adminPost("/__admin/subscription/bind", map[string]any{"multi_period_no": "V22-MP-D08"}); st != http.StatusOK {
		t.Fatalf("D08 bind failed %d: %+v", st, body)
	}
	d08Bill := queryBill("V22-QD08", "V22-D08-B1")
	if stringValue(d08Bill["status"]) != "ALREADY_CHARGE" || stringValue(d08Bill["charge_amt"]) != "10.00" {
		t.Fatalf("D08 first-force simulation broken: %+v", d08Bill)
	}
}

func TestV22_2_3_DouyinDirectAppSessionAndH5ChannelIsolation(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	baseTime := time.Date(2026, 11, 19, 12, 30, 0, 0, time.UTC)
	app.mu.Lock()
	app.nowFn = func() time.Time { return baseTime }
	app.mu.Unlock()
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var mu sync.Mutex
	var notices []map[string]any
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		sig := r.Form.Get("sign")
		if err := verifyRaw(raw, sig, app.creds.GatewayPublic); err != nil {
			http.Error(w, "invalid sign", http.StatusBadRequest)
			return
		}
		var body map[string]any
		_ = json.Unmarshal([]byte(raw), &body)
		mu.Lock()
		notices = append(notices, body)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(body["req_seq_id"])))
	}))
	defer recv.Close()

	day := "20261119"
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	sharedSeq := "V22-DY-SHARED-SEQ"

	// 1. APP scene on merchantA with IPv4
	appDyData := `{"sub_appid":"DYAPP-LOCAL-001","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"},"coupon_info":"{\"biz_scene\":\"local\"}"}`
	appReq := map[string]any{
		"req_date": day, "req_seq_id": sharedSeq, "huifu_id": merchantA,
		"pre_order_type": "4", "trans_amt": "12.34", "goods_desc": "douyin app session",
		"dy_data": appDyData, "notify_url": recv.URL,
	}
	appOrder := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", appReq)
	assertDataCode(t, app, appOrder, "00000000")
	appJump := stringValue(appOrder.Data["jump_url"])
	appPreID := stringValue(appOrder.Data["pre_order_id"])
	if len(appJump) == 0 || len(appJump) > 256 || strings.HasPrefix(appJump, "https://") {
		t.Fatalf("APP jump_url must be <=256 JSON session string, got len=%d val=%q", len(appJump), appJump)
	}
	var session map[string]string
	if err := json.Unmarshal([]byte(appJump), &session); err != nil {
		t.Fatalf("APP jump_url not valid JSON object: %v (%q)", err, appJump)
	}
	for _, k := range []string{"package", "appid", "partnerid", "prepayid", "noncestr", "timestamp", "sign"} {
		if strings.TrimSpace(session[k]) == "" {
			t.Fatalf("APP jump_url session missing field %q: %+v", k, session)
		}
	}
	if session["package"] != "Sign=DYPay" || session["appid"] != "DYAPP-LOCAL-001" ||
		session["partnerid"] != merchantA || !strings.Contains(session["prepayid"], appPreID) {
		t.Fatalf("APP jump_url session binding mismatch: %+v preOrderID=%s", session, appPreID)
	}

	// Advance clock 60s and replay same seq -> jump_url must stay byte-identical
	app.advanceClock(60 * time.Second)
	appReplay := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", appReq)
	assertDataCode(t, app, appReplay, "00000000")
	if stringValue(appReplay.Data["jump_url"]) != appJump || stringValue(appReplay.Data["pre_order_id"]) != appPreID {
		t.Fatalf("APP replay jump_url/pre_order_id drifted: got=%q want=%q", appReplay.Data["jump_url"], appJump)
	}

	// 2. H5 scene on merchantB with SAME req_seq_id, IPv6, and optional h5_info fields
	h5DyData := `{"sub_appid":"DYH5-LOCAL-002","busi_scene":"H5","scene_info":{"payer_client_ip":"::1"},"h5_info":{"type":"Wap","app_name":"本地测试","app_url":"https://127.0.0.1.invalid/h5"}}`
	h5Req := map[string]any{
		"req_date": day, "req_seq_id": sharedSeq, "huifu_id": merchantB,
		"pre_order_type": "4", "trans_amt": "5.67", "goods_desc": "douyin h5 session",
		"dy_data": h5DyData, "notify_url": recv.URL,
	}
	h5Order := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", h5Req)
	assertDataCode(t, app, h5Order, "00000000")
	h5Jump := stringValue(h5Order.Data["jump_url"])
	h5PreID := stringValue(h5Order.Data["pre_order_id"])
	if u, err := url.Parse(h5Jump); err != nil || u.Scheme != "https" || len(h5Jump) > 256 || !strings.Contains(h5Jump, h5PreID) {
		t.Fatalf("H5 jump_url invalid intermediate HTTPS URL: %q", h5Jump)
	}
	h5Replay := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", h5Req)
	assertDataCode(t, app, h5Replay, "00000000")
	if stringValue(h5Replay.Data["jump_url"]) != h5Jump || stringValue(h5Replay.Data["pre_order_id"]) != h5PreID {
		t.Fatalf("H5 replay jump_url drifted")
	}

	// Confirm both orders -> query pay_type & signed notify trans_type strictly match Y_APP vs Y_H5
	for _, tc := range []struct {
		merchant string
		preID    string
		wantType string
	}{
		{merchantA, appPreID, "Y_APP"},
		{merchantB, h5PreID, "Y_H5"},
	} {
		st, body := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": tc.preID})
		if st != http.StatusOK {
			t.Fatalf("confirm %s failed %d: %+v", tc.preID, st, body)
		}
		q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + tc.wantType, "huifu_id": tc.merchant,
			"org_req_date": day, "org_req_seq_id": sharedSeq,
		})
		assertDataCode(t, app, q, "00000000")
		if stringValue(q.Data["trans_stat"]) != "S" || stringValue(q.Data["pay_type"]) != tc.wantType {
			t.Fatalf("query %s expected S/%s, got %+v", tc.merchant, tc.wantType, q.Data)
		}
		// Duplicate notification delivery via admin endpoint preserves exact channel trans_type
		stDup, bodyDup := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "hosting",
			"huifu_id": tc.merchant, "req_date": day, "req_seq_id": sharedSeq, "outcome": "success",
		})
		if stDup != http.StatusOK {
			t.Fatalf("duplicate notify %s failed %d: %+v", tc.merchant, stDup, bodyDup)
		}
	}

	mu.Lock()
	var seenA, seenB []string
	for _, n := range notices {
		if stringValue(n["req_seq_id"]) != sharedSeq {
			continue
		}
		if stringValue(n["trans_stat"]) != "S" {
			t.Fatalf("unexpected notify trans_stat: %+v", n)
		}
		switch stringValue(n["huifu_id"]) {
		case merchantA:
			seenA = append(seenA, stringValue(n["trans_type"]))
		case merchantB:
			seenB = append(seenB, stringValue(n["trans_type"]))
		}
	}
	mu.Unlock()
	if len(seenA) != 2 || seenA[0] != "Y_APP" || seenA[1] != "Y_APP" {
		t.Fatalf("merchantA APP notifications mismatch: %+v", seenA)
	}
	if len(seenB) != 2 || seenB[0] != "Y_H5" || seenB[1] != "Y_H5" {
		t.Fatalf("merchantB H5 notifications mismatch: %+v", seenB)
	}

	// 3. Explicit --legacy-r4-compat preserves original Douyin URL & Y_APP fallback
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir: t.TempDir(), ReportDir: t.TempDir(), CredentialProfile: "official-demo", LegacyR4Compat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4GW := r4App.gatewayHandler()
	r4Order := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V22-R4-DY", "huifu_id": merchantA,
		"pre_order_type": "4", "trans_amt": "1.00", "goods_desc": "r4 douyin",
		"dy_data": `{"busi_scene":"APP"}`,
	})
	assertDataCode(t, r4App, r4Order, "00000000")
	if !strings.HasPrefix(stringValue(r4Order.Data["jump_url"]), "https://cashier.ulpay.com/bytepay-cashdesk/bytepay-invoke?prepay_id=DY-PREPAY-") {
		t.Fatalf("r4 compat douyin jump_url changed unexpectedly: %q", r4Order.Data["jump_url"])
	}
}

func TestV22_4_HostingPreorderDouyinAndAlipayStrictValidationAndCorrection(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	day := "20261119"
	huifuID := "6666000100000001"

	validDyH5 := `{"sub_appid":"DY-OK-1","busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":{"type":"Wap"}}`
	validDyApp := `{"sub_appid":"DY-OK-2","busi_scene":"APP","scene_info":{"payer_client_ip":"::1"}}`
	validAli := `{"app_schema":"localcallback","appid":"2021000000000001"}`

	badCases := []struct {
		name         string
		preOrderType string
		field        string
		badVal       any
		goodVal      string
	}{
		{"dy_empty_obj", "4", "dy_data", `{}`, validDyH5},
		{"dy_raw_non_string", "4", "dy_data", map[string]any{"sub_appid": "x"}, validDyH5},
		{"dy_missing_sub_appid", "4", "dy_data", `{"busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":{"type":"Wap"}}`, validDyH5},
		{"dy_wrong_type_sub_appid", "4", "dy_data", `{"sub_appid":123,"busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"}}`, validDyApp},
		{"dy_over32_sub_appid", "4", "dy_data", fmt.Sprintf(`{"sub_appid":"%s","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"}}`, strings.Repeat("a", 33)), validDyApp},
		{"dy_missing_scene", "4", "dy_data", `{"sub_appid":"DY1","scene_info":{"payer_client_ip":"127.0.0.1"}}`, validDyApp},
		{"dy_unknown_scene", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"MINI","scene_info":{"payer_client_ip":"127.0.0.1"}}`, validDyApp},
		{"dy_lowercase_scene", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"h5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":{"type":"Wap"}}`, validDyH5},
		{"dy_missing_scene_info", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"APP"}`, validDyApp},
		{"dy_scene_info_not_obj", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"APP","scene_info":"127.0.0.1"}`, validDyApp},
		{"dy_missing_ip", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"APP","scene_info":{}}`, validDyApp},
		{"dy_invalid_ip", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"APP","scene_info":{"payer_client_ip":"not-an-ip"}}`, validDyApp},
		{"dy_ip_with_port", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1:8080"}}`, validDyApp},
		{"dy_h5_missing_h5_info", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"}}`, validDyH5},
		{"dy_h5_h5_info_not_obj", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":"Wap"}`, validDyH5},
		{"dy_h5_missing_type", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":{}}`, validDyH5},
		{"dy_h5_unknown_type", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":{"type":"Web"}}`, validDyH5},
		{"dy_h5_bad_opt_type", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":{"type":"Android","package_name":123}}`, validDyH5},
		{"dy_bad_coupon_json", "4", "dy_data", `{"sub_appid":"DY1","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"},"coupon_info":"not-json"}`, validDyApp},
		{"ali_empty_obj", "2", "app_data", `{}`, validAli},
		{"ali_whitespace_schema", "2", "app_data", `{"app_schema":"   "}`, validAli},
		{"ali_non_string_schema", "2", "app_data", `{"app_schema":12345}`, validAli},
		{"ali_over100_schema", "2", "app_data", fmt.Sprintf(`{"app_schema":"%s"}`, strings.Repeat("s", 101)), validAli},
		{"ali_ctrl_char_schema", "2", "app_data", "{\"app_schema\":\"local\\ncallback\"}", validAli},
		{"ali_bad_appid_type", "2", "app_data", `{"app_schema":"localcallback","appid":999}`, validAli},
	}

	for i, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			seq := fmt.Sprintf("V22-VAL-%02d", i)
			badResp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
				"req_date": day, "req_seq_id": seq, "huifu_id": huifuID,
				"pre_order_type": tc.preOrderType, "trans_amt": "1.20", "goods_desc": tc.name,
				tc.field: tc.badVal,
			})
			assertDataCode(t, app, badResp, "LS200009")
			if stringValue(badResp.Data["pre_order_id"]) != "" {
				t.Fatalf("%s unexpectedly assigned pre_order_id: %+v", tc.name, badResp.Data)
			}
			app.mu.Lock()
			stored := app.lookupPaymentByTupleLocked("hosting", huifuID, day, seq)
			app.mu.Unlock()
			if stored != nil {
				t.Fatalf("%s stored payment on rejected request", tc.name)
			}

			// Correct with the SAME req_seq_id -> first succeeds, second replays identically
			goodReq := map[string]any{
				"req_date": day, "req_seq_id": seq, "huifu_id": huifuID,
				"pre_order_type": tc.preOrderType, "trans_amt": "1.20", "goods_desc": tc.name,
				tc.field: tc.goodVal,
			}
			ok1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", goodReq)
			assertDataCode(t, app, ok1, "00000000")
			ok2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", goodReq)
			assertDataCode(t, app, ok2, "00000000")
			if stringValue(ok1.Data["pre_order_id"]) == "" ||
				stringValue(ok1.Data["pre_order_id"]) != stringValue(ok2.Data["pre_order_id"]) ||
				stringValue(ok1.Data["jump_url"]) != stringValue(ok2.Data["jump_url"]) {
				t.Fatalf("%s same-seq correction/replay mismatch: ok1=%+v ok2=%+v", tc.name, ok1.Data, ok2.Data)
			}
		})
	}

	// Valid Alipay app_schema callback values round-trip cleanly (plain, URL, custom scheme, pre-encoded, 100-char boundary)
	for i, schema := range []string{
		"localcallback",
		"https://example.invalid/app-callback",
		"localapp://return",
		"https%3A%2F%2Fcallback.service.com%2Fxx%3Fa%3D1%26b%3D2",
		strings.Repeat("a", 100),
	} {
		seq := fmt.Sprintf("V22-ALI-RT-%d", i)
		res := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": huifuID,
			"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": "ali schema rt",
			"app_data": compactJSONString(map[string]any{"app_schema": schema}),
		})
		assertDataCode(t, app, res, "00000000")
		parsedApp, err := parseJSONStringObject(stringValue(res.Data["app_data"]))
		if err != nil || stringValue(parsedApp["app_schema"]) != schema {
			t.Fatalf("app_data.app_schema round-trip failed for %q: %+v", schema, res.Data["app_data"])
		}
		u, err := url.Parse(stringValue(res.Data["jump_url"]))
		if err != nil || u.Query().Get("thirdPartSchema") != schema {
			t.Fatalf("jump_url thirdPartSchema round-trip failed for %q: %q", schema, res.Data["jump_url"])
		}
	}

	// Valid Douyin H5 optional types (Ios/Android/Wap) all accepted
	for i, h5Type := range []string{"Ios", "Android", "Wap"} {
		res := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": fmt.Sprintf("V22-DY-H5TYPE-%d", i), "huifu_id": huifuID,
			"pre_order_type": "4", "trans_amt": "1.00", "goods_desc": "h5 type " + h5Type,
			"dy_data": compactJSONString(map[string]any{
				"sub_appid":  "DY-OPT-1",
				"busi_scene": "H5",
				"scene_info": map[string]any{"payer_client_ip": "127.0.0.1"},
				"h5_info": map[string]any{
					"type":         h5Type,
					"app_name":     "本地应用",
					"app_url":      "https://127.0.0.1.invalid/pay",
					"bundle_id":    "com.local.test",
					"package_name": "com.local.test",
				},
			}),
		})
		assertDataCode(t, app, res, "00000000")
	}

	// Explicit --legacy-r4-compat preserves legacy empty-object compatibility
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir: t.TempDir(), ReportDir: t.TempDir(), CredentialProfile: "official-demo", LegacyR4Compat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4GW := r4App.gatewayHandler()
	r4Ali := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V22-R4-ALI", "huifu_id": huifuID,
		"pre_order_type": "2", "trans_amt": "1.00", "goods_desc": "r4 ali", "app_data": `{}`,
	})
	assertDataCode(t, r4App, r4Ali, "00000000")
	r4Dy := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V22-R4-DY2", "huifu_id": huifuID,
		"pre_order_type": "4", "trans_amt": "1.00", "goods_desc": "r4 dy", "dy_data": `{}`,
	})
	assertDataCode(t, r4App, r4Dy, "00000000")
}

func TestV22_5_KACResponseFieldShapesAgreementURLBillNameAndSize(t *testing.T) {
	app := newTestApp(t)
	ctrlSrv := httptest.NewServer(app.controlHandler())
	defer ctrlSrv.Close()
	app.controlBaseURL = ctrlSrv.URL
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	// 1. Long 64-Chinese-char contract AND 128-char mixed non-ASCII + URL-escaped chars contract
	longCN := strings.Repeat("订", 64)
	longMixed := strings.Repeat("合", 60) + "?a=1&b=2%20/+#" + strings.Repeat("X", 54)
	if utf8.RuneCountInString(longMixed) != 128 {
		t.Fatalf("setup longMixed rune count = %d, want 128", utf8.RuneCountInString(longMixed))
	}
	longContractName30 := strings.Repeat("计", 30)
	longContractName50 := strings.Repeat("年", 25) + strings.Repeat("A", 25)

	openSub := func(seq, mpNo, mpName, billNos string) kacTestResponse {
		res := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id": seq, "req_date": "20261119", "project_no": "PJ_V22_5", "template_id": "TPL_V22_5",
			"multi_period_no": mpNo, "multi_period_name": mpName, "bill_nos": billNos,
			"card_name": "字段形态", "bank_id": "ICBC", "bind_card_method": "2",
			"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
			"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
		}, nil, false)
		verifyKACSignedResponse(t, app, res)
		if stringValue(res.Data["resp_code"]) != "00000000" {
			t.Fatalf("open %s failed: %+v", seq, res.Data)
		}
		return res
	}

	rCN := openSub("V22-K5-CN", longCN, longContractName30, "V22-K5-B1;V22-K5-B2")
	rCNReplay := openSub("V22-K5-CN", longCN, longContractName30, "V22-K5-B1;V22-K5-B2")
	rMixed := openSub("V22-K5-MIX", longMixed, longContractName50, "V22-K5-M1")

	urlCN := stringValue(rCN.Data["agreement_url"])
	urlMixed := stringValue(rMixed.Data["agreement_url"])
	if len(urlCN) > 256 || len(urlMixed) > 256 || urlCN == urlMixed || stringValue(rCNReplay.Data["agreement_url"]) != urlCN {
		t.Fatalf("agreement_url constraint/stability failed: cn=%q(%d) mixed=%q(%d) replay=%q", urlCN, len(urlCN), urlMixed, len(urlMixed), rCNReplay.Data["agreement_url"])
	}
	if stringValue(rCN.Data["multi_period_no"]) != longCN || stringValue(rMixed.Data["multi_period_no"]) != longMixed {
		t.Fatalf("multi_period_no was truncated in response")
	}

	// Open both agreement_urls over real HTTP and verify they resolve to exact contracts & users
	checkAuthURL := func(targetURL, wantMP, wantUser string) {
		t.Helper()
		resp, err := http.Get(targetURL)
		if err != nil {
			t.Fatalf("GET %s: %v", targetURL, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d", targetURL, resp.StatusCode)
		}
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["ok"] != true || stringValue(body["multi_period_no"]) != wantMP || stringValue(body["user_no"]) != wantUser {
			t.Fatalf("GET %s resolved wrong contract: %+v", targetURL, body)
		}
	}
	checkAuthURL(urlCN, longCN, stringValue(rCN.Data["user_no"]))
	checkAuthURL(urlMixed, longMixed, stringValue(rMixed.Data["user_no"]))
	// Historical ?multi_period_no= authorize URL call still works
	checkAuthURL(ctrlSrv.URL+"/__merchant/subscription/authorize?multi_period_no="+url.QueryEscape(longCN), longCN, stringValue(rCN.Data["user_no"]))
	// Unknown ref -> 404; conflicting ref + multi_period_no -> 400
	if resp, err := http.Get(ctrlSrv.URL + "/__merchant/subscription/authorize?ref=AR_UNKNOWN"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown ref expected 404, got err=%v resp=%+v", err, resp)
	}
	if resp, err := http.Get(urlCN + "&multi_period_no=" + url.QueryEscape(longMixed)); err != nil || resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("conflicting ref + multi_period_no expected 400, got err=%v resp=%+v", err, resp)
	}

	// Concurrent opens produce distinct valid agreement_urls
	const workers = 6
	var wg sync.WaitGroup
	concURLs := make([]string, workers)
	concMPs := make([]string, workers)
	concUsers := make([]string, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			mp := fmt.Sprintf("%s-%02d", strings.Repeat("并", 60), i)
			r := openSub(fmt.Sprintf("V22-K5-CONC-%d", i), mp, "并发合同", fmt.Sprintf("V22-K5-CB-%d", i))
			concURLs[i] = stringValue(r.Data["agreement_url"])
			concMPs[i] = mp
			concUsers[i] = stringValue(r.Data["user_no"])
		}()
	}
	wg.Wait()
	seenURLs := map[string]bool{}
	for i := 0; i < workers; i++ {
		if len(concURLs[i]) > 256 || seenURLs[concURLs[i]] {
			t.Fatalf("concurrent agreement_url invalid or collided: %q", concURLs[i])
		}
		seenURLs[concURLs[i]] = true
		checkAuthURL(concURLs[i], concMPs[i], concUsers[i])
	}

	// 2. BillName <= 30 runes (valid UTF-8, preserves contract name prefix & period number) on open AND appended BillRelease
	ackSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("RECV_ORD_ID_OK"))
	}))
	defer ackSrv.Close()
	if st, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": longCN, "bill_no": "V22-K5-B3-APP", "amount": "12.00", "target": ackSrv.URL,
	}); st != http.StatusOK {
		t.Fatalf("append BillRelease on longCN failed %d: %+v", st, body)
	}
	if st, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": longMixed, "bill_no": "V22-K5-M2-APP", "amount": "12.00", "target": ackSrv.URL,
	}); st != http.StatusOK {
		t.Fatalf("append BillRelease on longMixed failed %d: %+v", st, body)
	}
	for _, tc := range []struct {
		billNo     string
		wantSuffix string
		wantPrefix string
	}{
		{"V22-K5-B1", "-第1期", "计计"},
		{"V22-K5-B2", "-第2期", "计计"},
		{"V22-K5-B3-APP", "-第3期", "计计"},
		{"V22-K5-M1", "-第1期", "年年"},
		{"V22-K5-M2-APP", "-第2期", "年年"},
	} {
		qb := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
			"req_seq_id": "V22-Q-" + tc.billNo, "req_date": "20261119", "bill_no": tc.billNo,
		}, nil, false)
		verifyKACSignedResponse(t, app, qb)
		bn := stringValue(qb.Data["bill_name"])
		if !utf8.ValidString(bn) || utf8.RuneCountInString(bn) > 30 || !strings.HasSuffix(bn, tc.wantSuffix) || !strings.HasPrefix(bn, tc.wantPrefix) {
			t.Fatalf("bill_name invalid for %s: %q (runes=%d)", tc.billNo, bn, utf8.RuneCountInString(bn))
		}
	}

	// 3. size == 8-char zero-padded string matching detail count across empty (0), single (1), multi (3, 12) on BOTH subscription/query and multiperiod/query
	twelveBills := make([]string, 12)
	for i := 0; i < 12; i++ {
		twelveBills[i] = fmt.Sprintf("V22-K5-TW-%02d", i+1)
	}
	openSub("V22-K5-ONE", "V22-MP-ONE", "单期合同", "V22-K5-ONE-B1")
	openSub("V22-K5-TWELVE", "V22-MP-TWELVE", "十二期合同", strings.Join(twelveBills, ";"))
	openSub("V22-K5-ZERO", "V22-MP-ZERO", "空明细边界", "V22-K5-ZERO-B1")
	// Exercise empty-list branch directly on V22-MP-ZERO
	app.mu.Lock()
	app.subscriptions["V22-MP-ZERO"].BillNos = nil
	app.mu.Unlock()

	for _, tc := range []struct {
		openSeq  string
		mpNo     string
		wantSize string
		wantCnt  int
		wantName string
	}{
		{"V22-K5-ZERO", "V22-MP-ZERO", "00000000", 0, "空明细边界"},
		{"V22-K5-ONE", "V22-MP-ONE", "00000001", 1, "单期合同"},
		{"V22-K5-CN", longCN, "00000003", 3, longContractName30},
		{"V22-K5-MIX", longMixed, "00000002", 2, longContractName50},
		{"V22-K5-TWELVE", "V22-MP-TWELVE", "00000012", 12, "十二期合同"},
	} {
		sq := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/query", map[string]any{
			"req_seq_id": "V22-SQ-" + tc.openSeq, "req_date": "20261119", "org_req_seq_id": tc.openSeq,
		}, nil, false)
		verifyKACSignedResponse(t, app, sq)
		mq := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
			"req_seq_id": "V22-MQ-" + tc.openSeq, "req_date": "20261119", "multi_period_no": tc.mpNo,
		}, nil, false)
		verifyKACSignedResponse(t, app, mq)
		for label, data := range map[string]map[string]any{"subscription/query": sq.Data, "multiperiod/query": mq.Data} {
			gotSize := stringValue(data["size"])
			details, _ := data["multi_period_info_details"].([]any)
			if gotSize != tc.wantSize || len(gotSize) != 8 || len(details) != tc.wantCnt {
				t.Fatalf("%s (%s) size=%q (len=%d) details=%d, want %q/%d", label, tc.openSeq, gotSize, len(gotSize), len(details), tc.wantSize, tc.wantCnt)
			}
			if stringValue(data["multi_period_name"]) != tc.wantName {
				t.Fatalf("%s (%s) multi_period_name mutated: got=%q want=%q", label, tc.openSeq, data["multi_period_name"], tc.wantName)
			}
		}
	}
}

func TestV22_6_ReconciliationFailedTerminalImmutableAndConcurrent(t *testing.T) {
	app := newTestApp(t)
	baseTime := time.Date(2026, 11, 19, 3, 56, 41, 0, time.UTC)
	app.mu.Lock()
	app.nowFn = func() time.Time { return baseTime }
	app.mu.Unlock()
	srv := httptest.NewServer(app.controlHandler())
	defer srv.Close()
	app.controlBaseURL = srv.URL
	gw := app.gatewayHandler()

	day := "20261119"
	merchantFail := "6666000100000001"
	merchantOK := "6666000100000002"

	// 1. Failed SETTLE_FUND_BILL: FP -> F (captures TaskEndTime once) -> +600s repeat + 8 concurrent queries stay immutable
	fq1 := postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V22-RF-1", "huifu_id": merchantFail, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	}, map[string]string{"jpt-x-sandbox-scenario": "RECON_FAILED"})
	assertDataCode(t, app, fq1, "00000000")
	t1, _ := firstMapElement(fq1.Data["task_details"])
	if stringValue(t1["task_stat"]) != "FP" || stringValue(t1["task_end_time"]) != "" {
		t.Fatalf("query #1 expected FP without task_end_time: %+v", t1)
	}

	app.advanceClock(5 * time.Second)
	fq2 := postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V22-RF-2", "huifu_id": merchantFail, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	}, map[string]string{"jpt-x-sandbox-scenario": "RECON_FAILED"})
	assertDataCode(t, app, fq2, "00000000")
	t2, _ := firstMapElement(fq2.Data["task_details"])
	fileID := stringValue(t2["file_id"])
	startTime := stringValue(t2["task_start_time"])
	endTime := stringValue(t2["task_end_time"])
	if stringValue(t2["task_stat"]) != "F" || fileID == "" || startTime == "" || endTime == "" {
		t.Fatalf("query #2 expected F with task_end_time: %+v", t2)
	}
	if _, hasFiles := fq2.Data["file_details"]; hasFiles {
		t.Fatalf("failed reconciliation must not include file_details")
	}

	// Advance 600s and issue sequential + 8 concurrent queries
	app.advanceClock(600 * time.Second)
	var wg sync.WaitGroup
	errs := make(chan error, 9)
	checkFailQuery := func(seq string) {
		res := postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": merchantFail, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
		}, map[string]string{"jpt-x-sandbox-scenario": "RECON_FAILED"})
		if stringValue(res.Data["resp_code"]) != "00000000" {
			errs <- fmt.Errorf("%s resp_code=%v", seq, res.Data["resp_code"])
			return
		}
		td, _ := firstMapElement(res.Data["task_details"])
		if stringValue(td["task_stat"]) != "F" ||
			stringValue(td["file_id"]) != fileID ||
			stringValue(td["task_start_time"]) != startTime ||
			stringValue(td["task_end_time"]) != endTime {
			errs <- fmt.Errorf("%s drifted: got=%+v want id=%s start=%s end=%s", seq, td, fileID, startTime, endTime)
			return
		}
		if _, hasFiles := res.Data["file_details"]; hasFiles {
			errs <- fmt.Errorf("%s unexpectedly returned file_details", seq)
			return
		}
	}
	checkFailQuery("V22-RF-3")
	for i := 0; i < 8; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			checkFailQuery(fmt.Sprintf("V22-RF-CONC-%d", i))
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	dlFail, err := http.Get(srv.URL + "/__download/reconciliation/" + fileID)
	if err != nil {
		t.Fatal(err)
	}
	_ = dlFail.Body.Close()
	if dlFail.StatusCode != http.StatusConflict {
		t.Fatalf("failed task download expected 409, got %d", dlFail.StatusCode)
	}

	// 2. Success control (normal XLSX & empty XLSX) + 600s stability + 403/410 + explicit r4 CSV
	postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V22-RS-1", "huifu_id": merchantOK, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	})
	sq2 := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V22-RS-2", "huifu_id": merchantOK, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	})
	st2, _ := firstMapElement(sq2.Data["task_details"])
	sf2, _ := firstMapElement(sq2.Data["file_details"])
	app.advanceClock(600 * time.Second)
	sq3 := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V22-RS-3", "huifu_id": merchantOK, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	})
	st3, _ := firstMapElement(sq3.Data["task_details"])
	if stringValue(st2["task_stat"]) != "S" || stringValue(st3["task_stat"]) != "S" ||
		stringValue(st2["task_end_time"]) != stringValue(st3["task_end_time"]) {
		t.Fatalf("success control task_end_time drifted: t2=%+v t3=%+v", st2, st3)
	}
	respOK, err := http.Get(stringValue(sf2["download_url"]))
	if err != nil {
		t.Fatal(err)
	}
	zipBytes, _ := io.ReadAll(respOK.Body)
	_ = respOK.Body.Close()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != day+"_"+merchantOK+"_settlefund.xlsx" {
		t.Fatalf("normal XLSX zip invalid: err=%v", err)
	}
	rc, _ := zr.File[0].Open()
	xlsxBytes, _ := io.ReadAll(rc)
	_ = rc.Close()
	sheet, rows := parseTestXLSX(t, xlsxBytes)
	if sheet != "settlefund" || len(rows) != 2 || rows[1][0] != merchantOK {
		t.Fatalf("normal XLSX rows mismatch: sheet=%q rows=%+v", sheet, rows)
	}
}

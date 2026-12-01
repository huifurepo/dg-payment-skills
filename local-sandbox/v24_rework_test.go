package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func TestV24_R01_SubscriptionBillEndDateCutoff(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	// Fixed UTC business clock so date comparisons are deterministic regardless of host TZ.
	var clockMu sync.Mutex
	curTime := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	app.mu.Lock()
	app.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	app.mu.Unlock()
	setDate := func(y int, m time.Month, d int) {
		clockMu.Lock()
		curTime = time.Date(y, m, d, 10, 0, 0, 0, time.UTC)
		clockMu.Unlock()
	}

	var recvMu sync.Mutex
	var dedNotifies []map[string]any
	var dedRawBodies []string
	var ackCount int
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.FormValue("resp_data")
		sign := r.FormValue("sign")
		if err := verifyRaw(raw, sign, app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte("bad_sig"))
			return
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		recvMu.Lock()
		if stringValue(payload["msg_type"]) == subNotifyMsgDeduction {
			dedNotifies = append(dedNotifies, payload)
			dedRawBodies = append(dedRawBodies, raw)
		}
		ackCount++
		recvMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(payload["req_seq_id"])))
	}))
	defer receiver.Close()
	if _, err := app.setRuntimeSubscriptionNotifyTarget(receiver.URL); err != nil {
		t.Fatal(err)
	}

	openBindAndSMS := func(openSeq, reqDate, billNos string) string {
		rOpen := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id": openSeq, "req_date": reqDate, "project_no": "PJ-V24-R01", "template_id": "TPL-V24-R01",
			"bill_nos": billNos, "card_name": "测试甲",
			"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
			"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
			"bank_id":       "ICBC",
		}, nil, false)
		if stringValue(rOpen.Data["resp_code"]) != "00000000" {
			t.Fatalf("open %s failed: %+v", openSeq, rOpen.Data)
		}
		mpNo := stringValue(rOpen.Data["multi_period_no"])
		if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": mpNo}); c != 200 {
			t.Fatalf("bind %s failed: %d %+v", mpNo, c, body)
		}
		for _, bno := range strings.Split(billNos, ";") {
			sms := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
				"req_seq_id": "SMS-" + bno, "req_date": reqDate, "bill_no": bno,
				"send_time": reqDate + "100000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
				"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
			}, nil, false)
			if stringValue(sms.Data["resp_code"]) != "00000000" {
				t.Fatalf("sms %s failed: %+v", bno, sms.Data)
			}
		}
		return mpNo
	}

	// Contract A opened 2026-11-19: B1 release=20261119, due=20261124, end=20261214.
	mpA := openBindAndSMS("V24-R01-OPEN-A", "20261119", "V24-A-B1;V24-A-B2")
	// Read bill_end_date from signed multiperiod query.
	qMP := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id": "V24-QMP-A", "req_date": "20261119", "multi_period_no": mpA,
	}, nil, false)
	if stringValue(qMP.Data["resp_code"]) != "00000000" {
		t.Fatalf("multiperiod query failed: %+v", qMP.Data)
	}
	billsArr, ok := qMP.Data["multi_period_info_details"].([]any)
	if !ok || len(billsArr) < 1 {
		t.Fatalf("missing multi_period_info_details: %+v", qMP.Data)
	}
	b1Info := billsArr[0].(map[string]any)
	b1End := stringValue(b1Info["bill_end_date"])
	if b1End != "20261214" {
		t.Fatalf("want V24-A-B1 bill_end_date=20261214, got %q", b1End)
	}

	// Contract B opened on 2026-12-01 (still valid on 2026-12-15; end=20261226) as same-day valid control.
	setDate(2026, 12, 1)
	_ = openBindAndSMS("V24-R01-OPEN-B", "20261201", "V24-B-B1")

	// Contract C opened 2026-11-19 solely to test inclusive cutoff day (2026-12-14) new deductions.
	setDate(2026, 11, 19)
	_ = openBindAndSMS("V24-R01-OPEN-C", "20261119", "V24-C-B1")

	// 11-24: deduct 1.00 on V24-A-B1 -> PORTION_CHARGE 1.00/9.00.
	setDate(2026, 11, 24)
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B1", "amount": "1.00",
		"req_seq_id": "V24-DED-A1", "sys_seq_id": "V24-SYS-A1", "hf_seq_id": "V24-HF-A1",
	}); c != 200 {
		t.Fatalf("initial partial deduction failed: %d %+v", c, body)
	}
	qA1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V24-QB-A1", "req_date": "20261124", "bill_no": "V24-A-B1",
	}, nil, false)
	chargeEndBefore := stringValue(qA1.Data["charge_end_date"])
	if stringValue(qA1.Data["charge_amt"]) != "1.00" || stringValue(qA1.Data["wait_charge_amt"]) != "9.00" || chargeEndBefore == "" {
		t.Fatalf("unexpected V24-A-B1 state after 1.00: %+v", qA1.Data)
	}

	// 12-14 (exact bill_end_date, inclusive): new partial and remaining deduction on V24-C-B1 MUST succeed!
	setDate(2026, 12, 14)
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-C-B1", "amount": "3.00", "req_seq_id": "V24-DED-C1",
	}); c != 200 {
		t.Fatalf("partial deduction on exact bill_end_date 20261214 must succeed: %d %+v", c, body)
	}
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-C-B1", "amount": "7.00", "req_seq_id": "V24-DED-C2",
	}); c != 200 {
		t.Fatalf("remaining deduction on exact bill_end_date 20261214 must succeed: %d %+v", c, body)
	}
	qC := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V24-QB-C", "req_date": "20261214", "bill_no": "V24-C-B1",
	}, nil, false)
	if stringValue(qC.Data["status"]) != "ALREADY_CHARGE" || stringValue(qC.Data["charge_amt"]) != "10.00" {
		t.Fatalf("V24-C-B1 should be ALREADY_CHARGE on cutoff day: %+v", qC.Data)
	}

	// 12-15 (day AFTER bill_end_date 20261214):
	setDate(2026, 12, 15)
	countSubEvents := func(billNo string) int {
		app.mu.Lock()
		defer app.mu.Unlock()
		n := 0
		for _, ev := range app.events {
			if ev.Type == "subscription.deduction" && ev.EntityID == billNo {
				n++
			}
		}
		return n
	}
	evBefore := countSubEvents("V24-A-B1")
	recvMu.Lock()
	notifiesBefore := len(dedNotifies)
	recvMu.Unlock()

	// (a) Replay old successful deduction V24-DED-A1 cross-day MUST succeed with identical payload and no new accounting.
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B1", "amount": "1.00",
		"req_seq_id": "V24-DED-A1", "sys_seq_id": "V24-SYS-A1", "hf_seq_id": "V24-HF-A1", "duplicate": true,
	}); c != 200 {
		t.Fatalf("cross-day replay of old S deduction must succeed: %d %+v", c, body)
	}
	recvMu.Lock()
	if len(dedNotifies) != notifiesBefore+1 {
		recvMu.Unlock()
		t.Fatalf("replay should deliver 1 notification, before=%d after=%d", notifiesBefore, len(dedNotifies))
	}
	if dedRawBodies[0] != dedRawBodies[len(dedRawBodies)-1] {
		recvMu.Unlock()
		t.Fatalf("replayed notification payload drifted: first=%s replay=%s", dedRawBodies[0], dedRawBodies[len(dedRawBodies)-1])
	}
	notifiesAfterReplay := len(dedNotifies)
	recvMu.Unlock()
	if countSubEvents("V24-A-B1") != evBefore {
		t.Fatalf("replay must not create a new deduction event")
	}

	// (b) Conflicts on existing seq V24-DED-A1 (amount / bill / pay_status) MUST fail 400.
	for _, conf := range []map[string]any{
		{"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B1", "amount": "2.00", "req_seq_id": "V24-DED-A1"},
		{"msg_type": "AutomaticDeduction", "bill_no": "V24-B-B1", "amount": "1.00", "req_seq_id": "V24-DED-A1"},
		{"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B1", "amount": "1.00", "req_seq_id": "V24-DED-A1", "pay_status": "F"},
	} {
		if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", conf); c != 400 {
			t.Fatalf("conflict %+v expected 400, got %d %+v", conf, c, body)
		}
	}

	// (c) NEW ordinary S deductions (full remaining 9.00 and partial 0.01) on V24-A-B1 MUST fail 400 with ZERO side effects!
	for _, amt := range []string{"9.00", "0.01"} {
		if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B1", "amount": amt,
			"req_seq_id": "V24-LATE-SEQ", "sys_seq_id": "V24-LATE-SYS", "hf_seq_id": "V24-LATE-HF",
		}); c != 400 {
			t.Fatalf("new S deduction amt=%s after bill_end_date must fail 400, got %d %+v", amt, c, body)
		}
	}
	qA2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V24-QB-A2", "req_date": "20261215", "bill_no": "V24-A-B1",
	}, nil, false)
	if stringValue(qA2.Data["status"]) != "PORTION_CHARGE" ||
		stringValue(qA2.Data["charge_amt"]) != "1.00" ||
		stringValue(qA2.Data["wait_charge_amt"]) != "9.00" ||
		stringValue(qA2.Data["charge_end_date"]) != chargeEndBefore {
		t.Fatalf("rejected post-end-date deduction mutated V24-A-B1: %+v", qA2.Data)
	}
	if countSubEvents("V24-A-B1") != evBefore {
		t.Fatalf("rejected post-end-date deduction added event")
	}
	recvMu.Lock()
	if len(dedNotifies) != notifiesAfterReplay {
		recvMu.Unlock()
		t.Fatalf("rejected post-end-date deduction triggered notification")
	}
	recvMu.Unlock()

	// (d) Zero sequence occupation: exact same rejected req/sys/hf seq IDs succeed on still-valid V24-B-B1 on 2026-12-15!
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-B-B1", "amount": "5.00",
		"req_seq_id": "V24-LATE-SEQ", "sys_seq_id": "V24-LATE-SYS", "hf_seq_id": "V24-LATE-HF",
	}); c != 200 {
		t.Fatalf("reusing rejected seq IDs on still-valid bill V24-B-B1 must succeed 200, got %d %+v", c, body)
	}

	// (e) Explicit pay_status=F after bill_end_date allowed, does not change charged amount, and same-seq S conflicts 400.
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B1", "amount": "9.00",
		"pay_status": "F", "req_seq_id": "V24-LATE-FAIL",
	}); c != 200 {
		t.Fatalf("explicit F deduction after bill_end_date should succeed 200, got %d %+v", c, body)
	}
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B1", "amount": "9.00",
		"pay_status": "S", "req_seq_id": "V24-LATE-FAIL",
	}); c != 400 {
		t.Fatalf("changing explicit F seq to S must conflict 400, got %d %+v", c, body)
	}

	// (f) Appended bill via BillRelease also enforces its own bill_end_date (idx=2 -> rel=20270119, end=20270213).
	setDate(2027, 1, 19)
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mpA, "bill_no": "V24-A-B3", "amount": "12.00",
	}); c != 200 {
		t.Fatalf("append BillRelease V24-A-B3 failed: %d %+v", c, body)
	}
	smsB3 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "SMS-V24-A-B3", "req_date": "20270119", "bill_no": "V24-A-B3",
		"send_time": "20270119100000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	if stringValue(smsB3.Data["resp_code"]) != "00000000" {
		t.Fatalf("sms V24-A-B3 failed: %+v", smsB3.Data)
	}
	// On appended bill's exact bill_end_date (2027-02-13): partial 2.00 succeeds.
	setDate(2027, 2, 13)
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B3", "amount": "2.00", "req_seq_id": "V24-B3-ONEND",
	}); c != 200 {
		t.Fatalf("appended bill deduction on bill_end_date 20270213 must succeed: %d %+v", c, body)
	}
	// Next day (2027-02-14): new deduction MUST fail 400!
	setDate(2027, 2, 14)
	if c, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V24-A-B3", "amount": "10.00", "req_seq_id": "V24-B3-PAST",
	}); c != 400 {
		t.Fatalf("appended bill deduction after bill_end_date 20270214 must fail 400, got %d %+v", c, body)
	}
}

func TestV24_R02_OrderUniqueInvokeAndQRCode(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	mA := "6666000100000001"
	mB := "6666000100000002"
	d1 := "20261119"
	d2 := "20261120"

	extractConsumed := func(tradeType string, data map[string]any) string {
		t.Helper()
		switch tradeType {
		case "A_JSAPI":
			pi, err := parseJSONStringObject(stringValue(data["pay_info"]))
			if err != nil {
				t.Fatalf("%s pay_info JSON parse error: %v", tradeType, err)
			}
			v := stringValue(pi["tradeNO"])
			if v == "" {
				t.Fatalf("%s empty tradeNO: %+v", tradeType, pi)
			}
			return v
		case "T_JSAPI", "T_MINIAPP", "T_APP":
			pi, err := parseJSONStringObject(stringValue(data["pay_info"]))
			if err != nil {
				t.Fatalf("%s pay_info JSON parse error: %v", tradeType, err)
			}
			pkg := stringValue(pi["package"])
			if !strings.HasPrefix(pkg, "prepay_id=") || len(pkg) <= len("prepay_id=") {
				t.Fatalf("%s invalid package: %+v", tradeType, pi)
			}
			return pkg
		case "A_NATIVE", "U_NATIVE":
			qr := stringValue(data["qr_code"])
			if qr == "" {
				t.Fatalf("%s empty qr_code: %+v", tradeType, data)
			}
			return qr
		case "U_JSAPI":
			u := stringValue(data["pay_info"])
			if !strings.HasPrefix(u, "https://") {
				t.Fatalf("U_JSAPI invalid pay_info URL: %q", u)
			}
			return u
		default:
			t.Fatalf("unexpected tradeType %s", tradeType)
			return ""
		}
	}

	cases := []struct {
		tradeType string
		me        string
	}{
		{"A_JSAPI", `{"buyer_id":"2088000000000100"}`},
		{"T_JSAPI", `{"sub_appid":"wx-shared-app","sub_openid":"sub-open-shared"}`},
		{"T_MINIAPP", `{"sub_appid":"wx-shared-app","sub_openid":"sub-open-shared"}`},
		{"T_APP", `{"sub_appid":"wx-shared-app"}`},
		{"A_NATIVE", ""},
		{"U_NATIVE", ""},
		{"U_JSAPI", `{"qr_code":"https://local.invalid/up","customer_ip":"127.0.0.1"}`},
	}

	for _, tc := range cases {
		seq := "V24-R02-SAME-" + tc.tradeType
		makeReq := func(huifuID, reqDate, amt string) map[string]any {
			req := map[string]any{
				"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": seq,
				"trade_type": tc.tradeType, "trans_amt": amt, "goods_desc": "r02 " + tc.tradeType,
			}
			if tc.me != "" {
				req["method_expand"] = tc.me
			}
			return req
		}

		// Equal-amount triplet: (mA, d1), (mB, d1), (mA, d2) with identical seq/app/user/amount.
		r1 := postGateway(t, app, gw, "/v4/trade/payment/create", makeReq(mA, d1, "1.00"))
		assertDataCode(t, app, r1, "00000100")
		r2 := postGateway(t, app, gw, "/v4/trade/payment/create", makeReq(mB, d1, "1.00"))
		assertDataCode(t, app, r2, "00000100")
		r3 := postGateway(t, app, gw, "/v4/trade/payment/create", makeReq(mA, d2, "1.00"))
		assertDataCode(t, app, r3, "00000100")

		// Concurrent & repeated replay of r1 must keep hf_seq_id & consumed value stable.
		v1 := extractConsumed(tc.tradeType, r1.Data)
		hf1 := stringValue(r1.Data["hf_seq_id"])
		var wg sync.WaitGroup
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rep := postGateway(t, app, gw, "/v4/trade/payment/create", makeReq(mA, d1, "1.00"))
				assertDataCode(t, app, rep, "00000000")
				if stringValue(rep.Data["hf_seq_id"]) != hf1 || extractConsumed(tc.tradeType, rep.Data) != v1 {
					t.Errorf("%s replay drifted: got hf=%s val=%s, want hf=%s val=%s", tc.tradeType, rep.Data["hf_seq_id"], extractConsumed(tc.tradeType, rep.Data), hf1, v1)
				}
			}()
		}
		wg.Wait()

		// Changed amount on same original order MUST conflict LS000006.
		conf := postGateway(t, app, gw, "/v4/trade/payment/create", makeReq(mA, d1, "2.00"))
		assertDataCode(t, app, conf, "LS000006")

		v2 := extractConsumed(tc.tradeType, r2.Data)
		v3 := extractConsumed(tc.tradeType, r3.Data)
		if v1 == v2 || v1 == v3 || v2 == v3 {
			t.Fatalf("%s equal-amount orders collided: v1=%q v2=%q v3=%q", tc.tradeType, v1, v2, v3)
		}
		hf2, hf3 := stringValue(r2.Data["hf_seq_id"]), stringValue(r3.Data["hf_seq_id"])
		if hf1 == hf2 || hf1 == hf3 || hf2 == hf3 {
			t.Fatalf("%s hf_seq_id collided: %q %q %q", tc.tradeType, hf1, hf2, hf3)
		}

		// Signed query by hf_seq_id verifies merchant, date, and amount for each order.
		for _, chk := range []struct{ h, d, hf string }{{mA, d1, hf1}, {mB, d1, hf2}, {mA, d2, hf3}} {
			q := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": chk.h, "hf_seq_id": chk.hf,
			})
			assertDataCode(t, app, q, "00000000")
			if stringValue(q.Data["huifu_id"]) != chk.h || stringValue(q.Data["req_date"]) != chk.d || stringValue(q.Data["trans_amt"]) != "1.00" {
				t.Fatalf("%s query mismatch for %+v: %+v", tc.tradeType, chk, q.Data)
			}
		}
	}

	// Explicit r4 compat control preserves historical req_seq_id-based projection.
	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	r4GW := r4App.gatewayHandler()
	r4Ali := postGateway(t, r4App, r4GW, "/v4/trade/payment/create", map[string]any{
		"huifu_id": mA, "req_date": d1, "req_seq_id": "R4-SHARED", "trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "r4",
	})
	if got := extractConsumed("A_JSAPI", r4Ali.Data); got != "ALIPAY-TRADE-LOCAL-R4-SHARED" {
		t.Fatalf("r4 A_JSAPI tradeNO=%q, want legacy prefix", got)
	}
	r4Wx := postGateway(t, r4App, r4GW, "/v4/trade/payment/create", map[string]any{
		"huifu_id": mA, "req_date": d1, "req_seq_id": "R4-WX", "trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "r4",
	})
	if got := extractConsumed("T_JSAPI", r4Wx.Data); got != "prepay_id=wx-prepay-local-R4-WX" {
		t.Fatalf("r4 T_JSAPI package=%q, want legacy prefix", got)
	}
	r4Nat := postGateway(t, r4App, r4GW, "/v4/trade/payment/create", map[string]any{
		"huifu_id": mA, "req_date": d1, "req_seq_id": "R4-NAT", "trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "r4",
	})
	if got := extractConsumed("A_NATIVE", r4Nat.Data); got != "https://local-sandbox.invalid/pay/R4-NAT" {
		t.Fatalf("r4 A_NATIVE qr_code=%q, want legacy req_seq_id url", got)
	}
}

func TestV24_R03_HostingChannelStrictConsumer(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	type expectedOrder struct {
		huifuID      string
		preOrderID   string
		channelKey   string // "wx_response" or "dy_response"
		notifyObject bool   // true only for type1 wx_response
		wantTrans    string
		wantAttach   string
		wantSubApp   string
		wantSubOpen  string
	}
	var expMu sync.Mutex
	expectedByKey := map[string]expectedOrder{}
	receivedCounts := map[string]int{}
	keyOf := func(huifuID, seq string) string { return huifuID + "|" + seq }

	validateChannelObj := func(obj map[string]any, exp expectedOrder) error {
		openid := stringValue(obj["openid"])
		bankType := stringValue(obj["bank_type"])
		if openid == "" || utf8.RuneCountInString(openid) > 128 {
			return fmt.Errorf("invalid openid %q", openid)
		}
		if bankType == "" || utf8.RuneCountInString(bankType) > 16 {
			return fmt.Errorf("invalid bank_type %q", bankType)
		}
		if exp.wantAttach != "" && stringValue(obj["attach"]) != exp.wantAttach {
			return fmt.Errorf("attach=%q want %q", obj["attach"], exp.wantAttach)
		}
		if exp.wantSubApp != "" && stringValue(obj["sub_appid"]) != exp.wantSubApp {
			return fmt.Errorf("sub_appid=%q want %q", obj["sub_appid"], exp.wantSubApp)
		}
		if exp.wantSubOpen != "" {
			if stringValue(obj["sub_openid"]) != exp.wantSubOpen {
				return fmt.Errorf("sub_openid=%q want %q", obj["sub_openid"], exp.wantSubOpen)
			}
			if openid == exp.wantSubOpen {
				return fmt.Errorf("openid must not be forced equal to sub_openid")
			}
		}
		return nil
	}

	// Strict merchant notify receiver: verifies RSA signature, exact carrier type, openid/bank_type/attach/sub_appid,
	// returns 422 on any contract mismatch and 200 RECV_ORD_ID_<req_seq_id> only when valid!
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.FormValue("resp_data")
		sign := r.FormValue("sign")
		if err := verifyRaw(raw, sign, app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		k := keyOf(stringValue(payload["huifu_id"]), stringValue(payload["req_seq_id"]))
		expMu.Lock()
		exp, ok := expectedByKey[k]
		expMu.Unlock()
		if !ok || stringValue(payload["pre_order_id"]) != exp.preOrderID || stringValue(payload["trans_type"]) != exp.wantTrans {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("order_mismatch"))
			return
		}
		rawCh, exists := payload[exp.channelKey]
		if !exists {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("missing_channel"))
			return
		}
		var chObj map[string]any
		if exp.notifyObject {
			m, isObj := rawCh.(map[string]any)
			if !isObj {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("expected_object"))
				return
			}
			chObj = m
		} else {
			s, isStr := rawCh.(string)
			if !isStr {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("expected_string"))
				return
			}
			m, err := parseJSONStringObject(s)
			if err != nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("bad_json_string"))
				return
			}
			chObj = m
		}
		if err := validateChannelObj(chObj, exp); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(err.Error()))
			return
		}
		expMu.Lock()
		receivedCounts[k]++
		expMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(payload["req_seq_id"])))
	}))
	defer receiver.Close()

	mA := "6666000100000001"
	mB := "6666000100000002"
	day := "20261119"

	// Create two interleaved pairs with same day + same req_seq_id across two merchants:
	// Pair 1 (HOST-SAME-1): mA = type1 T_JSAPI (wx_data with attach="业务+%2B/A"), mB = type1 Y_H5 (dy_data with sub_appid="DY-H5-B")
	// Pair 2 (HOST-SAME-2): mA = type4 Y_APP (sub_appid="DY-APP-A"), mB = type4 Y_H5 (sub_appid="DY-H5-B2")
	// Plus type3 T_MINIAPP (with wx_data attach="WX-MINI-B" & without wx_data).
	type orderSpec struct {
		huifuID      string
		seq          string
		req          map[string]any
		channelKey   string
		notifyObject bool
		wantTrans    string
		wantAttach   string
		wantSubApp   string
		wantSubOpen  string
	}
	specs := []orderSpec{
		{
			huifuID: mA, seq: "HOST-SAME-1", channelKey: "wx_response", notifyObject: true, wantTrans: "T_JSAPI",
			wantAttach: "业务+%2B/A", wantSubApp: "wx-t1-app-A", wantSubOpen: "wx-t1-subopen-A",
			req: map[string]any{
				"req_date": day, "req_seq_id": "HOST-SAME-1", "huifu_id": mA,
				"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "t1 wx",
				"trans_type":   "T_JSAPI",
				"hosting_data": `{"project_id":"PJ1","project_title":"T1WX","request_type":"M"}`,
				"wx_data":      `{"sub_appid":"wx-t1-app-A","sub_openid":"wx-t1-subopen-A","attach":"业务+%2B/A"}`,
				"notify_url":   receiver.URL,
			},
		},
		{
			huifuID: mB, seq: "HOST-SAME-1", channelKey: "dy_response", notifyObject: false, wantTrans: "Y_H5",
			wantSubApp: "DY-H5-B",
			req: map[string]any{
				"req_date": day, "req_seq_id": "HOST-SAME-1", "huifu_id": mB,
				"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "t1 dy",
				"trans_type":   "Y_H5",
				"hosting_data": `{"project_id":"PJ2","project_title":"T1DY","request_type":"M"}`,
				"dy_data":      `{"sub_appid":"DY-H5-B","busi_scene":"H5","scene_info":{"payer_client_ip":"127.0.0.1"},"h5_info":{"type":"Wap"}}`,
				"notify_url":   receiver.URL,
			},
		},
		{
			huifuID: mA, seq: "HOST-SAME-2", channelKey: "dy_response", notifyObject: false, wantTrans: "Y_APP",
			wantSubApp: "DY-APP-A",
			req: map[string]any{
				"req_date": day, "req_seq_id": "HOST-SAME-2", "huifu_id": mA,
				"pre_order_type": "4", "trans_amt": "8.00", "goods_desc": "t4 app",
				"dy_data":    `{"sub_appid":"DY-APP-A","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"}}`,
				"notify_url": receiver.URL,
			},
		},
		{
			huifuID: mB, seq: "HOST-SAME-2", channelKey: "dy_response", notifyObject: false, wantTrans: "Y_H5",
			wantSubApp: "DY-H5-B2",
			req: map[string]any{
				"req_date": day, "req_seq_id": "HOST-SAME-2", "huifu_id": mB,
				"pre_order_type": "4", "trans_amt": "8.00", "goods_desc": "t4 h5",
				"dy_data":    `{"sub_appid":"DY-H5-B2","busi_scene":"H5","scene_info":{"payer_client_ip":"::1"},"h5_info":{"type":"Wap"}}`,
				"notify_url": receiver.URL,
			},
		},
		{
			huifuID: mA, seq: "HOST-T3-RICH", channelKey: "wx_response", notifyObject: false, wantTrans: "T_MINIAPP",
			wantAttach: "MINI-ATTACH-B", wantSubApp: "wx-mini-app-A", wantSubOpen: "wx-mini-subopen-A",
			req: map[string]any{
				"req_date": day, "req_seq_id": "HOST-T3-RICH", "huifu_id": mA,
				"pre_order_type": "3", "trans_amt": "6.00", "goods_desc": "t3 wx rich",
				"miniapp_data": `{"need_scheme":"N"}`,
				"wx_data":      `{"sub_appid":"wx-mini-app-A","sub_openid":"wx-mini-subopen-A","attach":"MINI-ATTACH-B"}`,
				"notify_url":   receiver.URL,
			},
		},
		{
			huifuID: mB, seq: "HOST-T3-BARE", channelKey: "wx_response", notifyObject: false, wantTrans: "T_MINIAPP",
			req: map[string]any{
				"req_date": day, "req_seq_id": "HOST-T3-BARE", "huifu_id": mB,
				"pre_order_type": "3", "trans_amt": "5.00", "goods_desc": "t3 wx bare",
				"miniapp_data": `{"need_scheme":"N"}`,
				"notify_url":   receiver.URL,
			},
		},
	}

	// Create all orders first so same-day same-seq pairs coexist before confirmation.
	preIDs := make([]string, len(specs))
	for i, sp := range specs {
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", sp.req)
		assertDataCode(t, app, pre, "00000000")
		preIDs[i] = stringValue(pre.Data["pre_order_id"])
		expMu.Lock()
		expectedByKey[keyOf(sp.huifuID, sp.seq)] = expectedOrder{
			huifuID: sp.huifuID, preOrderID: preIDs[i], channelKey: sp.channelKey,
			notifyObject: sp.notifyObject, wantTrans: sp.wantTrans,
			wantAttach: sp.wantAttach, wantSubApp: sp.wantSubApp, wantSubOpen: sp.wantSubOpen,
		}
		expMu.Unlock()
	}

	// Interleaving check: confirm specs[0] (mA HOST-SAME-1), verify specs[1] (mB HOST-SAME-1) is still P.
	if c, body := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": preIDs[0]}); c != 200 || body["ok"] != true {
		t.Fatalf("confirm specs[0] failed: %d %+v", c, body)
	}
	qBStillP := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-B-P", "huifu_id": mB, "org_req_date": day, "org_req_seq_id": "HOST-SAME-1",
	})
	if stringValue(qBStillP.Data["trans_stat"]) != "P" {
		t.Fatalf("confirming mA must not confirm mB same-seq order: %+v", qBStillP.Data)
	}

	// Confirm remaining orders, verify ALL THREE EXITS (query compensation AND auto notify AND admin redelivery).
	for i := 1; i < len(specs); i++ {
		if c, body := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": preIDs[i]}); c != 200 || body["ok"] != true {
			t.Fatalf("confirm specs[%d] failed: %d %+v", i, c, body)
		}
	}

	for i, sp := range specs {
		// 1. Compensation query -> transitions to S and triggers auto notify.
		q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": fmt.Sprintf("Q-V24-R03-%d", i),
			"huifu_id": sp.huifuID, "org_req_date": day, "org_req_seq_id": sp.seq,
		})
		assertDataCode(t, app, q, "00000000")
		if stringValue(q.Data["trans_stat"]) != "S" || stringValue(q.Data["pay_type"]) != sp.wantTrans {
			t.Fatalf("spec %d query state/pay_type mismatch: %+v", i, q.Data)
		}
		// Query channel field MUST always be String(JSON Object).
		rawChStr, isStr := q.Data[sp.channelKey].(string)
		if !isStr || rawChStr == "" {
			t.Fatalf("spec %d query %s expected JSON string, got %T (%+v)", i, sp.channelKey, q.Data[sp.channelKey], q.Data[sp.channelKey])
		}
		qChObj, err := parseJSONStringObject(rawChStr)
		if err != nil {
			t.Fatalf("spec %d query %s invalid JSON: %v", i, sp.channelKey, err)
		}
		expMu.Lock()
		exp := expectedByKey[keyOf(sp.huifuID, sp.seq)]
		expMu.Unlock()
		if err := validateChannelObj(qChObj, exp); err != nil {
			t.Fatalf("spec %d query %s validation failed: %v (%+v)", i, sp.channelKey, err, qChObj)
		}

		// 2. Verify auto notify strictly ACKed by strict consumer.
		k := keyOf(sp.huifuID, sp.seq)
		expMu.Lock()
		gotAuto := receivedCounts[k]
		expMu.Unlock()
		if gotAuto != 1 {
			t.Fatalf("spec %d (%s) expected 1 strict auto notify ACK, got %d", i, k, gotAuto)
		}
	}

	// 3. Concurrent admin_delivery redelivery of all 6 orders -> each strictly ACKed a 2nd time!
	var wg sync.WaitGroup
	for i, sp := range specs {
		i, sp := i, sp
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, body := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
				"channel": "notify", "entity_type": "payment", "kind": "hosting",
				"huifu_id": sp.huifuID, "req_date": day, "req_seq_id": sp.seq, "outcome": "success",
			})
			if c != http.StatusOK || body["ok"] != true {
				t.Errorf("spec %d admin redelivery failed: %d %+v", i, c, body)
			}
		}()
	}
	wg.Wait()
	for i, sp := range specs {
		k := keyOf(sp.huifuID, sp.seq)
		expMu.Lock()
		gotTotal := receivedCounts[k]
		expMu.Unlock()
		if gotTotal != 2 {
			t.Fatalf("spec %d (%s) expected 2 strict ACKs (auto + redelivery), got %d", i, k, gotTotal)
		}
	}
}

func TestV24_R04_AggregationAlipayBuyerAdmission(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261119"

	// Negative cases: all MUST reject LS200007 without creating an order, then same seq corrected succeeds ONCE.
	negCases := []struct {
		name string
		me   any
		omit bool
	}{
		{"omitted", nil, true},
		{"null", nil, false},
		{"raw_object", map[string]any{"buyer_id": "2088000000000100"}, false},
		{"raw_array", []any{"2088000000000100"}, false},
		{"empty_obj", `{}`, false},
		{"wrapped_scene", `{"alipay":{"buyer_id":"2088000000000100"}}`, false},
		{"both_null", `{"buyer_id":null,"buyer_logon_id":null}`, false},
		{"both_blank", `{"buyer_id":"   ","buyer_logon_id":""}`, false},
		{"buyer_id_int", `{"buyer_id":2088000000000100}`, false},
		{"buyer_id_int_with_valid_logon", `{"buyer_id":123,"buyer_logon_id":"ok@example.invalid"}`, false},
		{"logon_bool_with_valid_id", `{"buyer_id":"2088000000000100","buyer_logon_id":true}`, false},
		{"buyer_id_over_28", fmt.Sprintf(`{"buyer_id":%q}`, strings.Repeat("2", 29)), false},
		{"logon_over_100", fmt.Sprintf(`{"buyer_logon_id":%q}`, strings.Repeat("a", 101)), false},
	}

	for i, tc := range negCases {
		seq := fmt.Sprintf("V24-R04-NEG-%02d", i)
		req := map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": seq,
			"trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": tc.name,
		}
		if !tc.omit {
			req["method_expand"] = tc.me
		}
		bad := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, bad, "LS200007")
		if stringValue(bad.Data["hf_seq_id"]) != "" {
			t.Fatalf("%s rejected response must not have hf_seq_id: %+v", tc.name, bad.Data)
		}
		qMiss := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": seq,
		})
		assertDataCode(t, app, qMiss, "LS000004")

		// Same seq corrected succeeds once, replays idempotently, and conflicts on payload change.
		req["method_expand"] = `{"buyer_id":"2088000000000100"}`
		okResp := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, okResp, "00000100")
		rep := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, rep, "00000000")
		if stringValue(rep.Data["hf_seq_id"]) != stringValue(okResp.Data["hf_seq_id"]) {
			t.Fatalf("%s replay hf_seq_id mismatch", tc.name)
		}
		req["method_expand"] = `{"buyer_id":"2088000000000101"}`
		conf := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, conf, "LS000006")
	}

	// Positive cases: buyer_id only (28 chars), buyer_logon_id only (100 chars), both together, null optional + valid other.
	posCases := []struct {
		seq string
		me  string
	}{
		{"V24-R04-POS-ID28", fmt.Sprintf(`{"buyer_id":%q}`, strings.Repeat("2", 28))},
		{"V24-R04-POS-LOG100", fmt.Sprintf(`{"buyer_logon_id":%q}`, strings.Repeat("a", 100))},
		{"V24-R04-POS-BOTH", `{"buyer_id":"2088000000000100","buyer_logon_id":"buyer@example.invalid"}`},
		{"V24-R04-POS-NULLID", `{"buyer_id":null,"buyer_logon_id":"buyer@example.invalid"}`},
		{"V24-R04-POS-NULLLOG", `{"buyer_id":"2088000000000100","buyer_logon_id":null}`},
	}
	for _, tc := range posCases {
		r := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq,
			"trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": tc.seq, "method_expand": tc.me,
		})
		assertDataCode(t, app, r, "00000100")
	}

	// Controls: A_NATIVE without buyer succeeds; A_MICROPAY still checks auth_code; r4 A_JSAPI without buyer preserved.
	nat := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V24-R04-ANAT",
		"trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "native",
	})
	assertDataCode(t, app, nat, "00000100")
	microBad := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V24-R04-AMICRO",
		"trade_type": "A_MICROPAY", "trans_amt": "1.00", "goods_desc": "micro", "method_expand": `{}`,
		"terminal_device_data": `{"device_ip":"192.0.2.11"}`,
	})
	assertDataCode(t, app, microBad, "LS200007")
	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	r4Ali := postGateway(t, r4App, r4App.gatewayHandler(), "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V24-R04-R4",
		"trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "r4",
	})
	assertDataCode(t, r4App, r4Ali, "00000100")
}

func TestV24_R05_HostingRoutingChannelNoPayScene(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261119"

	baseReq := func(ptype, seq string) map[string]any {
		m := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": h,
			"trans_amt": "1.00", "goods_desc": "route", "pre_order_type": ptype,
		}
		switch ptype {
		case "1":
			m["hosting_data"] = `{"project_id":"PJ","project_title":"T1"}`
		case "2":
			m["app_data"] = `{"app_schema":"local://cb"}`
		case "3":
			m["miniapp_data"] = `{"need_scheme":"N"}`
		case "4":
			m["dy_data"] = `{"sub_appid":"DY-APP","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"}}`
		}
		return m
	}

	for _, ptype := range []string{"1", "2", "3"} {
		// Positive combinations: both omitted, null channel + blank/null/valid scene, valid channel + valid scene.
		posCombos := []struct {
			name  string
			extra map[string]any
		}{
			{"omitted", map[string]any{}},
			{"null_both", map[string]any{"channel_no": nil, "pay_scene": nil}},
			{"null_ch_blank_ps", map[string]any{"channel_no": nil, "pay_scene": "  "}},
			{"scene_only_02", map[string]any{"pay_scene": "02"}},
			{"scene_only_01", map[string]any{"pay_scene": "01"}},
			{"pair_02", map[string]any{"channel_no": "10000001", "pay_scene": "02"}},
			{"pair_max32", map[string]any{"channel_no": strings.Repeat("1", 32), "pay_scene": "01"}},
		}
		for i, pc := range posCombos {
			seq := fmt.Sprintf("V24-R05-T%s-POS-%d", ptype, i)
			req := baseReq(ptype, seq)
			for k, v := range pc.extra {
				req[k] = v
			}
			r := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
			assertDataCode(t, app, r, "00000000")
		}

		// Negative combinations: reject LS200009, query LS000004, same seq corrected succeeds ONCE.
		negCombos := []struct {
			name  string
			extra map[string]any
		}{
			{"ch_no_scene", map[string]any{"channel_no": "10000001"}},
			{"ch_null_scene", map[string]any{"channel_no": "10000001", "pay_scene": nil}},
			{"ch_empty_scene", map[string]any{"channel_no": "10000001", "pay_scene": ""}},
			{"ch_blank_scene", map[string]any{"channel_no": "10000001", "pay_scene": "  "}},
			{"ch_int_scene", map[string]any{"channel_no": "10000001", "pay_scene": 2}},
			{"ch_bool_scene", map[string]any{"channel_no": "10000001", "pay_scene": true}},
			{"ch_over_scene", map[string]any{"channel_no": "10000001", "pay_scene": "002"}},
			{"empty_ch", map[string]any{"channel_no": "", "pay_scene": "02"}},
			{"blank_ch", map[string]any{"channel_no": "   ", "pay_scene": "02"}},
			{"int_ch", map[string]any{"channel_no": 10000001, "pay_scene": "02"}},
			{"over33_ch", map[string]any{"channel_no": strings.Repeat("1", 33), "pay_scene": "02"}},
			{"over3_scene_alone", map[string]any{"pay_scene": "002"}},
			{"int_scene_alone", map[string]any{"pay_scene": 2}},
		}
		for i, nc := range negCombos {
			seq := fmt.Sprintf("V24-R05-T%s-NEG-%02d", ptype, i)
			req := baseReq(ptype, seq)
			for k, v := range nc.extra {
				req[k] = v
			}
			bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
			assertDataCode(t, app, bad, "LS200009")
			if stringValue(bad.Data["pre_order_id"]) != "" {
				t.Fatalf("type %s %s must not allocate pre_order_id", ptype, nc.name)
			}
			qMiss := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
				"req_date": day, "req_seq_id": "Q-" + seq, "huifu_id": h, "org_req_date": day, "org_req_seq_id": seq,
			})
			assertDataCode(t, app, qMiss, "LS000004")

			// Same seq corrected succeeds once!
			good := baseReq(ptype, seq)
			good["channel_no"] = "10000001"
			good["pay_scene"] = "02"
			okResp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", good)
			assertDataCode(t, app, okResp, "00000000")
		}
	}

	// Control: type4 unaffected, r4 compat unaffected.
	t4 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", baseReq("4", "V24-R05-T4"))
	assertDataCode(t, app, t4, "00000000")
	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	r4Req := baseReq("2", "V24-R05-R4")
	r4Req["channel_no"] = "10000001"
	r4Resp := postGateway(t, r4App, r4App.gatewayHandler(), "/v2/trade/hosting/payment/preorder", r4Req)
	assertDataCode(t, r4App, r4Resp, "00000000")
}

func TestV24_R06_HostingContainerMatrixRawRunes(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261119"

	padJSON := func(compact string, targetRunes int) string {
		cur := utf8.RuneCountInString(compact)
		if targetRunes < cur {
			t.Fatalf("compact %q (%d) already exceeds target %d", compact, cur, targetRunes)
		}
		if !strings.HasSuffix(compact, "}") {
			t.Fatalf("compact must end with }: %q", compact)
		}
		out := compact[:len(compact)-1] + strings.Repeat(" ", targetRunes-cur) + "}"
		if utf8.RuneCountInString(out) != targetRunes {
			t.Fatalf("pad mismatch: got %d want %d", utf8.RuneCountInString(out), targetRunes)
		}
		return out
	}

	type cell struct {
		ptype   string
		field   string
		limit   int
		compact string
		splitY  bool
	}
	// All 23 cells of the official R24-06 product container matrix!
	matrix := []cell{
		{"1", "hosting_data", 2000, `{"project_id":"PJ1","project_title":"汉🙂\u0041"}`, false},
		{"1", "biz_info", 2000, `{"k":"汉🙂\u0041"}`, false},
		{"1", "acct_split_bunch", 2000, `{"acct_infos":[{"div_amt":"1.00","huifu_id":"6666000100000001"}]}`, false},
		{"1", "wx_data", 2048, `{"attach":"汉🙂\u0041"}`, false},
		{"1", "alipay_data", 2048, `{"subject":"汉🙂\u0041"}`, false},
		{"1", "dy_data", 2048, `{"sub_appid":"DY-T1","busi_scene":"H5"}`, false},
		{"1", "unionpay_data", 2048, `{"qr_code":"local"}`, false},
		{"1", "terminal_device_data", 2048, `{"device_ip":"127.0.0.1"}`, false},
		{"1", "largeamt_data", 2500, `{"note":"汉🙂\u0041"}`, false},

		{"2", "app_data", 2000, `{"app_schema":"local://cb","private_info":"汉🙂\u0041"}`, false},
		{"2", "hosting_data", 2000, `{"project_id":"PJ2","project_title":"汉🙂\u0041"}`, false},
		{"2", "biz_info", 2000, `{"k":"汉🙂\u0041"}`, false},
		{"2", "acct_split_bunch", 2000, `{"acct_infos":[{"div_amt":"1.00","huifu_id":"6666000100000001"}]}`, false},
		{"2", "alipay_data", 2048, `{"subject":"汉🙂\u0041"}`, false},
		{"2", "terminal_device_data", 2048, `{"device_ip":"127.0.0.1"}`, false},

		{"3", "miniapp_data", 2000, `{"need_scheme":"N","private_info":"汉🙂\u0041"}`, false},
		{"3", "hosting_data", 2000, `{"project_id":"PJ3","project_title":"汉🙂\u0041"}`, false},
		{"3", "biz_info", 2000, `{"k":"汉🙂\u0041"}`, false},
		{"3", "acct_split_bunch", 2000, `{"acct_infos":[{"div_amt":"1.00","huifu_id":"6666000100000001"}]}`, false},
		{"3", "split_pay_data", 2000, `{"note":"汉🙂\u0041"}`, true},
		{"3", "wx_data", 2048, `{"attach":"汉🙂\u0041"}`, false},
		{"3", "terminal_device_data", 2048, `{"device_ip":"127.0.0.1"}`, false},

		{"4", "dy_data", 2048, `{"sub_appid":"DY-T4","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"}}`, false},
	}

	makeReq := func(c cell, seq, fieldVal string) map[string]any {
		req := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": h,
			"trans_amt": "1.00", "goods_desc": "r06", "pre_order_type": c.ptype,
		}
		switch c.ptype {
		case "1":
			req["hosting_data"] = `{"project_id":"PJ1","project_title":"Base"}`
		case "2":
			req["app_data"] = `{"app_schema":"local://cb"}`
		case "3":
			req["miniapp_data"] = `{"need_scheme":"N"}`
			if c.splitY {
				req["split_pay_flag"] = "Y"
			}
		}
		req[c.field] = fieldVal
		return req
	}

	for idx, c := range matrix {
		seq := fmt.Sprintf("V24-R06-%02d-T%s-%s", idx, c.ptype, c.field)
		overVal := padJSON(c.compact, c.limit+1)
		exactVal := padJSON(c.compact, c.limit)
		if strings.Contains(c.compact, "汉🙂") && len(exactVal) <= c.limit {
			t.Fatalf("cell %s expected UTF-8 byte len > rune limit %d, got bytes=%d", seq, c.limit, len(exactVal))
		}

		// 1. N+1 MUST reject LS200009 with zero side effects.
		bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", makeReq(c, seq, overVal))
		assertDataCode(t, app, bad, "LS200009")
		qMiss := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + seq, "huifu_id": h, "org_req_date": day, "org_req_seq_id": seq,
		})
		assertDataCode(t, app, qMiss, "LS000004")

		// 2. Exact N on same seq MUST succeed!
		okResp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", makeReq(c, seq, exactVal))
		assertDataCode(t, app, okResp, "00000000")
		pid := stringValue(okResp.Data["pre_order_id"])

		// 3. Exact replay of N returns same pre_order_id.
		rep := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", makeReq(c, seq, exactVal))
		assertDataCode(t, app, rep, "00000000")
		if stringValue(rep.Data["pre_order_id"]) != pid {
			t.Fatalf("%s replay pre_order_id mismatch", seq)
		}

		// 4. Another valid compact representation on same seq conflicts LS000006 (raw digest preserved!).
		conf := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", makeReq(c, seq, c.compact))
		assertDataCode(t, app, conf, "LS000006")
	}

	// Explicit literal JSON escape test: \u0041 counts as 6 runes vs A as 1 rune.
	escCompact := `{"project_id":"PJ","project_title":"\u0041"}`
	plainCompact := `{"project_id":"PJ","project_title":"A"}`
	padSpaces := 2000 - utf8.RuneCountInString(plainCompact) - 4 // plain=1996, esc=2001!
	esc2001 := escCompact[:len(escCompact)-1] + strings.Repeat(" ", padSpaces) + "}"
	plain1996 := plainCompact[:len(plainCompact)-1] + strings.Repeat(" ", padSpaces) + "}"
	if utf8.RuneCountInString(esc2001) != 2001 || utf8.RuneCountInString(plain1996) != 1996 {
		t.Fatalf("escape lengths wrong: esc=%d plain=%d", utf8.RuneCountInString(esc2001), utf8.RuneCountInString(plain1996))
	}
	escBad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V24-R06-ESC", "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "esc", "pre_order_type": "1", "hosting_data": esc2001,
	})
	assertDataCode(t, app, escBad, "LS200009")
	plainOK := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V24-R06-ESC", "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "esc", "pre_order_type": "1", "hosting_data": plain1996,
	})
	assertDataCode(t, app, plainOK, "00000000")

	// r4 compat control: 2001 hosting_data still accepted in explicit r4 mode.
	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	r4OK := postGateway(t, r4App, r4App.gatewayHandler(), "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V24-R06-R4", "huifu_id": h,
		"trans_amt": "1.00", "goods_desc": "r4", "pre_order_type": "1",
		"hosting_data": padJSON(`{"project_id":"PJ","project_title":"R4"}`, 2001),
	})
	assertDataCode(t, r4App, r4OK, "00000000")
}

func TestV24_R07_AggregationWechatChannelAndAttach(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261119"

	var mu sync.Mutex
	wantAttachBySeq := map[string]string{}
	ackBySeq := map[string]int{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.FormValue("resp_data")
		sign := r.FormValue("sign")
		if err := verifyRaw(raw, sign, app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.Contains(raw, "2810060200") {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("leaked_auth_code"))
			return
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		seq := stringValue(payload["req_seq_id"])
		wxObj, isObj := payload["wx_response"].(map[string]any)
		if !isObj {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("wx_response_not_object"))
			return
		}
		openid := stringValue(wxObj["openid"])
		bankType := stringValue(wxObj["bank_type"])
		if openid == "" || utf8.RuneCountInString(openid) > 128 || bankType == "" || utf8.RuneCountInString(bankType) > 16 {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("missing_openid_or_bank_type"))
			return
		}
		if _, leaked := wxObj["auth_code"]; leaked {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("auth_code_in_wx_response"))
			return
		}
		mu.Lock()
		wantAtt, known := wantAttachBySeq[seq]
		mu.Unlock()
		if !known {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		if wantAtt == "" {
			if _, hasAtt := wxObj["attach"]; hasAtt {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("unexpected_attach"))
				return
			}
		} else if stringValue(wxObj["attach"]) != wantAtt {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte("attach_mismatch"))
			return
		}
		mu.Lock()
		ackBySeq[seq]++
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
	}))
	defer receiver.Close()

	types := []string{"T_JSAPI", "T_MINIAPP", "T_APP", "T_MICROPAY"}
	for _, tt := range types {
		attaches := []string{"ATT-" + tt + "-A+业务/%2B", "ATT-" + tt + "-B-第二单", ""}
		for idx, att := range attaches {
			seq := fmt.Sprintf("V24-R07-%s-%d", tt, idx)
			mu.Lock()
			wantAttachBySeq[seq] = att
			mu.Unlock()

			me := map[string]any{}
			switch tt {
			case "T_JSAPI", "T_MINIAPP":
				me["sub_appid"] = "wx-app-" + tt
				me["sub_openid"] = "sub-open-" + seq
			case "T_APP":
				me["sub_appid"] = "wx-app-" + tt
			case "T_MICROPAY":
				me["auth_code"] = fmt.Sprintf("2810060200000000%02d", idx)
			}
			if att != "" {
				me["attach"] = att
			}
			createReq := map[string]any{
				"huifu_id": h, "req_date": day, "req_seq_id": seq, "trade_type": tt,
				"trans_amt": "1.00", "goods_desc": seq, "method_expand": compactJSONString(me),
				"notify_url": receiver.URL,
			}
			if tt == "T_MICROPAY" {
				createReq["terminal_device_data"] = `{"device_ip":"192.0.2.11"}`
			}
			createResp := postGateway(t, app, gw, "/v4/trade/payment/create", createReq)
			wantCreateCode := "00000100"
			if tt == "T_MICROPAY" {
				wantCreateCode = "00000000"
			}
			assertDataCode(t, app, createResp, wantCreateCode)

			// Advance to S via query (1 query for T_MICROPAY, 2 queries for invoke types).
			var qResp SignedResponse
			qCount := 2
			if tt == "T_MICROPAY" {
				qCount = 1
			}
			for q := 0; q < qCount; q++ {
				qResp = postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
					"huifu_id": h, "hf_seq_id": stringValue(createResp.Data["hf_seq_id"]),
				})
				assertDataCode(t, app, qResp, "00000000")
			}
			if stringValue(qResp.Data["trans_stat"]) != "S" {
				t.Fatalf("%s expected S, got %+v", seq, qResp.Data)
			}
			// Exit 1: Compensation query method_expand (String(JSON Object)) has exact attach and no auth_code.
			meStr, isStr := qResp.Data["method_expand"].(string)
			if !isStr {
				t.Fatalf("%s query method_expand must be JSON string, got %T", seq, qResp.Data["method_expand"])
			}
			qME, err := parseJSONStringObject(meStr)
			if err != nil {
				t.Fatalf("%s query method_expand invalid JSON: %v", seq, err)
			}
			if _, leaked := qME["auth_code"]; leaked {
				t.Fatalf("%s query method_expand leaked auth_code: %+v", seq, qME)
			}
			if att == "" {
				if _, hasAtt := qME["attach"]; hasAtt {
					t.Fatalf("%s query method_expand unexpected attach: %+v", seq, qME)
				}
			} else if stringValue(qME["attach"]) != att {
				t.Fatalf("%s query method_expand attach=%q want %q", seq, qME["attach"], att)
			}

			// Exit 2: Auto notify strictly ACKed.
			mu.Lock()
			gotAuto := ackBySeq[seq]
			mu.Unlock()
			if gotAuto != 1 {
				t.Fatalf("%s expected 1 strict auto notify ACK, got %d", seq, gotAuto)
			}

			// Exit 3: Admin redelivery strictly ACKed.
			c, body := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
				"channel": "notify", "entity_type": "payment", "kind": "aggregation",
				"huifu_id": h, "req_date": day, "req_seq_id": seq, "outcome": "success",
			})
			if c != http.StatusOK || body["ok"] != true {
				t.Fatalf("%s admin redelivery failed: %d %+v", seq, c, body)
			}
			mu.Lock()
			gotTotal := ackBySeq[seq]
			mu.Unlock()
			if gotTotal != 2 {
				t.Fatalf("%s expected 2 strict ACKs (auto + redelivery), got %d", seq, gotTotal)
			}
		}
	}

	// Explicit r4 compat control: wx_response stays String(JSON) in r4 notify.
	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	var r4Got any
	r4Recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		var p map[string]any
		_ = json.Unmarshal([]byte(r.FormValue("resp_data")), &p)
		r4Got = p["wx_response"]
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(p["req_seq_id"])))
	}))
	defer r4Recv.Close()
	r4Cr := postGateway(t, r4App, r4App.gatewayHandler(), "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V24-R07-R4", "trade_type": "T_JSAPI",
		"trans_amt": "1.00", "goods_desc": "r4", "notify_url": r4Recv.URL,
	})
	postGateway(t, r4App, r4App.gatewayHandler(), "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": stringValue(r4Cr.Data["hf_seq_id"])})
	postGateway(t, r4App, r4App.gatewayHandler(), "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": stringValue(r4Cr.Data["hf_seq_id"])})
	if _, isStr := r4Got.(string); !isStr {
		t.Fatalf("r4 T_JSAPI notify wx_response expected legacy string, got %T (%+v)", r4Got, r4Got)
	}
}

func TestV24_R08_AggregationAlipayBuyerAttribution(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261119"

	createAndQueryS := func(seq, tradeType, me string) (string, map[string]any, map[string]any) {
		req := map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": seq,
			"trade_type": tradeType, "trans_amt": "1.00", "goods_desc": seq,
		}
		if me != "" {
			req["method_expand"] = me
		}
		if isAggregationMicropay(tradeType) {
			req["terminal_device_data"] = `{"device_ip":"192.0.2.11"}`
		}
		cr := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		wantCode := "00000100"
		if tradeType == "A_MICROPAY" {
			wantCode = "00000000"
		}
		assertDataCode(t, app, cr, wantCode)
		hf := stringValue(cr.Data["hf_seq_id"])
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		q1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		q2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		if stringValue(q1.Data["trans_stat"]) != "S" || stringValue(q2.Data["trans_stat"]) != "S" {
			t.Fatalf("%s expected S: q1=%+v q2=%+v", seq, q1.Data, q2.Data)
		}
		m1, err := parseJSONStringObject(stringValue(q1.Data["method_expand"]))
		if err != nil {
			t.Fatalf("%s q1 method_expand parse err: %v", seq, err)
		}
		m2, err := parseJSONStringObject(stringValue(q2.Data["method_expand"]))
		if err != nil {
			t.Fatalf("%s q2 method_expand parse err: %v", seq, err)
		}
		return hf, m1, m2
	}

	// 1. Two distinct synthetic buyer_id orders return their own buyer_id stably (never fixed 2088052888888888283).
	hfA, meA1, meA2 := createAndQueryS("V24-R08-A", "A_JSAPI", `{"buyer_id":"2088000000000100"}`)
	hfB, meB1, meB2 := createAndQueryS("V24-R08-B", "A_JSAPI", `{"buyer_id":"2088000000000101"}`)
	if hfA == hfB {
		t.Fatalf("expected distinct hf_seq_id")
	}
	if stringValue(meA1["buyer_id"]) != "2088000000000100" || stringValue(meA2["buyer_id"]) != "2088000000000100" {
		t.Fatalf("order A buyer_id mismatch: %+v / %+v", meA1, meA2)
	}
	if stringValue(meB1["buyer_id"]) != "2088000000000101" || stringValue(meB2["buyer_id"]) != "2088000000000101" {
		t.Fatalf("order B buyer_id mismatch: %+v / %+v", meB1, meB2)
	}
	if _, fabricated := meA1["buyer_logon_id"]; fabricated {
		t.Fatalf("order A with only buyer_id must not fabricate someone else's buyer_logon_id: %+v", meA1)
	}

	// 2. Logon-only A_JSAPI orders MUST omit buyer_id/buyer_user_id and mask their own buyer_logon_id.
	_, meLA1, meLA2 := createAndQueryS("V24-R08-LA", "A_JSAPI", `{"buyer_logon_id":"alice.buyer@example.invalid"}`)
	_, meLB1, _ := createAndQueryS("V24-R08-LB", "A_JSAPI", `{"buyer_logon_id":"bob.buyer@example.invalid"}`)
	for _, m := range []map[string]any{meLA1, meLA2, meLB1} {
		if _, has := m["buyer_id"]; has {
			t.Fatalf("logon-only A_JSAPI must omit fabricated buyer_id: %+v", m)
		}
		if _, has := m["buyer_user_id"]; has {
			t.Fatalf("logon-only A_JSAPI must omit fabricated buyer_user_id: %+v", m)
		}
		logon := stringValue(m["buyer_logon_id"])
		if logon == "" || !strings.Contains(logon, "***") || logon == "131******66" {
			t.Fatalf("expected masked order-derived buyer_logon_id, got %q", logon)
		}
	}
	if stringValue(meLA1["buyer_logon_id"]) != stringValue(meLA2["buyer_logon_id"]) {
		t.Fatalf("logon-only re-query drifted: %q vs %q", meLA1["buyer_logon_id"], meLA2["buyer_logon_id"])
	}
	if stringValue(meLA1["buyer_logon_id"]) == stringValue(meLB1["buyer_logon_id"]) {
		t.Fatalf("distinct buyer_logon_id inputs should remain distinguishable when masked: %q", meLA1["buyer_logon_id"])
	}

	// 3. Both buyer_id and buyer_logon_id provided: both projected accurately.
	_, meBoth, _ := createAndQueryS("V24-R08-BOTH", "A_JSAPI", `{"buyer_id":"2088000000000102","buyer_logon_id":"13800138002"}`)
	if stringValue(meBoth["buyer_id"]) != "2088000000000102" || stringValue(meBoth["buyer_logon_id"]) != "138******02" {
		t.Fatalf("both buyer fields mismatch: %+v", meBoth)
	}

	// 4. Controls: A_MICROPAY & U_JSAPI keep existing fields; r4 keeps legacy template.
	_, meMicro, _ := createAndQueryS("V24-R08-MICRO", "A_MICROPAY", `{"auth_code":"281006020000000099"}`)
	if stringValue(meMicro["buyer_id"]) == "" || stringValue(meMicro["buyer_logon_id"]) == "" {
		t.Fatalf("A_MICROPAY existing fields broken: %+v", meMicro)
	}
	if _, leaked := meMicro["auth_code"]; leaked {
		t.Fatalf("A_MICROPAY leaked auth_code: %+v", meMicro)
	}
	_, meUJS, _ := createAndQueryS("V24-R08-UJS", "U_JSAPI", `{"qr_code":"https://local.invalid/up","customer_ip":"127.0.0.1"}`)
	if stringValue(meUJS["acc_no"]) == "" {
		t.Fatalf("U_JSAPI existing acc_no broken: %+v", meUJS)
	}
	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	r4GW := r4App.gatewayHandler()
	r4Cr := postGateway(t, r4App, r4GW, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V24-R08-R4", "trade_type": "A_JSAPI",
		"trans_amt": "1.00", "goods_desc": "r4", "method_expand": `{"buyer_id":"2088000000000100"}`,
	})
	postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": stringValue(r4Cr.Data["hf_seq_id"])})
	r4Q := postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": stringValue(r4Cr.Data["hf_seq_id"])})
	r4ME, _ := parseJSONStringObject(stringValue(r4Q.Data["method_expand"]))
	if stringValue(r4ME["buyer_id"]) != "2088052888888888283" {
		t.Fatalf("r4 compat expected legacy buyer_id, got %+v", r4ME)
	}
	// Ensure url import used cleanly for U_JSAPI sanity
	if _, err := url.Parse("https://local-sandbox.invalid"); err != nil {
		t.Fatal(err)
	}
}

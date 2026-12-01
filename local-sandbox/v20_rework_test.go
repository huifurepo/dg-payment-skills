package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestV20_1_KACSubscriptionOpenDistinctUserNo(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	day1 := "20261118"
	day2 := "20261119"

	openFor := func(reqSeq, reqDate, contract, bills, person, authToken string) kacTestResponse {
		data := map[string]any{
			"req_seq_id":       reqSeq,
			"req_date":         reqDate,
			"project_no":       "PJ_V20",
			"template_id":      "TPL_V20",
			"multi_period_no":  contract,
			"bill_nos":         bills,
			"card_name":        "合成用户" + person,
			"bank_id":          "ICBC",
			"bind_card_method": "2",
			"cert_no_rsa":      encryptKACRSA(t, app.creds.GatewayPublic, "11010119900101000"+person),
			"mobile_no_rsa":    encryptKACRSA(t, app.creds.GatewayPublic, "1380013800"+person),
		}
		if authToken != "" {
			data["auth_token"] = authToken
		}
		res := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", data, nil, false)
		verifyKACSignedResponse(t, app, res)
		return res
	}

	// 1. Same second, same req_seq_id across two req_date values, two different synthetic people -> distinct user_no
	r1 := openFor("V20-SAME-SEQ", day1, "V20-MP-A", "V20-BL-A", "1", "")
	r2 := openFor("V20-SAME-SEQ", day2, "V20-MP-B", "V20-BL-B", "2", "")
	if stringValue(r1.Data["resp_code"]) != "00000000" || stringValue(r2.Data["resp_code"]) != "00000000" {
		t.Fatalf("cross-day opens failed: r1=%+v r2=%+v", r1.Data, r2.Data)
	}
	u1 := stringValue(r1.Data["user_no"])
	u2 := stringValue(r2.Data["user_no"])
	tok1 := stringValue(r1.Data["auth_token"])
	tok2 := stringValue(r2.Data["auth_token"])
	if u1 == "" || u2 == "" || u1 == u2 {
		t.Fatalf("cross-day distinct people collided user_no: u1=%q u2=%q", u1, u2)
	}
	if len(u1) > 20 || len(u2) > 20 || len(tok1) > 32 || len(tok2) > 32 || tok1 == tok2 {
		t.Fatalf("invalid user_no/auth_token lengths or collision: u1=%q u2=%q tok1=%q tok2=%q", u1, u2, tok1, tok2)
	}

	// Verify multiperiod/query and bill/query return matching distinct user_no
	qa := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id": "V20-QA", "req_date": day2, "multi_period_no": "V20-MP-A",
	}, nil, false)
	qb := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id": "V20-QB", "req_date": day2, "multi_period_no": "V20-MP-B",
	}, nil, false)
	ba := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V20-BA", "req_date": day2, "bill_no": "V20-BL-A",
	}, nil, false)
	bb := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V20-BB", "req_date": day2, "bill_no": "V20-BL-B",
	}, nil, false)
	if stringValue(qa.Data["user_no"]) != u1 || stringValue(qb.Data["user_no"]) != u2 ||
		stringValue(ba.Data["user_no"]) != u1 || stringValue(bb.Data["user_no"]) != u2 {
		t.Fatalf("query user_no mismatch: qa=%q qb=%q ba=%q bb=%q want %q/%q",
			qa.Data["user_no"], qb.Data["user_no"], ba.Data["user_no"], bb.Data["user_no"], u1, u2)
	}

	// 2. Same-day same-plaintext re-encrypted replay returns exact original user_no & auth_token
	r1Replay := openFor("V20-SAME-SEQ", day1, "V20-MP-A", "V20-BL-A", "1", "")
	if stringValue(r1Replay.Data["resp_code"]) != "00000000" ||
		stringValue(r1Replay.Data["user_no"]) != u1 ||
		stringValue(r1Replay.Data["auth_token"]) != tok1 {
		t.Fatalf("same-day re-encrypted replay mismatch: got=%+v want user=%q tok=%q", r1Replay.Data, u1, tok1)
	}

	// 3. Valid existing auth_token reuses same user_no on a new contract (T44/R4)
	rSameUser := openFor("V20-REUSE-TOK", day2, "V20-MP-A2", "V20-BL-A2", "1", tok1)
	if stringValue(rSameUser.Data["resp_code"]) != "00000000" || stringValue(rSameUser.Data["user_no"]) != u1 {
		t.Fatalf("valid auth_token did not reuse user_no: got=%+v want user_no=%q", rSameUser.Data, u1)
	}

	// 4. Expired auth_token allocates a fresh distinct user_no
	app.advanceClock(3 * time.Hour)
	rExpiredTok := openFor("V20-EXP-TOK", day2, "V20-MP-EXP", "V20-BL-EXP", "3", tok1)
	if stringValue(rExpiredTok.Data["resp_code"]) != "00000000" {
		t.Fatalf("open with expired auth_token failed: %+v", rExpiredTok.Data)
	}
	uExp := stringValue(rExpiredTok.Data["user_no"])
	if uExp == "" || uExp == u1 || uExp == u2 {
		t.Fatalf("expired auth_token reused old user_no: got=%q old=%q/%q", uExp, u1, u2)
	}

	// 5. Concurrent opens in the same second with identical req_seq_id on distinct dates get distinct user_no
	const workers = 8
	var wg sync.WaitGroup
	users := make([]string, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := fmt.Sprintf("202610%02d", 10+i)
			res := openFor("V20-CONC-SEQ", d, fmt.Sprintf("V20-CONC-MP-%d", i), fmt.Sprintf("V20-CONC-BL-%d", i), fmt.Sprintf("%d", i), "")
			if stringValue(res.Data["resp_code"]) != "00000000" {
				errs[i] = fmt.Errorf("worker %d resp=%+v", i, res.Data)
				return
			}
			users[i] = stringValue(res.Data["user_no"])
		}()
	}
	wg.Wait()
	seen := map[string]bool{u1: true, u2: true, uExp: true}
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if users[i] == "" || seen[users[i]] {
			t.Fatalf("concurrent open %d collided user_no %q", i, users[i])
		}
		seen[users[i]] = true
	}
}

func TestV20_2_KACBillReleaseAdvanceNoticeVsActualAndStop(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 11, 19, 10, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var notifyMu sync.Mutex
	var relPushes []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		data := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		if stringValue(data["msg_type"]) == subNotifyMsgRelease {
			notifyMu.Lock()
			relPushes = append(relPushes, data)
			notifyMu.Unlock()
		}
		_, _ = w.Write([]byte("RECV_ORD_ID_V20"))
	}))
	defer srv.Close()
	if _, err := app.setRuntimeSubscriptionNotifyTarget(srv.URL); err != nil {
		t.Fatal(err)
	}

	day := "20261119"
	openRes := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "V20-BILL-OPEN", "req_date": day, "project_no": "PJ_V20", "template_id": "TPL_V20",
		"multi_period_no": "V20-NOTICE-MP", "bill_nos": "V20-FIRST", "card_name": "合成甲",
		"bank_id": "ICBC", "bind_card_method": "2",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011111"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138111"),
	}, nil, false)
	if stringValue(openRes.Data["resp_code"]) != "00000000" {
		t.Fatalf("open failed: %+v", openRes.Data)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": "V20-NOTICE-MP"}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("bind failed %d: %+v", code, body)
	}

	// 1. Current period V20-FIRST (bill_release_date=20261119 <= today) -> WAIT_CHARGE, stoppable today
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": "V20-NOTICE-MP", "bill_no": "V20-FIRST", "amount": "10.00",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("first bill release failed %d: %+v", code, body)
	}
	qFirst := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V20-Q-FIRST", "req_date": day, "bill_no": "V20-FIRST",
	}, nil, false)
	if stringValue(qFirst.Data["status"]) != "WAIT_CHARGE" {
		t.Fatalf("first bill status=%q want WAIT_CHARGE", qFirst.Data["status"])
	}
	stopFirst := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_seq_id": "V20-STOP-FIRST", "req_date": day, "bill_no": "V20-FIRST",
	}, nil, false)
	if stringValue(stopFirst.Data["resp_code"]) != "00000000" || stringValue(stopFirst.Data["status"]) != "STOP" {
		t.Fatalf("first bill stop failed: %+v", stopFirst.Data)
	}

	// 2. Next period V20-NEXT (bill_release_date=20261219 > today) -> advance notice keeps WAIT_RELEASE
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": "V20-NOTICE-MP", "bill_no": "V20-NEXT", "amount": "10.00",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("next bill advance notice failed %d: %+v", code, body)
	}
	notifyMu.Lock()
	advPush := relPushes[len(relPushes)-1]
	notifyMu.Unlock()
	if stringValue(advPush["bill_release_date"]) != "20261219" || stringValue(advPush["bill_status"]) != "WAIT_RELEASE" || stringValue(advPush["req_date"]) != day {
		t.Fatalf("advance notice payload mismatch: %+v", advPush)
	}
	advSeq := stringValue(advPush["req_seq_id"])

	qNextEarly := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V20-Q-NEXT-EARLY", "req_date": day, "bill_no": "V20-NEXT",
	}, nil, false)
	if stringValue(qNextEarly.Data["status"]) != "WAIT_RELEASE" {
		t.Fatalf("future bill query status=%q want WAIT_RELEASE", qNextEarly.Data["status"])
	}

	// Repeat non-duplicate advance notice rejected before release date; duplicate=true replays exact advSeq
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": "V20-NOTICE-MP", "bill_no": "V20-NEXT", "amount": "10.00",
	}); code != http.StatusBadRequest {
		t.Fatalf("repeat non-duplicate advance notice expected 400, got %d", code)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": "V20-NOTICE-MP", "bill_no": "V20-NEXT", "amount": "10.00", "duplicate": true,
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("duplicate advance notice replay failed %d: %+v", code, body)
	}
	notifyMu.Lock()
	advReplay := relPushes[len(relPushes)-1]
	notifyMu.Unlock()
	if stringValue(advReplay["req_seq_id"]) != advSeq || stringValue(advReplay["bill_status"]) != "WAIT_RELEASE" {
		t.Fatalf("advance notice replay mismatch: got=%+v want seq=%q", advReplay, advSeq)
	}

	// Today's bill/stop on WAIT_RELEASE future bill MUST be rejected with zero side effects & no req_seq_id pollution
	stopEarly := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_seq_id": "V20-STOP-NEXT", "req_date": day, "bill_no": "V20-NEXT",
	}, nil, false)
	if stringValue(stopEarly.Data["resp_code"]) == "00000000" {
		t.Fatalf("future bill must not be stoppable before release date: %+v", stopEarly.Data)
	}

	// 3. Advance clock via public control endpoint to release date (20261219 = +30 days)
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/clock/advance", map[string]any{"seconds": 30 * 86400}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("clock advance failed %d: %+v", code, body)
	}
	// subReleaseByBil advance-notice MUST NOT block actual release once bill_release_date arrives
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": "V20-NOTICE-MP", "bill_no": "V20-NEXT", "amount": "10.00",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("actual release on due date failed %d: %+v", code, body)
	}
	notifyMu.Lock()
	actPush := relPushes[len(relPushes)-1]
	notifyMu.Unlock()
	actSeq := stringValue(actPush["req_seq_id"])
	if stringValue(actPush["bill_status"]) != "WAIT_CHARGE" || stringValue(actPush["req_date"]) != "20261219" || actSeq == advSeq {
		t.Fatalf("actual release payload mismatch: got=%+v advSeq=%q", actPush, advSeq)
	}
	// Repeat non-duplicate actual release rejected; duplicate=true replays actSeq without double-accounting
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V20-NEXT",
	}); code != http.StatusBadRequest {
		t.Fatalf("repeat actual release expected 400, got %d", code)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V20-NEXT", "duplicate": true,
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("duplicate actual release replay failed %d: %+v", code, body)
	}
	notifyMu.Lock()
	actReplay := relPushes[len(relPushes)-1]
	notifyMu.Unlock()
	if stringValue(actReplay["req_seq_id"]) != actSeq || stringValue(actReplay["bill_status"]) != "WAIT_CHARGE" {
		t.Fatalf("actual release replay mismatch: got=%+v want seq=%q", actReplay, actSeq)
	}

	// Now bill/query returns WAIT_CHARGE and bill/stop (reusing previously-rejected req_seq_id!) succeeds
	qNextDue := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_seq_id": "V20-Q-NEXT-DUE", "req_date": "20261219", "bill_no": "V20-NEXT",
	}, nil, false)
	if stringValue(qNextDue.Data["status"]) != "WAIT_CHARGE" {
		t.Fatalf("due bill status=%q want WAIT_CHARGE", qNextDue.Data["status"])
	}
	stopDue := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_seq_id": "V20-STOP-NEXT", "req_date": "20261219", "bill_no": "V20-NEXT",
	}, nil, false)
	if stringValue(stopDue.Data["resp_code"]) != "00000000" || stringValue(stopDue.Data["status"]) != "STOP" {
		t.Fatalf("due bill stop failed (possible req_seq_id pollution?): %+v", stopDue.Data)
	}

	// 4. STOP contract after advance notice blocks actual release on due date, while duplicate=true replays safely
	openStop := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "V20-STOP-OPEN", "req_date": "20261219", "project_no": "PJ_V20", "template_id": "TPL_V20",
		"multi_period_no": "V20-STOP-MP", "bill_nos": "V20-SB1;V20-SB2", "card_name": "合成乙",
		"bank_id": "ICBC", "bind_card_method": "2",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001012222"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138222"),
	}, nil, false)
	if stringValue(openStop.Data["resp_code"]) != "00000000" {
		t.Fatalf("openStop failed: %+v", openStop.Data)
	}
	postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": "V20-STOP-MP"})
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V20-SB2",
	}); code != http.StatusOK {
		t.Fatalf("SB2 advance notice expected 200, got %d", code)
	}
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "V20-MP-STOP", "req_date": "20261219", "multi_period_no": "V20-STOP-MP",
	}, nil, false)
	postAdminJSON(t, app, ctrl, "/__admin/clock/advance", map[string]any{"seconds": 35 * 86400})
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V20-SB2",
	}); code != http.StatusBadRequest {
		t.Fatalf("STOP bill actual release after clock advance expected 400, got %d", code)
	}
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V20-SB2", "duplicate": true,
	}); code != http.StatusOK {
		t.Fatalf("STOP bill duplicate replay expected 200, got %d", code)
	}
	if app.subBills["V20-SB2"].Status != "STOP" {
		t.Fatalf("STOP bill mutated to %q", app.subBills["V20-SB2"].Status)
	}
}

func TestV20_3_And_4_AggregationUnionPayJSAPIAndMethodExpandValidation(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)
	day := "20261119"
	huifuID := "6666000100000001"
	validUnion := compactJSONString(map[string]any{
		"user_id":     "LOCAL-UNION-USER",
		"customer_ip": "127.0.0.1",
		"qr_code":     "http://127.0.0.1/synthetic-counter",
		"front_url":   "https://merchant-external.example.invalid/return",
	})

	// Item 3: U_JSAPI create + replay returns stable local pay_info, no qr_code, never external merchant front_url; query -> S & notify -> S
	uReq := map[string]any{
		"req_date": day, "req_seq_id": "V20-UJS-1", "huifu_id": huifuID,
		"trade_type": "U_JSAPI", "trans_amt": "12.00", "goods_desc": "union jsapi",
		"method_expand": validUnion, "notify_url": srv.URL,
	}
	uFirst := postGateway(t, app, gw, "/v4/trade/payment/create", uReq)
	assertDataCode(t, app, uFirst, "00000100")
	uReplay := postGateway(t, app, gw, "/v4/trade/payment/create", uReq)
	assertDataCode(t, app, uReplay, "00000000")
	payInfo1 := stringValue(uFirst.Data["pay_info"])
	payInfo2 := stringValue(uReplay.Data["pay_info"])
	if payInfo1 == "" || payInfo1 != payInfo2 || !strings.HasPrefix(payInfo1, "https://local-sandbox.invalid/") {
		t.Fatalf("U_JSAPI pay_info invalid/unstable: first=%q replay=%q", payInfo1, payInfo2)
	}
	if strings.Contains(payInfo1, "merchant-external.example.invalid") {
		t.Fatalf("U_JSAPI pay_info must not redirect to merchant external URL: %q", payInfo1)
	}
	if _, hasQR := uFirst.Data["qr_code"]; hasQR {
		t.Fatalf("U_JSAPI should emit pay_info rather than qr_code: %+v", uFirst.Data)
	}
	if stringValue(uFirst.Data["hf_seq_id"]) != stringValue(uReplay.Data["hf_seq_id"]) {
		t.Fatalf("U_JSAPI replay created new hf_seq_id: %+v vs %+v", uFirst.Data, uReplay.Data)
	}
	for i := 0; i < 2; i++ {
		q := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": huifuID, "req_date": day, "req_seq_id": "V20-UJS-1",
		})
		assertDataCode(t, app, q, "00000000")
		if i == 1 && stringValue(q.Data["trans_stat"]) != "S" {
			t.Fatalf("U_JSAPI query #2 expected S, got %+v", q.Data)
		}
	}
	mu.Lock()
	var uNote map[string]any
	for _, n := range *notes {
		if stringValue(n["req_seq_id"]) == "V20-UJS-1" {
			uNote = n
		}
	}
	mu.Unlock()
	if uNote == nil || stringValue(uNote["trans_stat"]) != "S" || stringValue(uNote["trans_type"]) != "U_JSAPI" {
		t.Fatalf("U_JSAPI notify mismatch: %+v", uNote)
	}

	// Positive controls: U_NATIVE keeps qr_code (no pay_info), T_JSAPI keeps JSON pay_info, T_APP omits sub_openid
	uNat := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_date": day, "req_seq_id": "V20-UNAT-1", "huifu_id": huifuID,
		"trade_type": "U_NATIVE", "trans_amt": "5.00", "goods_desc": "union native", "method_expand": `{}`,
	})
	assertDataCode(t, app, uNat, "00000100")
	if stringValue(uNat.Data["qr_code"]) == "" || stringValue(uNat.Data["pay_info"]) != "" {
		t.Fatalf("U_NATIVE control mismatch: %+v", uNat.Data)
	}
	tApp := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"req_date": day, "req_seq_id": "V20-TAPP-1", "huifu_id": huifuID,
		"trade_type": "T_APP", "trans_amt": "5.00", "goods_desc": "wx app", "method_expand": `{"sub_appid":"wx-app"}`,
	})
	assertDataCode(t, app, tApp, "00000100")

	// Item 4: Four final-review missing required fields + type/empty errors rejected before allocation, then fixed on same req_seq_id
	cases := []struct {
		seq       string
		tradeType string
		badME     any
		goodME    string
	}{
		{"V20-WX-OID", "T_JSAPI", `{"sub_appid":"wx-local"}`, `{"sub_appid":"wx-local","sub_openid":"local-openid"}`},
		{"V20-WX-MINI-OID", "T_MINIAPP", `{"sub_appid":"wx-local"}`, `{"sub_appid":"wx-local","sub_openid":"local-openid"}`},
		{"V20-WX-OID-TYPE", "T_JSAPI", `{"sub_appid":"wx-local","sub_openid":123}`, `{"sub_appid":"wx-local","sub_openid":"local-openid"}`},
		{"V20-WX-OMIT-ME", "T_JSAPI", nil, `{"sub_openid":"local-openid"}`},
		{"V20-U-NOQR", "U_JSAPI", `{"user_id":"U1","customer_ip":"127.0.0.1"}`, validUnion},
		{"V20-U-NOIP", "U_JSAPI", `{"user_id":"U1","qr_code":"http://127.0.0.1/c"}`, validUnion},
		{"V20-U-BADTYPE", "U_JSAPI", `{"user_id":"U1","qr_code":true,"customer_ip":"127.0.0.1"}`, validUnion},
	}
	for _, tc := range cases {
		badReq := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": huifuID,
			"trade_type": tc.tradeType, "trans_amt": "12.00", "goods_desc": "bad expand",
		}
		if tc.badME != nil {
			badReq["method_expand"] = tc.badME
		}
		badResp := postGateway(t, app, gw, "/v4/trade/payment/create", badReq)
		assertDataCode(t, app, badResp, "LS200007")
		if _, hasHF := badResp.Data["hf_seq_id"]; hasHF {
			t.Fatalf("%s rejected create must not return hf_seq_id: %+v", tc.seq, badResp.Data)
		}
		// Retry with same req_seq_id and valid method_expand succeeds once
		goodReq := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": huifuID,
			"trade_type": tc.tradeType, "trans_amt": "12.00", "goods_desc": "bad expand",
			"method_expand": tc.goodME,
		}
		goodResp := postGateway(t, app, gw, "/v4/trade/payment/create", goodReq)
		assertDataCode(t, app, goodResp, "00000100")
		if stringValue(goodResp.Data["hf_seq_id"]) == "" {
			t.Fatalf("%s fixed create missing hf_seq_id: %+v", tc.seq, goodResp.Data)
		}
	}

	// Explicit r4 compat control: omits strict T_JSAPI/U_JSAPI conditional checks
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir: t.TempDir(), ReportDir: t.TempDir(), CredentialProfile: "official-demo", LegacyR4Compat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4Res := postGateway(t, r4App, r4App.gatewayHandler(), "/v4/trade/payment/create", map[string]any{
		"req_date": day, "req_seq_id": "V20-R4-TJS", "huifu_id": huifuID,
		"trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "r4 compat",
		"method_expand": `{"sub_appid":"wx-r4"}`,
	})
	assertDataCode(t, r4App, r4Res, "00000100")
}

func TestV20_5_And_6_HostingH5SingleTransTypeAndNotifyObjects(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	srv, mu, notes, _ := v13StartNotifyReceiver(t, app)
	day := "20261119"
	huifuID := "6666000100000001"

	findNotes := func(seq string) []map[string]any {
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

	h5Cases := []struct {
		seq         string
		transType   string
		reqType     string
		channelData string
		respField   string
	}{
		{"V20-H5-ANAT", "A_NATIVE", "P", "alipay_data", "alipay_response"},
		{"V20-H5-ANAT-BARE", "A_NATIVE", "P", "", ""},
		{"V20-H5-UJS", "U_JSAPI", "M", "unionpay_data", "unionpay_response"},
		{"V20-H5-TJS", "T_JSAPI", "M", "wx_data", "wx_response"},
		{"V20-H5-AJS", "A_JSAPI", "M", "alipay_data", "alipay_response"},
	}
	for _, tc := range h5Cases {
		req := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": huifuID,
			"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "h5 " + tc.seq,
			"trans_type":   tc.transType,
			"hosting_data": compactJSONString(map[string]any{"project_id": "LOCAL", "project_title": "Audit", "request_type": tc.reqType}),
			"notify_url":   srv.URL,
		}
		if tc.channelData != "" {
			req[tc.channelData] = `{}`
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, pre, "00000000")
		preID := stringValue(pre.Data["pre_order_id"])
		// Confirm twice to verify stability
		postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": preID})
		postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": preID})

		q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + tc.seq, "huifu_id": huifuID,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		assertDataCode(t, app, q, "00000000")
		if stringValue(q.Data["pay_type"]) != tc.transType {
			t.Fatalf("%s query pay_type=%q want %q", tc.seq, q.Data["pay_type"], tc.transType)
		}
		ns := findNotes(tc.seq)
		if len(ns) == 0 {
			t.Fatalf("%s missing notify", tc.seq)
		}
		n := ns[len(ns)-1]
		if stringValue(n["trans_type"]) != tc.transType {
			t.Fatalf("%s notify trans_type=%q want %q", tc.seq, n["trans_type"], tc.transType)
		}
		if tc.respField != "" {
			if _, isStr := q.Data[tc.respField].(string); !isStr {
				t.Fatalf("%s query %s expected string, got %T", tc.seq, tc.respField, q.Data[tc.respField])
			}
			obj, isObj := n[tc.respField].(map[string]any)
			if !isObj || len(obj) == 0 {
				t.Fatalf("%s notify %s expected non-empty Object, got %T (%+v)", tc.seq, tc.respField, n[tc.respField], n[tc.respField])
			}
			// Replay notify and re-query to verify zero storage mutation / type drift
			if code, body := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
				"channel": "notify", "entity_type": "payment", "kind": "hosting",
				"huifu_id": huifuID, "req_date": day, "req_seq_id": tc.seq, "outcome": "success",
			}); code != http.StatusOK || body["ok"] != true {
				t.Fatalf("%s notify replay failed %d: %+v", tc.seq, code, body)
			}
			ns2 := findNotes(tc.seq)
			if _, isObj2 := ns2[len(ns2)-1][tc.respField].(map[string]any); !isObj2 {
				t.Fatalf("%s replayed notify %s expected Object, got %T", tc.seq, tc.respField, ns2[len(ns2)-1][tc.respField])
			}
			q2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
				"req_date": day, "req_seq_id": "Q2-" + tc.seq, "huifu_id": huifuID,
				"org_req_date": day, "org_req_seq_id": tc.seq,
			})
			if _, isStr2 := q2.Data[tc.respField].(string); !isStr2 {
				t.Fatalf("%s post-notify query %s drifted from string to %T", tc.seq, tc.respField, q2.Data[tc.respField])
			}
		} else {
			if _, hasAli := n["alipay_response"]; hasAli {
				t.Fatalf("%s bare H5 must not fabricate alipay_response: %+v", tc.seq, n)
			}
		}
	}

	// Multi-select trans_type (R25-04): selects and fixes a scene-applicable member from the merchant-declared set
	multiPre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V20-H5-MULTI", "huifu_id": huifuID,
		"pre_order_type": "1", "trans_amt": "10.00", "goods_desc": "multi trans_type",
		"trans_type":   "A_NATIVE,T_JSAPI",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Audit","request_type":"P"}`,
		"alipay_data":  `{}`,
		"notify_url":   srv.URL,
	})
	assertDataCode(t, app, multiPre, "00000000")
	qMultiP := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-MULTI-P", "huifu_id": huifuID,
		"org_req_date": day, "org_req_seq_id": "V20-H5-MULTI",
	})
	if stringValue(qMultiP.Data["trans_stat"]) != "P" {
		t.Fatalf("multi-select pre-confirm query must remain P: %+v", qMultiP.Data)
	}
	postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(multiPre.Data["pre_order_id"])})
	qMulti := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-MULTI", "huifu_id": huifuID,
		"org_req_date": day, "org_req_seq_id": "V20-H5-MULTI",
	})
	multiPayType := stringValue(qMulti.Data["pay_type"])
	if multiPayType != "A_NATIVE" && multiPayType != "T_JSAPI" {
		t.Fatalf("multi-select trans_type pay_type=%q must be within declared set {A_NATIVE,T_JSAPI}", multiPayType)
	}
	multiNotes := findNotes("V20-H5-MULTI")
	if len(multiNotes) == 0 || stringValue(multiNotes[len(multiNotes)-1]["trans_type"]) != multiPayType {
		t.Fatalf("multi-select notify trans_type mismatch: want %q, got %+v", multiPayType, multiNotes)
	}

	// Miniapp controls: pre_order_type=2 & 3 notify keep alipay_response / wx_response as JSON String!
	for _, mc := range []struct {
		seq, ptype, field, val, respKey string
	}{
		{"V20-MINI-ALI", "2", "app_data", `{"app_schema":"local://cb"}`, "alipay_response"},
		{"V20-MINI-WX", "3", "miniapp_data", `{"need_scheme":"N"}`, "wx_response"},
	} {
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": mc.seq, "huifu_id": huifuID,
			"pre_order_type": mc.ptype, "trans_amt": "1.00", "goods_desc": "mini " + mc.seq,
			mc.field: mc.val, "notify_url": srv.URL,
		})
		assertDataCode(t, app, pre, "00000000")
		postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(pre.Data["pre_order_id"])})
		postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + mc.seq, "huifu_id": huifuID,
			"org_req_date": day, "org_req_seq_id": mc.seq,
		})
		ns := findNotes(mc.seq)
		if len(ns) == 0 {
			t.Fatalf("%s missing miniapp notify", mc.seq)
		}
		if _, isStr := ns[len(ns)-1][mc.respKey].(string); !isStr {
			t.Fatalf("%s miniapp notify %s must stay string, got %T", mc.seq, mc.respKey, ns[len(ns)-1][mc.respKey])
		}
	}

	// Explicit r4 compat control: H5 notify keeps string alipay_response and legacy pay_type fallback
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir: t.TempDir(), ReportDir: t.TempDir(), CredentialProfile: "official-demo", LegacyR4Compat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4App.notifyRetryDelay = 0
	r4Srv, r4Mu, r4Notes, _ := v13StartNotifyReceiver(t, r4App)
	r4Pre := postGateway(t, r4App, r4App.gatewayHandler(), "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V20-R4-H5", "huifu_id": huifuID,
		"pre_order_type": "1", "trans_amt": "2.00", "goods_desc": "r4 h5",
		"trans_type":   "A_NATIVE",
		"hosting_data": `{"project_id":"LOCAL","project_title":"Audit","request_type":"P"}`,
		"alipay_data":  `{}`,
		"notify_url":   r4Srv.URL,
	})
	assertDataCode(t, r4App, r4Pre, "00000000")
	postAdminJSON(t, r4App, r4App.controlHandler(), "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(r4Pre.Data["pre_order_id"])})
	postGateway(t, r4App, r4App.gatewayHandler(), "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-V20-R4-H5", "huifu_id": huifuID,
		"org_req_date": day, "org_req_seq_id": "V20-R4-H5",
	})
	r4Mu.Lock()
	var r4Note map[string]any
	for _, n := range *r4Notes {
		if stringValue(n["req_seq_id"]) == "V20-R4-H5" {
			r4Note = n
		}
	}
	r4Mu.Unlock()
	if r4Note == nil || stringValue(r4Note["trans_type"]) != "A_JSAPI" {
		t.Fatalf("r4 H5 notify expected legacy A_JSAPI, got %+v", r4Note)
	}
	if _, isStr := r4Note["alipay_response"].(string); !isStr {
		t.Fatalf("r4 H5 notify alipay_response expected string, got %T", r4Note["alipay_response"])
	}
}

func TestV20_7_HostingWechatMiniNeedSchemeValidation(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	day := "20261119"
	huifuID := "6666000100000001"

	// Negative cases: missing, empty, null, invalid enum, boolean, integer -> all rejected with zero side effects, same seq corrected succeeds
	badCases := []struct {
		seq  string
		mini string
	}{
		{"V20-WX-MISS", `{}`},
		{"V20-WX-EMPTY", `{"need_scheme":""}`},
		{"V20-WX-NULL", `{"need_scheme":null}`},
		{"V20-WX-VAL", `{"need_scheme":"X"}`},
		{"V20-WX-LOWER", `{"need_scheme":"y"}`},
		{"V20-WX-BOOL", `{"need_scheme":true}`},
		{"V20-WX-INT", `{"need_scheme":1}`},
	}
	for _, tc := range badCases {
		bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": huifuID,
			"pre_order_type": "3", "trans_amt": "0.50", "goods_desc": "wx bad " + tc.seq,
			"miniapp_data": tc.mini,
		})
		assertDataCode(t, app, bad, "LS200009")
		if _, hasID := bad.Data["pre_order_id"]; hasID {
			t.Fatalf("%s rejected wx preorder leaked pre_order_id: %+v", tc.seq, bad.Data)
		}
		fixed := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": huifuID,
			"pre_order_type": "3", "trans_amt": "0.50", "goods_desc": "wx bad " + tc.seq,
			"miniapp_data": `{"need_scheme":"N"}`,
		})
		assertDataCode(t, app, fixed, "00000000")
		if stringValue(fixed.Data["pre_order_id"]) == "" {
			t.Fatalf("%s fixed wx preorder missing pre_order_id: %+v", tc.seq, fixed.Data)
		}
		miniOut, err := parseJSONStringObject(stringValue(fixed.Data["miniapp_data"]))
		if err != nil || stringValue(miniOut["scheme_code"]) != "" {
			t.Fatalf("%s fixed N expected empty scheme_code: %+v err=%v", tc.seq, miniOut, err)
		}
	}

	// Valid Y and N omitting seq_id + replays
	for _, flag := range []string{"Y", "N"} {
		req := map[string]any{
			"req_date": day, "req_seq_id": "V20-WX-OK-" + flag, "huifu_id": huifuID,
			"pre_order_type": "3", "trans_amt": "0.50", "goods_desc": "wx ok " + flag,
			"miniapp_data": compactJSONString(map[string]any{"need_scheme": flag}),
		}
		r1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		r2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, r1, "00000000")
		assertDataCode(t, app, r2, "00000000")
		for _, r := range []kacSignedOrGateway{{r1.Data}, {r2.Data}} {
			miniOut, err := parseJSONStringObject(stringValue(r.data["miniapp_data"]))
			if err != nil {
				t.Fatalf("flag %s parse miniapp_data: %v", flag, err)
			}
			hasScheme := stringValue(miniOut["scheme_code"]) != ""
			if hasScheme != (flag == "Y") {
				t.Fatalf("flag %s scheme_code mismatch: %+v", flag, miniOut)
			}
			if flag == "N" {
				if _, hasSeq := miniOut["seq_id"]; hasSeq {
					t.Fatalf("flag N must not fabricate seq_id: %+v", miniOut)
				}
			}
		}
	}

	// Explicit r4 compat control: empty miniapp_data defaults to Y
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir: t.TempDir(), ReportDir: t.TempDir(), CredentialProfile: "official-demo", LegacyR4Compat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4Res := postGateway(t, r4App, r4App.gatewayHandler(), "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V20-R4-WX", "huifu_id": huifuID,
		"pre_order_type": "3", "trans_amt": "0.50", "goods_desc": "r4 wx",
		"miniapp_data": `{}`,
	})
	assertDataCode(t, r4App, r4Res, "00000000")
}

type kacSignedOrGateway struct {
	data map[string]any
}

func TestV20_8_ReconciliationZipDownloadAndCompat(t *testing.T) {
	app := newTestApp(t)
	srv := httptest.NewServer(app.controlHandler())
	defer srv.Close()
	app.controlBaseURL = srv.URL
	gw := app.gatewayHandler()

	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	day := "20261119"

	for _, tc := range []struct {
		merchant string
		date     string
		billType string
		wantCSV  string
	}{
		{merchantA, day, "TRADE_BILL", day + "_" + merchantA + "_order_1.csv"},
		{merchantA, day, "SETTLE_BILL", day + "_" + merchantA + "_settle_1.csv"},
		{merchantB, "20261118", "TRADE_BILL", "20261118_" + merchantB + "_order_1.csv"},
	} {
		q1 := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": "V20-RC-1-" + tc.merchant + "-" + tc.billType,
			"huifu_id": tc.merchant, "file_date": tc.date, "bill_type": tc.billType,
		})
		assertDataCode(t, app, q1, "00000000")
		t1, _ := firstMapElement(q1.Data["task_details"])
		if stringValue(t1["task_stat"]) != "FP" {
			t.Fatalf("%s #1 expected FP, got %+v", tc.billType, t1)
		}
		q2 := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": "V20-RC-2-" + tc.merchant + "-" + tc.billType,
			"huifu_id": tc.merchant, "file_date": tc.date, "bill_type": tc.billType,
		})
		assertDataCode(t, app, q2, "00000000")
		t2, _ := firstMapElement(q2.Data["task_details"])
		f2, _ := firstMapElement(q2.Data["file_details"])
		wantZip := fmt.Sprintf("%s_%s_%s.zip", tc.date, tc.merchant, tc.billType)
		if stringValue(t2["task_stat"]) != "S" || stringValue(f2["file_id"]) != stringValue(t2["file_id"]) || stringValue(f2["file_name"]) != wantZip {
			t.Fatalf("%s #2 mismatch: task=%+v file=%+v", tc.billType, t2, f2)
		}
		resp, err := http.Get(stringValue(f2["download_url"]))
		if err != nil {
			t.Fatal(err)
		}
		blob, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/zip") ||
			!strings.Contains(resp.Header.Get("Content-Disposition"), wantZip) {
			t.Fatalf("%s download headers/status mismatch: %d %+v", tc.billType, resp.StatusCode, resp.Header)
		}
		zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
		if err != nil || len(zr.File) != 1 || zr.File[0].Name != tc.wantCSV {
			t.Fatalf("%s zip invalid: err=%v entries=%d", tc.billType, err, len(zr.File))
		}
		rc, err := zr.File[0].Open()
		if err != nil {
			t.Fatal(err)
		}
		csvBytes, _ := io.ReadAll(rc)
		_ = rc.Close()
		lines := strings.Split(strings.TrimSpace(string(csvBytes)), "\n")
		if len(lines) != 2 || !strings.Contains(lines[1], tc.merchant) || !strings.Contains(lines[1], tc.date) || !strings.Contains(lines[1], tc.billType) {
			t.Fatalf("%s csv mismatch: %q", tc.billType, string(csvBytes))
		}
	}

	// RECON_EMPTY -> ZIP containing header-only CSV
	for i := 1; i <= 2; i++ {
		q := postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": fmt.Sprintf("V20-RC-EMP-%d", i),
			"huifu_id": merchantA, "file_date": "20261117", "bill_type": "SETTLE_BILL",
		}, map[string]string{"jpt-x-sandbox-scenario": "RECON_EMPTY"})
		assertDataCode(t, app, q, "00000000")
		if i == 2 {
			f2, _ := firstMapElement(q.Data["file_details"])
			resp, err := http.Get(stringValue(f2["download_url"]))
			if err != nil {
				t.Fatal(err)
			}
			blob, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
			if err != nil || len(zr.File) != 1 {
				t.Fatalf("RECON_EMPTY zip invalid: %v", err)
			}
			rc, _ := zr.File[0].Open()
			csvBytes, _ := io.ReadAll(rc)
			_ = rc.Close()
			lines := strings.Split(strings.TrimSpace(string(csvBytes)), "\n")
			if len(lines) != 1 {
				t.Fatalf("RECON_EMPTY expected header-only CSV in ZIP, got %q", string(csvBytes))
			}
		}
	}

	// Explicit r4 compat control -> keeps raw CSV
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir: t.TempDir(), ReportDir: t.TempDir(), CredentialProfile: "official-demo", LegacyR4Compat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4Srv := httptest.NewServer(r4App.controlHandler())
	defer r4Srv.Close()
	r4App.controlBaseURL = r4Srv.URL
	r4GW := r4App.gatewayHandler()
	postGateway(t, r4App, r4GW, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V20-R4-RC-1", "huifu_id": merchantA, "file_date": day, "bill_type": "TRADE_BILL",
	})
	r4Q2 := postGateway(t, r4App, r4GW, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V20-R4-RC-2", "huifu_id": merchantA, "file_date": day, "bill_type": "TRADE_BILL",
	})
	r4F, _ := firstMapElement(r4Q2.Data["file_details"])
	if !strings.HasSuffix(stringValue(r4F["file_name"]), ".csv") {
		t.Fatalf("r4 file_name expected .csv: %+v", r4F)
	}
	r4Resp, err := http.Get(stringValue(r4F["download_url"]))
	if err != nil {
		t.Fatal(err)
	}
	r4Blob, _ := io.ReadAll(r4Resp.Body)
	_ = r4Resp.Body.Close()
	if r4Resp.StatusCode != http.StatusOK || !strings.HasPrefix(r4Resp.Header.Get("Content-Type"), "text/csv") || !strings.Contains(string(r4Blob), "TRADE_BILL") {
		t.Fatalf("r4 download expected raw CSV: status=%d ct=%q body=%q", r4Resp.StatusCode, r4Resp.Header.Get("Content-Type"), string(r4Blob))
	}
}

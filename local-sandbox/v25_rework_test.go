package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestV25_R01_AggregationNotifyOuterEnvelope(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261119"

	type capturedNotice struct {
		ContentType string
		RawBody     string
		Form        url.Values
		RespData    map[string]any
		Status      int
		Ack         string
	}

	var mu sync.Mutex
	var captured []capturedNotice
	var failFirstAttempt atomic.Int32

	strictOuterCheck := func(form url.Values) (int, string, map[string]any) {
		for _, k := range []string{"resp_code", "resp_desc", "sign", "resp_data"} {
			if len(form[k]) != 1 {
				return http.StatusUnprocessableEntity, "missing_outer_" + k, nil
			}
		}
		if form.Get("resp_code") != "00000000" || len(form.Get("resp_code")) != 8 {
			return http.StatusUnprocessableEntity, "bad_outer_resp_code", nil
		}
		desc := strings.TrimSpace(form.Get("resp_desc"))
		if desc == "" || utf8.RuneCountInString(desc) > 512 {
			return http.StatusUnprocessableEntity, "bad_outer_resp_desc", nil
		}
		raw := form.Get("resp_data")
		if err := verifyRaw(raw, form.Get("sign"), app.creds.GatewayPublic); err != nil {
			return http.StatusUnprocessableEntity, "bad_signature", nil
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			return http.StatusUnprocessableEntity, "bad_json", nil
		}
		return http.StatusOK, "RECV_ORD_ID_" + stringValue(payload["req_seq_id"]), payload
	}

	aggReceiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := io.ReadAll(r.Body)
		rawBody := string(bodyBytes)
		form, err := url.ParseQuery(rawBody)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		status, ack, payload := strictOuterCheck(form)
		if status == http.StatusOK && failFirstAttempt.CompareAndSwap(1, 0) {
			status = http.StatusInternalServerError
			ack = "transient_500"
		}
		mu.Lock()
		captured = append(captured, capturedNotice{
			ContentType: r.Header.Get("Content-Type"),
			RawBody:     rawBody,
			Form:        form,
			RespData:    payload,
			Status:      status,
			Ack:         ack,
		})
		mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(ack))
	}))
	defer aggReceiver.Close()

	// Test A_NATIVE, A_JSAPI, and T_MICROPAY (with +, %, Chinese in remark/goods_desc).
	cases := []struct {
		seq       string
		tradeType string
		extra     map[string]any
		qCount    int
	}{
		{"V25-R01-ANAT", "A_NATIVE", nil, 2},
		{"V25-R01-AJS", "A_JSAPI", map[string]any{"method_expand": `{"buyer_id":"2088000000000101"}`}, 2},
		{"V25-R01-TMIC", "T_MICROPAY", map[string]any{
			"method_expand":        `{"auth_code":"281000000000000012"}`,
			"terminal_device_data": `{"device_ip":"192.0.2.11","mer_device_type":"10"}`,
		}, 1},
	}

	for idx, tc := range cases {
		if idx == 0 {
			failFirstAttempt.Store(1) // Force a 5xx retry on first case to verify byte-identical retry
		}
		req := map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq,
			"trade_type": tc.tradeType, "trans_amt": "1.00",
			"goods_desc": "测试商品+100%中文",
			"remark":     "备注+50%优惠&校验",
			"notify_url": aggReceiver.URL,
		}
		for k, v := range tc.extra {
			req[k] = v
		}
		cr := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		wantCode := "00000100"
		if tc.tradeType == "T_MICROPAY" {
			wantCode = "00000000"
		}
		assertDataCode(t, app, cr, wantCode)
		for i := 0; i < tc.qCount; i++ {
			postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": h, "hf_seq_id": stringValue(cr.Data["hf_seq_id"]),
			})
		}

		// Manual resend (success) and manual failure control
		code, body := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "aggregation",
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq, "outcome": "success",
		})
		if code != 200 || body["ok"] != true {
			t.Fatalf("%s manual resend failed: %d %+v", tc.seq, code, body)
		}
		codeF, bodyF := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "aggregation",
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq, "outcome": "failure",
		})
		if codeF != 200 || bodyF["ok"] != true {
			t.Fatalf("%s manual failure delivery failed: %d %+v", tc.seq, codeF, bodyF)
		}
		// Original order state MUST remain S after manual failure delivery
		qAfter := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": h, "hf_seq_id": stringValue(cr.Data["hf_seq_id"]),
		})
		if stringValue(qAfter.Data["trans_stat"]) != "S" {
			t.Fatalf("%s manual failure mutated stored order state: %+v", tc.seq, qAfter.Data)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	for idx, tc := range cases {
		var rows []capturedNotice
		for _, c := range captured {
			if stringValue(c.RespData["req_seq_id"]) == tc.seq {
				rows = append(rows, c)
			}
		}
		wantMin := 3 // auto + manual success + manual failure
		if idx == 0 {
			wantMin = 4 // 500 + retry 200 + manual success + manual failure
		}
		if len(rows) < wantMin {
			t.Fatalf("%s expected >=%d notices, got %d", tc.seq, wantMin, len(rows))
		}
		if idx == 0 {
			if rows[0].Status != 500 || rows[1].Status != 200 {
				t.Fatalf("retry sequence expected 500->200, got %d->%d", rows[0].Status, rows[1].Status)
			}
			if rows[0].Form.Get("resp_data") != rows[1].Form.Get("resp_data") || rows[0].Form.Get("sign") != rows[1].Form.Get("sign") {
				t.Fatalf("retry altered signed resp_data or sign")
			}
		}
		// Check decoded special characters (+, %, Chinese) survived form roundtrip intact
		if stringValue(rows[0].RespData["remark"]) != "备注+50%优惠&校验" {
			t.Fatalf("%s remark corrupted across form encoding: %q", tc.seq, rows[0].RespData["remark"])
		}
		// Check manual failure row: outer gateway resp_code=00000000, inner trans_stat=F
		failRow := rows[len(rows)-1]
		if failRow.Form.Get("resp_code") != "00000000" || stringValue(failRow.RespData["trans_stat"]) != "F" || stringValue(failRow.RespData["resp_code"]) != "LS200099" {
			t.Fatalf("%s manual failure outer/inner mismatch: form=%+v respData=%+v", tc.seq, failRow.Form, failRow.RespData)
		}
		// Independent negative controls on consumer using real captured 4-key form
		baseForm := url.Values{}
		for k, v := range rows[0].Form {
			baseForm[k] = append([]string(nil), v...)
		}
		for _, drop := range []string{"resp_code", "resp_desc", "sign", "resp_data"} {
			mut := url.Values{}
			for k, v := range baseForm {
				if k != drop {
					mut[k] = append([]string(nil), v...)
				}
			}
			if st, _, _ := strictOuterCheck(mut); st != http.StatusUnprocessableEntity {
				t.Fatalf("removing outer %s should be rejected 422, got %d", drop, st)
			}
		}
		tampered := url.Values{}
		for k, v := range baseForm {
			tampered[k] = append([]string(nil), v...)
		}
		tampered.Set("resp_data", tampered.Get("resp_data")+" ")
		if st, _, _ := strictOuterCheck(tampered); st != http.StatusUnprocessableEntity {
			t.Fatalf("tampered resp_data must fail signature verification, got %d", st)
		}
	}

	// Adjacent contracts: hosting payment, aggregation refund, aggregation close, and explicit r4 keep 2-key form (no unsolicited outer resp_code/resp_desc).
	var adjMu sync.Mutex
	adjForms := map[string]url.Values{}
	adjReceiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.FormValue("resp_data")
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		seq := stringValue(d["req_seq_id"])
		adjMu.Lock()
		adjForms[seq] = r.Form
		adjMu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
	}))
	defer adjReceiver.Close()

	// Hosting payment
	hp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V25-R01-HOST", "huifu_id": h,
		"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": "host",
		"hosting_data": `{"project_id":"P","project_title":"T","request_type":"M"}`,
		"notify_url":   adjReceiver.URL,
	})
	postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(hp.Data["pre_order_id"])})

	// Aggregation refund
	rf := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V25-R01-RF",
		"ord_amt": "0.10", "org_req_date": day, "org_req_seq_id": "V25-R01-ANAT",
		"notify_url": adjReceiver.URL,
	})
	assertDataCode(t, app, rf, "00000100")
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": h, "org_req_date": day, "org_req_seq_id": "V25-R01-RF"})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/refundquery", map[string]any{"huifu_id": h, "org_req_date": day, "org_req_seq_id": "V25-R01-RF"})

	// Explicit r4 aggregation payment
	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	r4App.notifyRetryDelay = 0
	r4GW := r4App.gatewayHandler()
	r4Cr := postGateway(t, r4App, r4GW, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V25-R01-R4",
		"trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "r4",
		"notify_url": adjReceiver.URL,
	})
	postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": stringValue(r4Cr.Data["hf_seq_id"])})
	postGateway(t, r4App, r4GW, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": stringValue(r4Cr.Data["hf_seq_id"])})

	adjMu.Lock()
	defer adjMu.Unlock()
	for _, seq := range []string{"V25-R01-HOST", "V25-R01-RF", "V25-R01-R4"} {
		f, ok := adjForms[seq]
		if !ok {
			t.Fatalf("missing adjacent notice for %s", seq)
		}
		if f.Has("resp_code") || f.Has("resp_desc") {
			t.Fatalf("adjacent %s should keep 2-key form without outer resp_code/resp_desc, got %+v", seq, f)
		}
	}
}

func TestV25_R02_AggregationNotifyChannelObjects(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	m1, m2 := "6666000100000001", "6666000100000002"
	day := "20261119"

	var mu sync.Mutex
	notices := map[string][]map[string]any{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("resp_code") != "00000000" || strings.TrimSpace(r.Form.Get("resp_desc")) == "" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		raw := r.Form.Get("resp_data")
		if err := verifyRaw(raw, r.Form.Get("sign"), app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		var d map[string]any
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		tt := stringValue(d["trans_type"])
		var chField string
		switch {
		case strings.HasPrefix(tt, "A_"):
			chField = "alipay_response"
		case strings.HasPrefix(tt, "U_"):
			chField = "unionpay_response"
		case strings.HasPrefix(tt, "T_"):
			chField = "wx_response"
		}
		if chField != "" {
			if _, isObj := d[chField].(map[string]any); !isObj {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte("channel_not_object"))
				return
			}
		}
		key := stringValue(d["huifu_id"]) + "|" + stringValue(d["req_seq_id"])
		mu.Lock()
		notices[key] = append(notices[key], d)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(d["req_seq_id"])))
	}))
	defer receiver.Close()

	type channelCase struct {
		merchant  string
		seq       string
		tradeType string
		field     string
		extra     map[string]any
		qCount    int
	}
	cases := []channelCase{
		{m1, "V25-R02-AJS", "A_JSAPI", "alipay_response", map[string]any{"method_expand": `{"buyer_id":"2088000000000101"}`}, 2},
		{m1, "V25-R02-ANAT", "A_NATIVE", "alipay_response", nil, 2},
		{m1, "V25-R02-AMIC", "A_MICROPAY", "alipay_response", map[string]any{"method_expand": `{"auth_code":"281000000000000001"}`, "terminal_device_data": `{"device_ip":"192.0.2.11"}`}, 2},
		{m1, "V25-R02-UJS", "U_JSAPI", "unionpay_response", map[string]any{"method_expand": `{"qr_code":"https://local.invalid/u","customer_ip":"127.0.0.1"}`}, 2},
		{m1, "V25-R02-UNAT", "U_NATIVE", "unionpay_response", nil, 2},
		// Cross-merchant same req_seq_id U_MICROPAY to verify party_order_id isolation
		{m1, "V25-R02-UMIC-SAME", "U_MICROPAY", "unionpay_response", map[string]any{"method_expand": `{"auth_code":"621000000000000001"}`, "terminal_device_data": `{"device_ip":"192.0.2.11","location":"+30.00/+120.00"}`}, 2},
		{m2, "V25-R02-UMIC-SAME", "U_MICROPAY", "unionpay_response", map[string]any{"method_expand": `{"auth_code":"621000000000000002"}`, "terminal_device_data": `{"device_ip":"192.0.2.12","location":"+30.00/+120.00"}`}, 2},
		{m1, "V25-R02-TJS", "T_JSAPI", "wx_response", map[string]any{"method_expand": `{"sub_openid":"o-sub-1","attach":"att+1%中文"}`}, 2},
		{m1, "V25-R02-TMIC", "T_MICROPAY", "wx_response", map[string]any{"method_expand": `{"auth_code":"131000000000000001","attach":"att-mic"}`, "terminal_device_data": `{"device_ip":"192.0.2.11"}`}, 1},
	}

	partyByKey := map[string]string{}
	for _, tc := range cases {
		req := map[string]any{
			"huifu_id": tc.merchant, "req_date": day, "req_seq_id": tc.seq,
			"trade_type": tc.tradeType, "trans_amt": "1.00", "goods_desc": tc.seq,
			"notify_url": receiver.URL,
		}
		for k, v := range tc.extra {
			req[k] = v
		}
		cr := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		key := tc.merchant + "|" + tc.seq
		partyByKey[key] = stringValue(cr.Data["party_order_id"])
		var qLast SignedResponse
		for i := 0; i < tc.qCount; i++ {
			qLast = postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": tc.merchant, "hf_seq_id": stringValue(cr.Data["hf_seq_id"]),
			})
		}
		if stringValue(qLast.Data["trans_stat"]) != "S" {
			t.Fatalf("%s expected S: %+v", key, qLast.Data)
		}
		if _, isStr := qLast.Data["method_expand"].(string); !isStr {
			t.Fatalf("%s query method_expand must remain String(JSON), got %T", key, qLast.Data["method_expand"])
		}
		code, body := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "aggregation",
			"huifu_id": tc.merchant, "req_date": day, "req_seq_id": tc.seq, "outcome": "success",
		})
		if code != 200 || body["ok"] != true {
			t.Fatalf("%s manual resend failed: %d %+v", key, code, body)
		}
		// Stored ChannelResponse snapshot must NOT be mutated in-place (subsequent query must still have string)
		qAgain := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": tc.merchant, "hf_seq_id": stringValue(cr.Data["hf_seq_id"]),
		})
		if _, isStr := qAgain.Data["method_expand"].(string); !isStr {
			t.Fatalf("%s post-notify query method_expand drifted", key)
		}
		if tc.tradeType == "A_JSAPI" || tc.tradeType == "U_MICROPAY" {
			if _, isStr := qAgain.Data[tc.field].(string); !isStr {
				t.Fatalf("%s post-notify query %s drifted from string to %T", key, tc.field, qAgain.Data[tc.field])
			}
		}
	}

	mu.Lock()
	defer mu.Unlock()
	for _, tc := range cases {
		key := tc.merchant + "|" + tc.seq
		rows := notices[key]
		if len(rows) < 2 {
			t.Fatalf("%s expected auto+manual ACKed notices, got %d", key, len(rows))
		}
		for _, row := range rows {
			obj, ok := row[tc.field].(map[string]any)
			if !ok {
				t.Fatalf("%s %s must be Object, got %T", key, tc.field, row[tc.field])
			}
			if tc.tradeType == "U_MICROPAY" && stringValue(obj["party_order_id"]) != partyByKey[key] {
				t.Fatalf("%s unionpay_response.party_order_id=%q want %q", key, obj["party_order_id"], partyByKey[key])
			}
			if tc.tradeType == "T_JSAPI" && stringValue(obj["attach"]) != "att+1%中文" {
				t.Fatalf("%s wx_response.attach=%q", key, obj["attach"])
			}
			if tc.tradeType == "T_MICROPAY" {
				if _, leaked := obj["auth_code"]; leaked {
					t.Fatalf("%s leaked auth_code in wx_response", key)
				}
				if stringValue(obj["attach"]) != "att-mic" {
					t.Fatalf("%s wx_response.attach=%q", key, obj["attach"])
				}
			}
		}
	}
	if partyByKey[m1+"|V25-R02-UMIC-SAME"] == partyByKey[m2+"|V25-R02-UMIC-SAME"] {
		t.Fatalf("cross-merchant U_MICROPAY party_order_id collided")
	}
}

func TestV25_R03_HostingWechatMiniappSchemeCode(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	m1, m2 := "6666000100000001", "6666000100000002"
	d1, d2 := "20261119", "20261015"

	type entry struct {
		merchant string
		date     string
	}
	entries := []entry{{m1, d1}, {m2, d1}, {m1, d2}}
	schemes := map[string]struct{}{}
	preIDs := map[string]struct{}{}

	for _, e := range entries {
		req := map[string]any{
			"req_date": e.date, "req_seq_id": "V25-R03-SAME", "huifu_id": e.merchant,
			"pre_order_type": "3", "trans_amt": "1.00", "goods_desc": "wx h5 scheme",
			"miniapp_data": `{"need_scheme":"Y","seq_id":"ONE-APP"}`,
		}
		first := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, first, "00000000")
		pid := stringValue(first.Data["pre_order_id"])
		mini, err := parseJSONStringObject(stringValue(first.Data["miniapp_data"]))
		if err != nil {
			t.Fatalf("miniapp_data parse err: %v", err)
		}
		sc := stringValue(mini["scheme_code"])
		if !strings.HasPrefix(sc, "weixin://dl/business/?t=") || utf8.RuneCountInString(sc) > 64 {
			t.Fatalf("invalid scheme_code %q (len=%d)", sc, utf8.RuneCountInString(sc))
		}
		u, err := url.Parse(sc)
		if err != nil || u.Query().Get("t") != pid {
			t.Fatalf("scheme_code %q not bound to pre_order_id %q", sc, pid)
		}
		schemes[sc] = struct{}{}
		preIDs[pid] = struct{}{}

		// Concurrent & repeated replays must return identical scheme_code and pre_order_id
		var wg sync.WaitGroup
		errCh := make(chan error, 4)
		for i := 0; i < 4; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rep := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
				if stringValue(rep.Data["pre_order_id"]) != pid {
					errCh <- fmt.Errorf("replay pre_order_id %q != %q", rep.Data["pre_order_id"], pid)
					return
				}
				rm, _ := parseJSONStringObject(stringValue(rep.Data["miniapp_data"]))
				if stringValue(rm["scheme_code"]) != sc {
					errCh <- fmt.Errorf("replay scheme_code %q != %q", rm["scheme_code"], sc)
				}
			}()
		}
		wg.Wait()
		close(errCh)
		for eErr := range errCh {
			t.Fatal(eErr)
		}

		// Local confirm + signed query verifies binding back to exact tuple
		if c, b := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pid}); c != 200 {
			t.Fatalf("confirm %s failed: %d %+v", pid, c, b)
		}
		q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": e.merchant, "req_date": e.date, "req_seq_id": "Q-" + e.merchant + "-" + e.date,
			"org_req_date": e.date, "org_req_seq_id": "V25-R03-SAME",
		})
		if stringValue(q.Data["pre_order_id"]) != pid || stringValue(q.Data["trans_stat"]) != "S" {
			t.Fatalf("query mismatch for %+v: %+v", e, q.Data)
		}
	}
	if len(schemes) != 3 || len(preIDs) != 3 {
		t.Fatalf("expected 3 distinct scheme_codes and pre_order_ids, got %d / %d", len(schemes), len(preIDs))
	}

	// Controls: N -> empty scheme_code; missing/null/empty/invalid need_scheme rejected then same seq recoverable; omitted seq_id with Y keeps default.
	nResp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": d1, "req_seq_id": "V25-R03-N", "huifu_id": m1,
		"pre_order_type": "3", "trans_amt": "1.00", "goods_desc": "plugin N",
		"miniapp_data": `{"need_scheme":"N"}`,
	})
	assertDataCode(t, app, nResp, "00000000")
	nMini, _ := parseJSONStringObject(stringValue(nResp.Data["miniapp_data"]))
	if stringValue(nMini["scheme_code"]) != "" {
		t.Fatalf("need_scheme=N must return empty scheme_code, got %+v", nMini)
	}
	for i, badMini := range []string{`{}`, `{"need_scheme":null}`, `{"need_scheme":""}`, `{"need_scheme":"X"}`, `{"need_scheme":true}`} {
		seq := fmt.Sprintf("V25-R03-BAD-%d", i)
		bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": d1, "req_seq_id": seq, "huifu_id": m1,
			"pre_order_type": "3", "trans_amt": "1.00", "goods_desc": "bad need_scheme",
			"miniapp_data": badMini,
		})
		assertDataCode(t, app, bad, "LS200009")
		if stringValue(bad.Data["pre_order_id"]) != "" {
			t.Fatalf("bad need_scheme allocated pre_order_id: %+v", bad.Data)
		}
		fixed := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": d1, "req_seq_id": seq, "huifu_id": m1,
			"pre_order_type": "3", "trans_amt": "1.00", "goods_desc": "bad need_scheme",
			"miniapp_data": `{"need_scheme":"Y"}`,
		})
		assertDataCode(t, app, fixed, "00000000")
		fm, _ := parseJSONStringObject(stringValue(fixed.Data["miniapp_data"]))
		if stringValue(fm["seq_id"]) == "" || !strings.Contains(stringValue(fm["scheme_code"]), stringValue(fixed.Data["pre_order_id"])) {
			t.Fatalf("fixed Y missing default seq_id or bound scheme_code: %+v", fm)
		}
	}
}

func TestV25_R04_HostingMultiSelectTransType(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	m1, m2 := "6666000100000001", "6666000100000002"
	day := "20261119"

	var mu sync.Mutex
	notices := map[string][]map[string]any{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		if err := verifyRaw(raw, r.Form.Get("sign"), app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		key := stringValue(d["huifu_id"]) + "|" + stringValue(d["req_seq_id"])
		mu.Lock()
		notices[key] = append(notices[key], d)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(d["req_seq_id"])))
	}))
	defer receiver.Close()

	type multiCase struct {
		merchant    string
		seq         string
		reqType     string
		transType   string
		allowed     []string
		viaAdminDir bool
		extra       map[string]any
	}
	cases := []multiCase{
		{m1, "V25-R04-PC-V20", "P", "A_NATIVE,T_JSAPI", []string{"A_NATIVE", "T_JSAPI"}, false, map[string]any{"alipay_data": `{}`}},
		{m1, "V25-R04-H5-TU", "M", "T_JSAPI,U_JSAPI", []string{"T_JSAPI", "U_JSAPI"}, false, nil},
		{m1, "V25-R04-H5-QU", "M", "QUICK_PAY,U_JSAPI", []string{"QUICK_PAY", "U_JSAPI"}, true, nil},
		{m2, "V25-R04-H5-TU", "M", "T_JSAPI,U_JSAPI", []string{"T_JSAPI", "U_JSAPI"}, true, nil},
		{m1, "V25-R04-H5-FILTER-PC", "M", "ONLINE_PAY_B2B,U_JSAPI", []string{"U_JSAPI"}, false, nil},
		{m1, "V25-R04-PC-FILTER-H5", "P", "Y_H5,A_NATIVE", []string{"A_NATIVE"}, false, nil},
		{m1, "V25-R04-H5-SINGLE", "M", "U_JSAPI", []string{"U_JSAPI"}, false, nil},
		{m1, "V25-R04-H5-WITH-DEF", "M", "A_JSAPI,U_JSAPI", []string{"A_JSAPI", "U_JSAPI"}, false, nil},
	}

	inSlice := func(v string, list []string) bool {
		for _, x := range list {
			if x == v {
				return true
			}
		}
		return false
	}

	for _, tc := range cases {
		req := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": tc.merchant,
			"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": tc.seq,
			"trans_type":   tc.transType,
			"hosting_data": fmt.Sprintf(`{"project_id":"P","project_title":"T","request_type":%q}`, tc.reqType),
			"notify_url":   receiver.URL,
		}
		for k, v := range tc.extra {
			req[k] = v
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, pre, "00000000")
		pid := stringValue(pre.Data["pre_order_id"])

		// P query must stay P and already report a channel in the allowed set
		qp := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": tc.merchant, "req_date": day, "req_seq_id": "QP-" + tc.seq,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		if stringValue(qp.Data["trans_stat"]) != "P" {
			t.Fatalf("%s pre-confirm query expected P, got %+v", tc.seq, qp.Data)
		}
		pPayType := stringValue(qp.Data["pay_type"])
		if !inSlice(pPayType, tc.allowed) {
			t.Fatalf("%s P pay_type=%q outside allowed %v", tc.seq, pPayType, tc.allowed)
		}

		// Reach S via either confirm+query OR /__admin/hosting/success
		if tc.viaAdminDir {
			if c, b := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s admin hosting success failed: %d %+v", tc.seq, c, b)
			}
		} else {
			if c, b := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s confirm failed: %d %+v", tc.seq, c, b)
			}
		}
		qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": tc.merchant, "req_date": day, "req_seq_id": "QS-" + tc.seq,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		if stringValue(qs.Data["trans_stat"]) != "S" {
			t.Fatalf("%s expected S, got %+v", tc.seq, qs.Data)
		}
		sPayType := stringValue(qs.Data["pay_type"])
		if sPayType != pPayType || !inSlice(sPayType, tc.allowed) {
			t.Fatalf("%s S pay_type=%q mismatch P=%q allowed=%v", tc.seq, sPayType, pPayType, tc.allowed)
		}

		// Manual resend
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "hosting",
			"huifu_id": tc.merchant, "req_date": day, "req_seq_id": tc.seq, "outcome": "success",
		}); c != 200 || b["ok"] != true {
			t.Fatalf("%s manual resend failed: %d %+v", tc.seq, c, b)
		}

		key := tc.merchant + "|" + tc.seq
		mu.Lock()
		rows := notices[key]
		mu.Unlock()
		if len(rows) < 2 {
			t.Fatalf("%s expected >=2 notices, got %d", key, len(rows))
		}
		for _, row := range rows {
			if stringValue(row["trans_type"]) != sPayType {
				t.Fatalf("%s notify trans_type=%q != query pay_type=%q", key, row["trans_type"], sPayType)
			}
			if sPayType == "T_JSAPI" {
				if _, ok := row["wx_response"].(map[string]any); !ok {
					t.Fatalf("%s selected T_JSAPI must include wx_response Object in type1 notify: %+v", key, row)
				}
			}
		}
	}
}

func TestV25_R05_AggregationMicropayTerminalDevice(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261119"

	badPayloads := []struct {
		name string
		has  bool
		val  any
	}{
		{"absent", false, nil},
		{"null", true, nil},
		{"empty", true, ""},
		{"blank", true, "   "},
		{"bare_obj", true, map[string]any{"device_ip": "192.0.2.11"}},
		{"invalid_json", true, "{not-json"},
		{"array_str", true, `["192.0.2.11"]`},
		{"empty_obj", true, `{}`},
		{"only_mer_device_type", true, `{"mer_device_type":"10"}`},
		{"only_mer_device_ip", true, `{"mer_device_ip":"192.0.2.11"}`},
		{"only_location", true, `{"location":"+30.00/+120.00"}`},
		{"ip_null", true, `{"device_ip":null}`},
		{"ip_bool", true, `{"device_ip":true}`},
		{"ip_num", true, `{"device_ip":1920211}`},
		{"ip_obj", true, `{"device_ip":{"v":"192.0.2.11"}}`},
		{"ip_blank", true, `{"device_ip":" "}`},
		{"ip_invalid", true, `{"device_ip":"999.0.2.11"}`},
		{"ip_v6", true, `{"device_ip":"2001:db8::1"}`},
		{"ip_v4mapped_v6", true, `{"device_ip":"::ffff:192.0.2.11"}`},
		{"ip_trailing_space", true, `{"device_ip":"192.0.2.11 "}`},
	}

	for _, tt := range []string{"T_MICROPAY", "A_MICROPAY", "U_MICROPAY"} {
		for _, bp := range badPayloads {
			seq := "V25-R05-" + tt + "-" + bp.name
			req := map[string]any{
				"huifu_id": h, "req_date": day, "req_seq_id": seq,
				"trade_type": tt, "trans_amt": "1.00", "goods_desc": seq,
				"method_expand": `{"auth_code":"281000000000000011"}`,
			}
			if bp.has {
				req["terminal_device_data"] = bp.val
			}
			bad := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			assertDataCode(t, app, bad, "LS200008")
			if stringValue(bad.Data["hf_seq_id"]) != "" {
				t.Fatalf("%s allocated hf_seq_id on reject: %+v", seq, bad.Data)
			}
			qMiss := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": h, "req_date": day, "req_seq_id": seq,
			})
			assertDataCode(t, app, qMiss, "LS000004")

			// Correcting with same req_seq_id succeeds once and replays identically
			req["terminal_device_data"] = `{"device_ip":"192.0.2.11","location":"+30.00/+120.00","mer_device_type":"10"}`
			ok1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			wantCode := "00000100"
			if tt == "T_MICROPAY" || tt == "A_MICROPAY" {
				wantCode = "00000000"
			}
			assertDataCode(t, app, ok1, wantCode)
			ok2 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			if stringValue(ok2.Data["hf_seq_id"]) != stringValue(ok1.Data["hf_seq_id"]) {
				t.Fatalf("%s replay hf_seq_id mismatch", seq)
			}
		}
	}

	// Controls: forward scan succeeds without terminal_device_data; explicit r4 micropay without device still succeeds
	fwd := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V25-R05-FWD-OK",
		"trade_type": "A_NATIVE", "trans_amt": "1.00", "goods_desc": "fwd",
	})
	assertDataCode(t, app, fwd, "00000100")

	r4App := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true})
	r4Mic := postGateway(t, r4App, r4App.gatewayHandler(), "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V25-R05-R4-MIC",
		"trade_type": "A_MICROPAY", "trans_amt": "1.00", "goods_desc": "r4 mic",
		"method_expand": `{"auth_code":"281000000000000012"}`,
	})
	assertDataCode(t, r4App, r4Mic, "00000000")
}

func TestV25_R06_PartialInstallmentSubsidyAllEntryPoints(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261119"

	exact512 := `{"k":"` + strings.Repeat("a", 512-len(`{"k":""}`)) + `"}`
	over513 := `{"k":"` + strings.Repeat("a", 513-len(`{"k":""}`)) + `"}`
	if utf8.RuneCountInString(exact512) != 512 || utf8.RuneCountInString(over513) != 513 {
		t.Fatalf("boundary lengths wrong: %d / %d", utf8.RuneCountInString(exact512), utf8.RuneCountInString(over513))
	}

	// 1. Hosting type1 & type2: alipay_data.fq_mer_discount_flag == P
	for _, ptype := range []string{"1", "2"} {
		baseHosting := func(seq string, aliData map[string]any) map[string]any {
			m := map[string]any{
				"req_date": day, "req_seq_id": seq, "huifu_id": h,
				"pre_order_type": ptype, "trans_amt": "10.00", "goods_desc": seq,
				"alipay_data": compactJSONString(aliData),
			}
			if ptype == "1" {
				m["hosting_data"] = `{"project_id":"P","project_title":"T","request_type":"M"}`
			} else {
				m["app_data"] = `{"app_schema":"local://cb"}`
			}
			return m
		}
		badCases := []struct {
			name string
			ali  map[string]any
		}{
			{"missing", map[string]any{"fq_mer_discount_flag": "P"}},
			{"null", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": nil}},
			{"blank", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": "  "}},
			{"empty_obj_str", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": "{}"}},
			{"bare_obj", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": map[string]any{"a": "b"}}},
			{"array_str", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": `["a"]`}},
			{"over_513", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": over513}},
			{"wrong_extend", map[string]any{"fq_mer_discount_flag": "P", "extend_params": map[string]any{"hb_fq_num": "3"}}},
		}
		for _, bc := range badCases {
			seq := "V25-R06-H" + ptype + "-" + bc.name
			badReq := baseHosting(seq, bc.ali)
			badReq["ali_business_params"] = `{"wrong":"top-level"}` // wrong layer must not satisfy alipay_data
			bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", badReq)
			assertDataCode(t, app, bad, "LS200009")
			if stringValue(bad.Data["pre_order_id"]) != "" {
				t.Fatalf("%s allocated pre_order_id", seq)
			}
			// Fix same seq to valid 512-rune P
			goodReq := baseHosting(seq, map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": exact512})
			ok1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", goodReq)
			assertDataCode(t, app, ok1, "00000000")
			ok2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", goodReq)
			if stringValue(ok2.Data["pre_order_id"]) != stringValue(ok1.Data["pre_order_id"]) {
				t.Fatalf("%s replay pre_order_id mismatch", seq)
			}
		}
		// Y positive control
		yResp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", baseHosting("V25-R06-H"+ptype+"-Y", map[string]any{"fq_mer_discount_flag": "Y"}))
		assertDataCode(t, app, yResp, "00000000")
	}

	// 2. Aggregation A_JSAPI, A_NATIVE, A_MICROPAY: top-level fq_mer_discount_flag=P + method_expand.ali_business_params
	for _, tt := range []string{"A_JSAPI", "A_NATIVE", "A_MICROPAY"} {
		baseAgg := func(seq string, me map[string]any, flag string) map[string]any {
			m := map[string]any{
				"huifu_id": h, "req_date": day, "req_seq_id": seq,
				"trade_type": tt, "trans_amt": "10.00", "goods_desc": seq,
			}
			if flag != "" {
				m["fq_mer_discount_flag"] = flag
			}
			if tt == "A_MICROPAY" {
				m["terminal_device_data"] = `{"device_ip":"192.0.2.11"}`
			}
			if me != nil {
				m["method_expand"] = compactJSONString(me)
			}
			return m
		}
		baseME := func() map[string]any {
			switch tt {
			case "A_JSAPI":
				return map[string]any{"buyer_id": "2088000000000101"}
			case "A_MICROPAY":
				return map[string]any{"auth_code": "281000000000000011"}
			default:
				return map[string]any{}
			}
		}
		for _, bc := range []struct {
			name string
			mut  func(me map[string]any)
		}{
			{"missing", func(me map[string]any) {}},
			{"empty_obj_str", func(me map[string]any) { me["ali_business_params"] = "{}" }},
			{"bare_obj", func(me map[string]any) { me["ali_business_params"] = map[string]any{"k": "v"} }},
			{"over_513", func(me map[string]any) { me["ali_business_params"] = over513 }},
		} {
			seq := "V25-R06-AGG-" + tt + "-" + bc.name
			me := baseME()
			bc.mut(me)
			req := baseAgg(seq, me, "P")
			req["ali_business_params"] = `{"wrong":"top-level"}`
			bad := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			assertDataCode(t, app, bad, "LS200007")
			if stringValue(bad.Data["hf_seq_id"]) != "" {
				t.Fatalf("%s allocated hf_seq_id", seq)
			}
			// Fix same seq to valid 512-rune P
			goodME := baseME()
			goodME["ali_business_params"] = exact512
			goodReq := baseAgg(seq, goodME, "P")
			ok1 := postGateway(t, app, gw, "/v4/trade/payment/create", goodReq)
			wantCode := "00000100"
			if tt == "A_MICROPAY" {
				wantCode = "00000000"
			}
			assertDataCode(t, app, ok1, wantCode)
		}
		// A_NATIVE omitted method_expand entirely with P must also reject
		if tt == "A_NATIVE" {
			badNoME := baseAgg("V25-R06-AGG-ANAT-NOME", nil, "P")
			assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/create", badNoME), "LS200007")
		}
		// Y positive control
		yResp := postGateway(t, app, gw, "/v4/trade/payment/create", baseAgg("V25-R06-AGG-"+tt+"-Y", baseME(), "Y"))
		wantCode := "00000100"
		if tt == "A_MICROPAY" {
			wantCode = "00000000"
		}
		assertDataCode(t, app, yResp, wantCode)
	}

	// 3. Hosting type3 with split_pay_flag=Y (true split): accepts non-empty JSON object string (>512 ok within 2000) OR parsed non-empty object; rejects missing/empty/non-object.
	longSplitParams := `{"activity":"` + strings.Repeat("x", 600) + `"}`
	for _, bc := range []struct {
		name  string
		split map[string]any
	}{
		{"missing", map[string]any{"fq_mer_discount_flag": "P"}},
		{"null", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": nil}},
		{"empty_str", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": ""}},
		{"empty_obj_str", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": "{}"}},
		{"empty_parsed_obj", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": map[string]any{}}},
		{"array", map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": []any{"a"}}},
	} {
		seq := "V25-R06-T3-BAD-" + bc.name
		bad := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": h,
			"pre_order_type": "3", "trans_amt": "10.00", "goods_desc": seq,
			"miniapp_data":   `{"need_scheme":"Y"}`,
			"split_pay_flag": "Y",
			"split_pay_data": compactJSONString(bc.split),
			"alipay_data":    `{"ali_business_params":"{\"wrong\":\"container\"}"}`,
		})
		assertDataCode(t, app, bad, "LS200009")
		if stringValue(bad.Data["pre_order_id"]) != "" {
			t.Fatalf("%s allocated pre_order_id", seq)
		}
	}
	// True split positive controls: JSON object string (>512 chars) AND already-parsed non-empty JSON object
	for _, okCase := range []struct {
		seq string
		val any
	}{
		{"V25-R06-T3-OK-STR", longSplitParams},
		{"V25-R06-T3-OK-OBJ", map[string]any{"local_test_only": "synthetic"}},
	} {
		r := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": okCase.seq, "huifu_id": h,
			"pre_order_type": "3", "trans_amt": "10.00", "goods_desc": okCase.seq,
			"miniapp_data":   `{"need_scheme":"Y"}`,
			"split_pay_flag": "Y",
			"split_pay_data": compactJSONString(map[string]any{"fq_mer_discount_flag": "P", "ali_business_params": okCase.val}),
		})
		assertDataCode(t, app, r, "00000000")
	}
	// Control: split_pay_flag=N does NOT enforce split_pay_data partial discount
	nSplit := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V25-R06-T3-SPLIT-N", "huifu_id": h,
		"pre_order_type": "3", "trans_amt": "10.00", "goods_desc": "split N",
		"miniapp_data":   `{"need_scheme":"Y"}`,
		"split_pay_flag": "N",
		"split_pay_data": `{"fq_mer_discount_flag":"P"}`,
	})
	assertDataCode(t, app, nSplit, "00000000")
}

func TestV25_R07_AggregationQueryClosedAndPendingFunds(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261119"

	checkNonSuccessWechat := func(t *testing.T, label string, q SignedResponse, wantStat string) {
		t.Helper()
		if stringValue(q.Data["trans_stat"]) != wantStat || stringValue(q.Data["trans_amt"]) != "1.00" {
			t.Fatalf("%s stat/amt mismatch: %+v", label, q.Data)
		}
		// Assertion 1 (independent): NO payment success description
		bm := stringValue(q.Data["bank_message"])
		if strings.Contains(bm, "成功") {
			t.Fatalf("%s must not claim success in bank_message: %q", label, bm)
		}
		// Assertion 2 (independent): NO positive channel paid amount
		me, err := parseJSONStringObject(stringValue(q.Data["method_expand"]))
		if err != nil {
			t.Fatalf("%s method_expand parse err: %v", label, err)
		}
		if cf := stringValue(me["cash_fee"]); cf != "" && cf != "0.00" {
			t.Fatalf("%s must not report positive cash_fee: %q", label, cf)
		}
	}

	checkNonSuccessAlipay := func(t *testing.T, label string, q SignedResponse, wantStat string) {
		t.Helper()
		if stringValue(q.Data["trans_stat"]) != wantStat || stringValue(q.Data["trans_amt"]) != "1.00" {
			t.Fatalf("%s stat/amt mismatch: %+v", label, q.Data)
		}
		if strings.Contains(stringValue(q.Data["bank_message"]), "成功") {
			t.Fatalf("%s must not claim success in bank_message: %+v", label, q.Data)
		}
		me, err := parseJSONStringObject(stringValue(q.Data["method_expand"]))
		if err != nil {
			t.Fatalf("%s method_expand parse err: %v", label, err)
		}
		if bpa := stringValue(me["buyer_pay_amount"]); bpa != "" && bpa != "0.00" {
			t.Fatalf("%s buyer_pay_amount=%q", label, bpa)
		}
		if fbl, exists := me["fund_bill_list"]; exists && fbl != nil {
			arr, ok := fbl.([]any)
			if !ok || len(arr) > 0 {
				t.Fatalf("%s non-S fund_bill_list must be omitted or empty, got %+v", label, fbl)
			}
		}
	}

	// 1. P and F (closed) for T_JSAPI and A_JSAPI
	for _, kind := range []string{"T_JSAPI", "A_JSAPI"} {
		seq := "V25-R07-CLOSE-" + kind
		meReq := `{"sub_openid":"sub-open-r07"}`
		if kind == "A_JSAPI" {
			meReq = `{"buyer_id":"2088000000000101"}`
		}
		cr := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": seq,
			"trade_type": kind, "trans_amt": "1.00", "goods_desc": seq,
			"method_expand": meReq,
		})
		assertDataCode(t, app, cr, "00000100")
		hf := stringValue(cr.Data["hf_seq_id"])

		// First query -> P
		qp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		if kind == "T_JSAPI" {
			checkNonSuccessWechat(t, seq+"-P", qp, "P")
		} else {
			checkNonSuccessAlipay(t, seq+"-P", qp, "P")
		}

		// Advance clock 64s, close, closequery -> S
		postAdminJSON(t, app, ctrl, "/__admin/clock/advance", map[string]any{"seconds": 64})
		cl := postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "CL-" + kind,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		assertDataCode(t, app, cl, "00000000")
		postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "CLQ1-" + kind,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		cq2 := postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "CLQ2-" + kind,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		if stringValue(cq2.Data["close_stat"]) != "S" {
			t.Fatalf("%s close_stat=%q", seq, cq2.Data["close_stat"])
		}

		// Query F twice
		for i := 0; i < 2; i++ {
			qf := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
			if kind == "T_JSAPI" {
				checkNonSuccessWechat(t, fmt.Sprintf("%s-F-%d", seq, i), qf, "F")
			} else {
				checkNonSuccessAlipay(t, fmt.Sprintf("%s-F-%d", seq, i), qf, "F")
			}
		}

		// Refund on F order must fail
		rfBad := postGateway(t, app, gw, "/v4/trade/payment/scanpay/refund", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "RF-BAD-" + kind,
			"ord_amt": "0.10", "org_req_date": day, "org_req_seq_id": seq,
		})
		if stringValue(rfBad.Data["resp_code"]) == "00000000" || stringValue(rfBad.Data["resp_code"]) == "00000100" {
			t.Fatalf("%s refund on closed payment must fail: %+v", seq, rfBad.Data)
		}
	}

	// 2. S positive controls (preserve paid 1.00 and success description, and close after S cannot flip S->F)
	for _, kind := range []string{"T_JSAPI", "A_JSAPI"} {
		seq := "V25-R07-OK-" + kind
		meReq := `{"sub_openid":"sub-open-s"}`
		if kind == "A_JSAPI" {
			meReq = `{"buyer_id":"2088000000000102"}`
		}
		cr := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": seq,
			"trade_type": kind, "trans_amt": "1.00", "goods_desc": seq,
			"method_expand": meReq,
		})
		hf := stringValue(cr.Data["hf_seq_id"])
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		if stringValue(qs.Data["trans_stat"]) != "S" {
			t.Fatalf("%s expected S: %+v", seq, qs.Data)
		}
		me, _ := parseJSONStringObject(stringValue(qs.Data["method_expand"]))
		if kind == "T_JSAPI" {
			if stringValue(qs.Data["bank_message"]) != "交易成功" || stringValue(me["cash_fee"]) != "1.00" {
				t.Fatalf("%s S wechat mismatch: bm=%q me=%+v", seq, qs.Data["bank_message"], me)
			}
		} else {
			fbl, ok := me["fund_bill_list"].([]any)
			if !ok || len(fbl) != 1 {
				t.Fatalf("%s S alipay missing fund_bill_list: %+v", seq, me)
			}
			row := fbl[0].(map[string]any)
			if stringValue(row["amount"]) != "1.00" || stringValue(row["real_amount"]) != "1.00" || stringValue(me["buyer_pay_amount"]) != "1.00" {
				t.Fatalf("%s S alipay amounts mismatch: %+v", seq, me)
			}
		}
		// Close after S rejected and S preserved
		postAdminJSON(t, app, ctrl, "/__admin/clock/advance", map[string]any{"seconds": 64})
		clAfterS := postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "CL-S-" + kind,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		assertDataCode(t, app, clAfterS, "23000000")
		qStillS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		if stringValue(qStillS.Data["trans_stat"]) != "S" {
			t.Fatalf("%s S overwritten after rejected close", seq)
		}
	}
}

func TestV25_R08_AlipayLogonIDMaskingLengthAndAttribution(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261119"

	queryS := func(seq, logon string) map[string]any {
		cr := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": seq,
			"trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": seq,
			"method_expand": compactJSONString(map[string]any{"buyer_logon_id": logon}),
		})
		assertDataCode(t, app, cr, "00000100")
		hf := stringValue(cr.Data["hf_seq_id"])
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		q1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		q2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		if stringValue(q1.Data["trans_stat"]) != "S" || stringValue(q1.Data["method_expand"]) != stringValue(q2.Data["method_expand"]) {
			t.Fatalf("%s unstable S query", seq)
		}
		me, err := parseJSONStringObject(stringValue(q1.Data["method_expand"]))
		if err != nil {
			t.Fatalf("%s method_expand parse err: %v", seq, err)
		}
		return me
	}

	// 97, 98, 100 ASCII emails + 100 multibyte email
	for _, size := range []int{97, 98, 100} {
		logon := "a@" + strings.Repeat("b", 40) + "." + strings.Repeat("c", size-51) + ".invalid"
		if utf8.RuneCountInString(logon) != size {
			t.Fatalf("logon size %d != %d", utf8.RuneCountInString(logon), size)
		}
		me := queryS(fmt.Sprintf("V25-R08-%d", size), logon)
		if _, has := me["buyer_id"]; has {
			t.Fatalf("size %d must omit buyer_id", size)
		}
		if _, has := me["buyer_user_id"]; has {
			t.Fatalf("size %d must omit buyer_user_id", size)
		}
		got := stringValue(me["buyer_logon_id"])
		if got == "" || utf8.RuneCountInString(got) > 100 {
			t.Fatalf("size %d invalid masked buyer_logon_id %q (runes=%d)", size, got, utf8.RuneCountInString(got))
		}
		if got == logon || strings.ReplaceAll(got, "*", "") == logon {
			t.Fatalf("size %d masking did not genuinely hide characters: %q", size, got)
		}
	}

	// 100-rune multibyte email (UTF-8 bytes > 200, runes == 100)
	mbLogon := "a@" + strings.Repeat("测", 90) + ".invalid"
	if utf8.RuneCountInString(mbLogon) != 100 {
		t.Fatalf("mbLogon runes=%d", utf8.RuneCountInString(mbLogon))
	}
	meMB := queryS("V25-R08-MB100", mbLogon)
	gotMB := stringValue(meMB["buyer_logon_id"])
	if gotMB == "" || utf8.RuneCountInString(gotMB) > 100 || !utf8.ValidString(gotMB) || strings.ReplaceAll(gotMB, "*", "") == mbLogon {
		t.Fatalf("multibyte 100-rune mask invalid: %q", gotMB)
	}

	// Two distinct 100-rune buyers with sentinel suffixes remain distinguishable
	s1 := "a@" + strings.Repeat("x", 85) + ".alpha.inv"
	s2 := "a@" + strings.Repeat("x", 85) + ".bravo.inv"
	m1 := stringValue(queryS("V25-R08-DIFF-1", s1)["buyer_logon_id"])
	m2 := stringValue(queryS("V25-R08-DIFF-2", s2)["buyer_logon_id"])
	if m1 == m2 {
		t.Fatalf("distinct long buyers collided: %q", m1)
	}

	// 101-rune rejected, query returns LS000004, same seq shortened to 100 succeeds
	logon101 := "a@" + strings.Repeat("b", 40) + "." + strings.Repeat("c", 50) + ".invalid"
	if utf8.RuneCountInString(logon101) != 101 {
		t.Fatalf("expected 101 runes, got %d", utf8.RuneCountInString(logon101))
	}
	bad101 := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V25-R08-101",
		"trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "101",
		"method_expand": compactJSONString(map[string]any{"buyer_logon_id": logon101}),
	})
	assertDataCode(t, app, bad101, "LS200007")
	assertDataCode(t, app, postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V25-R08-101",
	}), "LS000004")
	okShort := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V25-R08-101",
		"trade_type": "A_JSAPI", "trans_amt": "1.00", "goods_desc": "100",
		"method_expand": compactJSONString(map[string]any{"buyer_logon_id": logon101[:100]}),
	})
	assertDataCode(t, app, okShort, "00000100")

	// Short controls & r4 template preserved
	if got := stringValue(queryS("V25-R08-SHORT-EMAIL", "a@b.cn")["buyer_logon_id"]); got != "a***@b.cn" {
		t.Fatalf("short email snapshot drifted: %q", got)
	}
	if got := stringValue(queryS("V25-R08-SHORT-PHONE", "13800138002")["buyer_logon_id"]); got != "138******02" {
		t.Fatalf("short phone snapshot drifted: %q", got)
	}
}

func TestV25_R09_KACStopBusinessClockAndImmutableFirstStop(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	// Controlled UTC business clock starting 3 days in the future from host wall time
	var clockMu sync.Mutex
	curTime := time.Date(2026, 11, 23, 8, 30, 0, 0, time.UTC)
	app.mu.Lock()
	app.nowFn = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curTime
	}
	app.mu.Unlock()
	setTime := func(ts time.Time) {
		clockMu.Lock()
		curTime = ts.UTC()
		clockMu.Unlock()
	}

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_OK"))
	}))
	defer receiver.Close()
	if _, err := app.setRuntimeSubscriptionNotifyTarget(receiver.URL); err != nil {
		t.Fatal(err)
	}

	openBind := func(mpNo, reqDate, billNos string) {
		rOpen := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id": mpNo, "req_date": reqDate, "project_no": "PJ-V25-R09", "template_id": "TPL-V25-R09",
			"multi_period_no": mpNo, "bill_nos": billNos, "card_name": "测试户",
			"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
			"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
			"bank_id":       "ICBC",
		}, nil, false)
		if stringValue(rOpen.Data["resp_code"]) != "00000000" {
			t.Fatalf("open %s failed: %+v", mpNo, rOpen.Data)
		}
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": mpNo}); c != 200 {
			t.Fatalf("bind %s failed: %d %+v", mpNo, c, b)
		}
	}

	// Path 1: direct-first on 2026-11-23, contract stop on 2026-11-24, fresh reads on 2026-11-26
	openBind("V25-R09-DIRECT", "20261123", "V25-D-B1;V25-D-B2")
	// Direct stop on WAIT_RELEASE B2 must fail
	earlyB2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_date": "20261123", "req_seq_id": "D-EARLY-B2", "bill_no": "V25-D-B2",
	}, nil, false)
	if stringValue(earlyB2.Data["resp_code"]) == "00000000" {
		t.Fatalf("direct stop on WAIT_RELEASE must fail: %+v", earlyB2.Data)
	}
	// Direct stop on B1 on 2026-11-23 08:30:00 UTC
	directB1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_date": "20261123", "req_seq_id": "D-STOP-B1", "bill_no": "V25-D-B1",
	}, nil, false)
	if stringValue(directB1.Data["status"]) != "STOP" || stringValue(directB1.Data["stop_time"]) != "20261123083000" {
		t.Fatalf("direct B1 stop_time mismatch: %+v", directB1.Data)
	}
	// Advance to 2026-11-24 09:15:20 UTC -> stop contract
	setTime(time.Date(2026, 11, 24, 9, 15, 20, 0, time.UTC))
	cStop1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_date": "20261124", "req_seq_id": "D-STOP-CONTRACT", "multi_period_no": "V25-R09-DIRECT",
	}, nil, false)
	if stringValue(cStop1.Data["resp_code"]) != "00000000" {
		t.Fatalf("contract stop failed: %+v", cStop1.Data)
	}
	// Advance to 2026-11-26 11:00:00 UTC -> fresh bill/stop reads MUST return each bill's FIRST stop time
	setTime(time.Date(2026, 11, 26, 11, 0, 0, 0, time.UTC))
	readB1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_date": "20261126", "req_seq_id": "D-FRESH-B1", "bill_no": "V25-D-B1",
	}, nil, false)
	readB2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_date": "20261126", "req_seq_id": "D-FRESH-B2", "bill_no": "V25-D-B2",
	}, nil, false)
	if stringValue(readB1.Data["stop_time"]) != "20261123083000" {
		t.Fatalf("B1 first stop_time drifted after contract stop: %+v", readB1.Data)
	}
	if stringValue(readB2.Data["stop_time"]) != "20261124091520" {
		t.Fatalf("B2 contract stop_time did not use business clock: %+v", readB2.Data)
	}

	// Path 2: contract-first with mixed bill states (PORTION_CHARGE + WAIT_RELEASE)
	setTime(time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC))
	openBind("V25-R09-CONTRACT", "20261125", "V25-C-B1;V25-C-B2")
	// Send SMS + partial deduction (3.00 of 10.00) on B1
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "SMS-C-B1", "req_date": "20261125", "bill_no": "V25-C-B1",
		"send_time": "20261125100000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V25-C-B1", "amount": "3.00",
		"req_seq_id": "V25-DED-C1", "sys_seq_id": "V25-SYS-C1", "hf_seq_id": "V25-HF-C1",
	}); c != 200 {
		t.Fatalf("partial deduct failed: %d %+v", c, b)
	}
	// Stop contract on 2026-11-26 14:22:33 UTC
	setTime(time.Date(2026, 11, 26, 14, 22, 33, 0, time.UTC))
	cStop2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_date": "20261126", "req_seq_id": "C-STOP-CONTRACT", "multi_period_no": "V25-R09-CONTRACT",
	}, nil, false)
	if stringValue(cStop2.Data["resp_code"]) != "00000000" {
		t.Fatalf("contract stop 2 failed: %+v", cStop2.Data)
	}
	// Advance to 2026-11-29 -> fresh bill/stop reads on both B1 and B2 must return 20261126142233, and B1 retains paid 3.00
	setTime(time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC))
	for _, bno := range []string{"V25-C-B1", "V25-C-B2"} {
		r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
			"req_date": "20261129", "req_seq_id": "C-FRESH-" + bno, "bill_no": bno,
		}, nil, false)
		if stringValue(r.Data["status"]) != "STOP" || stringValue(r.Data["stop_time"]) != "20261126142233" {
			t.Fatalf("%s expected 20261126142233, got %+v", bno, r.Data)
		}
	}
	bq1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
		"req_date": "20261129", "req_seq_id": "BQ-C-B1", "bill_no": "V25-C-B1",
	}, nil, false)
	if stringValue(bq1.Data["status"]) != "STOP" || stringValue(bq1.Data["charge_amt"]) != "3.00" || stringValue(bq1.Data["wait_charge_amt"]) != "7.00" {
		t.Fatalf("PORTION_CHARGE bill lost paid balance after stop: %+v", bq1.Data)
	}

	// Robustness check: a STOP bill with empty StopTime is pinned once on first read and never drifts across days
	app.mu.Lock()
	app.subBills["V25-C-B2"].StopTime = ""
	app.mu.Unlock()
	setTime(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC))
	pin1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_date": "20261130", "req_seq_id": "PIN-1", "bill_no": "V25-C-B2",
	}, nil, false)
	setTime(time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC))
	pin2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_date": "20261202", "req_seq_id": "PIN-2", "bill_no": "V25-C-B2",
	}, nil, false)
	if stringValue(pin1.Data["stop_time"]) != "20261130120000" || stringValue(pin2.Data["stop_time"]) != "20261130120000" {
		t.Fatalf("fallback StopTime drifted across days: %+v vs %+v", pin1.Data, pin2.Data)
	}
}

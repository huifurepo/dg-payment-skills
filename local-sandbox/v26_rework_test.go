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
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func TestV26_R01_HostingChoicesWirePresenceTypeAndIdempotency(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	m1, m2 := "6666000100000001", "6666000100000002"
	day := "20261120"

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

	// 1. All invalid wire representations must be rejected before allocating pre_order_id or occupying idempotency tuple
	invalidCases := []struct {
		label   string
		reqType string
		value   any
	}{
		{"empty", "M", ""},
		{"whitespace", "M", "   "},
		{"delimiters", "M", " , , "},
		{"null", "M", nil},
		{"array", "M", []any{"U_JSAPI"}},
		{"h5-pc-only", "M", "ONLINE_PAY_B2B"},
		{"pc-h5-only", "P", "Y_H5"},
		{"h5-unknown-and-pc", "M", "FAKE,ONLINE_PAY_B2B"},
		{"unknown-only", "M", "FAKE"},
	}

	for idx, ic := range invalidCases {
		seq := fmt.Sprintf("V26-R01-INV-%d-%s", idx, ic.label)
		badReq := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": m1,
			"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": seq,
			"hosting_data": fmt.Sprintf(`{"project_id":"P","project_title":"T","request_type":%q}`, ic.reqType),
			"trans_type":   ic.value,
			"notify_url":   receiver.URL,
		}
		for attempt := 0; attempt < 2; attempt++ {
			res := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", badReq)
			assertDataCode(t, app, res, "LS200009")
			if stringValue(res.Data["pre_order_id"]) != "" {
				t.Fatalf("%s attempt %d allocated pre_order_id: %+v", seq, attempt, res.Data)
			}
			q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
				"huifu_id": m1, "req_date": day, "req_seq_id": fmt.Sprintf("Q-%s-%d", seq, attempt),
				"org_req_date": day, "org_req_seq_id": seq,
			})
			assertDataCode(t, app, q, "LS000004")
		}

		// Same req_seq_id corrected to valid mixed H5 list ONLINE_PAY_B2C,U_JSAPI must succeed and pick U_JSAPI
		fixReq := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": m1,
			"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": seq,
			"hosting_data": `{"project_id":"P","project_title":"T","request_type":"M"}`,
			"trans_type":   "ONLINE_PAY_B2C,U_JSAPI",
			"notify_url":   receiver.URL,
		}
		okRes := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", fixReq)
		assertDataCode(t, app, okRes, "00000000")
		pid := stringValue(okRes.Data["pre_order_id"])
		if pid == "" {
			t.Fatalf("%s corrected preorder missing pre_order_id", seq)
		}

		// Exact replay preserves pre_order_id
		repRes := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", fixReq)
		assertDataCode(t, app, repRes, "00000000")
		if stringValue(repRes.Data["pre_order_id"]) != pid {
			t.Fatalf("%s replay pre_order_id changed: %q vs %q", seq, repRes.Data["pre_order_id"], pid)
		}

		// Changing explicit list to U_JSAPI (same filtered selection!) must still conflict (original request digest preserved)
		diffValid := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": m1,
			"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": seq,
			"hosting_data": `{"project_id":"P","project_title":"T","request_type":"M"}`,
			"trans_type":   "U_JSAPI",
			"notify_url":   receiver.URL,
		}
		confRes := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", diffValid)
		assertDataCode(t, app, confRes, "LS000006")

		// Sending invalid value for already-created order must conflict and NOT mutate original order
		badAfter := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", badReq)
		assertDataCode(t, app, badAfter, "LS000006")

		// Complete via confirm (even idx) or admin success (odd idx)
		if idx%2 == 0 {
			if c, _ := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s confirm failed: %d", seq, c)
			}
		} else {
			if c, _ := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s admin success failed: %d", seq, c)
			}
		}
		qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": m1, "req_date": day, "req_seq_id": "QS-" + seq,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		if stringValue(qs.Data["trans_stat"]) != "S" || stringValue(qs.Data["pay_type"]) != "U_JSAPI" || stringValue(qs.Data["ref_amt"]) != "1.00" {
			t.Fatalf("%s S query mismatch: %+v", seq, qs.Data)
		}
		mu.Lock()
		rows := notices[m1+"|"+seq]
		mu.Unlock()
		if len(rows) != 1 || stringValue(rows[0]["trans_type"]) != "U_JSAPI" {
			t.Fatalf("%s notify mismatch: %+v", seq, rows)
		}
	}

	// 2. Omitted trans_type control -> default A_JSAPI; cross-merchant same seq allowed
	for _, h := range []string{m1, m2} {
		omit := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": "V26-R01-OMIT", "huifu_id": h,
			"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": "omit",
			"hosting_data": `{"project_id":"P","project_title":"T","request_type":"M"}`,
			"notify_url":   receiver.URL,
		})
		assertDataCode(t, app, omit, "00000000")
		if c, _ := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": stringValue(omit.Data["pre_order_id"])}); c != 200 {
			t.Fatalf("omit %s admin success failed: %d", h, c)
		}
		qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "QS-OMIT-" + h,
			"org_req_date": day, "org_req_seq_id": "V26-R01-OMIT",
		})
		if stringValue(qs.Data["pay_type"]) != "A_JSAPI" || stringValue(qs.Data["trans_stat"]) != "S" {
			t.Fatalf("omit %s query mismatch: %+v", h, qs.Data)
		}
	}
}

func TestV26_R02_HostingChannelFactAndStateAlignment(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261120"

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
		seq := stringValue(d["req_seq_id"])
		mu.Lock()
		notices[seq] = append(notices[seq], d)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
	}))
	defer receiver.Close()

	parseObj := func(t *testing.T, v any) map[string]any {
		t.Helper()
		if v == nil {
			return map[string]any{}
		}
		if m, ok := v.(map[string]any); ok {
			return m
		}
		if s, ok := v.(string); ok && s != "" {
			obj, err := parseJSONStringObject(s)
			if err != nil {
				t.Fatalf("parse json string %q: %v", s, err)
			}
			return obj
		}
		return map[string]any{}
	}

	// 1. Swap T_JSAPI,U_JSAPI vs U_JSAPI,T_JSAPI with both wx_data & unionpay_data across confirm and admin/success
	for _, tc := range []struct {
		seq        string
		transType  string
		wantPay    string
		wantWxCash string
		viaAdmin   bool
	}{
		{"V26-R02-TU-CFM", "T_JSAPI,U_JSAPI", "T_JSAPI", "1.00", false},
		{"V26-R02-TU-ADM", "T_JSAPI,U_JSAPI", "T_JSAPI", "1.00", true},
		{"V26-R02-UT-CFM", "U_JSAPI,T_JSAPI", "U_JSAPI", "", false},
		{"V26-R02-UT-ADM", "U_JSAPI,T_JSAPI", "U_JSAPI", "", true},
	} {
		req := map[string]any{
			"req_date": day, "req_seq_id": tc.seq, "huifu_id": h,
			"pre_order_type": "1", "trans_amt": "1.00", "goods_desc": tc.seq,
			"trans_type":    tc.transType,
			"hosting_data":  `{"project_id":"P","project_title":"T","request_type":"M"}`,
			"wx_data":       `{"attach":"核对+%原单","sub_openid":"sub-open-v26"}`,
			"unionpay_data": `{}`,
			"notify_url":    receiver.URL,
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, pre, "00000000")
		pid := stringValue(pre.Data["pre_order_id"])

		// P state query: never positive cash_fee, never success bank_code/bank_desc
		qp := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "QP-" + tc.seq,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		if stringValue(qp.Data["trans_stat"]) != "P" || stringValue(qp.Data["pay_type"]) != tc.wantPay {
			t.Fatalf("%s P query stat/pay mismatch: %+v", tc.seq, qp.Data)
		}
		if strings.Contains(stringValue(qp.Data["bank_code"]), "SUCCESS") || strings.Contains(stringValue(qp.Data["bank_desc"]), "成功") {
			t.Fatalf("%s P query claimed success: code=%q desc=%q", tc.seq, qp.Data["bank_code"], qp.Data["bank_desc"])
		}
		pWx := parseObj(t, qp.Data["wx_response"])
		if cf := stringValue(pWx["cash_fee"]); cf != "" && cf != "0.00" {
			t.Fatalf("%s P query positive wx cash_fee: %+v", tc.seq, pWx)
		}

		// Transition to S
		if tc.viaAdmin {
			if c, _ := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s admin success failed: %d", tc.seq, c)
			}
		} else {
			if c, _ := postAdminJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pid}); c != 200 {
				t.Fatalf("%s confirm failed: %d", tc.seq, c)
			}
		}
		qs := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "QS-" + tc.seq,
			"org_req_date": day, "org_req_seq_id": tc.seq,
		})
		if stringValue(qs.Data["trans_stat"]) != "S" || stringValue(qs.Data["pay_type"]) != tc.wantPay || stringValue(qs.Data["ref_amt"]) != "1.00" {
			t.Fatalf("%s S query mismatch: %+v", tc.seq, qs.Data)
		}
		if _, isStr := qs.Data["wx_response"].(string); !isStr {
			t.Fatalf("%s S query wx_response must be JSON string, got %T", tc.seq, qs.Data["wx_response"])
		}
		sWx := parseObj(t, qs.Data["wx_response"])
		if stringValue(sWx["cash_fee"]) != tc.wantWxCash {
			t.Fatalf("%s S query wx cash_fee=%q want %q (wx=%+v)", tc.seq, sWx["cash_fee"], tc.wantWxCash, sWx)
		}
		if tc.wantPay == "T_JSAPI" && (stringValue(sWx["attach"]) != "核对+%原单" || stringValue(sWx["sub_openid"]) != "sub-open-v26") {
			t.Fatalf("%s T_JSAPI lost attach/sub_openid: %+v", tc.seq, sWx)
		}

		// Manual resend success
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/deliver", map[string]any{
			"channel": "notify", "entity_type": "payment", "kind": "hosting",
			"huifu_id": h, "req_date": day, "req_seq_id": tc.seq, "outcome": "success",
		}); c != 200 || b["ok"] != true {
			t.Fatalf("%s manual resend failed: %d %+v", tc.seq, c, b)
		}
		mu.Lock()
		rows := notices[tc.seq]
		mu.Unlock()
		if len(rows) != 2 {
			t.Fatalf("%s want 2 notices (auto+manual), got %d", tc.seq, len(rows))
		}
		for ni, n := range rows {
			if stringValue(n["trans_type"]) != tc.wantPay {
				t.Fatalf("%s notice[%d] trans_type=%q want %q", tc.seq, ni, n["trans_type"], tc.wantPay)
			}
			nWx, isObj := n["wx_response"].(map[string]any)
			if !isObj {
				t.Fatalf("%s type1 notice[%d] wx_response must be Object, got %T", tc.seq, ni, n["wx_response"])
			}
			if stringValue(nWx["cash_fee"]) != tc.wantWxCash {
				t.Fatalf("%s notice[%d] wx cash_fee=%q want %q (wx=%+v)", tc.seq, ni, nWx["cash_fee"], tc.wantWxCash, nWx)
			}
		}
	}

	// 2. Unpaid type1 (T_JSAPI) and type3 (T_MINIAPP): P, P replay, close->F, F query, F replay must have 0.00 cash_fee & non-success P desc
	for _, ptype := range []string{"1", "3"} {
		seq := "V26-R02-UNPAID-T" + ptype
		req := map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": h,
			"pre_order_type": ptype, "trans_amt": "1.00", "goods_desc": seq,
			"wx_data": `{"attach":"未付原单"}`,
		}
		if ptype == "1" {
			req["trans_type"] = "T_JSAPI"
			req["hosting_data"] = `{"project_id":"P","project_title":"T","request_type":"M"}`
		} else {
			req["miniapp_data"] = `{"need_scheme":"N"}`
		}
		pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		assertDataCode(t, app, pre, "00000000")
		repP := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		qp := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "QP-" + seq,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		for label, d := range map[string]map[string]any{"pre": pre.Data, "repP": repP.Data, "qp": qp.Data} {
			wx := parseObj(t, d["wx_response"])
			if stringValue(wx["cash_fee"]) != "0.00" {
				t.Fatalf("%s %s P wx cash_fee=%q want 0.00", seq, label, wx["cash_fee"])
			}
		}
		if stringValue(qp.Data["bank_code"]) != "PROCESSING" || stringValue(qp.Data["bank_desc"]) != "交易处理中" || stringValue(qp.Data["ref_amt"]) != "0.00" {
			t.Fatalf("%s P query bank/ref mismatch: %+v", seq, qp.Data)
		}
		cl := postGateway(t, app, gw, "/v2/trade/hosting/payment/close", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "CL-" + seq,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		assertDataCode(t, app, cl, "00000000")
		qf := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": "QF-" + seq,
			"org_req_date": day, "org_req_seq_id": seq,
		})
		repF := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req)
		if stringValue(qf.Data["trans_stat"]) != "F" || stringValue(qf.Data["bank_code"]) != "CLOSED" || stringValue(qf.Data["ref_amt"]) != "0.00" || stringValue(qf.Data["trans_amt"]) != "1.00" {
			t.Fatalf("%s F query mismatch: %+v", seq, qf.Data)
		}
		for label, d := range map[string]map[string]any{"qf": qf.Data, "repF": repF.Data} {
			wx := parseObj(t, d["wx_response"])
			if stringValue(wx["cash_fee"]) != "0.00" {
				t.Fatalf("%s %s F wx cash_fee=%q want 0.00", seq, label, wx["cash_fee"])
			}
		}
	}
}

func TestV26_R03_CLIReplayPersistentIdentityAndProfiles(t *testing.T) {
	tmp := t.TempDir()
	xdgDir := filepath.Join(tmp, "xdg")
	t.Setenv("XDG_STATE_HOME", xdgDir)
	explicitDir := filepath.Join(tmp, "explicit-data")
	otherDir := filepath.Join(tmp, "other-data")

	// Export credentials for 3 distinct identities:
	// (1) default XDG synthetic, (2) explicitDir official-demo, (3) explicitDir synthetic, (4) otherDir official-demo
	loadPub := func(dataDir, profile string) (*CredentialSet, string) {
		creds, err := loadOrCreateCredentialsProfile(dataDir, false, profile)
		if err != nil {
			t.Fatalf("load creds (%s, %s): %v", dataDir, profile, err)
		}
		return creds, publicKeyFingerprint(creds.GatewayPublic)
	}
	xdgSynth, fpXdg := loadPub(defaultDataDir(), "")
	expOff, fpExpOff := loadPub(explicitDir, "official-demo")
	expSynth, fpExpSynth := loadPub(explicitDir, "")
	otherOff, fpOtherOff := loadPub(otherDir, "official-demo")

	fps := map[string]bool{fpXdg: true, fpExpOff: true, fpExpSynth: true, fpOtherOff: true}
	if len(fps) != 4 {
		t.Fatalf("expected 4 distinct gateway key fingerprints, got %v", []string{fpXdg, fpExpOff, fpExpSynth, fpOtherOff})
	}

	// Verify both default XDG/synthetic and explicitDir/official-demo across aggregation notify + 5 KAC types,
	// including 503 -> 200 retry with identical signed payload bytes and exact ACK / RECV_ORD_ID prefix
	configs := []struct {
		name    string
		flags   []string
		creds   *CredentialSet
		wrong   *CredentialSet
	}{
		{"xdg-synthetic", nil, xdgSynth, expOff},
		{"explicit-official", []string{"--data-dir", explicitDir, "--credential-profile", "official-demo"}, expOff, expSynth},
		{"other-official", []string{"--data-dir", otherDir, "--credential-profile", "official-demo"}, otherOff, expOff},
	}

	for _, cfg := range configs {
		for _, kindCase := range []struct {
			kind    string
			msgType string
			isKAC   bool
		}{
			{"notify", "", false},
			{"subscription-notify", "BindCard", true},
			{"subscription-notify", "BillRelease", true},
			{"subscription-notify", "AutomaticDeduction", true},
			{"subscription-notify", "InPreRefund", true},
			{"subscription-notify", "IcsAutoRefund", true},
		} {
			var attemptCount int32
			var seenRaw []string
			var seenSig []string
			var mu sync.Mutex
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = r.ParseForm()
				raw := r.Form.Get("resp_data")
				sig := r.Form.Get("sign")
				if err := verifyRaw(raw, sig, cfg.creds.GatewayPublic); err != nil {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte("bad-sig"))
					return
				}
				if err := verifyRaw(raw, sig, cfg.wrong.GatewayPublic); err == nil {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte("wrong-key-accepted"))
					return
				}
				if err := verifyRaw(raw+" ", sig, cfg.creds.GatewayPublic); err == nil {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte("tampered-accepted"))
					return
				}
				if !kindCase.isKAC {
					if r.Form.Get("resp_code") != "00000000" || strings.TrimSpace(r.Form.Get("resp_desc")) == "" {
						w.WriteHeader(http.StatusUnprocessableEntity)
						_, _ = w.Write([]byte("missing-outer-4keys"))
						return
					}
				}
				mu.Lock()
				seenRaw = append(seenRaw, raw)
				seenSig = append(seenSig, sig)
				mu.Unlock()
				n := atomic.AddInt32(&attemptCount, 1)
				if n == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					_, _ = w.Write([]byte("temporary-503"))
					return
				}
				var decoded map[string]any
				_ = json.Unmarshal([]byte(raw), &decoded)
				w.WriteHeader(http.StatusOK)
				if kindCase.isKAC {
					_, _ = w.Write([]byte("RECV_ORD_IDv26prefix"))
				} else {
					if stringValue(decoded["trans_type"]) == "" {
						t.Errorf("%s agg replay missing trans_type: %s", cfg.name, raw)
					}
					_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
				}
			}))
			reportDir := filepath.Join(tmp, "rep-"+cfg.name+"-"+kindCase.kind+"-"+kindCase.msgType)
			args := []string{"replay", "--kind", kindCase.kind, "--target", srv.URL + "/cb", "--attempts", "3", "--retry-ms", "0", "--report-dir", reportDir}
			if kindCase.msgType != "" {
				args = append(args, "--msg-type", kindCase.msgType)
			}
			args = append(args, cfg.flags...)
			err := run(args)
			srv.Close()
			if err != nil {
				t.Fatalf("%s %s %s replay failed: %v", cfg.name, kindCase.kind, kindCase.msgType, err)
			}
			if len(seenRaw) != 2 || seenRaw[0] != seenRaw[1] || seenSig[0] != seenSig[1] {
				t.Fatalf("%s %s %s retry payload/sig unstable: count=%d", cfg.name, kindCase.kind, kindCase.msgType, len(seenRaw))
			}
		}
	}

	// Omitting --report-dir must NOT create runs/ under data-dir while still reusing persisted credentials
	noRepDir := filepath.Join(tmp, "no-report-data")
	var verifiedNoRep bool
	noRepCreds, err := loadOrCreateCredentialsProfile(noRepDir, false, "official-demo")
	if err != nil {
		t.Fatal(err)
	}
	srvNoRep := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if verifyRaw(r.Form.Get("resp_data"), r.Form.Get("sign"), noRepCreds.GatewayPublic) == nil {
			verifiedNoRep = true
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("RECV_ORD_IDok"))
			return
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
	}))
	defer srvNoRep.Close()
	if err := run([]string{"replay", "--kind", "subscription-notify", "--msg-type", "BindCard", "--data-dir", noRepDir, "--credential-profile", "official-demo", "--target", srvNoRep.URL, "--retry-ms", "0"}); err != nil {
		t.Fatalf("no-report replay failed: %v", err)
	}
	if !verifiedNoRep {
		t.Fatal("no-report replay did not sign with persisted official-demo key")
	}
	if _, err := os.Stat(filepath.Join(noRepDir, "runs")); !os.IsNotExist(err) {
		t.Fatalf("replay without --report-dir unexpectedly created runs/ dir: %v", err)
	}

	// Exhausted rejection must return non-zero error
	rejectSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte("reject"))
	}))
	defer rejectSrv.Close()
	if err := run([]string{"replay", "--kind", "notify", "--data-dir", explicitDir, "--credential-profile", "official-demo", "--target", rejectSrv.URL, "--attempts", "2", "--retry-ms", "0", "--report-dir", filepath.Join(tmp, "reject-rep")}); err == nil {
		t.Fatal("exhausted rejection unexpectedly succeeded")
	}

	// Original fingerprints must be unchanged after all replays
	_, fpXdgAfter := loadPub(defaultDataDir(), "")
	_, fpExpOffAfter := loadPub(explicitDir, "official-demo")
	if fpXdgAfter != fpXdg || fpExpOffAfter != fpExpOff {
		t.Fatal("replay altered persisted credentials")
	}
}

func TestV26_R04_AlipayBuyerLogonIDMaskingStructural(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	h := "6666000100000001"
	day := "20261120"

	queryLogon := func(seq, logon string) map[string]any {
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
			t.Fatalf("%s unstable query: %+v vs %+v", seq, q1.Data, q2.Data)
		}
		me, err := parseJSONStringObject(stringValue(q1.Data["method_expand"]))
		if err != nil {
			t.Fatalf("%s parse method_expand: %v", seq, err)
		}
		if _, has := me["buyer_id"]; has {
			t.Fatalf("%s must omit buyer_id", seq)
		}
		if _, has := me["buyer_user_id"]; has {
			t.Fatalf("%s must omit buyer_user_id", seq)
		}
		return me
	}

	makeSegmented := func(size int, front, back string, filler rune) string {
		// Format: "a@" + front + "." + repeat(filler, mid) + "." + back
		prefix := "a@" + front + "."
		suffix := "." + back
		midLen := size - utf8.RuneCountInString(prefix) - utf8.RuneCountInString(suffix)
		if midLen < 1 {
			t.Fatalf("midLen=%d for size=%d", midLen, size)
		}
		return prefix + strings.Repeat(string(filler), midLen) + suffix
	}

	for _, size := range []int{32, 64, 65, 97, 98, 100} {
		g1 := makeSegmented(size, "p1alpha", "s1.inv", 'q')
		g2 := makeSegmented(size, "p2bravo", "s2.inv", '测')
		if utf8.RuneCountInString(g1) != size || utf8.RuneCountInString(g2) != size {
			t.Fatalf("size %d mismatch: %d / %d", size, utf8.RuneCountInString(g1), utf8.RuneCountInString(g2))
		}
		m1 := stringValue(queryLogon(fmt.Sprintf("V26-R04-G1-%d", size), g1)["buyer_logon_id"])
		m2 := stringValue(queryLogon(fmt.Sprintf("V26-R04-G2-%d", size), g2)["buyer_logon_id"])
		for tag, pair := range map[string][2]string{"g1": {g1, m1}, "g2": {g2, m2}} {
			raw, masked := pair[0], pair[1]
			if masked == "" || !utf8.ValidString(masked) || utf8.RuneCountInString(masked) > 100 {
				t.Fatalf("size %d %s invalid mask %q", size, tag, masked)
			}
			if masked == raw || strings.ReplaceAll(masked, "*", "") == raw {
				t.Fatalf("size %d %s mask restorable by stripping *: raw=%q masked=%q", size, tag, raw, masked)
			}
		}
		if m1 == m2 {
			t.Fatalf("size %d two distinct buyers collided: %q", size, m1)
		}
	}

	// Ultra-short structural exception preserved generically (not hardcoded to a@b.cn)
	for raw, want := range map[string]string{
		"a@b.cn":      "a***@b.cn",
		"x@y.de":      "x***@y.de",
		"13800138002": "138******02",
	} {
		got := stringValue(queryLogon("V26-R04-EX-"+strings.ReplaceAll(raw, "@", "_"), raw)["buyer_logon_id"])
		if got != want {
			t.Fatalf("raw=%q got=%q want=%q", raw, got, want)
		}
	}
	// Non-ultra-short single-rune local emails must genuinely hide characters
	for _, raw := range []string{"a@bb.cn", "a@b.com", "a@sub.b.cn", "a@xy"} {
		got := stringValue(queryLogon("V26-R04-NS-"+strings.ReplaceAll(raw, "@", "_"), raw)["buyer_logon_id"])
		if got == raw || strings.ReplaceAll(got, "*", "") == raw {
			t.Fatalf("non-ultra-short %q was restorable: %q", raw, got)
		}
	}
}

func TestV26_R05_AggregationReplayCurrentCash(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	h := "6666000100000001"
	day := "20261120"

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
		seq := stringValue(d["req_seq_id"])
		mu.Lock()
		notices[seq] = append(notices[seq], d)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + seq))
	}))
	defer receiver.Close()

	for _, trade := range []string{"T_JSAPI", "T_MINIAPP", "T_APP"} {
		seq := "V26-R05-" + trade
		req := map[string]any{
			"huifu_id": h, "req_date": day, "req_seq_id": seq,
			"trade_type": trade, "trans_amt": "1.00", "goods_desc": seq,
			"notify_url": receiver.URL,
		}
		if trade == "T_JSAPI" || trade == "T_MINIAPP" {
			req["method_expand"] = `{"sub_openid":"sub-open-r05"}`
		}
		c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, c1, "00000100")
		hf := stringValue(c1.Data["hf_seq_id"])
		payInfo := stringValue(c1.Data["pay_info"])
		c2P := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		for tag, d := range map[string]map[string]any{"create-P": c1.Data, "replay-P": c2P.Data} {
			wx, err := parseJSONStringObject(stringValue(d["wx_response"]))
			if err != nil || stringValue(wx["cash_fee"]) != "0.00" {
				t.Fatalf("%s %s expected cash_fee=0.00, got %+v", seq, tag, d["wx_response"])
			}
		}
		// Advance to S
		postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": h, "hf_seq_id": hf})
		if stringValue(qs.Data["trans_stat"]) != "S" {
			t.Fatalf("%s expected S: %+v", seq, qs.Data)
		}
		qME, _ := parseJSONStringObject(stringValue(qs.Data["method_expand"]))
		if stringValue(qME["cash_fee"]) != "1.00" {
			t.Fatalf("%s S query cash_fee=%q", seq, qME["cash_fee"])
		}
		// Multiple idempotent create replays after S must report S + cash_fee=1.00 + stable hf_seq_id/pay_info
		for i := 0; i < 2; i++ {
			cS := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			assertDataCode(t, app, cS, "00000000")
			if stringValue(cS.Data["hf_seq_id"]) != hf || stringValue(cS.Data["pay_info"]) != payInfo || stringValue(cS.Data["trans_stat"]) != "S" {
				t.Fatalf("%s S replay[%d] identity/state drifted: %+v", seq, i, cS.Data)
			}
			wxS, err := parseJSONStringObject(stringValue(cS.Data["wx_response"]))
			if err != nil || stringValue(wxS["cash_fee"]) != "1.00" {
				t.Fatalf("%s S replay[%d] wx cash_fee=%q want 1.00", seq, i, wxS["cash_fee"])
			}
		}
		// Stored initial creation snapshot must remain unmutated (0.00)
		app.mu.Lock()
		stored := app.lookupPaymentByTupleLocked("aggregation", h, day, seq)
		storedWx, _ := parseJSONStringObject(stringValue(stored.ChannelResponse["wx_response"]))
		app.mu.Unlock()
		if stringValue(storedWx["cash_fee"]) != "0.00" {
			t.Fatalf("%s stored creation snapshot mutated: %+v", seq, storedWx)
		}
		mu.Lock()
		ns := notices[seq]
		mu.Unlock()
		if len(ns) != 1 {
			t.Fatalf("%s expected exactly 1 notice, got %d", seq, len(ns))
		}
	}

	// Unpaid close -> F -> create replay keeps trans_amt=1.00 and cash_fee=0.00
	fReq := map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V26-R05-CLOSED",
		"trade_type": "T_JSAPI", "trans_amt": "1.00", "goods_desc": "closed",
		"method_expand": `{"sub_openid":"sub-open-f"}`,
	}
	postGateway(t, app, gw, "/v4/trade/payment/create", fReq)
	postAdminJSON(t, app, ctrl, "/__admin/clock/advance", map[string]any{"seconds": 65})
	postGateway(t, app, gw, "/v2/trade/payment/scanpay/close", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V26-R05-CL", "org_req_date": day, "org_req_seq_id": "V26-R05-CLOSED",
	})
	postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V26-R05-CLQ1", "org_req_date": day, "org_req_seq_id": "V26-R05-CLOSED",
	})
	postGateway(t, app, gw, "/v2/trade/payment/scanpay/closequery", map[string]any{
		"huifu_id": h, "req_date": day, "req_seq_id": "V26-R05-CLQ2", "org_req_date": day, "org_req_seq_id": "V26-R05-CLOSED",
	})
	fRep := postGateway(t, app, gw, "/v4/trade/payment/create", fReq)
	fWx, _ := parseJSONStringObject(stringValue(fRep.Data["wx_response"]))
	if stringValue(fRep.Data["trans_stat"]) != "F" || stringValue(fRep.Data["trans_amt"]) != "1.00" || stringValue(fWx["cash_fee"]) != "0.00" {
		t.Fatalf("closed F replay mismatch: %+v", fRep.Data)
	}
}

func TestV26_R06_KACReplaySamplesAndPrefixACK(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	dateRe := regexp.MustCompile(`^\d{8}$`)
	dtRe := regexp.MustCompile(`^\d{14}$`)

	// 1. BindCard (T93)
	bc, _, err := app.replaySubscriptionNotifyPayload(subNotifyMsgBindCard)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"msg_type", "resp_code", "req_seq_id", "req_date", "bind_card_mask", "bank_name", "bind_card_time", "bind_status", "project_no", "user_no", "multi_period_name", "multi_period_no"} {
		if stringValue(bc[k]) == "" {
			t.Fatalf("BindCard missing required %s: %+v", k, bc)
		}
	}
	if !dtRe.MatchString(stringValue(bc["bind_card_time"])) || stringValue(bc["bind_status"]) != "S" {
		t.Fatalf("BindCard invalid time/status: %+v", bc)
	}
	details, ok := bc["multi_period_info_details"].([]any)
	if !ok || len(details) == 0 {
		t.Fatalf("BindCard fixed-period sample missing multi_period_info_details array: %+v", bc)
	}

	// 2. AutomaticDeduction (T100)
	ad, _, err := app.replaySubscriptionNotifyPayload(subNotifyMsgDeduction)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"msg_type", "resp_code", "req_seq_id", "req_date", "project_no", "user_no", "multi_period_name", "multi_period_no", "bill_no", "pay_status", "pay_amt"} {
		if stringValue(ad[k]) == "" {
			t.Fatalf("AutomaticDeduction missing required %s: %+v", k, ad)
		}
	}
	for _, extra := range []string{"bill_name", "bill_amt", "pay_time", "dc_type"} {
		if _, has := ad[extra]; has {
			t.Fatalf("AutomaticDeduction has non-T100 extra %s: %+v", extra, ad)
		}
	}

	// 3. BillRelease (T109)
	br, _, err := app.replaySubscriptionNotifyPayload(subNotifyMsgRelease)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"msg_type", "resp_code", "req_seq_id", "req_date", "project_no", "user_no", "bill_amt", "bill_release_date", "payment_due_date", "bill_end_date", "multi_period_no"} {
		if stringValue(br[k]) == "" {
			t.Fatalf("BillRelease missing required %s: %+v", k, br)
		}
	}
	if stringValue(br["bill_status"]) == "WAIT_PAY" || (stringValue(br["bill_status"]) != "WAIT_CHARGE" && stringValue(br["bill_status"]) != "WAIT_RELEASE") {
		t.Fatalf("BillRelease invalid bill_status=%q", br["bill_status"])
	}
	relD, dueD, endD := stringValue(br["bill_release_date"]), stringValue(br["payment_due_date"]), stringValue(br["bill_end_date"])
	if !dateRe.MatchString(relD) || !dateRe.MatchString(dueD) || !dateRe.MatchString(endD) || relD > dueD || dueD > endD {
		t.Fatalf("BillRelease invalid calendar dates: rel=%s due=%s end=%s", relD, dueD, endD)
	}

	// 4. InPreRefund (T116)
	ipr, _, err := app.replaySubscriptionNotifyPayload(subNotifyMsgInPreRef)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"msg_type", "resp_code", "req_seq_id", "req_date", "project_no", "user_no", "pay_status", "pay_amt", "finish_time"} {
		if stringValue(ipr[k]) == "" {
			t.Fatalf("InPreRefund missing required %s: %+v", k, ipr)
		}
	}
	if _, hasPayTime := ipr["pay_time"]; hasPayTime {
		t.Fatalf("InPreRefund must not use pay_time: %+v", ipr)
	}
	if !dtRe.MatchString(stringValue(ipr["finish_time"])) {
		t.Fatalf("InPreRefund invalid finish_time: %+v", ipr)
	}
	billInfos, ok := ipr["bill_infos"].([]any)
	if !ok || len(billInfos) == 0 {
		t.Fatalf("InPreRefund bill_infos must be non-empty JSON object array: %T %+v", ipr["bill_infos"], ipr)
	}
	bi0, ok := billInfos[0].(map[string]any)
	if !ok || stringValue(bi0["bill_no"]) == "" || stringValue(bi0["multi_period_no"]) == "" {
		t.Fatalf("InPreRefund bill_infos[0] invalid: %+v", billInfos[0])
	}

	// 5. IcsAutoRefund (T183)
	ics, _, err := app.replaySubscriptionNotifyPayload(subNotifyMsgIcsRef)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"msg_type", "resp_code", "req_seq_id", "req_date", "hf_req_id", "org_hf_req_id", "ticket_id", "trans_stat", "ord_amt", "remark"} {
		if stringValue(ics[k]) == "" {
			t.Fatalf("IcsAutoRefund missing required %s: %+v", k, ics)
		}
	}
	if !dtRe.MatchString(stringValue(ics["ticket_create_time"])) {
		t.Fatalf("IcsAutoRefund invalid ticket_create_time: %+v", ics)
	}

	// 6. KAC ACK controls: 200+RECV_ORD_IDfixture passes; 200+OK and 503+RECV_ORD_IDfixture fail
	for _, ac := range []struct {
		code   int
		body   string
		wantOK bool
	}{
		{http.StatusOK, "RECV_ORD_IDfixture", true},
		{http.StatusOK, "OK", false},
		{http.StatusServiceUnavailable, "RECV_ORD_IDfixture", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(ac.code)
			_, _ = w.Write([]byte(ac.body))
		}))
		app.notifyMaxAttempt = 1
		_, derr := app.deliverKACNotification("E1", srv.URL, br, false)
		srv.Close()
		if ac.wantOK && derr != nil {
			t.Fatalf("ACK %d %q unexpectedly failed: %v", ac.code, ac.body, derr)
		}
		if !ac.wantOK && derr == nil {
			t.Fatalf("ACK %d %q unexpectedly succeeded", ac.code, ac.body)
		}
	}
}

func TestV26_R07_UsageWebhookKeyLiteralAndShortKeyReject(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	rawUsage, err := os.ReadFile("USAGE.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(rawUsage)
	start := strings.Index(text, "## 重放通知")
	end := strings.Index(text, "## 清理数据")
	if start < 0 || end <= start {
		t.Fatal("USAGE.md missing ## 重放通知 .. ## 清理数据 section")
	}
	section := text[start:end]
	re := regexp.MustCompile("(?s)```bash\\n(.*?)\\n```")
	matches := re.FindAllStringSubmatch(section, -1)
	if len(matches) != 3 {
		t.Fatalf("expected 3 bash blocks in ## 重放通知, got %d", len(matches))
	}
	webhookBlock := strings.ReplaceAll(matches[2][1], "\\\n", " ")
	fields := strings.Fields(webhookBlock)
	var literalKey string
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == "--webhook-endpoint-key" {
			literalKey = fields[i+1]
			break
		}
	}
	if len(literalKey) != 32 {
		t.Fatalf("USAGE.md literal webhook key %q length=%d, want 32", literalKey, len(literalKey))
	}

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		body, _ := io.ReadAll(r.Body)
		sum := md5.Sum(append(body, []byte(literalKey)...))
		wantSign := strings.ToUpper(hex.EncodeToString(sum[:]))
		if r.URL.Query().Get("sign") != wantSign {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	// Exact literal key succeeds
	if err := run([]string{"replay", "--kind", "webhook", "--target", srv.URL + "/webhook", "--webhook-endpoint-key", literalKey, "--report-dir", filepath.Join(t.TempDir(), "wh-ok")}); err != nil {
		t.Fatalf("literal USAGE webhook key failed: %v", err)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("expected 1 webhook HTTP hit, got %d", hits)
	}

	// Old 23-char key must fail with exit code 2 and ZERO HTTP requests
	err = run([]string{"replay", "--kind", "webhook", "--target", srv.URL + "/webhook", "--webhook-endpoint-key", "local-test-endpoint-key", "--report-dir", filepath.Join(t.TempDir(), "wh-bad")})
	if err == nil || exitCode(err) != 2 {
		t.Fatalf("23-char key expected exit code 2, got err=%v code=%d", err, exitCode(err))
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("23-char key must make zero HTTP hits, got total %d", hits)
	}
}

func TestV26_R08_KACRefundUTCClockD1D2D3(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var clockMu sync.Mutex
	cur := time.Date(2026, 11, 24, 6, 30, 0, 0, time.UTC) // D1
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

	var mu sync.Mutex
	type rec struct {
		raw     string
		sha256  string
		payload map[string]any
	}
	byMsg := map[string][]rec{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
		if err := verifyRaw(raw, r.Form.Get("sign"), app.creds.GatewayPublic); err != nil {
			w.WriteHeader(http.StatusUnprocessableEntity)
			return
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		sum := sha256.Sum256([]byte(raw))
		mu.Lock()
		byMsg[stringValue(d["msg_type"])] = append(byMsg[stringValue(d["msg_type"])], rec{
			raw: raw, sha256: hex.EncodeToString(sum[:]), payload: d,
		})
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_R08"))
	}))
	defer srv.Close()
	if _, err := app.setRuntimeSubscriptionNotifyTarget(srv.URL); err != nil {
		t.Fatal(err)
	}

	// D1: open, bind, sms, deduct 3.00
	d1 := "20261124"
	openR := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "V26-R08-OPEN", "req_date": d1, "project_no": "PJ-R08", "template_id": "TPL-R08",
		"multi_period_no": "V26-R08-MP", "bill_nos": "V26-R08-B1", "card_name": "测试户",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"bank_id":       "ICBC",
	}, nil, false)
	if stringValue(openR.Data["resp_code"]) != "00000000" {
		t.Fatalf("open failed: %+v", openR.Data)
	}
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": "V26-R08-MP"}); c != 200 {
		t.Fatalf("bind failed: %d %+v", c, b)
	}
	smsR := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "V26-R08-SMS", "req_date": d1, "bill_no": "V26-R08-B1",
		"send_time": d1 + "063000", "sms_notification_type": "1", "status": "S", "msg_body": "提醒",
		"user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
	}, nil, false)
	if stringValue(smsR.Data["resp_code"]) != "00000000" {
		t.Fatalf("sms failed: %+v", smsR.Data)
	}
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "V26-R08-B1", "amount": "3.00", "req_seq_id": "V26-R08-DED",
	}); c != 200 {
		t.Fatalf("deduct failed: %d %+v", c, b)
	}

	// D2: 2026-11-25 08:15:30 UTC -> background InPreRefund 1.00 & ICS 1.00
	d2Time := time.Date(2026, 11, 25, 8, 15, 30, 0, time.UTC)
	setUTC(d2Time)
	d2 := "20261125"
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "bill_no": "V26-R08-B1", "amount": "1.00", "req_seq_id": "V26-R08-BG1",
	}); c != 200 {
		t.Fatalf("bg refund failed: %d %+v", c, b)
	}
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "V26-R08-B1", "amount": "1.00", "req_seq_id": "V26-R08-ICS1",
	}); c != 200 {
		t.Fatalf("ics refund failed: %d %+v", c, b)
	}

	// D3: 2026-11-26 11:20:40 UTC -> redeliver old seqs with duplicate=true, fresh refund/query on D3
	d3Time := time.Date(2026, 11, 26, 11, 20, 40, 0, time.UTC)
	setUTC(d3Time)
	d3 := "20261126"
	for _, item := range [][2]string{{"InPreRefund", "V26-R08-BG1"}, {"IcsAutoRefund", "V26-R08-ICS1"}} {
		if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": item[0], "bill_no": "V26-R08-B1", "amount": "1.00", "req_seq_id": item[1], "duplicate": true,
		}); c != 200 {
			t.Fatalf("D3 dup %s failed: %d %+v", item[1], c, b)
		}
		rq := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
			"req_seq_id": "Q-D3-" + item[1], "req_date": d3, "refund_seq_id": item[1],
		}, nil, false)
		if stringValue(rq.Data["resp_code"]) != "00000000" || stringValue(rq.Data["req_date"]) != d3 || stringValue(rq.Data["org_req_date"]) != d2 || stringValue(rq.Data["org_req_seq_id"]) != item[1] {
			t.Fatalf("D3 refund/query %s date mismatch: %+v", item[1], rq.Data)
		}
	}

	mu.Lock()
	bgRows := append([]rec(nil), byMsg[subNotifyMsgInPreRef]...)
	icsRows := append([]rec(nil), byMsg[subNotifyMsgIcsRef]...)
	mu.Unlock()
	if len(bgRows) != 2 || bgRows[0].sha256 != bgRows[1].sha256 || stringValue(bgRows[0].payload["req_date"]) != d2 || stringValue(bgRows[0].payload["finish_time"]) != "20261125081530" {
		t.Fatalf("BG D2/D3 mismatch: %+v", bgRows)
	}
	if len(icsRows) != 2 || icsRows[0].sha256 != icsRows[1].sha256 || stringValue(icsRows[0].payload["req_date"]) != d2 || stringValue(icsRows[0].payload["ticket_create_time"]) != "20261125081530" {
		t.Fatalf("ICS D2/D3 mismatch: %+v", icsRows)
	}

	// Verify refunded = 200 fen, remaining refundable = 100 fen, then create a brand new D3 refund for remaining 1.00
	app.mu.Lock()
	bill := app.subBills["V26-R08-B1"]
	refundedFen := bill.RefundedFen
	availFen := app.availableSubRefundFenLocked(bill, "")
	app.mu.Unlock()
	if refundedFen != 200 || availFen != 100 {
		t.Fatalf("after D3 duplicates refunded=%d avail=%d, want 200 and 100", refundedFen, availFen)
	}
	if c, b := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "bill_no": "V26-R08-B1", "amount": "1.00", "req_seq_id": "V26-R08-BG3-D3",
	}); c != 200 {
		t.Fatalf("D3 new refund failed: %d %+v", c, b)
	}
	rq3 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "Q-D3-BG3", "req_date": d3, "refund_seq_id": "V26-R08-BG3-D3",
	}, nil, false)
	if stringValue(rq3.Data["org_req_date"]) != d3 {
		t.Fatalf("D3 new refund org_req_date=%q want %q", rq3.Data["org_req_date"], d3)
	}
}

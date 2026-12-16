package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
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
)

type kacTestResponse struct {
	Data    map[string]any
	RawData map[string]any
	Sign    string
}

func postGatewayKAC(t *testing.T, app *App, handler http.Handler, path string, data map[string]any, headers map[string]string, includeProductID bool) kacTestResponse {
	t.Helper()
	if data == nil {
		data = map[string]any{}
	}
	canon, err := canonicalKACJSON(data)
	if err != nil {
		t.Fatalf("canonicalKACJSON(%s): %v", path, err)
	}
	sig, err := signRaw(canon, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatalf("signRaw(%s): %v", path, err)
	}
	sysID := firstNonEmpty(app.creds.SysID, "6666000108840829")
	env := map[string]any{
		"sys_id": sysID,
		"data":   data,
		"sign":   sig,
	}
	if includeProductID {
		env["product_id"] = firstNonEmpty(app.creds.ProductID, "YYZY")
	}
	raw, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(raw)))
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("jpt-x-skill-source", "hfss/1.0.0")
	req.Header.Set("jpt-x-skill-huifu_id", sysID)
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s HTTP %d: %s", path, rec.Code, rec.Body.String())
	}
	var stdOut SignedResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &stdOut); err != nil {
		t.Fatalf("%s invalid response json %s: %v", path, rec.Body.String(), err)
	}
	rawParsed, err := parseKACJSON(rec.Body.Bytes(), true)
	if err != nil {
		t.Fatalf("%s parseKACJSON response failed: %v", path, err)
	}
	rawTop, _ := rawParsed.(map[string]any)
	rawDataMap, _ := rawTop["data"].(map[string]any)
	return kacTestResponse{
		Data:    stdOut.Data,
		RawData: rawDataMap,
		Sign:    stdOut.Sign,
	}
}

func encryptKACRSA(t *testing.T, pub *rsa.PublicKey, plain string) string {
	t.Helper()
	cipherBytes, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(plain))
	if err != nil {
		t.Fatalf("encryptKACRSA: %v", err)
	}
	return base64.StdEncoding.EncodeToString(cipherBytes)
}

func verifyKACSignedResponse(t *testing.T, app *App, resp kacTestResponse) {
	t.Helper()
	if resp.Sign == "" || resp.RawData == nil {
		t.Fatalf("missing sign/data in KAC response: %+v", resp)
	}
	if err := verifyKACData(resp.RawData, resp.Sign, app.creds.GatewayPublic); err != nil {
		t.Fatalf("verifyKACData failed: %v; data=%+v", err, resp.Data)
	}
}

func TestKACCanonicalVectorsAndJavaDecimals(t *testing.T) {
	rawVecs, err := os.ReadFile(filepath.Join("..", "tests", "subscription", "test_data", "crypto_vectors_data.json"))
	if err != nil {
		t.Fatalf("read crypto_vectors_data.json: %v", err)
	}
	var vecs []struct {
		Input     string `json:"input"`
		Canonical string `json:"canonical"`
	}
	if err := json.Unmarshal(rawVecs, &vecs); err != nil {
		t.Fatal(err)
	}
	for idx, v := range vecs {
		val, err := parseKACJSON([]byte(v.Input), false)
		if err != nil {
			t.Fatalf("crypto vector %d parseKACJSON: %v", idx, err)
		}
		got, err := canonicalKACJSON(val)
		if err != nil {
			t.Fatalf("crypto vector %d canonicalKACJSON: %v", idx, err)
		}
		if got != v.Canonical {
			t.Fatalf("crypto vector %d mismatch:\n got: %s\nwant: %s", idx, got, v.Canonical)
		}
	}

	rawDec, err := os.ReadFile(filepath.Join("..", "tests", "subscription", "test_data", "decimal_response_vectors_data.json"))
	if err != nil {
		t.Fatalf("read decimal_response_vectors_data.json: %v", err)
	}
	var decDoc struct {
		PublicKey string `json:"public_key"`
		Cases     []struct {
			Name      string `json:"name"`
			Input     string `json:"input"`
			Signature string `json:"signature"`
			Canonical string `json:"canonical"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(rawDec, &decDoc); err != nil {
		t.Fatal(err)
	}
	pub, err := parsePublicKeyMaterial(decDoc.PublicKey)
	if err != nil {
		t.Fatalf("parse fixture public key: %v", err)
	}
	for _, tc := range decDoc.Cases {
		val, err := parseKACJSON([]byte(tc.Input), true)
		if err != nil {
			t.Fatalf("decimal vector %s parseKACJSON: %v", tc.Name, err)
		}
		got, err := canonicalKACJSON(val)
		if err != nil {
			t.Fatalf("decimal vector %s canonicalKACJSON: %v", tc.Name, err)
		}
		if got != tc.Canonical {
			t.Fatalf("decimal vector %s canonical mismatch:\n got: %s\nwant: %s", tc.Name, got, tc.Canonical)
		}
		if err := verifyRaw(got, tc.Signature, pub); err != nil {
			t.Fatalf("decimal vector %s signature verification failed: %v", tc.Name, err)
		}
	}
}

// The 20261118 fixtures must start inside the first bill's deduction window.
func newSubscriptionAppAtFirstRelease(t *testing.T) *App {
	t.Helper()
	app := newTestApp(t)
	app.nowFn = func() time.Time { return time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local) }
	app.notifyRetryDelay = 0
	return app
}

func TestSubscriptionLifecycleAllNineAPIsAndFiveNotifies(t *testing.T) {
	app := newSubscriptionAppAtFirstRelease(t)
	gateway := app.gatewayHandler()
	control := app.controlHandler()

	type receivedPush struct {
		MsgType string
		Data    map[string]any
		RawData string
		Sign    string
	}
	var pushMu sync.Mutex
	var pushes []receivedPush

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vals, err := url.ParseQuery(string(body))
		if err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		respDataRaw := vals.Get("resp_data")
		sign := vals.Get("sign")
		if err := verifyRaw(respDataRaw, sign, app.creds.GatewayPublic); err != nil {
			http.Error(w, "bad sig: "+err.Error(), http.StatusBadRequest)
			return
		}
		parsed, err := parseKACJSON([]byte(respDataRaw), true)
		if err != nil {
			http.Error(w, "bad resp_data json", http.StatusBadRequest)
			return
		}
		dataMap, _ := parsed.(map[string]any)
		pushMu.Lock()
		pushes = append(pushes, receivedPush{
			MsgType: stringValue(dataMap["msg_type"]),
			Data:    dataMap,
			RawData: respDataRaw,
			Sign:    sign,
		})
		pushMu.Unlock()
		sum := sha256.Sum256([]byte(respDataRaw))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + hex.EncodeToString(sum[:])))
	}))
	defer receiver.Close()

	if _, err := app.setRuntimeSubscriptionNotifyTarget(receiver.URL); err != nil {
		t.Fatal(err)
	}

	// KAC header and optional product_id checks
	badHeader := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/subscription/query", map[string]any{
		"req_seq_id": "QRY-HDR-BAD",
		"req_date":   "20261118",
	}, map[string]string{"jpt-x-skill-huifu_id": "6666999999999999"}, false)
	if got := stringValue(badHeader.Data["resp_code"]); got != "22000004" {
		t.Fatalf("mismatched jpt-x-skill-huifu_id resp_code = %s, want 22000004", got)
	}

	// Bad RSA ciphertext fails with 22000004
	badRSA := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id":    "SUB-BAD-RSA",
		"req_date":      "20261118",
		"project_no":    "PJ001",
		"template_id":   "TPL001",
		"card_name":     "张三",
		"cert_no_rsa":   "NOT_BASE64_CIPHER",
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"bank_id":       "ICBC",
	}, nil, false)
	if got := stringValue(badRSA.Data["resp_code"]); got != "22000004" {
		t.Fatalf("bad cert_no_rsa resp_code = %s, want 22000004", got)
	}

	// 1. /kac-institutepay-ser/api/subscription/open (omitting outer product_id and deduction_first_force per D08)
	openReq := map[string]any{
		"req_seq_id":        "SUB-OPEN-001",
		"req_date":          "20261118",
		"project_no":        "PJ20260001",
		"template_id":       "TPL20260001",
		"multi_period_name": "月度会员订阅",
		"bind_card_method":  "1",
		"bill_nos":          "BILL001;BILL002",
		"card_name":         "张三",
		"cert_no_rsa":       encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa":     encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"card_no_rsa":       encryptKACRSA(t, app.creds.GatewayPublic, "6222021001123456789"),
		"bank_id":           "ICBC",
		"dc_type":           "D",
		"custom_notify_url": "https://127.0.0.1:9999/merchant-custom-ignored",
	}
	openResp := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/subscription/open", openReq, nil, false)
	verifyKACSignedResponse(t, app, openResp)
	if got := stringValue(openResp.Data["resp_code"]); got != "00000000" {
		t.Fatalf("open resp_code = %s, desc = %s", got, stringValue(openResp.Data["resp_desc"]))
	}
	mpNo := stringValue(openResp.Data["multi_period_no"])
	userNo := stringValue(openResp.Data["user_no"])
	if mpNo == "" || userNo == "" {
		t.Fatalf("open response missing multi_period_no or user_no: %+v", openResp.Data)
	}

	// Idempotent replay vs conflict on subscription/open
	openReplay := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/subscription/open", openReq, nil, false)
	if stringValue(openReplay.Data["multi_period_no"]) != mpNo {
		t.Fatalf("idempotent replay changed multi_period_no: %s vs %s", stringValue(openReplay.Data["multi_period_no"]), mpNo)
	}
	conflictReq := map[string]any{}
	for k, v := range openReq {
		conflictReq[k] = v
	}
	conflictReq["project_no"] = "PJ-OTHER"
	openConflict := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/subscription/open", conflictReq, nil, false)
	if got := stringValue(openConflict.Data["resp_code"]); got != "22000004" {
		t.Fatalf("open conflict resp_code = %s, want 22000004", got)
	}

	// Verify custom_notify_url was NOT contacted automatically
	for _, n := range app.notifications {
		if strings.Contains(n.Target, "9999") {
			t.Fatalf("sandbox attempted delivery to custom_notify_url boundary: %+v", n)
		}
	}

	// Trigger bind via admin control endpoint -> delivers BindCard (BILL001 becomes WAIT_CHARGE)
	bindReqBytes, _ := json.Marshal(map[string]any{"multi_period_no": mpNo})
	bindHTTP := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/subscription/bind", strings.NewReader(string(bindReqBytes)))
	bindHTTP.Header.Set("Authorization", "Bearer "+app.adminToken)
	bindHTTP.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	bindRec := httptest.NewRecorder()
	control.ServeHTTP(bindRec, bindHTTP)
	if bindRec.Code != http.StatusOK {
		t.Fatalf("admin bind status %d: %s", bindRec.Code, bindRec.Body.String())
	}

	// Ordinary AutomaticDeduction without SMS log MUST fail (P169)
	noSmsDedBody, _ := json.Marshal(map[string]any{"msg_type": subNotifyMsgDeduction, "bill_no": "BILL001"})
	noSmsDedReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/subscription/deliver", strings.NewReader(string(noSmsDedBody)))
	noSmsDedReq.Header.Set("Authorization", "Bearer "+app.adminToken)
	noSmsDedReq.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	noSmsDedRec := httptest.NewRecorder()
	control.ServeHTTP(noSmsDedRec, noSmsDedReq)
	if noSmsDedRec.Code != http.StatusBadRequest {
		t.Fatalf("ordinary deduction without SMS should fail 400, got %d: %s", noSmsDedRec.Code, noSmsDedRec.Body.String())
	}

	// Report SMS log on BILL001 -> does NOT trigger deduction; then deliver AutomaticDeduction
	smsBill1 := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id":            "SMS-BILL1-001",
		"req_date":              "20261118",
		"bill_no":               "BILL001",
		"send_time":             "20261118120000",
		"user_mobile_rsa":       encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1",
		"status":                "S",
		"msg_body":              "尊敬的用户，您有一笔待扣款账单，金额10.00元。",
	}, nil, false)
	verifyKACSignedResponse(t, app, smsBill1)
	if got := stringValue(smsBill1.Data["resp_code"]); got != "00000000" {
		t.Fatalf("sms send record BILL001 resp_code = %s", got)
	}
	bill1BeforeDed := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/bill/query2", map[string]any{
		"req_seq_id": "QRY-BILL-1-PRE",
		"req_date":   "20261118",
		"bill_no":    "BILL001",
	}, nil, false)
	if got := stringValue(bill1BeforeDed.Data["status"]); got != "WAIT_CHARGE" {
		t.Fatalf("sms/send/record must not trigger deduction; BILL001 status = %s", got)
	}
	dedBody, _ := json.Marshal(map[string]any{"msg_type": subNotifyMsgDeduction, "bill_no": "BILL001"})
	dedReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/subscription/deliver", strings.NewReader(string(dedBody)))
	dedReq.Header.Set("Authorization", "Bearer "+app.adminToken)
	dedReq.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	dedRec := httptest.NewRecorder()
	control.ServeHTTP(dedRec, dedReq)
	if dedRec.Code != http.StatusOK {
		t.Fatalf("deliver AutomaticDeduction status %d: %s", dedRec.Code, dedRec.Body.String())
	}

	// 2. /kac-institutepay-ser/api/subscription/query -> bind_status == "S"
	subQuery := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/subscription/query", map[string]any{
		"req_seq_id":     "QRY-SUB-001",
		"req_date":       "20261118",
		"org_req_seq_id": "SUB-OPEN-001",
	}, nil, false)
	verifyKACSignedResponse(t, app, subQuery)
	if got := stringValue(subQuery.Data["resp_code"]); got != "00000000" {
		t.Fatalf("subscription/query resp_code = %s, desc = %s", got, stringValue(subQuery.Data["resp_desc"]))
	}
	if got := stringValue(subQuery.Data["bind_status"]); got != "S" {
		t.Fatalf("subscription/query bind_status = %s, want S", got)
	}

	// 3. /kac-institutepay-ser/api/multiperiod/query -> bind_status == "Y" (per D12)
	mpQuery := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id":      "QRY-MP-001",
		"req_date":        "20261118",
		"multi_period_no": mpNo,
	}, nil, false)
	verifyKACSignedResponse(t, app, mpQuery)
	if got := stringValue(mpQuery.Data["resp_code"]); got != "00000000" {
		t.Fatalf("multiperiod/query resp_code = %s, desc = %s", got, stringValue(mpQuery.Data["resp_desc"]))
	}
	if got := stringValue(mpQuery.Data["bind_status"]); got != "Y" {
		t.Fatalf("multiperiod/query bind_status = %s, want Y", got)
	}

	// Advance sandbox clock to BILL002's release date (20261218) so BillRelease transitions it to WAIT_CHARGE.
	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	// Deliver BillRelease for BILL002 and IcsAutoRefund later; first check BillRelease on BILL002
	for _, deliveryBody := range []map[string]any{
		{"msg_type": subNotifyMsgRelease, "bill_no": "BILL002"},
	} {
		rawBody, _ := json.Marshal(deliveryBody)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/subscription/deliver", strings.NewReader(string(rawBody)))
		req.Header.Set("Authorization", "Bearer "+app.adminToken)
		req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
		rec := httptest.NewRecorder()
		control.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("deliver %v status %d: %s", deliveryBody, rec.Code, rec.Body.String())
		}
	}

	// 4. /kac-institutepay-ser/api/bill/query2 (BILL001 paid, BILL002 released -> WAIT_PAY/WAIT_CHARGE)
	billQuery1 := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/bill/query2", map[string]any{
		"req_seq_id": "QRY-BILL-1",
		"req_date":   "20261118",
		"bill_no":    "BILL001",
	}, nil, false)
	verifyKACSignedResponse(t, app, billQuery1)
	if got := stringValue(billQuery1.Data["status"]); got != "ALREADY_CHARGE" {
		t.Fatalf("BILL001 status = %s, want ALREADY_CHARGE", got)
	}
	if got := stringValue(billQuery1.Data["bill_amt"]); got != "10.00" {
		t.Fatalf("BILL001 default bill_amt = %v (%T), want \"10.00\"", billQuery1.Data["bill_amt"], billQuery1.Data["bill_amt"])
	}
	billQueryDec := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/bill/query2", map[string]any{
		"req_seq_id": "QRY-BILL-1-DEC",
		"req_date":   "20261118",
		"bill_no":    "BILL001",
	}, map[string]string{"jpt-x-sandbox-scenario": "SUB_DECIMAL_RESPONSE"}, false)
	verifyKACSignedResponse(t, app, billQueryDec)
	for _, data := range []map[string]any{billQuery1.Data, billQueryDec.Data} {
		if data["wait_charge_amt"] != "0.00" {
			t.Fatalf("query2 wait_charge_amt = %#v, want string 0.00", data["wait_charge_amt"])
		}
	}
	if _, isNum := billQueryDec.Data["bill_amt"].(float64); !isNum {
		t.Fatalf("BILL001 SUB_DECIMAL_RESPONSE bill_amt expected numeric JSON type, got %T (%v)", billQueryDec.Data["bill_amt"], billQueryDec.Data["bill_amt"])
	}

	// 5. /kac-institutepay-ser/api/contract/sms/send/record
	smsResp := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id":            "SMS-001",
		"req_date":              "20261118",
		"bill_no":               "BILL002",
		"send_time":             "20261118120000",
		"user_mobile_rsa":       encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1",
		"status":                "S",
		"msg_body":              "尊敬的用户，您有一笔待扣款账单。",
	}, nil, false)
	verifyKACSignedResponse(t, app, smsResp)
	if got := stringValue(smsResp.Data["resp_code"]); got != "00000000" {
		t.Fatalf("sms send record resp_code = %s", got)
	}

	// 6. /kac-institutepay-ser/api/bill/stop (BILL002)
	billStop := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/bill/stop", map[string]any{
		"req_seq_id": "STOP-BILL-002",
		"req_date":   "20261118",
		"bill_no":    "BILL002",
	}, nil, false)
	verifyKACSignedResponse(t, app, billStop)
	if got := stringValue(billStop.Data["status"]); got != "STOP" {
		t.Fatalf("bill/stop status = %s, want STOP", got)
	}

	// 7. /kac-institutepay-ser/api/refund & 8. /kac-institutepay-ser/api/refund/query on BILL001
	overRefund := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "RF-OVER-001",
		"req_date":   "20261118",
		"bill_no":    "BILL001",
		"refund_amt": "9999.00",
	}, nil, false)
	if got := stringValue(overRefund.Data["resp_code"]); got != "21000000" {
		t.Fatalf("over-refund resp_code = %s, want 21000000", got)
	}

	refundResp := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id":        "RF-BILL1-001",
		"req_date":          "20261118",
		"bill_no":           "BILL001",
		"refund_amt":        "6.00",
		"remark":            "partial refund",
		"custom_notify_url": "https://127.0.0.1:9998/refund-custom-ignored",
	}, nil, false)
	verifyKACSignedResponse(t, app, refundResp)
	if got := stringValue(refundResp.Data["trans_stat"]); got != "P" {
		t.Fatalf("refund initial trans_stat = %s, want P", got)
	}

	// Trigger InPreRefund push via /__admin/subscription/deliver
	inPreBody, _ := json.Marshal(map[string]any{"msg_type": subNotifyMsgInPreRef, "refund_seq_id": "RF-BILL1-001", "bill_no": "BILL001", "amount": "6.00"})
	inPreReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/subscription/deliver", strings.NewReader(string(inPreBody)))
	inPreReq.Header.Set("Authorization", "Bearer "+app.adminToken)
	inPreReq.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	inPreRec := httptest.NewRecorder()
	control.ServeHTTP(inPreRec, inPreReq)
	if inPreRec.Code != http.StatusOK {
		t.Fatalf("deliver InPreRefund status %d: %s", inPreRec.Code, inPreRec.Body.String())
	}

	rfQuery := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id":    "RF-QRY-001",
		"req_date":      "20261118",
		"refund_seq_id": "RF-BILL1-001",
	}, nil, false)
	verifyKACSignedResponse(t, app, rfQuery)
	if got := stringValue(rfQuery.Data["trans_stat"]); got != "S" {
		t.Fatalf("refund/query trans_stat = %s, want S", got)
	}

	// Trigger 5th notify type IcsAutoRefund for remaining 4.00
	icsBody, _ := json.Marshal(map[string]any{"msg_type": subNotifyMsgIcsRef, "bill_no": "BILL001", "amount": "4.00"})
	icsReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1/__admin/subscription/deliver", strings.NewReader(string(icsBody)))
	icsReq.Header.Set("Authorization", "Bearer "+app.adminToken)
	icsReq.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
	icsRec := httptest.NewRecorder()
	control.ServeHTTP(icsRec, icsReq)
	if icsRec.Code != http.StatusOK {
		t.Fatalf("deliver IcsAutoRefund status %d: %s", icsRec.Code, icsRec.Body.String())
	}

	// 9. /kac-institutepay-ser/api/multiperiod/stop
	mpStop := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id":      "STOP-MP-001",
		"req_date":        "20261118",
		"multi_period_no": mpNo,
	}, nil, false)
	verifyKACSignedResponse(t, app, mpStop)
	if got := stringValue(mpStop.Data["resp_code"]); got != "00000000" {
		t.Fatalf("multiperiod/stop resp_code = %s, desc = %s", got, stringValue(mpStop.Data["resp_desc"]))
	}
	mpQueryAfterStop := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
		"req_seq_id":      "QRY-MP-002",
		"req_date":        "20261118",
		"multi_period_no": mpNo,
	}, nil, false)
	verifyKACSignedResponse(t, app, mpQueryAfterStop)
	if got := stringValue(mpQueryAfterStop.Data["multi_period_status"]); got != "STOP" {
		t.Fatalf("multiperiod/query after stop multi_period_status = %s, want STOP", got)
	}

	// Verify all 5 push msg_types arrived and were signature-verified + ACKed
	pushMu.Lock()
	seenTypes := map[string]map[string]any{}
	for _, p := range pushes {
		seenTypes[p.MsgType] = p.Data
	}
	pushMu.Unlock()
	for _, wantType := range []string{
		subNotifyMsgBindCard,
		subNotifyMsgRelease,
		subNotifyMsgDeduction,
		subNotifyMsgInPreRef,
		subNotifyMsgIcsRef,
	} {
		if seenTypes[wantType] == nil {
			t.Fatalf("missing push msg_type %s; seen=%+v", wantType, seenTypes)
		}
	}
	dedData := seenTypes[subNotifyMsgDeduction]
	icsData := seenTypes[subNotifyMsgIcsRef]
	if stringValue(icsData["org_req_seq_id"]) == "BILL001" {
		t.Fatalf("ICS org_req_seq_id must not use bill_no BILL001: %+v", icsData)
	}
	if stringValue(icsData["org_req_seq_id"]) != stringValue(dedData["sys_seq_id"]) {
		t.Fatalf("ICS org_req_seq_id = %q, want deduction sys_seq_id %q", stringValue(icsData["org_req_seq_id"]), stringValue(dedData["sys_seq_id"]))
	}
	icsQry := postGatewayKAC(t, app, gateway, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id":    "RF-QRY-ICS",
		"req_date":      "20261118",
		"refund_seq_id": stringValue(icsData["req_seq_id"]),
	}, nil, false)
	if stringValue(icsQry.Data["resp_code"]) != "00000000" || stringValue(icsQry.Data["trans_stat"]) != "S" {
		t.Fatalf("ICS refund should be queryable via refund/query by req_seq_id, got %+v", icsQry.Data)
	}
}

func TestSubscriptionPartA_RefundBudgetConcurrencyAndIcsCorrelation(t *testing.T) {
	app := newSubscriptionAppAtFirstRelease(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_PARTA"))
	}))
	defer receiver.Close()
	if _, err := app.setRuntimeSubscriptionNotifyTarget(receiver.URL); err != nil {
		t.Fatal(err)
	}

	openReq := map[string]any{
		"req_seq_id":    "PA-OPEN-1",
		"req_date":      "20261118",
		"project_no":    "PJ2026PA",
		"template_id":   "TPL2026PA",
		"bill_nos":      "PA-B1;PA-B2",
		"card_name":     "测试甲",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"bank_id":       "ICBC",
	}
	rOpen := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", openReq, nil, false)
	mpNo := stringValue(rOpen.Data["multi_period_no"])
	subAdminPost := func(path string, body map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(string(b)))
		req.Header.Set("Authorization", "Bearer "+app.adminToken)
		req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
		rec := httptest.NewRecorder()
		ctrl.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	subAdminPost("/__admin/subscription/bind", map[string]any{"multi_period_no": mpNo})
	// Record SMS for PA-B1 & PA-B2
	for _, bno := range []string{"PA-B1", "PA-B2"} {
		postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
			"req_seq_id": "PA-SMS-" + bno, "req_date": "20261118", "bill_no": bno,
			"send_time": "20261118120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
			"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
		}, nil, false)
	}
	// Two equal-amount (4.00) partial deductions with DIFFERENT seqs must both succeed ("同额不能当同笔")
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PA-B1", "amount": "4.00", "req_seq_id": "DED-EQ-1", "sys_seq_id": "SYS-EQ-1", "hf_seq_id": "HF-EQ-1",
	}); c != 200 {
		t.Fatalf("1st 4.00 deduction failed")
	}
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PA-B1", "amount": "4.00", "req_seq_id": "DED-EQ-2", "sys_seq_id": "SYS-EQ-2", "hf_seq_id": "HF-EQ-2",
	}); c != 200 {
		t.Fatalf("2nd equal-amount 4.00 deduction failed")
	}
	// Duplicate deduction with same seq must NOT double-count (8.00 + 4.00 would fail if counted twice; remaining 2.00 stays intact)
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PA-B1", "amount": "4.00", "req_seq_id": "DED-EQ-2", "sys_seq_id": "SYS-EQ-2", "hf_seq_id": "HF-EQ-2",
	}); c != 200 {
		t.Fatalf("duplicate deduction replay failed")
	}
	// Conflicting parameter on existing deduction seq rejected
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PA-B1", "amount": "2.00", "req_seq_id": "DED-EQ-2",
	}); c != 400 {
		t.Fatalf("conflicting amount on deduction seq must fail 400, got %d", c)
	}
	// Complete remaining 2.00 on PA-B1 -> total 10.00 paid
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PA-B1", "amount": "2.00", "req_seq_id": "DED-FIN-3", "sys_seq_id": "SYS-FIN-3", "hf_seq_id": "HF-FIN-3",
	}); c != 200 {
		t.Fatalf("final 2.00 deduction failed")
	}
	// Late failed deduction must NOT downgrade ALREADY_CHARGE
	subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PA-B1", "pay_status": "F", "req_seq_id": "DED-LATE-F",
	})
	if app.subBills["PA-B1"].Status != "ALREADY_CHARGE" || app.subBills["PA-B1"].ChargeAmtFen != 1000 {
		t.Fatalf("late F deduction altered ALREADY_CHARGE bill: %+v", app.subBills["PA-B1"])
	}

	// 10.00 paid -> settle 4.00 (RF-1) -> pending 4.00 (RF-2) -> external ICS (5.00) & InPreRefund (5.00) MUST BE REJECTED!
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "PA-RF-1", "req_date": "20261118", "bill_no": "PA-B1", "refund_amt": "4.00",
	}, map[string]string{"jpt-x-sandbox-scenario": "SUB_REFUND_SYNC_SUCCESS"}, false)
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "PA-RF-2", "req_date": "20261118", "bill_no": "PA-B1", "refund_amt": "4.00",
	}, nil, false)
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "PA-B1", "amount": "5.00", "trans_stat": "S",
	}); c != 400 {
		t.Fatalf("over-budget ICS refund 5.00 (with 4.00 settled + 4.00 pending) must fail 400, got %d", c)
	}
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "bill_no": "PA-B1", "amount": "5.00",
	}); c != 400 {
		t.Fatalf("over-budget background InPreRefund 5.00 must fail 400, got %d", c)
	}
	if app.subBills["PA-B1"].RefundedFen != 400 {
		t.Fatalf("rejected background refunds polluted RefundedFen: %d", app.subBills["PA-B1"].RefundedFen)
	}

	// Legal 2.00 ICS refund fits within remaining 2.00, and PA-RF-2 (own reservation 4.00) still settles cleanly!
	cIcs2, bodyIcs2 := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "PA-B1", "amount": "2.00", "trans_stat": "S", "req_seq_id": "ICS-OK-2", "hf_req_id": "ICSHF-OK-2",
	})
	if cIcs2 != 200 || bodyIcs2["ok"] != true {
		t.Fatalf("legal 2.00 ICS refund failed: %d %+v", cIcs2, bodyIcs2)
	}
	// Duplicate ICS replay with same req_seq_id must NOT double-count!
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "PA-B1", "amount": "2.00", "trans_stat": "S", "req_seq_id": "ICS-OK-2", "hf_req_id": "ICSHF-OK-2",
	}); c != 200 {
		t.Fatalf("duplicate ICS replay failed")
	}
	// Conflicting ICS amount on same req_seq_id rejected
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "PA-B1", "amount": "1.00", "trans_stat": "S", "req_seq_id": "ICS-OK-2",
	}); c != 400 {
		t.Fatalf("conflicting ICS replay must fail 400, got %d", c)
	}
	// Settle PA-RF-2 via 2x refund/query -> total 4.00 + 2.00 + 4.00 = 10.00
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{"req_seq_id": "PA-RFQ-1", "req_date": "20261118", "refund_seq_id": "PA-RF-2"}, nil, false)
	rq2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{"req_seq_id": "PA-RFQ-2", "req_date": "20261118", "refund_seq_id": "PA-RF-2"}, nil, false)
	if stringValue(rq2.Data["trans_stat"]) != "S" || app.subBills["PA-B1"].RefundedFen != 1000 {
		t.Fatalf("own reservation PA-RF-2 did not settle cleanly: trans_stat=%s refunded=%d", stringValue(rq2.Data["trans_stat"]), app.subBills["PA-B1"].RefundedFen)
	}

	// Failed refund cannot be forced to S via InPreRefund without accounting; refund/query stays F
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "PA-SMS-B2-DED", "req_date": "20261118", "bill_no": "PA-B2",
		"send_time": "20261118120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	subAdminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "PA-B2"})
	subAdminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "AutomaticDeduction", "bill_no": "PA-B2", "req_seq_id": "DED-B2-1", "sys_seq_id": "SYS-B2-1", "hf_seq_id": "HF-B2-1"})
	rfFail := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "PA-RF-FAIL", "req_date": "20261118", "bill_no": "PA-B2", "refund_amt": "3.00",
	}, map[string]string{"jpt-x-sandbox-scenario": "SUB_REFUND_FAIL"}, false)
	if stringValue(rfFail.Data["trans_stat"]) != "F" {
		t.Fatalf("expected F, got %+v", rfFail.Data)
	}
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "refund_seq_id": "PA-RF-FAIL",
	}); c != 400 {
		t.Fatalf("forcing failed refund to S via InPreRefund must fail 400, got %d", c)
	}

	// Background InPreRefund queryable by req_seq_id, NOT by hf_seq_id or bill_no
	_, bgInPre := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "InPreRefund", "bill_no": "PA-B2", "amount": "2.00", "req_seq_id": "BGREF-PA-1", "hf_seq_id": "KRF-PA-1",
	})
	if bgInPre["ok"] != true {
		t.Fatalf("background InPreRefund failed: %+v", bgInPre)
	}
	qByReq := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "PA-RFQ-BG", "req_date": "20261118", "refund_seq_id": "BGREF-PA-1",
	}, nil, false)
	if stringValue(qByReq.Data["resp_code"]) != "00000000" || stringValue(qByReq.Data["trans_stat"]) != "S" {
		t.Fatalf("background InPreRefund must be queryable by req_seq_id: %+v", qByReq.Data)
	}
	// Do NOT conflate hf_seq_id / hf_req_id / bill_no with refund_seq_id!
	for _, wrongID := range []string{"KRF-PA-1", "ICSHF-OK-2", "PA-B2", "SYS-B2-1"} {
		qWrong := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
			"req_seq_id": "PA-RFQ-W-" + wrongID, "req_date": "20261118", "refund_seq_id": wrongID,
		}, nil, false)
		if stringValue(qWrong.Data["resp_code"]) != "22000004" {
			t.Fatalf("refund/query must not conflate %q with refund_seq_id, got %+v", wrongID, qWrong.Data)
		}
	}

	// Concurrent refunds on remaining 8.00 of PA-B2: 5 goroutines x 3.00 -> strictly 2 succeed, 3 fail 21000000
	ch := make(chan string, 5)
	for i := 0; i < 5; i++ {
		i := i
		go func() {
			r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
				"req_seq_id": "PA-CONC-" + string(rune('A'+i)), "req_date": "20261118", "bill_no": "PA-B2", "refund_amt": "3.00",
			}, map[string]string{"jpt-x-sandbox-scenario": "SUB_REFUND_SYNC_SUCCESS"}, false)
			ch <- stringValue(r.Data["resp_code"])
		}()
	}
	oks, overs := 0, 0
	for i := 0; i < 5; i++ {
		switch <-ch {
		case "00000000":
			oks++
		case "21000000":
			overs++
		default:
			t.Fatalf("unexpected concurrent refund code")
		}
	}
	if oks != 2 || overs != 3 {
		t.Fatalf("concurrent refunds ok=%d over=%d, want 2/3", oks, overs)
	}
}

func TestSubscriptionPartB_SmsPrerequisiteD08AndStopSemantics(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_PARTB"))
	}))
	defer receiver.Close()
	if _, err := app.setRuntimeSubscriptionNotifyTarget(receiver.URL); err != nil {
		t.Fatal(err)
	}
	subAdminPost := func(path string, body map[string]any) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, strings.NewReader(string(b)))
		req.Header.Set("Authorization", "Bearer "+app.adminToken)
		req.Header.Set("X-Huifu-Sandbox-CSRF", app.csrfToken)
		rec := httptest.NewRecorder()
		ctrl.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Open contract with 3 bills, bind, send SMS on PB-B1, partial deduct 4.00 within PB-B1's bill_end_date window,
	// then advance clock to 2026-12-18 to release PB-B2 (while PB-B1 is past bill_end_date=20261213), leaving PB-B3 WAIT_RELEASE.
	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	rOpen := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "PB-OPEN-1", "req_date": "20261118", "project_no": "PJ2026PB", "template_id": "TPL2026PB",
		"bill_nos": "PB-B1;PB-B2;PB-B3", "card_name": "测试乙",
		"cert_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"), "bank_id": "ICBC",
	}, nil, false)
	mpNo := stringValue(rOpen.Data["multi_period_no"])
	subAdminPost("/__admin/subscription/bind", map[string]any{"multi_period_no": mpNo})

	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "PB-SMS-1", "req_date": "20261118", "bill_no": "PB-B1",
		"send_time": "20261118120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	// Same sms req_seq_id with DIFFERENT req_date must succeed on the new date per T173/R1 (req_date+req_seq_id key)
	smsDiffDate := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "PB-SMS-1", "req_date": "20261119", "bill_no": "PB-B2",
		"send_time": "20261119120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	if stringValue(smsDiffDate.Data["resp_code"]) != "00000000" || app.subBills["PB-B1"].SmsCount != 1 || app.subBills["PB-B2"].SmsCount != 1 {
		t.Fatalf("same sms req_seq_id on different req_date must succeed per T173/R1: %+v b1=%d b2=%d", smsDiffDate.Data, app.subBills["PB-B1"].SmsCount, app.subBills["PB-B2"].SmsCount)
	}
	// Same sms req_date + req_seq_id with re-encrypted identical plaintext must replay idempotently without incrementing SmsCount
	smsSameDateReplay := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "PB-SMS-1", "req_date": "20261118", "bill_no": "PB-B1",
		"send_time": "20261118120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	if stringValue(smsSameDateReplay.Data["resp_code"]) != "00000000" || app.subBills["PB-B1"].SmsCount != 1 {
		t.Fatalf("same sms req_date+req_seq_id replay failed: %+v count=%d", smsSameDateReplay.Data, app.subBills["PB-B1"].SmsCount)
	}
	// Same sms req_date + req_seq_id with different payload must fail 22000004 without side effects
	smsSameDateConflict := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "PB-SMS-1", "req_date": "20261118", "bill_no": "PB-B1",
		"send_time": "20261118120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13900139000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	if stringValue(smsSameDateConflict.Data["resp_code"]) != "22000004" || app.subBills["PB-B1"].SmsCount != 1 {
		t.Fatalf("same sms req_date+req_seq_id conflict must fail 22000004: %+v count=%d", smsSameDateConflict.Data, app.subBills["PB-B1"].SmsCount)
	}

	if c, body := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PB-B1", "amount": "4.00", "req_seq_id": "PB-DED-1",
	}); c != 200 {
		t.Fatalf("PB-B1 deduction within bill_end_date window failed: %d %+v", c, body)
	}
	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	if c, body := subAdminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "PB-B2"}); c != 200 {
		t.Fatalf("PB-B2 release on 2026-12-18 failed: %d %+v", c, body)
	}
	// Per R24-01 / T51/R28, new ordinary S deduction on PB-B1 after bill_end_date (20261213) must fail 400
	if c, body := subAdminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "PB-B1", "amount": "1.00", "req_seq_id": "PB-DED-LATE",
	}); c != 400 {
		t.Fatalf("PB-B1 new deduction after bill_end_date must fail 400, got %d %+v", c, body)
	}

	// Stop contract -> PB-B1 (PORTION_CHARGE), PB-B2 (WAIT_CHARGE), PB-B3 (WAIT_RELEASE) all become STOP,
	// while PB-B1 retains historical ChargeAmtFen=400 and refundable 4.00!
	postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "PB-STOP-MP", "req_date": "20261118", "multi_period_no": mpNo,
	}, nil, false)
	for _, bno := range []string{"PB-B1", "PB-B2", "PB-B3"} {
		if app.subBills[bno].Status != "STOP" {
			t.Fatalf("bill %s after multiperiod/stop = %s, want STOP", bno, app.subBills[bno].Status)
		}
	}
	if app.subBills["PB-B1"].ChargeAmtFen != 400 {
		t.Fatalf("stopped partial-paid PB-B1 lost ChargeAmtFen: %d", app.subBills["PB-B1"].ChargeAmtFen)
	}

	// STOP contract/bill cannot generate new bill or new BillRelease (!duplicate), nor deduct, nor record SMS!
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "multi_period_no": mpNo, "bill_no": "PB-NEW-BILL"}); c != 400 {
		t.Fatalf("BillRelease new bill on STOP contract must fail 400, got %d", c)
	}
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "PB-B2"}); c != 400 {
		t.Fatalf("new BillRelease on STOP bill must fail 400, got %d", c)
	}
	// Explicit duplicate=true replay of existing released STOP bill succeeds without creating new bill
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "PB-B2", "duplicate": true}); c != 200 {
		t.Fatalf("duplicate replay of existing STOP bill notice should succeed 200, got %d", c)
	}
	if c, _ := subAdminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "AutomaticDeduction", "bill_no": "PB-B1", "amount": "2.00"}); c != 400 {
		t.Fatalf("deduction on STOP bill must fail 400, got %d", c)
	}
	smsStopped := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
		"req_seq_id": "PB-SMS-STOP", "req_date": "20261118", "bill_no": "PB-B2",
		"send_time": "20261118120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
		"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
	}, nil, false)
	if stringValue(smsStopped.Data["resp_code"]) != "90000000" {
		t.Fatalf("sms/send/record on STOP bill must fail 90000000, got %+v", smsStopped.Data)
	}

	// Partial-paid stopped bill retains refundable 4.00 and rejects 5.00
	rfOverStop := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "PB-RF-OVER", "req_date": "20261118", "bill_no": "PB-B1", "refund_amt": "5.00",
	}, nil, false)
	if stringValue(rfOverStop.Data["resp_code"]) != "21000000" {
		t.Fatalf("over-refund on partial-paid STOP bill expected 21000000, got %+v", rfOverStop.Data)
	}
	rfStopOK := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund", map[string]any{
		"req_seq_id": "PB-RF-OK", "req_date": "20261118", "bill_no": "PB-B1", "refund_amt": "4.00",
	}, map[string]string{"jpt-x-sandbox-scenario": "SUB_REFUND_SYNC_SUCCESS"}, false)
	if stringValue(rfStopOK.Data["resp_code"]) != "00000000" || app.subBills["PB-B1"].RefundedFen != 400 {
		t.Fatalf("refund of historical 4.00 on STOP bill failed: %+v", rfStopOK.Data)
	}
}

func TestLocalGatewayTLSWithGeneratedCA(t *testing.T) {
	dataDir := t.TempDir()
	bundle, err := prepareGatewayTLS(dataDir, false, "127.0.0.1", "", "")
	if err != nil {
		t.Fatalf("prepareGatewayTLS: %v", err)
	}
	caPEM, err := os.ReadFile(bundle.CACertPath)
	if err != nil {
		t.Fatalf("read CACertPath: %v", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		t.Fatal("failed to append local sandbox CA to pool")
	}

	app := newTestApp(t)
	srv := httptest.NewUnstartedServer(app.gatewayHandler())
	srv.TLS = bundle.Config
	srv.StartTLS()
	defer srv.Close()

	client := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				RootCAs:    pool,
				MinVersion: tls.VersionTLS12,
			},
		},
	}

	canon, err := canonicalKACJSON(map[string]any{
		"req_seq_id": "TLS-QRY-1",
		"req_date":   "20261118",
		"bill_no":    "MISSING-BILL",
	})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := signRaw(canon, app.creds.MerchantPrivate)
	if err != nil {
		t.Fatal(err)
	}
	sysID := firstNonEmpty(app.creds.SysID, "6666000108840829")
	body, _ := json.Marshal(map[string]any{
		"sys_id": sysID,
		"data": map[string]any{
			"req_seq_id": "TLS-QRY-1",
			"req_date":   "20261118",
			"bill_no":    "MISSING-BILL",
		},
		"sign": sig,
	})
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/kac-institutepay-ser/api/bill/query2", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	req.Header.Set("jpt-x-skill-source", "hfss/1.0.0")
	req.Header.Set("jpt-x-skill-huifu_id", sysID)

	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("HTTPS request to local gateway failed with CA trust: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("HTTPS status = %d", resp.StatusCode)
	}
	var out SignedResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	verifyKACSignedResponse(t, app, kacTestResponse{Data: out.Data, RawData: out.Data, Sign: out.Sign})
}

func TestV3IcsPaymentBudgetAndValidation(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var mu sync.Mutex
	var pushed []map[string]any
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		raw := r.Form.Get("resp_data")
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
	openBill := func(reqSeq, billNos string) string {
		r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
			"req_seq_id": reqSeq, "req_date": "20261118", "project_no": "PJ-ICS-V3", "template_id": "TPL-ICS-V3",
			"bind_card_method": "2", "bill_nos": billNos, "card_name": "测试甲",
			"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
			"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
			"bank_id":       "ICBC",
		}, nil, false)
		mp := stringValue(r.Data["multi_period_no"])
		adminPost("/__admin/subscription/bind", map[string]any{"multi_period_no": mp})
		return mp
	}

	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 11, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	openBill("ICS-V3-OPEN-1", "ICS-B1;ICS-B2")
	openBill("ICS-V3-OPEN-2", "ICS-OTHER-B1")

	for _, bno := range []string{"ICS-B1", "ICS-B2", "ICS-OTHER-B1"} {
		postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
			"req_seq_id": "SMS-" + bno, "req_date": "20261118", "bill_no": bno,
			"send_time": "20261118120000", "user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
			"sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
		}, nil, false)
	}

	// Deduct Period-1 bills (ICS-B1, ICS-OTHER-B1) within their bill_end_date window (20261118..20261213)
	if c, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "ICS-B1", "amount": "4.00", "pay_status": "S",
		"req_seq_id": "DED-B1-A", "sys_seq_id": "SYS-B1-A", "hf_seq_id": "KHF-B1-A",
	}); c != 200 {
		t.Fatalf("DED-B1-A failed: %d %+v", c, body)
	}
	if c, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "ICS-B1", "amount": "6.00", "pay_status": "S",
		"req_seq_id": "DED-B1-B", "sys_seq_id": "SYS-B1-B", "hf_seq_id": "KHF-B1-B",
	}); c != 200 {
		t.Fatalf("DED-B1-B failed: %d %+v", c, body)
	}
	if c, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "ICS-B1", "amount": "4.00", "pay_status": "F",
		"req_seq_id": "DED-B1-F", "hf_seq_id": "KHF-B1-FAIL",
	}); c != 200 {
		t.Fatalf("DED-B1-F failed: %d %+v", c, body)
	}
	if c, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "ICS-OTHER-B1", "amount": "10.00", "pay_status": "S",
		"req_seq_id": "DED-OB1", "sys_seq_id": "SYS-OB1", "hf_seq_id": "KHF-OTHER-B1",
	}); c != 200 {
		t.Fatalf("DED-OB1 failed: %d %+v", c, body)
	}

	// Advance clock to 2026-12-18 to release & deduct Period-2 bill ICS-B2
	app.mu.Lock()
	app.nowFn = func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local) }
	app.mu.Unlock()
	if c, body := adminPost("/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "ICS-B2"}); c != 200 {
		t.Fatalf("BillRelease ICS-B2 failed: %d %+v", c, body)
	}
	if c, body := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "AutomaticDeduction", "bill_no": "ICS-B2", "amount": "10.00", "pay_status": "S",
		"req_seq_id": "DED-B2", "sys_seq_id": "SYS-B2", "hf_seq_id": "KHF-B2",
	}); c != 200 {
		t.Fatalf("DED-B2 failed: %d %+v", c, body)
	}

	// 1. Cross-bill, cross-contract, failed, unknown org_hf_req_id must ALL be rejected 400 (both S and F) with NO state/index/push!
	for _, tc := range []struct {
		reqSeq string
		orgHF  string
		stat   string
	}{
		{"ICS-BAD-CROSS-BILL", "KHF-B2", "S"},
		{"ICS-BAD-CROSS-CONT", "KHF-OTHER-B1", "S"},
		{"ICS-BAD-FAILED-DED", "KHF-B1-FAIL", "S"},
		{"ICS-BAD-UNKNOWN", "KHF-NONEXISTENT", "S"},
		{"ICS-BAD-FAIL-CROSS", "KHF-B2", "F"},
	} {
		c, body := adminPost("/__admin/subscription/deliver", map[string]any{
			"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "1.00", "trans_stat": tc.stat,
			"req_seq_id": tc.reqSeq, "org_hf_req_id": tc.orgHF,
		})
		if c != 400 {
			t.Fatalf("%s expected 400, got %d %+v", tc.reqSeq, c, body)
		}
		q := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
			"req_seq_id": "Q-" + tc.reqSeq, "req_date": "20261118", "refund_seq_id": tc.reqSeq,
		}, nil, false)
		if stringValue(q.Data["resp_code"]) != "22000004" {
			t.Fatalf("rejected %s polluted refund/query: %+v", tc.reqSeq, q.Data)
		}
	}

	// 2. Valid failed ICS notification (trans_stat="F") on real payment records failure without consuming budget!
	cFailOK, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "8.00", "trans_stat": "F",
		"req_seq_id": "ICS-FAIL-FACT", "org_hf_req_id": "KHF-B1-A",
	})
	if cFailOK != 200 || app.subBills["ICS-B1"].RefundedFen != 0 {
		t.Fatalf("valid failed ICS should succeed 200 without accounting, code=%d refunded=%d", cFailOK, app.subBills["ICS-B1"].RefundedFen)
	}
	if qFail := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/refund/query", map[string]any{
		"req_seq_id": "Q-ICS-FAIL", "req_date": "20261118", "refund_seq_id": "ICS-FAIL-FACT",
	}, nil, false); stringValue(qFail.Data["trans_stat"]) != "F" {
		t.Fatalf("expected F for failed ICS query, got %+v", qFail.Data)
	}

	// 3. KHF-B1-A (4.00) rejects 5.00 and 8.00, allows 1.50 + 2.50 = 4.00, then rejects 0.01; KHF-B1-B (6.00) still allows 6.00!
	for _, over := range []string{"5.00", "8.00"} {
		c, _ := adminPost("/__admin/subscription/deliver", map[string]any{
			"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": over, "trans_stat": "S",
			"req_seq_id": "ICS-OVER-" + over, "org_hf_req_id": "KHF-B1-A",
		})
		if c != 400 {
			t.Fatalf("expected 400 for %s on 4.00 payment, got %d", over, c)
		}
	}
	if c, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "1.50", "trans_stat": "S",
		"req_seq_id": "ICS-A-1", "hf_req_id": "HFR-A-1", "org_hf_req_id": "KHF-B1-A",
	}); c != 200 {
		t.Fatalf("split 1.50 on KHF-B1-A failed: %d", c)
	}
	// Replay same 1.50 idempotently -> 200 without double-counting
	if c, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "1.50", "trans_stat": "S",
		"req_seq_id": "ICS-A-1", "hf_req_id": "HFR-A-1", "org_hf_req_id": "KHF-B1-A",
	}); c != 200 || app.subBills["ICS-B1"].RefundedFen != 150 {
		t.Fatalf("replay 1.50 altered ledger: code=%d refunded=%d", c, app.subBills["ICS-B1"].RefundedFen)
	}
	if c, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "2.50", "trans_stat": "S",
		"req_seq_id": "ICS-A-2", "org_hf_req_id": "KHF-B1-A",
	}); c != 200 {
		t.Fatalf("split 2.50 on KHF-B1-A failed: %d", c)
	}
	if c, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "0.01", "trans_stat": "S",
		"req_seq_id": "ICS-A-OVER", "org_hf_req_id": "KHF-B1-A",
	}); c != 400 {
		t.Fatalf("exhausted KHF-B1-A allowed extra 0.01: %d", c)
	}

	// Concurrent 4 x 2.50 on KHF-B1-B (6.00) -> strictly 2 succeed (5.00), 2 fail (400)!
	ch := make(chan int, 4)
	for i := 0; i < 4; i++ {
		i := i
		go func() {
			c, _ := adminPost("/__admin/subscription/deliver", map[string]any{
				"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "2.50", "trans_stat": "S",
				"req_seq_id": fmt.Sprintf("ICS-CONC-%d", i), "org_hf_req_id": "KHF-B1-B",
			})
			ch <- c
		}()
	}
	oks, fails := 0, 0
	for i := 0; i < 4; i++ {
		if <-ch == 200 {
			oks++
		} else {
			fails++
		}
	}
	if oks != 2 || fails != 2 {
		t.Fatalf("concurrent ICS on KHF-B1-B expected 2/2, got %d/%d", oks, fails)
	}
	// Remaining 1.00 on KHF-B1-B succeeds -> bill reaches 10.00 REFUND!
	if c, _ := adminPost("/__admin/subscription/deliver", map[string]any{
		"msg_type": "IcsAutoRefund", "bill_no": "ICS-B1", "amount": "1.00", "trans_stat": "S",
		"req_seq_id": "ICS-B-LAST", "org_hf_req_id": "KHF-B1-B",
	}); c != 200 || app.subBills["ICS-B1"].Status != "REFUND" {
		t.Fatalf("final 1.00 on KHF-B1-B failed: c=%d status=%s", c, app.subBills["ICS-B1"].Status)
	}
}

func TestV3ReencryptedRSASubscriptionOpenAndSMSReplay(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	// 1. subscription/open: fresh RSA PKCS1v15 ciphertexts of identical plaintexts must replay 00000000 with same contract!
	c1Cert := encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234")
	c1Mob := encryptKACRSA(t, app.creds.GatewayPublic, "13800138000")
	c1Card := encryptKACRSA(t, app.creds.GatewayPublic, "6222020000000000000")

	c2Cert := encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234")
	c2Mob := encryptKACRSA(t, app.creds.GatewayPublic, "13800138000")
	c2Card := encryptKACRSA(t, app.creds.GatewayPublic, "6222020000000000000")
	if c1Cert == c2Cert || c1Mob == c2Mob || c1Card == c2Card {
		t.Fatal("expected distinct RSA PKCS1v15 ciphertexts")
	}

	baseOpen := map[string]any{
		"req_seq_id": "RSA-OPEN-1", "req_date": "20261118", "project_no": "PJRSA", "template_id": "TPLRSA",
		"bind_card_method": "1", "bill_nos": "RSA-B1", "card_name": "测试乙", "bank_id": "ICBC",
		"cert_no_rsa": c1Cert, "mobile_no_rsa": c1Mob, "card_no_rsa": c1Card,
	}
	r1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", baseOpen, nil, false)
	if stringValue(r1.Data["resp_code"]) != "00000000" {
		t.Fatalf("initial open failed: %+v", r1.Data)
	}
	mpNo := stringValue(r1.Data["multi_period_no"])

	reencryptedOpen := copyMap(baseOpen)
	reencryptedOpen["cert_no_rsa"] = c2Cert
	reencryptedOpen["mobile_no_rsa"] = c2Mob
	reencryptedOpen["card_no_rsa"] = c2Card
	r2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", reencryptedOpen, nil, false)
	if stringValue(r2.Data["resp_code"]) != "00000000" || stringValue(r2.Data["multi_period_no"]) != mpNo {
		t.Fatalf("re-encrypted open replay failed: %+v vs %+v", r2.Data, r1.Data)
	}
	if len(app.subscriptions) != 1 {
		t.Fatalf("expected 1 subscription after re-encrypted replay, got %d", len(app.subscriptions))
	}

	// Different sensitive plaintext OR different non-sensitive field must STILL reject 22000004!
	diffPlainOpen := copyMap(reencryptedOpen)
	diffPlainOpen["mobile_no_rsa"] = encryptKACRSA(t, app.creds.GatewayPublic, "13800138999")
	if rDiff := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", diffPlainOpen, nil, false); stringValue(rDiff.Data["resp_code"]) != "22000004" {
		t.Fatalf("different sensitive plaintext must reject 22000004, got %+v", rDiff.Data)
	}
	diffFieldOpen := copyMap(reencryptedOpen)
	diffFieldOpen["bank_id"] = "CCB"
	if rDiff2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", diffFieldOpen, nil, false); stringValue(rDiff2.Data["resp_code"]) != "22000004" {
		t.Fatalf("different bank_id must reject 22000004, got %+v", rDiff2.Data)
	}

	// 2. contract/sms/send/record: re-encrypted mobile replays 00000000 once; different mobile or msg_body rejects 22000004!
	sms1 := map[string]any{
		"req_seq_id": "RSA-SMS-1", "req_date": "20261118", "bill_no": "RSA-B1",
		"send_time": "20261118120000", "sms_notification_type": "1", "status": "S", "msg_body": "扣款通知",
		"user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
	}
	sms2 := copyMap(sms1)
	sms2["user_mobile_rsa"] = encryptKACRSA(t, app.creds.GatewayPublic, "13800138000")
	if sr1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", sms1, nil, false); stringValue(sr1.Data["resp_code"]) != "00000000" {
		t.Fatalf("sms1 failed: %+v", sr1.Data)
	}
	if sr2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", sms2, nil, false); stringValue(sr2.Data["resp_code"]) != "00000000" {
		t.Fatalf("re-encrypted sms replay failed: %+v", sr2.Data)
	}
	if app.subBills["RSA-B1"].SmsCount != 1 {
		t.Fatalf("re-encrypted sms incremented SmsCount to %d, want 1", app.subBills["RSA-B1"].SmsCount)
	}
	smsDiffMob := copyMap(sms1)
	smsDiffMob["user_mobile_rsa"] = encryptKACRSA(t, app.creds.GatewayPublic, "13900139000")
	if sr3 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", smsDiffMob, nil, false); stringValue(sr3.Data["resp_code"]) != "22000004" {
		t.Fatalf("different sms mobile plaintext must reject 22000004, got %+v", sr3.Data)
	}
	smsDiffBody := copyMap(sms2)
	smsDiffBody["msg_body"] = "篡改内容"
	if sr4 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", smsDiffBody, nil, false); stringValue(sr4.Data["resp_code"]) != "22000004" {
		t.Fatalf("different sms msg_body must reject 22000004, got %+v", sr4.Data)
	}

	// 3. Report & request logs must NOT leak any decrypted sensitive plaintext!
	if err := app.WriteReport(); err != nil {
		t.Fatal(err)
	}
	for _, fname := range []string{"request-logs.json", "final-state.json", "events.ndjson"} {
		raw, err := os.ReadFile(filepath.Join(app.reportDir, fname))
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"110101199001011234", "13800138000", "6222020000000000000"} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("%s leaked decrypted sensitive plaintext %s", fname, secret)
			}
		}
	}
}

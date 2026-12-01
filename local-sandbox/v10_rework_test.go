package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestV10AggregationFeeSubsidySolReproAndPositiveAmounts(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	var notifyMu sync.Mutex
	notifiesBySeq := map[string]map[string]any{}
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		decoded := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		notifyMu.Lock()
		notifiesBySeq[stringValue(decoded["req_seq_id"])] = decoded
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	huifuID := "6666000100000001"
	reqDate := "20261118"
	subPartyID := "6666000100000081"
	subAcctID := "F00000081"

	// 1. Sol v9 exact reproduction: A_MICROPAY 0.61 (local fee AMT*0.0021 truncates to 0.00)
	// Requested allowance 0.01 is capped to 0.00 per catalog rule 2 (allowance > fee -> cap at fee)
	// and carries allowance_type="0", no_allowance_desc="5" (fee is 0).
	solReq := map[string]any{
		"huifu_id":                  huifuID,
		"req_date":                  reqDate,
		"req_seq_id":                "V10-SOL-061",
		"trade_type":                "A_MICROPAY",
		"trans_amt":                 "0.61",
		"goods_desc":                "Synthetic fee subsidy 0.61",
		"method_expand":             `{"auth_code":"281234000000000073"}`,
		"notify_url":                notifySrv.URL,
		"terminal_device_data":      `{"device_ip":"192.0.2.73","location":"+22.16/-42.32"}`,
		"combinedpay_data":          fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","acct_id":%q,"amount":"0.05"}]`, subPartyID, subAcctID),
		"combinedpay_data_fee_info": fmt.Sprintf(`{"huifu_id":%q,"acct_id":%q}`, subPartyID, subAcctID),
		"trans_fee_allowance_info":  `{"allowance_fee_amt":"0.01"}`,
	}
	solCreate := postGateway(t, app, gw, "/v4/trade/payment/create", solReq)
	assertDataCode(t, app, solCreate, "00000000")
	solReplay := postGateway(t, app, gw, "/v4/trade/payment/create", solReq)
	assertDataCode(t, app, solReplay, "00000000")
	if stringValue(solCreate.Data["tx_metadata"]) != stringValue(solReplay.Data["tx_metadata"]) {
		t.Fatalf("create vs replay tx_metadata mismatch: %s vs %s", solCreate.Data["tx_metadata"], solReplay.Data["tx_metadata"])
	}
	// Idempotency conflict check with modified payload
	solConflictReq := copyMap(solReq)
	solConflictReq["trans_amt"] = "0.62"
	solConflict := postGateway(t, app, gw, "/v4/trade/payment/create", solConflictReq)
	assertDataCode(t, app, solConflict, "LS000006")

	solQP := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V10-SOL-061",
	})
	assertDataCode(t, app, solQP, "00000000")
	solQS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V10-SOL-061",
	})
	assertDataCode(t, app, solQS, "00000000")
	if stringValue(solQP.Data["trans_stat"]) != "P" || stringValue(solQS.Data["trans_stat"]) != "S" {
		t.Fatalf("expected P->S, got %s -> %s", solQP.Data["trans_stat"], solQS.Data["trans_stat"])
	}

	decodeStageObj := func(t *testing.T, stage string, isQuery bool, meta map[string]any, key string) map[string]any {
		t.Helper()
		raw, exists := meta[key]
		if !exists {
			t.Fatalf("%s missing %s in tx_metadata: %+v", stage, key, meta)
		}
		if isQuery {
			str, ok := raw.(string)
			if !ok {
				t.Fatalf("%s query tx_metadata.%s must be String(JSON Object), got %T", stage, key, raw)
			}
			obj, err := parseJSONStringObject(str)
			if err != nil {
				t.Fatalf("%s decode query tx_metadata.%s: %v", stage, key, err)
			}
			return obj
		}
		obj, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("%s create tx_metadata.%s must be Object, got %T", stage, key, raw)
		}
		return obj
	}
	decodeStageArr := func(t *testing.T, stage string, isQuery bool, meta map[string]any, key string) []any {
		t.Helper()
		raw, exists := meta[key]
		if !exists {
			t.Fatalf("%s missing %s in tx_metadata: %+v", stage, key, meta)
		}
		if isQuery {
			str, ok := raw.(string)
			if !ok {
				t.Fatalf("%s query tx_metadata.%s must be String(JSON Array), got %T", stage, key, raw)
			}
			var arr []any
			if err := json.Unmarshal([]byte(str), &arr); err != nil {
				t.Fatalf("%s decode query tx_metadata.%s: %v", stage, key, err)
			}
			return arr
		}
		arr, ok := raw.([]any)
		if !ok {
			t.Fatalf("%s create tx_metadata.%s must be Array, got %T", stage, key, raw)
		}
		return arr
	}

	for _, st := range []struct {
		name    string
		data    map[string]any
		isQuery bool
	}{
		{"create", solCreate.Data, false},
		{"replay", solReplay.Data, false},
		{"query-P", solQP.Data, true},
		{"query-S", solQS.Data, true},
	} {
		txMetaStr, ok := st.data["tx_metadata"].(string)
		if !ok {
			t.Fatalf("%s tx_metadata must be JSON string, got %T", st.name, st.data["tx_metadata"])
		}
		meta, err := parseJSONStringObject(txMetaStr)
		if err != nil {
			t.Fatalf("%s decode tx_metadata: %v", st.name, err)
		}
		td := decodeStageObj(t, st.name, st.isQuery, meta, "terminal_device_data")
		if stringValue(td["terminal_ip"]) != "192.0.2.73" || stringValue(td["terminal_location"]) != "+22.16/-42.32" {
			t.Fatalf("%s terminal_device_data mismatch: %+v", st.name, td)
		}
		cp := decodeStageArr(t, st.name, st.isQuery, meta, "combinedpay_data")
		if len(cp) != 1 {
			t.Fatalf("%s combinedpay_data len=%d, want 1", st.name, len(cp))
		}
		cf := decodeStageObj(t, st.name, st.isQuery, meta, "combinedpay_data_fee_info")
		if stringValue(cf["huifu_id"]) != subPartyID || stringValue(cf["acct_id"]) != subAcctID || stringValue(cf["combinedpay_fee_amt"]) != "0.00" {
			t.Fatalf("%s combinedpay_data_fee_info mismatch: %+v", st.name, cf)
		}
		al := decodeStageObj(t, st.name, st.isQuery, meta, "trans_fee_allowance_info")
		if stringValue(al["receivable_fee_amt"]) != "0.00" || stringValue(al["actual_fee_amt"]) != "0.00" || stringValue(al["allowance_fee_amt"]) != "0.00" {
			t.Fatalf("%s trans_fee_allowance_info amounts mismatch: %+v", st.name, al)
		}
		if st.isQuery {
			if stringValue(al["allowance_type"]) != "0" || stringValue(al["no_allowance_desc"]) != "5" {
				t.Fatalf("%s query trans_fee_allowance_info status mismatch: %+v", st.name, al)
			}
			pf, err := parseJSONStringObject(stringValue(st.data["payment_fee"]))
			if err != nil || stringValue(pf["fee_amount"]) != "0.00" {
				t.Fatalf("%s payment_fee mismatch: %v %+v", st.name, err, pf)
			}
		} else {
			if _, hasType := al["allowance_type"]; hasType {
				t.Fatalf("%s create sync should not emit query-only allowance_type: %+v", st.name, al)
			}
		}
	}

	// Verify signed async notify for Sol 0.61
	notifyMu.Lock()
	solNotify := notifiesBySeq["V10-SOL-061"]
	notifyMu.Unlock()
	if solNotify == nil {
		t.Fatalf("missing signed async notify for V10-SOL-061")
	}
	if _, hasTxMeta := solNotify["tx_metadata"]; hasTxMeta {
		t.Fatalf("async notify must not include tx_metadata wrapper: %+v", solNotify)
	}
	cfRaw, ok := solNotify["combinedpay_data_fee_info"].(string)
	if !ok {
		t.Fatalf("async combinedpay_data_fee_info must be JSON string, got %T", solNotify["combinedpay_data_fee_info"])
	}
	cfNotify, err := parseJSONStringObject(cfRaw)
	if err != nil || stringValue(cfNotify["huifu_id"]) != subPartyID || stringValue(cfNotify["acct_id"]) != subAcctID || stringValue(cfNotify["combinedpay_fee_amt"]) != "0.00" {
		t.Fatalf("async combinedpay_data_fee_info mismatch: %v %+v", err, cfNotify)
	}
	alNotify, ok := solNotify["trans_fee_allowance_info"].(map[string]any)
	if !ok {
		t.Fatalf("async trans_fee_allowance_info must be Object, got %T", solNotify["trans_fee_allowance_info"])
	}
	if stringValue(alNotify["receivable_fee_amt"]) != "0.00" || stringValue(alNotify["actual_fee_amt"]) != "0.00" ||
		stringValue(alNotify["allowance_fee_amt"]) != "0.00" || stringValue(alNotify["allowance_type"]) != "0" ||
		stringValue(alNotify["no_allowance_desc"]) != "5" {
		t.Fatalf("async trans_fee_allowance_info mismatch: %+v", alNotify)
	}

	// Verify stored Payment.TxMetadata was NOT mutated in place
	app.mu.Lock()
	stored := app.lookupPaymentByTupleLocked("aggregation", huifuID, reqDate, "V10-SOL-061")
	storedAllowance, _ := stored.TxMetadata["trans_fee_allowance_info"].(map[string]any)
	storedFeeInfo, _ := stored.TxMetadata["combinedpay_data_fee_info"].(map[string]any)
	app.mu.Unlock()
	if stringValue(storedAllowance["allowance_fee_amt"]) != "0.01" {
		t.Fatalf("stored trans_fee_allowance_info was mutated: %+v", storedAllowance)
	}
	if _, leaked := storedAllowance["receivable_fee_amt"]; leaked {
		t.Fatalf("stored trans_fee_allowance_info polluted with response field: %+v", storedAllowance)
	}
	if _, leaked := storedFeeInfo["combinedpay_fee_amt"]; leaked {
		t.Fatalf("stored combinedpay_data_fee_info polluted with response field: %+v", storedFeeInfo)
	}

	// 2. Positive-fee synthetic matrix: trans_amt=100.00 -> local fee 0.21 (21 fen),
	// combinedpay_data=20.00 -> subsidy fee 0.04 (4 fen) or 15.00+10.00=25.00 -> 0.05 (5 fen).
	cases := []struct {
		seq                string
		tradeType          string
		methodExpand       string
		transAmt           string
		combinedData       string
		allowanceReq       string
		wantReceivable     string
		wantAllowance      string
		wantActual         string
		wantType           string
		wantQueryNoDesc    string
		wantAsyncHasNoDesc bool
		wantCombinedFee    string
	}{
		{
			seq: "V10-POS-PARTIAL", tradeType: "A_MICROPAY", methodExpand: `{"auth_code":"281234000000000101"}`,
			transAmt: "100.00",
			combinedData: fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","acct_id":%q,"amount":"20.00"}]`, subPartyID, subAcctID),
			allowanceReq: `{"allowance_fee_amt":"0.08"}`,
			wantReceivable: "0.21", wantAllowance: "0.08", wantActual: "0.13",
			wantType: "2", wantQueryNoDesc: "", wantAsyncHasNoDesc: false, wantCombinedFee: "0.04",
		},
		{
			seq: "V10-POS-FULL", tradeType: "A_NATIVE", methodExpand: `{"buyer_id":"2088000000000102"}`,
			transAmt: "100.00",
			combinedData: fmt.Sprintf(`[{"huifu_id":%q,"user_type":"channel","acct_id":%q,"amount":"15.00"},{"huifu_id":%q,"user_type":"agent","acct_id":%q,"amount":"10.00"}]`, subPartyID, subAcctID, subPartyID, subAcctID),
			allowanceReq: `{"allowance_fee_amt":"0.21"}`,
			wantReceivable: "0.21", wantAllowance: "0.21", wantActual: "0.00",
			wantType: "1", wantQueryNoDesc: "", wantAsyncHasNoDesc: false, wantCombinedFee: "0.05",
		},
		{
			seq: "V10-POS-OVERCAP", tradeType: "T_JSAPI", methodExpand: `{"sub_appid":"wx_sub_app","sub_openid":"wx_sub_open"}`,
			transAmt: "100.00",
			combinedData: fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","acct_id":%q,"amount":"20.00"}]`, subPartyID, subAcctID),
			allowanceReq: `{"allowance_fee_amt":"0.50"}`,
			wantReceivable: "0.21", wantAllowance: "0.21", wantActual: "0.00",
			wantType: "1", wantQueryNoDesc: "", wantAsyncHasNoDesc: false, wantCombinedFee: "0.04",
		},
		{
			seq: "V10-POS-OMITTED-AMT", tradeType: "A_NATIVE", methodExpand: `{"buyer_id":"2088000000000104"}`,
			transAmt: "100.00",
			combinedData: fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","acct_id":%q,"amount":"20.00"}]`, subPartyID, subAcctID),
			allowanceReq: `{}`,
			wantReceivable: "0.21", wantAllowance: "0.00", wantActual: "0.21",
			wantType: "0", wantQueryNoDesc: "9", wantAsyncHasNoDesc: true, wantCombinedFee: "0.04",
		},
		{
			seq: "V10-ZERO-FEE-CAP", tradeType: "A_NATIVE", methodExpand: `{"buyer_id":"2088000000000105"}`,
			transAmt: "4.76",
			combinedData: fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","acct_id":%q,"amount":"4.76"}]`, subPartyID, subAcctID),
			allowanceReq: `{"allowance_fee_amt":"0.01"}`,
			wantReceivable: "0.00", wantAllowance: "0.00", wantActual: "0.00",
			wantType: "0", wantQueryNoDesc: "5", wantAsyncHasNoDesc: true, wantCombinedFee: "0.00",
		},
	}

	for _, tc := range cases {
		t.Run(tc.seq, func(t *testing.T) {
			req := map[string]any{
				"huifu_id":                  huifuID,
				"req_date":                  reqDate,
				"req_seq_id":                tc.seq,
				"trade_type":                tc.tradeType,
				"trans_amt":                 tc.transAmt,
				"goods_desc":                "v10 positive fee " + tc.seq,
				"method_expand":             tc.methodExpand,
				"notify_url":                notifySrv.URL,
				"combinedpay_data":          tc.combinedData,
				"combinedpay_data_fee_info": fmt.Sprintf(`{"huifu_id":%q,"acct_id":%q}`, subPartyID, subAcctID),
				"trans_fee_allowance_info":  tc.allowanceReq,
			}
			if isAggregationMicropay(tc.tradeType) {
				req["terminal_device_data"] = `{"device_ip":"192.0.2.11"}`
			}
			c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			c2 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			if stringValue(c1.Data["tx_metadata"]) != stringValue(c2.Data["tx_metadata"]) {
				t.Fatalf("create vs replay tx_metadata mismatch")
			}
			qp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": tc.seq,
			})
			qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": tc.seq,
			})
			if stringValue(qp.Data["trans_stat"]) != "P" || stringValue(qs.Data["trans_stat"]) != "S" {
				t.Fatalf("expected P->S, got %s->%s", qp.Data["trans_stat"], qs.Data["trans_stat"])
			}

			for _, stage := range []struct {
				name    string
				data    map[string]any
				isQuery bool
			}{
				{"create", c1.Data, false},
				{"replay", c2.Data, false},
				{"query-P", qp.Data, true},
				{"query-S", qs.Data, true},
			} {
				meta, err := parseJSONStringObject(stringValue(stage.data["tx_metadata"]))
				if err != nil {
					t.Fatalf("%s decode tx_metadata: %v", stage.name, err)
				}
				_ = decodeStageArr(t, stage.name, stage.isQuery, meta, "combinedpay_data")
				cf := decodeStageObj(t, stage.name, stage.isQuery, meta, "combinedpay_data_fee_info")
				if stringValue(cf["combinedpay_fee_amt"]) != tc.wantCombinedFee {
					t.Fatalf("%s combinedpay_fee_amt=%s, want %s", stage.name, cf["combinedpay_fee_amt"], tc.wantCombinedFee)
				}
				al := decodeStageObj(t, stage.name, stage.isQuery, meta, "trans_fee_allowance_info")
				if stringValue(al["receivable_fee_amt"]) != tc.wantReceivable ||
					stringValue(al["allowance_fee_amt"]) != tc.wantAllowance ||
					stringValue(al["actual_fee_amt"]) != tc.wantActual {
					t.Fatalf("%s allowance amounts mismatch: got %+v", stage.name, al)
				}
				if stage.isQuery {
					if stringValue(al["allowance_type"]) != tc.wantType {
						t.Fatalf("%s allowance_type=%q, want %q", stage.name, al["allowance_type"], tc.wantType)
					}
					noDesc, exists := al["no_allowance_desc"]
					if !exists || stringValue(noDesc) != tc.wantQueryNoDesc {
						t.Fatalf("%s query no_allowance_desc=%v (exists=%v), want %q", stage.name, noDesc, exists, tc.wantQueryNoDesc)
					}
					pf, err := parseJSONStringObject(stringValue(stage.data["payment_fee"]))
					if err != nil || stringValue(pf["fee_amount"]) != tc.wantReceivable {
						t.Fatalf("%s payment_fee=%+v must align with receivable_fee_amt=%s", stage.name, pf, tc.wantReceivable)
					}
				}
			}

			notifyMu.Lock()
			note := notifiesBySeq[tc.seq]
			notifyMu.Unlock()
			if note == nil {
				t.Fatalf("missing async notify for %s", tc.seq)
			}
			if _, ok := note["combinedpay_data"].(string); !ok {
				t.Fatalf("async combinedpay_data must be String(JSON Array), got %T", note["combinedpay_data"])
			}
			cfNote, err := parseJSONStringObject(stringValue(note["combinedpay_data_fee_info"]))
			if err != nil || stringValue(cfNote["combinedpay_fee_amt"]) != tc.wantCombinedFee {
				t.Fatalf("async combinedpay_data_fee_info mismatch: %v %+v", err, cfNote)
			}
			alNote, ok := note["trans_fee_allowance_info"].(map[string]any)
			if !ok {
				t.Fatalf("async trans_fee_allowance_info must be Object, got %T", note["trans_fee_allowance_info"])
			}
			if stringValue(alNote["receivable_fee_amt"]) != tc.wantReceivable ||
				stringValue(alNote["allowance_fee_amt"]) != tc.wantAllowance ||
				stringValue(alNote["actual_fee_amt"]) != tc.wantActual ||
				stringValue(alNote["allowance_type"]) != tc.wantType {
				t.Fatalf("async trans_fee_allowance_info mismatch: %+v", alNote)
			}
			_, hasNoDesc := alNote["no_allowance_desc"]
			if hasNoDesc != tc.wantAsyncHasNoDesc {
				t.Fatalf("async no_allowance_desc presence=%v, want %v; obj=%+v", hasNoDesc, tc.wantAsyncHasNoDesc, alNote)
			}
			if tc.wantAsyncHasNoDesc && stringValue(alNote["no_allowance_desc"]) != tc.wantQueryNoDesc {
				t.Fatalf("async no_allowance_desc=%q, want %q", alNote["no_allowance_desc"], tc.wantQueryNoDesc)
			}
		})
	}

	// 3. Optional omission: unsent subsidy objects must NOT be fabricated (A_NATIVE without device omits tx_metadata completely)
	omitSeq := "V10-OMIT-SUB"
	omitCreate := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": omitSeq,
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "no subsidy",
		"notify_url": notifySrv.URL,
	})
	assertDataCode(t, app, omitCreate, "00000100")
	if _, hasTxMeta := omitCreate.Data["tx_metadata"]; hasTxMeta {
		t.Fatalf("unsent optional objects must not fabricate tx_metadata: %+v", omitCreate.Data)
	}
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": omitSeq})
	omitQS := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": omitSeq})
	if _, hasTxMeta := omitQS.Data["tx_metadata"]; hasTxMeta {
		t.Fatalf("query must not fabricate tx_metadata when omitted: %+v", omitQS.Data)
	}
	notifyMu.Lock()
	omitNote := notifiesBySeq[omitSeq]
	notifyMu.Unlock()
	for _, k := range []string{"combinedpay_data", "combinedpay_data_fee_info", "trans_fee_allowance_info"} {
		if _, exists := omitNote[k]; exists {
			t.Fatalf("async notify fabricated unsent optional field %s: %+v", k, omitNote)
		}
	}

	// 4. Only trans_fee_allowance_info sent -> only that object projected, no combinedpay_data_fee_info fabricated
	onlyAllowSeq := "V10-ONLY-ALLOW"
	onlyAllowCreate := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": onlyAllowSeq,
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "only allowance",
		"trans_fee_allowance_info": `{"allowance_fee_amt":"0.05"}`, "notify_url": notifySrv.URL,
	})
	onlyAllowMeta, err := parseJSONStringObject(stringValue(onlyAllowCreate.Data["tx_metadata"]))
	if err != nil {
		t.Fatalf("onlyAllow missing tx_metadata: %v", err)
	}
	if _, exists := onlyAllowMeta["combinedpay_data_fee_info"]; exists {
		t.Fatalf("must not fabricate unsent combinedpay_data_fee_info: %+v", onlyAllowMeta)
	}
	alOnly := onlyAllowMeta["trans_fee_allowance_info"].(map[string]any)
	if stringValue(alOnly["receivable_fee_amt"]) != "0.21" || stringValue(alOnly["allowance_fee_amt"]) != "0.05" || stringValue(alOnly["actual_fee_amt"]) != "0.16" {
		t.Fatalf("onlyAllow mismatch: %+v", alOnly)
	}

	// 5. Invalid subsidy inputs rejected with LS200008 (including explicit 0.00 allowance_fee_amt)
	for _, bad := range []struct {
		seq   string
		field string
		val   string
	}{
		{"V10-BAD-1", "combinedpay_data", `{"amount":"0.05"}`},
		{"V10-BAD-2", "combinedpay_data_fee_info", `[]`},
		{"V10-BAD-3", "trans_fee_allowance_info", `{"allowance_fee_amt":"-0.01"}`},
		{"V10-BAD-4", "trans_fee_allowance_info", `{"allowance_fee_amt":"0.015"}`},
		{"V10-BAD-5", "trans_fee_allowance_info", `{"allowance_fee_amt":0.01}`},
		{"V10-BAD-6", "combinedpay_data", `[{"huifu_id":"6666000100000081","amount":0.05}]`},
		{"V10-BAD-7", "trans_fee_allowance_info", `{"allowance_fee_amt":"0.00"}`},
		{"V10-BAD-8", "combinedpay_data", `[{"huifu_id":"6666000100000081","amount":"1.5"}]`},
		{"V10-BAD-9", "combinedpay_data", `[{"huifu_id":123,"amount":"1.00"}]`},
	} {
		req := map[string]any{
			"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": bad.seq,
			"trade_type": "A_NATIVE", "trans_amt": "10.00", "goods_desc": "bad subsidy",
			bad.field: bad.val,
		}
		res := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, res, "LS200008")
	}

	// 6. Legacy r4 compat preserves object tx_metadata & raw fields unmodified
	appR4 := newTestAppWithOptions(t, AppOptions{LegacyR4Compat: true, EnforceCloseMinAge: false})
	gwR4 := appR4.gatewayHandler()
	r4Create := postGateway(t, appR4, gwR4, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V10-R4-SUB",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "r4 subsidy compat",
		"combinedpay_data_fee_info": `{"fee_flag":"1","fee_amt":"0.01"}`,
		"trans_fee_allowance_info":  `{"allowance_type":"MERCHANT","allowance_amt":"0.01"}`,
	})
	r4Meta, ok := r4Create.Data["tx_metadata"].(map[string]any)
	if !ok {
		t.Fatalf("r4Compat tx_metadata must remain object, got %T", r4Create.Data["tx_metadata"])
	}
	r4Allow, _ := r4Meta["trans_fee_allowance_info"].(map[string]any)
	if stringValue(r4Allow["allowance_type"]) != "MERCHANT" {
		t.Fatalf("r4Compat altered legacy trans_fee_allowance_info: %+v", r4Allow)
	}
}

func TestV10AggregationFeeSubsidyConcurrencyIsolation(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			seq := fmt.Sprintf("V10-CONC-%02d", i)
			amtYuan := (i + 1) * 50 // 50.00, 100.00, ... -> distinct fees
			transAmt := fmt.Sprintf("%d.00", amtYuan)
			wantReceivable := queryFeeAmount(transAmt)
			subAmt := fmt.Sprintf("%d.00", (i+1)*10)
			wantCombinedFee := queryFeeAmount(subAmt)
			req := map[string]any{
				"huifu_id":                  huifuID,
				"req_date":                  reqDate,
				"req_seq_id":                seq,
				"trade_type":                "A_MICROPAY",
				"trans_amt":                 transAmt,
				"goods_desc":                "concurrent subsidy",
				"method_expand":             `{"auth_code":"281234000000000200"}`,
				"terminal_device_data":      `{"device_ip":"192.0.2.11"}`,
				"combinedpay_data":          fmt.Sprintf(`[{"huifu_id":"6666000100000081","user_type":"agent","acct_id":"F00000081","amount":%q}]`, subAmt),
				"combinedpay_data_fee_info": `{"huifu_id":"6666000100000081","acct_id":"F00000081"}`,
				"trans_fee_allowance_info":  `{"allowance_fee_amt":"0.05"}`,
			}
			c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			c2 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			if stringValue(c1.Data["tx_metadata"]) != stringValue(c2.Data["tx_metadata"]) {
				errs <- fmt.Errorf("%s create/replay mismatch", seq)
				return
			}
			for q := 0; q < 2; q++ {
				qr := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
					"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": seq,
				})
				meta, err := parseJSONStringObject(stringValue(qr.Data["tx_metadata"]))
				if err != nil {
					errs <- fmt.Errorf("%s query decode: %v", seq, err)
					return
				}
				cfStr, ok := meta["combinedpay_data_fee_info"].(string)
				if !ok {
					errs <- fmt.Errorf("%s query combinedpay_data_fee_info not string: %T", seq, meta["combinedpay_data_fee_info"])
					return
				}
				cf, err := parseJSONStringObject(cfStr)
				if err != nil {
					errs <- fmt.Errorf("%s query decode combinedpay_data_fee_info: %v", seq, err)
					return
				}
				alStr, ok := meta["trans_fee_allowance_info"].(string)
				if !ok {
					errs <- fmt.Errorf("%s query trans_fee_allowance_info not string: %T", seq, meta["trans_fee_allowance_info"])
					return
				}
				al, err := parseJSONStringObject(alStr)
				if err != nil {
					errs <- fmt.Errorf("%s query decode trans_fee_allowance_info: %v", seq, err)
					return
				}
				if stringValue(cf["combinedpay_fee_amt"]) != wantCombinedFee || stringValue(al["receivable_fee_amt"]) != wantReceivable {
					errs <- fmt.Errorf("%s cross-order mismatch: cf=%+v al=%+v want=%s/%s", seq, cf, al, wantCombinedFee, wantReceivable)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestV10HostingMergeRefundSyncVsQueryAndNotify(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	var notifyMu sync.Mutex
	refundNotifies := map[string]map[string]any{}
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		decoded := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		notifyMu.Lock()
		if stringValue(decoded["trans_type"]) == "TRANS_REFUND" {
			refundNotifies[stringValue(decoded["req_seq_id"])] = decoded
		}
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": reqDate, "req_seq_id": "V10-MERGE-PAY", "huifu_id": huifuID,
		"trans_amt": "1.00", "goods_desc": "merge refund contract check", "pre_order_type": "1",
		"merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "V10-SUB-Y", "sub_huifu_id": "6666000100000071", "sub_trans_amt": "0.43", "delay_acct_flag": "Y"},
			{"sub_req_seq_id": "V10-SUB-N", "sub_huifu_id": "6666000100000072", "sub_trans_amt": "0.57", "delay_acct_flag": "N"},
		}),
		"notify_url":   notifySrv.URL,
		"hosting_data": `{"project_title":"V10Merge","project_id":"PJ_V10"}`,
	})
	assertDataCode(t, app, pre, "00000000")
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{
		"req_seq_id": "V10-MERGE-PAY", "pre_order_id": stringValue(pre.Data["pre_order_id"]),
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("hosting confirm failed %d: %+v", code, body)
	}

	pq := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": reqDate, "req_seq_id": "V10-MERGE-PQ", "huifu_id": huifuID,
		"org_req_date": reqDate, "org_req_seq_id": "V10-MERGE-PAY",
	})
	var paySubs []map[string]any
	if err := json.Unmarshal([]byte(stringValue(pq.Data["sub_orders_response"])), &paySubs); err != nil || len(paySubs) != 2 {
		t.Fatalf("queryorderinfo sub_orders_response mismatch: %v %+v", err, pq.Data)
	}

	refundCases := []struct {
		tag        string
		seq        string
		subSeq     string
		subHuifu   string
		amt        string
		orgSubHF   string
		orgSubReq  string
		wantFreeze string
	}{
		{"Y", "V10-RF-Y", "V10-RF-Y-1", "6666000100000071", "0.23", stringValue(paySubs[0]["sub_hf_seq_id"]), "", "FREEZE"},
		{"N", "V10-RF-N", "V10-RF-N-1", "6666000100000072", "0.03", "", "V10-SUB-N", "UNFREEZE"},
	}

	for _, rc := range refundCases {
		subReq := map[string]any{
			"sub_req_date":     reqDate,
			"sub_req_seq_id":   rc.subSeq,
			"sub_huifu_id":     rc.subHuifu,
			"sub_ord_amt":      rc.amt,
			"org_sub_req_date": reqDate,
		}
		if rc.orgSubHF != "" {
			subReq["org_sub_hf_seq_id"] = rc.orgSubHF
		} else {
			subReq["org_sub_req_seq_id"] = rc.orgSubReq
		}
		rfReq := map[string]any{
			"req_date": reqDate, "req_seq_id": rc.seq, "huifu_id": huifuID,
			"org_req_date": reqDate, "org_req_seq_id": "V10-MERGE-PAY",
			"ord_amt": rc.amt, "notify_url": notifySrv.URL,
			"sub_orders_request": compactJSONString([]map[string]any{subReq}),
		}

		// Initial acceptance & P-state replay: summary only, NO sub_orders_response
		rf1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
		rf2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
		for _, r := range []struct {
			label string
			data  map[string]any
		}{{"init", rf1.Data}, {"p-replay", rf2.Data}} {
			if stringValue(r.data["resp_code"]) != "00000000" || stringValue(r.data["trans_stat"]) != "P" {
				t.Fatalf("%s %s unexpected: %+v", rc.seq, r.label, r.data)
			}
			if _, hasSub := r.data["sub_orders_response"]; hasSub {
				t.Fatalf("%s %s htRefund sync response must not include sub_orders_response per contract: %+v", rc.seq, r.label, r.data)
			}
		}

		// queryRefundInfo P & S: MUST include sub_orders_response with snapshotted fund_freeze_stat
		rq1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": reqDate, "req_seq_id": rc.seq + "-Q1", "huifu_id": huifuID,
			"org_req_date": reqDate, "org_req_seq_id": rc.seq,
		})
		rq2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": reqDate, "req_seq_id": rc.seq + "-Q2", "huifu_id": huifuID,
			"org_req_date": reqDate, "org_req_seq_id": rc.seq,
		})
		if stringValue(rq1.Data["trans_stat"]) != "P" || stringValue(rq2.Data["trans_stat"]) != "S" {
			t.Fatalf("%s queryRefundInfo expected P->S, got %s->%s", rc.seq, rq1.Data["trans_stat"], rq2.Data["trans_stat"])
		}
		for _, q := range []struct {
			data           map[string]any
			expectSettled  bool
			wantActualRef  string
		}{
			{rq1.Data, false, ""},
			{rq2.Data, true, rc.amt},
		} {
			var subs []map[string]any
			if err := json.Unmarshal([]byte(stringValue(q.data["sub_orders_response"])), &subs); err != nil || len(subs) != 1 {
				t.Fatalf("%s queryRefundInfo missing sub_orders_response: %v %+v", rc.seq, err, q.data)
			}
			if stringValue(subs[0]["fund_freeze_stat"]) != rc.wantFreeze ||
				stringValue(subs[0]["sub_ord_amt"]) != rc.amt {
				t.Fatalf("%s queryRefundInfo sub snapshot mismatch: %+v", rc.seq, subs[0])
			}
			if q.expectSettled {
				if stringValue(subs[0]["sub_actual_ref_amt"]) != q.wantActualRef || stringValue(subs[0]["sub_total_ref_amt"]) != rc.amt {
					t.Fatalf("%s queryRefundInfo settled sub amounts mismatch: %+v", rc.seq, subs[0])
				}
			} else {
				if _, hasActual := subs[0]["sub_actual_ref_amt"]; hasActual {
					t.Fatalf("%s queryRefundInfo P state must omit sub_actual_ref_amt (min 0.01 when present): %+v", rc.seq, subs[0])
				}
				if _, hasTotal := subs[0]["sub_total_ref_amt"]; hasTotal {
					t.Fatalf("%s queryRefundInfo first P state must omit sub_total_ref_amt when zero: %+v", rc.seq, subs[0])
				}
			}
		}

		// S-state htRefund replay: still summary only, NO sub_orders_response
		rf3 := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfReq)
		if stringValue(rf3.Data["trans_stat"]) != "S" {
			t.Fatalf("%s S-replay trans_stat=%s, want S", rc.seq, rf3.Data["trans_stat"])
		}
		if _, hasSub := rf3.Data["sub_orders_response"]; hasSub {
			t.Fatalf("%s S-replay htRefund must not include sub_orders_response: %+v", rc.seq, rf3.Data)
		}

		// Signed refund notify: MUST include sub_orders_response matching queryRefundInfo
		notifyMu.Lock()
		rn := refundNotifies[rc.seq]
		notifyMu.Unlock()
		if rn == nil {
			t.Fatalf("%s missing signed refund notify", rc.seq)
		}
		var nSubs []map[string]any
		if err := json.Unmarshal([]byte(stringValue(rn["sub_orders_response"])), &nSubs); err != nil || len(nSubs) != 1 {
			t.Fatalf("%s refund notify missing sub_orders_response: %v %+v", rc.seq, err, rn)
		}
		if stringValue(nSubs[0]["fund_freeze_stat"]) != rc.wantFreeze || stringValue(nSubs[0]["sub_actual_ref_amt"]) != rc.amt {
			t.Fatalf("%s refund notify sub snapshot mismatch: %+v", rc.seq, nSubs[0])
		}
	}
}

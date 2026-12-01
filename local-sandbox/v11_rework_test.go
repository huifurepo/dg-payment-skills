package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func decodeQueryTxMetaObj(t *testing.T, stage string, meta map[string]any, key string) map[string]any {
	t.Helper()
	raw, exists := meta[key]
	if !exists {
		t.Fatalf("%s missing tx_metadata.%s: %+v", stage, key, meta)
	}
	str, ok := raw.(string)
	if !ok {
		t.Fatalf("%s tx_metadata.%s must be String(JSON Object), got %T (%+v)", stage, key, raw, raw)
	}
	obj, err := parseJSONStringObject(str)
	if err != nil {
		t.Fatalf("%s decode tx_metadata.%s=%q: %v", stage, key, str, err)
	}
	return obj
}

func decodeQueryTxMetaArr(t *testing.T, stage string, meta map[string]any, key string) []any {
	t.Helper()
	raw, exists := meta[key]
	if !exists {
		t.Fatalf("%s missing tx_metadata.%s: %+v", stage, key, meta)
	}
	str, ok := raw.(string)
	if !ok {
		t.Fatalf("%s tx_metadata.%s must be String(JSON Array), got %T (%+v)", stage, key, raw, raw)
	}
	var arr []any
	if err := json.Unmarshal([]byte(str), &arr); err != nil {
		t.Fatalf("%s decode tx_metadata.%s=%q: %v", stage, key, str, err)
	}
	return arr
}

func TestV11AggregationQueryTxMetadataNestedStringEncodingAllBranches(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	var notifyMu sync.Mutex
	notifies := map[string]map[string]any{}
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		decoded := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		notifyMu.Lock()
		notifies[stringValue(decoded["req_seq_id"])] = decoded
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	huifuID := "6666000100000001"
	reqDate := "20261118"
	subParty := "6666000100000081"
	subAcct := "F00000081"

	branches := []struct {
		seq          string
		tradeType    string
		methodExpand string
		immediateS   bool
	}{
		{"V11-ENC-AMICRO", "A_MICROPAY", `{"auth_code":"281234000000001101"}`, false},
		{"V11-ENC-ANAT", "A_NATIVE", `{"buyer_id":"2088000000001102"}`, false},
		{"V11-ENC-TJSAPI", "T_JSAPI", `{"sub_appid":"wx_sub","sub_openid":"wx_open"}`, false},
		{"V11-ENC-TMICRO", "T_MICROPAY", `{"auth_code":"134567890123456789"}`, true},
		{"V11-ENC-UNAT", "U_NATIVE", `{}`, false},
		{"V11-ENC-DNAT", "D_NATIVE", `{}`, false},
	}

	for _, br := range branches {
		t.Run(br.seq, func(t *testing.T) {
			req := map[string]any{
				"huifu_id":                  huifuID,
				"req_date":                  reqDate,
				"req_seq_id":                br.seq,
				"trade_type":                br.tradeType,
				"trans_amt":                 "100.00",
				"goods_desc":                "v11 encoding " + br.tradeType,
				"method_expand":             br.methodExpand,
				"notify_url":                notifySrv.URL,
				"acct_split_bunch":          `{"acct_infos":[{"huifu_id":"6666000100000082","div_amt":"10.00"}]}`,
				"terminal_device_data":      `{"device_ip":"192.0.2.88","device_mac":"02:00:00:00:00:88","location":"+31.23/-121.47"}`,
				"combinedpay_data":          fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","acct_id":%q,"amount":"20.00"}]`, subParty, subAcct),
				"combinedpay_data_fee_info": fmt.Sprintf(`{"huifu_id":%q,"acct_id":%q}`, subParty, subAcct),
				"trans_fee_allowance_info":  `{"allowance_fee_amt":"0.08"}`,
			}
			c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			c2 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			if stringValue(c1.Data["resp_code"]) != "00000000" && stringValue(c1.Data["resp_code"]) != "00000100" {
				t.Fatalf("create failed: %+v", c1.Data)
			}
			if stringValue(c1.Data["tx_metadata"]) != stringValue(c2.Data["tx_metadata"]) {
				t.Fatalf("create vs replay tx_metadata mismatch")
			}

			// Create & replay keep single-decoded objects/arrays inside tx_metadata (local create contract)
			for _, st := range []struct {
				name string
				data map[string]any
			}{{"create", c1.Data}, {"replay", c2.Data}} {
				metaStr, ok := st.data["tx_metadata"].(string)
				if !ok {
					t.Fatalf("%s tx_metadata must be string, got %T", st.name, st.data["tx_metadata"])
				}
				meta, err := parseJSONStringObject(metaStr)
				if err != nil {
					t.Fatalf("%s decode tx_metadata: %v", st.name, err)
				}
				if _, ok := meta["acct_split_bunch"].(map[string]any); !ok {
					t.Fatalf("%s create acct_split_bunch must be Object, got %T", st.name, meta["acct_split_bunch"])
				}
				if _, ok := meta["terminal_device_data"].(map[string]any); !ok {
					t.Fatalf("%s create terminal_device_data must be Object, got %T", st.name, meta["terminal_device_data"])
				}
				if _, ok := meta["combinedpay_data"].([]any); !ok {
					t.Fatalf("%s create combinedpay_data must be Array, got %T", st.name, meta["combinedpay_data"])
				}
				if _, ok := meta["combinedpay_data_fee_info"].(map[string]any); !ok {
					t.Fatalf("%s create combinedpay_data_fee_info must be Object, got %T", st.name, meta["combinedpay_data_fee_info"])
				}
				if _, ok := meta["trans_fee_allowance_info"].(map[string]any); !ok {
					t.Fatalf("%s create trans_fee_allowance_info must be Object, got %T", st.name, meta["trans_fee_allowance_info"])
				}
			}

			// Query P and S: outer tx_metadata is String(JSON Object), all 5 subtable fields are String(JSON)
			q1 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": br.seq,
			})
			q2 := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": br.seq,
			})
			if br.immediateS {
				if stringValue(q1.Data["trans_stat"]) != "S" || stringValue(q2.Data["trans_stat"]) != "S" {
					t.Fatalf("expected S->S for %s, got %s->%s", br.tradeType, q1.Data["trans_stat"], q2.Data["trans_stat"])
				}
			} else if stringValue(q1.Data["trans_stat"]) != "P" || stringValue(q2.Data["trans_stat"]) != "S" {
				t.Fatalf("expected P->S for %s, got %s->%s", br.tradeType, q1.Data["trans_stat"], q2.Data["trans_stat"])
			}

			for _, st := range []struct {
				name string
				data map[string]any
			}{{"query-1", q1.Data}, {"query-2", q2.Data}} {
				metaStr, ok := st.data["tx_metadata"].(string)
				if !ok {
					t.Fatalf("%s tx_metadata must be string, got %T", st.name, st.data["tx_metadata"])
				}
				meta, err := parseJSONStringObject(metaStr)
				if err != nil {
					t.Fatalf("%s decode tx_metadata: %v", st.name, err)
				}
				split := decodeQueryTxMetaObj(t, st.name, meta, "acct_split_bunch")
				if infos, ok := split["acct_infos"].([]any); !ok || len(infos) != 1 {
					t.Fatalf("%s acct_split_bunch.acct_infos must be Array: %+v", st.name, split)
				}
				td := decodeQueryTxMetaObj(t, st.name, meta, "terminal_device_data")
				if len(td) != 2 || stringValue(td["terminal_ip"]) != "192.0.2.88" || stringValue(td["terminal_location"]) != "+31.23/-121.47" {
					t.Fatalf("%s terminal_device_data mismatch: %+v", st.name, td)
				}
				cp := decodeQueryTxMetaArr(t, st.name, meta, "combinedpay_data")
				if len(cp) != 1 {
					t.Fatalf("%s combinedpay_data len=%d, want 1", st.name, len(cp))
				}
				cf := decodeQueryTxMetaObj(t, st.name, meta, "combinedpay_data_fee_info")
				if stringValue(cf["huifu_id"]) != subParty || stringValue(cf["acct_id"]) != subAcct || stringValue(cf["combinedpay_fee_amt"]) != "0.04" {
					t.Fatalf("%s combinedpay_data_fee_info mismatch: %+v", st.name, cf)
				}
				al := decodeQueryTxMetaObj(t, st.name, meta, "trans_fee_allowance_info")
				if stringValue(al["receivable_fee_amt"]) != "0.21" ||
					stringValue(al["actual_fee_amt"]) != "0.13" ||
					stringValue(al["allowance_fee_amt"]) != "0.08" ||
					stringValue(al["allowance_type"]) != "2" ||
					stringValue(al["no_allowance_desc"]) != "" {
					t.Fatalf("%s trans_fee_allowance_info mismatch: %+v", st.name, al)
				}
			}

			// Async notify: top-level verified types (combinedpay_data=Str, combinedpay_data_fee_info=Str, trans_fee_allowance_info=Obj, acct_split_bunch=Obj, mer_dev_location=Obj)
			notifyMu.Lock()
			note := notifies[br.seq]
			notifyMu.Unlock()
			if note == nil {
				t.Fatalf("missing signed async notify for %s", br.seq)
			}
			if _, hasTxMeta := note["tx_metadata"]; hasTxMeta {
				t.Fatalf("async notify must not wrap tx_metadata: %+v", note)
			}
			if _, ok := note["combinedpay_data"].(string); !ok {
				t.Fatalf("async combinedpay_data must be string, got %T", note["combinedpay_data"])
			}
			if _, ok := note["combinedpay_data_fee_info"].(string); !ok {
				t.Fatalf("async combinedpay_data_fee_info must be string, got %T", note["combinedpay_data_fee_info"])
			}
			if _, ok := note["trans_fee_allowance_info"].(map[string]any); !ok {
				t.Fatalf("async trans_fee_allowance_info must be Object, got %T", note["trans_fee_allowance_info"])
			}
			if _, ok := note["acct_split_bunch"].(map[string]any); !ok {
				t.Fatalf("async acct_split_bunch must be Object, got %T", note["acct_split_bunch"])
			}
			if _, ok := note["mer_dev_location"].(map[string]any); !ok {
				t.Fatalf("async mer_dev_location must be Object, got %T", note["mer_dev_location"])
			}
		})
	}
}

func TestV11SubsidyPartyIdentityAndAccountConsistency(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	var notifyMu sync.Mutex
	notifies := map[string]map[string]any{}
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		decoded := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		notifyMu.Lock()
		notifies[stringValue(decoded["req_seq_id"])] = decoded
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	huifuID := "6666000100000001"
	reqDate := "20261118"
	party81 := "6666000100000081"
	party82 := "6666000100000082"
	party99 := "6666000100000099"
	defaultAcct81 := localSandboxDefaultAcctID(party81)
	defaultAcct82 := localSandboxDefaultAcctID(party82)
	defaultAcct99 := localSandboxDefaultAcctID(party99)
	defaultAcct01 := localSandboxDefaultAcctID(huifuID)

	if defaultAcct01 != "F00000001" {
		t.Fatalf("default merchant profile acct=%q, want F00000001", defaultAcct01)
	}
	if defaultAcct81 == defaultAcct99 || defaultAcct81 == defaultAcct01 || defaultAcct99 == defaultAcct01 || defaultAcct99 == "F00000081" {
		t.Fatalf("simulated per-entity accounts must be distinct: 01=%s 81=%s 99=%s", defaultAcct01, defaultAcct81, defaultAcct99)
	}

	type wantRow struct {
		huifuID  string
		userType string
		acctID   string
		amount   string
	}
	type wantFee struct {
		huifuID string
		acctID  string
		feeAmt  string
	}
	cases := []struct {
		seq        string
		cp         string
		feeInfo    string
		wantRows   []wantRow
		wantBearer *wantFee
	}{
		{
			seq:     "V11-FEE-NO-ACCT",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","amount":"20.00"}]`, party81),
			feeInfo: fmt.Sprintf(`{"huifu_id":%q}`, party81),
			wantRows: []wantRow{
				{party81, "agent", defaultAcct81, "20.00"},
			},
			wantBearer: &wantFee{party81, defaultAcct81, "0.04"},
		},
		{
			seq:     "V11-SUBSIDY-NO-OPTIONAL",
			cp:      `[{"amount":"20.00"}]`,
			feeInfo: fmt.Sprintf(`{"huifu_id":%q}`, party81),
			wantRows: []wantRow{
				{party81, "agent", defaultAcct81, "20.00"},
			},
			wantBearer: &wantFee{party81, defaultAcct81, "0.04"},
		},
		{
			seq:        "V11-BR-NOCP",
			cp:         "",
			feeInfo:    `{}`,
			wantRows:   nil,
			wantBearer: &wantFee{huifuID, defaultAcct01, "0.00"},
		},
		{
			seq:     "V11-BR-MIX",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"user_type":"agent","acct_id":"F00000081","amount":"20.00"}]`, party81),
			feeInfo: fmt.Sprintf(`{"huifu_id":%q}`, party99),
			wantRows: []wantRow{
				{party81, "agent", "F00000081", "20.00"},
			},
			wantBearer: &wantFee{party99, defaultAcct99, "0.04"},
		},
		{
			seq:     "V11-SAME-ENTITY-FWD",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"user_type":"channel","acct_id":"F00000081","amount":"10.00"},{"huifu_id":%q,"amount":"10.00"}]`, party81, party81),
			feeInfo: fmt.Sprintf(`{"huifu_id":%q}`, party81),
			wantRows: []wantRow{
				{party81, "channel", "F00000081", "10.00"},
				{party81, "channel", "F00000081", "10.00"},
			},
			wantBearer: &wantFee{party81, "F00000081", "0.04"},
		},
		{
			seq:     "V11-SAME-ENTITY-REV",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"amount":"10.00"},{"huifu_id":%q,"user_type":"channel","acct_id":"F00000081","amount":"10.00"}]`, party81, party81),
			feeInfo: fmt.Sprintf(`{"huifu_id":%q}`, party81),
			wantRows: []wantRow{
				{party81, "channel", "F00000081", "10.00"},
				{party81, "channel", "F00000081", "10.00"},
			},
			wantBearer: &wantFee{party81, "F00000081", "0.04"},
		},
		{
			seq:     "V11-SAME-ENTITY-TWO-ACCTS",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"user_type":"channel","acct_id":"F00000081","amount":"10.00"},{"huifu_id":%q,"user_type":"agent","acct_id":"F00000082","amount":"10.00"}]`, party81, party81),
			feeInfo: fmt.Sprintf(`{"huifu_id":%q}`, party81),
			wantRows: []wantRow{
				{party81, "channel", "F00000081", "10.00"},
				{party81, "agent", "F00000082", "10.00"},
			},
			wantBearer: &wantFee{party81, defaultAcct81, "0.04"},
		},
		{
			seq:     "V11-MULTI-PARTY-EMPTY-BEARER",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"acct_id":"F00000081","amount":"10.00"},{"huifu_id":%q,"amount":"10.00"}]`, party81, party82),
			feeInfo: `{}`,
			wantRows: []wantRow{
				{party81, "agent", "F00000081", "10.00"},
				{party82, "agent", defaultAcct82, "10.00"},
			},
			wantBearer: &wantFee{huifuID, defaultAcct01, "0.04"},
		},
		{
			seq:     "V11-MULTI-PARTY-SECOND-BEARER",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"acct_id":"F00000081","amount":"10.00"},{"huifu_id":%q,"acct_id":"F00000082","amount":"10.00"}]`, party81, party82),
			feeInfo: fmt.Sprintf(`{"huifu_id":%q}`, party82),
			wantRows: []wantRow{
				{party81, "agent", "F00000081", "10.00"},
				{party82, "agent", "F00000082", "10.00"},
			},
			wantBearer: &wantFee{party82, "F00000082", "0.04"},
		},
		{
			seq:     "V11-MULTI-PARTY-ACCT-ONLY-BEARER",
			cp:      fmt.Sprintf(`[{"huifu_id":%q,"acct_id":"F00000081","amount":"10.00"},{"huifu_id":%q,"acct_id":"F00000082","amount":"10.00"}]`, party81, party82),
			feeInfo: `{"acct_id":"F00000082"}`,
			wantRows: []wantRow{
				{party81, "agent", "F00000081", "10.00"},
				{party82, "agent", "F00000082", "10.00"},
			},
			wantBearer: &wantFee{party82, "F00000082", "0.04"},
		},
		{
			seq:     "V11-OMIT-AMOUNT",
			cp:      fmt.Sprintf(`[{"huifu_id":%q}]`, party81),
			feeInfo: `{}`,
			wantRows: []wantRow{
				{party81, "agent", defaultAcct81, "0.00"},
			},
			wantBearer: &wantFee{party81, defaultAcct81, "0.00"},
		},
	}

	assertRows := func(t *testing.T, label string, got []any, want []wantRow) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s combinedpay_data len=%d, want %d (%+v)", label, len(got), len(want), got)
		}
		for i, w := range want {
			m, ok := got[i].(map[string]any)
			if !ok {
				t.Fatalf("%s combinedpay_data[%d] not object: %T", label, i, got[i])
			}
			if stringValue(m["huifu_id"]) != w.huifuID ||
				stringValue(m["user_type"]) != w.userType ||
				stringValue(m["acct_id"]) != w.acctID ||
				stringValue(m["amount"]) != w.amount {
				t.Fatalf("%s combinedpay_data[%d]=%+v, want %+v", label, i, m, w)
			}
		}
	}
	assertFee := func(t *testing.T, label string, got map[string]any, want wantFee) {
		t.Helper()
		if stringValue(got["huifu_id"]) != want.huifuID ||
			stringValue(got["acct_id"]) != want.acctID ||
			stringValue(got["combinedpay_fee_amt"]) != want.feeAmt {
			t.Fatalf("%s combinedpay_data_fee_info=%+v, want %+v", label, got, want)
		}
	}

	for _, tc := range cases {
		t.Run(tc.seq, func(t *testing.T) {
			req := map[string]any{
				"huifu_id":      huifuID,
				"req_date":      reqDate,
				"req_seq_id":    tc.seq,
				"trade_type":    "A_NATIVE",
				"trans_amt":     "100.00",
				"goods_desc":    "v11 party " + tc.seq,
				"method_expand": `{"buyer_id":"2088000000001199"}`,
				"notify_url":    notifySrv.URL,
			}
			if tc.cp != "" {
				req["combinedpay_data"] = tc.cp
			}
			if tc.feeInfo != "" {
				req["combinedpay_data_fee_info"] = tc.feeInfo
			}
			c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			assertDataCode(t, app, c1, "00000100")
			c2 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			assertDataCode(t, app, c2, "00000000")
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

			// Check create/replay
			cMeta, err := parseJSONStringObject(stringValue(c1.Data["tx_metadata"]))
			if err != nil {
				t.Fatalf("create decode tx_metadata: %v", err)
			}
			if tc.wantRows != nil {
				assertRows(t, "create", cMeta["combinedpay_data"].([]any), tc.wantRows)
			} else if _, exists := cMeta["combinedpay_data"]; exists {
				t.Fatalf("create fabricated omitted combinedpay_data: %+v", cMeta)
			}
			if tc.wantBearer != nil {
				assertFee(t, "create", cMeta["combinedpay_data_fee_info"].(map[string]any), *tc.wantBearer)
			}

			// Check query-P and query-S (nested JSON strings!)
			for _, q := range []struct {
				name string
				data map[string]any
			}{{"query-P", qp.Data}, {"query-S", qs.Data}} {
				qMeta, err := parseJSONStringObject(stringValue(q.data["tx_metadata"]))
				if err != nil {
					t.Fatalf("%s decode tx_metadata: %v", q.name, err)
				}
				if tc.wantRows != nil {
					assertRows(t, q.name, decodeQueryTxMetaArr(t, q.name, qMeta, "combinedpay_data"), tc.wantRows)
				} else if _, exists := qMeta["combinedpay_data"]; exists {
					t.Fatalf("%s fabricated omitted combinedpay_data: %+v", q.name, qMeta)
				}
				if tc.wantBearer != nil {
					assertFee(t, q.name, decodeQueryTxMetaObj(t, q.name, qMeta, "combinedpay_data_fee_info"), *tc.wantBearer)
				}
			}

			// Check signed async notify
			notifyMu.Lock()
			note := notifies[tc.seq]
			notifyMu.Unlock()
			if note == nil {
				t.Fatalf("missing notify for %s", tc.seq)
			}
			if tc.wantRows != nil {
				cpStr, ok := note["combinedpay_data"].(string)
				if !ok {
					t.Fatalf("notify combinedpay_data must be string, got %T", note["combinedpay_data"])
				}
				var nRows []any
				if err := json.Unmarshal([]byte(cpStr), &nRows); err != nil {
					t.Fatalf("notify decode combinedpay_data: %v", err)
				}
				assertRows(t, "notify", nRows, tc.wantRows)
			} else if _, exists := note["combinedpay_data"]; exists {
				t.Fatalf("notify fabricated omitted combinedpay_data: %+v", note)
			}
			if tc.wantBearer != nil {
				cfStr, ok := note["combinedpay_data_fee_info"].(string)
				if !ok {
					t.Fatalf("notify combinedpay_data_fee_info must be string, got %T", note["combinedpay_data_fee_info"])
				}
				nFee, err := parseJSONStringObject(cfStr)
				if err != nil {
					t.Fatalf("notify decode combinedpay_data_fee_info: %v", err)
				}
				assertFee(t, "notify", nFee, *tc.wantBearer)
			}
		})
	}

	// Verify stored Payment.TxMetadata was never polluted for V11-SUBSIDY-NO-OPTIONAL
	app.mu.Lock()
	stored := app.lookupPaymentByTupleLocked("aggregation", huifuID, reqDate, "V11-SUBSIDY-NO-OPTIONAL")
	storedCP := stored.TxMetadata["combinedpay_data"].([]any)
	storedRow := storedCP[0].(map[string]any)
	storedFee := stored.TxMetadata["combinedpay_data_fee_info"].(map[string]any)
	app.mu.Unlock()
	if _, leaked := storedRow["acct_id"]; leaked {
		t.Fatalf("stored combinedpay_data[0] mutated in place: %+v", storedRow)
	}
	if _, leaked := storedFee["acct_id"]; leaked {
		t.Fatalf("stored combinedpay_data_fee_info mutated in place: %+v", storedFee)
	}

	// Verify legacy persisted Payment with partial/1-decimal TxMetadata is cleanly projected
	app.mu.Lock()
	app.storePaymentLocked(&Payment{
		Kind: "aggregation", HuifuID: huifuID, ReqDate: reqDate, ReqSeqID: "V11-LEGACY-READ",
		HFSeqID: "HF-LEGACY-READ-1", TradeType: "A_NATIVE", TransAmt: "100.00", TransAmtFen: 10000,
		State: "S",
		TxMetadata: map[string]any{
			"combinedpay_data":          []any{map[string]any{"amount": "20.5"}},
			"combinedpay_data_fee_info": map[string]any{},
		},
	})
	app.mu.Unlock()
	legQ := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V11-LEGACY-READ",
	})
	assertDataCode(t, app, legQ, "00000000")
	legMeta, err := parseJSONStringObject(stringValue(legQ.Data["tx_metadata"]))
	if err != nil {
		t.Fatalf("legacy query tx_metadata decode: %v", err)
	}
	assertRows(t, "legacy-query", decodeQueryTxMetaArr(t, "legacy-query", legMeta, "combinedpay_data"), []wantRow{
		{huifuID, "agent", defaultAcct01, "20.50"},
	})
	assertFee(t, "legacy-query", decodeQueryTxMetaObj(t, "legacy-query", legMeta, "combinedpay_data_fee_info"), wantFee{
		huifuID, defaultAcct01, "0.04",
	})
}

func TestV11SubsidyValidationAndSameSeqRetry(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"
	retrySeq := "V11-RETRY-SAME-SEQ"

	badCases := []struct {
		name  string
		extra map[string]any
	}{
		{"combined_amt_zero", map[string]any{"combinedpay_data": `[{"huifu_id":"6666000100000081","amount":"0.00"}]`}},
		{"combined_amt_1dec", map[string]any{"combinedpay_data": `[{"huifu_id":"6666000100000081","amount":"1.5"}]`}},
		{"combined_amt_int_str", map[string]any{"combinedpay_data": `[{"huifu_id":"6666000100000081","amount":"1"}]`}},
		{"combined_amt_3dec", map[string]any{"combinedpay_data": `[{"huifu_id":"6666000100000081","amount":"1.005"}]`}},
		{"combined_amt_neg", map[string]any{"combinedpay_data": `[{"huifu_id":"6666000100000081","amount":"-1.00"}]`}},
		{"combined_amt_num", map[string]any{"combinedpay_data": `[{"huifu_id":"6666000100000081","amount":1.00}]`}},
		{"combined_huifu_num", map[string]any{"combinedpay_data": `[{"huifu_id":123,"amount":"1.00"}]`}},
		{"combined_user_type_bool", map[string]any{"combinedpay_data": `[{"user_type":true,"amount":"1.00"}]`}},
		{"combined_acct_arr", map[string]any{"combinedpay_data": `[{"acct_id":["F001"],"amount":"1.00"}]`}},
		{"combined_acct_obj", map[string]any{"combinedpay_data": `[{"acct_id":{"id":"F001"},"amount":"1.00"}]`}},
		{"feeinfo_huifu_num", map[string]any{"combinedpay_data_fee_info": `{"huifu_id":123}`}},
		{"feeinfo_acct_bool", map[string]any{"combinedpay_data_fee_info": `{"acct_id":false}`}},
		{"feeinfo_acct_obj", map[string]any{"combinedpay_data_fee_info": `{"acct_id":{}}`}},
		{"allowance_explicit_zero", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":"0.00"}`}},
		{"allowance_explicit_zero_int", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":"0"}`}},
		{"allowance_explicit_zero_1dec", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":"0.0"}`}},
		{"allowance_neg", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":"-0.01"}`}},
		{"allowance_3dec", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":"0.015"}`}},
		{"allowance_num", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":0.08}`}},
		{"allowance_bool", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":true}`}},
		{"allowance_arr", map[string]any{"trans_fee_allowance_info": `{"allowance_fee_amt":["0.08"]}`}},
		{"container_cp_raw_array", map[string]any{"combinedpay_data": []any{map[string]any{"amount": "1.00"}}}},
		{"container_feeinfo_raw_obj", map[string]any{"combinedpay_data_fee_info": map[string]any{"huifu_id": "6666000100000081"}}},
		{"container_allow_raw_obj", map[string]any{"trans_fee_allowance_info": map[string]any{"allowance_fee_amt": "0.08"}}},
		{"container_allow_num", map[string]any{"trans_fee_allowance_info": 123}},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			eventsBefore := len(app.events)
			req := map[string]any{
				"huifu_id":      huifuID,
				"req_date":      reqDate,
				"req_seq_id":    retrySeq,
				"trade_type":    "A_NATIVE",
				"trans_amt":     "100.00",
				"goods_desc":    "bad " + tc.name,
				"method_expand": `{"buyer_id":"2088000000001200"}`,
			}
			for k, v := range tc.extra {
				req[k] = v
			}
			resp := postGateway(t, app, gw, "/v4/trade/payment/create", req)
			assertDataCode(t, app, resp, "LS200008")
			app.mu.Lock()
			if app.lookupPaymentByTupleLocked("aggregation", huifuID, reqDate, retrySeq) != nil {
				app.mu.Unlock()
				t.Fatalf("%s created payment state on rejected request", tc.name)
			}
			for _, ev := range app.events[eventsBefore:] {
				if ev.Type == "payment.accepted" {
					app.mu.Unlock()
					t.Fatalf("%s recorded payment.accepted on rejected request", tc.name)
				}
			}
			app.mu.Unlock()
		})
	}

	// Corrected retry on the EXACT SAME req_seq_id succeeds!
	fixed := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id":                  huifuID,
		"req_date":                  reqDate,
		"req_seq_id":                retrySeq,
		"trade_type":                "A_NATIVE",
		"trans_amt":                 "100.00",
		"goods_desc":                "fixed retry",
		"method_expand":             `{"buyer_id":"2088000000001200"}`,
		"combinedpay_data":          `[{"huifu_id":"6666000100000081","user_type":"agent","acct_id":"F00000081","amount":"20.00"}]`,
		"combinedpay_data_fee_info": `{"huifu_id":"6666000100000081","acct_id":"F00000081"}`,
		"trans_fee_allowance_info":  `{"allowance_fee_amt":"0.08"}`,
	})
	assertDataCode(t, app, fixed, "00000100")

	// Omitted allowance_fee_amt ({} / "" / null) accepted and emits 0.00 with no_allowance_desc="9"
	for _, tc := range []struct {
		seq string
		val string
	}{
		{"V11-ALLOW-OMIT-EMPTY", `{}`},
		{"V11-ALLOW-OMIT-BLANK", `{"allowance_fee_amt":""}`},
		{"V11-ALLOW-OMIT-NULL", `{"allowance_fee_amt":null}`},
	} {
		c := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
			"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": tc.seq,
			"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": tc.seq,
			"trans_fee_allowance_info": tc.val,
		})
		assertDataCode(t, app, c, "00000100")
		q := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": tc.seq,
		})
		qMeta, _ := parseJSONStringObject(stringValue(q.Data["tx_metadata"]))
		al := decodeQueryTxMetaObj(t, tc.seq, qMeta, "trans_fee_allowance_info")
		if stringValue(al["allowance_fee_amt"]) != "0.00" || stringValue(al["actual_fee_amt"]) != "0.21" ||
			stringValue(al["allowance_type"]) != "0" || stringValue(al["no_allowance_desc"]) != "9" {
			t.Fatalf("%s mismatch: %+v", tc.seq, al)
		}
	}

	// allowance_fee_amt="0.1" (1-decimal >= 1 fen, allowed by catalog 372) accepted & formatted as 0.10
	oneDecAllow := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V11-ALLOW-1DEC",
		"trade_type": "A_NATIVE", "trans_amt": "100.00", "goods_desc": "1dec allowance",
		"trans_fee_allowance_info": `{"allowance_fee_amt":"0.1"}`,
	})
	assertDataCode(t, app, oneDecAllow, "00000100")
	q1Dec := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V11-ALLOW-1DEC",
	})
	q1DecMeta, _ := parseJSONStringObject(stringValue(q1Dec.Data["tx_metadata"]))
	al1Dec := decodeQueryTxMetaObj(t, "V11-ALLOW-1DEC", q1DecMeta, "trans_fee_allowance_info")
	if stringValue(al1Dec["allowance_fee_amt"]) != "0.10" || stringValue(al1Dec["actual_fee_amt"]) != "0.11" || stringValue(al1Dec["allowance_type"]) != "2" {
		t.Fatalf("1dec allowance mismatch: %+v", al1Dec)
	}

	// Since v19 (default 1.6.0), trans_amt follows aggregation-create.md:86 (String(14), 2 decimal places, >=0.01):
	// "10.5" is rejected with LS000005 without occupying req_seq_id, and same-seq "10.50" succeeds.
	regBad := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V11-REG-1DEC",
		"trade_type": "A_NATIVE", "trans_amt": "10.5", "goods_desc": "regular 1dec",
	})
	assertDataCode(t, app, regBad, "LS000005")
	reg := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V11-REG-1DEC",
		"trade_type": "A_NATIVE", "trans_amt": "10.50", "goods_desc": "regular 2dec",
	})
	assertDataCode(t, app, reg, "00000100")
}

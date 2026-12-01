package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func extractStageCombinedPay(t *testing.T, stage string, row map[string]any) ([]map[string]any, map[string]any) {
	t.Helper()
	var cpRaw []any
	var feeRaw map[string]any
	switch stage {
	case "create", "replay":
		meta, err := parseJSONStringObject(stringValue(row["tx_metadata"]))
		if err != nil {
			t.Fatalf("%s decode tx_metadata: %v", stage, err)
		}
		if raw, ok := meta["combinedpay_data"]; ok {
			arr, ok := raw.([]any)
			if !ok {
				t.Fatalf("%s combinedpay_data want []any, got %T", stage, raw)
			}
			cpRaw = arr
		}
		if raw, ok := meta["combinedpay_data_fee_info"]; ok {
			obj, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("%s combinedpay_data_fee_info want map, got %T", stage, raw)
			}
			feeRaw = obj
		}
	case "query-P", "query-S":
		meta, err := parseJSONStringObject(stringValue(row["tx_metadata"]))
		if err != nil {
			t.Fatalf("%s decode tx_metadata: %v", stage, err)
		}
		if _, ok := meta["combinedpay_data"]; ok {
			cpRaw = decodeQueryTxMetaArr(t, stage, meta, "combinedpay_data")
		}
		if _, ok := meta["combinedpay_data_fee_info"]; ok {
			feeRaw = decodeQueryTxMetaObj(t, stage, meta, "combinedpay_data_fee_info")
		}
	case "notify":
		if _, hasTxMeta := row["tx_metadata"]; hasTxMeta {
			t.Fatalf("notify must not wrap tx_metadata: %+v", row)
		}
		if raw, ok := row["combinedpay_data"]; ok {
			str, ok := raw.(string)
			if !ok {
				t.Fatalf("notify combinedpay_data want string, got %T", raw)
			}
			if err := json.Unmarshal([]byte(str), &cpRaw); err != nil {
				t.Fatalf("notify decode combinedpay_data: %v", err)
			}
		}
		if raw, ok := row["combinedpay_data_fee_info"]; ok {
			str, ok := raw.(string)
			if !ok {
				t.Fatalf("notify combinedpay_data_fee_info want string, got %T", raw)
			}
			obj, err := parseJSONStringObject(str)
			if err != nil {
				t.Fatalf("notify decode combinedpay_data_fee_info: %v", err)
			}
			feeRaw = obj
		}
	default:
		t.Fatalf("unknown stage %q", stage)
	}

	rows := make([]map[string]any, 0, len(cpRaw))
	for i, item := range cpRaw {
		obj, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("%s combinedpay_data[%d] want object, got %T", stage, i, item)
		}
		rows = append(rows, obj)
	}
	return rows, feeRaw
}

func assertValidAcctIDLen(t *testing.T, label, acct string) {
	t.Helper()
	if acct == "" || len(acct) > 32 {
		t.Fatalf("%s invalid acct_id %q (len=%d, want 1..32)", label, acct, len(acct))
	}
}

func TestV12SubsidyAccountIsolationCollisionsAndInvariants(t *testing.T) {
	// Verify precondition: the two Sol A3 merchant IDs share the same primary candidate F45247333.
	partyA := "6666000100001388"
	partyB := "6666000100011210"
	if gotA, gotB := localSandboxDefaultAcctID(partyA), localSandboxDefaultAcctID(partyB); gotA != "F45247333" || gotB != "F45247333" {
		t.Fatalf("expected primary candidate collision at F45247333, got A=%q B=%q", gotA, gotB)
	}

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

	merchantID := "6666000100000001"
	reqDate := "20261118"
	party81 := "6666000100000081"
	party82 := "6666000100000082"

	runFiveStage := func(t *testing.T, seq, cpJSON, feeJSON string) map[string]struct {
		rows []map[string]any
		fee  map[string]any
	} {
		t.Helper()
		req := map[string]any{
			"huifu_id":   merchantID,
			"req_date":   reqDate,
			"req_seq_id": seq,
			"trade_type": "A_NATIVE",
			"trans_amt":  "100.00",
			"goods_desc": "v12 account isolation " + seq,
			"notify_url": notifySrv.URL,
		}
		if cpJSON != "" {
			req["combinedpay_data"] = cpJSON
		}
		if feeJSON != "" {
			req["combinedpay_data_fee_info"] = feeJSON
		}
		c1 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, c1, "00000100")
		c2 := postGateway(t, app, gw, "/v4/trade/payment/create", req)
		assertDataCode(t, app, c2, "00000000")
		if stringValue(c1.Data["tx_metadata"]) != stringValue(c2.Data["tx_metadata"]) {
			t.Fatalf("%s create vs replay tx_metadata mismatch", seq)
		}
		qp := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": merchantID, "req_date": reqDate, "req_seq_id": seq,
		})
		qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": merchantID, "req_date": reqDate, "req_seq_id": seq,
		})
		if stringValue(qp.Data["trans_stat"]) != "P" || stringValue(qs.Data["trans_stat"]) != "S" {
			t.Fatalf("%s expected P->S, got %s->%s", seq, qp.Data["trans_stat"], qs.Data["trans_stat"])
		}
		if stringValue(c1.Data["hf_seq_id"]) != stringValue(qs.Data["hf_seq_id"]) {
			t.Fatalf("%s hf_seq_id mismatch", seq)
		}
		notifyMu.Lock()
		note := notifies[seq]
		notifyMu.Unlock()
		if note == nil {
			t.Fatalf("%s missing signed async notify", seq)
		}

		out := map[string]struct {
			rows []map[string]any
			fee  map[string]any
		}{}
		for _, st := range []struct {
			name string
			data map[string]any
		}{
			{"create", c1.Data},
			{"replay", c2.Data},
			{"query-P", qp.Data},
			{"query-S", qs.Data},
			{"notify", note},
		} {
			r, f := extractStageCombinedPay(t, st.name, st.data)
			out[st.name] = struct {
				rows []map[string]any
				fee  map[string]any
			}{rows: r, fee: f}
		}

		// Verify all 5 stages produce identical decoded rows and fee info.
		refRowsJSON := compactJSONString(out["create"].rows)
		refFeeJSON := compactJSONString(out["create"].fee)
		for _, stage := range []string{"replay", "query-P", "query-S", "notify"} {
			if got := compactJSONString(out[stage].rows); got != refRowsJSON {
				t.Fatalf("%s stage %s rows mismatch:\nwant=%s\ngot =%s", seq, stage, refRowsJSON, got)
			}
			if got := compactJSONString(out[stage].fee); got != refFeeJSON {
				t.Fatalf("%s stage %s fee mismatch:\nwant=%s\ngot =%s", seq, stage, refFeeJSON, got)
			}
		}
		return out
	}

	// 1. Sol A3 DERIVED collision: both 1388 and 11210 omit acct_id.
	derivedRes := runFiveStage(t, "V12-A3-DERIVED",
		fmt.Sprintf(`[{"huifu_id":%q,"amount":"20.00"}]`, partyA),
		fmt.Sprintf(`{"huifu_id":%q}`, partyB),
	)
	derivedA := stringValue(derivedRes["create"].rows[0]["acct_id"])
	derivedB := stringValue(derivedRes["create"].fee["acct_id"])
	assertValidAcctIDLen(t, "derived-A", derivedA)
	assertValidAcctIDLen(t, "derived-B", derivedB)
	if derivedA == derivedB {
		t.Fatalf("DERIVED collision not resolved: both got %q", derivedA)
	}
	if stringValue(derivedRes["create"].rows[0]["amount"]) != "20.00" ||
		stringValue(derivedRes["create"].rows[0]["user_type"]) != "agent" ||
		stringValue(derivedRes["create"].fee["combinedpay_fee_amt"]) != "0.04" {
		t.Fatalf("DERIVED business fields mismatch: rows=%+v fee=%+v", derivedRes["create"].rows, derivedRes["create"].fee)
	}

	// 2. Sol A3 EXPLICIT collision: 1388 explicitly claims F45247333, 11210 omits acct_id.
	explicitRes := runFiveStage(t, "V12-A3-EXPLICIT",
		fmt.Sprintf(`[{"huifu_id":%q,"acct_id":"F45247333","amount":"20.00"}]`, partyA),
		fmt.Sprintf(`{"huifu_id":%q}`, partyB),
	)
	explicitA := stringValue(explicitRes["create"].rows[0]["acct_id"])
	explicitB := stringValue(explicitRes["create"].fee["acct_id"])
	assertValidAcctIDLen(t, "explicit-A", explicitA)
	assertValidAcctIDLen(t, "explicit-B", explicitB)
	if explicitA != "F45247333" {
		t.Fatalf("EXPLICIT must preserve explicit acct_id F45247333, got %q", explicitA)
	}
	if explicitB == explicitA {
		t.Fatalf("EXPLICIT collision not resolved: fee bearer reused %q", explicitB)
	}

	// 3. Reversed EXPLICIT collision: 11210 explicitly claims F45247333, 1388 omits acct_id.
	revExplicitRes := runFiveStage(t, "V12-A3-EXPLICIT-REV",
		fmt.Sprintf(`[{"huifu_id":%q,"amount":"20.00"}]`, partyA),
		fmt.Sprintf(`{"huifu_id":%q,"acct_id":"F45247333"}`, partyB),
	)
	revExpA := stringValue(revExplicitRes["create"].rows[0]["acct_id"])
	revExpB := stringValue(revExplicitRes["create"].fee["acct_id"])
	assertValidAcctIDLen(t, "rev-explicit-A", revExpA)
	assertValidAcctIDLen(t, "rev-explicit-B", revExpB)
	if revExpB != "F45247333" || revExpA == "F45247333" {
		t.Fatalf("REVERSED EXPLICIT failed: A=%q B=%q", revExpA, revExpB)
	}

	// 4. Role swap (detail <-> fee bearer): entity->acct mapping must be identical regardless of role!
	roleSwapRes := runFiveStage(t, "V12-A3-ROLE-SWAP",
		fmt.Sprintf(`[{"huifu_id":%q,"amount":"20.00"}]`, partyB),
		fmt.Sprintf(`{"huifu_id":%q}`, partyA),
	)
	swapB := stringValue(roleSwapRes["create"].rows[0]["acct_id"])
	swapA := stringValue(roleSwapRes["create"].fee["acct_id"])
	if swapA != derivedA || swapB != derivedB {
		t.Fatalf("role swap changed allocation: orig=(%q,%q) swap=(%q,%q)", derivedA, derivedB, swapA, swapB)
	}

	// 5. Row order invariance: [A, B] vs [B, A] in combinedpay_data produce identical entity->acct mapping.
	orderAB := runFiveStage(t, "V12-ORDER-AB",
		fmt.Sprintf(`[{"huifu_id":%q,"amount":"12.00"},{"huifu_id":%q,"amount":"8.00"}]`, partyA, partyB),
		`{}`,
	)
	orderBA := runFiveStage(t, "V12-ORDER-BA",
		fmt.Sprintf(`[{"huifu_id":%q,"amount":"8.00"},{"huifu_id":%q,"amount":"12.00"}]`, partyB, partyA),
		`{}`,
	)
	abMap := map[string]string{
		stringValue(orderAB["create"].rows[0]["huifu_id"]): stringValue(orderAB["create"].rows[0]["acct_id"]),
		stringValue(orderAB["create"].rows[1]["huifu_id"]): stringValue(orderAB["create"].rows[1]["acct_id"]),
	}
	baMap := map[string]string{
		stringValue(orderBA["create"].rows[0]["huifu_id"]): stringValue(orderBA["create"].rows[0]["acct_id"]),
		stringValue(orderBA["create"].rows[1]["huifu_id"]): stringValue(orderBA["create"].rows[1]["acct_id"]),
	}
	if abMap[partyA] != baMap[partyA] || abMap[partyB] != baMap[partyB] || abMap[partyA] == abMap[partyB] {
		t.Fatalf("row order changed allocation: AB=%+v BA=%+v", abMap, baMap)
	}
	if abMap[partyA] != derivedA || abMap[partyB] != derivedB {
		t.Fatalf("multi-row pair mismatch vs role pair: AB=%+v derived=(%q,%q)", abMap, derivedA, derivedB)
	}
	if stringValue(orderAB["create"].fee["huifu_id"]) != merchantID || stringValue(orderAB["create"].fee["acct_id"]) != "F00000001" {
		t.Fatalf("multi-row empty bearer mismatch: %+v", orderAB["create"].fee)
	}

	// 6. Preferred default account F00000001 explicitly occupied by another entity (81):
	// default merchant (6666000100000001) must NOT reuse F00000001!
	defaultOccRes := runFiveStage(t, "V12-DEFAULT-F01-OCCUPIED",
		fmt.Sprintf(`[{"huifu_id":%q,"acct_id":"F00000001","amount":"20.00"}]`, party81),
		fmt.Sprintf(`{"huifu_id":%q}`, merchantID),
	)
	if stringValue(defaultOccRes["create"].rows[0]["acct_id"]) != "F00000001" {
		t.Fatalf("explicit F00000001 on 81 must be preserved: %+v", defaultOccRes["create"].rows[0])
	}
	defFallback := stringValue(defaultOccRes["create"].fee["acct_id"])
	assertValidAcctIDLen(t, "default-occupied-fallback", defFallback)
	if defFallback == "F00000001" {
		t.Fatalf("default merchant must not be auto-allocated F00000001 when explicitly claimed by 81")
	}

	// Same check when default merchant is resolved implicitly via empty fee_info={} with multi-party detail rows.
	defaultOccImplicit := runFiveStage(t, "V12-DEFAULT-F01-IMPLICIT-BEARER",
		fmt.Sprintf(`[{"huifu_id":%q,"acct_id":"F00000001","amount":"10.00"},{"huifu_id":%q,"amount":"10.00"}]`, party81, party82),
		`{}`,
	)
	if stringValue(defaultOccImplicit["create"].fee["huifu_id"]) != merchantID ||
		stringValue(defaultOccImplicit["create"].fee["acct_id"]) != defFallback ||
		stringValue(defaultOccImplicit["create"].fee["acct_id"]) == "F00000001" {
		t.Fatalf("implicit default merchant bearer mismatch: %+v (want %s/%s)", defaultOccImplicit["create"].fee, merchantID, defFallback)
	}

	// 7. Arbitrary explicit occupation of non-colliding entity's default (81 explicitly claims 82's default F05234462)
	// plus multi-step probe (81 claims attempt 0, partyA claims attempt 1 of 82 -> 82 gets attempt 2).
	cand82a0 := localSandboxDefaultAcctIDCandidate(party82, 0)
	cand82a1 := localSandboxDefaultAcctIDCandidate(party82, 1)
	multiProbe := runFiveStage(t, "V12-MULTI-STEP-PROBE",
		fmt.Sprintf(`[{"huifu_id":%q,"acct_id":%q,"amount":"10.00"},{"huifu_id":%q,"acct_id":%q,"amount":"10.00"}]`, party81, cand82a0, partyA, cand82a1),
		fmt.Sprintf(`{"huifu_id":%q}`, party82),
	)
	got82 := stringValue(multiProbe["create"].fee["acct_id"])
	assertValidAcctIDLen(t, "multi-step-82", got82)
	if got82 == cand82a0 || got82 == cand82a1 {
		t.Fatalf("multi-step probe collided: got=%q taken=(%q,%q)", got82, cand82a0, cand82a1)
	}

	// 8. Omitted huifu_id with explicit acct_id="F45247333" (resolves to default merchant 01)
	// must still reserve F45247333 against colliding fee bearer 11210.
	omittedHuifuExplicit := runFiveStage(t, "V12-OMIT-HUIFU-EXPLICIT-OCC",
		`[{"acct_id":"F45247333","amount":"20.00"}]`,
		fmt.Sprintf(`{"huifu_id":%q}`, partyB),
	)
	if stringValue(omittedHuifuExplicit["create"].rows[0]["huifu_id"]) != merchantID ||
		stringValue(omittedHuifuExplicit["create"].rows[0]["acct_id"]) != "F45247333" {
		t.Fatalf("omitted huifu row mismatch: %+v", omittedHuifuExplicit["create"].rows[0])
	}
	if stringValue(omittedHuifuExplicit["create"].fee["acct_id"]) == "F45247333" {
		t.Fatalf("fee bearer %s collided with omitted-huifu explicit acct F45247333", partyB)
	}

	// 9. Multi-row same-entity + multi-entity mix:
	// 1388 appears twice (omitted), 11210 appears in detail + fee bearer (omitted),
	// 81 appears twice (one explicit F00000081, one omitted -> reuses F00000081).
	mixRes := runFiveStage(t, "V12-MULTI-SAME-AND-DIFF",
		fmt.Sprintf(`[
			{"huifu_id":%q,"amount":"5.00"},
			{"huifu_id":%q,"amount":"5.00"},
			{"huifu_id":%q,"acct_id":"F00000081","user_type":"channel","amount":"5.00"},
			{"huifu_id":%q,"amount":"2.00"},
			{"huifu_id":%q,"amount":"3.00"}
		]`, partyA, partyB, party81, partyA, party81),
		fmt.Sprintf(`{"huifu_id":%q}`, partyB),
	)
	r := mixRes["create"].rows
	f := mixRes["create"].fee
	acctA1, acctB1, acct81a, acctA2, acct81b := stringValue(r[0]["acct_id"]), stringValue(r[1]["acct_id"]), stringValue(r[2]["acct_id"]), stringValue(r[3]["acct_id"]), stringValue(r[4]["acct_id"])
	acctBFee := stringValue(f["acct_id"])
	if acctA1 != acctA2 || acctB1 != acctBFee || acct81a != "F00000081" || acct81b != "F00000081" {
		t.Fatalf("same-entity consistency failed: A=(%s,%s) B=(%s,%s) 81=(%s,%s)", acctA1, acctA2, acctB1, acctBFee, acct81a, acct81b)
	}
	if acctA1 == acctB1 || acctA1 == acct81a || acctB1 == acct81a {
		t.Fatalf("distinct entities collided: A=%s B=%s 81=%s", acctA1, acctB1, acct81a)
	}
	if stringValue(r[4]["user_type"]) != "channel" {
		t.Fatalf("same-entity user_type inheritance failed: %+v", r[4])
	}

	// 10. Two distinct entities explicitly supplying the EXACT SAME acct_id:
	// preserve both user-supplied values untouched, and do NOT auto-reuse that shared value for omitted entries.
	sharedExplicit := runFiveStage(t, "V12-EXPLICIT-SAME-USER-VALUE",
		fmt.Sprintf(`[{"huifu_id":%q,"acct_id":"F88888888","amount":"10.00"},{"huifu_id":%q,"amount":"10.00"}]`, party81, party81),
		fmt.Sprintf(`{"huifu_id":%q,"acct_id":"F88888888"}`, party82),
	)
	if stringValue(sharedExplicit["create"].rows[0]["acct_id"]) != "F88888888" ||
		stringValue(sharedExplicit["create"].fee["acct_id"]) != "F88888888" {
		t.Fatalf("must preserve caller's explicit duplicate acct_id untouched: rows=%+v fee=%+v",
			sharedExplicit["create"].rows, sharedExplicit["create"].fee)
	}
	omitted81 := stringValue(sharedExplicit["create"].rows[1]["acct_id"])
	assertValidAcctIDLen(t, "shared-explicit-omitted-81", omitted81)
	if omitted81 == "F88888888" {
		t.Fatalf("omitted row for 81 must not auto-reuse acct_id also explicitly claimed by 82")
	}

	// 11. Cross-order non-pollution & stability:
	// After V12-DEFAULT-F01-OCCUPIED and V12-A3-DERIVED, a fresh normal order for default merchant
	// still gets F00000001, and a second V12-A3-DERIVED order gets the exact same (derivedA, derivedB).
	freshDefault := runFiveStage(t, "V12-FRESH-DEFAULT-CLEAN", "", `{}`)
	if stringValue(freshDefault["create"].fee["huifu_id"]) != merchantID ||
		stringValue(freshDefault["create"].fee["acct_id"]) != "F00000001" {
		t.Fatalf("earlier conflicting order polluted fresh default merchant: %+v", freshDefault["create"].fee)
	}
	derivedSecond := runFiveStage(t, "V12-A3-DERIVED-REPEAT",
		fmt.Sprintf(`[{"huifu_id":%q,"amount":"20.00"}]`, partyA),
		fmt.Sprintf(`{"huifu_id":%q}`, partyB),
	)
	if stringValue(derivedSecond["create"].rows[0]["acct_id"]) != derivedA ||
		stringValue(derivedSecond["create"].fee["acct_id"]) != derivedB {
		t.Fatalf("cross-order determinism broken: want (%s,%s) got (%s,%s)",
			derivedA, derivedB, derivedSecond["create"].rows[0]["acct_id"], derivedSecond["create"].fee["acct_id"])
	}

	// 12. Stored Payment.TxMetadata was never mutated in place.
	app.mu.Lock()
	storedDerived := app.lookupPaymentByTupleLocked("aggregation", merchantID, reqDate, "V12-A3-DERIVED")
	storedRow := storedDerived.TxMetadata["combinedpay_data"].([]any)[0].(map[string]any)
	storedFee := storedDerived.TxMetadata["combinedpay_data_fee_info"].(map[string]any)
	app.mu.Unlock()
	if _, leaked := storedRow["acct_id"]; leaked {
		t.Fatalf("stored combinedpay_data[0] mutated: %+v", storedRow)
	}
	if _, leaked := storedFee["acct_id"]; leaked {
		t.Fatalf("stored combinedpay_data_fee_info mutated: %+v", storedFee)
	}
}

func TestV12SubsidyAccountIsolationConcurrentReads(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	merchantID := "6666000100000001"
	reqDate := "20261118"
	partyA := "6666000100001388"
	partyB := "6666000100011210"

	createReq := map[string]any{
		"huifu_id":                  merchantID,
		"req_date":                  reqDate,
		"req_seq_id":                "V12-CONCURRENT-A3",
		"trade_type":                "A_NATIVE",
		"trans_amt":                 "100.00",
		"goods_desc":                "v12 concurrent isolation",
		"combinedpay_data":          fmt.Sprintf(`[{"huifu_id":%q,"amount":"20.00"}]`, partyA),
		"combinedpay_data_fee_info": fmt.Sprintf(`{"huifu_id":%q}`, partyB),
	}
	c := postGateway(t, app, gw, "/v4/trade/payment/create", createReq)
	assertDataCode(t, app, c, "00000100")
	// Advance to S so all concurrent queries observe steady-state S.
	_ = postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": merchantID, "req_date": reqDate, "req_seq_id": "V12-CONCURRENT-A3",
	})
	qs := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": merchantID, "req_date": reqDate, "req_seq_id": "V12-CONCURRENT-A3",
	})
	wantRows, wantFee := extractStageCombinedPay(t, "query-S", qs.Data)
	wantA := stringValue(wantRows[0]["acct_id"])
	wantB := stringValue(wantFee["acct_id"])
	if wantA == "" || wantB == "" || wantA == wantB {
		t.Fatalf("invalid baseline concurrent accounts: A=%q B=%q", wantA, wantB)
	}

	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers*3)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			// Concurrent idempotent replay
			r := postGateway(t, app, gw, "/v4/trade/payment/create", createReq)
			if stringValue(r.Data["resp_code"]) != "00000000" {
				errs <- fmt.Errorf("worker %d replay resp_code=%q", idx, r.Data["resp_code"])
				return
			}
			cMeta, err := parseJSONStringObject(stringValue(r.Data["tx_metadata"]))
			if err != nil {
				errs <- fmt.Errorf("worker %d replay meta: %v", idx, err)
				return
			}
			rA := stringValue(cMeta["combinedpay_data"].([]any)[0].(map[string]any)["acct_id"])
			rB := stringValue(cMeta["combinedpay_data_fee_info"].(map[string]any)["acct_id"])
			if rA != wantA || rB != wantB {
				errs <- fmt.Errorf("worker %d replay accounts=(%s,%s) want (%s,%s)", idx, rA, rB, wantA, wantB)
				return
			}

			// Concurrent query read
			q := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
				"huifu_id": merchantID, "req_date": reqDate, "req_seq_id": "V12-CONCURRENT-A3",
			})
			qMeta, err := parseJSONStringObject(stringValue(q.Data["tx_metadata"]))
			if err != nil {
				errs <- fmt.Errorf("worker %d query meta: %v", idx, err)
				return
			}
			var qRows []map[string]any
			if err := json.Unmarshal([]byte(stringValue(qMeta["combinedpay_data"])), &qRows); err != nil {
				errs <- fmt.Errorf("worker %d query rows: %v", idx, err)
				return
			}
			qFee, err := parseJSONStringObject(stringValue(qMeta["combinedpay_data_fee_info"]))
			if err != nil {
				errs <- fmt.Errorf("worker %d query fee: %v", idx, err)
				return
			}
			if stringValue(qRows[0]["acct_id"]) != wantA || stringValue(qFee["acct_id"]) != wantB {
				errs <- fmt.Errorf("worker %d query accounts=(%s,%s) want (%s,%s)",
					idx, qRows[0]["acct_id"], qFee["acct_id"], wantA, wantB)
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

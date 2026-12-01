package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"
	"time"
)

var digits14Pattern = regexp.MustCompile(`^[0-9]{14}$`)

func TestV9AggregationDeviceLocationAndUnfreezeTime(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()

	var notifyMu sync.Mutex
	var aggNotifies []map[string]any
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		decoded := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		notifyMu.Lock()
		aggNotifies = append(aggNotifies, decoded)
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	huifuID := "6666000100000001"
	reqDate := "20261118"

	// 1. Normal A_MICROPAY create -> replay -> query P -> query S -> signed notify
	req := map[string]any{
		"huifu_id":             huifuID,
		"req_date":             reqDate,
		"req_seq_id":           "V9-DEV-MICRO-1",
		"trade_type":           "A_MICROPAY",
		"trans_amt":            "0.55",
		"goods_desc":           "v9 device projection",
		"method_expand":        `{"auth_code":"281234000000000000"}`,
		"terminal_device_data": `{"device_ip":"192.0.2.37","device_mac":"02:00:00:00:00:37","location":"+37.12/-121.213"}`,
		"acct_split_bunch":     `{"acct_infos":[{"huifu_id":"6666000100000001","div_amt":"0.55"}]}`,
		"notify_url":           notifySrv.URL,
	}
	create := postGateway(t, app, gw, "/v4/trade/payment/create", req)
	assertDataCode(t, app, create, "00000000")
	replay := postGateway(t, app, gw, "/v4/trade/payment/create", req)
	assertDataCode(t, app, replay, "00000000")
	if stringValue(create.Data["tx_metadata"]) != stringValue(replay.Data["tx_metadata"]) {
		t.Fatalf("create vs replay tx_metadata mismatch: %v vs %v", create.Data["tx_metadata"], replay.Data["tx_metadata"])
	}

	qPend := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-MICRO-1",
	})
	assertDataCode(t, app, qPend, "00000000")
	if stringValue(qPend.Data["trans_stat"]) != "P" {
		t.Fatalf("expected trans_stat=P, got %+v", qPend.Data)
	}
	if stringValue(qPend.Data["fund_freeze_stat"]) != "FREEZE" || stringValue(qPend.Data["unfreeze_amt"]) != "0.00" {
		t.Fatalf("P state freeze semantics mismatch: %+v", qPend.Data)
	}
	if !digits14Pattern.MatchString(stringValue(qPend.Data["freeze_time"])) || !digits14Pattern.MatchString(stringValue(qPend.Data["unfreeze_time"])) {
		t.Fatalf("P state freeze_time/unfreeze_time must be 14 digits: freeze=%q unfreeze=%q", qPend.Data["freeze_time"], qPend.Data["unfreeze_time"])
	}

	qSettled := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-MICRO-1",
	})
	assertDataCode(t, app, qSettled, "00000000")
	if stringValue(qSettled.Data["trans_stat"]) != "S" ||
		stringValue(qSettled.Data["fund_freeze_stat"]) != "UNFREEZE" ||
		stringValue(qSettled.Data["unfreeze_amt"]) != "0.55" ||
		!digits14Pattern.MatchString(stringValue(qSettled.Data["unfreeze_time"])) {
		t.Fatalf("S state freeze/unfreeze mismatch: %+v", qSettled.Data)
	}

	for _, stage := range []struct {
		name    string
		data    map[string]any
		isQuery bool
	}{
		{"create", create.Data, false},
		{"replay", replay.Data, false},
		{"query-P", qPend.Data, true},
		{"query-S", qSettled.Data, true},
	} {
		txMetaStr, ok := stage.data["tx_metadata"].(string)
		if !ok {
			t.Fatalf("%s tx_metadata must be JSON string, got %T", stage.name, stage.data["tx_metadata"])
		}
		meta, err := parseJSONStringObject(txMetaStr)
		if err != nil {
			t.Fatalf("%s decode tx_metadata: %v", stage.name, err)
		}
		var splitObj map[string]any
		var td map[string]any
		if stage.isQuery {
			splitRaw, ok := meta["acct_split_bunch"].(string)
			if !ok {
				t.Fatalf("%s query tx_metadata.acct_split_bunch must be JSON string, got %T", stage.name, meta["acct_split_bunch"])
			}
			splitObj, err = parseJSONStringObject(splitRaw)
			if err != nil {
				t.Fatalf("%s decode query acct_split_bunch: %v", stage.name, err)
			}
			tdRaw, ok := meta["terminal_device_data"].(string)
			if !ok {
				t.Fatalf("%s query tx_metadata.terminal_device_data must be JSON string, got %T", stage.name, meta["terminal_device_data"])
			}
			td, err = parseJSONStringObject(tdRaw)
			if err != nil {
				t.Fatalf("%s decode query terminal_device_data: %v", stage.name, err)
			}
		} else {
			splitObj, ok = meta["acct_split_bunch"].(map[string]any)
			if !ok {
				t.Fatalf("%s missing adjacent acct_split_bunch object in tx_metadata: %+v", stage.name, meta)
			}
			td, ok = meta["terminal_device_data"].(map[string]any)
			if !ok {
				t.Fatalf("%s missing terminal_device_data object: %+v", stage.name, meta)
			}
		}
		if _, ok := splitObj["acct_infos"].([]any); !ok {
			t.Fatalf("%s acct_split_bunch.acct_infos must be array: %+v", stage.name, splitObj)
		}
		if len(td) != 2 || stringValue(td["terminal_ip"]) != "192.0.2.37" || stringValue(td["terminal_location"]) != "+37.12/-121.213" {
			t.Fatalf("%s unexpected projected terminal_device_data: %+v", stage.name, td)
		}
		for _, forbidden := range []string{"device_ip", "device_mac", "location"} {
			if _, exists := td[forbidden]; exists {
				t.Fatalf("%s leaked request key %s into response terminal_device_data: %+v", stage.name, forbidden, td)
			}
		}
	}

	// Verify signed async notify carried top-level mer_dev_location and acct_split_bunch, no tx_metadata wrapper
	notifyMu.Lock()
	var gotNotify map[string]any
	for _, n := range aggNotifies {
		if stringValue(n["req_seq_id"]) == "V9-DEV-MICRO-1" {
			gotNotify = n
		}
	}
	notifyMu.Unlock()
	if gotNotify == nil {
		t.Fatalf("expected signed aggregation payment notify")
	}
	if _, hasTxMeta := gotNotify["tx_metadata"]; hasTxMeta {
		t.Fatalf("1.6.0 aggregation async notify must not wrap in tx_metadata: %+v", gotNotify)
	}
	merLoc, ok := gotNotify["mer_dev_location"].(map[string]any)
	if !ok {
		t.Fatalf("aggregation async notify missing mer_dev_location object: %+v", gotNotify)
	}
	if len(merLoc) != 2 || stringValue(merLoc["terminal_ip"]) != "192.0.2.37" || stringValue(merLoc["terminal_location"]) != "+37.12/-121.213" {
		t.Fatalf("unexpected mer_dev_location: %+v", merLoc)
	}
	if _, ok := gotNotify["acct_split_bunch"].(map[string]any); !ok || stringValue(gotNotify["is_div"]) != "1" {
		t.Fatalf("aggregation async notify missing top-level acct_split_bunch/is_div: %+v", gotNotify)
	}

	// Stored Payment.TxMetadata must NOT be mutated in place (preserves raw fingerprint & r4 compat)
	stored := app.lookupPaymentByTupleLocked("aggregation", huifuID, reqDate, "V9-DEV-MICRO-1")
	if stored == nil {
		t.Fatalf("missing stored payment")
	}
	storedTD, _ := stored.TxMetadata["terminal_device_data"].(map[string]any)
	if stringValue(storedTD["device_mac"]) != "02:00:00:00:00:37" || stringValue(storedTD["device_ip"]) != "192.0.2.37" {
		t.Fatalf("stored Payment.TxMetadata was mutated in place: %+v", stored.TxMetadata)
	}

	// 2a. Negative controls (R25-05): A_MICROPAY without terminal_device_data.device_ip MUST be rejected (LS200008) with zero side effects.
	for _, badCase := range []struct {
		seq string
		td  string
	}{
		{"V9-DEV-MICRO-BAD-GPS", `{"mer_device_ip":"198.51.100.8","device_gps":"20.346790,-4.654321","device_imei":"460030912121001"}`},
		{"V9-DEV-MICRO-BAD-IPONLY", `{"mer_device_ip":"198.51.100.9","device_mac":"02:00:00:00:00:09"}`},
		{"V9-DEV-MICRO-BAD-LOCONLY", `{"location":"-33.8688/+151.2093","device_imei":"460030912121001"}`},
		{"V9-DEV-MICRO-BAD-FPONLY", `{"device_mac":"02:00:00:00:00:99","device_imei":"460030912121001"}`},
		{"V9-DEV-MICRO-BAD-FPSPLIT", `{"device_mac":"02:00:00:00:00:98","device_imei":"460030912121002"}`},
	} {
		badResp := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
			"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": badCase.seq,
			"trade_type": "A_MICROPAY", "trans_amt": "0.10", "goods_desc": "bad micropay no device_ip",
			"method_expand":        `{"auth_code":"281234000000000099"}`,
			"terminal_device_data": badCase.td,
			"notify_url":           notifySrv.URL,
		})
		assertDataCode(t, app, badResp, "LS200008")
		if stringValue(badResp.Data["hf_seq_id"]) != "" {
			t.Fatalf("%s rejected micropay must not allocate hf_seq_id: %+v", badCase.seq, badResp.Data)
		}
		qMiss := postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{
			"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": badCase.seq,
		})
		assertDataCode(t, app, qMiss, "LS000004")
	}

	// 2b. Alternate sources (mer_device_ip + device_gps), partial location, and fingerprint-only (MAC/IMEI) on forward scan (A_NATIVE, where device_ip is optional)
	gpsCreate := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-GPS",
		"trade_type": "A_NATIVE", "trans_amt": "0.10", "goods_desc": "gps",
		"terminal_device_data": `{"mer_device_ip":"198.51.100.8","device_gps":"20.346790,-4.654321","device_imei":"460030912121001"}`,
	})
	gpsMeta, _ := parseJSONStringObject(stringValue(gpsCreate.Data["tx_metadata"]))
	gpsTD := gpsMeta["terminal_device_data"].(map[string]any)
	if len(gpsTD) != 2 || stringValue(gpsTD["terminal_ip"]) != "198.51.100.8" || stringValue(gpsTD["terminal_location"]) != "+20.346790/-4.654321" {
		t.Fatalf("mer_device_ip + device_gps projection mismatch: %+v", gpsTD)
	}

	ipOnlyCreate := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-IPONLY",
		"trade_type": "A_NATIVE", "trans_amt": "0.10", "goods_desc": "iponly",
		"terminal_device_data": `{"mer_device_ip":"198.51.100.9","device_mac":"02:00:00:00:00:09"}`,
	})
	ipMeta, _ := parseJSONStringObject(stringValue(ipOnlyCreate.Data["tx_metadata"]))
	ipTD := ipMeta["terminal_device_data"].(map[string]any)
	if len(ipTD) != 1 || stringValue(ipTD["terminal_ip"]) != "198.51.100.9" {
		t.Fatalf("IP-only projection mismatch: %+v", ipTD)
	}

	locOnlyCreate := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-LOCONLY",
		"trade_type": "A_NATIVE", "trans_amt": "0.10", "goods_desc": "loconly",
		"terminal_device_data": `{"location":"-33.8688/+151.2093","device_imei":"460030912121001"}`,
	})
	locMeta, _ := parseJSONStringObject(stringValue(locOnlyCreate.Data["tx_metadata"]))
	locTD := locMeta["terminal_device_data"].(map[string]any)
	if len(locTD) != 1 || stringValue(locTD["terminal_location"]) != "-33.8688/+151.2093" {
		t.Fatalf("location-only projection mismatch: %+v", locTD)
	}

	// MAC/IMEI only WITHOUT split -> tx_metadata omitted completely
	fpOnly := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-FPONLY",
		"trade_type": "A_NATIVE", "trans_amt": "0.10", "goods_desc": "fponly",
		"terminal_device_data": `{"device_mac":"02:00:00:00:00:99","device_imei":"460030912121001"}`,
		"notify_url":           notifySrv.URL,
	})
	if _, hasMeta := fpOnly.Data["tx_metadata"]; hasMeta {
		t.Fatalf("fingerprint-only request must omit tx_metadata instead of fabricating or leaking: %+v", fpOnly.Data)
	}
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-FPONLY"})
	postGateway(t, app, gw, "/v4/trade/payment/scanpay/query", map[string]any{"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-FPONLY"})
	notifyMu.Lock()
	for _, n := range aggNotifies {
		if stringValue(n["req_seq_id"]) == "V9-DEV-FPONLY" {
			if _, hasLoc := n["mer_dev_location"]; hasLoc {
				t.Fatalf("fingerprint-only notify must not emit mer_dev_location: %+v", n)
			}
		}
	}
	notifyMu.Unlock()

	// MAC/IMEI only WITH acct_split_bunch -> terminal_device_data omitted, acct_split_bunch preserved
	fpWithSplit := postGateway(t, app, gw, "/v4/trade/payment/create", map[string]any{
		"huifu_id": huifuID, "req_date": reqDate, "req_seq_id": "V9-DEV-FPSPLIT",
		"trade_type": "A_NATIVE", "trans_amt": "0.10", "goods_desc": "fpsplit",
		"terminal_device_data": `{"device_mac":"02:00:00:00:00:98","device_imei":"460030912121002"}`,
		"acct_split_bunch":     `{"acct_infos":[{"huifu_id":"6666000100000001","div_amt":"0.10"}]}`,
	})
	fpSplitMeta, err := parseJSONStringObject(stringValue(fpWithSplit.Data["tx_metadata"]))
	if err != nil {
		t.Fatalf("fpWithSplit missing tx_metadata: %v", err)
	}
	if _, hasTD := fpSplitMeta["terminal_device_data"]; hasTD {
		t.Fatalf("fingerprint-only terminal_device_data must not be emitted in tx_metadata: %+v", fpSplitMeta)
	}
	if _, hasSplit := fpSplitMeta["acct_split_bunch"]; !hasSplit {
		t.Fatalf("fpWithSplit must preserve acct_split_bunch: %+v", fpSplitMeta)
	}
}

func TestV9MergeAndSplitpayIsolation(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	var notifyMu sync.Mutex
	var notifies []map[string]any
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		decoded := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		notifyMu.Lock()
		notifies = append(notifies, decoded)
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-ISO-MERGE", "huifu_id": huifuID,
		"trans_amt": "1.00", "goods_desc": "merge vs splitpay", "pre_order_type": "1",
		"merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "V9-ISO-S1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30"},
			{"sub_req_seq_id": "V9-ISO-S2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
		}),
		"notify_url":   notifySrv.URL,
		"hosting_data": `{"project_title":"Iso","project_id":"PJ_ISO"}`,
	})
	assertDataCode(t, app, pre, "00000000")
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{
		"req_seq_id": "V9-ISO-MERGE", "pre_order_id": stringValue(pre.Data["pre_order_id"]),
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("confirm failed %d: %+v", code, body)
	}

	// Misrouting a merge order to splitpay/query must reject and leave SplitChildren/indexes/events clean
	eventsBefore := len(app.events)
	spErr := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-ISO-SP-PROBE", "huifu_id": huifuID,
		"org_req_date": reqDate, "org_req_seq_id": "V9-ISO-MERGE",
	})
	if stringValue(spErr.Data["resp_code"]) == "00000000" {
		t.Fatalf("splitpay/query on merge_pay_flag=Y order must fail, got %+v", spErr.Data)
	}
	if _, hasTransList := spErr.Data["trans_list"]; hasTransList {
		t.Fatalf("rejected splitpay/query must not emit trans_list: %+v", spErr.Data)
	}
	app.mu.Lock()
	stored := app.lookupPaymentByTupleLocked("hosting", huifuID, reqDate, "V9-ISO-MERGE")
	if len(stored.SplitChildren) != 0 || len(app.splitChildByHF) != 0 || len(app.splitChildByParty) != 0 {
		app.mu.Unlock()
		t.Fatalf("merge order must not synthesize SplitChildren or indexes: children=%d hf=%d party=%d", len(stored.SplitChildren), len(app.splitChildByHF), len(app.splitChildByParty))
	}
	// Even direct call to shared ensureHostingSplitChildrenLocked must refuse merge order
	app.ensureHostingSplitChildrenLocked(stored)
	if len(stored.SplitChildren) != 0 {
		app.mu.Unlock()
		t.Fatalf("ensureHostingSplitChildrenLocked mutated merge order")
	}
	for _, ev := range app.events[eventsBefore:] {
		if ev.Type == "splitpay.query" {
			app.mu.Unlock()
			t.Fatalf("rejected splitpay/query recorded splitpay.query event: %+v", ev)
		}
	}
	app.mu.Unlock()

	// Normal queryorderinfo, htRefund, queryRefundInfo, and notify still work cleanly with 0.30+0.70
	q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-ISO-Q1", "huifu_id": huifuID,
		"org_req_date": reqDate, "org_req_seq_id": "V9-ISO-MERGE",
	})
	assertDataCode(t, app, q, "00000000")
	var qSubs []map[string]any
	if err := json.Unmarshal([]byte(stringValue(q.Data["sub_orders_response"])), &qSubs); err != nil || len(qSubs) != 2 {
		t.Fatalf("queryorderinfo sub_orders_response mismatch: %v %+v", err, q.Data)
	}
	if stringValue(qSubs[0]["sub_trans_amt"]) != "0.30" || stringValue(qSubs[1]["sub_trans_amt"]) != "0.70" {
		t.Fatalf("unexpected sub amounts: %+v", qSubs)
	}

	rf := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-ISO-RF", "huifu_id": huifuID,
		"ord_amt": "0.30", "org_req_date": reqDate, "org_req_seq_id": "V9-ISO-MERGE",
		"notify_url": notifySrv.URL,
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9-ISO-RF-S1", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.30", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "V9-ISO-S1"},
		}),
	})
	assertDataCode(t, app, rf, "00000000")
	postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{"req_date": reqDate, "req_seq_id": "V9-ISO-RFQ1", "huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": "V9-ISO-RF"})
	rfq2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{"req_date": reqDate, "req_seq_id": "V9-ISO-RFQ2", "huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": "V9-ISO-RF"})
	assertDataCode(t, app, rfq2, "00000000")
	if stringValue(rfq2.Data["trans_stat"]) != "S" {
		t.Fatalf("merge refund query expected S: %+v", rfq2.Data)
	}

	// Verify split_pay_flag=Y still works normally
	spPre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-SP-OK", "huifu_id": huifuID,
		"trans_amt": "0.15", "goods_desc": "normal split", "pre_order_type": "3", "split_pay_flag": "Y",
		"miniapp_data": `{"need_scheme":"Y","seq_id":"SP1"}`,
	})
	assertDataCode(t, app, spPre, "00000000")
	spQ := postGateway(t, app, gw, "/v2/trade/hosting/payment/splitpay/query", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-SP-Q", "huifu_id": huifuID,
		"org_req_date": reqDate, "org_req_seq_id": "V9-SP-OK",
	})
	assertDataCode(t, app, spQ, "00000000")
	if stringValue(spQ.Data["trans_list"]) == "" {
		t.Fatalf("expected splitpay trans_list for split_pay_flag=Y")
	}
}

func TestV9DelayMergeRefundFundFreezeStatSnapshot(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	var notifyMu sync.Mutex
	var rfNotifies = map[string]map[string]any{}
	notifySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		decoded := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		notifyMu.Lock()
		rfNotifies[stringValue(decoded["req_seq_id"])] = decoded
		notifyMu.Unlock()
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(decoded["req_seq_id"])))
	}))
	defer notifySrv.Close()

	pre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-DLY-PAY", "huifu_id": huifuID,
		"trans_amt": "1.00", "goods_desc": "delay merge", "pre_order_type": "1",
		"merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "V9-DLY-Y", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.40", "delay_acct_flag": "Y"},
			{"sub_req_seq_id": "V9-DLY-N", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.60", "delay_acct_flag": "N"},
		}),
		"hosting_data": `{"project_title":"Delay","project_id":"PJ_DLY"}`,
	})
	assertDataCode(t, app, pre, "00000000")
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{
		"req_seq_id": "V9-DLY-PAY", "pre_order_id": stringValue(pre.Data["pre_order_id"]),
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("confirm failed %d: %+v", code, body)
	}

	// Create two refunds: RF-Y (delay_acct_flag=Y) and RF-N (delay_acct_flag=N), plus a combined refund RF-BOTH
	rfYReq := map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-RF-DLY-Y", "huifu_id": huifuID,
		"ord_amt": "0.20", "org_req_date": reqDate, "org_req_seq_id": "V9-DLY-PAY",
		"notify_url": notifySrv.URL,
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9-SR-Y1", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.20", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "V9-DLY-Y"},
		}),
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfYReq), "00000000")
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfYReq), "00000000")

	rfNReq := map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-RF-DLY-N", "huifu_id": huifuID,
		"ord_amt": "0.30", "org_req_date": reqDate, "org_req_seq_id": "V9-DLY-PAY",
		"notify_url": notifySrv.URL,
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9-SR-N1", "sub_huifu_id": "6666000100000012", "sub_ord_amt": "0.30", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "V9-DLY-N"},
		}),
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfNReq), "00000000")

	rfBothReq := map[string]any{
		"req_date": reqDate, "req_seq_id": "V9-RF-BOTH", "huifu_id": huifuID,
		"ord_amt": "0.50", "org_req_date": reqDate, "org_req_seq_id": "V9-DLY-PAY",
		"notify_url": notifySrv.URL,
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9-SR-Y2", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.20", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "V9-DLY-Y"},
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9-SR-N2", "sub_huifu_id": "6666000100000012", "sub_ord_amt": "0.30", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "V9-DLY-N"},
		}),
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", rfBothReq), "00000000")

	// Reverse-order settlement: settle RF-N first, then RF-Y, then RF-BOTH, verifying both P and S states
	checkSingleSubFreeze := func(rfSeq, wantStat, wantState string, qIdx string) {
		q := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
			"req_date": reqDate, "req_seq_id": qIdx + "-" + rfSeq, "huifu_id": huifuID,
			"org_req_date": reqDate, "org_req_seq_id": rfSeq,
		})
		assertDataCode(t, app, q, "00000000")
		if stringValue(q.Data["trans_stat"]) != wantState {
			t.Fatalf("%s (%s) trans_stat=%s, want %s", rfSeq, qIdx, q.Data["trans_stat"], wantState)
		}
		var subs []map[string]any
		if err := json.Unmarshal([]byte(stringValue(q.Data["sub_orders_response"])), &subs); err != nil || len(subs) != 1 {
			t.Fatalf("%s (%s) invalid sub_orders_response: %v %+v", rfSeq, qIdx, err, q.Data)
		}
		if stringValue(subs[0]["fund_freeze_stat"]) != wantStat {
			t.Fatalf("%s (%s) fund_freeze_stat=%q, want %q", rfSeq, qIdx, subs[0]["fund_freeze_stat"], wantStat)
		}
	}
	checkSingleSubFreeze("V9-RF-DLY-N", "UNFREEZE", "P", "Q1")
	checkSingleSubFreeze("V9-RF-DLY-N", "UNFREEZE", "S", "Q2")
	checkSingleSubFreeze("V9-RF-DLY-N", "UNFREEZE", "S", "Q3-REPLAY")

	checkSingleSubFreeze("V9-RF-DLY-Y", "FREEZE", "P", "Q1")
	checkSingleSubFreeze("V9-RF-DLY-Y", "FREEZE", "S", "Q2")
	checkSingleSubFreeze("V9-RF-DLY-Y", "FREEZE", "S", "Q3-REPLAY")

	// Combined refund checks both Y->FREEZE and N->UNFREEZE in P, S, and notify
	qBothP := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": reqDate, "req_seq_id": "Q1-BOTH", "huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": "V9-RF-BOTH",
	})
	qBothS := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryRefundInfo", map[string]any{
		"req_date": reqDate, "req_seq_id": "Q2-BOTH", "huifu_id": huifuID, "org_req_date": reqDate, "org_req_seq_id": "V9-RF-BOTH",
	})
	for _, q := range []SignedResponse{qBothP, qBothS} {
		var subs []map[string]any
		if err := json.Unmarshal([]byte(stringValue(q.Data["sub_orders_response"])), &subs); err != nil || len(subs) != 2 {
			t.Fatalf("combined sub_orders_response decode error: %v", err)
		}
		if stringValue(subs[0]["fund_freeze_stat"]) != "FREEZE" || stringValue(subs[1]["fund_freeze_stat"]) != "UNFREEZE" {
			t.Fatalf("combined fund_freeze_stat mismatch: %+v", subs)
		}
	}

	notifyMu.Lock()
	for _, tc := range []struct {
		seq   string
		wants []string
	}{
		{"V9-RF-DLY-N", []string{"UNFREEZE"}},
		{"V9-RF-DLY-Y", []string{"FREEZE"}},
		{"V9-RF-BOTH", []string{"FREEZE", "UNFREEZE"}},
	} {
		n := rfNotifies[tc.seq]
		if n == nil {
			notifyMu.Unlock()
			t.Fatalf("missing refund notify for %s", tc.seq)
		}
		var subs []map[string]any
		if err := json.Unmarshal([]byte(stringValue(n["sub_orders_response"])), &subs); err != nil || len(subs) != len(tc.wants) {
			notifyMu.Unlock()
			t.Fatalf("notify %s sub_orders_response mismatch: %v %+v", tc.seq, err, n)
		}
		for i, want := range tc.wants {
			if stringValue(subs[i]["fund_freeze_stat"]) != want {
				notifyMu.Unlock()
				t.Fatalf("notify %s sub[%d] fund_freeze_stat=%q, want %q", tc.seq, i, subs[i]["fund_freeze_stat"], want)
			}
		}
	}
	notifyMu.Unlock()

	// Legacy persisted MergeRefundSub compatibility (empty FundFreezeStat defaults to UNFREEZE)
	legacyJSON := hostingMergeRefundSubOrdersJSON(RefundOperation{
		State: "S",
		MergeRefundSubs: []MergeRefundSub{{
			SubHuifuID: "6666000100000011", SubReqDate: reqDate, SubReqSeqID: "LEG-1",
			SubHFSeqID: "SRF-LEG", OrgSubReqDate: reqDate, OrgSubReqSeqID: "S1",
			SubOrgOrdAmt: "0.40", SubOrdAmt: "0.10", SubOrdAmtFen: 10,
		}},
	})
	var legacySubs []map[string]any
	if err := json.Unmarshal([]byte(legacyJSON), &legacySubs); err != nil || stringValue(legacySubs[0]["fund_freeze_stat"]) != "UNFREEZE" {
		t.Fatalf("legacy fallback mismatch: %v %s", err, legacyJSON)
	}
}

func TestV9MergeSubOrderJSONTypesAndPrecision(t *testing.T) {
	app := newTestApp(t)
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()
	huifuID := "6666000100000001"
	reqDate := "20261118"

	// 1. Preorder invalid inner types & decimals, then retry SAME req_seq_id with corrected strings
	badPreorders := []struct {
		name string
		subs []map[string]any
	}{
		{"num_sub_req_seq_id", []map[string]any{
			{"sub_req_seq_id": 99001, "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30"},
			{"sub_req_seq_id": "V9T-OK2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
		}},
		{"num_sub_trans_amt", []map[string]any{
			{"sub_req_seq_id": "V9T-N1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": 0.3},
			{"sub_req_seq_id": "V9T-N2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": 0.7},
		}},
		{"bool_sub_remark", []map[string]any{
			{"sub_req_seq_id": "V9T-B1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30", "sub_remark": true},
			{"sub_req_seq_id": "V9T-B2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
		}},
		{"obj_sub_acct_id", []map[string]any{
			{"sub_req_seq_id": "V9T-O1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30", "sub_acct_id": map[string]any{"id": "A1"}},
			{"sub_req_seq_id": "V9T-O2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
		}},
		{"arr_delay_acct_flag", []map[string]any{
			{"sub_req_seq_id": "V9T-A1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30", "delay_acct_flag": []string{"N"}},
			{"sub_req_seq_id": "V9T-A2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
		}},
		{"null_required_sub_req_seq_id", []map[string]any{
			{"sub_req_seq_id": nil, "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30"},
			{"sub_req_seq_id": "V9T-NL2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
		}},
		{"one_decimal_amt_string", []map[string]any{
			{"sub_req_seq_id": "V9T-1D1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.3"},
			{"sub_req_seq_id": "V9T-1D2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70"},
		}},
		{"integer_amt_string", []map[string]any{
			{"sub_req_seq_id": "V9T-INT1", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "1"},
			{"sub_req_seq_id": "V9T-INT2", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.00"},
		}},
	}
	for _, tc := range badPreorders {
		t.Run("preorder_"+tc.name, func(t *testing.T) {
			eventsBefore := len(app.events)
			resp := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
				"req_date": reqDate, "req_seq_id": "V9T-FIX-PRE", "huifu_id": huifuID,
				"trans_amt": "1.00", "goods_desc": "bad inner", "pre_order_type": "1",
				"merge_pay_flag":     "Y",
				"sub_orders_request": compactJSONString(tc.subs),
				"hosting_data":       `{"project_title":"T","project_id":"PJ_T"}`,
			})
			if stringValue(resp.Data["resp_code"]) == "00000000" {
				t.Fatalf("%s unexpectedly succeeded: %+v", tc.name, resp.Data)
			}
			app.mu.Lock()
			if app.lookupPaymentByTupleLocked("hosting", huifuID, reqDate, "V9T-FIX-PRE") != nil {
				app.mu.Unlock()
				t.Fatalf("%s consumed payment tuple", tc.name)
			}
			for _, ev := range app.events[eventsBefore:] {
				if ev.Type == "payment.accepted" {
					app.mu.Unlock()
					t.Fatalf("%s recorded payment.accepted", tc.name)
				}
			}
			app.mu.Unlock()
		})
	}

	// Same req_seq_id corrected with valid strings + null optionals + unknown future extension succeeds!
	fixedPre := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9T-FIX-PRE", "huifu_id": huifuID,
		"trans_amt": "1.00", "goods_desc": "fixed inner", "pre_order_type": "1",
		"merge_pay_flag": "Y",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_seq_id": "99001", "sub_huifu_id": "6666000100000011", "sub_trans_amt": "0.30", "sub_acct_id": nil, "delay_acct_flag": nil, "sub_remark": nil, "future_ext": 123},
			{"sub_req_seq_id": "99002", "sub_huifu_id": "6666000100000012", "sub_trans_amt": "0.70", "future_obj": map[string]any{"k": "v"}},
		}),
		"hosting_data": `{"project_title":"T","project_id":"PJ_T"}`,
	})
	assertDataCode(t, app, fixedPre, "00000000")
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/hosting/success", map[string]any{
		"req_seq_id": "V9T-FIX-PRE", "pre_order_id": stringValue(fixedPre.Data["pre_order_id"]),
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("confirm failed: %d %+v", code, body)
	}

	// 2. Refund invalid inner types & decimals, then retry SAME req_seq_id with corrected strings
	badRefunds := []struct {
		name string
		subs []map[string]any
	}{
		{"num_sub_req_seq_id", []map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": 88001, "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.10", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "99001"},
		}},
		{"num_sub_ord_amt", []map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9T-RF-S1", "sub_huifu_id": "6666000100000011", "sub_ord_amt": 0.1, "org_sub_req_date": reqDate, "org_sub_req_seq_id": "99001"},
		}},
		{"bool_sub_remark", []map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9T-RF-S2", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.10", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "99001", "sub_remark": false},
		}},
		{"obj_org_sub_hf_seq_id", []map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9T-RF-S3", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.10", "org_sub_req_date": reqDate, "org_sub_hf_seq_id": map[string]any{"x": 1}, "org_sub_req_seq_id": "99001"},
		}},
		{"null_required_sub_ord_amt", []map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9T-RF-S4", "sub_huifu_id": "6666000100000011", "sub_ord_amt": nil, "org_sub_req_date": reqDate, "org_sub_req_seq_id": "99001"},
		}},
		{"one_decimal_sub_ord_amt", []map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "V9T-RF-S5", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.1", "org_sub_req_date": reqDate, "org_sub_req_seq_id": "99001"},
		}},
	}
	for _, tc := range badRefunds {
		t.Run("refund_"+tc.name, func(t *testing.T) {
			eventsBefore := len(app.events)
			resp := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
				"req_date": reqDate, "req_seq_id": "V9T-FIX-RF", "huifu_id": huifuID,
				"ord_amt": "0.10", "org_req_date": reqDate, "org_req_seq_id": "V9T-FIX-PRE",
				"sub_orders_request": compactJSONString(tc.subs),
			})
			if stringValue(resp.Data["resp_code"]) == "00000000" {
				t.Fatalf("%s unexpectedly succeeded: %+v", tc.name, resp.Data)
			}
			app.mu.Lock()
			if app.lookupRefundByTupleLocked("hosting", huifuID, reqDate, "V9T-FIX-RF") != nil {
				app.mu.Unlock()
				t.Fatalf("%s consumed refund tuple", tc.name)
			}
			if p := app.lookupPaymentByTupleLocked("hosting", huifuID, reqDate, "V9T-FIX-PRE"); p.RefundableFen != 100 {
				app.mu.Unlock()
				t.Fatalf("%s mutated refundable balance: %d", tc.name, p.RefundableFen)
			}
			for _, ev := range app.events[eventsBefore:] {
				if ev.Type == "refund.accepted" {
					app.mu.Unlock()
					t.Fatalf("%s recorded refund.accepted", tc.name)
				}
			}
			app.mu.Unlock()
		})
	}

	// Same refund req_seq_id corrected with valid strings + null unused locator + unknown future extension succeeds!
	fixedRF := postGateway(t, app, gw, "/v2/trade/hosting/payment/htRefund", map[string]any{
		"req_date": reqDate, "req_seq_id": "V9T-FIX-RF", "huifu_id": huifuID,
		"ord_amt": "0.10", "org_req_date": reqDate, "org_req_seq_id": "V9T-FIX-PRE",
		"sub_orders_request": compactJSONString([]map[string]any{
			{"sub_req_date": reqDate, "sub_req_seq_id": "88001", "sub_huifu_id": "6666000100000011", "sub_ord_amt": "0.10", "org_sub_req_date": reqDate, "org_sub_hf_seq_id": nil, "org_sub_req_seq_id": "99001", "sub_remark": nil, "future_ext": []int{1, 2}},
		}),
	})
	assertDataCode(t, app, fixedRF, "00000000")
}

func TestV9BillReleaseSequencingAndReplay(t *testing.T) {
	app := newTestApp(t)
	// Calibrate sandbox clock past 3rd-period release date (20270118) for due-bill sequencing/replay checks.
	app.nowFn = func() time.Time { return time.Date(2027, 1, 20, 12, 0, 0, 0, time.Local) }
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var notifyMu sync.Mutex
	var relPushes []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		data := verifyRsaPayload(t, app.creds.GatewayPublic, r.FormValue("resp_data"), r.FormValue("sign"))
		if stringValue(data["msg_type"]) == "BillRelease" {
			notifyMu.Lock()
			relPushes = append(relPushes, data)
			notifyMu.Unlock()
		}
		_, _ = w.Write([]byte("RECV_ORD_ID"))
	}))
	defer srv.Close()
	app.subNotifyTargets = []string{srv.URL}

	// 1. D08 deduction_first_force=Y -> bind makes D08-B1 ALREADY_CHARGE without subReleaseByBil
	openD08 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "V9-D08-OPEN", "req_date": "20261118", "project_no": "PJ_V9", "template_id": "TPL1",
		"bind_card_method": "2", "deduction_first_force": "Y", "bill_nos": "V9-D08-B1;V9-D08-B2", "card_name": "张三", "bank_id": "ICBC",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
	}, nil, false)
	if stringValue(openD08.Data["resp_code"]) != "00000000" {
		t.Fatalf("openD08 failed: %+v", openD08.Data)
	}
	mpD08 := stringValue(openD08.Data["multi_period_no"])
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": mpD08}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("bind D08 failed %d: %+v", code, body)
	}
	if app.subBills["V9-D08-B1"].Status != "ALREADY_CHARGE" {
		t.Fatalf("D08-B1 expected ALREADY_CHARGE, got %s", app.subBills["V9-D08-B1"].Status)
	}

	// First manual BillRelease (duplicate=false AND duplicate=true) on ALREADY_CHARGE D08-B1 MUST reject with 0 side effects!
	for _, dup := range []bool{false, true} {
		code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "BillRelease", "bill_no": "V9-D08-B1", "duplicate": dup,
		})
		if code != http.StatusBadRequest {
			t.Fatalf("BillRelease(D08-B1, dup=%v) expected 400, got %d (%+v)", dup, code, body)
		}
	}
	if _, hasHist := app.subReleaseByBil["V9-D08-B1"]; hasHist {
		t.Fatalf("D08-B1 must not record subReleaseByBil on rejected release")
	}
	if app.subBills["V9-D08-B1"].ChargeAmt != "10.00" || app.subBills["V9-D08-B1"].Status != "ALREADY_CHARGE" {
		t.Fatalf("D08-B1 mutated after rejected BillRelease: %+v", app.subBills["V9-D08-B1"])
	}
	notifyMu.Lock()
	if len(relPushes) != 0 {
		notifyMu.Unlock()
		t.Fatalf("expected 0 BillRelease deliveries on D08-B1, got %+v", relPushes)
	}
	notifyMu.Unlock()

	// Normal WAIT_RELEASE (V9-D08-B2) advances to WAIT_CHARGE, and duplicate=true replays same req_seq_id
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V9-D08-B2",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("BillRelease D08-B2 failed %d: %+v", code, body)
	}
	if app.subBills["V9-D08-B2"].Status != "WAIT_CHARGE" {
		t.Fatalf("D08-B2 status = %s, want WAIT_CHARGE", app.subBills["V9-D08-B2"].Status)
	}
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V9-D08-B2", "duplicate": false,
	}); code != http.StatusBadRequest {
		t.Fatalf("duplicate=false on already released D08-B2 expected 400, got %d", code)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V9-D08-B2", "duplicate": true,
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("duplicate=true replay on D08-B2 failed %d: %+v", code, body)
	}
	notifyMu.Lock()
	if len(relPushes) != 2 || stringValue(relPushes[0]["req_seq_id"]) != stringValue(relPushes[1]["req_seq_id"]) {
		notifyMu.Unlock()
		t.Fatalf("BillRelease replay did not reuse exact original req_seq_id: %+v", relPushes)
	}
	notifyMu.Unlock()

	// Explicit new bill creation (WAIT_CHARGE at creation) succeeds once and replays cleanly
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mpD08, "bill_no": "V9-D08-NEW", "amount": "4.00",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("explicit new bill BillRelease failed %d: %+v", code, body)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "multi_period_no": mpD08, "bill_no": "V9-D08-NEW", "amount": "4.00", "duplicate": true,
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("explicit new bill replay failed %d: %+v", code, body)
	}

	// 2. First-bill WAIT_CHARGE after BindCard (P105 exception) + STOP with vs without history + partial charge
	openNorm := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", map[string]any{
		"req_seq_id": "V9-NORM-OPEN", "req_date": "20261118", "project_no": "PJ_V9", "template_id": "TPL1",
		"bind_card_method": "2", "bill_nos": "V9-N-B1;V9-N-B2;V9-N-B3", "card_name": "李四", "bank_id": "ICBC",
		"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
		"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800138000"),
	}, nil, false)
	mpNorm := stringValue(openNorm.Data["multi_period_no"])
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": mpNorm}); code != http.StatusOK {
		t.Fatalf("bind norm failed")
	}
	// V9-N-B1 is now WAIT_CHARGE with ChargeAmtFen == 0; initial BillRelease MUST succeed!
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V9-N-B1",
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("first-bill WAIT_CHARGE initial BillRelease failed %d: %+v", code, body)
	}
	// Release V9-N-B2 too, leave V9-N-B3 unreleased (WAIT_RELEASE), then STOP the contract
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V9-N-B2",
	}); code != http.StatusOK {
		t.Fatalf("release V9-N-B2 failed")
	}
	stopResp := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/stop", map[string]any{
		"req_seq_id": "V9-STOP-1", "req_date": "20261118", "multi_period_no": mpNorm,
	}, nil, false)
	if stringValue(stopResp.Data["resp_code"]) != "00000000" {
		t.Fatalf("stop failed: %+v", stopResp.Data)
	}
	// V9-N-B2 had real BillRelease history -> duplicate=true replays original req_seq_id; duplicate=false rejects
	if code, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V9-N-B2", "duplicate": false,
	}); code != http.StatusBadRequest {
		t.Fatalf("STOP released bill duplicate=false expected 400, got %d", code)
	}
	if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
		"msg_type": "BillRelease", "bill_no": "V9-N-B2", "duplicate": true,
	}); code != http.StatusOK || body["ok"] != true {
		t.Fatalf("STOP released bill duplicate=true replay failed %d: %+v", code, body)
	}
	// V9-N-B3 NEVER had BillRelease history -> both duplicate=false AND duplicate=true MUST reject (no synthetic REL!)
	for _, dup := range []bool{false, true} {
		if code, body := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "BillRelease", "bill_no": "V9-N-B3", "duplicate": dup,
		}); code != http.StatusBadRequest {
			t.Fatalf("unreleased STOP bill V9-N-B3 (dup=%v) expected 400, got %d (%+v)", dup, code, body)
		}
	}
}

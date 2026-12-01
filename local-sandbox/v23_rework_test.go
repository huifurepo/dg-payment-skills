package main

import (
	"crypto/sha256"
	"encoding/hex"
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

func resolveAlipayLaunchForTest(t *testing.T, jumpURL string) (string, string) {
	t.Helper()
	u, err := url.Parse(jumpURL)
	if err != nil {
		t.Fatalf("parse jump_url %q: %v", jumpURL, err)
	}
	if u.Scheme == "alipays" {
		return "direct", jumpURL
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		t.Fatalf("unexpected jump_url scheme %q in %q", u.Scheme, jumpURL)
	}
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(jumpURL)
	if err != nil {
		t.Fatalf("GET short jump_url %q: %v", jumpURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("GET %q status=%d, want 302", jumpURL, resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if !strings.HasPrefix(loc, "alipays://") {
		t.Fatalf("GET %q Location=%q, want alipays://", jumpURL, loc)
	}
	return "short_redirect", loc
}

func assertAlipayLaunchMatches(t *testing.T, launchURI, wantW, wantB string, preEncoded bool, wantPreOrderID string) bool {
	t.Helper()
	for i := 0; i < len(launchURI); i++ {
		if launchURI[i] >= 0x80 {
			t.Fatalf("launch URI is not pure ASCII: %q", launchURI)
		}
	}
	u, err := url.Parse(launchURI)
	if err != nil {
		t.Fatalf("parse launch URI %q: %v", launchURI, err)
	}
	if u.Scheme != "alipays" || u.Host != "platformapi" || u.Path != "/startapp" {
		t.Fatalf("unexpected alipays URI base: %q", launchURI)
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		t.Fatalf("ParseQuery(%q) failed: %v", u.RawQuery, err)
	}
	if got := q.Get("appId"); strings.TrimSpace(got) == "" {
		t.Fatalf("missing appId in %q", launchURI)
	}
	once := q.Get("thirdPartSchema")
	if once != wantW {
		t.Fatalf("thirdPartSchema mismatch: got %q, want %q", once, wantW)
	}
	restoredB := once
	if preEncoded {
		unesc, err := url.PathUnescape(once)
		if err != nil {
			t.Fatalf("PathUnescape(%q): %v", once, err)
		}
		restoredB = unesc
	}
	if restoredB != wantB {
		t.Fatalf("business callback mismatch: got %q, want %q", restoredB, wantB)
	}
	pageRaw := q.Get("page")
	pageU, err := url.Parse(pageRaw)
	if err != nil {
		t.Fatalf("parse page %q: %v", pageRaw, err)
	}
	if pageU.Path != "pages/cashier/cashier" {
		t.Fatalf("page path = %q, want pages/cashier/cashier", pageU.Path)
	}
	pq, err := url.ParseQuery(pageU.RawQuery)
	if err != nil {
		t.Fatalf("parse page query %q: %v", pageU.RawQuery, err)
	}
	if pq.Get("p") != wantPreOrderID || pq.Get("s") != "app" {
		t.Fatalf("page query mismatch: got %+v want p=%s s=app", pq, wantPreOrderID)
	}
	_, hasBankSwitch := q["bank_switch"]
	return hasBankSwitch
}

func percentEncodeComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		isUnreserved := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~'
		if isUnreserved {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func TestV23_1_2_AlipayMiniJumpURLThreeTiersAndConsumption(t *testing.T) {
	app := newTestApp(t)
	app.notifyRetryDelay = 0
	baseTime := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	app.mu.Lock()
	app.nowFn = func() time.Time { return baseTime }
	app.mu.Unlock()
	ctrlSrv := httptest.NewServer(app.controlHandler())
	defer ctrlSrv.Close()
	app.controlBaseURL = ctrlSrv.URL
	gw := app.gatewayHandler()
	ctrl := app.controlHandler()

	var nmu sync.Mutex
	var notices []map[string]any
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
		nmu.Lock()
		notices = append(notices, d)
		nmu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("RECV_ORD_ID_" + stringValue(d["req_seq_id"])))
	}))
	defer recv.Close()

	day := "20261119"
	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	dense := "x://a/" + strings.Repeat("+", 28)

	cases := []struct {
		label      string
		rawB       string
		preEncoded bool
		wantTier   string
		wantExact  int
		fullFlow   bool
	}{
		{"short", "localapp:return", false, "legacy_direct", 179, true},
		{"ascii100", "localapp:" + strings.Repeat("a", 91), false, "compact_direct", 240, true},
		{"plus10", "localapp://return?value=" + strings.Repeat("+", 10), true, "legacy_direct", 256, false},
		{"plus11", "localapp://return?value=" + strings.Repeat("+", 11), true, "compact_direct", 237, true},
		{"plus20", "localapp://return?value=" + strings.Repeat("+", 20), true, "short_redirect", 0, false},
		{"plus22", "localapp://return?value=" + strings.Repeat("+", 22), true, "short_redirect", 0, false},
		{"dense98", dense, true, "short_redirect", 0, false},
		{"dense99", dense + "Z", true, "short_redirect", 0, true},
		{"dense100", dense + "ZZ", true, "short_redirect", 0, false},
		{"plus_and_escape", "localapp://cb/p+q%2B%25", true, "legacy_direct", 213, false},
		{"raw_plus_and_escape", "localapp://cb/p+q%2B%25", false, "legacy_direct", 199, false},
		{"semicolon80", "x:" + strings.Repeat(";", 80), false, "short_redirect", 0, false},
		{"cjk100", strings.Repeat("跳", 100), false, "short_redirect", 0, false},
	}

	var sampleShortURL string
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			w := tc.rawB
			if tc.preEncoded {
				w = percentEncodeComponent(tc.rawB)
			}
			if utf8.RuneCountInString(w) > 100 {
				t.Fatalf("setup W len=%d > 100", utf8.RuneCountInString(w))
			}
			seq := "V23-ALI-" + tc.label
			note := "V23-NOTE-" + tc.label
			reqBody := map[string]any{
				"req_date":       day,
				"req_seq_id":     seq,
				"huifu_id":       merchantA,
				"pre_order_type": "2",
				"trans_amt":      "0.01",
				"goods_desc":     "v23 alipay " + tc.label,
				"app_data":       compactJSONString(map[string]any{"app_schema": w, "private_info": note}),
				"notify_url":     recv.URL,
			}
			first := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", reqBody)
			assertDataCode(t, app, first, "00000000")
			jumpURL := stringValue(first.Data["jump_url"])
			preOrderID := stringValue(first.Data["pre_order_id"])
			if len(jumpURL) == 0 || len(jumpURL) > 256 || utf8.RuneCountInString(jumpURL) > 256 {
				t.Fatalf("%s jump_url exceeds 256: len=%d url=%q", tc.label, len(jumpURL), jumpURL)
			}
			if tc.wantExact > 0 && len(jumpURL) != tc.wantExact {
				t.Fatalf("%s jump_url len=%d, want %d (%q)", tc.label, len(jumpURL), tc.wantExact, jumpURL)
			}
			echoApp, err := parseJSONStringObject(stringValue(first.Data["app_data"]))
			if err != nil || stringValue(echoApp["app_schema"]) != w {
				t.Fatalf("%s app_data echo mismatch: %+v", tc.label, first.Data["app_data"])
			}

			mode, launch := resolveAlipayLaunchForTest(t, jumpURL)
			hasBankSwitch := assertAlipayLaunchMatches(t, launch, w, tc.rawB, tc.preEncoded, preOrderID)
			switch tc.wantTier {
			case "legacy_direct":
				if mode != "direct" || !hasBankSwitch {
					t.Fatalf("%s want legacy_direct, got mode=%s hasBankSwitch=%v (%q)", tc.label, mode, hasBankSwitch, jumpURL)
				}
			case "compact_direct":
				if mode != "direct" || hasBankSwitch {
					t.Fatalf("%s want compact_direct, got mode=%s hasBankSwitch=%v (%q)", tc.label, mode, hasBankSwitch, jumpURL)
				}
			case "short_redirect":
				if mode != "short_redirect" {
					t.Fatalf("%s want short_redirect, got mode=%s (%q)", tc.label, mode, jumpURL)
				}
				if sampleShortURL == "" {
					sampleShortURL = jumpURL
				}
			}

			if tc.fullFlow {
				// Cross-second replay + 6-way concurrent replay must return exact same pre_order_id and jump_url
				app.advanceClock(3 * time.Second)
				const workers = 6
				var wg sync.WaitGroup
				errs := make(chan error, workers)
				for i := 0; i < workers; i++ {
					wg.Add(1)
					go func() {
						defer wg.Done()
						rep := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", reqBody)
						if stringValue(rep.Data["resp_code"]) != "00000000" ||
							stringValue(rep.Data["pre_order_id"]) != preOrderID ||
							stringValue(rep.Data["jump_url"]) != jumpURL {
							errs <- fmt.Errorf("replay drifted: %+v", rep.Data)
						}
					}()
				}
				wg.Wait()
				close(errs)
				for e := range errs {
					t.Fatal(e)
				}

				// GET short redirect must NOT confirm order or emit notification
				qBefore := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
					"req_date": day, "req_seq_id": "QB-" + tc.label, "huifu_id": merchantA,
					"org_req_date": day, "org_req_seq_id": seq,
				})
				assertDataCode(t, app, qBefore, "00000000")
				if stringValue(qBefore.Data["trans_stat"]) != "P" {
					t.Fatalf("%s order left P before confirm: %+v", tc.label, qBefore.Data)
				}

				// Extract p from launch URI page and run local callback (still P) -> confirm -> query S/A_JSAPI + signed notify
				lu, _ := url.Parse(launch)
				pageU, _ := url.Parse(lu.Query().Get("page"))
				pID := pageU.Query().Get("p")
				getControlJSON(t, ctrl, "/__merchant/hosting/callback?pre_order_id="+url.QueryEscape(pID))
				qAfterCB := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
					"req_date": day, "req_seq_id": "QCB-" + tc.label, "huifu_id": merchantA,
					"org_req_date": day, "org_req_seq_id": seq,
				})
				if stringValue(qAfterCB.Data["trans_stat"]) != "P" {
					t.Fatalf("%s callback unexpectedly confirmed order", tc.label)
				}
				postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": pID})
				qAfter := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
					"req_date": day, "req_seq_id": "QA-" + tc.label, "huifu_id": merchantA,
					"org_req_date": day, "org_req_seq_id": seq,
				})
				assertDataCode(t, app, qAfter, "00000000")
				if stringValue(qAfter.Data["trans_stat"]) != "S" || stringValue(qAfter.Data["pay_type"]) != "A_JSAPI" || stringValue(qAfter.Data["remark"]) != note {
					t.Fatalf("%s query after confirm mismatch: %+v", tc.label, qAfter.Data)
				}
				nmu.Lock()
				matched := 0
				for _, n := range notices {
					if stringValue(n["req_seq_id"]) == seq && stringValue(n["trans_stat"]) == "S" && stringValue(n["trans_type"]) == "A_JSAPI" && stringValue(n["remark"]) == note {
						matched++
					}
				}
				nmu.Unlock()
				if matched != 1 {
					t.Fatalf("%s expected 1 signed notify, got %d", tc.label, matched)
				}
			}
		})
	}

	// Two different merchants on same req_date + req_seq_id with dense schemas -> isolated short links & confirms
	sharedSeq := "V23-ALI-ISO"
	wA := percentEncodeComponent(dense + "A")
	wB := percentEncodeComponent(dense + "B")
	ordA := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": sharedSeq, "huifu_id": merchantA,
		"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": "iso A",
		"app_data": compactJSONString(map[string]any{"app_schema": wA}),
	})
	ordB := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": sharedSeq, "huifu_id": merchantB,
		"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": "iso B",
		"app_data": compactJSONString(map[string]any{"app_schema": wB}),
	})
	assertDataCode(t, app, ordA, "00000000")
	assertDataCode(t, app, ordB, "00000000")
	modeA, launchA := resolveAlipayLaunchForTest(t, stringValue(ordA.Data["jump_url"]))
	modeB, launchB := resolveAlipayLaunchForTest(t, stringValue(ordB.Data["jump_url"]))
	if modeA != "short_redirect" || modeB != "short_redirect" {
		t.Fatalf("expected short_redirect for both isolated orders")
	}
	assertAlipayLaunchMatches(t, launchA, wA, dense+"A", true, stringValue(ordA.Data["pre_order_id"]))
	assertAlipayLaunchMatches(t, launchB, wB, dense+"B", true, stringValue(ordB.Data["pre_order_id"]))
	postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(ordA.Data["pre_order_id"])})
	qA := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-ISO-A", "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": sharedSeq,
	})
	qB := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
		"req_date": day, "req_seq_id": "Q-ISO-B", "huifu_id": merchantB, "org_req_date": day, "org_req_seq_id": sharedSeq,
	})
	if stringValue(qA.Data["trans_stat"]) != "S" || stringValue(qB.Data["trans_stat"]) != "P" {
		t.Fatalf("merchant isolation failed: A=%s B=%s", qA.Data["trans_stat"], qB.Data["trans_stat"])
	}

	// Negative short-link checks: unknown order, non-type-2 order, caller-supplied target param, wrong method
	noRedir := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	t1Ord := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V23-NONALI-T1", "huifu_id": merchantA,
		"pre_order_type": "1", "trans_amt": "0.10", "goods_desc": "t1",
		"hosting_data": `{"project_title":"T1","project_id":"P1"}`,
	})
	assertDataCode(t, app, t1Ord, "00000000")
	for _, neg := range []struct {
		name   string
		method string
		target string
		want   int
	}{
		{"unknown", http.MethodGet, ctrlSrv.URL + hostingAlipayJumpPath + "?pre_order_id=PO_NO_SUCH", http.StatusNotFound},
		{"non_type2", http.MethodGet, ctrlSrv.URL + hostingAlipayJumpPath + "?pre_order_id=" + url.QueryEscape(stringValue(t1Ord.Data["pre_order_id"])), http.StatusNotFound},
		{"missing_id", http.MethodGet, ctrlSrv.URL + hostingAlipayJumpPath, http.StatusBadRequest},
		{"dup_id", http.MethodGet, sampleShortURL + "&pre_order_id=PO_OTHER", http.StatusBadRequest},
		{"injected_target", http.MethodGet, sampleShortURL + "&target=https://evil.invalid", http.StatusBadRequest},
		{"wrong_method", http.MethodPost, sampleShortURL, http.StatusMethodNotAllowed},
	} {
		req, err := http.NewRequest(neg.method, neg.target, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := noRedir.Do(req)
		if err != nil {
			t.Fatalf("%s request error: %v", neg.name, err)
		}
		resp.Body.Close()
		if resp.StatusCode != neg.want || resp.Header.Get("Location") != "" {
			t.Fatalf("%s got status=%d loc=%q, want %d with empty Location", neg.name, resp.StatusCode, resp.Header.Get("Location"), neg.want)
		}
	}

	// Explicit r4 compat retains historical direct URL and disables short-link route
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
	r4Res := postGateway(t, r4App, r4GW, "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V23-R4-ALI-LONG", "huifu_id": merchantA,
		"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": "r4 ali",
		"app_data": compactJSONString(map[string]any{"app_schema": percentEncodeComponent(dense + "ZZ")}),
	})
	assertDataCode(t, r4App, r4Res, "00000000")
	r4Jump := stringValue(r4Res.Data["jump_url"])
	if !strings.HasPrefix(r4Jump, "alipays://platformapi/startapp?") || !strings.Contains(r4Jump, "&bank_switch=Y") {
		t.Fatalf("r4 mode changed historical jump_url: %q", r4Jump)
	}
	respR4, err := noRedir.Get(r4Srv.URL + hostingAlipayJumpPath + "?pre_order_id=" + url.QueryEscape(stringValue(r4Res.Data["pre_order_id"])))
	if err != nil {
		t.Fatal(err)
	}
	respR4.Body.Close()
	if respR4.StatusCode != http.StatusNotFound || respR4.Header.Get("Location") != "" {
		t.Fatalf("r4 short link expected 404 without Location, got %d %q", respR4.StatusCode, respR4.Header.Get("Location"))
	}
}

func TestV23_3_AlipayMiniValidationAndContainerLimit2000(t *testing.T) {
	app := newTestApp(t)
	ctrlSrv := httptest.NewServer(app.controlHandler())
	defer ctrlSrv.Close()
	app.controlBaseURL = ctrlSrv.URL
	gw := app.gatewayHandler()

	day := "20261119"
	huifuID := "6666000100000001"
	countOrders := func() int {
		app.mu.Lock()
		defer app.mu.Unlock()
		return len(app.paymentByTuple)
	}
	queryOrder := func(seq string) SignedResponse {
		return postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-" + seq, "huifu_id": huifuID,
			"org_req_date": day, "org_req_seq_id": seq,
		})
	}

	// R23-03a: outer object (LS000005), missing/bool/101 app_schema (LS200009) -> same-seq fix -> replay -> conflict (LS000006)
	seq3a := "V23-3A-SEQ"
	base := countOrders()
	for _, bad := range []struct {
		name     string
		val      any
		wantCode string
	}{
		{"raw_object", map[string]any{"app_schema": "localcallback"}, "LS000005"},
		{"empty_obj", `{}`, "LS200009"},
		{"bool_schema", `{"app_schema":true}`, "LS200009"},
		{"over100_schema", fmt.Sprintf(`{"app_schema":"%s"}`, strings.Repeat("a", 101)), "LS200009"},
	} {
		res := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": seq3a, "huifu_id": huifuID,
			"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": bad.name,
			"app_data": bad.val,
		})
		assertDataCode(t, app, res, bad.wantCode)
		if stringValue(res.Data["pre_order_id"]) != "" {
			t.Fatalf("%s unexpectedly allocated pre_order_id", bad.name)
		}
		assertDataCode(t, app, queryOrder(seq3a), "LS000004")
	}
	if countOrders() != base {
		t.Fatalf("rejected 3a requests mutated order count: got %d want %d", countOrders(), base)
	}
	goodReq := map[string]any{
		"req_date": day, "req_seq_id": seq3a, "huifu_id": huifuID,
		"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": "corrected",
		"app_data": compactJSONString(map[string]any{"app_schema": percentEncodeComponent("x://a/" + strings.Repeat("+", 28) + "ZZ")}),
	}
	ok1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", goodReq)
	ok2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", goodReq)
	assertDataCode(t, app, ok1, "00000000")
	assertDataCode(t, app, ok2, "00000000")
	if len(stringValue(ok1.Data["jump_url"])) > 256 || ok1.Data["pre_order_id"] != ok2.Data["pre_order_id"] || ok1.Data["jump_url"] != ok2.Data["jump_url"] {
		t.Fatalf("3a corrected order/replay mismatch: ok1=%+v ok2=%+v", ok1.Data, ok2.Data)
	}
	confReq := map[string]any{
		"req_date": day, "req_seq_id": seq3a, "huifu_id": huifuID,
		"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": "corrected",
		"app_data": `{"app_schema":"localapp:different"}`,
	}
	assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", confReq), "LS000006")
	ok3 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", goodReq)
	assertDataCode(t, app, ok3, "00000000")
	if ok3.Data["pre_order_id"] != ok1.Data["pre_order_id"] || countOrders() != base+1 {
		t.Fatalf("3a conflict mutated order state")
	}

	// R23-03b: app_data container Unicode char limit 2000 vs 2001 before compaction/registration
	standard := `{"app_schema":"localcallback"}`
	escapePair := func(n int) (string, string) {
		zCount := n - 1992 // 46 + 162*12 + zCount + 2 == n
		escaped := `{"app_schema":"localcallback","private_info":"` + strings.Repeat(`\ud83d\udd14`, 162) + strings.Repeat("z", zCount) + `"}`
		literal := `{"app_schema":"localcallback","private_info":"` + strings.Repeat("🔔", 162) + strings.Repeat("z", zCount) + `"}`
		return escaped, literal
	}
	mbBase := `{"app_schema":"localcallback","private_info":"` + strings.Repeat("中", 255) + `"}`

	fixtures := []struct {
		name string
		make func(n int) (string, string)
	}{
		{"whitespace_ascii", func(n int) (string, string) {
			return "{" + strings.Repeat(" ", n-len(standard)) + standard[1:], standard
		}},
		{"json_escape_ascii", escapePair},
		{"multibyte_unicode", func(n int) (string, string) {
			return "{" + strings.Repeat(" ", n-utf8.RuneCountInString(mbBase)) + mbBase[1:], mbBase
		}},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			// 2001 runes -> rejected LS200009, zero orders, same-seq shorter succeeds
			text2001, short2001 := fx.make(2001)
			if utf8.RuneCountInString(text2001) != 2001 {
				t.Fatalf("setup %s 2001 runes=%d", fx.name, utf8.RuneCountInString(text2001))
			}
			seq2001 := "V23-3B-" + fx.name + "-2001"
			before := countOrders()
			r2001 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
				"req_date": day, "req_seq_id": seq2001, "huifu_id": huifuID,
				"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": seq2001,
				"app_data": text2001,
			})
			assertDataCode(t, app, r2001, "LS200009")
			if stringValue(r2001.Data["pre_order_id"]) != "" || countOrders() != before {
				t.Fatalf("%s 2001 created order: %+v", fx.name, r2001.Data)
			}
			assertDataCode(t, app, queryOrder(seq2001), "LS000004")

			fixReq := map[string]any{
				"req_date": day, "req_seq_id": seq2001, "huifu_id": huifuID,
				"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": seq2001,
				"app_data": short2001,
			}
			fix1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", fixReq)
			fix2 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", fixReq)
			assertDataCode(t, app, fix1, "00000000")
			assertDataCode(t, app, fix2, "00000000")
			if fix1.Data["pre_order_id"] != fix2.Data["pre_order_id"] || countOrders() != before+1 {
				t.Fatalf("%s 2001 same-seq recovery failed", fx.name)
			}

			// 2000 runes -> accepted, replay works, changing representation hits LS000006
			text2000, short2000 := fx.make(2000)
			if utf8.RuneCountInString(text2000) != 2000 {
				t.Fatalf("setup %s 2000 runes=%d", fx.name, utf8.RuneCountInString(text2000))
			}
			if fx.name == "multibyte_unicode" && len(text2000) <= 2000 {
				t.Fatalf("multibyte fixture expected >2000 UTF-8 bytes, got %d", len(text2000))
			}
			seq2000 := "V23-3B-" + fx.name + "-2000"
			before2 := countOrders()
			req2000 := map[string]any{
				"req_date": day, "req_seq_id": seq2000, "huifu_id": huifuID,
				"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": seq2000,
				"app_data": text2000,
			}
			r2000 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req2000)
			assertDataCode(t, app, r2000, "00000000")
			rep2000 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", req2000)
			assertDataCode(t, app, rep2000, "00000000")
			if rep2000.Data["pre_order_id"] != r2000.Data["pre_order_id"] {
				t.Fatalf("%s 2000 replay drifted", fx.name)
			}
			altReq := map[string]any{
				"req_date": day, "req_seq_id": seq2000, "huifu_id": huifuID,
				"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": seq2000,
				"app_data": short2000,
			}
			assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", altReq), "LS000006")
			if countOrders() != before2+1 {
				t.Fatalf("%s 2000 alt representation mutated order count", fx.name)
			}
		})
	}

	// Explicit r4 keeps historical 2001 acceptance
	r4App, err := NewAppWithOptions(AppOptions{
		DataDir: t.TempDir(), ReportDir: t.TempDir(), CredentialProfile: "official-demo", LegacyR4Compat: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	r4Res := postGateway(t, r4App, r4App.gatewayHandler(), "/v2/trade/hosting/payment/preorder", map[string]any{
		"req_date": day, "req_seq_id": "V23-R4-2001", "huifu_id": huifuID,
		"pre_order_type": "2", "trans_amt": "0.10", "goods_desc": "r4 2001",
		"app_data": "{" + strings.Repeat(" ", 2001-len(standard)) + standard[1:],
	})
	assertDataCode(t, r4App, r4Res, "00000000")
}

func TestV23_4_5_SubscriptionScheduleAndDouyinAdjacentControls(t *testing.T) {
	// R23-04: separate ledger, business event, and signed delivery counts + D08 & early pay_status=F observations
	t.Run("R23_04_schedule_events_deliveries_D08_and_early_F", func(t *testing.T) {
		app := newTestApp(t)
		app.notifyRetryDelay = 0
		baseTime := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
		app.mu.Lock()
		app.nowFn = func() time.Time { return baseTime }
		app.mu.Unlock()
		gw := app.gatewayHandler()
		ctrl := app.controlHandler()

		var mu sync.Mutex
		type deliveryRec struct {
			sha  string
			data map[string]any
		}
		var pushed []deliveryRec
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
			sum := sha256.Sum256([]byte(raw))
			hexSum := hex.EncodeToString(sum[:])
			mu.Lock()
			pushed = append(pushed, deliveryRec{sha: hexSum, data: d})
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("RECV_ORD_ID_" + hexSum))
		}))
		defer recv.Close()
		if _, err := app.setRuntimeSubscriptionNotifyTarget(recv.URL); err != nil {
			t.Fatal(err)
		}

		openSub := func(seq, mpNo, bills, firstForce string) {
			body := map[string]any{
				"req_seq_id": seq, "req_date": "20261119", "project_no": "PJ_V23", "template_id": "TPL_V23",
				"multi_period_no": mpNo, "bill_nos": bills,
				"card_name": "时序对照", "bank_id": "ICBC", "bind_card_method": "2",
				"cert_no_rsa":   encryptKACRSA(t, app.creds.GatewayPublic, "110101199001011234"),
				"mobile_no_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
			}
			if firstForce != "" {
				body["deduction_first_force"] = firstForce
			}
			r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/subscription/open", body, nil, false)
			verifyKACSignedResponse(t, app, r)
			if stringValue(r.Data["resp_code"]) != "00000000" {
				t.Fatalf("open %s failed: %+v", seq, r.Data)
			}
		}
		queryBill := func(seq, billNo string) map[string]any {
			r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
				"req_seq_id": seq, "req_date": "20261119", "bill_no": billNo,
			}, nil, false)
			verifyKACSignedResponse(t, app, r)
			return r.Data
		}
		recordSMS := func(seq, billNo string) {
			r := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/contract/sms/send/record", map[string]any{
				"req_seq_id": seq, "req_date": "20261119", "bill_no": billNo,
				"send_time": "20261119100500", "sms_notification_type": "2", "status": "S",
				"msg_body":        "提醒扣款10.00元",
				"user_mobile_rsa": encryptKACRSA(t, app.creds.GatewayPublic, "13800000000"),
			}, nil, false)
			verifyKACSignedResponse(t, app, r)
			if stringValue(r.Data["resp_code"]) != "00000000" {
				t.Fatalf("sms %s failed: %+v", seq, r.Data)
			}
		}

		openSub("V23-SCH-OPEN", "V23-MP-SCH", "V23-B1;V23-B2;V23-B3", "")
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": "V23-MP-SCH"}); st != http.StatusOK {
			t.Fatalf("bind status=%d", st)
		}
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "V23-B2"}); st != http.StatusOK {
			t.Fatalf("advance release status=%d", st)
		}
		recordSMS("V23-SMS-B2", "V23-B2")
		recordSMS("V23-SMS-B3", "V23-B3")

		// Early ordinary S rejected; independent pay_status=F observed cleanly
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V23-B2",
			"req_seq_id": "V23-DED-B2", "sys_seq_id": "SYS-V23-B2", "hf_seq_id": "HF-V23-B2",
			"amount": "4.00", "pay_status": "S",
		}); st != http.StatusBadRequest {
			t.Fatalf("early partial S expected 400, got %d", st)
		}
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V23-B2",
			"req_seq_id": "V23-DED-B2-EARLY-F", "amount": "4.00", "pay_status": "F",
		}); st != http.StatusOK {
			t.Fatalf("early F observation expected 200, got %d", st)
		}
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V23-B2",
			"req_seq_id": "V23-DED-B2-EARLY-F", "amount": "4.00", "pay_status": "S",
		}); st != http.StatusBadRequest {
			t.Fatalf("flipping early F seq to S expected 400, got %d", st)
		}
		b2Early := queryBill("V23-QB2-EARLY", "V23-B2")
		if stringValue(b2Early["status"]) != "WAIT_RELEASE" || stringValue(b2Early["charge_amt"]) != "0.00" {
			t.Fatalf("early phase mutated V23-B2: %+v", b2Early)
		}

		// On release date but unreleased -> still 400; after actual release -> same seq 4.00 + replay -> 1 business event, 2 identical signed deliveries
		app.advanceClock(30 * 24 * time.Hour)
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V23-B2",
			"req_seq_id": "V23-DED-B2", "sys_seq_id": "SYS-V23-B2", "hf_seq_id": "HF-V23-B2",
			"amount": "4.00", "pay_status": "S",
		}); st != http.StatusBadRequest {
			t.Fatalf("unreleased on release date expected 400, got %d", st)
		}
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "V23-B2"}); st != http.StatusOK {
			t.Fatalf("actual BillRelease status=%d", st)
		}
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V23-B2",
			"req_seq_id": "V23-DED-B2", "sys_seq_id": "SYS-V23-B2", "hf_seq_id": "HF-V23-B2",
			"amount": "4.00", "pay_status": "S",
		}); st != http.StatusOK {
			t.Fatalf("post-release retry status=%d", st)
		}
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V23-B2",
			"req_seq_id": "V23-DED-B2", "sys_seq_id": "SYS-V23-B2", "hf_seq_id": "HF-V23-B2",
			"amount": "4.00", "pay_status": "S", "duplicate": true,
		}); st != http.StatusOK {
			t.Fatalf("post-release replay status=%d", st)
		}
		b2Part := queryBill("V23-QB2-PART", "V23-B2")
		if stringValue(b2Part["status"]) != "PORTION_CHARGE" || stringValue(b2Part["charge_amt"]) != "4.00" || stringValue(b2Part["wait_charge_amt"]) != "6.00" {
			t.Fatalf("V23-B2 mismatch: %+v", b2Part)
		}
		app.mu.Lock()
		bizEvents := 0
		for _, ev := range app.events {
			if ev.Type == "subscription.deduction" && stringValue(ev.Details["req_seq_id"]) == "V23-DED-B2" {
				bizEvents++
			}
		}
		app.mu.Unlock()
		if bizEvents != 1 {
			t.Fatalf("expected 1 subscription.deduction business event for V23-DED-B2, got %d", bizEvents)
		}
		mu.Lock()
		var delivs []string
		for _, rec := range pushed {
			if stringValue(rec.data["msg_type"]) == subNotifyMsgDeduction && stringValue(rec.data["req_seq_id"]) == "V23-DED-B2" {
				delivs = append(delivs, rec.sha)
			}
		}
		mu.Unlock()
		if len(delivs) != 2 || delivs[0] != delivs[1] {
			t.Fatalf("expected 2 identical signed deliveries for V23-DED-B2, got %+v", delivs)
		}

		// Due-date control on V23-B3 + explicit D08 2-period observation
		app.advanceClock(36 * 24 * time.Hour)
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{"msg_type": "BillRelease", "bill_no": "V23-B3"}); st != http.StatusOK {
			t.Fatalf("V23-B3 BillRelease status=%d", st)
		}
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/deliver", map[string]any{
			"msg_type": "AutomaticDeduction", "bill_no": "V23-B3",
			"req_seq_id": "V23-DED-B3", "amount": "10.00", "pay_status": "S",
		}); st != http.StatusOK {
			t.Fatalf("V23-B3 due-date deduction status=%d", st)
		}
		b3Paid := queryBill("V23-QB3", "V23-B3")
		if stringValue(b3Paid["status"]) != "ALREADY_CHARGE" || stringValue(b3Paid["charge_amt"]) != "10.00" {
			t.Fatalf("V23-B3 mismatch: %+v", b3Paid)
		}
		openSub("V23-D08-OPEN", "V23-MP-D08", "V23-D08-B1;V23-D08-B2", "Y")
		if st, _ := postAdminJSON(t, app, ctrl, "/__admin/subscription/bind", map[string]any{"multi_period_no": "V23-MP-D08"}); st != http.StatusOK {
			t.Fatalf("D08 bind status=%d", st)
		}
		if stringValue(queryBill("V23-QD08-1", "V23-D08-B1")["status"]) != "ALREADY_CHARGE" ||
			stringValue(queryBill("V23-QD08-2", "V23-D08-B2")["status"]) != "WAIT_RELEASE" {
			t.Fatalf("D08 should only deduct first period")
		}
		app.mu.Lock()
		d08Markers := 0
		for _, ev := range app.events {
			if stringValue(ev.Details["first_force_sms_unconfirmed_boundary"]) == "D08_simulated_without_sms" {
				d08Markers++
			}
		}
		app.mu.Unlock()
		if d08Markers == 0 {
			t.Fatalf("missing D08_simulated_without_sms event marker")
		}
	})

	// R23-05: H5 missing h5_info -> same-seq fix -> APP/H5 isolation + neighbor type=1 / type=3 controls
	t.Run("R23_05_douyin_h5_correction_and_neighbors", func(t *testing.T) {
		app := newTestApp(t)
		gw := app.gatewayHandler()
		ctrl := app.controlHandler()
		day := "20261119"
		merchantA := "6666000100000001"
		merchantB := "6666000100000002"
		seq := "V23-DY-FIX-ISO"

		badH5 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": merchantB,
			"pre_order_type": "4", "trans_amt": "1.20", "goods_desc": "bad h5",
			"dy_data": `{"sub_appid":"DY-H5","busi_scene":"H5","scene_info":{"payer_client_ip":"::1"}}`,
		})
		assertDataCode(t, app, badH5, "LS200009")
		assertDataCode(t, app, postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-BAD-H5", "huifu_id": merchantB, "org_req_date": day, "org_req_seq_id": seq,
		}), "LS000004")

		okH5 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": merchantB,
			"pre_order_type": "4", "trans_amt": "1.20", "goods_desc": "fixed h5",
			"dy_data": `{"sub_appid":"DY-H5","busi_scene":"H5","scene_info":{"payer_client_ip":"::1"},"h5_info":{"type":"Wap"}}`,
		})
		okAPP := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": seq, "huifu_id": merchantA,
			"pre_order_type": "4", "trans_amt": "1.20", "goods_desc": "app",
			"dy_data": `{"sub_appid":"DY-APP","busi_scene":"APP","scene_info":{"payer_client_ip":"127.0.0.1"}}`,
		})
		assertDataCode(t, app, okH5, "00000000")
		assertDataCode(t, app, okAPP, "00000000")
		postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(okH5.Data["pre_order_id"])})
		postControlJSON(t, app, ctrl, "/__merchant/hosting/confirm", map[string]any{"pre_order_id": stringValue(okAPP.Data["pre_order_id"])})
		qH5 := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-H5", "huifu_id": merchantB, "org_req_date": day, "org_req_seq_id": seq,
		})
		qAPP := postGateway(t, app, gw, "/v2/trade/hosting/payment/queryorderinfo", map[string]any{
			"req_date": day, "req_seq_id": "Q-APP", "huifu_id": merchantA, "org_req_date": day, "org_req_seq_id": seq,
		})
		if stringValue(qH5.Data["pay_type"]) != "Y_H5" || stringValue(qAPP.Data["pay_type"]) != "Y_APP" {
			t.Fatalf("pay_type mismatch: H5=%s APP=%s", qH5.Data["pay_type"], qAPP.Data["pay_type"])
		}

		// Neighbor type=1 (single trans_type) and type=3 (need_scheme=N)
		t1 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": "V23-NB-T1", "huifu_id": merchantA,
			"pre_order_type": "1", "trans_amt": "0.10", "goods_desc": "t1", "trans_type": "A_NATIVE",
			"hosting_data": `{"project_title":"T1","project_id":"P1","request_type":"M"}`,
		})
		assertDataCode(t, app, t1, "00000000")
		if !strings.Contains(stringValue(t1.Data["jump_url"]), "/__merchant/hosting/callback") {
			t.Fatalf("type=1 jump_url unexpected: %q", t1.Data["jump_url"])
		}
		t3 := postGateway(t, app, gw, "/v2/trade/hosting/payment/preorder", map[string]any{
			"req_date": day, "req_seq_id": "V23-NB-T3", "huifu_id": merchantA,
			"pre_order_type": "3", "trans_amt": "0.10", "goods_desc": "t3",
			"miniapp_data": `{"need_scheme":"N"}`,
		})
		assertDataCode(t, app, t3, "00000000")
		miniResp, err := parseJSONStringObject(stringValue(t3.Data["miniapp_data"]))
		if err != nil || stringValue(miniResp["scheme_code"]) != "" {
			t.Fatalf("type=3 need_scheme=N expected empty scheme_code: %+v", t3.Data["miniapp_data"])
		}
	})
}

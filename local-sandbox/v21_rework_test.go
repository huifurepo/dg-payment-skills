package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type testXLSXWorkbook struct {
	Sheets []struct {
		Name    string `xml:"name,attr"`
		SheetID string `xml:"sheetId,attr"`
	} `xml:"sheets>sheet"`
}

type testXLSXWorksheet struct {
	Dimension struct {
		Ref string `xml:"ref,attr"`
	} `xml:"dimension"`
	Rows []struct {
		R     int `xml:"r,attr"`
		Cells []struct {
			Ref    string `xml:"r,attr"`
			Type   string `xml:"t,attr"`
			Inline string `xml:"is>t"`
		} `xml:"c"`
	} `xml:"sheetData>row"`
}

func parseTestXLSX(t *testing.T, xlsxBytes []byte) (string, [][]string) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(xlsxBytes), int64(len(xlsxBytes)))
	if err != nil {
		t.Fatalf("xlsx is not a valid zip archive: %v", err)
	}
	parts := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open xlsx entry %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read xlsx entry %s: %v", f.Name, err)
		}
		parts[f.Name] = data
	}
	for _, req := range []string{
		"[Content_Types].xml",
		"_rels/.rels",
		"xl/workbook.xml",
		"xl/_rels/workbook.xml.rels",
		"xl/styles.xml",
		"xl/worksheets/sheet1.xml",
	} {
		if len(parts[req]) == 0 {
			t.Fatalf("xlsx missing required OOXML part %s", req)
		}
	}
	var wb testXLSXWorkbook
	if err := xml.Unmarshal(parts["xl/workbook.xml"], &wb); err != nil {
		t.Fatalf("parse xl/workbook.xml: %v", err)
	}
	if len(wb.Sheets) != 1 || wb.Sheets[0].Name == "" {
		t.Fatalf("unexpected workbook sheets: %+v", wb.Sheets)
	}
	var ws testXLSXWorksheet
	if err := xml.Unmarshal(parts["xl/worksheets/sheet1.xml"], &ws); err != nil {
		t.Fatalf("parse xl/worksheets/sheet1.xml: %v", err)
	}
	rows := make([][]string, 0, len(ws.Rows))
	for _, row := range ws.Rows {
		vals := make([]string, 0, len(row.Cells))
		for _, c := range row.Cells {
			vals = append(vals, c.Inline)
		}
		rows = append(rows, vals)
	}
	return wb.Sheets[0].Name, rows
}

func TestV21_1_SettleFundBillRealXLSXAndControls(t *testing.T) {
	app := newTestApp(t)
	srv := httptest.NewServer(app.controlHandler())
	defer srv.Close()
	app.controlBaseURL = srv.URL
	gw := app.gatewayHandler()

	merchantA := "6666000100000001"
	merchantB := "6666000100000002"
	day := "20261119"
	dayPrev := "20261118"

	download := func(url string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		blob, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		return resp, blob
	}

	// 1. Default 1.6.0 SETTLE_FUND_BILL -> ZIP containing real OOXML <date>_<huifu_id>_settlefund.xlsx
	q1 := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V21-SF-1", "huifu_id": merchantA, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	})
	assertDataCode(t, app, q1, "00000000")
	t1, _ := firstMapElement(q1.Data["task_details"])
	if stringValue(t1["task_stat"]) != "FP" {
		t.Fatalf("SETTLE_FUND_BILL #1 expected FP, got %+v", t1)
	}
	if _, hasFiles := q1.Data["file_details"]; hasFiles {
		t.Fatalf("SETTLE_FUND_BILL #1 must not include file_details")
	}

	q2 := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V21-SF-2", "huifu_id": merchantA, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	})
	assertDataCode(t, app, q2, "00000000")
	t2, _ := firstMapElement(q2.Data["task_details"])
	f2, _ := firstMapElement(q2.Data["file_details"])
	wantZip := fmt.Sprintf("%s_%s_SETTLE_FUND_BILL.zip", day, merchantA)
	wantMember := fmt.Sprintf("%s_%s_settlefund.xlsx", day, merchantA)
	if stringValue(t2["task_stat"]) != "S" ||
		stringValue(t1["file_id"]) != stringValue(t2["file_id"]) ||
		stringValue(t2["file_id"]) != stringValue(f2["file_id"]) ||
		stringValue(t2["file_name"]) != wantZip ||
		stringValue(f2["file_name"]) != wantZip ||
		stringValue(t2["data_date"]) != dayPrev ||
		fmt.Sprintf("%v", f2["record_count"]) != "1" {
		t.Fatalf("SETTLE_FUND_BILL metadata mismatch: t1=%+v t2=%+v f2=%+v", t1, t2, f2)
	}

	dl1, blob1 := download(stringValue(f2["download_url"]))
	dl2, blob2 := download(stringValue(f2["download_url"]))
	if dl1.StatusCode != http.StatusOK || dl2.StatusCode != http.StatusOK ||
		!strings.HasPrefix(dl1.Header.Get("Content-Type"), "application/zip") ||
		!strings.Contains(dl1.Header.Get("Content-Disposition"), wantZip) ||
		!bytes.Equal(blob1, blob2) {
		t.Fatalf("SETTLE_FUND_BILL download mismatch: status=%d/%d ct=%q cd=%q equal=%v",
			dl1.StatusCode, dl2.StatusCode, dl1.Header.Get("Content-Type"), dl1.Header.Get("Content-Disposition"), bytes.Equal(blob1, blob2))
	}
	zr, err := zip.NewReader(bytes.NewReader(blob1), int64(len(blob1)))
	if err != nil || len(zr.File) != 1 || zr.File[0].Name != wantMember {
		t.Fatalf("SETTLE_FUND_BILL zip members invalid: err=%v count=%d want=%s", err, len(zr.File), wantMember)
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	xlsxBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatal(err)
	}
	sheetName, rows := parseTestXLSX(t, xlsxBytes)
	if sheetName != "settlefund" || len(rows) != 2 {
		t.Fatalf("SETTLE_FUND_BILL workbook unexpected sheet=%q rows=%+v", sheetName, rows)
	}
	wantHeader := []string{"huifu_id", "file_date", "bill_type", "synthetic", "total_count", "total_amount"}
	wantRow := []string{merchantA, day, "SETTLE_FUND_BILL", "true", "1", "0.01"}
	if strings.Join(rows[0], "|") != strings.Join(wantHeader, "|") || strings.Join(rows[1], "|") != strings.Join(wantRow, "|") {
		t.Fatalf("SETTLE_FUND_BILL workbook cells mismatch: got=%+v", rows)
	}

	// 2. SETTLE_FUND_BILL RECON_EMPTY -> record_count=0, valid XLSX with header row only
	for i := 1; i <= 2; i++ {
		q := postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": fmt.Sprintf("V21-SF-EMP-%d", i),
			"huifu_id": merchantA, "file_date": "20261117", "bill_type": "SETTLE_FUND_BILL",
		}, map[string]string{"jpt-x-sandbox-scenario": "RECON_EMPTY"})
		assertDataCode(t, app, q, "00000000")
		if i == 2 {
			fEmp, _ := firstMapElement(q.Data["file_details"])
			if fmt.Sprintf("%v", fEmp["record_count"]) != "0" {
				t.Fatalf("SETTLE_FUND_BILL RECON_EMPTY expected record_count=0, got %+v", fEmp)
			}
			dlEmp, empBlob := download(stringValue(fEmp["download_url"]))
			if dlEmp.StatusCode != http.StatusOK || !strings.HasPrefix(dlEmp.Header.Get("Content-Type"), "application/zip") {
				t.Fatalf("SETTLE_FUND_BILL RECON_EMPTY download status=%d ct=%q", dlEmp.StatusCode, dlEmp.Header.Get("Content-Type"))
			}
			ezr, err := zip.NewReader(bytes.NewReader(empBlob), int64(len(empBlob)))
			if err != nil || len(ezr.File) != 1 || ezr.File[0].Name != "20261117_"+merchantA+"_settlefund.xlsx" {
				t.Fatalf("SETTLE_FUND_BILL RECON_EMPTY zip invalid: err=%v entries=%d", err, len(ezr.File))
			}
			erc, err := ezr.File[0].Open()
			if err != nil {
				t.Fatal(err)
			}
			empXLSX, _ := io.ReadAll(erc)
			_ = erc.Close()
			empSheet, empRows := parseTestXLSX(t, empXLSX)
			if empSheet != "settlefund" || len(empRows) != 1 || strings.Join(empRows[0], "|") != strings.Join(wantHeader, "|") {
				t.Fatalf("SETTLE_FUND_BILL RECON_EMPTY expected header-only sheet, got sheet=%q rows=%+v", empSheet, empRows)
			}
		}
	}

	// 3. Merchant & date isolation for SETTLE_FUND_BILL
	postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V21-SF-B1", "huifu_id": merchantB, "file_date": dayPrev, "bill_type": "SETTLE_FUND_BILL",
	})
	qB := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V21-SF-B2", "huifu_id": merchantB, "file_date": dayPrev, "bill_type": "SETTLE_FUND_BILL",
	})
	fB, _ := firstMapElement(qB.Data["file_details"])
	if stringValue(fB["file_id"]) == stringValue(f2["file_id"]) {
		t.Fatalf("merchant/date isolation broken: same file_id %s", fB["file_id"])
	}
	_, bBlob := download(stringValue(fB["download_url"]))
	bzr, err := zip.NewReader(bytes.NewReader(bBlob), int64(len(bBlob)))
	if err != nil || len(bzr.File) != 1 || bzr.File[0].Name != dayPrev+"_"+merchantB+"_settlefund.xlsx" {
		t.Fatalf("merchantB SETTLE_FUND_BILL zip invalid: err=%v", err)
	}
	brc, _ := bzr.File[0].Open()
	bXLSX, _ := io.ReadAll(brc)
	_ = brc.Close()
	_, bRows := parseTestXLSX(t, bXLSX)
	if len(bRows) != 2 || bRows[1][0] != merchantB || bRows[1][1] != dayPrev || bRows[1][2] != "SETTLE_FUND_BILL" {
		t.Fatalf("merchantB SETTLE_FUND_BILL cells mismatch: %+v", bRows)
	}

	// 4. Abnormal HTTP statuses on SETTLE_FUND_BILL: RECON_FAILED (409), RECON_EXPIRED (410), RECON_FORBIDDEN (403), missing (404)
	for _, sc := range []struct {
		scenario   string
		fileDate   string
		wantStat   string
		wantStatus int
		hasFile    bool
	}{
		{"RECON_FAILED", "20261114", "F", http.StatusConflict, false},
		{"RECON_EXPIRED", "20261115", "S", http.StatusGone, true},
		{"RECON_FORBIDDEN", "20261116", "S", http.StatusForbidden, true},
	} {
		postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": "V21-SF-ERR1-" + sc.scenario,
			"huifu_id": merchantA, "file_date": sc.fileDate, "bill_type": "SETTLE_FUND_BILL",
		}, map[string]string{"jpt-x-sandbox-scenario": sc.scenario})
		qErr := postGatewayWithHeaders(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": "V21-SF-ERR2-" + sc.scenario,
			"huifu_id": merchantA, "file_date": sc.fileDate, "bill_type": "SETTLE_FUND_BILL",
		}, map[string]string{"jpt-x-sandbox-scenario": sc.scenario})
		tErr, _ := firstMapElement(qErr.Data["task_details"])
		if stringValue(tErr["task_stat"]) != sc.wantStat {
			t.Fatalf("%s task_stat=%q want %q", sc.scenario, tErr["task_stat"], sc.wantStat)
		}
		_, hasFiles := qErr.Data["file_details"]
		if hasFiles != sc.hasFile {
			t.Fatalf("%s file_details presence=%v want %v", sc.scenario, hasFiles, sc.hasFile)
		}
		dlURL := srv.URL + "/__download/reconciliation/" + stringValue(tErr["file_id"])
		dlResp, _ := download(dlURL)
		if dlResp.StatusCode != sc.wantStatus {
			t.Fatalf("%s download HTTP status=%d want %d", sc.scenario, dlResp.StatusCode, sc.wantStatus)
		}
	}
	missResp, _ := download(srv.URL + "/__download/reconciliation/RC-DOES-NOT-EXIST")
	if missResp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing file_id expected 404, got %d", missResp.StatusCode)
	}

	// 5. Positive CSV controls (TRADE_BILL, SETTLE_BILL, MERGE_BILL) stay ZIP-with-CSV
	for _, ctrl := range []struct {
		billType string
		wantCSV  string
	}{
		{"TRADE_BILL", day + "_" + merchantA + "_order_1.csv"},
		{"SETTLE_BILL", day + "_" + merchantA + "_settle_1.csv"},
		{"MERGE_BILL", day + "_" + merchantA + "_merge_1.csv"},
	} {
		postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": "V21-CTRL1-" + ctrl.billType, "huifu_id": merchantA, "file_date": day, "bill_type": ctrl.billType,
		})
		qc := postGateway(t, app, gw, "/v2/trade/check/filequery", map[string]any{
			"req_date": day, "req_seq_id": "V21-CTRL2-" + ctrl.billType, "huifu_id": merchantA, "file_date": day, "bill_type": ctrl.billType,
		})
		fc, _ := firstMapElement(qc.Data["file_details"])
		_, cBlob := download(stringValue(fc["download_url"]))
		czr, err := zip.NewReader(bytes.NewReader(cBlob), int64(len(cBlob)))
		if err != nil || len(czr.File) != 1 || czr.File[0].Name != ctrl.wantCSV {
			t.Fatalf("%s control zip invalid: err=%v", ctrl.billType, err)
		}
		crc, _ := czr.File[0].Open()
		csvBytes, _ := io.ReadAll(crc)
		_ = crc.Close()
		lines := strings.Split(strings.TrimSpace(string(csvBytes)), "\n")
		if len(lines) != 2 || !strings.Contains(lines[1], ctrl.billType) {
			t.Fatalf("%s control CSV mismatch: %q", ctrl.billType, string(csvBytes))
		}
	}

	// 6. Explicit --legacy-r4-compat on SETTLE_FUND_BILL retains historical raw CSV download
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
		"req_date": day, "req_seq_id": "V21-R4-SF-1", "huifu_id": merchantA, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	})
	r4Q2 := postGateway(t, r4App, r4GW, "/v2/trade/check/filequery", map[string]any{
		"req_date": day, "req_seq_id": "V21-R4-SF-2", "huifu_id": merchantA, "file_date": day, "bill_type": "SETTLE_FUND_BILL",
	})
	r4F, _ := firstMapElement(r4Q2.Data["file_details"])
	if !strings.HasSuffix(stringValue(r4F["file_name"]), ".csv") {
		t.Fatalf("r4 SETTLE_FUND_BILL file_name expected .csv, got %+v", r4F)
	}
	r4Resp, r4Blob := download(stringValue(r4F["download_url"]))
	if r4Resp.StatusCode != http.StatusOK || !strings.HasPrefix(r4Resp.Header.Get("Content-Type"), "text/csv") ||
		!strings.Contains(string(r4Blob), "SETTLE_FUND_BILL") {
		t.Fatalf("r4 SETTLE_FUND_BILL expected raw CSV: status=%d ct=%q body=%q",
			r4Resp.StatusCode, r4Resp.Header.Get("Content-Type"), string(r4Blob))
	}
}

func TestV21_2_KACAuthTokenOwnershipExpiryAndBoundaries(t *testing.T) {
	newClockedFixture := func(t *testing.T) (*App, http.Handler, time.Time, func(reqSeq, reqDate, contract, bill, person, authToken string) kacTestResponse) {
		t.Helper()
		app := newTestApp(t)
		baseTime := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
		app.mu.Lock()
		app.nowFn = func() time.Time { return baseTime }
		app.mu.Unlock()
		gw := app.gatewayHandler()
		openFn := func(reqSeq, reqDate, contract, bill, person, authToken string) kacTestResponse {
			data := map[string]any{
				"req_seq_id":       reqSeq,
				"req_date":         reqDate,
				"project_no":       "PJ_V21",
				"template_id":      "TPL_V21",
				"multi_period_no":  contract,
				"bill_nos":         bill,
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
		return app, gw, baseTime, openFn
	}

	t.Run("Valid7199sAndCrossDayReuse", func(t *testing.T) {
		app, gw, t0, openFn := newClockedFixture(t)
		r1 := openFn("V21-7199-1", "20261118", "V21-MP-7199-1", "V21-BL-7199-1", "1", "")
		if stringValue(r1.Data["resp_code"]) != "00000000" {
			t.Fatalf("initial open failed: %+v", r1.Data)
		}
		u1 := stringValue(r1.Data["user_no"])
		tok1 := stringValue(r1.Data["auth_token"])
		if u1 == "" || tok1 == "" || len(u1) > 20 || len(tok1) > 32 {
			t.Fatalf("invalid initial user/token lengths")
		}

		// Advance 7199s (still valid: 1s before 2h expiry) and reuse across req_date
		app.advanceClock(7199 * time.Second)
		r2 := openFn("V21-7199-2", "20261119", "V21-MP-7199-2", "V21-BL-7199-2", "1", tok1)
		if stringValue(r2.Data["resp_code"]) != "00000000" ||
			stringValue(r2.Data["user_no"]) != u1 ||
			stringValue(r2.Data["auth_token"]) != tok1 {
			t.Fatalf("7199s cross-day valid reuse failed: got user_match=%v tok_match=%v",
				stringValue(r2.Data["user_no"]) == u1, stringValue(r2.Data["auth_token"]) == tok1)
		}

		app.mu.Lock()
		tokCount := len(app.subAuthTokens)
		entry := app.subAuthTokens[tok1]
		subCount := len(app.subscriptions)
		billCount := len(app.subBills)
		app.mu.Unlock()
		if tokCount != 1 || entry.UserNo != u1 || !entry.ExpiresAt.Equal(t0.Add(7199*time.Second+2*time.Hour)) || subCount != 2 || billCount != 2 {
			t.Fatalf("valid reuse state mismatch: tokCount=%d userMatch=%v subCount=%d billCount=%d", tokCount, entry.UserNo == u1, subCount, billCount)
		}
		q2 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
			"req_seq_id": "V21-Q-7199-2", "req_date": "20261119", "multi_period_no": "V21-MP-7199-2",
		}, nil, false)
		if stringValue(q2.Data["user_no"]) != u1 {
			t.Fatalf("multiperiod/query user_no mismatch on valid reuse")
		}
	})

	t.Run("Exact7200sBoundaryRotatesTokenAndPreservesOldOwnership", func(t *testing.T) {
		app, gw, t0, openFn := newClockedFixture(t)
		r1 := openFn("V21-7200-1", "20261119", "V21-MP-7200-1", "V21-BL-7200-1", "1", "")
		u1 := stringValue(r1.Data["user_no"])
		tok1 := stringValue(r1.Data["auth_token"])
		origExp := t0.Add(2 * time.Hour)

		// Advance exact 7200s on a fresh fixture (no prior valid reuse to refresh expiry)
		app.advanceClock(7200 * time.Second)
		r2 := openFn("V21-7200-2", "20261119", "V21-MP-7200-2", "V21-BL-7200-2", "2", tok1)
		if stringValue(r2.Data["resp_code"]) != "00000000" {
			t.Fatalf("7200s open failed: %+v", r2.Data)
		}
		u2 := stringValue(r2.Data["user_no"])
		tok2 := stringValue(r2.Data["auth_token"])
		if u2 == "" || u2 == u1 || tok2 == "" || tok2 == tok1 || len(tok2) > 32 {
			t.Fatalf("7200s boundary must allocate fresh distinct user and token: sameUser=%v sameTok=%v", u2 == u1, tok2 == tok1)
		}

		app.mu.Lock()
		oldEntry, oldOK := app.subAuthTokens[tok1]
		newEntry, newOK := app.subAuthTokens[tok2]
		tokCount := len(app.subAuthTokens)
		app.mu.Unlock()
		if !oldOK || oldEntry.UserNo != u1 || !oldEntry.ExpiresAt.Equal(origExp) {
			t.Fatalf("expired token original ownership or expiry mutated: exists=%v sameOwner=%v sameExp=%v",
				oldOK, oldEntry.UserNo == u1, oldEntry.ExpiresAt.Equal(origExp))
		}
		if !newOK || newEntry.UserNo != u2 || !newEntry.ExpiresAt.Equal(t0.Add(4*time.Hour)) || tokCount != 2 {
			t.Fatalf("new token mapping invalid: exists=%v sameOwner=%v tokCount=%d", newOK, newEntry.UserNo == u2, tokCount)
		}

		// Calling again with the SAME expired tok1 must NOT reuse u2 and must keep tok1 expired under u1
		r3 := openFn("V21-7200-3", "20261119", "V21-MP-7200-3", "V21-BL-7200-3", "3", tok1)
		u3 := stringValue(r3.Data["user_no"])
		tok3 := stringValue(r3.Data["auth_token"])
		if u3 == "" || u3 == u1 || u3 == u2 || tok3 == "" || tok3 == tok1 || tok3 == tok2 {
			t.Fatalf("repeat call with expired token must still allocate independent user/token")
		}

		// Calling with valid new tok2 reuses u2
		r2Reuse := openFn("V21-7200-4", "20261119", "V21-MP-7200-4", "V21-BL-7200-4", "2", tok2)
		if stringValue(r2Reuse.Data["user_no"]) != u2 || stringValue(r2Reuse.Data["auth_token"]) != tok2 {
			t.Fatalf("valid newly issued token did not reuse new user")
		}

		// Original contract and bill retain original user_no
		q1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/multiperiod/query", map[string]any{
			"req_seq_id": "V21-Q-7200-1", "req_date": "20261119", "multi_period_no": "V21-MP-7200-1",
		}, nil, false)
		b1 := postGatewayKAC(t, app, gw, "/kac-institutepay-ser/api/bill/query", map[string]any{
			"req_seq_id": "V21-B-7200-1", "req_date": "20261119", "bill_no": "V21-BL-7200-1",
		}, nil, false)
		if stringValue(q1.Data["user_no"]) != u1 || stringValue(b1.Data["user_no"]) != u1 {
			t.Fatalf("original contract/bill ownership altered")
		}
		app.mu.Lock()
		finalOld := app.subAuthTokens[tok1]
		finalCount := len(app.subAuthTokens)
		app.mu.Unlock()
		if finalOld.UserNo != u1 || !finalOld.ExpiresAt.Equal(origExp) || finalCount != 3 {
			t.Fatalf("final expired token check failed: sameOwner=%v sameExp=%v count=%d",
				finalOld.UserNo == u1, finalOld.ExpiresAt.Equal(origExp), finalCount)
		}
	})

	t.Run("Over7200sAndIdempotentReplayDoesNotMintOrReactivate", func(t *testing.T) {
		app, _, t0, openFn := newClockedFixture(t)
		r1 := openFn("V21-OVER-1", "20261118", "V21-MP-OVER-1", "V21-BL-OVER-1", "1", "")
		u1 := stringValue(r1.Data["user_no"])
		tok1 := stringValue(r1.Data["auth_token"])
		origExp1 := t0.Add(2 * time.Hour)

		// Advance > 7200s
		app.advanceClock(7201 * time.Second)

		// Idempotent replay of original open after expiry: exact cached response, no new token, no reactivation
		r1Replay := openFn("V21-OVER-1", "20261118", "V21-MP-OVER-1", "V21-BL-OVER-1", "1", "")
		if stringValue(r1Replay.Data["user_no"]) != u1 || stringValue(r1Replay.Data["auth_token"]) != tok1 {
			t.Fatalf("idempotent replay of expired original open mismatch")
		}
		app.mu.Lock()
		if len(app.subAuthTokens) != 1 || app.subAuthTokenSeq != 1 || !app.subAuthTokens[tok1].ExpiresAt.Equal(origExp1) || app.subAuthTokens[tok1].UserNo != u1 {
			app.mu.Unlock()
			t.Fatalf("replay of expired original open minted extra token or reactivated old token")
		}
		app.mu.Unlock()

		// Cross-day open with expired tok1 -> fresh u2/tok2, tok1 untouched
		r2 := openFn("V21-OVER-1", "20261119", "V21-MP-OVER-2", "V21-BL-OVER-2", "2", tok1)
		u2 := stringValue(r2.Data["user_no"])
		tok2 := stringValue(r2.Data["auth_token"])
		if u2 == u1 || tok2 == tok1 {
			t.Fatalf("over-7200s open reused old user or token")
		}
		exp2 := t0.Add(7201*time.Second + 2*time.Hour)

		// Replay r2 immediately and again after another 3 hours (tok2 also expired): must not mint or reactivate
		r2ReplayNow := openFn("V21-OVER-1", "20261119", "V21-MP-OVER-2", "V21-BL-OVER-2", "2", tok1)
		app.advanceClock(3 * time.Hour)
		r2ReplayLater := openFn("V21-OVER-1", "20261119", "V21-MP-OVER-2", "V21-BL-OVER-2", "2", tok1)
		if stringValue(r2ReplayNow.Data["user_no"]) != u2 || stringValue(r2ReplayNow.Data["auth_token"]) != tok2 ||
			stringValue(r2ReplayLater.Data["user_no"]) != u2 || stringValue(r2ReplayLater.Data["auth_token"]) != tok2 {
			t.Fatalf("idempotent replay of expired-input open changed user/token")
		}

		// Idempotency conflict if same date+seq changes auth_token
		r2Conflict := openFn("V21-OVER-1", "20261119", "V21-MP-OVER-2", "V21-BL-OVER-2", "2", "")
		if stringValue(r2Conflict.Data["resp_code"]) != "22000004" {
			t.Fatalf("expected 22000004 conflict when auth_token differs on same date+seq, got %+v", r2Conflict.Data)
		}

		app.mu.Lock()
		tokCount := len(app.subAuthTokens)
		tokSeq := app.subAuthTokenSeq
		subCount := len(app.subscriptions)
		billCount := len(app.subBills)
		e1 := app.subAuthTokens[tok1]
		e2 := app.subAuthTokens[tok2]
		app.mu.Unlock()
		if tokCount != 2 || tokSeq != 2 || subCount != 2 || billCount != 2 ||
			e1.UserNo != u1 || !e1.ExpiresAt.Equal(origExp1) ||
			e2.UserNo != u2 || !e2.ExpiresAt.Equal(exp2) {
			t.Fatalf("post-replay state mismatch: tokCount=%d tokSeq=%d subCount=%d billCount=%d", tokCount, tokSeq, subCount, billCount)
		}
	})

	t.Run("UnissuedInputNotPromotedAndHelperExcludeBoundary", func(t *testing.T) {
		app, _, t0, openFn := newClockedFixture(t)

		// Direct helper boundary: excluding the exact next deterministic candidate forces skipping it
		app.mu.Lock()
		nextSeq := app.subAuthTokenSeq + 1
		predicted := "AT" + shortHash(fmt.Sprintf("tok|%s|%d|%d", "U_BOUNDARY", nextSeq, t0.UnixNano()))
		got := app.nextUniqueSubAuthTokenLocked("U_BOUNDARY", predicted)
		app.mu.Unlock()
		if got == "" || got == predicted || len(got) > 32 {
			t.Fatalf("nextUniqueSubAuthTokenLocked failed exclude boundary: gotSame=%v len=%d", got == predicted, len(got))
		}

		clientSupplied := "UNISSUED-CLIENT-INPUT-TOK"
		r1 := openFn("V21-UNISS-1", "20261119", "V21-MP-UNISS-1", "V21-BL-UNISS-1", "1", clientSupplied)
		u1 := stringValue(r1.Data["user_no"])
		tok1 := stringValue(r1.Data["auth_token"])
		if u1 == "" || tok1 == "" || tok1 == clientSupplied {
			t.Fatalf("unissued input became server token")
		}
		app.mu.Lock()
		_, promoted := app.subAuthTokens[clientSupplied]
		countAfter1 := len(app.subAuthTokens)
		app.mu.Unlock()
		if promoted || countAfter1 != 1 {
			t.Fatalf("unissued client token must not enter subAuthTokens: promoted=%v count=%d", promoted, countAfter1)
		}

		// Second call with the same unissued string must still open a distinct new user and distinct new token
		r2 := openFn("V21-UNISS-2", "20261119", "V21-MP-UNISS-2", "V21-BL-UNISS-2", "2", clientSupplied)
		u2 := stringValue(r2.Data["user_no"])
		tok2 := stringValue(r2.Data["auth_token"])
		if u2 == u1 || tok2 == tok1 || tok2 == clientSupplied {
			t.Fatalf("repeated unissued input reused user or echoed input")
		}
		app.mu.Lock()
		_, promoted2 := app.subAuthTokens[clientSupplied]
		countAfter2 := len(app.subAuthTokens)
		app.mu.Unlock()
		if promoted2 || countAfter2 != 2 {
			t.Fatalf("unissued client token promoted on second call: promoted=%v count=%d", promoted2, countAfter2)
		}
	})

	t.Run("ConcurrentExpiredAndReplayConsistency", func(t *testing.T) {
		app, _, t0, openFn := newClockedFixture(t)
		r0 := openFn("V21-CONC-0", "20261118", "V21-MP-CONC-0", "V21-BL-CONC-0", "0", "")
		u0 := stringValue(r0.Data["user_no"])
		tok0 := stringValue(r0.Data["auth_token"])
		origExp0 := t0.Add(2 * time.Hour)

		app.advanceClock(7200 * time.Second)

		// 8 concurrent distinct cross-day opens with the same expired token
		const workers = 8
		var wg sync.WaitGroup
		users := make([]string, workers)
		tokens := make([]string, workers)
		errs := make([]error, workers)
		for i := 0; i < workers; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				d := fmt.Sprintf("202610%02d", 10+i)
				res := openFn("V21-CONC-EXP", d, fmt.Sprintf("V21-MP-CE-%d", i), fmt.Sprintf("V21-BL-CE-%d", i), fmt.Sprintf("%d", i), tok0)
				if stringValue(res.Data["resp_code"]) != "00000000" {
					errs[i] = fmt.Errorf("worker %d failed: %+v", i, res.Data)
					return
				}
				users[i] = stringValue(res.Data["user_no"])
				tokens[i] = stringValue(res.Data["auth_token"])
			}()
		}
		wg.Wait()
		seenUsers := map[string]bool{u0: true}
		seenTokens := map[string]bool{tok0: true}
		for i := 0; i < workers; i++ {
			if errs[i] != nil {
				t.Fatal(errs[i])
			}
			if users[i] == "" || seenUsers[users[i]] || tokens[i] == "" || seenTokens[tokens[i]] {
				t.Fatalf("concurrent expired open %d collided user or token", i)
			}
			seenUsers[users[i]] = true
			seenTokens[tokens[i]] = true
		}

		// 6 concurrent identical opens (same date + req_seq_id + expired tok0) -> exactly 1 new user & 1 new token
		const dupWorkers = 6
		dupUsers := make([]string, dupWorkers)
		dupTokens := make([]string, dupWorkers)
		dupErrs := make([]error, dupWorkers)
		for i := 0; i < dupWorkers; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				res := openFn("V21-CONC-DUP", "20261119", "V21-MP-CD", "V21-BL-CD", "9", tok0)
				if stringValue(res.Data["resp_code"]) != "00000000" {
					dupErrs[i] = fmt.Errorf("dup worker %d failed: %+v", i, res.Data)
					return
				}
				dupUsers[i] = stringValue(res.Data["user_no"])
				dupTokens[i] = stringValue(res.Data["auth_token"])
			}()
		}
		wg.Wait()
		for i := 0; i < dupWorkers; i++ {
			if dupErrs[i] != nil {
				t.Fatal(dupErrs[i])
			}
			if dupUsers[i] == "" || dupUsers[i] != dupUsers[0] || dupUsers[i] == u0 ||
				dupTokens[i] == "" || dupTokens[i] != dupTokens[0] || dupTokens[i] == tok0 {
				t.Fatalf("concurrent identical expired open diverged at worker %d", i)
			}
		}

		app.mu.Lock()
		oldEntry := app.subAuthTokens[tok0]
		tokCount := len(app.subAuthTokens)
		subCount := len(app.subscriptions)
		billCount := len(app.subBills)
		app.mu.Unlock()
		if oldEntry.UserNo != u0 || !oldEntry.ExpiresAt.Equal(origExp0) || tokCount != 1+workers+1 || subCount != 1+workers+1 || billCount != 1+workers+1 {
			t.Fatalf("concurrent final counts/ownership mismatch: sameOwner=%v sameExp=%v tokCount=%d subCount=%d billCount=%d",
				oldEntry.UserNo == u0, oldEntry.ExpiresAt.Equal(origExp0), tokCount, subCount, billCount)
		}
	})
}

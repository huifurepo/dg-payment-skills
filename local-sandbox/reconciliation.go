package main

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

var supportedBillTypes = map[string]struct{}{
	"TRADE_BILL":             {},
	"SPLIT_BILL":             {},
	"WITHDRAWAL_BILL":        {},
	"SETTLE_BILL":            {},
	"TRADE_BILL_MONTH":       {},
	"SETTLE_BILL_MONTH":      {},
	"SETTLE_USER_BILL":       {},
	"SETTLE_BILL_USER_MONTH": {},
	"SETTLE_FUND_BILL":       {},
	"MERGE_BILL":             {},
}

func (a *App) handleReconciliationFileQuery(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readGatewayEnvelope(w, r, "/v2/trade/check/filequery")
	if !ok {
		return
	}
	if missing := missingFields(env.Data, []string{"req_date", "req_seq_id", "huifu_id", "file_date"}); len(missing) > 0 {
		a.writeGatewayData(w, localError("LS000002", "missing required data: "+strings.Join(missing, ",")))
		return
	}
	if !isYYYYMMDD(stringValue(env.Data["req_date"])) || !isYYYYMMDD(stringValue(env.Data["file_date"])) {
		a.writeGatewayData(w, localError("LS200010", "req_date and file_date must use yyyyMMdd"))
		return
	}
	billType := stringValue(env.Data["bill_type"])
	if billType == "" {
		billType = "TRADE_BILL"
	}
	if _, ok := supportedBillTypes[billType]; !ok {
		a.writeGatewayData(w, localError("LS200006", "unsupported bill_type "+billType))
		return
	}
	huifuID := stringValue(env.Data["huifu_id"])
	fileDate := stringValue(env.Data["file_date"])
	key := reconciliationKey(huifuID, fileDate, billType)
	scenario := firstNonEmpty(strings.TrimSpace(r.Header.Get("jpt-x-sandbox-scenario")), strings.TrimSpace(stringValue(env.Data["sandbox_scenario"])))

	a.mu.Lock()
	file := a.reconciliations[key]
	if file != nil && file.ProductID != "" && file.ProductID != env.ProductID {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000008", "product_id does not match reconciliation task"))
		return
	}
	if file == nil {
		rowCount, downloadStatus := reconciliationScenarioOptions(scenario)
		fileName := fmt.Sprintf("%s_%s_%s.zip", fileDate, huifuID, billType)
		if a.r4BundleCompat {
			fileName = fmt.Sprintf("%s_%s_%s.csv", fileDate, huifuID, billType)
		}
		file = &ReconciliationFile{
			ID:             nextID("RC"),
			ProductID:      env.ProductID,
			HuifuID:        huifuID,
			FileDate:       fileDate,
			BillType:       billType,
			FileName:       fileName,
			TaskStat:       "FP",
			TaskStartTime:  a.currentTimeLocked().Format("20060102150405"),
			RowCount:       rowCount,
			DownloadStatus: downloadStatus,
		}
		a.reconciliations[key] = file
	}
	file.QueryCount++
	if file.QueryCount >= 2 {
		if file.DownloadStatus == "failed" {
			file.Ready = false
			file.TaskStat = "F"
			if file.TaskEndTime == "" {
				file.TaskEndTime = a.currentTimeLocked().Format("20060102150405")
			}
		} else {
			file.Ready = true
			file.TaskStat = "S"
			if file.TaskEndTime == "" {
				file.TaskEndTime = a.currentTimeLocked().Format("20060102150405")
			}
			file.DownloadURL = a.reconciliationDownloadURL(file.ID)
		}
	}
	fileCopy := *file
	a.mu.Unlock()

	a.record("reconciliation.query", r.URL.Path, fileCopy.ID, map[string]any{
		"huifu_id":    fileCopy.HuifuID,
		"file_date":   fileCopy.FileDate,
		"bill_type":   fileCopy.BillType,
		"query_count": fileCopy.QueryCount,
		"ready":       fileCopy.Ready,
	})
	a.writeGatewayData(w, reconciliationResponse(env.Data, fileCopy))
}

func (a *App) handleReconciliationDownload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	fileID := strings.TrimPrefix(r.URL.Path, "/__download/reconciliation/")
	if fileID == "" || strings.Contains(fileID, "/") {
		http.NotFound(w, r)
		return
	}
	file, ok := a.reconciliationByID(fileID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if !file.Ready {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "reconciliation_file_not_ready"})
		return
	}
	switch file.DownloadStatus {
	case "expired":
		writeJSON(w, http.StatusGone, map[string]any{"error": "reconciliation_file_expired"})
		return
	case "forbidden":
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "reconciliation_file_forbidden"})
		return
	}
	if a.r4BundleCompat || strings.HasSuffix(strings.ToLower(file.FileName), ".csv") {
		csvBytes := reconciliationCSVBytes(file)
		w.Header().Set("Content-Type", "text/csv;charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+file.FileName+`"`)
		_, _ = w.Write(csvBytes)
		return
	}
	entryName, memberBytes, err := reconciliationMemberPayload(file)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "reconciliation_member_build_failed"})
		return
	}
	zipBytes, err := reconciliationZIPBytes(file, entryName, memberBytes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "reconciliation_zip_build_failed"})
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+file.FileName+`"`)
	_, _ = w.Write(zipBytes)
}

func reconciliationMemberSlug(billType string) string {
	switch billType {
	case "TRADE_BILL", "TRADE_BILL_MONTH":
		return "order"
	case "SETTLE_BILL", "SETTLE_BILL_MONTH":
		return "settle"
	case "SPLIT_BILL":
		return "split"
	case "WITHDRAWAL_BILL":
		return "outcash"
	case "SETTLE_USER_BILL", "SETTLE_BILL_USER_MONTH":
		return "settleuser"
	case "SETTLE_FUND_BILL":
		return "settlefund"
	case "MERGE_BILL":
		return "merge"
	default:
		return strings.ToLower(billType)
	}
}

func reconciliationUsesXLSX(billType string) bool {
	return billType == "SETTLE_FUND_BILL"
}

func reconciliationModTime(file ReconciliationFile) time.Time {
	modTime, err := time.Parse("20060102", file.FileDate)
	if err != nil {
		return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return modTime.UTC()
}

func reconciliationCSVEntryName(file ReconciliationFile) string {
	return fmt.Sprintf("%s_%s_%s_1.csv", file.FileDate, file.HuifuID, reconciliationMemberSlug(file.BillType))
}

func reconciliationXLSXEntryName(file ReconciliationFile) string {
	return fmt.Sprintf("%s_%s_%s.xlsx", file.FileDate, file.HuifuID, reconciliationMemberSlug(file.BillType))
}

func reconciliationEntryName(file ReconciliationFile) string {
	if reconciliationUsesXLSX(file.BillType) {
		return reconciliationXLSXEntryName(file)
	}
	return reconciliationCSVEntryName(file)
}

func reconciliationRows(file ReconciliationFile) [][]string {
	rows := [][]string{
		{"huifu_id", "file_date", "bill_type", "synthetic", "total_count", "total_amount"},
	}
	if file.RowCount > 0 {
		rows = append(rows, []string{
			file.HuifuID,
			file.FileDate,
			file.BillType,
			"true",
			strconv.Itoa(file.RowCount),
			"0.01",
		})
	}
	return rows
}

func reconciliationCSVBytes(file ReconciliationFile) []byte {
	var buf bytes.Buffer
	for _, row := range reconciliationRows(file) {
		_, _ = fmt.Fprintf(&buf, "%s\n", strings.Join(row, ","))
	}
	return buf.Bytes()
}

func xlsxColName(idx int) string {
	var chars []byte
	for n := idx + 1; n > 0; n = (n - 1) / 26 {
		chars = append(chars, byte('A'+(n-1)%26))
	}
	for i, j := 0, len(chars)-1; i < j; i, j = i+1, j-1 {
		chars[i], chars[j] = chars[j], chars[i]
	}
	return string(chars)
}

func reconciliationWorksheetXML(rows [][]string) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	buf.WriteString("\n")
	buf.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	if len(rows) > 0 && len(rows[0]) > 0 {
		lastCol := xlsxColName(len(rows[0]) - 1)
		_, _ = fmt.Fprintf(&buf, `<dimension ref="A1:%s%d"/>`, lastCol, len(rows))
	}
	buf.WriteString(`<sheetViews><sheetView tabSelected="1" workbookViewId="0"/></sheetViews>`)
	buf.WriteString(`<sheetFormatPr defaultRowHeight="15"/>`)
	buf.WriteString(`<sheetData>`)
	for rowIdx, row := range rows {
		rowNum := rowIdx + 1
		_, _ = fmt.Fprintf(&buf, `<row r="%d">`, rowNum)
		for colIdx, val := range row {
			ref := fmt.Sprintf("%s%d", xlsxColName(colIdx), rowNum)
			_, _ = fmt.Fprintf(&buf, `<c r="%s" t="inlineStr"><is><t>`, ref)
			if err := xml.EscapeText(&buf, []byte(val)); err != nil {
				return nil, err
			}
			buf.WriteString(`</t></is></c>`)
		}
		buf.WriteString(`</row>`)
	}
	buf.WriteString(`</sheetData></worksheet>`)
	return buf.Bytes(), nil
}

func reconciliationXLSXBytes(file ReconciliationFile) ([]byte, error) {
	sheetXML, err := reconciliationWorksheetXML(reconciliationRows(file))
	if err != nil {
		return nil, err
	}
	const (
		contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>` +
			`<Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` +
			`<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>` +
			`</Types>`
		rootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>` +
			`</Relationships>`
		workbookXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">` +
			`<sheets><sheet name="settlefund" sheetId="1" r:id="rId1"/></sheets>` +
			`</workbook>`
		workbookRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>` +
			`<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles" Target="styles.xml"/>` +
			`</Relationships>`
		stylesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n" +
			`<styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">` +
			`<fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts>` +
			`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
			`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
			`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
			`<cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs>` +
			`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles>` +
			`</styleSheet>`
	)
	parts := []struct {
		name string
		data []byte
	}{
		{"[Content_Types].xml", []byte(contentTypesXML)},
		{"_rels/.rels", []byte(rootRelsXML)},
		{"xl/workbook.xml", []byte(workbookXML)},
		{"xl/_rels/workbook.xml.rels", []byte(workbookRelsXML)},
		{"xl/styles.xml", []byte(stylesXML)},
		{"xl/worksheets/sheet1.xml", sheetXML},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	modTime := reconciliationModTime(file)
	for _, part := range parts {
		entry, err := zw.CreateHeader(&zip.FileHeader{
			Name:     part.name,
			Method:   zip.Deflate,
			Modified: modTime,
		})
		if err != nil {
			_ = zw.Close()
			return nil, err
		}
		if _, err := entry.Write(part.data); err != nil {
			_ = zw.Close()
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func reconciliationMemberPayload(file ReconciliationFile) (string, []byte, error) {
	if reconciliationUsesXLSX(file.BillType) {
		xlsxBytes, err := reconciliationXLSXBytes(file)
		if err != nil {
			return "", nil, err
		}
		return reconciliationXLSXEntryName(file), xlsxBytes, nil
	}
	return reconciliationCSVEntryName(file), reconciliationCSVBytes(file), nil
}

func reconciliationZIPBytes(file ReconciliationFile, entryName string, memberBytes []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	header := &zip.FileHeader{
		Name:     entryName,
		Method:   zip.Deflate,
		Modified: reconciliationModTime(file),
	}
	entry, err := zw.CreateHeader(header)
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	if _, err := entry.Write(memberBytes); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (a *App) reconciliationByID(fileID string) (ReconciliationFile, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, file := range a.reconciliations {
		if file.ID == fileID {
			return *file, true
		}
	}
	return ReconciliationFile{}, false
}

func (a *App) reconciliationDownloadURL(fileID string) string {
	base := a.controlBaseURL
	if base == "" {
		base = "http://127.0.0.1"
	}
	return strings.TrimRight(base, "/") + "/__download/reconciliation/" + fileID
}

func reconciliationDataDate(fileDate string) string {
	t, err := time.Parse("20060102", fileDate)
	if err != nil {
		return fileDate
	}
	return t.AddDate(0, 0, -1).Format("20060102")
}

func reconciliationResponse(request map[string]any, file ReconciliationFile) map[string]any {
	task := map[string]any{
		"data_date":       reconciliationDataDate(file.FileDate),
		"file_id":         file.ID,
		"file_name":       file.FileName,
		"bill_type":       file.BillType,
		"huifu_id":        file.HuifuID,
		"task_start_time": firstNonEmpty(file.TaskStartTime, file.FileDate+"030000"),
		"task_stat":       file.TaskStat,
	}
	if file.TaskEndTime != "" {
		task["task_end_time"] = file.TaskEndTime
	}
	if file.Ready && file.DownloadURL != "" {
		task["download_url"] = file.DownloadURL
	}
	resp := map[string]any{
		"resp_code":    "00000000",
		"resp_desc":    "reconciliation query success",
		"req_date":     stringValue(request["req_date"]),
		"req_seq_id":   stringValue(request["req_seq_id"]),
		"huifu_id":     file.HuifuID,
		"file_date":    file.FileDate,
		"bill_type":    file.BillType,
		"task_details": []map[string]any{task},
	}
	if file.Ready {
		details := map[string]any{
			"huifu_id":        file.HuifuID,
			"file_id":         file.ID,
			"file_name":       file.FileName,
			"file_Name":       file.FileName,
			"download_url":    file.DownloadURL,
			"bill_type":       file.BillType,
			"file_date":       file.FileDate,
			"record_count":    file.RowCount,
			"download_status": firstNonEmpty(file.DownloadStatus, "ready"),
		}
		resp["file_details"] = []map[string]any{details}
	}
	return resp
}

func reconciliationKey(huifuID, fileDate, billType string) string {
	return huifuID + "|" + fileDate + "|" + billType
}

func reconciliationScenarioOptions(raw string) (int, string) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "RECON_EMPTY":
		return 0, "ready"
	case "RECON_EXPIRED":
		return 1, "expired"
	case "RECON_FORBIDDEN":
		return 1, "forbidden"
	case "RECON_FAIL", "RECON_FAILED":
		return 0, "failed"
	default:
		return 1, "ready"
	}
}

func isYYYYMMDD(value string) bool {
	if len(value) != 8 {
		return false
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	_, err := time.Parse("20060102", value)
	return err == nil
}

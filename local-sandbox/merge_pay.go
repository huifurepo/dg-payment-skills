package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

type MergeSubOrder struct {
	SubReqSeqID   string `json:"sub_req_seq_id"`
	SubHFSeqID    string `json:"sub_hf_seq_id"`
	SubHuifuID    string `json:"sub_huifu_id"`
	SubAcctID     string `json:"sub_acct_id,omitempty"`
	SubTransAmt   string `json:"sub_trans_amt"`
	SubTransFen   int64  `json:"sub_trans_amt_fen"`
	DelayAcctFlag string `json:"delay_acct_flag,omitempty"`
	SubRemark     string `json:"sub_remark,omitempty"`
	SubOrgFeeAmt  string `json:"sub_org_fee_amt,omitempty"`
	RefundedFen   int64  `json:"refunded_fen,omitempty"`
	RefundCount   int    `json:"refund_count,omitempty"`
}

type MergeRefundSub struct {
	SubHuifuID     string `json:"sub_huifu_id"`
	SubReqDate     string `json:"sub_req_date"`
	SubReqSeqID    string `json:"sub_req_seq_id"`
	SubHFSeqID     string `json:"sub_hf_seq_id"`
	OrgSubReqDate  string `json:"org_sub_req_date"`
	OrgSubReqSeqID string `json:"org_sub_req_seq_id"`
	OrgSubHFSeqID  string `json:"org_sub_hf_seq_id"`
	SubOrgOrdAmt   string `json:"sub_org_ord_amt"`
	SubOrgFeeAmt   string `json:"sub_org_fee_amt,omitempty"`
	SubOrdAmt      string `json:"sub_ord_amt"`
	SubOrdAmtFen   int64  `json:"sub_ord_amt_fen"`
	SubTotalRefAmt string `json:"sub_total_ref_amt,omitempty"`
	SubRefCut      string `json:"sub_ref_cut,omitempty"`
	SubRemark      string `json:"sub_remark,omitempty"`
	FundFreezeStat string `json:"fund_freeze_stat,omitempty"`
}

func mergeSubFundFreezeStat(paymentState, delayAcctFlag string) string {
	if paymentState != "S" || strings.EqualFold(strings.TrimSpace(delayAcctFlag), "Y") {
		return "FREEZE"
	}
	return "UNFREEZE"
}

func readSubOrderStringField(item map[string]any, idx int, field string, required bool) (string, error) {
	raw, exists := item[field]
	if !exists || raw == nil {
		if required {
			return "", businessValidationError{code: "LS000002", msg: fmt.Sprintf("sub_orders_request[%d].%s is required", idx, field)}
		}
		return "", nil
	}
	str, ok := raw.(string)
	if !ok {
		return "", businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].%s must be a JSON string", idx, field)}
	}
	return str, nil
}

func parseMergeAmountFen(raw string, idx int, field string, maxLen int) (int64, error) {
	if utf8.RuneCountInString(raw) > maxLen {
		return 0, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].%s exceeds %d chars", idx, field, maxLen)}
	}
	if !kacAmountPattern.MatchString(raw) || raw == "0.00" {
		return 0, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].%s must be >= 0.01 with 2 decimals", idx, field)}
	}
	fen, err := parseAmountFen(raw)
	if err != nil || fen < 1 {
		return 0, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].%s must be >= 0.01", idx, field)}
	}
	return fen, nil
}

func mergeSubKey(huifuID, reqDate, subReqSeqID string) string {
	return huifuID + "|" + reqDate + "|" + subReqSeqID
}

func parseJSONStringArray(raw any, field string) ([]map[string]any, error) {
	str, ok := raw.(string)
	if !ok {
		return nil, fmt.Errorf("%s must be a JSON array string", field)
	}
	trimmed := strings.TrimSpace(str)
	if trimmed == "" || !strings.HasPrefix(trimmed, "[") {
		return nil, fmt.Errorf("%s must be a JSON array string", field)
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return nil, fmt.Errorf("%s must be a valid JSON array string", field)
	}
	for _, item := range items {
		if item == nil {
			return nil, fmt.Errorf("%s entries must be JSON objects", field)
		}
	}
	return items, nil
}

func parseAndValidateMergePreorder(data map[string]any, preOrderType string, transAmtFen int64) (string, []MergeSubOrder, error) {
	mergePayFlag := strings.ToUpper(strings.TrimSpace(stringValue(data["merge_pay_flag"])))
	rawSubOrders, hasSubOrders := data["sub_orders_request"]
	hasNonEmptySub := hasSubOrders && rawSubOrders != nil && strings.TrimSpace(fmt.Sprint(rawSubOrders)) != ""

	if mergePayFlag != "" && mergePayFlag != "Y" && mergePayFlag != "N" {
		return "", nil, businessValidationError{code: "LS200009", msg: "merge_pay_flag must be Y or N"}
	}
	if mergePayFlag != "Y" {
		if hasNonEmptySub {
			return "", nil, businessValidationError{code: "LS200009", msg: "sub_orders_request requires merge_pay_flag=Y"}
		}
		return mergePayFlag, nil, nil
	}
	if preOrderType == "4" {
		return "", nil, businessValidationError{code: "LS200009", msg: "merge_pay_flag=Y is not supported for pre_order_type=4"}
	}
	if strings.EqualFold(strings.TrimSpace(stringValue(data["multi_pay_way_flag"])), "Y") {
		return "", nil, businessValidationError{code: "LS200009", msg: "merge_pay_flag=Y cannot be combined with multi_pay_way_flag=Y"}
	}
	if strings.EqualFold(strings.TrimSpace(stringValue(data["split_pay_flag"])), "Y") {
		return "", nil, businessValidationError{code: "LS200009", msg: "merge_pay_flag=Y cannot be combined with split_pay_flag=Y"}
	}
	if !hasNonEmptySub {
		return "", nil, businessValidationError{code: "LS000002", msg: "merge_pay_flag=Y requires sub_orders_request"}
	}
	items, err := parseJSONStringArray(rawSubOrders, "sub_orders_request")
	if err != nil {
		return "", nil, businessValidationError{code: "LS200009", msg: err.Error()}
	}
	if len(items) < 2 || len(items) > 20 {
		return "", nil, businessValidationError{code: "LS200009", msg: "sub_orders_request must contain 2 to 20 sub-orders"}
	}
	seenSeq := make(map[string]bool, len(items))
	subs := make([]MergeSubOrder, 0, len(items))
	var sumFen int64
	for idx, item := range items {
		subReqSeqIDRaw, err := readSubOrderStringField(item, idx, "sub_req_seq_id", true)
		if err != nil {
			return "", nil, err
		}
		subHuifuIDRaw, err := readSubOrderStringField(item, idx, "sub_huifu_id", true)
		if err != nil {
			return "", nil, err
		}
		subTransAmt, err := readSubOrderStringField(item, idx, "sub_trans_amt", true)
		if err != nil {
			return "", nil, err
		}
		subAcctIDRaw, err := readSubOrderStringField(item, idx, "sub_acct_id", false)
		if err != nil {
			return "", nil, err
		}
		delayAcctFlagRaw, err := readSubOrderStringField(item, idx, "delay_acct_flag", false)
		if err != nil {
			return "", nil, err
		}
		subRemark, err := readSubOrderStringField(item, idx, "sub_remark", false)
		if err != nil {
			return "", nil, err
		}

		subReqSeqID := strings.TrimSpace(subReqSeqIDRaw)
		subHuifuID := strings.TrimSpace(subHuifuIDRaw)
		subAcctID := strings.TrimSpace(subAcctIDRaw)
		delayAcctFlag := strings.ToUpper(strings.TrimSpace(delayAcctFlagRaw))

		if subReqSeqID == "" || subHuifuID == "" || strings.TrimSpace(subTransAmt) == "" {
			return "", nil, businessValidationError{code: "LS000002", msg: fmt.Sprintf("sub_orders_request[%d] requires sub_req_seq_id, sub_huifu_id, sub_trans_amt", idx)}
		}
		if utf8.RuneCountInString(subReqSeqID) > 128 {
			return "", nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_req_seq_id exceeds 128 chars", idx)}
		}
		if utf8.RuneCountInString(subHuifuID) > 32 {
			return "", nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_huifu_id exceeds 32 chars", idx)}
		}
		if utf8.RuneCountInString(subAcctID) > 9 {
			return "", nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_acct_id exceeds 9 chars", idx)}
		}
		if utf8.RuneCountInString(subRemark) > 255 {
			return "", nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_remark exceeds 255 chars", idx)}
		}
		if delayAcctFlag != "" && delayAcctFlag != "Y" && delayAcctFlag != "N" {
			return "", nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].delay_acct_flag must be Y or N", idx)}
		}
		if seenSeq[subReqSeqID] {
			return "", nil, businessValidationError{code: "LS200009", msg: "duplicate sub_req_seq_id in sub_orders_request: " + subReqSeqID}
		}
		seenSeq[subReqSeqID] = true

		subFen, err := parseMergeAmountFen(subTransAmt, idx, "sub_trans_amt", 18)
		if err != nil {
			return "", nil, err
		}
		sumFen += subFen
		if delayAcctFlag == "" {
			delayAcctFlag = "N"
		}
		subs = append(subs, MergeSubOrder{
			SubReqSeqID:   subReqSeqID,
			SubHuifuID:    subHuifuID,
			SubAcctID:     subAcctID,
			SubTransAmt:   formatFen(subFen),
			SubTransFen:   subFen,
			DelayAcctFlag: delayAcctFlag,
			SubRemark:     subRemark,
		})
	}
	if sumFen != transAmtFen {
		return "", nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sum of sub_trans_amt (%s) must equal trans_amt (%s)", formatFen(sumFen), formatFen(transAmtFen))}
	}
	return "Y", subs, nil
}

func (a *App) reserveMergeSubOrdersLocked(payment *Payment) error {
	if payment == nil || payment.MergePayFlag != "Y" || len(payment.MergeSubOrders) == 0 {
		return nil
	}
	if a.mergeSubByTuple == nil {
		a.mergeSubByTuple = map[string]*Payment{}
	}
	for _, sub := range payment.MergeSubOrders {
		key := mergeSubKey(payment.HuifuID, payment.ReqDate, sub.SubReqSeqID)
		if a.mergeSubByTuple[key] != nil {
			return errors.New("duplicate sub_req_seq_id for huifu_id and req_date: " + sub.SubReqSeqID)
		}
	}
	for i := range payment.MergeSubOrders {
		payment.MergeSubOrders[i].SubHFSeqID = a.nextUniqueHFSeqIDLocked()
		key := mergeSubKey(payment.HuifuID, payment.ReqDate, payment.MergeSubOrders[i].SubReqSeqID)
		a.mergeSubByTuple[key] = payment
	}
	return nil
}

func (a *App) pendingMergeSubRefundFenLocked(payment *Payment, origSubHFSeqID string) int64 {
	if payment == nil || origSubHFSeqID == "" {
		return 0
	}
	var total int64
	for _, refund := range a.allRefundsLocked() {
		if refund == nil || refund.Kind != payment.Kind || refund.HuifuID != payment.HuifuID ||
			refund.PaymentReqDate != payment.ReqDate || refund.PaymentReqSeqID != payment.ReqSeqID ||
			refund.State != "P" {
			continue
		}
		for _, sub := range refund.MergeRefundSubs {
			if sub.OrgSubHFSeqID == origSubHFSeqID {
				total += sub.SubOrdAmtFen
			}
		}
	}
	return total
}

func (a *App) availableMergeSubRefundFenLocked(payment *Payment, orig *MergeSubOrder) int64 {
	if payment == nil || orig == nil || payment.State != "S" {
		return 0
	}
	parentAvail := a.availableRefundFenLocked(payment)
	subAvail := orig.SubTransFen - orig.RefundedFen - a.pendingMergeSubRefundFenLocked(payment, orig.SubHFSeqID)
	if subAvail < parentAvail {
		parentAvail = subAvail
	}
	if parentAvail < 0 {
		return 0
	}
	return parentAvail
}

func findMergeSubOrderLocked(payment *Payment, orgSubHFSeqID, orgSubReqSeqID string) (*MergeSubOrder, error) {
	if payment == nil {
		return nil, errors.New("missing parent merge payment")
	}
	var byHF, byReq *MergeSubOrder
	for i := range payment.MergeSubOrders {
		sub := &payment.MergeSubOrders[i]
		if orgSubHFSeqID != "" && sub.SubHFSeqID == orgSubHFSeqID {
			byHF = sub
		}
		if orgSubReqSeqID != "" && sub.SubReqSeqID == orgSubReqSeqID {
			byReq = sub
		}
	}
	if orgSubHFSeqID != "" && orgSubReqSeqID != "" {
		if byHF == nil || byReq == nil || byHF.SubHFSeqID != byReq.SubHFSeqID {
			return nil, errors.New("conflicting org_sub_hf_seq_id and org_sub_req_seq_id")
		}
		return byHF, nil
	}
	if orgSubHFSeqID != "" {
		if byHF == nil {
			return nil, errors.New("unknown org_sub_hf_seq_id")
		}
		return byHF, nil
	}
	if byReq == nil {
		return nil, errors.New("unknown org_sub_req_seq_id")
	}
	return byReq, nil
}

func (a *App) buildAndValidateMergeRefundSubsLocked(payment *Payment, data map[string]any, totalOrdFen int64) ([]MergeRefundSub, error) {
	rawSubOrders, hasSubOrders := data["sub_orders_request"]
	hasNonEmptySub := hasSubOrders && rawSubOrders != nil && strings.TrimSpace(fmt.Sprint(rawSubOrders)) != ""

	if payment.MergePayFlag != "Y" {
		if hasNonEmptySub {
			return nil, businessValidationError{code: "LS200009", msg: "sub_orders_request is only supported for merge_pay_flag=Y orders"}
		}
		return nil, nil
	}
	if !hasNonEmptySub {
		return nil, businessValidationError{code: "LS000002", msg: "merge payment refund requires sub_orders_request"}
	}
	items, err := parseJSONStringArray(rawSubOrders, "sub_orders_request")
	if err != nil {
		return nil, businessValidationError{code: "LS200009", msg: err.Error()}
	}
	if len(items) == 0 || len(items) > len(payment.MergeSubOrders) {
		return nil, businessValidationError{code: "LS200009", msg: "invalid number of refund sub_orders_request entries"}
	}
	if a.mergeRefundSubByTuple == nil {
		a.mergeRefundSubByTuple = map[string]*RefundOperation{}
	}

	seenOrigSub := map[string]bool{}
	seenRefKey := map[string]bool{}
	subs := make([]MergeRefundSub, 0, len(items))
	var sumFen int64

	for idx, item := range items {
		subReqDateRaw, err := readSubOrderStringField(item, idx, "sub_req_date", true)
		if err != nil {
			return nil, err
		}
		subReqSeqIDRaw, err := readSubOrderStringField(item, idx, "sub_req_seq_id", true)
		if err != nil {
			return nil, err
		}
		subHuifuIDRaw, err := readSubOrderStringField(item, idx, "sub_huifu_id", true)
		if err != nil {
			return nil, err
		}
		subOrdAmt, err := readSubOrderStringField(item, idx, "sub_ord_amt", true)
		if err != nil {
			return nil, err
		}
		orgSubReqDateRaw, err := readSubOrderStringField(item, idx, "org_sub_req_date", true)
		if err != nil {
			return nil, err
		}
		orgSubHFSeqIDRaw, err := readSubOrderStringField(item, idx, "org_sub_hf_seq_id", false)
		if err != nil {
			return nil, err
		}
		orgSubReqSeqIDRaw, err := readSubOrderStringField(item, idx, "org_sub_req_seq_id", false)
		if err != nil {
			return nil, err
		}
		subRemark, err := readSubOrderStringField(item, idx, "sub_remark", false)
		if err != nil {
			return nil, err
		}

		subReqDate := strings.TrimSpace(subReqDateRaw)
		subReqSeqID := strings.TrimSpace(subReqSeqIDRaw)
		subHuifuID := strings.TrimSpace(subHuifuIDRaw)
		orgSubReqDate := strings.TrimSpace(orgSubReqDateRaw)
		orgSubHFSeqID := strings.TrimSpace(orgSubHFSeqIDRaw)
		orgSubReqSeqID := strings.TrimSpace(orgSubReqSeqIDRaw)

		if subReqDate == "" || subReqSeqID == "" || subHuifuID == "" || strings.TrimSpace(subOrdAmt) == "" || orgSubReqDate == "" {
			return nil, businessValidationError{code: "LS000002", msg: fmt.Sprintf("sub_orders_request[%d] missing required refund fields", idx)}
		}
		if utf8.RuneCountInString(subReqSeqID) > 128 {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_req_seq_id exceeds 128 chars", idx)}
		}
		if utf8.RuneCountInString(subHuifuID) > 32 {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_huifu_id exceeds 32 chars", idx)}
		}
		if utf8.RuneCountInString(orgSubHFSeqID) > 128 {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].org_sub_hf_seq_id exceeds 128 chars", idx)}
		}
		if utf8.RuneCountInString(orgSubReqSeqID) > 128 {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].org_sub_req_seq_id exceeds 128 chars", idx)}
		}
		if !isYYYYMMDD(subReqDate) || !isYYYYMMDD(orgSubReqDate) {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d] invalid date format", idx)}
		}
		if orgSubHFSeqID == "" && orgSubReqSeqID == "" {
			return nil, businessValidationError{code: "LS000002", msg: fmt.Sprintf("sub_orders_request[%d] requires org_sub_hf_seq_id or org_sub_req_seq_id", idx)}
		}
		if utf8.RuneCountInString(subRemark) > 84 {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_remark exceeds 84 chars", idx)}
		}
		subOrdFen, err := parseMergeAmountFen(subOrdAmt, idx, "sub_ord_amt", 14)
		if err != nil {
			return nil, err
		}
		if orgSubReqDate != payment.ReqDate {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].org_sub_req_date does not match original payment", idx)}
		}
		orig, err := findMergeSubOrderLocked(payment, orgSubHFSeqID, orgSubReqSeqID)
		if err != nil {
			return nil, businessValidationError{code: "LS000004", msg: err.Error()}
		}
		if orig.SubHuifuID != subHuifuID {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sub_orders_request[%d].sub_huifu_id does not match original sub-order", idx)}
		}
		if seenOrigSub[orig.SubHFSeqID] {
			return nil, businessValidationError{code: "LS200009", msg: "duplicate original sub-order in refund sub_orders_request"}
		}
		seenOrigSub[orig.SubHFSeqID] = true

		refKey := mergeSubKey(subHuifuID, subReqDate, subReqSeqID)
		if seenRefKey[refKey] || a.mergeRefundSubByTuple[refKey] != nil {
			return nil, businessValidationError{code: "LS000006", msg: "duplicate refund sub_req_seq_id for sub_huifu_id and sub_req_date: " + subReqSeqID}
		}
		seenRefKey[refKey] = true

		subAvail := a.availableMergeSubRefundFenLocked(payment, orig)
		if subOrdFen > subAvail {
			return nil, businessValidationError{code: "LS200003", msg: fmt.Sprintf("sub-order %s refund amount exceeds refundable balance", orig.SubReqSeqID)}
		}

		sumFen += subOrdFen
		var subOrgFeeAmt string
		if origFee := strings.TrimSpace(orig.SubOrgFeeAmt); origFee != "" {
			if fen, err := parseAmountFen(origFee); err == nil && fen >= 1 {
				subOrgFeeAmt = formatFen(fen)
			}
		}
		subs = append(subs, MergeRefundSub{
			SubHuifuID:     subHuifuID,
			SubReqDate:     subReqDate,
			SubReqSeqID:    subReqSeqID,
			SubHFSeqID:     nextID("SRF"),
			OrgSubReqDate:  origSubReqDateFallback(orgSubReqDate, payment.ReqDate),
			OrgSubReqSeqID: orig.SubReqSeqID,
			OrgSubHFSeqID:  orig.SubHFSeqID,
			SubOrgOrdAmt:   orig.SubTransAmt,
			SubOrgFeeAmt:   subOrgFeeAmt,
			SubOrdAmt:      formatFen(subOrdFen),
			SubOrdAmtFen:   subOrdFen,
			SubTotalRefAmt: formatFen(orig.RefundedFen),
			SubRefCut:      strconv.Itoa(orig.RefundCount),
			SubRemark:      subRemark,
			FundFreezeStat: mergeSubFundFreezeStat(payment.State, orig.DelayAcctFlag),
		})
	}
	if sumFen != totalOrdFen {
		return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("sum of sub_ord_amt (%s) must equal ord_amt (%s)", formatFen(sumFen), formatFen(totalOrdFen))}
	}
	return subs, nil
}

func origSubReqDateFallback(v, fallback string) string {
	if v != "" {
		return v
	}
	return fallback
}

func (a *App) registerMergeRefundSubsLocked(refund *RefundOperation) {
	if refund == nil || len(refund.MergeRefundSubs) == 0 {
		return
	}
	if a.mergeRefundSubByTuple == nil {
		a.mergeRefundSubByTuple = map[string]*RefundOperation{}
	}
	for _, sub := range refund.MergeRefundSubs {
		a.mergeRefundSubByTuple[mergeSubKey(sub.SubHuifuID, sub.SubReqDate, sub.SubReqSeqID)] = refund
	}
}

func (a *App) settleMergeRefundLocked(payment *Payment, refund *RefundOperation) bool {
	if payment == nil || refund == nil || len(refund.MergeRefundSubs) == 0 {
		return false
	}
	targets := make([]*MergeSubOrder, len(refund.MergeRefundSubs))
	for i, sub := range refund.MergeRefundSubs {
		orig, err := findMergeSubOrderLocked(payment, sub.OrgSubHFSeqID, sub.OrgSubReqSeqID)
		if err != nil || orig.RefundedFen+sub.SubOrdAmtFen > orig.SubTransFen {
			return false
		}
		targets[i] = orig
	}
	for i := range refund.MergeRefundSubs {
		orig := targets[i]
		orig.RefundedFen += refund.MergeRefundSubs[i].SubOrdAmtFen
		orig.RefundCount++
		refund.MergeRefundSubs[i].SubTotalRefAmt = formatFen(orig.RefundedFen)
		refund.MergeRefundSubs[i].SubRefCut = strconv.Itoa(orig.RefundCount)
	}
	payment.RefundedFen += refund.OrdAmtFen
	payment.RefundableFen -= refund.OrdAmtFen
	payment.RefundedAmt = formatFen(payment.RefundedFen)
	payment.RefundableAmt = formatFen(payment.RefundableFen)
	if !a.r4BundleCompat {
		orgFeeFen := refund.PaymentFeeFen
		if orgFeeFen == 0 {
			orgFeeFen = hostingQueryFeeFen(*payment)
			refund.PaymentFeeFen = orgFeeFen
		}
		targetCumFee := proportionalFeeFen(payment.RefundedFen, paymentTransAmtFen(*payment), orgFeeFen)
		feeFen := targetCumFee - payment.RefundedFeeFen
		if feeFen < 0 {
			feeFen = 0
		}
		if payment.RefundedFeeFen+feeFen > orgFeeFen {
			feeFen = orgFeeFen - payment.RefundedFeeFen
		}
		payment.RefundedFeeFen += feeFen
		refund.FeeAmtFen = feeFen
		refund.FeeAmt = formatFen(feeFen)
	}
	refund.Settled = true
	settledCount := 0
	for _, stored := range a.allRefundsLocked() {
		if stored != nil && stored.Kind == refund.Kind && stored.HuifuID == refund.HuifuID && stored.PaymentReqDate == refund.PaymentReqDate && stored.PaymentReqSeqID == refund.PaymentReqSeqID && stored.State == "S" && stored.Settled {
			settledCount++
		}
	}
	if settledCount == 0 {
		settledCount = 1
	}
	refund.SettledTotalRefAmtFen = payment.RefundedFen
	refund.SettledTotalRefFeeFen = payment.RefundedFeeFen
	refund.SettledRefCut = settledCount
	return true
}

func hostingMergeQuerySubOrdersJSON(payment Payment) string {
	items := make([]map[string]any, 0, len(payment.MergeSubOrders))
	for _, sub := range payment.MergeSubOrders {
		delayFlag := firstNonEmpty(sub.DelayAcctFlag, "N")
		confirmedAmt := sub.SubTransAmt
		unconfirmAmt := "0.00"
		settlementAmt := sub.SubTransAmt
		freezeStat := mergeSubFundFreezeStat(payment.State, delayFlag)
		if payment.State != "S" {
			confirmedAmt = "0.00"
			unconfirmAmt = "0.00"
			settlementAmt = "0.00"
		} else if delayFlag == "Y" {
			confirmedAmt = "0.00"
			subTransFen := sub.SubTransFen
			if subTransFen <= 0 && sub.SubTransAmt != "" {
				if parsed, err := parseAmountFen(sub.SubTransAmt); err == nil {
					subTransFen = parsed
				}
			}
			unconfirmFen := subTransFen - sub.RefundedFen
			if unconfirmFen < 0 {
				unconfirmFen = 0
			}
			unconfirmAmt = formatFen(unconfirmFen)
		}
		items = append(items, map[string]any{
			"sub_req_seq_id":     sub.SubReqSeqID,
			"sub_hf_seq_id":      sub.SubHFSeqID,
			"sub_huifu_id":       sub.SubHuifuID,
			"sub_acct_id":        firstNonEmpty(sub.SubAcctID, "A00000001"),
			"sub_trans_amt":      sub.SubTransAmt,
			"sub_settlement_amt": settlementAmt,
			"sub_remark":         sub.SubRemark,
			"acct_date":          payment.ReqDate,
			"unconfirm_amt":      unconfirmAmt,
			"confirmed_amt":      confirmedAmt,
			"delay_acct_flag":    delayFlag,
			"acct_stat":          payment.State,
			"div_flag":           "N",
			"fund_freeze_stat":   freezeStat,
		})
	}
	return compactJSONString(items)
}

func hostingMergeNotifySubOrdersJSON(payment Payment) string {
	items := make([]map[string]any, 0, len(payment.MergeSubOrders))
	for _, sub := range payment.MergeSubOrders {
		freezeStat := mergeSubFundFreezeStat(payment.State, sub.DelayAcctFlag)
		items = append(items, map[string]any{
			"sub_req_seq_id":     sub.SubReqSeqID,
			"sub_hf_seq_id":      sub.SubHFSeqID,
			"sub_huifu_id":       sub.SubHuifuID,
			"sub_acct_id":        firstNonEmpty(sub.SubAcctID, "A00000001"),
			"sub_trams_amt":      sub.SubTransAmt,
			"sub_settlement_amt": sub.SubTransAmt,
			"sub_remark":         sub.SubRemark,
			"acct_date":          payment.ReqDate,
			"acct_stat":          payment.State,
			"is_div":             "0",
			"fund_freeze_stat":   freezeStat,
		})
	}
	return compactJSONString(items)
}

func hostingMergeRefundSubOrdersJSON(refund RefundOperation) string {
	return hostingMergeRefundSubOrdersJSONWithCompat(refund, false)
}

func hostingMergeRefundSubOrdersJSONWithCompat(refund RefundOperation, r4Compat bool) string {
	items := make([]map[string]any, 0, len(refund.MergeRefundSubs))
	for _, sub := range refund.MergeRefundSubs {
		item := map[string]any{
			"sub_huifu_id":          sub.SubHuifuID,
			"sub_req_date":          sub.SubReqDate,
			"sub_req_seq_id":        sub.SubReqSeqID,
			"sub_hf_seq_id":         sub.SubHFSeqID,
			"sub_org_req_date":      sub.OrgSubReqDate,
			"sub_org_req_seq_id":    sub.OrgSubReqSeqID,
			"sub_org_ord_amt":       sub.SubOrgOrdAmt,
			"sub_trans_date":        sub.SubReqDate,
			"sub_ord_amt":           sub.SubOrdAmt,
			"sub_total_ref_fee_amt": "0.00",
			"sub_ref_cut":           firstNonEmpty(sub.SubRefCut, "0"),
			"sub_remark":            sub.SubRemark,
			"fund_freeze_stat":      firstNonEmpty(sub.FundFreezeStat, "UNFREEZE"),
		}
		if r4Compat {
			item["sub_org_fee_amt"] = firstNonEmpty(strings.TrimSpace(sub.SubOrgFeeAmt), "0.00")
			actualRefAmt := "0.00"
			if refund.State == "S" {
				actualRefAmt = sub.SubOrdAmt
			}
			item["sub_actual_ref_amt"] = actualRefAmt
			item["sub_total_ref_amt"] = firstNonEmpty(sub.SubTotalRefAmt, "0.00")
		} else {
			if orgFee := strings.TrimSpace(sub.SubOrgFeeAmt); orgFee != "" {
				if fen, err := parseAmountFen(orgFee); err == nil && fen >= 1 {
					item["sub_org_fee_amt"] = formatFen(fen)
				}
			}
			if refund.State == "S" {
				if fen, err := parseAmountFen(sub.SubOrdAmt); err == nil && fen >= 1 {
					item["sub_actual_ref_amt"] = formatFen(fen)
				}
			}
			if subTotal := strings.TrimSpace(sub.SubTotalRefAmt); subTotal != "" && subTotal != "0.00" {
				if fen, err := parseAmountFen(subTotal); err == nil && fen >= 1 {
					item["sub_total_ref_amt"] = formatFen(fen)
				}
			}
		}
		items = append(items, item)
	}
	return compactJSONString(items)
}

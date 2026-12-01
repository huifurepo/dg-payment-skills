package main

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) handleAggregationRefund(w http.ResponseWriter, r *http.Request) {
	a.handleRefund(w, r, "aggregation", "/v4/trade/payment/scanpay/refund")
}

func (a *App) handleHostingRefund(w http.ResponseWriter, r *http.Request) {
	a.handleRefund(w, r, "hosting", "/v2/trade/hosting/payment/htRefund")
}

func (a *App) handleAggregationRefundQuery(w http.ResponseWriter, r *http.Request) {
	a.handleRefundQuery(w, r, "aggregation", "/v4/trade/payment/scanpay/refundquery")
}

func (a *App) handleHostingRefundQuery(w http.ResponseWriter, r *http.Request) {
	a.handleRefundQuery(w, r, "hosting", "/v2/trade/hosting/payment/queryRefundInfo")
}

func (a *App) handleAggregationClose(w http.ResponseWriter, r *http.Request) {
	a.handleClose(w, r, "aggregation", "/v2/trade/payment/scanpay/close")
}

func (a *App) handleHostingClose(w http.ResponseWriter, r *http.Request) {
	a.handleClose(w, r, "hosting", "/v2/trade/hosting/payment/close")
}

func (a *App) handleAggregationCloseQuery(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readGatewayEnvelope(w, r, "/v2/trade/payment/scanpay/closequery")
	if !ok {
		return
	}
	normalizeCloseQueryAliases(env.Data)
	required := []string{"req_date", "req_seq_id", "huifu_id", "org_req_date"}
	if a.r4BundleCompat {
		required = []string{"huifu_id", "org_req_date"}
	}
	if missing := missingFields(env.Data, required); len(missing) > 0 {
		a.writeGatewayData(w, localError("LS000002", "missing required data: "+strings.Join(missing, ",")))
		return
	}
	a.mu.Lock()
	payment, err := a.findCloseOriginalPaymentLocked("aggregation", env.Data)
	if err == nil {
		if payment.ProductID != "" && payment.ProductID != env.ProductID {
			a.mu.Unlock()
			a.writeGatewayData(w, localError("LS000008", "product_id does not match original payment"))
			return
		}
		closeOp := a.lookupCloseForPaymentLocked(payment)
		if closeOp == nil {
			err = errors.New("unknown close operation for original payment")
		} else if closeOp.ProductID != "" && closeOp.ProductID != env.ProductID {
			a.mu.Unlock()
			a.writeGatewayData(w, localError("LS000008", "product_id does not match close operation"))
			return
		} else {
			prevState := closeOp.State
			a.advanceAggregationCloseLocked(payment, closeOp)
			closeJustSettled := prevState != "S" && closeOp.State == "S"
			closeCopy := *closeOp
			paymentCopy := *payment
			paymentCopy.SplitChildren = nil
			paymentCopy.MergeSubOrders = nil
			a.mu.Unlock()
			a.record("close.query", r.URL.Path, closeCopy.ReqSeqID, map[string]any{"kind": "aggregation", "huifu_id": closeCopy.HuifuID, "req_date": closeCopy.ReqDate, "state": closeCopy.State, "query_count": closeCopy.QueryCount})
			if closeJustSettled {
				a.record("close.settled", r.URL.Path, closeCopy.ReqSeqID, map[string]any{"kind": "aggregation", "huifu_id": closeCopy.HuifuID, "req_date": closeCopy.ReqDate, "payment_req_seq_id": closeCopy.PaymentReqSeqID})
			}
			if closeCopy.State == "S" {
				a.maybeNotifyClose(closeCopy.Kind, closeCopy.HuifuID, closeCopy.ReqDate, closeCopy.ReqSeqID)
				a.maybeWebhookClose(closeCopy.Kind, closeCopy.HuifuID, closeCopy.ReqDate, closeCopy.ReqSeqID)
			}
			a.writeGatewayData(w, a.closeQueryResponse(closeCopy, paymentCopy, env.Data, env.ProductID))
			return
		}
	}
	a.mu.Unlock()
	a.writeGatewayData(w, localError("LS000004", err.Error()))
}

func (a *App) handleHostingSplitpayQuery(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readGatewayEnvelope(w, r, "/v2/trade/hosting/payment/splitpay/query")
	if !ok {
		return
	}
	if missing := missingFields(env.Data, []string{"req_date", "req_seq_id", "huifu_id", "org_req_date", "org_req_seq_id"}); len(missing) > 0 {
		a.writeGatewayData(w, localError("LS000002", "missing required data: "+strings.Join(missing, ",")))
		return
	}
	a.mu.Lock()
	payment := a.lookupPaymentByTupleLocked("hosting", stringValue(env.Data["huifu_id"]), stringValue(env.Data["org_req_date"]), stringValue(env.Data["org_req_seq_id"]))
	if payment == nil {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000004", "unknown org_req_date + org_req_seq_id"))
		return
	}
	if payment.ProductID != "" && payment.ProductID != env.ProductID {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000008", "product_id does not match original payment"))
		return
	}
	if strings.EqualFold(payment.MergePayFlag, "Y") {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS200009", "splitpay/query is not supported for merge_pay_flag=Y orders"))
		return
	}
	a.ensureHostingSplitChildrenLocked(payment)
	transList := a.hostingSplitpayTransListLocked(payment)
	orderStat := hostingOrderStat(*payment)
	childCount := len(payment.SplitChildren)
	paymentCopy := *payment
	paymentCopy.SplitChildren = nil
	a.recordLocked("splitpay.query", r.URL.Path, paymentCopy.ReqSeqID, map[string]any{
		"kind":                 "hosting",
		"huifu_id":             paymentCopy.HuifuID,
		"req_date":             paymentCopy.ReqDate,
		"state":                paymentCopy.State,
		"order_stat":           orderStat,
		"child_count":          childCount,
		"synthetic_split_rule": true,
	})
	a.mu.Unlock()
	a.writeGatewayData(w, map[string]any{
		"resp_code":        "00000000",
		"resp_desc":        "查询成功",
		"product_id":       env.ProductID,
		"req_date":         stringValue(env.Data["req_date"]),
		"req_seq_id":       stringValue(env.Data["req_seq_id"]),
		"huifu_id":         firstNonEmpty(stringValue(env.Data["huifu_id"]), paymentCopy.HuifuID),
		"org_req_date":     paymentCopy.ReqDate,
		"org_req_seq_id":   paymentCopy.ReqSeqID,
		"pre_order_id":     paymentCopy.PreOrderID,
		"order_stat":       orderStat,
		"business_variant": "hosting.splitpay",
		"trans_list":       transList,
	})
}

// buildHostingSplitChildren 合成拆单子交易明细，保证子交易金额之和与父单实付一致。
func buildHostingSplitChildren(payment Payment) []SplitpayChild {
	baseHF := firstNonEmpty(payment.HFSeqID, "ORG-HF-"+payment.ReqSeqID)
	baseParty := hostingPartyOrderID(payment)
	baseOutTrans := paymentOutTransID(payment)
	totalFen := payment.TransAmtFen
	if totalFen <= 0 && payment.TransAmt != "" {
		if parsed, err := parseAmountFen(payment.TransAmt); err == nil {
			totalFen = parsed
		}
	}
	wxChild := func(amtFen int64) SplitpayChild {
		return SplitpayChild{
			PayType:         "T_MINIAPP",
			OrgHFSeqID:      baseHF + "-WX",
			PartyOrderID:    baseParty + "-WX",
			OutTransID:      baseOutTrans + "-WX",
			TransAmt:        formatFen(amtFen),
			TransAmtFen:     amtFen,
			FeeAmt:          "0.03",
			TransTime:       payment.ReqDate + "161323",
			BankCode:        "SUCCESS",
			BankDesc:        "交易成功",
			BusinessVariant: "hosting.wechat-mini",
			ChannelResponse: map[string]any{
				"wx_response": compactJSONString(map[string]any{
					"wx_user_id": "",
					"sub_appid":  "wx-local-splitpay",
					"openid":     "openid-wx-splitpay-001",
					"sub_openid": "sub-openid-wx-splitpay-001",
					"bank_type":  "BOSH",
					"coupon_fee": "0.00",
				}),
			},
		}
	}
	if totalFen == 1 {
		child := wxChild(1)
		child.FeeAmt = "0.00"
		return []SplitpayChild{child}
	}
	aliFen := (totalFen * 2) / 3
	wxFen := totalFen - aliFen
	aliChild := SplitpayChild{
		PayType:         "A_NATIVE",
		OrgHFSeqID:      baseHF + "-ALI",
		PartyOrderID:    baseParty + "-ALI",
		OutTransID:      baseOutTrans + "-ALI",
		TransAmt:        formatFen(aliFen),
		TransAmtFen:     aliFen,
		FeeAmt:          "0.04",
		TransTime:       payment.ReqDate + "161340",
		BankCode:        "TRADE_SUCCESS",
		BankDesc:        "TRADE_SUCCESS",
		BusinessVariant: "hosting.h5pc.alipay",
		ChannelResponse: map[string]any{
			"alipay_response": compactJSONString(map[string]any{
				"buyer_id":       "buyer-ali-splitpay-001",
				"buyer_logon_id": "buyer-ali-splitpay@example.invalid",
			}),
		},
	}
	if aliFen == 0 {
		aliChild.FeeAmt = "0.00"
	}
	wx := wxChild(wxFen)
	if wxFen == 0 {
		wx.FeeAmt = "0.00"
	}
	return []SplitpayChild{aliChild, wx}
}

func (a *App) ensureHostingSplitChildrenLocked(payment *Payment) {
	if payment == nil || payment.Kind != "hosting" || strings.EqualFold(payment.MergePayFlag, "Y") {
		return
	}
	if len(payment.SplitChildren) == 0 {
		payment.SplitChildren = buildHostingSplitChildren(*payment)
	}
	if a.splitChildByHF == nil {
		a.splitChildByHF = map[string][]*Payment{}
	}
	if a.splitChildByParty == nil {
		a.splitChildByParty = map[string][]*Payment{}
	}
	for _, child := range payment.SplitChildren {
		if child.OrgHFSeqID != "" {
			a.splitChildByHF[child.OrgHFSeqID] = appendUniquePayment(a.splitChildByHF[child.OrgHFSeqID], payment)
		}
		if child.PartyOrderID != "" {
			a.splitChildByParty[child.PartyOrderID] = appendUniquePayment(a.splitChildByParty[child.PartyOrderID], payment)
		}
	}
}

func appendUniquePayment(items []*Payment, target *Payment) []*Payment {
	for _, item := range items {
		if item == target {
			return items
		}
	}
	return append(items, target)
}

func (a *App) hostingSplitpayTransListLocked(payment *Payment) string {
	if payment == nil {
		return "[]"
	}
	items := make([]map[string]any, 0, len(payment.SplitChildren))
	for _, child := range payment.SplitChildren {
		transStat := payment.State
		if transStat == "" {
			transStat = "P"
		}
		refAmtFen := int64(0)
		if transStat == "S" {
			c := child
			refAmtFen = a.availableChildRefundFenLocked(payment, &c)
		}
		bankCode := child.BankCode
		bankDesc := child.BankDesc
		if transStat == "F" {
			bankCode = "CLOSED"
			bankDesc = "交易已关单"
		} else if transStat == "P" {
			bankCode = "PROCESSING"
			bankDesc = "处理中"
		}
		entry := map[string]any{
			"pay_type":       child.PayType,
			"org_hf_seq_id":  child.OrgHFSeqID,
			"trans_amt":      child.TransAmt,
			"party_order_id": child.PartyOrderID,
			"fee_amt":        child.FeeAmt,
			"ref_amt":        formatFen(refAmtFen),
			"trans_stat":     transStat,
			"trans_time":     child.TransTime,
			"bank_code":      bankCode,
			"bank_desc":      bankDesc,
		}
		for key, value := range child.ChannelResponse {
			if isProtectedOrderField(key) {
				continue
			}
			entry[key] = value
		}
		items = append(items, entry)
	}
	return compactJSONString(items)
}

func (a *App) handleRefund(w http.ResponseWriter, r *http.Request, kind, endpoint string) {
	env, ok := a.readGatewayEnvelope(w, r, endpoint)
	if !ok {
		return
	}
	if missing := missingFields(env.Data, []string{"req_date", "req_seq_id", "huifu_id", "ord_amt", "org_req_date"}); len(missing) > 0 {
		a.writeGatewayData(w, localError("LS000002", "missing required data: "+strings.Join(missing, ",")))
		return
	}
	reqDate := stringValue(env.Data["req_date"])
	reqSeqID := stringValue(env.Data["req_seq_id"])
	huifuID := stringValue(env.Data["huifu_id"])
	digest, err := dataDigest(env.Data)
	if err != nil {
		a.writeGatewayData(w, localError("LS000005", "request digest failed"))
		return
	}
	var ordAmtStr string
	var ordFen int64
	if !a.r4BundleCompat {
		ordAmtStr, ordFen, err = parseStrictRefundOrdAmt(env.Data["ord_amt"])
	} else if kind == "aggregation" {
		ordAmtStr = stringValue(env.Data["ord_amt"])
		ordFen, err = parseLegacyR4AggregationRefundAmountFen(ordAmtStr)
	} else {
		ordAmtStr = stringValue(env.Data["ord_amt"])
		ordFen, err = parseAmountFen(ordAmtStr)
	}
	if err != nil {
		a.writeGatewayData(w, localError("LS000005", "invalid ord_amt: "+err.Error()))
		return
	}
	var refundRemark string
	var refundSplit *parsedAggregationRefundSplit
	var hostingSplit *parsedHostingRefundSplit
	if kind == "aggregation" {
		refundRemark, err = parseOptionalStringField(env.Data, "remark", a.r4BundleCompat)
		if err != nil {
			a.writeGatewayData(w, localError("LS200008", err.Error()))
			return
		}
		refundSplit, err = parseAggregationRefundAcctSplitBunch(env.Data, a.r4BundleCompat)
		if err != nil {
			a.writeGatewayData(w, localError("LS200008", err.Error()))
			return
		}
		if err := validateAggregationRefundCombinedPayData(env.Data, a.r4BundleCompat); err != nil {
			a.writeGatewayData(w, localError("LS200008", err.Error()))
			return
		}
	} else if kind == "hosting" && !a.r4BundleCompat {
		refundRemark, err = parseOptionalStringField(env.Data, "remark", false)
		if err != nil {
			a.writeGatewayData(w, localError("LS200009", err.Error()))
			return
		}
		hostingSplit, err = parseHostingRefundAcctSplitBunch(env.Data, false)
		if err != nil {
			a.writeGatewayData(w, localError("LS200009", err.Error()))
			return
		}
	}
	a.mu.Lock()
	if refund := a.lookupRefundByTupleLocked(kind, huifuID, reqDate, reqSeqID); refund != nil {
		refundCopy := cloneRefundSnapshotLocked(refund)
		if refundCopy.ProductID != "" && refundCopy.ProductID != env.ProductID {
			a.recordLocked("idempotency.conflict", r.URL.Path, reqSeqID, map[string]any{
				"kind":            kind,
				"entity":          "refund",
				"want_product_id": refundCopy.ProductID,
				"got_product_id":  env.ProductID,
			})
			a.mu.Unlock()
			a.writeGatewayData(w, localError("LS000006", "idempotency conflict: same refund req_seq_id used with different product_id"))
			return
		}
		if refundCopy.RequestDigest != digest {
			a.recordLocked("idempotency.conflict", r.URL.Path, reqSeqID, map[string]any{"kind": kind, "entity": "refund"})
			a.mu.Unlock()
			a.writeGatewayData(w, localError("LS000006", "idempotency conflict: same refund req_seq_id with different payload"))
			return
		}
		a.recordLocked("refund.idempotent_replay", r.URL.Path, reqSeqID, map[string]any{"kind": kind, "state": refundCopy.State})
		a.mu.Unlock()
		a.writeGatewayData(w, refundAcceptedResponseWithCompat(refundCopy, a.r4BundleCompat))
		return
	}
	payment, child, err := a.findRefundOriginalTargetLocked(kind, env.Data)
	if err != nil {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000004", err.Error()))
		return
	}
	if payment.ProductID != "" && payment.ProductID != env.ProductID {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000008", "product_id does not match original payment"))
		return
	}
	if kind == "hosting" && !a.r4BundleCompat && isDeclaredSplitpayPayment(payment) {
		hasOrgReq := strings.TrimSpace(stringValue(env.Data["org_req_seq_id"])) != ""
		childLocatorCount := 0
		if strings.TrimSpace(stringValue(env.Data["org_hf_seq_id"])) != "" {
			childLocatorCount++
		}
		if strings.TrimSpace(stringValue(env.Data["org_party_order_id"])) != "" {
			childLocatorCount++
		}
		if child == nil || hasOrgReq {
			a.mu.Unlock()
			a.writeGatewayData(w, localError("LS200009", "splitpay hosting refund requires child org_hf_seq_id or org_party_order_id from splitpay/query; parent locator is not allowed"))
			return
		}
		if childLocatorCount != 1 {
			a.mu.Unlock()
			a.writeGatewayData(w, localError("LS200009", "splitpay hosting refund requires exactly one child locator: either org_hf_seq_id or org_party_order_id, not both"))
			return
		}
	}
	if payment.State != "S" {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS200002", "refund requires successful original payment"))
		return
	}
	mergeRefundSubs, err := a.buildAndValidateMergeRefundSubsLocked(payment, env.Data, ordFen)
	if err != nil {
		a.mu.Unlock()
		var bizErr businessValidationError
		if errors.As(err, &bizErr) {
			a.writeGatewayData(w, localError(bizErr.code, bizErr.msg))
			return
		}
		a.writeGatewayData(w, localError("LS200009", err.Error()))
		return
	}
	if kind == "hosting" && hostingSplit != nil {
		if hostingSplit.TotalFen != ordFen {
			a.mu.Unlock()
			a.writeGatewayData(w, localError("LS200009", "退款分账金额总和必须等于退款订单金额"))
			return
		}
		if !a.r4BundleCompat {
			splitChild := child
			if !isDeclaredSplitpayPayment(payment) {
				splitChild = nil
			}
			if err := validateHostingRefundSplitAgainstOriginalPayment(payment, splitChild, hostingSplit); err != nil {
				a.mu.Unlock()
				a.writeGatewayData(w, localError("LS200009", err.Error()))
				return
			}
		}
	}
	if kind == "aggregation" && refundSplit != nil {
		if refundSplit.TotalFen != ordFen {
			paymentCopy := *payment
			paymentCopy.SplitChildren = nil
			paymentCopy.MergeSubOrders = nil
			a.mu.Unlock()
			a.writeGatewayData(w, aggregationRefundRejectedResponse(env.Data, paymentCopy, env.ProductID, "23000003", "退款分账金额总和必须等于退款订单金额"))
			return
		}
		if err := validateAggregationRefundSplitAgainstOriginalPayment(payment, refundSplit); err != nil {
			paymentCopy := *payment
			paymentCopy.SplitChildren = nil
			paymentCopy.MergeSubOrders = nil
			a.mu.Unlock()
			var bizErr businessValidationError
			if errors.As(err, &bizErr) {
				a.writeGatewayData(w, aggregationRefundRejectedResponse(env.Data, paymentCopy, env.ProductID, bizErr.code, bizErr.msg))
				return
			}
			a.writeGatewayData(w, aggregationRefundRejectedResponse(env.Data, paymentCopy, env.ProductID, "23000004", "分账串信息与原交易不匹配"))
			return
		}
	}
	availableFen := a.availableRefundFenLocked(payment)
	if child != nil {
		availableFen = a.availableChildRefundFenLocked(payment, child)
	}
	if ordFen > availableFen {
		paymentCopy := *payment
		paymentCopy.SplitChildren = nil
		paymentCopy.MergeSubOrders = nil
		a.mu.Unlock()
		if kind == "aggregation" {
			a.writeGatewayData(w, aggregationRefundRejectedResponse(env.Data, paymentCopy, env.ProductID, "23000003", "申请退款金额大于可退款余额"))
			return
		}
		a.writeGatewayData(w, localError("LS200003", "refund amount exceeds refundable amount"))
		return
	}
	origHFSeqID := payment.HFSeqID
	origOutTransID := paymentOutTransID(*payment)
	origPartyOrderID := paymentPartyOrderID(*payment)
	origBusinessVariant := payment.BusinessVariant
	origChannelResponse := payment.ChannelResponse
	origPayType := payment.TradeType
	if kind == "hosting" {
		origPayType = hostingQueryPayType(*payment)
		if !a.r4BundleCompat {
			origBusinessVariant = hostingRefundBusinessVariant(payment.PreOrderType, origPayType, payment.BusinessVariant)
		}
	}
	declaredSplit := isDeclaredSplitpayPayment(payment)
	useChildOrigin := child != nil && (declaredSplit || a.r4BundleCompat)
	var parentHFSeqID, parentPartyOrderID string
	var splitChildHF, splitChildParty, splitChildPayType, splitChildAmt string
	var splitChildAmtFen int64
	if child != nil {
		parentHFSeqID = payment.HFSeqID
		parentPartyOrderID = paymentPartyOrderID(*payment)
		splitChildHF = child.OrgHFSeqID
		splitChildParty = child.PartyOrderID
		if useChildOrigin {
			origHFSeqID = child.OrgHFSeqID
			origOutTransID = firstNonEmpty(child.OutTransID, paymentOutTransID(*payment))
			origPartyOrderID = child.PartyOrderID
			origPayType = child.PayType
			origBusinessVariant = firstNonEmpty(child.BusinessVariant, payment.BusinessVariant)
			if !a.r4BundleCompat && child.PayType != "" {
				origBusinessVariant = hostingRefundBusinessVariant(payment.PreOrderType, child.PayType, origBusinessVariant)
			}
			origChannelResponse = child.ChannelResponse
			splitChildPayType = child.PayType
			splitChildAmt = child.TransAmt
			splitChildAmtFen = child.TransAmtFen
		}
	}
	var paymentFeeFen, estFeeFen int64
	var estFeeAmt string
	if kind == "aggregation" {
		paymentFeeFen = queryFeeFenFromFen(paymentTransAmtFen(*payment))
		estFeeFen = proportionalFeeFen(ordFen, paymentTransAmtFen(*payment), paymentFeeFen)
		estFeeAmt = formatFen(estFeeFen)
	} else if kind == "hosting" && !a.r4BundleCompat {
		if useChildOrigin {
			paymentFeeFen = hostingSplitChildFeeFen(*child)
			estFeeFen = proportionalFeeFen(ordFen, childTotalFenLocked(child), paymentFeeFen)
		} else {
			paymentFeeFen = hostingQueryFeeFen(*payment)
			estFeeFen = proportionalFeeFen(ordFen, paymentTransAmtFen(*payment), paymentFeeFen)
		}
		estFeeAmt = formatFen(estFeeFen)
	}
	var refundSplitBunch map[string]any
	if refundSplit != nil {
		refundSplitBunch = deepCopyJSONMap(refundSplit.Normalized)
	} else if hostingSplit != nil {
		refundSplitBunch = deepCopyJSONMap(hostingSplit.Normalized)
	}
	refund := &RefundOperation{
		Kind:                      kind,
		ProductID:                 env.ProductID,
		HuifuID:                   huifuID,
		ReqDate:                   reqDate,
		ReqSeqID:                  reqSeqID,
		HFSeqID:                   nextID("RF"),
		MerOrdID:                  stringValue(env.Data["mer_ord_id"]),
		PaymentReqSeqID:           payment.ReqSeqID,
		PaymentReqDate:            payment.ReqDate,
		PaymentHFSeqID:            origHFSeqID,
		PaymentPreOrderID:         payment.PreOrderID,
		PaymentOutOrdID:           payment.OutOrdID,
		PaymentOutTransID:         origOutTransID,
		PaymentPartyOrderID:       origPartyOrderID,
		ParentPaymentHFSeqID:      parentHFSeqID,
		ParentPaymentPartyOrderID: parentPartyOrderID,
		SplitChildHFSeqID:         splitChildHF,
		SplitChildPartyOrderID:    splitChildParty,
		SplitChildPayType:         splitChildPayType,
		SplitChildTransAmt:        splitChildAmt,
		SplitChildTransAmtFen:     splitChildAmtFen,
		OrdAmt:                    ordAmtStr,
		OrdAmtFen:                 ordFen,
		PaymentFeeFen:             paymentFeeFen,
		FeeAmt:                    estFeeAmt,
		FeeAmtFen:                 estFeeFen,
		Remark:                    refundRemark,
		AcctSplitBunch:            refundSplitBunch,
		NotifyURL:                 firstNonEmpty(stringValue(env.Data["refund_notify_url"]), stringValue(env.Data["notify_url"]), payment.NotifyURL),
		RequestDigest:             digest,
		State:                     "P",
		PayType:                   origPayType,
		BusinessVariant:           origBusinessVariant,
		ChannelResponse:           refundChannelResponseWithCompat(kind, origPayType, origBusinessVariant, origChannelResponse, ordAmtStr, a.r4BundleCompat),
		MergeRefundSubs:           mergeRefundSubs,
	}
	a.storeRefundLocked(refund)
	a.registerMergeRefundSubsLocked(refund)
	refundCopy := cloneRefundSnapshotLocked(refund)
	acceptedDetails := map[string]any{
		"kind":               kind,
		"huifu_id":           refundCopy.HuifuID,
		"req_date":           refundCopy.ReqDate,
		"state":              "P",
		"payment_req_seq_id": refundCopy.PaymentReqSeqID,
		"org_hf_seq_id":      refundCopy.PaymentHFSeqID,
		"org_party_order_id": refundCopy.PaymentPartyOrderID,
	}
	if refundCopy.SplitChildHFSeqID != "" {
		acceptedDetails["split_child_hf_seq_id"] = refundCopy.SplitChildHFSeqID
		acceptedDetails["split_child_party_order_id"] = refundCopy.SplitChildPartyOrderID
		if refundCopy.SplitChildPayType != "" {
			acceptedDetails["split_child_pay_type"] = refundCopy.SplitChildPayType
		}
		acceptedDetails["parent_payment_hf_seq_id"] = refundCopy.ParentPaymentHFSeqID
	}
	a.recordLocked("refund.accepted", r.URL.Path, refundCopy.ReqSeqID, acceptedDetails)
	a.mu.Unlock()
	a.writeGatewayData(w, refundAcceptedResponseWithCompat(refundCopy, a.r4BundleCompat))
}

func (a *App) handleRefundQuery(w http.ResponseWriter, r *http.Request, kind, endpoint string) {
	env, ok := a.readGatewayEnvelope(w, r, endpoint)
	if !ok {
		return
	}
	required := []string{"huifu_id"}
	if kind == "hosting" {
		required = []string{"req_date", "req_seq_id", "huifu_id", "org_req_date"}
	}
	if missing := missingFields(env.Data, required); len(missing) > 0 {
		a.writeGatewayData(w, localError("LS000002", "missing required data: "+strings.Join(missing, ",")))
		return
	}
	if kind == "aggregation" && !a.r4BundleCompat {
		orgHF := strings.TrimSpace(stringValue(env.Data["org_hf_seq_id"]))
		orgReqSeq := strings.TrimSpace(stringValue(env.Data["org_req_seq_id"]))
		merOrd := strings.TrimSpace(stringValue(env.Data["mer_ord_id"]))
		orgReqDate := strings.TrimSpace(stringValue(env.Data["org_req_date"]))
		if orgHF == "" && (orgReqSeq != "" || merOrd != "") && orgReqDate == "" {
			a.writeGatewayData(w, localError("LS000002", "missing required data: org_req_date"))
			return
		}
	}
	a.mu.Lock()
	refund, err := a.findRefundLocked(kind, env.Data)
	if err != nil {
		a.mu.Unlock()
		if kind == "aggregation" && hasRefundQueryLocator(env.Data) {
			a.writeGatewayData(w, aggregationRefundQueryNotFoundResponse(env.Data))
			return
		}
		a.writeGatewayData(w, localError("LS000004", err.Error()))
		return
	}
	if refund.ProductID != "" && refund.ProductID != env.ProductID {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000008", "product_id does not match original refund"))
		return
	}
	prevState := refund.State
	prevSettled := refund.Settled
	refund.QueryCount++
	if refund.QueryCount >= 2 {
		refund.State = "S"
	}
	if refund.State == "S" && !refund.Settled {
		if payment := a.lookupPaymentByTupleLocked(kind, refund.HuifuID, refund.PaymentReqDate, refund.PaymentReqSeqID); payment != nil {
			if payment.RefundedFen+refund.OrdAmtFen <= payment.TransAmtFen {
				if len(refund.MergeRefundSubs) > 0 {
					a.settleMergeRefundLocked(payment, refund)
				} else if refund.SplitChildHFSeqID != "" {
					child := findSplitChildByHFLocked(payment, refund.SplitChildHFSeqID)
					if child != nil && child.RefundedFen+refund.OrdAmtFen <= child.TransAmtFen {
						child.RefundedFen += refund.OrdAmtFen
						payment.RefundedFen += refund.OrdAmtFen
						payment.RefundableFen -= refund.OrdAmtFen
						payment.RefundedAmt = formatFen(payment.RefundedFen)
						payment.RefundableAmt = formatFen(payment.RefundableFen)
						if !a.r4BundleCompat {
							var orgFeeFen, feeBaseFen int64
							if isDeclaredSplitpayPayment(payment) {
								orgFeeFen = refund.PaymentFeeFen
								if orgFeeFen == 0 {
									orgFeeFen = hostingSplitChildFeeFen(*child)
									refund.PaymentFeeFen = orgFeeFen
								}
								feeBaseFen = childTotalFenLocked(child)
							} else {
								// Ordinary hosting order located via compatibility demo child alias:
								// original fee and base amount belong to the actual parent payment (zero fee stays zero).
								orgFeeFen = hostingQueryFeeFen(*payment)
								refund.PaymentFeeFen = orgFeeFen
								feeBaseFen = paymentTransAmtFen(*payment)
							}
							feeFen := settlementRefundFeeFen(payment, child.RefundedFen, child.RefundedFeeFen, feeBaseFen, orgFeeFen)
							child.RefundedFeeFen += feeFen
							refund.FeeAmtFen = feeFen
							refund.FeeAmt = formatFen(feeFen)
						}
						refund.Settled = true
						settledChildCount := 0
						for _, stored := range a.allRefundsLocked() {
							if stored != nil && stored.Kind == refund.Kind && stored.HuifuID == refund.HuifuID && stored.PaymentReqDate == refund.PaymentReqDate && stored.PaymentReqSeqID == refund.PaymentReqSeqID && stored.SplitChildHFSeqID == refund.SplitChildHFSeqID && stored.State == "S" && stored.Settled {
								settledChildCount++
							}
						}
						if settledChildCount == 0 {
							settledChildCount = 1
						}
						refund.SettledTotalRefAmtFen = child.RefundedFen
						refund.SettledTotalRefFeeFen = child.RefundedFeeFen
						refund.SettledRefCut = settledChildCount
					}
				} else {
					payment.RefundedFen += refund.OrdAmtFen
					payment.RefundableFen -= refund.OrdAmtFen
					payment.RefundedAmt = formatFen(payment.RefundedFen)
					payment.RefundableAmt = formatFen(payment.RefundableFen)
					parentScopeRefundedFen := int64(0)
					settledCount := 0
					for _, stored := range a.allRefundsLocked() {
						if stored != nil && stored.Kind == refund.Kind && stored.HuifuID == refund.HuifuID && stored.PaymentReqDate == refund.PaymentReqDate && stored.PaymentReqSeqID == refund.PaymentReqSeqID && stored.SplitChildHFSeqID == "" && stored.State == "S" && stored.Settled {
							parentScopeRefundedFen += stored.OrdAmtFen
							settledCount++
						}
					}
					parentScopeRefundedFen += refund.OrdAmtFen
					settledCount++
					if kind == "aggregation" || (kind == "hosting" && !a.r4BundleCompat) {
						orgFeeFen := refund.PaymentFeeFen
						if orgFeeFen == 0 {
							if kind == "aggregation" {
								orgFeeFen = queryFeeFenFromFen(paymentTransAmtFen(*payment))
							} else {
								orgFeeFen = hostingQueryFeeFen(*payment)
							}
							refund.PaymentFeeFen = orgFeeFen
						}
						feeFen := settlementRefundFeeFen(payment, parentScopeRefundedFen, payment.RefundedFeeFen, paymentTransAmtFen(*payment), orgFeeFen)
						payment.RefundedFeeFen += feeFen
						refund.FeeAmtFen = feeFen
						refund.FeeAmt = formatFen(feeFen)
					}
					refund.Settled = true
					refund.SettledTotalRefAmtFen = parentScopeRefundedFen
					refund.SettledTotalRefFeeFen = payment.RefundedFeeFen
					refund.SettledRefCut = settledCount
				}
			}
		}
		if refund.Settled && refund.FinishTime == "" {
			refund.FinishTime = a.currentDateTimeLocked()
		}
	}
	justSettled := !prevSettled && (refund.Settled || prevState != "S" && refund.State == "S")
	refundCopy := cloneRefundSnapshotLocked(refund)
	if refundCopy.PaymentPartyOrderID == "" || refundCopy.PaymentOutTransID == "" {
		if payment := a.lookupPaymentByTupleLocked(kind, refund.HuifuID, refund.PaymentReqDate, refund.PaymentReqSeqID); payment != nil {
			if refundCopy.PaymentPartyOrderID == "" {
				refundCopy.PaymentPartyOrderID = paymentPartyOrderID(*payment)
			}
			if refundCopy.PaymentOutTransID == "" {
				refundCopy.PaymentOutTransID = paymentOutTransID(*payment)
			}
			if refundCopy.PaymentOutOrdID == "" {
				refundCopy.PaymentOutOrdID = payment.OutOrdID
			}
		}
	}
	queryDetails := map[string]any{
		"kind":               kind,
		"huifu_id":           refundCopy.HuifuID,
		"req_date":           refundCopy.ReqDate,
		"state":              refundCopy.State,
		"query_count":        refundCopy.QueryCount,
		"org_hf_seq_id":      refundCopy.PaymentHFSeqID,
		"org_party_order_id": refundCopy.PaymentPartyOrderID,
	}
	if refundCopy.SplitChildHFSeqID != "" {
		queryDetails["split_child_hf_seq_id"] = refundCopy.SplitChildHFSeqID
		queryDetails["split_child_party_order_id"] = refundCopy.SplitChildPartyOrderID
		if refundCopy.SplitChildPayType != "" {
			queryDetails["split_child_pay_type"] = refundCopy.SplitChildPayType
		}
	}
	a.recordLocked("refund.query", r.URL.Path, refundCopy.ReqSeqID, queryDetails)
	if justSettled {
		settledDetails := map[string]any{
			"kind":               kind,
			"huifu_id":           refundCopy.HuifuID,
			"req_date":           refundCopy.ReqDate,
			"payment_req_seq_id": refundCopy.PaymentReqSeqID,
			"org_hf_seq_id":      refundCopy.PaymentHFSeqID,
			"org_party_order_id": refundCopy.PaymentPartyOrderID,
		}
		if refundCopy.SplitChildHFSeqID != "" {
			settledDetails["split_child_hf_seq_id"] = refundCopy.SplitChildHFSeqID
			settledDetails["split_child_party_order_id"] = refundCopy.SplitChildPartyOrderID
			if refundCopy.SplitChildPayType != "" {
				settledDetails["split_child_pay_type"] = refundCopy.SplitChildPayType
			}
		}
		a.recordLocked("refund.settled", r.URL.Path, refundCopy.ReqSeqID, settledDetails)
	}
	a.mu.Unlock()
	if refundCopy.State == "S" {
		a.maybeNotifyRefund(refundCopy.Kind, refundCopy.HuifuID, refundCopy.ReqDate, refundCopy.ReqSeqID)
		a.maybeWebhookRefund(refundCopy.Kind, refundCopy.HuifuID, refundCopy.ReqDate, refundCopy.ReqSeqID)
	}
	a.writeGatewayData(w, refundQueryResponseWithCompat(refundCopy, env.Data, a.r4BundleCompat))
}

func (a *App) handleClose(w http.ResponseWriter, r *http.Request, kind, endpoint string) {
	env, ok := a.readGatewayEnvelope(w, r, endpoint)
	if !ok {
		return
	}
	if missing := missingFields(env.Data, []string{"req_date", "req_seq_id", "huifu_id", "org_req_date"}); len(missing) > 0 {
		a.writeGatewayData(w, localError("LS000002", "missing required data: "+strings.Join(missing, ",")))
		return
	}
	reqDate := stringValue(env.Data["req_date"])
	reqSeqID := stringValue(env.Data["req_seq_id"])
	huifuID := stringValue(env.Data["huifu_id"])
	digest, err := dataDigest(env.Data)
	if err != nil {
		a.writeGatewayData(w, localError("LS000005", "request digest failed"))
		return
	}
	a.mu.Lock()
	if closeOp := a.lookupCloseByTupleLocked(kind, huifuID, reqDate, reqSeqID); closeOp != nil {
		closeCopy := *closeOp
		paymentCopy := Payment{State: ""}
		if payment := a.lookupPaymentByTupleLocked(kind, closeOp.HuifuID, closeOp.PaymentReqDate, closeOp.PaymentReqSeqID); payment != nil {
			paymentCopy = *payment
		}
		a.mu.Unlock()
		if closeCopy.ProductID != "" && closeCopy.ProductID != env.ProductID {
			a.record("idempotency.conflict", r.URL.Path, reqSeqID, map[string]any{"kind": kind, "entity": "close", "want_product_id": closeCopy.ProductID, "got_product_id": env.ProductID})
			a.writeGatewayData(w, localError("LS000006", "idempotency conflict: same close req_seq_id used with different product_id"))
			return
		}
		if closeCopy.RequestDigest != digest {
			a.record("idempotency.conflict", r.URL.Path, reqSeqID, map[string]any{"kind": kind, "entity": "close"})
			a.writeGatewayData(w, localError("LS000006", "idempotency conflict: same close req_seq_id with different payload"))
			return
		}
		a.record("close.idempotent_replay", r.URL.Path, reqSeqID, map[string]any{"kind": kind, "state": closeCopy.State})
		a.writeGatewayData(w, closeAcceptedResponse(closeCopy, paymentCopy))
		return
	}
	payment, err := a.findCloseOriginalPaymentLocked(kind, env.Data)
	if err != nil {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000004", err.Error()))
		return
	}
	if payment.ProductID != "" && payment.ProductID != env.ProductID {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS000008", "product_id does not match original payment"))
		return
	}
	existingClose := a.lookupCloseForPaymentLocked(payment)
	if payment.State == "S" || payment.State == "F" || (existingClose != nil && (existingClose.State == "S" || existingClose.State == "F")) {
		a.mu.Unlock()
		if a.r4BundleCompat {
			a.writeGatewayData(w, localError("LS200004", "terminal payment cannot be closed"))
			return
		}
		if kind == "aggregation" {
			a.writeGatewayData(w, localError("23000000", "原订单已为终态，无法发起关单操作"))
			return
		}
		a.writeGatewayData(w, localError("30000001", "原交易已经终态，不允许关单"))
		return
	}
	if kind == "aggregation" && !a.r4BundleCompat && strings.HasPrefix(strings.ToUpper(payment.TradeType), "U_") {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("23000004", "原订单为银联二维码交易，不支持关单"))
		return
	}
	scenario := strings.ToUpper(strings.TrimSpace(r.Header.Get("jpt-x-sandbox-scenario")))
	if kind == "aggregation" && !a.r4BundleCompat && (scenario == "CLOSE-WITHIN-ONE-MINUTE" || (a.enforceCloseMinAge && !payment.CreatedAt.IsZero() && a.currentTimeLocked().UTC().Sub(payment.CreatedAt) < time.Minute)) {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("20000001", "不允许关闭一分钟以内的订单"))
		return
	}
	if existingClose != nil {
		a.mu.Unlock()
		a.writeGatewayData(w, localError("LS200005", "close operation already exists for original payment"))
		return
	}
	closeOp := &CloseOperation{
		Kind:            kind,
		ProductID:       env.ProductID,
		HuifuID:         huifuID,
		ReqDate:         reqDate,
		ReqSeqID:        reqSeqID,
		PaymentReqSeqID: payment.ReqSeqID,
		PaymentReqDate:  payment.ReqDate,
		PaymentHFSeqID:  payment.HFSeqID,
		NotifyURL:       payment.NotifyURL,
		State:           "P",
		RequestDigest:   digest,
		BusinessVariant: payment.BusinessVariant,
		ChannelResponse: copyMap(payment.ChannelResponse),
	}
	if kind == "hosting" {
		closeOp.State = "S"
		payment.State = "F"
	}
	a.storeCloseLocked(payment, closeOp)
	closeCopy := *closeOp
	paymentCopy := *payment
	a.mu.Unlock()
	a.record("close.accepted", r.URL.Path, closeCopy.ReqSeqID, map[string]any{"kind": kind, "huifu_id": closeCopy.HuifuID, "req_date": closeCopy.ReqDate, "state": closeCopy.State, "payment_req_seq_id": closeCopy.PaymentReqSeqID})
	if closeCopy.State == "S" {
		a.maybeNotifyClose(closeCopy.Kind, closeCopy.HuifuID, closeCopy.ReqDate, closeCopy.ReqSeqID)
		a.maybeWebhookClose(closeCopy.Kind, closeCopy.HuifuID, closeCopy.ReqDate, closeCopy.ReqSeqID)
	}
	a.writeGatewayData(w, closeAcceptedResponse(closeCopy, paymentCopy))
}

func (a *App) advanceAggregationCloseLocked(payment *Payment, closeOp *CloseOperation) {
	if closeOp == nil {
		return
	}
	closeOp.QueryCount++
	if closeOp.State != "P" || closeOp.QueryCount < 2 {
		return
	}
	// Once a payment has reached terminal success S, a pending close must fail rather than overwriting S to F.
	if payment != nil && payment.State == "S" {
		closeOp.State = "F"
		return
	}
	closeOp.State = "S"
	if payment != nil {
		payment.State = "F"
	}
}

func (a *App) advanceHostingCloseLocked(payment *Payment) string {
	closeOp := a.lookupCloseForPaymentLocked(payment)
	if closeOp == nil {
		return ""
	}
	closeOp.QueryCount++
	if closeOp.State == "P" {
		if payment != nil && payment.State == "S" {
			closeOp.State = "F"
		} else {
			closeOp.State = "S"
			if payment != nil {
				payment.State = "F"
			}
		}
	}
	return closeOp.State
}

func (a *App) lookupRefundByTupleLocked(kind, huifuID, reqDate, reqSeqID string) *RefundOperation {
	if a.refundByTuple == nil || reqSeqID == "" || reqDate == "" || huifuID == "" {
		return nil
	}
	return a.refundByTuple[paymentTupleKey(kind, huifuID, reqDate, reqSeqID)]
}

func (a *App) storeRefundLocked(refund *RefundOperation) {
	if refund == nil {
		return
	}
	if a.refundByTuple == nil {
		a.refundByTuple = map[string]*RefundOperation{}
	}
	tKey := paymentTupleKey(refund.Kind, refund.HuifuID, refund.ReqDate, refund.ReqSeqID)
	a.refundByTuple[tKey] = refund
}

func (a *App) allRefundsLocked() []*RefundOperation {
	out := make([]*RefundOperation, 0, len(a.refundByTuple))
	for _, rf := range a.refundByTuple {
		if rf != nil {
			out = append(out, rf)
		}
	}
	sortRefunds(out)
	return out
}

func sortRefunds(items []*RefundOperation) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			aKey := paymentTupleKey(items[j-1].Kind, items[j-1].HuifuID, items[j-1].ReqDate, items[j-1].ReqSeqID)
			bKey := paymentTupleKey(items[j].Kind, items[j].HuifuID, items[j].ReqDate, items[j].ReqSeqID)
			if aKey <= bKey {
				break
			}
			items[j-1], items[j] = items[j], items[j-1]
		}
	}
}

func (a *App) lookupCloseByTupleLocked(kind, huifuID, reqDate, reqSeqID string) *CloseOperation {
	if a.closeByTuple == nil || reqSeqID == "" || reqDate == "" || huifuID == "" {
		return nil
	}
	return a.closeByTuple[paymentTupleKey(kind, huifuID, reqDate, reqSeqID)]
}

func (a *App) lookupCloseForPaymentLocked(payment *Payment) *CloseOperation {
	if payment == nil || a.closeByPayKey == nil {
		return nil
	}
	if cKey, ok := a.closeByPayKey[paymentTupleKey(payment.Kind, payment.HuifuID, payment.ReqDate, payment.ReqSeqID)]; ok {
		return a.closeByTuple[cKey]
	}
	return nil
}

func (a *App) storeCloseLocked(payment *Payment, closeOp *CloseOperation) {
	if closeOp == nil {
		return
	}
	if a.closeByTuple == nil {
		a.closeByTuple = map[string]*CloseOperation{}
	}
	if a.closeByPayKey == nil {
		a.closeByPayKey = map[string]string{}
	}
	cKey := paymentTupleKey(closeOp.Kind, closeOp.HuifuID, closeOp.ReqDate, closeOp.ReqSeqID)
	a.closeByTuple[cKey] = closeOp
	if payment != nil {
		pKey := paymentTupleKey(payment.Kind, payment.HuifuID, payment.ReqDate, payment.ReqSeqID)
		a.closeByPayKey[pKey] = cKey
	}
}

func (a *App) allClosesLocked() []*CloseOperation {
	out := make([]*CloseOperation, 0, len(a.closeByTuple))
	for _, cl := range a.closeByTuple {
		if cl != nil {
			out = append(out, cl)
		}
	}
	sortCloses(out)
	return out
}

func sortCloses(items []*CloseOperation) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			aKey := paymentTupleKey(items[j-1].Kind, items[j-1].HuifuID, items[j-1].ReqDate, items[j-1].ReqSeqID)
			bKey := paymentTupleKey(items[j].Kind, items[j].HuifuID, items[j].ReqDate, items[j].ReqSeqID)
			if aKey <= bKey {
				break
			}
			items[j-1], items[j] = items[j], items[j-1]
		}
	}
}

func (a *App) findRefundOriginalPaymentLocked(kind string, data map[string]any) (*Payment, error) {
	payment, _, err := a.findRefundOriginalTargetLocked(kind, data)
	return payment, err
}

func (a *App) findRefundOriginalTargetLocked(kind string, data map[string]any) (*Payment, *SplitpayChild, error) {
	huifuID := stringValue(data["huifu_id"])
	orgReqDate := stringValue(data["org_req_date"])
	hfSeqID := stringValue(data["org_hf_seq_id"])
	partyOrderID := stringValue(data["org_party_order_id"])
	orgReqSeqID := stringValue(data["org_req_seq_id"])
	if hfSeqID == "" && partyOrderID == "" && orgReqSeqID == "" {
		return nil, nil, errors.New("requires org_req_date and org_req_seq_id, org_hf_seq_id, or org_party_order_id")
	}

	var matchedParent *Payment
	var childParent *Payment
	var matchedChild *SplitpayChild

	if hfSeqID != "" {
		p := a.lookupPaymentByHFLocked(kind, hfSeqID)
		if p != nil {
			if p.HuifuID != huifuID || p.ReqDate != orgReqDate {
				return nil, nil, errors.New("unknown org_req_date + org_hf_seq_id")
			}
			matchedParent = p
		} else if kind == "hosting" {
			cp, cc, err := a.findHostingSplitChildByHFLocked(huifuID, orgReqDate, hfSeqID)
			if err != nil || cp == nil || cc == nil {
				return nil, nil, errors.New("unknown org_req_date + org_hf_seq_id")
			}
			childParent = cp
			matchedChild = cc
		} else {
			return nil, nil, errors.New("unknown org_req_date + org_hf_seq_id")
		}
	}
	if partyOrderID != "" {
		p, err := a.findPaymentObjByPartyOrderIDLocked(kind, huifuID, orgReqDate, partyOrderID)
		if err == nil {
			if matchedChild != nil {
				return nil, nil, errors.New("conflicting original payment locators")
			}
			if matchedParent != nil && matchedParent != p {
				return nil, nil, errors.New("conflicting original payment locators")
			}
			matchedParent = p
		} else if kind == "hosting" {
			cp, cc, cerr := a.findHostingSplitChildByPartyLocked(huifuID, orgReqDate, partyOrderID)
			if cerr != nil || cp == nil || cc == nil {
				return nil, nil, errors.New("unknown org_req_date + org_party_order_id")
			}
			if matchedParent != nil {
				return nil, nil, errors.New("conflicting original payment locators")
			}
			if matchedChild != nil && (childParent != cp || matchedChild.OrgHFSeqID != cc.OrgHFSeqID) {
				return nil, nil, errors.New("conflicting original payment locators")
			}
			childParent = cp
			matchedChild = cc
		} else {
			return nil, nil, errors.New("unknown org_req_date + org_party_order_id")
		}
	}
	if orgReqSeqID != "" {
		p := a.lookupPaymentByTupleLocked(kind, huifuID, orgReqDate, orgReqSeqID)
		if p == nil {
			return nil, nil, errors.New("unknown org_req_date + org_req_seq_id")
		}
		if matchedChild != nil {
			if childParent != p {
				return nil, nil, errors.New("conflicting original payment locators")
			}
			return childParent, matchedChild, nil
		}
		if matchedParent != nil && matchedParent != p {
			return nil, nil, errors.New("conflicting original payment locators")
		}
		matchedParent = p
	}
	if matchedChild != nil {
		return childParent, matchedChild, nil
	}
	return matchedParent, nil, nil
}

func isDeclaredSplitpayPayment(payment *Payment) bool {
	return payment != nil && payment.Kind == "hosting" && strings.EqualFold(strings.TrimSpace(payment.SplitPayFlag), "Y")
}

func clonePaymentSnapshotLocked(payment *Payment) Payment {
	if payment == nil {
		return Payment{}
	}
	cp := *payment
	if len(payment.HostingTransTypes) > 0 {
		cp.HostingTransTypes = append([]string(nil), payment.HostingTransTypes...)
	}
	if len(payment.MergeSubOrders) > 0 {
		cp.MergeSubOrders = append([]MergeSubOrder(nil), payment.MergeSubOrders...)
	}
	if len(payment.SplitChildren) > 0 {
		children := make([]SplitpayChild, len(payment.SplitChildren))
		for i, child := range payment.SplitChildren {
			if len(child.ChannelResponse) > 0 {
				child.ChannelResponse = deepCopyJSONMap(child.ChannelResponse)
			}
			children[i] = child
		}
		cp.SplitChildren = children
	}
	if len(payment.TxMetadata) > 0 {
		cp.TxMetadata = deepCopyJSONMap(payment.TxMetadata)
	}
	if len(payment.ChannelResponse) > 0 {
		cp.ChannelResponse = deepCopyJSONMap(payment.ChannelResponse)
	}
	return cp
}

func cloneRefundSnapshotLocked(refund *RefundOperation) RefundOperation {
	if refund == nil {
		return RefundOperation{}
	}
	cp := *refund
	if len(refund.MergeRefundSubs) > 0 {
		cp.MergeRefundSubs = append([]MergeRefundSub(nil), refund.MergeRefundSubs...)
	}
	if len(refund.AcctSplitBunch) > 0 {
		cp.AcctSplitBunch = deepCopyJSONMap(refund.AcctSplitBunch)
	}
	if len(refund.ChannelResponse) > 0 {
		cp.ChannelResponse = deepCopyJSONMap(refund.ChannelResponse)
	}
	return cp
}

func findSplitChildByHFLocked(payment *Payment, orgHFSeqID string) *SplitpayChild {
	if payment == nil || orgHFSeqID == "" {
		return nil
	}
	for i := range payment.SplitChildren {
		if payment.SplitChildren[i].OrgHFSeqID == orgHFSeqID {
			return &payment.SplitChildren[i]
		}
	}
	return nil
}

func (a *App) findHostingSplitChildByHFLocked(huifuID, orgReqDate, hfSeqID string) (*Payment, *SplitpayChild, error) {
	if huifuID == "" || orgReqDate == "" || hfSeqID == "" || a.splitChildByHF == nil {
		return nil, nil, errors.New("unknown splitpay child org_hf_seq_id")
	}
	var matchedParent *Payment
	var matchedChild *SplitpayChild
	matches := 0
	for _, p := range a.splitChildByHF[hfSeqID] {
		if p == nil || p.Kind != "hosting" || strings.EqualFold(p.MergePayFlag, "Y") || p.HuifuID != huifuID || p.ReqDate != orgReqDate {
			continue
		}
		if child := findSplitChildByHFLocked(p, hfSeqID); child != nil {
			matchedParent = p
			matchedChild = child
			matches++
		}
	}
	if matches > 1 {
		return nil, nil, errors.New("ambiguous splitpay child org_hf_seq_id")
	}
	if matchedParent == nil || matchedChild == nil {
		return nil, nil, errors.New("unknown splitpay child org_hf_seq_id")
	}
	return matchedParent, matchedChild, nil
}

func (a *App) findHostingSplitChildByPartyLocked(huifuID, orgReqDate, partyOrderID string) (*Payment, *SplitpayChild, error) {
	if huifuID == "" || orgReqDate == "" || partyOrderID == "" || a.splitChildByParty == nil {
		return nil, nil, errors.New("unknown splitpay child org_party_order_id")
	}
	var matchedParent *Payment
	var matchedChild *SplitpayChild
	matches := 0
	for _, p := range a.splitChildByParty[partyOrderID] {
		if p == nil || p.Kind != "hosting" || strings.EqualFold(p.MergePayFlag, "Y") || p.HuifuID != huifuID || p.ReqDate != orgReqDate {
			continue
		}
		for i := range p.SplitChildren {
			if p.SplitChildren[i].PartyOrderID == partyOrderID {
				matchedParent = p
				matchedChild = &p.SplitChildren[i]
				matches++
			}
		}
	}
	if matches > 1 {
		return nil, nil, errors.New("ambiguous splitpay child org_party_order_id")
	}
	if matchedParent == nil || matchedChild == nil {
		return nil, nil, errors.New("unknown splitpay child org_party_order_id")
	}
	return matchedParent, matchedChild, nil
}

func (a *App) findCloseOriginalPaymentLocked(kind string, data map[string]any) (*Payment, error) {
	huifuID := stringValue(data["huifu_id"])
	orgReqDate := stringValue(data["org_req_date"])
	hfSeqID := stringValue(data["org_hf_seq_id"])
	orgReqSeqID := stringValue(data["org_req_seq_id"])

	if kind == "aggregation" && hfSeqID != "" {
		p := a.lookupPaymentByHFLocked(kind, hfSeqID)
		if p == nil || p.HuifuID != huifuID || p.ReqDate != orgReqDate {
			return nil, errors.New("unknown org_req_date + org_hf_seq_id")
		}
		if orgReqSeqID != "" && p.ReqSeqID != orgReqSeqID {
			return nil, errors.New("conflicting original payment locators")
		}
		return p, nil
	}
	if orgReqSeqID == "" || orgReqDate == "" {
		if kind == "aggregation" {
			return nil, errors.New("requires org_req_date and org_req_seq_id or org_hf_seq_id")
		}
		return nil, errors.New("requires org_req_date and org_req_seq_id")
	}
	p := a.lookupPaymentByTupleLocked(kind, huifuID, orgReqDate, orgReqSeqID)
	if p == nil {
		return nil, errors.New("unknown org_req_date + org_req_seq_id")
	}
	return p, nil
}

func (a *App) findPaymentObjByPartyOrderIDLocked(kind, huifuID, reqDate, partyOrderID string) (*Payment, error) {
	var matched *Payment
	matches := 0
	for _, payment := range a.allPaymentsLocked() {
		if payment == nil || payment.Kind != kind {
			continue
		}
		if huifuID != "" && payment.HuifuID != huifuID {
			continue
		}
		if reqDate != "" && payment.ReqDate != reqDate {
			continue
		}
		if kind == "hosting" && hostingPartyOrderID(*payment) == partyOrderID {
			matched = payment
			matches++
		}
		if kind == "aggregation" && aggregationPartyOrderID(*payment) == partyOrderID {
			matched = payment
			matches++
		}
	}
	if matches > 1 {
		return nil, errors.New("ambiguous party_order_id; specify huifu_id and org_req_date")
	}
	if matched != nil {
		return matched, nil
	}
	return nil, errors.New("unknown party_order_id")
}

func (a *App) findRefundLocked(kind string, data map[string]any) (*RefundOperation, error) {
	huifuID := stringValue(data["huifu_id"])
	reqDate := stringValue(data["org_req_date"])
	hfSeqID := stringValue(data["org_hf_seq_id"])
	merOrdID := stringValue(data["mer_ord_id"])
	reqSeqID := stringValue(data["org_req_seq_id"])

	if hfSeqID != "" {
		var matched *RefundOperation
		matches := 0
		for _, rf := range a.allRefundsLocked() {
			if rf.Kind == kind && rf.HuifuID == huifuID && rf.HFSeqID == hfSeqID {
				matched = rf
				matches++
			}
		}
		if matches > 1 {
			return nil, errors.New("ambiguous refund org_hf_seq_id")
		}
		if matched == nil {
			return nil, errors.New("unknown refund org_hf_seq_id")
		}
		if (kind == "hosting" || reqDate != "") && matched.ReqDate != reqDate {
			return nil, errors.New("unknown refund org_req_date + org_hf_seq_id")
		}
		if reqSeqID != "" && matched.ReqSeqID != reqSeqID {
			return nil, errors.New("conflicting refund locators: org_hf_seq_id and org_req_seq_id")
		}
		if kind == "aggregation" && merOrdID != "" && matched.MerOrdID != merOrdID {
			return nil, errors.New("conflicting refund locators: org_hf_seq_id and mer_ord_id")
		}
		return matched, nil
	}
	if kind == "aggregation" && merOrdID != "" {
		if !a.r4BundleCompat && reqDate == "" {
			return nil, errors.New("missing required data: org_req_date")
		}
		var matched *RefundOperation
		matches := 0
		for _, rf := range a.allRefundsLocked() {
			if rf.Kind == kind && rf.HuifuID == huifuID && rf.MerOrdID == merOrdID && (reqDate == "" || rf.ReqDate == reqDate) {
				matched = rf
				matches++
			}
		}
		if matches > 1 {
			return nil, errors.New("ambiguous refund mer_ord_id across dates; specify org_req_date")
		}
		if matched == nil {
			return nil, errors.New("unknown refund mer_ord_id")
		}
		if reqSeqID != "" && matched.ReqSeqID != reqSeqID {
			return nil, errors.New("conflicting refund locators: mer_ord_id and org_req_seq_id")
		}
		return matched, nil
	}
	if reqSeqID == "" {
		if kind == "hosting" {
			return nil, errors.New("refund query requires org_hf_seq_id or org_req_seq_id")
		}
		return nil, errors.New("refund query requires org_hf_seq_id, mer_ord_id, or org_req_seq_id")
	}
	if kind == "aggregation" && !a.r4BundleCompat && reqDate == "" {
		return nil, errors.New("missing required data: org_req_date")
	}
	var matched *RefundOperation
	if reqDate != "" {
		matched = a.lookupRefundByTupleLocked(kind, huifuID, reqDate, reqSeqID)
	} else {
		matches := 0
		for _, rf := range a.allRefundsLocked() {
			if rf.Kind == kind && rf.HuifuID == huifuID && rf.ReqSeqID == reqSeqID {
				matched = rf
				matches++
			}
		}
		if matches > 1 {
			return nil, errors.New("ambiguous refund org_req_seq_id across dates; specify org_req_date")
		}
	}
	if matched == nil {
		return nil, errors.New("unknown refund org_req_seq_id")
	}
	if (kind == "hosting" || reqDate != "") && matched.ReqDate != reqDate {
		return nil, errors.New("unknown refund org_req_date + org_req_seq_id")
	}
	return matched, nil
}

func hasRefundQueryLocator(data map[string]any) bool {
	return stringValue(data["org_hf_seq_id"]) != "" || stringValue(data["mer_ord_id"]) != "" || stringValue(data["org_req_seq_id"]) != ""
}

func paymentTotalFenLocked(payment *Payment) int64 {
	if payment == nil {
		return 0
	}
	if payment.TransAmtFen > 0 {
		return payment.TransAmtFen
	}
	if payment.TransAmt != "" {
		if parsed, err := parseAmountFen(payment.TransAmt); err == nil {
			return parsed
		}
	}
	return 0
}

func childTotalFenLocked(child *SplitpayChild) int64 {
	if child == nil {
		return 0
	}
	if child.TransAmtFen > 0 {
		return child.TransAmtFen
	}
	if child.TransAmt != "" {
		if parsed, err := parseAmountFen(child.TransAmt); err == nil {
			return parsed
		}
	}
	return 0
}

func (a *App) pendingRefundFenLocked(payment *Payment) int64 {
	if payment == nil {
		return 0
	}
	total := int64(0)
	for _, refund := range a.refundByTuple {
		if refund != nil && refund.Kind == payment.Kind && refund.HuifuID == payment.HuifuID && refund.PaymentReqDate == payment.ReqDate && refund.PaymentReqSeqID == payment.ReqSeqID && refund.State == "P" && refund.OrdAmtFen > 0 {
			total += refund.OrdAmtFen
		}
	}
	return total
}

func (a *App) pendingRefundFenByPaymentLocked() map[string]int64 {
	pending := make(map[string]int64)
	for _, refund := range a.refundByTuple {
		if refund == nil || refund.State != "P" || refund.OrdAmtFen <= 0 {
			continue
		}
		key := paymentTupleKey(refund.Kind, refund.HuifuID, refund.PaymentReqDate, refund.PaymentReqSeqID)
		pending[key] += refund.OrdAmtFen
	}
	return pending
}

func (a *App) pendingChildRefundFenLocked(payment *Payment, childHFSeqID string) int64 {
	if payment == nil || childHFSeqID == "" {
		return 0
	}
	total := int64(0)
	for _, refund := range a.refundByTuple {
		if refund != nil && refund.Kind == payment.Kind && refund.HuifuID == payment.HuifuID && refund.PaymentReqDate == payment.ReqDate && refund.PaymentReqSeqID == payment.ReqSeqID && refund.SplitChildHFSeqID == childHFSeqID && refund.State == "P" && refund.OrdAmtFen > 0 {
			total += refund.OrdAmtFen
		}
	}
	return total
}

// settledRefundableFenForPayment 计算已结算差额（分）：仅 S 态原交易扣除已结算 RefundedFen，非 S 态返回 0。
func settledRefundableFenForPayment(payment *Payment) int64 {
	if payment == nil || payment.State != "S" {
		return 0
	}
	settled := paymentTotalFenLocked(payment) - payment.RefundedFen
	if settled < 0 {
		return 0
	}
	return settled
}

// availableRefundFenFromPending 基于同一锁快照下的已结算差额与在途 P 预留计算此刻可新申请的退款上限（分）。
func availableRefundFenFromPending(payment *Payment, pendingFen int64) int64 {
	settled := settledRefundableFenForPayment(payment)
	if settled <= 0 {
		return 0
	}
	avail := settled - pendingFen
	if avail < 0 {
		return 0
	}
	return avail
}

// availableRefundFenLocked 在同一锁快照下计算此刻可新申请的退款上限（分）。
// 仅 S 态原交易可退，扣除已结算 RefundedFen 与全部合法 P 态在途预留，结果不低于 0。
func (a *App) availableRefundFenLocked(payment *Payment) int64 {
	if payment == nil || payment.State != "S" {
		return 0
	}
	return availableRefundFenFromPending(payment, a.pendingRefundFenLocked(payment))
}

// availableChildRefundFenLocked 在同一锁快照下计算拆单子交易此刻可新申请的退款上限（分），
// 同时受父单共享可退额度与该子单自身已结算/在途预留上限约束，结果不低于 0。
func (a *App) availableChildRefundFenLocked(payment *Payment, child *SplitpayChild) int64 {
	if payment == nil || child == nil || payment.State != "S" {
		return 0
	}
	parentAvail := a.availableRefundFenLocked(payment)
	childAvail := childTotalFenLocked(child) - child.RefundedFen - a.pendingChildRefundFenLocked(payment, child.OrgHFSeqID)
	if childAvail < parentAvail {
		parentAvail = childAvail
	}
	if parentAvail < 0 {
		return 0
	}
	return parentAvail
}

type aggregationRefundSplitDetail struct {
	HuifuID        string
	DivFen         int64
	ConfirmHFSeqID string
}

type parsedAggregationRefundSplit struct {
	Normalized   map[string]any
	AcctInfos    []aggregationRefundSplitDetail
	ConfirmInfos []aggregationRefundSplitDetail
	TotalFen     int64
}

func parseAggregationRefundAcctSplitBunch(data map[string]any, r4Compat bool) (*parsedAggregationRefundSplit, error) {
	raw, exists := data["acct_split_bunch"]
	if !exists || raw == nil {
		return nil, nil
	}
	var parsed any
	var err error
	if !r4Compat {
		var present bool
		parsed, present, err = parseStrictJSONString("acct_split_bunch", raw)
		if err != nil {
			return nil, err
		}
		if !present {
			return nil, nil
		}
	} else {
		if stringValue(raw) == "" {
			return nil, nil
		}
		parsed, err = parseJSONValue(raw)
		if err != nil {
			return nil, fmt.Errorf("acct_split_bunch must be a valid JSON object string")
		}
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("acct_split_bunch must be a JSON object string")
	}
	out := deepCopyJSONMap(obj)
	result := &parsedAggregationRefundSplit{
		Normalized: out,
	}
	hasDetails := false
	if rawInfos, ok := obj["acct_infos"]; ok && rawInfos != nil {
		items, ok := rawInfos.([]any)
		if !ok {
			return nil, fmt.Errorf("acct_split_bunch.acct_infos must be an array")
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("acct_split_bunch.acct_infos must not be empty")
		}
		normItems := make([]any, 0, len(items))
		details := make([]aggregationRefundSplitDetail, 0, len(items))
		for i, item := range items {
			row, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d] must be an object", i)
			}
			huifuStr, present, err := validateOptionalStringSubfield(row, "huifu_id", fmt.Sprintf("acct_split_bunch.acct_infos[%d].huifu_id", i))
			if err != nil {
				return nil, err
			}
			trimmedHuifu := strings.TrimSpace(huifuStr)
			if !present || trimmedHuifu == "" {
				return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d].huifu_id is required", i)
			}
			divAmtStr, present, err := validateOptionalStringSubfield(row, "div_amt", fmt.Sprintf("acct_split_bunch.acct_infos[%d].div_amt", i))
			if err != nil {
				return nil, err
			}
			if !present || divAmtStr == "" {
				return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d].div_amt is required", i)
			}
			divFen, err := parseStrictTwoDecimalPositiveAmountFen(divAmtStr)
			if err != nil {
				return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d].div_amt invalid: %v", i, err)
			}
			if _, _, err := validateOptionalStringSubfield(row, "acct_id", fmt.Sprintf("acct_split_bunch.acct_infos[%d].acct_id", i)); err != nil {
				return nil, err
			}
			if divFen > math.MaxInt64-result.TotalFen {
				return nil, fmt.Errorf("acct_split_bunch div_amt sum overflow")
			}
			result.TotalFen += divFen
			normRow := deepCopyJSONMap(row)
			normRow["huifu_id"] = trimmedHuifu
			normRow["div_amt"] = formatFen(divFen)
			normItems = append(normItems, normRow)
			details = append(details, aggregationRefundSplitDetail{
				HuifuID: trimmedHuifu,
				DivFen:  divFen,
			})
		}
		out["acct_infos"] = normItems
		result.AcctInfos = details
		hasDetails = true
	}
	if rawConfirm, ok := obj["confirm_acct_infos"]; ok && rawConfirm != nil {
		items, ok := rawConfirm.([]any)
		if !ok {
			return nil, fmt.Errorf("acct_split_bunch.confirm_acct_infos must be an array")
		}
		if len(items) == 0 {
			return nil, fmt.Errorf("acct_split_bunch.confirm_acct_infos must not be empty")
		}
		normItems := make([]any, 0, len(items))
		details := make([]aggregationRefundSplitDetail, 0, len(items))
		for i, item := range items {
			row, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("acct_split_bunch.confirm_acct_infos[%d] must be an object", i)
			}
			confirmID, present, err := validateOptionalStringSubfield(row, "confirm_hf_seq_id", fmt.Sprintf("acct_split_bunch.confirm_acct_infos[%d].confirm_hf_seq_id", i))
			if err != nil {
				return nil, err
			}
			trimmedConfirmID := strings.TrimSpace(confirmID)
			if !present || trimmedConfirmID == "" {
				return nil, fmt.Errorf("acct_split_bunch.confirm_acct_infos[%d].confirm_hf_seq_id is required", i)
			}
			huifuStr, present, err := validateOptionalStringSubfield(row, "huifu_id", fmt.Sprintf("acct_split_bunch.confirm_acct_infos[%d].huifu_id", i))
			if err != nil {
				return nil, err
			}
			trimmedHuifu := strings.TrimSpace(huifuStr)
			if !present || trimmedHuifu == "" {
				return nil, fmt.Errorf("acct_split_bunch.confirm_acct_infos[%d].huifu_id is required", i)
			}
			divAmtStr, present, err := validateOptionalStringSubfield(row, "div_amt", fmt.Sprintf("acct_split_bunch.confirm_acct_infos[%d].div_amt", i))
			if err != nil {
				return nil, err
			}
			if !present || divAmtStr == "" {
				return nil, fmt.Errorf("acct_split_bunch.confirm_acct_infos[%d].div_amt is required", i)
			}
			divFen, err := parseStrictTwoDecimalPositiveAmountFen(divAmtStr)
			if err != nil {
				return nil, fmt.Errorf("acct_split_bunch.confirm_acct_infos[%d].div_amt invalid: %v", i, err)
			}
			if _, _, err := validateOptionalStringSubfield(row, "acct_id", fmt.Sprintf("acct_split_bunch.confirm_acct_infos[%d].acct_id", i)); err != nil {
				return nil, err
			}
			if divFen > math.MaxInt64-result.TotalFen {
				return nil, fmt.Errorf("acct_split_bunch div_amt sum overflow")
			}
			result.TotalFen += divFen
			normRow := deepCopyJSONMap(row)
			normRow["confirm_hf_seq_id"] = trimmedConfirmID
			normRow["huifu_id"] = trimmedHuifu
			normRow["div_amt"] = formatFen(divFen)
			normItems = append(normItems, normRow)
			details = append(details, aggregationRefundSplitDetail{
				HuifuID:        trimmedHuifu,
				DivFen:         divFen,
				ConfirmHFSeqID: trimmedConfirmID,
			})
		}
		out["confirm_acct_infos"] = normItems
		result.ConfirmInfos = details
		hasDetails = true
	}
	if !hasDetails {
		return nil, fmt.Errorf("acct_split_bunch requires non-empty acct_infos or confirm_acct_infos")
	}
	return result, nil
}

func extractSplitReceiversFromRaw(raw any) (map[string]struct{}, bool) {
	if raw == nil {
		return nil, false
	}
	var obj map[string]any
	switch v := raw.(type) {
	case map[string]any:
		obj = v
	case string:
		parsed, err := parseJSONStringObject(v)
		if err != nil {
			return nil, false
		}
		obj = parsed
	default:
		return nil, false
	}
	rawInfos, ok := obj["acct_infos"]
	if !ok || rawInfos == nil {
		return nil, false
	}
	receivers := map[string]struct{}{}
	switch items := rawInfos.(type) {
	case []any:
		for _, item := range items {
			row, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if id := strings.TrimSpace(stringValue(row["huifu_id"])); id != "" {
				receivers[id] = struct{}{}
			}
		}
	case []map[string]any:
		for _, row := range items {
			if id := strings.TrimSpace(stringValue(row["huifu_id"])); id != "" {
				receivers[id] = struct{}{}
			}
		}
	}
	return receivers, len(receivers) > 0
}

func extractOriginalPaymentSplitReceivers(payment *Payment) (map[string]struct{}, bool) {
	if payment == nil {
		return nil, false
	}
	if isDeclaredWechatSplitpayPayment(payment) {
		return nil, false
	}
	var raw any
	var ok bool
	if len(payment.TxMetadata) > 0 {
		raw, ok = payment.TxMetadata["acct_split_bunch"]
	}
	if (!ok || raw == nil) && payment.Kind == "hosting" && len(payment.ChannelResponse) > 0 {
		raw, ok = payment.ChannelResponse["acct_split_bunch"]
	}
	if !ok || raw == nil {
		return nil, false
	}
	return extractSplitReceiversFromRaw(raw)
}

func validateAggregationRefundSplitAgainstOriginalPayment(payment *Payment, split *parsedAggregationRefundSplit) error {
	if split == nil {
		return nil
	}
	origReceivers, hasOrigSplit := extractOriginalPaymentSplitReceivers(payment)
	if len(split.AcctInfos) > 0 {
		if !hasOrigSplit {
			return businessValidationError{code: "23000004", msg: "分账串信息与原交易不匹配"}
		}
		for _, detail := range split.AcctInfos {
			if _, ok := origReceivers[detail.HuifuID]; !ok {
				return businessValidationError{code: "23000004", msg: "分账串信息与原交易不匹配"}
			}
		}
	}
	if len(split.ConfirmInfos) > 0 {
		if payment == nil || effectiveDelayAcctFlag(*payment) != "Y" {
			return businessValidationError{code: "23000004", msg: "分账串信息与原交易不匹配"}
		}
		if hasOrigSplit {
			for _, detail := range split.ConfirmInfos {
				if _, ok := origReceivers[detail.HuifuID]; !ok {
					return businessValidationError{code: "23000004", msg: "分账串信息与原交易不匹配"}
				}
			}
		}
	}
	return nil
}

func aggregationRefundFeeString(refund RefundOperation) string {
	if refund.FeeAmt != "" {
		return refund.FeeAmt
	}
	if refund.FeeAmtFen > 0 {
		return formatFen(refund.FeeAmtFen)
	}
	if refund.PaymentFeeFen > 0 && refund.OrdAmtFen > 0 {
		return formatFen(queryFeeFenFromFen(refund.OrdAmtFen))
	}
	return formatFen(queryFeeFen(refund.OrdAmt))
}

func parseStrictDecimalAmountField(field string, raw any, maxLen int) (string, int64, error) {
	str, ok := raw.(string)
	if !ok {
		return "", 0, fmt.Errorf("%s must be a string", field)
	}
	if maxLen > 0 && len(str) > maxLen {
		return "", 0, fmt.Errorf("%s exceeds maximum length %d", field, maxLen)
	}
	if !kacAmountPattern.MatchString(str) {
		return "", 0, fmt.Errorf("%s must be a positive decimal string with exactly 2 decimal places", field)
	}
	fen, err := parseAmountFen(str)
	if err != nil {
		return "", 0, err
	}
	return str, fen, nil
}

func parseStrictRefundOrdAmt(raw any) (string, int64, error) {
	return parseStrictDecimalAmountField("ord_amt", raw, 14)
}

func validateAggregationRefundCombinedPayData(data map[string]any, r4Compat bool) error {
	if r4Compat {
		return nil
	}
	raw, exists := data["combinedpay_data"]
	if !exists || raw == nil {
		return nil
	}
	parsed, present, err := parseStrictJSONString("combinedpay_data", raw)
	if err != nil {
		return err
	}
	if !present {
		return nil
	}
	items, ok := parsed.([]any)
	if !ok {
		return fmt.Errorf("combinedpay_data must be a JSON array string")
	}
	if len(items) == 0 {
		return fmt.Errorf("combinedpay_data must not be empty")
	}
	for i, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			return fmt.Errorf("combinedpay_data[%d] must be a JSON object", i)
		}
		huifuStr, present, err := validateOptionalStringSubfield(row, "huifu_id", fmt.Sprintf("combinedpay_data[%d].huifu_id", i))
		if err != nil {
			return err
		}
		if !present || strings.TrimSpace(huifuStr) == "" {
			return fmt.Errorf("combinedpay_data[%d].huifu_id is required", i)
		}
		if utf8.RuneCountInString(huifuStr) > 32 {
			return fmt.Errorf("combinedpay_data[%d].huifu_id exceeds maximum length 32", i)
		}
		userTypeStr, present, err := validateOptionalStringSubfield(row, "user_type", fmt.Sprintf("combinedpay_data[%d].user_type", i))
		if err != nil {
			return err
		}
		if !present || userTypeStr == "" {
			return fmt.Errorf("combinedpay_data[%d].user_type is required", i)
		}
		switch userTypeStr {
		case "channel", "merchant", "agent", "mertomer":
		default:
			return fmt.Errorf("combinedpay_data[%d].user_type must be one of channel, merchant, agent, mertomer", i)
		}
		acctStr, present, err := validateOptionalStringSubfield(row, "acct_id", fmt.Sprintf("combinedpay_data[%d].acct_id", i))
		if err != nil {
			return err
		}
		if !present || strings.TrimSpace(acctStr) == "" {
			return fmt.Errorf("combinedpay_data[%d].acct_id is required", i)
		}
		if utf8.RuneCountInString(acctStr) > 32 {
			return fmt.Errorf("combinedpay_data[%d].acct_id exceeds maximum length 32", i)
		}
		rawAmt, hasAmt := row["amount"]
		if !hasAmt || rawAmt == nil {
			return fmt.Errorf("combinedpay_data[%d].amount is required", i)
		}
		if _, _, err := parseStrictDecimalAmountField(fmt.Sprintf("combinedpay_data[%d].amount", i), rawAmt, 14); err != nil {
			return err
		}
	}
	return nil
}

type parsedHostingRefundSplit struct {
	Normalized map[string]any
	AcctInfos  []aggregationRefundSplitDetail
	TotalFen   int64
}

func parseHostingRefundAcctSplitBunch(data map[string]any, r4Compat bool) (*parsedHostingRefundSplit, error) {
	raw, exists := data["acct_split_bunch"]
	if !exists || raw == nil {
		return nil, nil
	}
	var parsed any
	var err error
	if !r4Compat {
		var present bool
		parsed, present, err = parseStrictJSONString("acct_split_bunch", raw)
		if err != nil {
			return nil, err
		}
		if !present {
			return nil, nil
		}
	} else {
		if stringValue(raw) == "" {
			return nil, nil
		}
		parsed, err = parseJSONValue(raw)
		if err != nil {
			return nil, fmt.Errorf("acct_split_bunch must be a valid JSON object string")
		}
	}
	obj, ok := parsed.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("acct_split_bunch must be a JSON object string")
	}
	rawInfos, ok := obj["acct_infos"]
	if !ok || rawInfos == nil {
		return nil, fmt.Errorf("acct_split_bunch requires non-empty acct_infos")
	}
	items, ok := rawInfos.([]any)
	if !ok {
		return nil, fmt.Errorf("acct_split_bunch.acct_infos must be an array")
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("acct_split_bunch.acct_infos must not be empty")
	}
	normItems := make([]any, 0, len(items))
	details := make([]aggregationRefundSplitDetail, 0, len(items))
	var totalFen int64
	for i, item := range items {
		row, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d] must be an object", i)
		}
		huifuStr, present, err := validateOptionalStringSubfield(row, "huifu_id", fmt.Sprintf("acct_split_bunch.acct_infos[%d].huifu_id", i))
		if err != nil {
			return nil, err
		}
		trimmedHuifu := strings.TrimSpace(huifuStr)
		if !present || trimmedHuifu == "" {
			return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d].huifu_id is required", i)
		}
		divAmtStr, present, err := validateOptionalStringSubfield(row, "div_amt", fmt.Sprintf("acct_split_bunch.acct_infos[%d].div_amt", i))
		if err != nil {
			return nil, err
		}
		if !present || divAmtStr == "" {
			return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d].div_amt is required", i)
		}
		divFen, err := parseStrictTwoDecimalPositiveAmountFen(divAmtStr)
		if err != nil {
			return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d].div_amt invalid: %v", i, err)
		}
		if _, _, err := validateOptionalStringSubfield(row, "acct_id", fmt.Sprintf("acct_split_bunch.acct_infos[%d].acct_id", i)); err != nil {
			return nil, err
		}
		if loanStr, loanPresent, err := validateOptionalStringSubfield(row, "part_loan_amt", fmt.Sprintf("acct_split_bunch.acct_infos[%d].part_loan_amt", i)); err != nil {
			return nil, err
		} else if loanPresent && loanStr != "" {
			if _, err := parseStrictTwoDecimalPositiveAmountFen(loanStr); err != nil {
				return nil, fmt.Errorf("acct_split_bunch.acct_infos[%d].part_loan_amt invalid: %v", i, err)
			}
		}
		if divFen > math.MaxInt64-totalFen {
			return nil, fmt.Errorf("acct_split_bunch div_amt sum overflow")
		}
		totalFen += divFen
		normRow := deepCopyJSONMap(row)
		normRow["huifu_id"] = trimmedHuifu
		normRow["div_amt"] = formatFen(divFen)
		normItems = append(normItems, normRow)
		details = append(details, aggregationRefundSplitDetail{
			HuifuID: trimmedHuifu,
			DivFen:  divFen,
		})
	}
	out := deepCopyJSONMap(obj)
	out["acct_infos"] = normItems
	return &parsedHostingRefundSplit{
		Normalized: out,
		AcctInfos:  details,
		TotalFen:   totalFen,
	}, nil
}

func validateHostingRefundSplitAgainstOriginalPayment(payment *Payment, child *SplitpayChild, split *parsedHostingRefundSplit) error {
	if split == nil || len(split.AcctInfos) == 0 {
		return nil
	}
	var origReceivers map[string]struct{}
	var hasOrigSplit bool
	if child != nil {
		if len(child.ChannelResponse) > 0 {
			origReceivers, hasOrigSplit = extractSplitReceiversFromRaw(child.ChannelResponse["acct_split_bunch"])
		}
	} else {
		origReceivers, hasOrigSplit = extractOriginalPaymentSplitReceivers(payment)
	}
	if !hasOrigSplit {
		return fmt.Errorf("分账串信息与原交易不匹配")
	}
	for _, detail := range split.AcctInfos {
		if _, ok := origReceivers[detail.HuifuID]; !ok {
			return fmt.Errorf("分账串信息与原交易不匹配")
		}
	}
	return nil
}

// Called under the payment lock, after posting principal and before posting the fee.
func settlementRefundFeeFen(payment *Payment, scopePrincipal, scopeFees, originalPrincipal, originalFee int64) int64 {
	fee := proportionalFeeFen(scopePrincipal, originalPrincipal, originalFee) - scopeFees
	remaining := originalFee - scopeFees
	if payment.Kind == "hosting" && len(payment.SplitChildren) > 0 && !isDeclaredSplitpayPayment(payment) {
		// Demo child aliases have separate statements but draw on one actual payment fee.
		remaining = originalFee - payment.RefundedFeeFen
		for i := range payment.SplitChildren {
			remaining -= payment.SplitChildren[i].RefundedFeeFen
		}
		if payment.RefundedFen == originalPrincipal {
			fee = remaining
		}
	}
	return max(0, min(fee, remaining))
}

func hostingSplitChildFeeFen(child SplitpayChild) int64 {
	if child.FeeAmt != "" {
		if fen, err := parseNonNegativeAmountFen(child.FeeAmt); err == nil {
			return fen
		}
	}
	if strings.HasPrefix(child.PayType, "A_") {
		return 4
	}
	if strings.HasPrefix(child.PayType, "T_") {
		return 3
	}
	return 0
}

func refundAcceptedResponse(refund RefundOperation) map[string]any {
	return refundAcceptedResponseWithCompat(refund, false)
}

func refundAcceptedResponseWithCompat(refund RefundOperation, r4Compat bool) map[string]any {
	if refund.Kind == "aggregation" {
		return aggregationRefundAcceptedResponseWithCompat(refund, r4Compat)
	}
	feeAmt := hostingRefundFeeAmountWithCompat(refund, r4Compat)
	bankCode := hostingRefundBankCode(refund.State)
	bankMessage := hostingRefundBankMessage(refund.State)
	if r4Compat {
		bankCode = "00000100"
		bankMessage = "交易正在处理中"
	}
	out := map[string]any{
		"resp_code":      "00000000",
		"resp_desc":      "操作成功",
		"product_id":     refund.ProductID,
		"req_date":       refund.ReqDate,
		"req_seq_id":     refund.ReqSeqID,
		"huifu_id":       refund.HuifuID,
		"hf_seq_id":      refund.HFSeqID,
		"org_req_date":   refund.PaymentReqDate,
		"org_req_seq_id": refund.PaymentReqSeqID,
		"org_hf_seq_id":  refund.PaymentHFSeqID,
		"ord_amt":        refund.OrdAmt,
		"trans_time":     refund.ReqDate + "120000",
		"trans_stat":     refund.State,
		"bank_code":      bankCode,
		"bank_message":   bankMessage,
		"fee_amt":        feeAmt,
	}
	if r4Compat {
		out["pay_channel"] = refundPayChannel(refund.BusinessVariant)
	} else if ch := refundPayChannelForOperation(refund, false); ch != "" {
		out["pay_channel"] = ch
	}
	if !r4Compat {
		if refund.Remark != "" {
			out["remark"] = refund.Remark
		}
		if len(refund.AcctSplitBunch) > 0 {
			bunch := deepCopyJSONMap(refund.AcctSplitBunch)
			bunch["fee_amt"] = feeAmt
			out["acct_split_bunch"] = compactJSONString(bunch)
		}
	}
	return addOperationExtensions(out, refund.BusinessVariant, refundEffectiveChannelResponse(refund, r4Compat))
}

func aggregationRefundAcceptedResponse(refund RefundOperation) map[string]any {
	return aggregationRefundAcceptedResponseWithCompat(refund, false)
}

func aggregationRefundAcceptedResponseWithCompat(refund RefundOperation, r4Compat bool) map[string]any {
	feeAmt := aggregationRefundFeeString(refund)
	out := map[string]any{
		"resp_code":      "00000100",
		"resp_desc":      "交易处理中",
		"product_id":     refund.ProductID,
		"req_date":       refund.ReqDate,
		"req_seq_id":     refund.ReqSeqID,
		"huifu_id":       refund.HuifuID,
		"hf_seq_id":      refund.HFSeqID,
		"org_req_date":   refund.PaymentReqDate,
		"org_req_seq_id": refund.PaymentReqSeqID,
		"org_hf_seq_id":  refund.PaymentHFSeqID,
		"ord_amt":        refund.OrdAmt,
		"trans_stat":     refund.State,
		"trade_type":     "TRANS_REFUND",
		"trans_date":     refund.ReqDate,
		"trans_time":     "120000",
		"bank_message":   "",
		"remark":         refund.Remark,
		"fee_amount":     feeAmt,
	}
	if r4Compat {
		out["pay_channel"] = refundPayChannel(refund.BusinessVariant)
	} else if ch := refundPayChannelForOperation(refund, false); ch != "" {
		out["pay_channel"] = ch
	}
	if len(refund.AcctSplitBunch) > 0 {
		bunch := deepCopyJSONMap(refund.AcctSplitBunch)
		bunch["fee_amount"] = feeAmt
		out["acct_split_bunch"] = compactJSONString(bunch)
	} else if r4Compat {
		out["acct_split_bunch"] = compactJSONString(map[string]any{
			"acct_infos": []map[string]any{
				{
					"div_amt":  refund.OrdAmt,
					"huifu_id": refund.HuifuID,
				},
			},
			"fee_amount": feeAmt,
		})
	}
	if refund.BusinessVariant != "" {
		out["business_variant"] = refund.BusinessVariant
	}
	return out
}

func aggregationRefundRejectedResponse(data map[string]any, payment Payment, productID, code, desc string) map[string]any {
	out := map[string]any{
		"resp_code":      code,
		"resp_desc":      desc,
		"sub_resp_code":  code,
		"sub_resp_desc":  desc,
		"product_id":     productID,
		"req_date":       stringValue(data["req_date"]),
		"req_seq_id":     stringValue(data["req_seq_id"]),
		"huifu_id":       stringValue(data["huifu_id"]),
		"hf_seq_id":      payment.HFSeqID,
		"org_req_date":   firstNonEmpty(stringValue(data["org_req_date"]), payment.ReqDate),
		"org_req_seq_id": payment.ReqSeqID,
		"org_hf_seq_id":  payment.HFSeqID,
		"ord_amt":        stringValue(data["ord_amt"]),
		"trans_stat":     "F",
		"trade_type":     "TRANS_REFUND",
		"trans_date":     stringValue(data["req_date"]),
		"pay_channel":    refundPayChannel(payment.BusinessVariant),
		"loan_flag":      "N",
	}
	if payment.BusinessVariant != "" {
		out["business_variant"] = payment.BusinessVariant
	}
	return out
}

func refundQueryResponse(refund RefundOperation, queryData map[string]any) map[string]any {
	return refundQueryResponseWithCompat(refund, queryData, false)
}

func refundQueryResponseWithCompat(refund RefundOperation, queryData map[string]any, r4Compat bool) map[string]any {
	if refund.Kind == "aggregation" {
		resp := map[string]any{
			"resp_code":           "00000000",
			"resp_desc":           "查询成功",
			"req_date":            nowDate(),
			"req_seq_id":          nextID("RQ"),
			"huifu_id":            refund.HuifuID,
			"org_req_date":        refund.ReqDate,
			"org_req_seq_id":      refund.ReqSeqID,
			"org_hf_seq_id":       refund.HFSeqID,
			"ord_amt":             refund.OrdAmt,
			"fee_amount":          aggregationRefundFeeString(refund),
			"combinedpay_fee_amt": "0.00",
			"trade_type":          "TRANS_REFUND",
			"trans_date":          refund.ReqDate,
			"trans_time":          "120000",
			"trans_stat":          refund.State,
			"remark":              refund.Remark,
			"bank_message":        refundQueryBankMessage(refund.State),
			"business_variant":    refund.BusinessVariant,
		}
		if r4Compat {
			resp["actual_ref_amt"] = refund.OrdAmt
			resp["trans_finish_time"] = refund.ReqDate + "120000"
			resp["pay_channel"] = refundPayChannel(refund.BusinessVariant)
		} else {
			if refund.State == "S" {
				resp["actual_ref_amt"] = refund.OrdAmt
				resp["trans_finish_time"] = refundFinishTime(refund, "")
			}
			if ch := refundPayChannelForOperation(refund, false); ch != "" {
				resp["pay_channel"] = ch
			}
		}
		if splitStr := refundAcctSplitBunchWithCompat(refund, r4Compat); splitStr != "" {
			resp["acct_split_bunch"] = splitStr
		}
		return addOperationExtensions(resp, refund.BusinessVariant, refundEffectiveChannelResponse(refund, r4Compat))
	}
	resp := map[string]any{
		"resp_code":          "00000000",
		"resp_desc":          "操作成功",
		"product_id":         refund.ProductID,
		"req_date":           firstNonEmpty(stringValue(queryData["req_date"]), nowDate()),
		"req_seq_id":         firstNonEmpty(stringValue(queryData["req_seq_id"]), nextID("RQ")),
		"huifu_id":           refund.HuifuID,
		"org_req_date":       refund.ReqDate,
		"org_req_seq_id":     refund.ReqSeqID,
		"org_hf_seq_id":      refund.HFSeqID,
		"ord_amt":            refund.OrdAmt,
		"trans_stat":         refund.State,
		"bank_code":          hostingRefundBankCode(refund.State),
		"bank_message":       hostingRefundBankMessage(refund.State),
		"fee_amt":            hostingRefundFeeAmountWithCompat(refund, r4Compat),
		"split_fee_info":     hostingRefundSplitFeeInfoWithCompat(refund, r4Compat),
		"org_party_order_id": refundPartyOrderID(refund),
		"org_out_order_id":   refundOutOrderID(refund),
	}
	if r4Compat {
		resp["actual_ref_amt"] = refund.OrdAmt
		resp["trans_finish_time"] = refund.ReqDate + "120000"
		resp["pay_channel"] = refundPayChannel(refund.BusinessVariant)
	} else {
		if refund.State == "S" {
			resp["actual_ref_amt"] = refund.OrdAmt
			resp["trans_finish_time"] = refundFinishTime(refund, "")
		}
		if ch := refundPayChannelForOperation(refund, false); ch != "" {
			resp["pay_channel"] = ch
		}
	}
	if !r4Compat && refund.Remark != "" {
		resp["remark"] = refund.Remark
	}
	if !r4Compat && len(refund.AcctSplitBunch) > 0 {
		resp["acct_split_bunch"] = compactJSONString(deepCopyJSONMap(refund.AcctSplitBunch))
	} else if r4Compat {
		resp["acct_split_bunch"] = hostingRefundAcctSplitBunch(refund)
	}
	if len(refund.MergeRefundSubs) > 0 {
		resp["sub_orders_response"] = hostingMergeRefundSubOrdersJSONWithCompat(refund, r4Compat)
	}
	return addOperationExtensions(resp, refund.BusinessVariant, refundEffectiveChannelResponse(refund, r4Compat))
}

func hostingPartyOrderID(payment Payment) string {
	if payment.PartyOrderID != "" {
		return payment.PartyOrderID
	}
	return "PARTY-" + payment.ReqSeqID
}

func aggregationPartyOrderID(payment Payment) string {
	if payment.PartyOrderID != "" {
		return payment.PartyOrderID
	}
	return "PARTY-" + payment.ReqSeqID
}

func aggregationOutOrdID(payment Payment) string {
	if payment.OutOrdID != "" {
		return payment.OutOrdID
	}
	return "OUT-" + payment.ReqSeqID
}

func paymentOutTransID(payment Payment) string {
	if payment.OutTransID != "" {
		return payment.OutTransID
	}
	return "OUT-" + payment.ReqSeqID
}

func paymentPartyOrderID(payment Payment) string {
	if payment.Kind == "hosting" {
		return hostingPartyOrderID(payment)
	}
	return aggregationPartyOrderID(payment)
}

func refundOutOrderID(refund RefundOperation) string {
	return firstNonEmpty(refund.PaymentOutTransID, refund.PaymentOutOrdID, "ORDER-"+refund.PaymentReqSeqID)
}

func hostingOrderStat(payment Payment) string {
	switch payment.State {
	case "S":
		if payment.RefundedFen > 0 && payment.RefundableFen <= 0 {
			return "3"
		}
		if payment.RefundedFen > 0 {
			return "6"
		}
		return "1"
	case "F":
		return "5"
	case "P":
		return "2"
	default:
		return "4"
	}
}

func hostingOrderStatFromTransState(state string) string {
	switch state {
	case "S":
		return "1"
	case "F":
		return "5"
	case "P":
		return "2"
	default:
		return "4"
	}
}

func aggregationRefundQueryNotFoundResponse(data map[string]any) map[string]any {
	return map[string]any{
		"resp_code":      "23000001",
		"resp_desc":      "原交易不存在",
		"huifu_id":       stringValue(data["huifu_id"]),
		"org_req_date":   stringValue(data["org_req_date"]),
		"org_req_seq_id": stringValue(data["org_req_seq_id"]),
		"trade_type":     "",
	}
}

func refundPayChannel(businessVariant string) string {
	switch businessVariant {
	case "aggregation.wechat":
		return "T"
	case "aggregation.alipay":
		return "A"
	case "aggregation.unionpay":
		return "U"
	case "hosting.h5pc.wechat", "hosting.wechat-mini":
		return "T"
	case "hosting.h5pc.alipay", "hosting.alipay-mini":
		return "A"
	case "hosting.h5pc.unionpay":
		return "U"
	default:
		return ""
	}
}

func refundPayChannelForPayType(payType string) string {
	upper := strings.ToUpper(strings.TrimSpace(payType))
	switch {
	case strings.HasPrefix(upper, "T_"):
		return "T"
	case strings.HasPrefix(upper, "A_"):
		return "A"
	case strings.HasPrefix(upper, "U_"):
		return "U"
	default:
		return ""
	}
}

func refundPayChannelForOperation(refund RefundOperation, r4Compat bool) string {
	if r4Compat {
		return refundPayChannel(refund.BusinessVariant)
	}
	if strings.TrimSpace(refund.PayType) != "" {
		return refundPayChannelForPayType(refund.PayType)
	}
	if strings.TrimSpace(refund.SplitChildPayType) != "" {
		return refundPayChannelForPayType(refund.SplitChildPayType)
	}
	return refundPayChannel(refund.BusinessVariant)
}

func hostingRefundBusinessVariant(preOrderType, payType, fallback string) string {
	upper := strings.ToUpper(strings.TrimSpace(payType))
	switch {
	case strings.HasPrefix(upper, "T_"):
		if strings.TrimSpace(preOrderType) == "3" || upper == "T_MINIAPP" {
			return "hosting.wechat-mini"
		}
		return "hosting.h5pc.wechat"
	case strings.HasPrefix(upper, "A_"):
		if strings.TrimSpace(preOrderType) == "2" {
			return "hosting.alipay-mini"
		}
		return "hosting.h5pc.alipay"
	case strings.HasPrefix(upper, "U_"):
		return "hosting.h5pc.unionpay"
	case strings.HasPrefix(upper, "Y_"):
		if strings.TrimSpace(preOrderType) == "4" {
			return "hosting.douyin"
		}
		return "hosting.h5pc.douyin"
	case upper == "LARGE_PAY":
		return "hosting.h5pc.largeamt"
	case upper == "ONLINE_PAY_B2C", upper == "ONLINE_PAY_B2B", upper == "QUICK_PAY":
		return "hosting.h5pc"
	default:
		return fallback
	}
}

func refundFinishTime(refund RefundOperation, fallbackNow string) string {
	if strings.TrimSpace(refund.FinishTime) != "" {
		return refund.FinishTime
	}
	if strings.TrimSpace(fallbackNow) != "" {
		return fallbackNow
	}
	if strings.TrimSpace(refund.ReqDate) != "" {
		return refund.ReqDate + "120000"
	}
	return ""
}

func refundChannelResponse(kind, businessVariant string, paymentChannelResponse map[string]any, ordAmt string) map[string]any {
	return refundChannelResponseWithCompat(kind, "", businessVariant, paymentChannelResponse, ordAmt, false)
}

func refundChannelResponseWithCompat(kind, payType, businessVariant string, paymentChannelResponse map[string]any, ordAmt string, r4Compat bool) map[string]any {
	out := copyMap(paymentChannelResponse)
	if out != nil {
		for _, k := range []string{"acct_split_bunch", "remark", "fee_amt", "bank_code", "bank_message", "is_delay_acct", "delay_acct_flag"} {
			delete(out, k)
		}
		if !r4Compat && kind == "hosting" {
			for _, k := range []string{"wx_response", "alipay_response", "unionpay_response", "dy_response"} {
				delete(out, k)
			}
		}
	}
	if kind != "hosting" {
		return out
	}
	if out == nil {
		out = map[string]any{}
	}
	ch := refundPayChannel(businessVariant)
	if !r4Compat && strings.TrimSpace(payType) != "" {
		ch = refundPayChannelForPayType(payType)
	}
	switch ch {
	case "T":
		out["wx_response"] = compactJSONString(map[string]any{
			"cash_refund_fee":       ordAmt,
			"coupon_refund_fee":     "0.00",
			"user_received_account": "支付用户零钱",
		})
	case "A":
		if r4Compat {
			out["alipay_response"] = compactJSONString(map[string]any{
				"refund_detail_item_list": []map[string]any{
					{"amount": ordAmt, "fund_channel": "ALIPAYACCOUNT"},
				},
			})
		}
	case "U":
		if r4Compat {
			out["unionpay_response"] = compactJSONString(map[string]any{
				"refund_amount": ordAmt,
				"refund_status": "SUCCESS",
			})
		}
	}
	return out
}

func refundEffectiveChannelResponse(refund RefundOperation, r4Compat bool) map[string]any {
	if r4Compat {
		return refund.ChannelResponse
	}
	out := copyMap(refund.ChannelResponse)
	if refund.State == "F" {
		if out != nil {
			for _, k := range []string{"wx_response", "alipay_response", "unionpay_response", "dy_response"} {
				delete(out, k)
			}
		}
		return out
	}
	if refund.Kind != "hosting" {
		return out
	}
	if out == nil {
		out = map[string]any{}
	}
	for _, k := range []string{"wx_response", "alipay_response", "unionpay_response", "dy_response"} {
		delete(out, k)
	}
	switch refundPayChannelForOperation(refund, false) {
	case "T":
		out["wx_response"] = compactJSONString(map[string]any{
			"cash_refund_fee":       refund.OrdAmt,
			"coupon_refund_fee":     "0.00",
			"user_received_account": "支付用户零钱",
		})
	case "A":
		if refund.State == "S" {
			out["alipay_response"] = compactJSONString(map[string]any{
				"refund_detail_item_list": []map[string]any{
					{"amount": refund.OrdAmt, "fund_channel": "ALIPAYACCOUNT"},
				},
			})
		}
	case "U":
		if refund.State == "S" {
			out["unionpay_response"] = compactJSONString(map[string]any{
				"refund_amount": refund.OrdAmt,
				"refund_status": "SUCCESS",
			})
		}
	}
	return out
}

func hostingRefundFeeAmount(refund RefundOperation) string {
	return hostingRefundFeeAmountWithCompat(refund, false)
}

func hostingRefundFeeAmountWithCompat(refund RefundOperation, r4Compat bool) string {
	if r4Compat {
		if refund.OrdAmtFen <= 0 {
			return "0.00"
		}
		return "0.03"
	}
	if refund.FeeAmt != "" {
		return refund.FeeAmt
	}
	if refund.FeeAmtFen > 0 {
		return formatFen(refund.FeeAmtFen)
	}
	return "0.00"
}

func hostingRefundBankCode(state string) string {
	if state == "S" {
		return "SUCCESS"
	}
	return "00000100"
}

func hostingRefundBankMessage(state string) string {
	if state == "S" {
		return "退款成功"
	}
	return "交易正在处理中"
}

func hostingRefundAcctSplitBunch(refund RefundOperation) string {
	if len(refund.AcctSplitBunch) > 0 {
		return compactJSONString(deepCopyJSONMap(refund.AcctSplitBunch))
	}
	first := refund.OrdAmtFen * 2 / 5
	second := refund.OrdAmtFen * 2 / 5
	third := refund.OrdAmtFen - first - second
	return compactJSONString(map[string]any{
		"acct_infos": []map[string]any{
			{"div_amt": formatFen(first), "huifu_id": refund.HuifuID + "-SPLIT-01", "acct_id": "F-HOST-RF-001"},
			{"div_amt": formatFen(second), "huifu_id": refund.HuifuID + "-SPLIT-02", "acct_id": "F-HOST-RF-002"},
			{"div_amt": formatFen(third), "huifu_id": refund.HuifuID, "acct_id": "F-HOST-RF-003"},
		},
	})
}

func hostingRefundSplitFeeInfo(refund RefundOperation) string {
	return compactJSONString(map[string]any{
		"total_split_fee_amt": 0,
		"split_fee_details": []map[string]any{
			{"split_fee_amt": "0.00", "split_fee_huifu_id": refund.HuifuID + "-SPLIT-01", "split_fee_acct_id": "F-HOST-RF-001"},
			{"split_fee_amt": "0.00", "split_fee_huifu_id": refund.HuifuID + "-SPLIT-02", "split_fee_acct_id": "F-HOST-RF-002"},
		},
	})
}

func hostingRefundSplitFeeInfoWithCompat(refund RefundOperation, r4Compat bool) string {
	if r4Compat {
		return hostingRefundSplitFeeInfo(refund)
	}
	details := make([]map[string]any, 0)
	if len(refund.AcctSplitBunch) > 0 {
		if rawInfos, ok := refund.AcctSplitBunch["acct_infos"].([]any); ok {
			for _, item := range rawInfos {
				row, ok := item.(map[string]any)
				if !ok {
					continue
				}
				if id := strings.TrimSpace(stringValue(row["huifu_id"])); id != "" {
					details = append(details, map[string]any{
						"split_fee_amt":      "0.00",
						"split_fee_huifu_id": id,
					})
				}
			}
		}
	}
	return compactJSONString(map[string]any{
		"split_fee_flag":      "2",
		"total_split_fee_amt": "0.00",
		"split_fee_details":   details,
	})
}

func refundFeeAmount(ordAmt string) string {
	return queryFeeAmount(ordAmt)
}

func refundAcctSplitBunch(refund RefundOperation) string {
	return refundAcctSplitBunchWithCompat(refund, false)
}

func refundAcctSplitBunchWithCompat(refund RefundOperation, r4Compat bool) string {
	if len(refund.AcctSplitBunch) > 0 {
		return compactJSONString(deepCopyJSONMap(refund.AcctSplitBunch))
	}
	if r4Compat {
		return compactJSONString(map[string]any{
			"acct_infos": []map[string]any{
				{
					"div_amt":  refund.OrdAmt,
					"huifu_id": refund.HuifuID,
				},
			},
		})
	}
	return ""
}

func refundQueryBankMessage(state string) string {
	if state == "S" {
		return "退款成功"
	}
	return ""
}

func closeAcceptedResponse(closeOp CloseOperation, payment Payment) map[string]any {
	respDesc := "close accepted"
	if closeOp.Kind == "hosting" {
		respDesc = "操作成功"
	}
	return addOperationExtensions(map[string]any{
		"resp_code":      "00000000",
		"resp_desc":      respDesc,
		"req_date":       closeOp.ReqDate,
		"req_seq_id":     closeOp.ReqSeqID,
		"huifu_id":       closeOp.HuifuID,
		"org_req_date":   closeOp.PaymentReqDate,
		"org_req_seq_id": closeOp.PaymentReqSeqID,
		"org_trans_stat": payment.State,
		"trans_stat":     closeOp.State,
		"close_stat":     closeOp.State,
	}, firstNonEmpty(closeOp.BusinessVariant, payment.BusinessVariant), firstNonNilMap(closeOp.ChannelResponse, payment.ChannelResponse))
}

func (a *App) closeQueryResponse(closeOp CloseOperation, payment Payment, queryData map[string]any, productID string) map[string]any {
	reqDate := stringValue(queryData["req_date"])
	reqSeqID := stringValue(queryData["req_seq_id"])
	if a.r4BundleCompat {
		reqDate = firstNonEmpty(reqDate, nowDate())
		reqSeqID = firstNonEmpty(reqSeqID, nextID("CQ"))
	}
	huifuID := firstNonEmpty(stringValue(queryData["huifu_id"]), closeOp.HuifuID)
	productID = firstNonEmpty(stringValue(queryData["product_id"]), productID)
	orgTransStat := payment.State
	resp := map[string]any{
		"resp_code":      "00000000",
		"resp_desc":      "查询成功",
		"req_date":       reqDate,
		"req_seq_id":     reqSeqID,
		"huifu_id":       huifuID,
		"org_req_date":   closeOp.PaymentReqDate,
		"org_req_seq_id": closeOp.PaymentReqSeqID,
		"org_hf_seq_id":  closeOp.PaymentHFSeqID,
		"org_trans_stat": orgTransStat,
		"sub_resp_code":  "00000000",
		"sub_resp_desc":  "查询成功",
		"trans_stat":     closeOp.State,
		"close_stat":     closeOp.State,
		"huifuId":        huifuID,
		"orgHfSeqId":     closeOp.PaymentHFSeqID,
		"orgReqDate":     closeOp.PaymentReqDate,
		"orgReqSeqId":    closeOp.PaymentReqSeqID,
		"orgTransStat":   orgTransStat,
		"reqDate":        reqDate,
		"reqSeqId":       reqSeqID,
		"subRespCode":    "00000000",
		"subRespDesc":    "查询成功",
		"transStat":      closeOp.State,
	}
	if productID != "" {
		resp["product_id"] = productID
		resp["productId"] = productID
	}
	return addOperationExtensions(resp, firstNonEmpty(closeOp.BusinessVariant, payment.BusinessVariant), firstNonNilMap(closeOp.ChannelResponse, payment.ChannelResponse))
}

func normalizeCloseQueryAliases(data map[string]any) {
	copyAlias(data, "huifu_id", "huifuId")
	copyAlias(data, "org_hf_seq_id", "orgHfSeqId")
	copyAlias(data, "org_req_date", "orgReqDate")
	copyAlias(data, "org_req_seq_id", "orgReqSeqId")
	copyAlias(data, "product_id", "productId")
	copyAlias(data, "req_date", "reqDate")
	copyAlias(data, "req_seq_id", "reqSeqId")
}

func copyAlias(data map[string]any, snake, camel string) {
	if data == nil || stringValue(data[snake]) != "" || stringValue(data[camel]) == "" {
		return
	}
	data[snake] = data[camel]
}

func operationKey(kind, id string) string {
	return kind + ":" + id
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

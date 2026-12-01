package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func (a *App) maybeNotifyPayment(kind, huifuID, reqDate, reqSeqID string) {
	a.mu.Lock()
	payment := a.lookupPaymentByTupleLocked(kind, huifuID, reqDate, reqSeqID)
	if payment == nil || payment.NotifyURL == "" || payment.Notified || payment.State != "S" {
		a.mu.Unlock()
		return
	}
	payment.Notified = true
	snapshot := clonePaymentSnapshotLocked(payment)
	target := payment.NotifyURL
	a.mu.Unlock()

	delivery, err := a.deliverNotification(snapshot, target, false)
	details := map[string]any{
		"kind":             snapshot.Kind,
		"huifu_id":         snapshot.HuifuID,
		"req_date":         snapshot.ReqDate,
		"target":           delivery.TargetRedacted,
		"status":           delivery.Status,
		"attempts":         len(delivery.Attempts),
		"expected_ack":     delivery.ExpectedACK,
		"resp_data_sha256": delivery.RespDataSHA256,
	}
	if err != nil {
		details["error"] = err.Error()
	}
	a.record("notify.delivery", "", reqSeqID, details)
}

func (a *App) dispatchPaymentNotify(reqSeqID, target string, duplicate bool) (NotificationDelivery, error) {
	a.mu.Lock()
	payment, err := a.resolvePaymentByAdminLocked(adminDeliveryRequest{ReqSeqID: reqSeqID})
	if err != nil {
		a.mu.Unlock()
		return NotificationDelivery{}, err
	}
	snapshot := clonePaymentSnapshotLocked(payment)
	a.mu.Unlock()
	if target == "" {
		target = snapshot.NotifyURL
	}
	return a.deliverNotification(snapshot, target, duplicate)
}

type notificationOuterEnvelope struct {
	RespCode string
	RespDesc string
}

func (a *App) paymentNotificationOuterEnvelope(payment Payment) notificationOuterEnvelope {
	if !a.r4BundleCompat && payment.Kind == "aggregation" {
		return notificationOuterEnvelope{
			RespCode: "00000000",
			RespDesc: "处理成功",
		}
	}
	return notificationOuterEnvelope{}
}

func projectChannelResponseObjects(out map[string]any, keys ...string) {
	for _, key := range keys {
		raw, exists := out[key]
		if !exists {
			continue
		}
		if str, ok := raw.(string); ok && strings.TrimSpace(str) != "" {
			if obj, err := parseJSONStringObject(str); err == nil {
				out[key] = obj
			}
		}
	}
}

func (a *App) deliverNotification(payment Payment, target string, duplicate bool) (NotificationDelivery, error) {
	return a.deliverNotificationPayloadWithEnvelope(payment.ReqSeqID, target, a.notificationRespData(payment), a.paymentNotificationOuterEnvelope(payment), duplicate)
}

func (a *App) maybeNotifyRefund(kind, huifuID, reqDate, reqSeqID string) {
	a.mu.Lock()
	refund := a.lookupRefundByTupleLocked(kind, huifuID, reqDate, reqSeqID)
	if refund == nil || refund.NotifyURL == "" || refund.Notified || refund.State != "S" {
		a.mu.Unlock()
		return
	}
	refund.Notified = true
	snapshot := cloneRefundSnapshotLocked(refund)
	target := refund.NotifyURL
	a.mu.Unlock()

	delivery, err := a.deliverNotificationPayload(snapshot.ReqSeqID, target, a.refundNotificationRespData(snapshot), false)
	details := map[string]any{
		"target":           delivery.TargetRedacted,
		"status":           delivery.Status,
		"attempts":         len(delivery.Attempts),
		"expected_ack":     delivery.ExpectedACK,
		"resp_data_sha256": delivery.RespDataSHA256,
		"kind":             kind,
		"huifu_id":         snapshot.HuifuID,
		"req_date":         snapshot.ReqDate,
	}
	if err != nil {
		details["error"] = err.Error()
	}
	a.record("notify.refund_delivery", "", reqSeqID, details)
}

func (a *App) maybeNotifyClose(kind, huifuID, reqDate, reqSeqID string) {
	a.mu.Lock()
	closeOp := a.lookupCloseByTupleLocked(kind, huifuID, reqDate, reqSeqID)
	if closeOp == nil || closeOp.NotifyURL == "" || closeOp.Notified || closeOp.State != "S" {
		a.mu.Unlock()
		return
	}
	closeOp.Notified = true
	snapshot := *closeOp
	target := closeOp.NotifyURL
	a.mu.Unlock()

	delivery, err := a.deliverNotificationPayload(snapshot.ReqSeqID, target, closeNotificationRespData(snapshot), false)
	details := map[string]any{
		"target":           delivery.TargetRedacted,
		"status":           delivery.Status,
		"attempts":         len(delivery.Attempts),
		"expected_ack":     delivery.ExpectedACK,
		"resp_data_sha256": delivery.RespDataSHA256,
		"kind":             kind,
		"huifu_id":         snapshot.HuifuID,
		"req_date":         snapshot.ReqDate,
	}
	if delivery.Diagnosis != "" {
		details["diagnosis"] = delivery.Diagnosis
	}
	if err != nil {
		details["error"] = err.Error()
	}
	a.record("notify.close_delivery", "", reqSeqID, details)
}

func (a *App) deliverNotificationPayload(entityReqSeqID, target string, respData map[string]any, duplicate bool) (NotificationDelivery, error) {
	return a.deliverNotificationPayloadWithEnvelope(entityReqSeqID, target, respData, notificationOuterEnvelope{}, duplicate)
}

func (a *App) deliverNotificationPayloadWithEnvelope(entityReqSeqID, target string, respData map[string]any, envelope notificationOuterEnvelope, duplicate bool) (NotificationDelivery, error) {
	respRaw, err := json.Marshal(respData)
	if err != nil {
		return NotificationDelivery{}, err
	}
	respString := string(respRaw)
	signature, err := signRaw(respString, a.creds.GatewayPrivate)
	if err != nil {
		return NotificationDelivery{}, err
	}
	sum := sha256.Sum256(respRaw)
	delivery := NotificationDelivery{
		ID:              nextID("ND"),
		Time:            time.Now().UTC().Format(time.RFC3339Nano),
		PaymentReqSeqID: entityReqSeqID,
		Target:          target,
		TargetRedacted:  redactTarget(target),
		Status:          "pending",
		ExpectedACK:     expectedNotifyACK(entityReqSeqID),
		Duplicate:       duplicate,
		RespDataSHA256:  "sha256:" + hex.EncodeToString(sum[:]),
		RespDataKeys:    mapKeys(respData),
	}
	pinned, err := a.validateNotifyTarget(target)
	if err != nil {
		delivery.Status = "blocked"
		delivery.Error = sanitizePlainLogText(err.Error())
		a.storeNotification(delivery)
		return delivery, err
	}
	delivery.Target = pinned.String()
	delivery.TargetRedacted = redactTarget(pinned.String())

	maxAttempt := a.notifyMaxAttempt
	if maxAttempt <= 0 {
		maxAttempt = 1
	}
	for attemptNo := 1; attemptNo <= maxAttempt; attemptNo++ {
		attempt := a.postNotificationAttempt(pinned, signature, respString, envelope, delivery.ExpectedACK, attemptNo)
		delivery.Attempts = append(delivery.Attempts, attempt)
		delivery.AckBody = attempt.AckBody
		delivery.Error = attempt.Error
		delivery.Diagnosis = attempt.Diagnosis
		if attempt.Status == "ack" {
			delivery.Status = "delivered"
			delivery.Error = ""
			delivery.Diagnosis = ""
			break
		}
		if attemptNo < maxAttempt && a.notifyRetryDelay > 0 {
			time.Sleep(a.notifyRetryDelay)
		}
	}
	if delivery.Status != "delivered" {
		delivery.Status = "failed"
		if delivery.Error == "" {
			delivery.Error = "notify ACK was not received"
		}
	}
	a.storeNotification(delivery)
	if delivery.Status != "delivered" {
		return delivery, fmt.Errorf("notify delivery %s: %s", delivery.Status, delivery.Error)
	}
	return delivery, nil
}

func (a *App) postNotificationAttempt(target *PinnedTarget, signature, respData string, envelope notificationOuterEnvelope, expectedACK string, attemptNo int) NotificationAttempt {
	attempt := NotificationAttempt{
		Attempt: attemptNo,
		Time:    time.Now().UTC().Format(time.RFC3339Nano),
		Status:  "pending",
	}
	form := url.Values{}
	if envelope.RespCode != "" {
		form.Set("resp_code", envelope.RespCode)
		form.Set("resp_desc", envelope.RespDesc)
	}
	form.Set("sign", signature)
	form.Set("resp_data", respData)
	req, err := http.NewRequest(http.MethodPost, target.String(), strings.NewReader(form.Encode()))
	if err != nil {
		attempt.Status = "request_error"
		attempt.Error = sanitizePlainLogText(err.Error())
		return attempt
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("User-Agent", appName+"/"+appVersion)
	resp, err := a.doPinned(req, target)
	if err != nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		attempt.Status = "network_error"
		attempt.Error = sanitizePlainLogText(err.Error())
		if strings.Contains(strings.ToLower(err.Error()), "redirect") {
			attempt.Status = "redirect_blocked"
			a.recordSecurityFinding("notify_redirect_blocked", target.String(), err.Error())
		}
		attempt.Diagnosis = diagnoseNotificationAttempt(attempt, expectedACK)
		return attempt
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		attempt.Status = "read_error"
		attempt.HTTPStatus = resp.StatusCode
		attempt.Error = sanitizePlainLogText(readErr.Error())
		attempt.Diagnosis = diagnoseNotificationAttempt(attempt, expectedACK)
		return attempt
	}
	attempt.HTTPStatus = resp.StatusCode
	ackBody := string(body)
	attempt.AckBody = sanitizePlainLogText(ackBody)
	if resp.StatusCode == http.StatusOK && ackBody == expectedACK {
		attempt.Status = "ack"
		return attempt
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		attempt.Status = "redirect_blocked"
		attempt.Error = "redirect response is not allowed"
		attempt.Diagnosis = diagnoseNotificationAttempt(attempt, expectedACK)
		a.recordSecurityFinding("notify_redirect_blocked", target.String(), attempt.Error)
		return attempt
	}
	attempt.Status = "ack_mismatch"
	attempt.Error = fmt.Sprintf("want HTTP 200 and body %q", expectedACK)
	attempt.Diagnosis = diagnoseNotificationAttempt(attempt, expectedACK)
	return attempt
}

func diagnoseNotificationAttempt(attempt NotificationAttempt, expectedACK string) string {
	context := strings.ToLower(attempt.AckBody + " " + attempt.Error)
	if attempt.HTTPStatus == http.StatusUnsupportedMediaType ||
		strings.Contains(context, "content type") ||
		strings.Contains(context, "unsupported media type") ||
		strings.Contains(context, "form-urlencoded") {
		return "Notify 接收端不支持交易异步通知的表单格式。交易 notify_url 应接收 application/x-www-form-urlencoded 表单参数 sign 和 resp_data；Webhook 才是 application/json 请求体。"
	}
	if attempt.Status == "redirect_blocked" {
		return "Notify 目标返回了重定向；本地沙箱会拦截重定向。请把 notify_url 配成最终接收地址。"
	}
	if attempt.Status == "network_error" {
		return "Notify 目标网络不可达或被本地安全策略拦截。请确认地址能从沙箱进程访问，外部地址需通过 --notify-allow 精确放行。"
	}
	if attempt.Status == "read_error" {
		return "Notify 目标响应体读取失败。请检查接收端是否提前断开连接或返回了异常响应。"
	}
	if attempt.Status == "ack_mismatch" {
		if attempt.HTTPStatus == http.StatusOK {
			return fmt.Sprintf("Notify 接收端返回了 HTTP 200，但响应体必须完全等于 %q。请返回纯文本 ACK，不要包 JSON。", expectedACK)
		}
		return fmt.Sprintf("Notify 接收端必须返回 HTTP 200 且响应体完全等于 %q；当前 HTTP 状态为 %d。", expectedACK, attempt.HTTPStatus)
	}
	return ""
}

func (a *App) storeNotification(delivery NotificationDelivery) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.notifications = append(a.notifications, delivery)
}

func (a *App) notificationRespData(payment Payment) map[string]any {
	base := map[string]any{
		"resp_code":  "00000000",
		"resp_desc":  "success",
		"huifu_id":   payment.HuifuID,
		"req_date":   payment.ReqDate,
		"req_seq_id": payment.ReqSeqID,
		"hf_seq_id":  payment.HFSeqID,
		"trans_type": paymentNotifyTransType(payment),
		"trans_amt":  payment.TransAmt,
		"trans_stat": payment.State,
	}
	if payment.Kind == "hosting" {
		base["org_req_date"] = payment.ReqDate
		base["org_req_seq_id"] = payment.ReqSeqID
		base["pre_order_id"] = payment.PreOrderID
		base["out_trans_id"] = paymentOutTransID(payment)
		base["party_order_id"] = hostingPartyOrderID(payment)
		base["goods_desc"] = payment.GoodsDesc
		if !a.r4BundleCompat {
			if hasEffectiveHostingSplit(payment) {
				base["is_div"] = "1"
			} else {
				base["is_div"] = "0"
			}
			if effectiveDelayAcctFlag(payment) == "Y" {
				base["is_delay_acct"] = "1"
			} else {
				base["is_delay_acct"] = "0"
			}
			base["fee_flag"] = hostingQueryFeeFlag(payment, false)
			if isDeclaredWechatSplitpayPayment(&payment) {
				sysID := payment.SysID
				if sysID == "" && a.creds != nil {
					sysID = a.creds.SysID
				}
				if sysID != "" {
					base["sys_id"] = sysID
				}
			}
			if payment.Remark != "" {
				base["remark"] = payment.Remark
			}
		}
		if payment.MergePayFlag == "Y" && len(payment.MergeSubOrders) > 0 {
			base["sub_orders_response"] = hostingMergeNotifySubOrdersJSON(payment)
		}
		out := addPaymentExtensionsWithCompat(base, payment, a.r4BundleCompat)
		if !a.r4BundleCompat && strings.TrimSpace(payment.PreOrderType) == "1" {
			projectChannelResponseObjects(out, "wx_response", "alipay_response", "unionpay_response")
		}
		return out
	}
	base["out_ord_id"] = aggregationOutOrdID(payment)
	base["party_order_id"] = aggregationPartyOrderID(payment)
	base["goods_desc"] = payment.GoodsDesc
	if a.r4BundleCompat {
		return addPaymentExtensionsWithCompat(base, payment, true)
	}
	if payment.BusinessVariant != "" {
		base["business_variant"] = payment.BusinessVariant
	}
	if loc := projectedTerminalLocationObject(payment.TxMetadata["terminal_device_data"]); len(loc) > 0 {
		base["mer_dev_location"] = loc
	}
	if split, ok := payment.TxMetadata["acct_split_bunch"]; ok {
		base["acct_split_bunch"] = deepCopyJSONValue(split)
		base["is_div"] = "1"
	} else {
		base["is_div"] = "0"
	}
	if effectiveDelayAcctFlag(payment) == "Y" {
		base["is_delay_acct"] = "1"
		base["fund_freeze_stat"] = "FREEZE"
	} else {
		base["is_delay_acct"] = "0"
	}
	if payment.Remark != "" {
		base["remark"] = payment.Remark
	}
	if allowance := projectedTransFeeAllowanceInfo(payment, true, false); len(allowance) > 0 {
		base["trans_fee_allowance_info"] = allowance
	}
	_, hasCombinedData := payment.TxMetadata["combinedpay_data"]
	_, hasCombinedFee := payment.TxMetadata["combinedpay_data_fee_info"]
	if hasCombinedData || hasCombinedFee {
		combinedCtx := buildCombinedPayEntityContext(payment)
		if combined := projectedCombinedPayDataWithContext(payment, combinedCtx); combined != nil {
			base["combinedpay_data"] = compactJSONString(combined)
		}
		if combinedFee := projectedCombinedPayDataFeeInfoWithContext(payment, combinedCtx); len(combinedFee) > 0 {
			base["combinedpay_data_fee_info"] = compactJSONString(combinedFee)
		}
	}
	copyChannelExtensions(base, payment.ChannelResponse)
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(payment.TradeType)), "T_") {
		base["wx_response"] = aggregationWechatChannelObject(payment)
	}
	projectChannelResponseObjects(base, "alipay_response", "unionpay_response", "wx_response")
	return base
}

func paymentNotifyTransType(payment Payment) string {
	if payment.Kind == "hosting" {
		return hostingQueryPayType(payment)
	}
	return firstNonEmpty(payment.TradeType, stringValue(payment.ChannelResponse["trans_type"]))
}

func (a *App) refundNotificationRespData(refund RefundOperation) map[string]any {
	amounts := a.refundNotificationAmounts(refund)
	out := map[string]any{
		"resp_code":         "00000000",
		"resp_desc":         "success",
		"product_id":        refund.ProductID,
		"huifu_id":          refund.HuifuID,
		"req_date":          refund.ReqDate,
		"req_seq_id":        refund.ReqSeqID,
		"hf_seq_id":         refund.HFSeqID,
		"org_req_date":      refund.PaymentReqDate,
		"org_req_seq_id":    refund.PaymentReqSeqID,
		"org_hf_seq_id":     refund.PaymentHFSeqID,
		"org_ord_amt":       amounts.orgOrdAmt,
		"org_fee_amt":       amounts.orgFeeAmt,
		"ord_amt":           refund.OrdAmt,
		"total_ref_amt":     amounts.totalRefAmt,
		"total_ref_fee_amt": amounts.totalRefFeeAmt,
		"ref_cut":           amounts.refCut,
		"trans_date":        refund.ReqDate,
		"trans_time":        "120000",
		"trans_type":        "TRANS_REFUND",
		"trade_type":        "TRANS_REFUND",
		"trans_stat":        refund.State,
		"party_order_id":    refundPartyOrderID(refund),
		"bank_code":         refundNotifyBankCode(refund.State),
		"bank_message":      refundNotifyBankMessage(refund.State),
	}
	if a.r4BundleCompat {
		out["actual_ref_amt"] = refund.OrdAmt
		out["trans_finish_time"] = refund.ReqDate + "120000"
		out["pay_channel"] = refundPayChannel(refund.BusinessVariant)
	} else {
		if refund.State == "S" {
			out["actual_ref_amt"] = refund.OrdAmt
			out["trans_finish_time"] = refundFinishTime(refund, a.currentDateTime())
		}
		if ch := refundPayChannelForOperation(refund, false); ch != "" {
			out["pay_channel"] = ch
		}
	}
	if refund.Remark != "" && (!a.r4BundleCompat || refund.Kind == "aggregation") {
		out["remark"] = refund.Remark
	}
	if refund.Kind == "aggregation" {
		bunch := map[string]any{}
		if len(refund.AcctSplitBunch) > 0 {
			bunch = deepCopyJSONMap(refund.AcctSplitBunch)
		}
		bunch["fee_amt"] = aggregationRefundFeeString(refund)
		out["acct_split_bunch"] = bunch
	} else if refund.Kind == "hosting" && !a.r4BundleCompat {
		feeAmt := hostingRefundFeeAmountWithCompat(refund, false)
		out["fee_amt"] = feeAmt
		bunch := map[string]any{
			"acct_infos": []any{},
		}
		if len(refund.AcctSplitBunch) > 0 {
			bunch = deepCopyJSONMap(refund.AcctSplitBunch)
		}
		bunch["fee_amt"] = feeAmt
		out["acct_split_bunch"] = compactJSONString(bunch)
	}
	if len(refund.MergeRefundSubs) > 0 {
		out["sub_orders_response"] = hostingMergeRefundSubOrdersJSONWithCompat(refund, a.r4BundleCompat)
	}
	return addOperationExtensions(out, refund.BusinessVariant, refundEffectiveChannelResponse(refund, a.r4BundleCompat))
}

type refundNotificationAmounts struct {
	orgOrdAmt      string
	orgFeeAmt      string
	totalRefAmt    string
	totalRefFeeAmt string
	refCut         string
}

func (a *App) refundNotificationAmounts(refund RefundOperation) refundNotificationAmounts {
	a.mu.Lock()
	defer a.mu.Unlock()

	orgFen := refund.OrdAmtFen
	payment := a.lookupPaymentByTupleLocked(refund.Kind, refund.HuifuID, refund.PaymentReqDate, refund.PaymentReqSeqID)
	declaredSplit := isDeclaredSplitpayPayment(payment)
	var child *SplitpayChild
	if refund.SplitChildHFSeqID != "" && (payment == nil || declaredSplit || a.r4BundleCompat) {
		child = findSplitChildByHFLocked(payment, refund.SplitChildHFSeqID)
		if refund.SplitChildTransAmtFen > 0 {
			orgFen = refund.SplitChildTransAmtFen
		} else if child != nil && child.TransAmtFen > 0 {
			orgFen = child.TransAmtFen
		}
	} else if payment != nil {
		if totalFen := paymentTotalFenLocked(payment); totalFen > 0 {
			orgFen = totalFen
		}
	}

	orgFeeFen := int64(0)
	if refund.Kind == "aggregation" {
		orgFeeFen = refund.PaymentFeeFen
		if orgFeeFen == 0 {
			orgFeeFen = queryFeeFenFromFen(orgFen)
		}
	} else if refund.Kind == "hosting" && !a.r4BundleCompat {
		if refund.SplitChildHFSeqID != "" && payment != nil && !declaredSplit {
			// Ordinary hosting order located via compatibility demo child alias:
			// original fee belongs to the actual parent payment (zero fee must not fall back to demo child fee).
			orgFeeFen = hostingQueryFeeFen(*payment)
		} else {
			orgFeeFen = refund.PaymentFeeFen
			if orgFeeFen == 0 {
				if child != nil {
					orgFeeFen = hostingSplitChildFeeFen(*child)
				} else if payment != nil {
					orgFeeFen = hostingQueryFeeFen(*payment)
				}
			}
		}
	}

	if refund.Settled && refund.SettledRefCut > 0 && refund.State == "S" {
		totalFeeFen := int64(0)
		if refund.Kind == "aggregation" || !a.r4BundleCompat {
			totalFeeFen = refund.SettledTotalRefFeeFen
			if totalFeeFen > orgFeeFen {
				totalFeeFen = orgFeeFen
			}
			if totalFeeFen < 0 {
				totalFeeFen = 0
			}
		}
		return refundNotificationAmounts{
			orgOrdAmt:      formatFen(orgFen),
			orgFeeAmt:      formatFen(orgFeeFen),
			totalRefAmt:    formatFen(refund.SettledTotalRefAmtFen),
			totalRefFeeAmt: formatFen(totalFeeFen),
			refCut:         fmt.Sprintf("%d", refund.SettledRefCut),
		}
	}

	totalFen := int64(0)
	totalFeeFen := int64(0)
	refCut := 0
	currentIncluded := false
	for _, stored := range a.allRefundsLocked() {
		if stored == nil || stored.Kind != refund.Kind || stored.HuifuID != refund.HuifuID || stored.PaymentReqDate != refund.PaymentReqDate || stored.PaymentReqSeqID != refund.PaymentReqSeqID || stored.State != "S" {
			continue
		}
		if stored.SplitChildHFSeqID != refund.SplitChildHFSeqID {
			continue
		}
		totalFen += stored.OrdAmtFen
		if refund.Kind == "aggregation" || !a.r4BundleCompat {
			totalFeeFen += stored.FeeAmtFen
		}
		refCut++
		if stored.ReqDate == refund.ReqDate && stored.ReqSeqID == refund.ReqSeqID {
			currentIncluded = true
		}
	}
	if refund.State == "S" && !currentIncluded {
		totalFen += refund.OrdAmtFen
		if refund.Kind == "aggregation" || !a.r4BundleCompat {
			totalFeeFen += refund.FeeAmtFen
		}
		refCut++
	}
	if refCut == 0 && refund.State == "S" {
		refCut = 1
		totalFen = refund.OrdAmtFen
		if refund.Kind == "aggregation" || !a.r4BundleCompat {
			totalFeeFen = refund.FeeAmtFen
		}
	}
	if refund.Kind == "hosting" && a.r4BundleCompat {
		totalFeeFen = 0
	} else {
		if totalFeeFen > orgFeeFen {
			totalFeeFen = orgFeeFen
		}
		if totalFeeFen < 0 {
			totalFeeFen = 0
		}
	}

	return refundNotificationAmounts{
		orgOrdAmt:      formatFen(orgFen),
		orgFeeAmt:      formatFen(orgFeeFen),
		totalRefAmt:    formatFen(totalFen),
		totalRefFeeAmt: formatFen(totalFeeFen),
		refCut:         fmt.Sprintf("%d", refCut),
	}
}

func closeNotificationRespData(closeOp CloseOperation) map[string]any {
	base := map[string]any{
		"resp_code":      "00000000",
		"resp_desc":      "success",
		"huifu_id":       closeOp.HuifuID,
		"req_date":       closeOp.ReqDate,
		"req_seq_id":     closeOp.ReqSeqID,
		"org_req_date":   closeOp.PaymentReqDate,
		"org_req_seq_id": closeOp.PaymentReqSeqID,
		"org_trans_stat": "F",
		"trans_stat":     closeOp.State,
		"close_stat":     closeOp.State,
	}
	if closeOp.PaymentHFSeqID != "" {
		base["org_hf_seq_id"] = closeOp.PaymentHFSeqID
	}
	return addOperationExtensions(base, closeOp.BusinessVariant, closeOp.ChannelResponse)
}

func expectedNotifyACK(reqSeqID string) string {
	return "RECV_ORD_ID_" + reqSeqID
}

func refundPartyOrderID(refund RefundOperation) string {
	if refund.PaymentPartyOrderID != "" {
		return refund.PaymentPartyOrderID
	}
	if refund.Kind == "hosting" {
		return hostingPartyOrderID(Payment{ReqSeqID: refund.PaymentReqSeqID})
	}
	return aggregationPartyOrderID(Payment{ReqSeqID: refund.PaymentReqSeqID})
}

func refundNotifyBankCode(state string) string {
	if state == "S" {
		return "SUCCESS"
	}
	if state == "F" {
		return "FAIL"
	}
	return "PROCESSING"
}

func refundNotifyBankMessage(state string) string {
	if state == "S" {
		return "退款成功"
	}
	if state == "F" {
		return "退款失败"
	}
	return "交易正在处理中"
}

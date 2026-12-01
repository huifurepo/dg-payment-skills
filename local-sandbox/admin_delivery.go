package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

type adminDeliveryRequest struct {
	Channel    string `json:"channel"`
	EntityType string `json:"entity_type"`
	Kind       string `json:"kind,omitempty"`
	HuifuID    string `json:"huifu_id,omitempty"`
	ReqDate    string `json:"req_date,omitempty"`
	ReqSeqID   string `json:"req_seq_id"`
	HFSeqID    string `json:"hf_seq_id,omitempty"`
	PreOrderID string `json:"pre_order_id,omitempty"`
	Outcome    string `json:"outcome"`
}

func (a *App) handleAdminDeliver(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	if !a.validCSRF(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "csrf_required"})
		return
	}

	var req adminDeliveryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	normalizeAdminDeliveryRequest(&req)
	if err := validateAdminDeliveryRequest(req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	switch req.Channel {
	case "notify":
		delivery, attempted, err := a.adminNotifyDelivery(req)
		if !attempted {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           err == nil,
			"channel":      req.Channel,
			"entity_type":  req.EntityType,
			"req_seq_id":   req.ReqSeqID,
			"outcome":      req.Outcome,
			"notification": adminNotificationDeliveryResponse(delivery),
			"error":        errorString(err),
		})
	case "webhook":
		deliveries, attempted, err := a.adminWebhookDelivery(req)
		if !attempted {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          err == nil,
			"channel":     req.Channel,
			"entity_type": req.EntityType,
			"req_seq_id":  req.ReqSeqID,
			"outcome":     req.Outcome,
			"webhooks":    adminWebhookDeliveryResponses(deliveries),
			"error":       errorString(err),
		})
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported channel"})
	}
}

func normalizeAdminDeliveryRequest(req *adminDeliveryRequest) {
	req.Channel = strings.ToLower(strings.TrimSpace(req.Channel))
	req.EntityType = strings.ToLower(strings.TrimSpace(req.EntityType))
	req.Kind = strings.ToLower(strings.TrimSpace(req.Kind))
	req.HuifuID = strings.TrimSpace(req.HuifuID)
	req.ReqDate = strings.TrimSpace(req.ReqDate)
	req.ReqSeqID = strings.TrimSpace(req.ReqSeqID)
	req.HFSeqID = strings.TrimSpace(req.HFSeqID)
	req.PreOrderID = strings.TrimSpace(req.PreOrderID)
	req.Outcome = strings.ToLower(strings.TrimSpace(req.Outcome))
}

func validateAdminDeliveryRequest(req adminDeliveryRequest) error {
	if req.Channel != "notify" && req.Channel != "webhook" {
		return usageError("channel must be notify or webhook")
	}
	switch req.EntityType {
	case "payment", "refund", "close":
	default:
		return usageError("entity_type must be payment, refund, or close")
	}
	if req.ReqSeqID == "" && req.HFSeqID == "" && req.PreOrderID == "" {
		return usageError("req_seq_id is required")
	}
	if req.Outcome != "success" && req.Outcome != "failure" {
		return usageError("outcome must be success or failure")
	}
	return nil
}

func adminNotificationDeliveryResponse(delivery NotificationDelivery) map[string]any {
	delivery = sanitizeNotificationDeliveryForOutput(delivery)
	return map[string]any{
		"id":                 delivery.ID,
		"time":               delivery.Time,
		"payment_req_seq_id": delivery.PaymentReqSeqID,
		"target_redacted":    firstNonEmpty(delivery.TargetRedacted, redactTarget(delivery.Target)),
		"status":             delivery.Status,
		"expected_ack":       delivery.ExpectedACK,
		"ack_body":           delivery.AckBody,
		"error":              delivery.Error,
		"diagnosis":          delivery.Diagnosis,
		"duplicate":          delivery.Duplicate,
		"resp_data_sha256":   delivery.RespDataSHA256,
		"resp_data_keys":     delivery.RespDataKeys,
		"attempts":           delivery.Attempts,
	}
}

func adminWebhookDeliveryResponses(deliveries []WebhookDelivery) []map[string]any {
	out := make([]map[string]any, 0, len(deliveries))
	for _, delivery := range deliveries {
		out = append(out, adminWebhookDeliveryResponse(delivery))
	}
	return out
}

func adminWebhookDeliveryResponse(delivery WebhookDelivery) map[string]any {
	delivery = sanitizeWebhookDeliveryForOutput(delivery)
	return map[string]any{
		"id":              delivery.ID,
		"time":            delivery.Time,
		"event_type":      delivery.EventType,
		"entity_id":       delivery.EntityID,
		"target_redacted": firstNonEmpty(delivery.TargetRedacted, redactTarget(delivery.Target)),
		"status":          delivery.Status,
		"sign_sha256":     signatureDigest(delivery.Sign),
		"raw_body_sha256": delivery.RawBodySHA256,
		"payload_keys":    delivery.PayloadKeys,
		"error":           delivery.Error,
		"diagnosis":       delivery.Diagnosis,
		"attempts":        delivery.Attempts,
	}
}

func (a *App) adminNotifyDelivery(req adminDeliveryRequest) (NotificationDelivery, bool, error) {
	switch req.EntityType {
	case "payment":
		a.mu.Lock()
		p, err := a.resolvePaymentByAdminLocked(req)
		if err != nil {
			a.mu.Unlock()
			return NotificationDelivery{}, false, err
		}
		payment := clonePaymentSnapshotLocked(p)
		a.mu.Unlock()
		if payment.NotifyURL == "" {
			return NotificationDelivery{}, false, usageError("payment has no notify_url")
		}
		payment.State = deliveryState(req.Outcome)
		respData := a.notificationRespData(payment)
		applyManualNotificationOutcome(respData, req.Outcome)
		delivery, err := a.deliverNotificationPayloadWithEnvelope(payment.ReqSeqID, payment.NotifyURL, respData, a.paymentNotificationOuterEnvelope(payment), false)
		a.recordAdminNotification(req, delivery, err)
		return delivery, true, err
	case "refund":
		a.mu.Lock()
		rf, err := a.resolveRefundByAdminLocked(req)
		if err != nil {
			a.mu.Unlock()
			return NotificationDelivery{}, false, err
		}
		refund := cloneRefundSnapshotLocked(rf)
		a.mu.Unlock()
		if refund.NotifyURL == "" {
			return NotificationDelivery{}, false, usageError("refund has no notify_url")
		}
		refund.State = deliveryState(req.Outcome)
		respData := a.refundNotificationRespData(refund)
		applyManualNotificationOutcome(respData, req.Outcome)
		delivery, err := a.deliverNotificationPayload(refund.ReqSeqID, refund.NotifyURL, respData, false)
		a.recordAdminNotification(req, delivery, err)
		return delivery, true, err
	case "close":
		a.mu.Lock()
		cl, err := a.resolveCloseByAdminLocked(req)
		if err != nil {
			a.mu.Unlock()
			return NotificationDelivery{}, false, err
		}
		closeOp := *cl
		a.mu.Unlock()
		if closeOp.NotifyURL == "" {
			return NotificationDelivery{}, false, usageError("close has no notify_url inherited from original payment")
		}
		closeOp.State = deliveryState(req.Outcome)
		respData := closeNotificationRespData(closeOp)
		applyManualNotificationOutcome(respData, req.Outcome)
		delivery, err := a.deliverNotificationPayload(closeOp.ReqSeqID, closeOp.NotifyURL, respData, false)
		a.recordAdminNotification(req, delivery, err)
		return delivery, true, err
	default:
		return NotificationDelivery{}, false, usageError("unsupported notify entity type")
	}
}

func (a *App) handleAdminHostingSuccess(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !a.authorized(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	if !a.validCSRF(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "csrf_required"})
		return
	}
	preOrderID, reqSeqID, huifuID, reqDate, err := readHostingConfirmIDs(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	payment, err := a.simulateHostingSuccessWithScope(preOrderID, reqSeqID, huifuID, reqDate)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"huifu_id":     payment.HuifuID,
		"req_date":     payment.ReqDate,
		"req_seq_id":   payment.ReqSeqID,
		"pre_order_id": payment.PreOrderID,
		"state":        payment.State,
		"next":         "queryorderinfo",
	})
}

func (a *App) simulateHostingSuccess(preOrderID, reqSeqID string) (Payment, error) {
	return a.simulateHostingSuccessWithScope(preOrderID, reqSeqID, "", "")
}

func (a *App) simulateHostingSuccessWithScope(preOrderID, reqSeqID, huifuID, reqDate string) (Payment, error) {
	a.mu.Lock()
	payment, err := a.findHostingCallbackPaymentLocked(preOrderID, reqSeqID, huifuID, reqDate)
	if err != nil {
		a.mu.Unlock()
		return Payment{}, usageError(err.Error())
	}
	if payment.State == "F" {
		a.mu.Unlock()
		return Payment{}, usageError("hosting order is already closed or failed")
	}
	if closeOp := a.lookupCloseForPaymentLocked(payment); closeOp != nil && closeOp.State == "S" {
		a.mu.Unlock()
		return Payment{}, usageError("hosting order is already closed or failed")
	}
	payment.HostingCallbackSeen = true
	payment.HostingConfirmed = true
	payment.ConfirmCount++
	payment.State = "S"
	snapshot := clonePaymentSnapshotLocked(payment)
	a.mu.Unlock()
	a.record("hosting.admin_success", "", snapshot.ReqSeqID, map[string]any{
		"huifu_id":     snapshot.HuifuID,
		"req_date":     snapshot.ReqDate,
		"pre_order_id": snapshot.PreOrderID,
		"state":        snapshot.State,
	})
	a.maybeNotifyPayment(snapshot.Kind, snapshot.HuifuID, snapshot.ReqDate, snapshot.ReqSeqID)
	a.maybeWebhookPayment(snapshot.Kind, snapshot.HuifuID, snapshot.ReqDate, snapshot.ReqSeqID)
	return snapshot, nil
}

func (a *App) adminWebhookDelivery(req adminDeliveryRequest) ([]WebhookDelivery, bool, error) {
	targets := a.webhookTargetsSnapshot()
	if len(targets) == 0 {
		return nil, false, usageError("no webhook targets configured")
	}

	var eventType string
	var entityID string
	var payload map[string]any
	switch req.EntityType {
	case "payment":
		a.mu.Lock()
		p, err := a.resolvePaymentByAdminLocked(req)
		if err != nil {
			a.mu.Unlock()
			return nil, false, err
		}
		payment := clonePaymentSnapshotLocked(p)
		a.mu.Unlock()
		payment.State = deliveryState(req.Outcome)
		eventType = webhookEventPayment
		entityID = payment.ReqSeqID
		payload = paymentWebhookPayload(payment)
	case "refund":
		a.mu.Lock()
		rf, err := a.resolveRefundByAdminLocked(req)
		if err != nil {
			a.mu.Unlock()
			return nil, false, err
		}
		refund := cloneRefundSnapshotLocked(rf)
		a.mu.Unlock()
		refund.State = deliveryState(req.Outcome)
		eventType = webhookEventRefund
		entityID = refund.ReqSeqID
		payload = refundWebhookPayloadWithCompat(refund, a.r4BundleCompat)
	case "close":
		a.mu.Lock()
		cl, err := a.resolveCloseByAdminLocked(req)
		if err != nil {
			a.mu.Unlock()
			return nil, false, err
		}
		closeOp := *cl
		a.mu.Unlock()
		closeOp.State = deliveryState(req.Outcome)
		eventType = webhookEventClose
		entityID = closeOp.ReqSeqID
		payload = closeWebhookPayload(closeOp)
	default:
		return nil, false, usageError("unsupported webhook entity type")
	}
	payload["sandbox_manual_outcome"] = req.Outcome

	deliveries := make([]WebhookDelivery, 0, len(targets))
	var errorsOut []string
	for _, target := range targets {
		delivery, err := a.deliverWebhook(target, eventType, entityID, payload)
		deliveries = append(deliveries, delivery)
		a.recordAdminWebhook(req, delivery, err)
		if err != nil {
			errorsOut = append(errorsOut, err.Error())
		}
	}
	if len(errorsOut) > 0 {
		return deliveries, true, errors.New(strings.Join(errorsOut, "; "))
	}
	return deliveries, true, nil
}

func (a *App) resolvePaymentByAdminLocked(req adminDeliveryRequest) (*Payment, error) {
	if req.PreOrderID != "" && req.Kind == "" && req.HuifuID == "" && req.ReqDate == "" && req.ReqSeqID == "" && req.HFSeqID == "" {
		if p := a.prePayment[req.PreOrderID]; p != nil {
			return p, nil
		}
		return nil, usageError("unknown payment " + req.PreOrderID)
	}
	if req.HFSeqID != "" && req.Kind == "" && req.HuifuID == "" && req.ReqDate == "" && req.ReqSeqID == "" && req.PreOrderID == "" {
		if p := a.hfPayment[req.HFSeqID]; p != nil {
			return p, nil
		}
		return nil, usageError("unknown payment " + req.HFSeqID)
	}
	var matched *Payment
	matches := 0
	for _, p := range a.allPaymentsLocked() {
		if p == nil {
			continue
		}
		if req.Kind != "" && p.Kind != req.Kind {
			continue
		}
		if req.HuifuID != "" && p.HuifuID != req.HuifuID {
			continue
		}
		if req.ReqDate != "" && p.ReqDate != req.ReqDate {
			continue
		}
		if req.ReqSeqID != "" && p.ReqSeqID != req.ReqSeqID {
			continue
		}
		if req.HFSeqID != "" && p.HFSeqID != req.HFSeqID {
			continue
		}
		if req.PreOrderID != "" && p.PreOrderID != req.PreOrderID {
			continue
		}
		matched = p
		matches++
	}
	label := firstNonEmpty(req.ReqSeqID, req.PreOrderID, req.HFSeqID)
	if matches == 0 {
		return nil, usageError("unknown payment " + label)
	}
	if matches > 1 {
		return nil, usageError("ambiguous payment " + label + "; specify kind, huifu_id, req_date, hf_seq_id, or pre_order_id")
	}
	return matched, nil
}

func (a *App) resolveRefundByAdminLocked(req adminDeliveryRequest) (*RefundOperation, error) {
	var matched *RefundOperation
	matches := 0
	for _, rf := range a.allRefundsLocked() {
		if rf == nil {
			continue
		}
		if req.Kind != "" && rf.Kind != req.Kind {
			continue
		}
		if req.HuifuID != "" && rf.HuifuID != req.HuifuID {
			continue
		}
		if req.ReqDate != "" && rf.ReqDate != req.ReqDate {
			continue
		}
		if req.ReqSeqID != "" && rf.ReqSeqID != req.ReqSeqID {
			continue
		}
		if req.HFSeqID != "" && rf.HFSeqID != req.HFSeqID {
			continue
		}
		matched = rf
		matches++
	}
	label := firstNonEmpty(req.ReqSeqID, req.HFSeqID)
	if matches == 0 {
		return nil, usageError("unknown refund " + label)
	}
	if matches > 1 {
		return nil, usageError("ambiguous refund " + label + "; specify kind, huifu_id, req_date, or hf_seq_id")
	}
	return matched, nil
}

func (a *App) resolveCloseByAdminLocked(req adminDeliveryRequest) (*CloseOperation, error) {
	var matched *CloseOperation
	matches := 0
	for _, cl := range a.allClosesLocked() {
		if cl == nil {
			continue
		}
		if req.Kind != "" && cl.Kind != req.Kind {
			continue
		}
		if req.HuifuID != "" && cl.HuifuID != req.HuifuID {
			continue
		}
		if req.ReqDate != "" && cl.ReqDate != req.ReqDate {
			continue
		}
		if req.ReqSeqID != "" && cl.ReqSeqID != req.ReqSeqID {
			continue
		}
		matched = cl
		matches++
	}
	if matches == 0 {
		return nil, usageError("unknown close " + req.ReqSeqID)
	}
	if matches > 1 {
		return nil, usageError("ambiguous close " + req.ReqSeqID + "; specify kind, huifu_id, or req_date")
	}
	return matched, nil
}

func deliveryState(outcome string) string {
	if outcome == "success" {
		return "S"
	}
	return "F"
}

func applyManualNotificationOutcome(respData map[string]any, outcome string) {
	respData["sandbox_manual_outcome"] = outcome
	if outcome == "success" {
		respData["resp_code"] = "00000000"
		respData["resp_desc"] = "success"
		applyState(respData, "S")
		return
	}
	respData["resp_code"] = "LS200099"
	respData["resp_desc"] = "sandbox manual failure"
	applyState(respData, "F")
}

func applyState(respData map[string]any, state string) {
	for _, key := range []string{"trans_stat", "close_stat"} {
		if _, ok := respData[key]; ok {
			respData[key] = state
		}
	}
	if _, ok := respData["order_stat"]; ok {
		respData["order_stat"] = hostingOrderStatFromTransState(state)
	}
}

func (a *App) recordAdminNotification(req adminDeliveryRequest, delivery NotificationDelivery, err error) {
	details := map[string]any{
		"channel":          req.Channel,
		"entity_type":      req.EntityType,
		"outcome":          req.Outcome,
		"target":           delivery.TargetRedacted,
		"status":           delivery.Status,
		"attempts":         len(delivery.Attempts),
		"expected_ack":     delivery.ExpectedACK,
		"resp_data_sha256": delivery.RespDataSHA256,
		"manual":           true,
	}
	if delivery.Diagnosis != "" {
		details["diagnosis"] = delivery.Diagnosis
	}
	if err != nil {
		details["error"] = sanitizePlainLogText(err.Error())
	}
	a.record("admin.notify_delivery", "", req.ReqSeqID, details)
}

func (a *App) recordAdminWebhook(req adminDeliveryRequest, delivery WebhookDelivery, err error) {
	details := map[string]any{
		"channel":          req.Channel,
		"entity_type":      req.EntityType,
		"outcome":          req.Outcome,
		"event_type":       delivery.EventType,
		"target":           delivery.TargetRedacted,
		"status":           delivery.Status,
		"attempts":         len(delivery.Attempts),
		"raw_body_sha256":  delivery.RawBodySHA256,
		"signature_scheme": "md5(raw_body+endpoint_key)",
		"manual":           true,
	}
	if delivery.Diagnosis != "" {
		details["diagnosis"] = delivery.Diagnosis
	}
	if err != nil {
		details["error"] = sanitizePlainLogText(err.Error())
	}
	a.record("admin.webhook_delivery", "", req.ReqSeqID, details)
}

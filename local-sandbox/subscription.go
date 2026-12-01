package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	subNotifyMsgBindCard  = "BindCard"
	subNotifyMsgDeduction = "AutomaticDeduction"
	subNotifyMsgRelease   = "BillRelease"
	subNotifyMsgInPreRef  = "InPreRefund"
	subNotifyMsgIcsRef    = "IcsAutoRefund"
)

type Subscription struct {
	ReqSeqID            string   `json:"req_seq_id"`
	ReqDate             string   `json:"req_date"`
	ProjectNo           string   `json:"project_no"`
	TemplateID          string   `json:"template_id"`
	UserNo              string   `json:"user_no"`
	AuthToken           string   `json:"auth_token"`
	MultiPeriodNo       string   `json:"multi_period_no"`
	MultiPeriodName     string   `json:"multi_period_name"`
	MultiPeriodStatus   string   `json:"multi_period_status"`
	BindCardMethod      string   `json:"bind_card_method,omitempty"`
	DeductionFirstForce string   `json:"deduction_first_force,omitempty"`
	BindStatus          string   `json:"bind_status,omitempty"`
	BindCardMask        string   `json:"bind_card_mask,omitempty"`
	CardMobileMask      string   `json:"card_mobile_mask,omitempty"`
	CardNameMasked      string   `json:"card_name_masked,omitempty"`
	BankID              string   `json:"bank_id"`
	BankName            string   `json:"bank_name,omitempty"`
	BindCardTime        string   `json:"bind_card_time,omitempty"`
	DCType              string   `json:"dc_type,omitempty"`
	CustomNotifyURL     string   `json:"custom_notify_url,omitempty"`
	PageRetURL          string   `json:"page_ret_url,omitempty"`
	AgreementRef        string   `json:"agreement_ref,omitempty"`
	AgreementURL        string   `json:"agreement_url,omitempty"`
	BillNos             []string       `json:"bill_nos"`
	TotalAmtFen         int64          `json:"total_amt_fen"`
	CreatedAt           string         `json:"created_at"`
	BindCardPayload     map[string]any `json:"-"`
}

type SubscriptionBill struct {
	BillNo           string `json:"bill_no"`
	BillName         string `json:"bill_name"`
	MultiPeriodNo    string `json:"multi_period_no"`
	MultiPeriodNum   string `json:"multi_period_num"`
	ProjectNo        string `json:"project_no"`
	ProjectName      string `json:"project_name"`
	UserNo           string `json:"user_no"`
	TemplateID       string `json:"template_id"`
	BillAmt          string `json:"bill_amt"`
	BillAmtFen       int64  `json:"bill_amt_fen"`
	ChargeAmt        string `json:"charge_amt"`
	ChargeAmtFen     int64  `json:"charge_amt_fen"`
	WaitChargeAmt    string `json:"wait_charge_amt"`
	WaitChargeAmtFen int64  `json:"wait_charge_amt_fen"`
	RefundedAmt      string `json:"refunded_amt"`
	RefundedFen      int64  `json:"refunded_fen"`
	Status           string `json:"status"`
	BillReleaseDate  string `json:"bill_release_date"`
	PaymentDueDate   string `json:"payment_due_date"`
	BillEndDate      string `json:"bill_end_date"`
	BillRemark       string `json:"bill_remark,omitempty"`
	HFSeqID          string `json:"hf_seq_id,omitempty"`
	SysSeqID         string `json:"sys_seq_id,omitempty"`
	ChargeBeginDate  string `json:"charge_begin_date,omitempty"`
	ChargeEndDate    string `json:"charge_end_date,omitempty"`
	StopTime         string `json:"stop_time,omitempty"`
	SmsCount         int    `json:"sms_count"`
}

type SubscriptionSmsRecord struct {
	ReqSeqID            string `json:"req_seq_id"`
	ReqDate             string `json:"req_date"`
	BillNo              string `json:"bill_no"`
	SendTime            string `json:"send_time"`
	SmsNotificationType string `json:"sms_notification_type"`
	Status              string `json:"status"`
	UserMobileMask      string `json:"user_mobile_mask,omitempty"`
}

type SubscriptionRefund struct {
	ReqSeqID             string         `json:"req_seq_id"`
	ReqDate              string         `json:"req_date"`
	ProjectNo            string         `json:"project_no"`
	UserNo               string         `json:"user_no"`
	MultiPeriodNo        string         `json:"multi_period_no"`
	BillNo               string         `json:"bill_no"`
	RefundAmt            string         `json:"refund_amt"`
	RefundAmtFen         int64          `json:"refund_amt_fen"`
	TransStat            string         `json:"trans_stat"`
	Source               string         `json:"source,omitempty"`
	HFSeqID              string         `json:"hf_seq_id"`
	HFReqID              string         `json:"hf_req_id,omitempty"`
	OrgHFSeqID           string         `json:"org_hf_seq_id,omitempty"`
	OrgReqSeqID          string         `json:"org_req_seq_id,omitempty"`
	OrgPaymentResolution string         `json:"org_payment_resolution,omitempty"`
	TicketID             string         `json:"ticket_id,omitempty"`
	Remark               string         `json:"remark,omitempty"`
	CustomNotifyURL      string         `json:"custom_notify_url,omitempty"`
	FinishTime           string         `json:"finish_time,omitempty"`
	QueryCount           int            `json:"query_count"`
	Settled              bool           `json:"settled"`
	Notified             bool           `json:"notified"`
	Payload              map[string]any `json:"-"`
}

type SubscriptionDeduction struct {
	ReqSeqID      string         `json:"req_seq_id"`
	ReqDate       string         `json:"req_date"`
	MultiPeriodNo string         `json:"multi_period_no"`
	BillNo        string         `json:"bill_no"`
	SysSeqID      string         `json:"sys_seq_id,omitempty"`
	HFSeqID       string         `json:"hf_seq_id,omitempty"`
	PayStatus     string         `json:"pay_status"`
	PayAmt        string         `json:"pay_amt"`
	PayAmtFen     int64          `json:"pay_amt_fen"`
	Payload       map[string]any `json:"-"`
}

type subIdempotentEntry struct {
	Digest   string
	Response map[string]any
}

type subMutatingEntry struct {
	ReqDate string
	Digest  string
}

type subAuthTokenEntry struct {
	UserNo    string
	ExpiresAt time.Time
}

type kacEnvelope struct {
	SysID     string
	ProductID string
	Sign      string
	Data      map[string]any
}

var (
	kacAmountPattern = regexp.MustCompile(`^(?:0|[1-9][0-9]*)\.[0-9]{2}$`)
	kacDigitsPattern = regexp.MustCompile(`^[0-9]+$`)
)

func isKACPath(path string) bool {
	return strings.HasPrefix(path, "/kac-institutepay-ser/api/")
}

func (a *App) registerSubscriptionGatewayRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/kac-institutepay-ser/api/subscription/open", a.handleKACSubscriptionOpen)
	mux.HandleFunc("/kac-institutepay-ser/api/subscription/query", a.handleKACSubscriptionQuery)
	mux.HandleFunc("/kac-institutepay-ser/api/multiperiod/query", a.handleKACMultiperiodQuery)
	mux.HandleFunc("/kac-institutepay-ser/api/bill/query2", a.handleKACBillQuery)
	mux.HandleFunc(kacLegacyBillQueryPath, a.handleKACBillQuery)
	mux.HandleFunc("/kac-institutepay-ser/api/multiperiod/stop", a.handleKACSubscriptionStop)
	mux.HandleFunc("/kac-institutepay-ser/api/bill/stop", a.handleKACBillStop)
	mux.HandleFunc("/kac-institutepay-ser/api/refund", a.handleKACRefund)
	mux.HandleFunc("/kac-institutepay-ser/api/refund/query", a.handleKACRefundQuery)
	mux.HandleFunc("/kac-institutepay-ser/api/contract/sms/send/record", a.handleKACSmsSendRecord)
}

func (a *App) registerSubscriptionControlRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/__merchant/subscription/authorize", a.handleSubscriptionAuthorize)
	mux.HandleFunc("/__admin/subscription/bind", a.handleAdminSubscriptionBind)
	mux.HandleFunc("/__admin/subscription/notify-target", a.handleAdminSubscriptionNotifyTarget)
	mux.HandleFunc("/__admin/subscription/deliver", a.handleAdminSubscriptionDeliver)
}

func (a *App) readKACEnvelope(w http.ResponseWriter, r *http.Request, endpoint string) (kacEnvelope, bool) {
	var env kacEnvelope
	if r.Method != http.MethodPost {
		markGatewaySignatureStatus(r, "not_verified")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return env, false
	}
	if !strings.Contains(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
		markGatewaySignatureStatus(r, "not_verified")
		http.Error(w, "Content-Type must be application/json", http.StatusUnsupportedMediaType)
		return env, false
	}
	if len(r.Header.Values("jpt-x-skill-source")) > 1 || len(r.Header.Values("jpt-x-skill-huifu_id")) > 1 {
		markGatewaySignatureStatus(r, "not_verified")
		a.writeKACData(w, kacError("22000004", "duplicate skill tracking header"))
		return env, false
	}
	sourceHdr := r.Header.Get("jpt-x-skill-source")
	if !isValidPrintableASCIIHeader(sourceHdr, 0) {
		markGatewaySignatureStatus(r, "not_verified")
		a.writeKACData(w, kacError("22000004", "missing or invalid jpt-x-skill-source header"))
		return env, false
	}
	huifuHdr := r.Header.Get("jpt-x-skill-huifu_id")
	if !isValidPrintableASCIIHeader(huifuHdr, 32) {
		markGatewaySignatureStatus(r, "not_verified")
		a.writeKACData(w, kacError("22000004", "missing or invalid jpt-x-skill-huifu_id header"))
		return env, false
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 10<<20))
	if err != nil {
		markGatewaySignatureStatus(r, "invalid_envelope")
		http.Error(w, err.Error(), http.StatusBadRequest)
		return env, false
	}
	parsed, err := parseKACJSON(body, false)
	if err != nil {
		markGatewaySignatureStatus(r, "invalid_envelope")
		a.writeKACData(w, kacError("22000004", "invalid KAC JSON request: "+err.Error()))
		return env, false
	}
	top, ok := parsed.(map[string]any)
	if !ok {
		markGatewaySignatureStatus(r, "invalid_envelope")
		a.writeKACData(w, kacError("LS000001", "request body must be a JSON object"))
		return env, false
	}
	for k := range top {
		if k != "sys_id" && k != "product_id" && k != "sign" && k != "data" {
			markGatewaySignatureStatus(r, "invalid_envelope")
			a.writeKACData(w, kacError("LS000001", "unknown envelope field "+k))
			return env, false
		}
	}
	sysID, _ := top["sys_id"].(string)
	if !isValidPrintableASCIIHeader(sysID, 32) {
		markGatewaySignatureStatus(r, "invalid_envelope")
		a.writeKACData(w, kacError("LS000001", "invalid or missing sys_id"))
		return env, false
	}
	if productRaw, hasProduct := top["product_id"]; hasProduct && productRaw != nil {
		productID, ok := productRaw.(string)
		if !ok || len(productID) == 0 || len(productID) > 32 {
			markGatewaySignatureStatus(r, "invalid_envelope")
			a.writeKACData(w, kacError("LS000001", "invalid product_id"))
			return env, false
		}
		env.ProductID = productID
	}
	signStr, _ := top["sign"].(string)
	dataMap, ok := top["data"].(map[string]any)
	if signStr == "" || len(signStr) > 512 || !ok {
		markGatewaySignatureStatus(r, "invalid_envelope")
		a.writeKACData(w, kacError("LS000001", "invalid request envelope"))
		return env, false
	}
	env.SysID = sysID
	env.Sign = signStr
	env.Data = dataMap

	if huifuHdr != env.SysID {
		markGatewaySignatureStatus(r, "not_verified")
		a.writeKACData(w, kacError("22000004", "jpt-x-skill-huifu_id must equal envelope sys_id"))
		return env, false
	}
	if a.creds.SysID != "" && env.SysID != a.creds.SysID {
		markGatewaySignatureStatus(r, "not_verified")
		a.writeKACData(w, kacError("LS000008", "sys_id does not match credential profile"))
		return env, false
	}
	if env.ProductID != "" && a.creds.ProductID != "" && env.ProductID != a.creds.ProductID {
		markGatewaySignatureStatus(r, "not_verified")
		a.writeKACData(w, kacError("LS000008", "product_id does not match credential profile"))
		return env, false
	}
	if err := verifyKACData(env.Data, env.Sign, a.creds.MerchantPublic); err != nil {
		markGatewaySignatureStatus(r, "failed")
		a.record("signature.invalid", endpoint, "", map[string]any{"error": err.Error()})
		a.writeKACData(w, kacError("LS000003", "invalid request signature"))
		return env, false
	}
	markGatewaySignatureStatus(r, "verified")
	if a.applyKACFault(w, r, env, endpoint) {
		return env, false
	}
	return env, true
}

func (a *App) applyKACFault(w http.ResponseWriter, r *http.Request, env kacEnvelope, endpoint string) bool {
	scenario := strings.ToUpper(strings.TrimSpace(r.Header.Get("jpt-x-sandbox-scenario")))
	if scenario == "" {
		return false
	}
	reqSeqID := stringValue(env.Data["req_seq_id"])
	switch scenario {
	case "FAULT-500", "HTTP-500", "500":
		a.record("fault.injected", endpoint, reqSeqID, map[string]any{"scenario": scenario})
		http.Error(w, "local sandbox injected HTTP 500", http.StatusInternalServerError)
		return true
	case "FAULT-TIMEOUT", "TIMEOUT":
		a.record("fault.injected", endpoint, reqSeqID, map[string]any{"scenario": scenario})
		if a.faultTimeoutDelay > 0 {
			time.Sleep(a.faultTimeoutDelay)
		}
		http.Error(w, "local sandbox injected timeout", http.StatusGatewayTimeout)
		return true
	case "FAULT-BUSINESS-FAIL", "BUSINESS-FAIL", "BUSINESS_FAIL":
		a.record("fault.injected", endpoint, reqSeqID, map[string]any{"scenario": scenario})
		a.writeKACData(w, kacError("90000000", "injected KAC business failure"))
		return true
	default:
		return false
	}
}

func (a *App) writeKACData(w http.ResponseWriter, data map[string]any) {
	canonicalData, err := canonicalKACJSON(data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	signature, err := signRaw(canonicalData, a.creds.GatewayPrivate)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sigJSON, _ := json.Marshal(signature)
	w.Header().Set("Content-Type", "application/json;charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"data":` + canonicalData + `,"sign":` + string(sigJSON) + "}\n"))
}

func kacError(code, desc string) map[string]any {
	return map[string]any{
		"resp_code": code,
		"resp_desc": "[LOCAL-SANDBOX] " + desc,
	}
}

func isValidPrintableASCIIHeader(val string, maxLen int) bool {
	if val == "" || strings.TrimSpace(val) != val {
		return false
	}
	if maxLen > 0 && len(val) > maxLen {
		return false
	}
	for i := 0; i < len(val); i++ {
		if val[i] < 0x20 || val[i] > 0x7E {
			return false
		}
	}
	return true
}

type kacFieldRule struct {
	Name      string
	Required  bool
	MaxLen    int
	FixedLen  bool
	DateFmt   string // "date" or "datetime"
	Amount    bool
	AllowedIn []string
	URLField  bool
}

func validateKACFields(data map[string]any, rules []kacFieldRule) error {
	allowed := make(map[string]struct{}, len(rules))
	for _, rule := range rules {
		allowed[rule.Name] = struct{}{}
		raw, exists := data[rule.Name]
		if !exists || raw == nil {
			if rule.Required {
				return fmt.Errorf("missing required field %s", rule.Name)
			}
			continue
		}
		str, ok := raw.(string)
		if !ok {
			return fmt.Errorf("field %s must be a string", rule.Name)
		}
		if str == "" {
			if rule.Required {
				return fmt.Errorf("missing required field %s", rule.Name)
			}
			continue
		}
		if !utf8.ValidString(str) {
			return fmt.Errorf("field %s contains invalid UTF-8", rule.Name)
		}
		charLen := utf8.RuneCountInString(str)
		if rule.MaxLen > 0 {
			if rule.FixedLen && charLen != rule.MaxLen {
				return fmt.Errorf("field %s must be %d characters", rule.Name, rule.MaxLen)
			}
			if !rule.FixedLen && charLen > rule.MaxLen {
				return fmt.Errorf("field %s exceeds max length %d", rule.Name, rule.MaxLen)
			}
		}
		if rule.DateFmt == "date" {
			if len(str) != 8 || !kacDigitsPattern.MatchString(str) {
				return fmt.Errorf("field %s must be yyyyMMdd", rule.Name)
			}
			if _, err := time.Parse("20060102", str); err != nil {
				return fmt.Errorf("field %s is not a valid calendar date", rule.Name)
			}
		} else if rule.DateFmt == "datetime" {
			if len(str) != 14 || !kacDigitsPattern.MatchString(str) {
				return fmt.Errorf("field %s must be yyyyMMddHHmmss", rule.Name)
			}
			if _, err := time.Parse("20060102150405", str); err != nil {
				return fmt.Errorf("field %s is not a valid calendar datetime", rule.Name)
			}
		}
		if rule.Amount {
			if !kacAmountPattern.MatchString(str) || str == "0.00" {
				return fmt.Errorf("field %s must be > 0.00 with 2 decimals", rule.Name)
			}
		}
		if len(rule.AllowedIn) > 0 {
			matched := false
			for _, candidate := range rule.AllowedIn {
				if str == candidate {
					matched = true
					break
				}
			}
			if !matched {
				return fmt.Errorf("field %s has unsupported value %q", rule.Name, str)
			}
		}
		if rule.URLField {
			u, err := url.Parse(str)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || strings.ContainsAny(str, " \t\r\n") {
				return fmt.Errorf("field %s must be a valid http/https URL", rule.Name)
			}
		}
	}
	for k := range data {
		if _, ok := allowed[k]; !ok {
			return fmt.Errorf("unknown request field %s", k)
		}
	}
	return nil
}

func (a *App) checkKACIdempotencyByDateLocked(endpoint, reqDate, reqSeqID, digest string) (map[string]any, bool, error) {
	key := endpoint + "|" + reqDate + "|" + reqSeqID
	entry, ok := a.subIdempotency[key]
	if ok {
		if entry.Digest != digest {
			return nil, true, fmt.Errorf("idempotency conflict for %s (%s)", reqSeqID, reqDate)
		}
		return entry.Response, true, nil
	}
	return nil, false, nil
}

func (a *App) storeKACIdempotencyByDateLocked(endpoint, reqDate, reqSeqID, digest string, resp map[string]any) {
	key := endpoint + "|" + reqDate + "|" + reqSeqID
	a.subIdempotency[key] = subIdempotentEntry{Digest: digest, Response: resp}
}

func (a *App) checkKACIdempotencyLocked(endpoint, reqDate, reqSeqID, digest string) (map[string]any, bool, error) {
	if resp, found, err := a.checkKACIdempotencyByDateLocked(endpoint, reqDate, reqSeqID, digest); found {
		return resp, true, err
	}
	if a.subMutatingSeq != nil {
		if m, exists := a.subMutatingSeq[endpoint+"|"+reqSeqID]; exists && m.ReqDate != reqDate {
			return nil, true, fmt.Errorf("duplicate req_seq_id %s with different req_date", reqSeqID)
		}
	}
	return nil, false, nil
}

func (a *App) storeKACIdempotencyLocked(endpoint, reqDate, reqSeqID, digest string, resp map[string]any) {
	a.storeKACIdempotencyByDateLocked(endpoint, reqDate, reqSeqID, digest, resp)
	if a.subMutatingSeq == nil {
		a.subMutatingSeq = map[string]subMutatingEntry{}
	}
	a.subMutatingSeq[endpoint+"|"+reqSeqID] = subMutatingEntry{ReqDate: reqDate, Digest: digest}
}

var errAmbiguousSubscriptionReqSeq = errors.New("ambiguous org_req_seq_id across multiple req_date values")

func (a *App) lookupSubscriptionByReqSeqLocked(reqSeqID string) (*Subscription, error) {
	if reqSeqID == "" || a.subByReqSeq == nil {
		return nil, nil
	}
	var matched []*Subscription
	for _, mpNo := range a.subByReqSeq[reqSeqID] {
		if sub := a.subscriptions[mpNo]; sub != nil {
			matched = append(matched, sub)
		}
	}
	if len(matched) == 0 {
		return nil, nil
	}
	if len(matched) == 1 {
		return matched[0], nil
	}
	return nil, errAmbiguousSubscriptionReqSeq
}

func (a *App) handleKACSubscriptionOpen(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/subscription/open")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 32},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "project_no", Required: true, MaxLen: 20},
		{Name: "auth_token", MaxLen: 32},
		{Name: "multi_period_name", MaxLen: 50},
		{Name: "multi_period_no", MaxLen: 128},
		{Name: "template_id", Required: true, MaxLen: 32},
		{Name: "bind_card_method", MaxLen: 1, FixedLen: true, AllowedIn: []string{"1", "2"}},
		{Name: "deduction_first_force", MaxLen: 1, AllowedIn: []string{"Y"}},
		{Name: "bill_nos", MaxLen: 2000},
		{Name: "card_name", Required: true, MaxLen: 32},
		{Name: "cert_no_rsa", Required: true, MaxLen: 2048},
		{Name: "mobile_no_rsa", Required: true, MaxLen: 2048},
		{Name: "card_no_rsa", MaxLen: 2048},
		{Name: "custom_notify_url", MaxLen: 512, URLField: true},
		{Name: "page_ret_url", MaxLen: 256, URLField: true},
		{Name: "bank_id", Required: true, MaxLen: 8},
		{Name: "dc_type", MaxLen: 1, AllowedIn: []string{"C", "D", "S"}},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	bindMethod := stringValue(env.Data["bind_card_method"])
	if bindMethod == "1" && stringValue(env.Data["card_no_rsa"]) == "" {
		a.writeKACData(w, kacError("22000004", "card_no_rsa is required when bind_card_method=1"))
		return
	}
	var parsedBillNos []string
	if billNosRaw := stringValue(env.Data["bill_nos"]); billNosRaw != "" {
		parts := strings.Split(billNosRaw, ";")
		seen := map[string]bool{}
		for _, part := range parts {
			if part == "" || utf8.RuneCountInString(part) > 128 || seen[part] {
				a.writeKACData(w, kacError("22000004", "invalid bill_nos list"))
				return
			}
			seen[part] = true
		}
		parsedBillNos = parts
	}

	certPlain, err := decryptRSAPKCS1v15(stringValue(env.Data["cert_no_rsa"]), a.creds.GatewayPrivate)
	if err != nil {
		a.writeKACData(w, kacError("22000004", "cert_no_rsa: "+err.Error()))
		return
	}
	mobilePlain, err := decryptRSAPKCS1v15(stringValue(env.Data["mobile_no_rsa"]), a.creds.GatewayPrivate)
	if err != nil {
		a.writeKACData(w, kacError("22000004", "mobile_no_rsa: "+err.Error()))
		return
	}
	decrypted := map[string]string{
		"cert_no_rsa":   certPlain,
		"mobile_no_rsa": mobilePlain,
	}
	cardPlain := ""
	if cardEnc := stringValue(env.Data["card_no_rsa"]); cardEnc != "" {
		cardPlain, err = decryptRSAPKCS1v15(cardEnc, a.creds.GatewayPrivate)
		if err != nil {
			a.writeKACData(w, kacError("22000004", "card_no_rsa: "+err.Error()))
			return
		}
		decrypted["card_no_rsa"] = cardPlain
	}

	digest, err := kacLogicalDataDigest(env.Data, decrypted)
	if err != nil {
		a.writeKACData(w, kacError("90000000", "request digest failed"))
		return
	}
	reqSeqID := stringValue(env.Data["req_seq_id"])
	reqDate := stringValue(env.Data["req_date"])

	a.mu.Lock()
	if replay, found, conflictErr := a.checkKACIdempotencyByDateLocked("/kac-institutepay-ser/api/subscription/open", reqDate, reqSeqID, digest); found {
		a.mu.Unlock()
		if conflictErr != nil {
			a.record("idempotency.conflict", r.URL.Path, reqSeqID, map[string]any{"product": "kac"})
			a.writeKACData(w, kacError("22000004", conflictErr.Error()))
			return
		}
		a.record("subscription.idempotent_replay", r.URL.Path, reqSeqID, nil)
		a.writeKACData(w, replay)
		return
	}
	dateSeqKey := reqDate + "|" + reqSeqID
	if existingMP, ok := a.subByDateReqSeq[dateSeqKey]; ok && existingMP != "" {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "duplicate req_date + req_seq_id"))
		return
	}
	multiPeriodNo := stringValue(env.Data["multi_period_no"])
	if multiPeriodNo == "" {
		multiPeriodNo = nextID("MP")
	}
	if _, exists := a.subscriptions[multiPeriodNo]; exists {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "multi_period_no already exists"))
		return
	}
	if len(parsedBillNos) == 0 {
		for i := 1; i <= 3; i++ {
			parsedBillNos = append(parsedBillNos, fmt.Sprintf("BL%s%02d", shortHash(reqDate+":"+reqSeqID), i))
		}
	}
	for _, bno := range parsedBillNos {
		if _, exists := a.subBills[bno]; exists {
			a.mu.Unlock()
			a.writeKACData(w, kacError("22000004", "bill_no already exists: "+bno))
			return
		}
	}

	userNo := ""
	reqAuthToken := stringValue(env.Data["auth_token"])
	authToken := ""
	now := a.currentTimeLocked()
	if reqAuthToken != "" {
		if entry, ok := a.subAuthTokens[reqAuthToken]; ok && entry.UserNo != "" && now.Before(entry.ExpiresAt) {
			userNo = entry.UserNo
			authToken = reqAuthToken
		}
	}
	if userNo == "" {
		userNo = a.nextUniqueSubUserNoLocked(reqDate, reqSeqID, multiPeriodNo)
		authToken = a.nextUniqueSubAuthTokenLocked(userNo, reqAuthToken)
	}
	if a.subAuthTokens == nil {
		a.subAuthTokens = map[string]subAuthTokenEntry{}
	}
	a.subAuthTokens[authToken] = subAuthTokenEntry{UserNo: userNo, ExpiresAt: now.Add(2 * time.Hour)}

	multiPeriodName := firstNonEmpty(stringValue(env.Data["multi_period_name"]), "订阅服务-"+stringValue(env.Data["template_id"]))
	projectNo := stringValue(env.Data["project_no"])
	templateID := stringValue(env.Data["template_id"])
	agreementBase := a.controlBaseURL
	if agreementBase == "" {
		agreementBase = "http://127.0.0.1"
	}
	agreementRef := a.nextUniqueSubAuthRefLocked(multiPeriodNo)
	agreementURL := strings.TrimRight(agreementBase, "/") + "/__merchant/subscription/authorize?ref=" + agreementRef
	dcType := firstNonEmpty(stringValue(env.Data["dc_type"]), "D")

	totalFen := int64(0)
	for idx, bno := range parsedBillNos {
		billFen := int64(1000) // 10.00
		totalFen += billFen
		relDate, dueDate, endDate := subscriptionBillDates(reqDate, idx)
		bill := &SubscriptionBill{
			BillNo:           bno,
			BillName:         formatSubscriptionBillName(multiPeriodName, idx+1),
			MultiPeriodNo:    multiPeriodNo,
			MultiPeriodNum:   strconv.Itoa(idx + 1),
			ProjectNo:        projectNo,
			ProjectName:      "本地沙箱订阅项目",
			UserNo:           userNo,
			TemplateID:       templateID,
			BillAmt:          formatFen(billFen),
			BillAmtFen:       billFen,
			ChargeAmt:        "0.00",
			ChargeAmtFen:     0,
			WaitChargeAmt:    formatFen(billFen),
			WaitChargeAmtFen: billFen,
			RefundedAmt:      "0.00",
			RefundedFen:      0,
			Status:           "WAIT_RELEASE",
			BillReleaseDate:  relDate,
			PaymentDueDate:   dueDate,
			BillEndDate:      endDate,
			BillRemark:       fmt.Sprintf("第%d期账单", idx+1),
		}
		a.subBills[bno] = bill
	}

	sub := &Subscription{
		ReqSeqID:            reqSeqID,
		ReqDate:             reqDate,
		ProjectNo:           projectNo,
		TemplateID:          templateID,
		UserNo:              userNo,
		AuthToken:           authToken,
		MultiPeriodNo:       multiPeriodNo,
		MultiPeriodName:     multiPeriodName,
		MultiPeriodStatus:   "PROCESS",
		BindCardMethod:      bindMethod,
		DeductionFirstForce: stringValue(env.Data["deduction_first_force"]),
		BindStatus:          "",
		CardMobileMask:      maskTail(mobilePlain, 4),
		CardNameMasked:      maskName(stringValue(env.Data["card_name"])),
		BankID:              stringValue(env.Data["bank_id"]),
		DCType:              dcType,
		CustomNotifyURL:     stringValue(env.Data["custom_notify_url"]),
		PageRetURL:          stringValue(env.Data["page_ret_url"]),
		AgreementRef:        agreementRef,
		AgreementURL:        agreementURL,
		BillNos:             parsedBillNos,
		TotalAmtFen:         totalFen,
		CreatedAt:           time.Now().UTC().Format(time.RFC3339Nano),
	}
	if cardPlain != "" {
		sub.BindCardMask = "6222****" + tailDigits(cardPlain, 4)
	}
	a.subscriptions[multiPeriodNo] = sub
	if a.subByDateReqSeq == nil {
		a.subByDateReqSeq = map[string]string{}
	}
	a.subByDateReqSeq[dateSeqKey] = multiPeriodNo
	if a.subByReqSeq == nil {
		a.subByReqSeq = map[string][]string{}
	}
	a.subByReqSeq[reqSeqID] = append(a.subByReqSeq[reqSeqID], multiPeriodNo)

	resp := map[string]any{
		"resp_code":       "00000000",
		"resp_desc":       "受理成功",
		"req_date":        reqDate,
		"req_seq_id":      reqSeqID,
		"project_no":      projectNo,
		"user_no":         userNo,
		"multi_period_no": multiPeriodNo,
		"agreement_url":   agreementURL,
		"auth_token":      authToken,
	}
	a.storeKACIdempotencyByDateLocked("/kac-institutepay-ser/api/subscription/open", reqDate, reqSeqID, digest, resp)
	a.mu.Unlock()

	details := map[string]any{"multi_period_no": multiPeriodNo, "bill_count": len(parsedBillNos)}
	if sub.CustomNotifyURL != "" {
		details["custom_notify_url"] = redactTarget(sub.CustomNotifyURL)
		details["custom_notify_transport"] = "unconfirmed_official_boundary"
	}
	a.record("subscription.opened", r.URL.Path, multiPeriodNo, details)
	a.writeKACData(w, resp)
}

func (a *App) handleKACSubscriptionQuery(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/subscription/query")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "org_req_seq_id", Required: true, MaxLen: 128},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	orgReqSeqID := stringValue(env.Data["org_req_seq_id"])

	a.mu.Lock()
	sub, lookupErr := a.lookupSubscriptionByReqSeqLocked(orgReqSeqID)
	if errors.Is(lookupErr, errAmbiguousSubscriptionReqSeq) {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "原订阅请求流水号存在多日期匹配歧义，请改用 multiperiod/query 按 multi_period_no 查询"))
		return
	}
	if sub == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "原订阅请求流水号不存在"))
		return
	}
	subCopy := *sub
	details := make([]any, 0, len(sub.BillNos))
	for _, bno := range sub.BillNos {
		if bill := a.subBills[bno]; bill != nil {
			details = append(details, map[string]any{
				"bill_no":           bill.BillNo,
				"bill_status":       bill.Status,
				"bill_amt":          bill.BillAmt,
				"bill_release_date": bill.BillReleaseDate,
				"payment_due_date":  bill.PaymentDueDate,
				"bill_end_date":     bill.BillEndDate,
				"bill_remark":       bill.BillRemark,
			})
		}
	}
	a.mu.Unlock()

	bindStatus := ""
	bindCardMask := ""
	bankName := ""
	if subCopy.BindStatus == "S" {
		bindStatus = "S"
		bindCardMask = subCopy.BindCardMask
		bankName = subCopy.BankName
	}
	resp := map[string]any{
		"resp_code":                 "00000000",
		"resp_desc":                 "查询成功",
		"req_seq_id":                stringValue(env.Data["req_seq_id"]),
		"req_date":                  stringValue(env.Data["req_date"]),
		"project_no":                subCopy.ProjectNo,
		"user_no":                   subCopy.UserNo,
		"multi_period_name":         subCopy.MultiPeriodName,
		"multi_period_no":           subCopy.MultiPeriodNo,
		"multi_period_status":       subCopy.MultiPeriodStatus,
		"multi_period_total_amt":    formatFen(subCopy.TotalAmtFen),
		"size":                      formatKACFixedSize(len(details)),
		"bind_status":               bindStatus,
		"bind_card_mask":            bindCardMask,
		"bank_name":                 bankName,
		"multi_period_info_details": details,
	}
	a.record("subscription.query", r.URL.Path, subCopy.MultiPeriodNo, map[string]any{"bind_status": bindStatus, "status": subCopy.MultiPeriodStatus})
	a.writeKACData(w, resp)
}

func (a *App) handleKACMultiperiodQuery(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/multiperiod/query")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "multi_period_no", Required: true, MaxLen: 128},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	mpNo := stringValue(env.Data["multi_period_no"])

	a.mu.Lock()
	sub := a.subscriptions[mpNo]
	if sub == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "多期账单编号不存在"))
		return
	}
	subCopy := *sub
	details := make([]any, 0, len(sub.BillNos))
	for _, bno := range sub.BillNos {
		if bill := a.subBills[bno]; bill != nil {
			details = append(details, map[string]any{
				"bill_no":           bill.BillNo,
				"bill_status":       bill.Status,
				"bill_amt":          bill.BillAmt,
				"bill_release_date": bill.BillReleaseDate,
				"payment_due_date":  bill.PaymentDueDate,
				"bill_end_date":     bill.BillEndDate,
				"bill_remark":       bill.BillRemark,
				"multi_period_num":  bill.MultiPeriodNum,
			})
		}
	}
	a.mu.Unlock()

	bindStatus := ""
	bindCardMask := ""
	bankName := ""
	if subCopy.BindStatus == "S" {
		// T51/R18: multiperiod/query documents bind_status = "Y" when bound.
		bindStatus = "Y"
		bindCardMask = subCopy.BindCardMask
		bankName = subCopy.BankName
	}
	resp := map[string]any{
		"resp_code":                 "00000000",
		"resp_desc":                 "查询成功",
		"req_seq_id":                stringValue(env.Data["req_seq_id"]),
		"req_date":                  stringValue(env.Data["req_date"]),
		"project_no":                subCopy.ProjectNo,
		"user_no":                   subCopy.UserNo,
		"multi_period_name":         subCopy.MultiPeriodName,
		"multi_period_no":           subCopy.MultiPeriodNo,
		"multi_period_status":       subCopy.MultiPeriodStatus,
		"multi_period_total_amt":    formatFen(subCopy.TotalAmtFen),
		"size":                      formatKACFixedSize(len(details)),
		"bind_status":               bindStatus,
		"bind_card_mask":            bindCardMask,
		"bank_name":                 bankName,
		"multi_period_info_details": details,
	}
	a.record("subscription.multiperiod_query", r.URL.Path, subCopy.MultiPeriodNo, map[string]any{"bind_status": bindStatus, "status": subCopy.MultiPeriodStatus})
	a.writeKACData(w, resp)
}

const kacLegacyBillQueryPath = "/kac-institutepay-ser/api/bill/query"

func (a *App) handleKACBillQuery(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, r.URL.Path)
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "bill_no", Required: true, MaxLen: 32},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	billNo := stringValue(env.Data["bill_no"])

	a.mu.Lock()
	bill := a.subBills[billNo]
	if bill == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "账单号不存在"))
		return
	}
	billCopy := *bill
	a.mu.Unlock()

	scenario := strings.ToUpper(strings.TrimSpace(r.Header.Get("jpt-x-sandbox-scenario")))
	var billAmtVal any = billCopy.BillAmt
	var chargeAmtVal any = billCopy.ChargeAmt
	var waitChargeAmtVal any = billCopy.WaitChargeAmt
	if scenario == "SUB_DECIMAL_RESPONSE" {
		billAmtVal = kacDecimal{lexeme: billCopy.BillAmt}
		chargeAmtVal = kacDecimal{lexeme: billCopy.ChargeAmt}
		if r.URL.Path == kacLegacyBillQueryPath {
			waitChargeAmtVal = kacDecimal{lexeme: billCopy.WaitChargeAmt}
		}
	}
	resp := map[string]any{
		"resp_code":       "00000000",
		"resp_desc":       "查询成功",
		"req_seq_id":      stringValue(env.Data["req_seq_id"]),
		"req_date":        stringValue(env.Data["req_date"]),
		"project_no":      billCopy.ProjectNo,
		"project_name":    billCopy.ProjectName,
		"user_no":         billCopy.UserNo,
		"multi_period_no": billCopy.MultiPeriodNo,
		"remark":          billCopy.BillRemark,
		"bill_no":         billCopy.BillNo,
		"bill_name":       billCopy.BillName,
		"bill_amt":        billAmtVal,
		"charge_amt":      chargeAmtVal,
		"wait_charge_amt": waitChargeAmtVal,
		"status":          billCopy.Status,
		"template_id":     billCopy.TemplateID,
	}
	if billCopy.HFSeqID != "" {
		resp["hf_seq_id"] = billCopy.HFSeqID
		resp["charge_user_no"] = billCopy.UserNo
		resp["charge_begin_date"] = billCopy.ChargeBeginDate
		resp["charge_end_date"] = billCopy.ChargeEndDate
	}
	a.record("subscription.bill_query", r.URL.Path, billCopy.BillNo, map[string]any{"status": billCopy.Status})
	a.writeKACData(w, resp)
}

func (a *App) handleKACSubscriptionStop(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/multiperiod/stop")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "multi_period_no", Required: true, MaxLen: 128},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	digest, err := kacDataDigest(env.Data)
	if err != nil {
		a.writeKACData(w, kacError("90000000", "request digest failed"))
		return
	}
	reqSeqID := stringValue(env.Data["req_seq_id"])
	reqDate := stringValue(env.Data["req_date"])
	mpNo := stringValue(env.Data["multi_period_no"])

	a.mu.Lock()
	if replay, found, conflictErr := a.checkKACIdempotencyByDateLocked("/kac-institutepay-ser/api/multiperiod/stop", reqDate, reqSeqID, digest); found {
		a.mu.Unlock()
		if conflictErr != nil {
			a.writeKACData(w, kacError("22000004", conflictErr.Error()))
			return
		}
		a.writeKACData(w, replay)
		return
	}
	sub := a.subscriptions[mpNo]
	if sub == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "多期账单编号不存在"))
		return
	}
	sub.MultiPeriodStatus = "STOP"
	nowDT := a.currentDateTimeLocked()
	for _, bno := range sub.BillNos {
		if bill := a.subBills[bno]; bill != nil {
			if bill.Status == "WAIT_RELEASE" || bill.Status == "WAIT_CHARGE" || bill.Status == "PORTION_CHARGE" {
				bill.Status = "STOP"
				if bill.StopTime == "" {
					bill.StopTime = nowDT
				}
			}
		}
	}
	resp := map[string]any{
		"resp_code":       "00000000",
		"resp_desc":       "关闭成功",
		"req_seq_id":      reqSeqID,
		"req_date":        reqDate,
		"multi_period_no": mpNo,
	}
	a.storeKACIdempotencyByDateLocked("/kac-institutepay-ser/api/multiperiod/stop", reqDate, reqSeqID, digest, resp)
	a.mu.Unlock()

	a.record("subscription.stopped", r.URL.Path, mpNo, nil)
	a.writeKACData(w, resp)
}

func (a *App) handleKACBillStop(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/bill/stop")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "bill_no", Required: true, MaxLen: 32},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	digest, err := kacDataDigest(env.Data)
	if err != nil {
		a.writeKACData(w, kacError("90000000", "request digest failed"))
		return
	}
	reqSeqID := stringValue(env.Data["req_seq_id"])
	reqDate := stringValue(env.Data["req_date"])
	billNo := stringValue(env.Data["bill_no"])

	a.mu.Lock()
	if replay, found, conflictErr := a.checkKACIdempotencyLocked("/kac-institutepay-ser/api/bill/stop", reqDate, reqSeqID, digest); found {
		a.mu.Unlock()
		if conflictErr != nil {
			a.writeKACData(w, kacError("22000004", conflictErr.Error()))
			return
		}
		a.writeKACData(w, replay)
		return
	}
	bill := a.subBills[billNo]
	if bill == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "账单号不存在"))
		return
	}
	switch bill.Status {
	case "ALREADY_CHARGE", "REFUND":
		a.mu.Unlock()
		a.writeKACData(w, kacError("90000000", "已扣款或已退款账单不能终止"))
		return
	case "WAIT_RELEASE":
		a.mu.Unlock()
		a.writeKACData(w, kacError("90000000", "未出账账单不能终止"))
		return
	case "STOP":
		if bill.StopTime == "" {
			bill.StopTime = a.currentDateTimeLocked()
		}
	default:
		bill.Status = "STOP"
		bill.StopTime = a.currentDateTimeLocked()
	}
	stopTime := bill.StopTime
	resp := map[string]any{
		"resp_code":  "00000000",
		"resp_desc":  "终止成功",
		"req_seq_id": reqSeqID,
		"req_date":   reqDate,
		"bill_no":    billNo,
		"status":     "STOP",
		"stop_time":  stopTime,
	}
	a.storeKACIdempotencyLocked("/kac-institutepay-ser/api/bill/stop", reqDate, reqSeqID, digest, resp)
	a.mu.Unlock()

	a.record("subscription.bill_stopped", r.URL.Path, billNo, nil)
	a.writeKACData(w, resp)
}

func (a *App) handleKACSmsSendRecord(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/contract/sms/send/record")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "bill_no", Required: true, MaxLen: 128},
		{Name: "send_time", Required: true, MaxLen: 14, DateFmt: "datetime"},
		{Name: "user_mobile_rsa", Required: true, MaxLen: 2048},
		{Name: "sms_notification_type", Required: true, MaxLen: 1, AllowedIn: []string{"1", "2"}},
		{Name: "status", Required: true, MaxLen: 1, AllowedIn: []string{"S"}},
		{Name: "msg_body", Required: true, MaxLen: 1024},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	mobilePlain, err := decryptRSAPKCS1v15(stringValue(env.Data["user_mobile_rsa"]), a.creds.GatewayPrivate)
	if err != nil {
		a.writeKACData(w, kacError("22000004", "user_mobile_rsa: "+err.Error()))
		return
	}
	digest, err := kacLogicalDataDigest(env.Data, map[string]string{
		"user_mobile_rsa": mobilePlain,
	})
	if err != nil {
		a.writeKACData(w, kacError("90000000", "request digest failed"))
		return
	}
	reqSeqID := stringValue(env.Data["req_seq_id"])
	reqDate := stringValue(env.Data["req_date"])
	billNo := stringValue(env.Data["bill_no"])

	a.mu.Lock()
	if replay, found, conflictErr := a.checkKACIdempotencyByDateLocked("/kac-institutepay-ser/api/contract/sms/send/record", reqDate, reqSeqID, digest); found {
		a.mu.Unlock()
		if conflictErr != nil {
			a.writeKACData(w, kacError("22000004", conflictErr.Error()))
			return
		}
		a.writeKACData(w, replay)
		return
	}
	bill := a.subBills[billNo]
	if bill == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "账单号不存在"))
		return
	}
	sub := a.subscriptions[bill.MultiPeriodNo]
	if sub == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "关联订阅合同不存在"))
		return
	}
	if sub.MultiPeriodStatus == "STOP" || bill.Status == "STOP" {
		a.mu.Unlock()
		a.writeKACData(w, kacError("90000000", "已终止合同或账单不能上报扣款短信日志"))
		return
	}
	smsKey := reqDate + "|" + reqSeqID
	if prev, exists := a.subSmsRecords[smsKey]; exists && prev != nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "短信请求流水号已存在"))
		return
	}
	bill.SmsCount++
	a.subSmsRecords[smsKey] = &SubscriptionSmsRecord{
		ReqSeqID:            reqSeqID,
		ReqDate:             reqDate,
		BillNo:              billNo,
		SendTime:            stringValue(env.Data["send_time"]),
		SmsNotificationType: stringValue(env.Data["sms_notification_type"]),
		Status:              "S",
		UserMobileMask:      maskTail(mobilePlain, 4),
	}
	resp := map[string]any{
		"resp_code":  "00000000",
		"resp_desc":  "接收成功",
		"req_date":   reqDate,
		"req_seq_id": reqSeqID,
	}
	a.storeKACIdempotencyByDateLocked("/kac-institutepay-ser/api/contract/sms/send/record", reqDate, reqSeqID, digest, resp)
	a.mu.Unlock()

	a.record("subscription.sms_recorded", r.URL.Path, billNo, map[string]any{"req_seq_id": reqSeqID, "type": stringValue(env.Data["sms_notification_type"])})
	a.writeKACData(w, resp)
}

func (a *App) handleKACRefund(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/refund")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "bill_no", Required: true, MaxLen: 128},
		{Name: "refund_amt", Required: true, MaxLen: 14, Amount: true},
		{Name: "remark", MaxLen: 200},
		{Name: "custom_notify_url", MaxLen: 512, URLField: true},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	digest, err := kacDataDigest(env.Data)
	if err != nil {
		a.writeKACData(w, kacError("90000000", "request digest failed"))
		return
	}
	reqSeqID := stringValue(env.Data["req_seq_id"])
	reqDate := stringValue(env.Data["req_date"])
	billNo := stringValue(env.Data["bill_no"])
	refundAmt := stringValue(env.Data["refund_amt"])
	refundFen, err := parseAmountFen(refundAmt)
	if err != nil {
		a.writeKACData(w, kacError("22000004", "invalid refund_amt: "+err.Error()))
		return
	}

	a.mu.Lock()
	if replay, found, conflictErr := a.checkKACIdempotencyLocked("/kac-institutepay-ser/api/refund", reqDate, reqSeqID, digest); found {
		a.mu.Unlock()
		if conflictErr != nil {
			a.writeKACData(w, kacError("22000004", conflictErr.Error()))
			return
		}
		a.record("subscription.refund_idempotent_replay", r.URL.Path, reqSeqID, nil)
		a.writeKACData(w, replay)
		return
	}
	if _, exists := a.subRefunds[reqSeqID]; exists {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "退款请求流水号已存在"))
		return
	}
	bill := a.subBills[billNo]
	if bill == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "账单号不存在"))
		return
	}
	sub := a.subscriptions[bill.MultiPeriodNo]
	if sub == nil || sub.ProjectNo != bill.ProjectNo || sub.UserNo != bill.UserNo {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "账单与订阅合同不匹配"))
		return
	}
	if bill.ChargeAmtFen <= 0 {
		a.mu.Unlock()
		a.writeKACData(w, kacError("21000007", "业务规则限制，订单状态不允许退款"))
		return
	}
	if refundFen > a.availableSubRefundFenLocked(bill, "") {
		a.mu.Unlock()
		a.writeKACData(w, kacError("21000000", "申请退款金额大于可退款余额"))
		return
	}

	scenario := strings.ToUpper(strings.TrimSpace(r.Header.Get("jpt-x-sandbox-scenario")))
	initialStat := "P"
	settled := false
	if scenario == "SUB_REFUND_FAIL" {
		initialStat = "F"
		settled = true
	}

	succDeds := a.successfulDeductionsForBillLocked(bill)
	orgHFSeqID := ""
	orgReqSeqID := ""
	orgResolution := "bill_level_unattributed"
	if len(succDeds) == 1 {
		orgHFSeqID = succDeds[0].HFSeqID
		orgReqSeqID = succDeds[0].SysSeqID
		orgResolution = "single_bill_deduction"
		if refundFen > a.availableSubRefundFenForPaymentLocked(bill, succDeds[0], "") {
			a.mu.Unlock()
			a.writeKACData(w, kacError("21000000", "申请退款金额大于原支付可退款余额"))
			return
		}
	} else if len(succDeds) == 0 {
		orgHFSeqID = bill.HFSeqID
		orgReqSeqID = bill.SysSeqID
	}

	rf := &SubscriptionRefund{
		ReqSeqID:             reqSeqID,
		ReqDate:              reqDate,
		ProjectNo:            bill.ProjectNo,
		UserNo:               bill.UserNo,
		MultiPeriodNo:        bill.MultiPeriodNo,
		BillNo:               billNo,
		RefundAmt:            refundAmt,
		RefundAmtFen:         refundFen,
		TransStat:            initialStat,
		Source:               "gateway",
		HFSeqID:              nextID("KRF"),
		OrgHFSeqID:           orgHFSeqID,
		OrgReqSeqID:          orgReqSeqID,
		OrgPaymentResolution: orgResolution,
		Remark:               stringValue(env.Data["remark"]),
		CustomNotifyURL:      stringValue(env.Data["custom_notify_url"]),
		Settled:              settled,
	}
	if scenario == "SUB_REFUND_SYNC_SUCCESS" {
		if err := a.settleSubRefundLocked(rf, bill); err != nil {
			a.mu.Unlock()
			a.writeKACData(w, kacError("21000000", err.Error()))
			return
		}
	}
	a.subRefunds[reqSeqID] = rf
	if a.subRefundHFIdx == nil {
		a.subRefundHFIdx = map[string]string{}
	}
	a.subRefundHFIdx[rf.HFSeqID] = reqSeqID
	resp := map[string]any{
		"resp_code":  "00000000",
		"resp_desc":  "受理成功",
		"req_seq_id": reqSeqID,
		"project_no": rf.ProjectNo,
		"req_date":   reqDate,
		"refund_amt": refundAmt,
		"trans_stat": rf.TransStat,
		"user_no":    rf.UserNo,
	}
	if rf.CustomNotifyURL != "" {
		resp["custom_notify_url"] = rf.CustomNotifyURL
	}
	if rf.Remark != "" {
		resp["remark"] = rf.Remark
	}
	transStat := rf.TransStat
	customNotifyURL := rf.CustomNotifyURL
	a.storeKACIdempotencyLocked("/kac-institutepay-ser/api/refund", reqDate, reqSeqID, digest, resp)
	a.mu.Unlock()

	details := map[string]any{"bill_no": billNo, "refund_amt": refundAmt, "trans_stat": transStat}
	if customNotifyURL != "" {
		details["custom_notify_url"] = redactTarget(customNotifyURL)
		details["custom_notify_transport"] = "unconfirmed_official_boundary"
	}
	a.record("subscription.refund_accepted", r.URL.Path, reqSeqID, details)
	if transStat == "S" {
		a.maybePushSubscriptionInPreRefund(reqSeqID)
	}
	a.writeKACData(w, resp)
}

func (a *App) handleKACRefundQuery(w http.ResponseWriter, r *http.Request) {
	env, ok := a.readKACEnvelope(w, r, "/kac-institutepay-ser/api/refund/query")
	if !ok {
		return
	}
	rules := []kacFieldRule{
		{Name: "req_seq_id", Required: true, MaxLen: 128},
		{Name: "req_date", Required: true, MaxLen: 8, FixedLen: true, DateFmt: "date"},
		{Name: "refund_seq_id", Required: true, MaxLen: 128},
	}
	if err := validateKACFields(env.Data, rules); err != nil {
		a.writeKACData(w, kacError("22000004", err.Error()))
		return
	}
	refundSeqID := stringValue(env.Data["refund_seq_id"])

	a.mu.Lock()
	rf := a.subRefunds[refundSeqID]
	if rf == nil {
		a.mu.Unlock()
		a.writeKACData(w, kacError("22000004", "支付流水号不存在"))
		return
	}
	rf.QueryCount++
	if rf.TransStat == "P" && rf.QueryCount >= 2 {
		if bill := a.subBills[rf.BillNo]; bill != nil {
			if err := a.settleSubRefundLocked(rf, bill); err != nil {
				a.mu.Unlock()
				a.writeKACData(w, kacError("21000000", err.Error()))
				return
			}
		}
	}
	if rf.TransStat == "S" && !rf.Settled {
		if bill := a.subBills[rf.BillNo]; bill != nil {
			if err := a.settleSubRefundLocked(rf, bill); err != nil {
				a.mu.Unlock()
				a.writeKACData(w, kacError("21000000", err.Error()))
				return
			}
		}
	}
	rfCopy := *rf
	a.mu.Unlock()

	a.record("subscription.refund_query", r.URL.Path, rfCopy.ReqSeqID, map[string]any{"trans_stat": rfCopy.TransStat, "query_count": rfCopy.QueryCount})
	if rfCopy.TransStat == "S" {
		a.maybePushSubscriptionInPreRefund(rfCopy.ReqSeqID)
	}
	resp := map[string]any{
		"resp_code":      "00000000",
		"resp_desc":      "查询成功",
		"req_seq_id":     stringValue(env.Data["req_seq_id"]),
		"req_date":       stringValue(env.Data["req_date"]),
		"project_no":     rfCopy.ProjectNo,
		"trans_stat":     rfCopy.TransStat,
		"org_req_seq_id": rfCopy.ReqSeqID,
		"org_req_date":   rfCopy.ReqDate,
		"refund_amt":     rfCopy.RefundAmt,
		"bill_no":        rfCopy.BillNo,
		"user_no":        rfCopy.UserNo,
	}
	if rfCopy.Remark != "" {
		resp["remark"] = rfCopy.Remark
	}
	a.writeKACData(w, resp)
}

func (a *App) pendingSubRefundFenLocked(billNo, excludeRefundSeqID string) int64 {
	total := int64(0)
	for _, rf := range a.subRefunds {
		if rf != nil && rf.BillNo == billNo && rf.TransStat == "P" && rf.ReqSeqID != excludeRefundSeqID {
			total += rf.RefundAmtFen
		}
	}
	return total
}

func (a *App) availableSubRefundFenLocked(bill *SubscriptionBill, excludeRefundSeqID string) int64 {
	if bill == nil || bill.ChargeAmtFen <= 0 {
		return 0
	}
	avail := bill.ChargeAmtFen - bill.RefundedFen - a.pendingSubRefundFenLocked(bill.BillNo, excludeRefundSeqID)
	if avail < 0 {
		return 0
	}
	return avail
}

func (a *App) successfulDeductionsForBillLocked(bill *SubscriptionBill) []*SubscriptionDeduction {
	if bill == nil {
		return nil
	}
	var out []*SubscriptionDeduction
	for _, ded := range a.subDeductions {
		if ded != nil && ded.BillNo == bill.BillNo && ded.MultiPeriodNo == bill.MultiPeriodNo && ded.PayStatus == "S" {
			out = append(out, ded)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ReqSeqID < out[j].ReqSeqID
	})
	return out
}

func (a *App) committedSubRefundFenForPaymentLocked(billNo, orgHFSeqID, excludeRefundSeqID string) int64 {
	if orgHFSeqID == "" {
		return 0
	}
	total := int64(0)
	for _, rf := range a.subRefunds {
		if rf != nil && rf.BillNo == billNo && rf.OrgHFSeqID == orgHFSeqID && rf.ReqSeqID != excludeRefundSeqID && (rf.TransStat == "S" || rf.TransStat == "P") {
			total += rf.RefundAmtFen
		}
	}
	return total
}

func (a *App) availableSubRefundFenForPaymentLocked(bill *SubscriptionBill, ded *SubscriptionDeduction, excludeRefundSeqID string) int64 {
	billAvail := a.availableSubRefundFenLocked(bill, excludeRefundSeqID)
	if ded == nil {
		return billAvail
	}
	payAvail := ded.PayAmtFen - a.committedSubRefundFenForPaymentLocked(bill.BillNo, ded.HFSeqID, excludeRefundSeqID)
	if payAvail < 0 {
		payAvail = 0
	}
	if payAvail < billAvail {
		return payAvail
	}
	return billAvail
}

func (a *App) resolveSubOrgPaymentLocked(bill *SubscriptionBill, sub *Subscription, explicitOrgHFReqID string, allowUnattributedMulti bool) (*SubscriptionDeduction, string, string, string, error) {
	if bill == nil || sub == nil || bill.ProjectNo != sub.ProjectNo || bill.MultiPeriodNo != sub.MultiPeriodNo {
		return nil, "", "", "", usageError("bill does not match subscription project")
	}
	succDeds := a.successfulDeductionsForBillLocked(bill)
	if explicitOrgHFReqID != "" {
		if a.subDeductHFIdx != nil {
			if dedID, ok := a.subDeductHFIdx[explicitOrgHFReqID]; ok {
				if ded := a.subDeductions[dedID]; ded != nil {
					if ded.PayStatus != "S" {
						return nil, "", "", "", usageError("org_hf_req_id does not refer to a successful payment")
					}
					if ded.BillNo != bill.BillNo || ded.MultiPeriodNo != bill.MultiPeriodNo {
						return nil, "", "", "", usageError("org_hf_req_id does not belong to target bill")
					}
					dedBill := a.subBills[ded.BillNo]
					dedSub := a.subscriptions[ded.MultiPeriodNo]
					if dedBill == nil || dedSub == nil || dedSub.ProjectNo != sub.ProjectNo {
						return nil, "", "", "", usageError("org_hf_req_id does not belong to target project")
					}
					return ded, ded.HFSeqID, ded.SysSeqID, "explicit_org_hf_req_id", nil
				}
			}
		}
		if len(succDeds) == 0 && bill.HFSeqID == explicitOrgHFReqID && bill.ChargeAmtFen > 0 {
			return &SubscriptionDeduction{
				BillNo:        bill.BillNo,
				MultiPeriodNo: bill.MultiPeriodNo,
				HFSeqID:       bill.HFSeqID,
				SysSeqID:      bill.SysSeqID,
				PayStatus:     "S",
				PayAmtFen:     bill.ChargeAmtFen,
			}, bill.HFSeqID, bill.SysSeqID, "explicit_bill_hf_seq_id", nil
		}
		return nil, "", "", "", usageError("unknown org_hf_req_id")
	}
	if len(succDeds) == 1 {
		d := succDeds[0]
		return d, d.HFSeqID, d.SysSeqID, "single_bill_deduction", nil
	}
	if len(succDeds) > 1 {
		if allowUnattributedMulti {
			return nil, "", "", "bill_level_unattributed", nil
		}
		if bill.HFSeqID != "" && a.subDeductHFIdx != nil {
			if dedID, ok := a.subDeductHFIdx[bill.HFSeqID]; ok {
				if ded := a.subDeductions[dedID]; ded != nil && ded.BillNo == bill.BillNo && ded.MultiPeriodNo == bill.MultiPeriodNo && ded.PayStatus == "S" {
					return ded, ded.HFSeqID, ded.SysSeqID, "defaulted_latest_bill_deduction", nil
				}
			}
		}
		return nil, "", "", "", usageError("ambiguous original payments for bill; org_hf_req_id is required")
	}
	if bill.HFSeqID != "" {
		return nil, bill.HFSeqID, bill.SysSeqID, "legacy_bill_hf_seq_id", nil
	}
	return nil, nextID("ORGHF"), "", "synthetic_fallback_no_deduction_record", nil
}

func (a *App) settleSubRefundLocked(rf *SubscriptionRefund, bill *SubscriptionBill) error {
	if rf == nil || bill == nil {
		return usageError("unknown refund or bill")
	}
	if rf.TransStat == "F" {
		return usageError("cannot settle failed refund as success")
	}
	if rf.Settled {
		return nil
	}
	var ded *SubscriptionDeduction
	if rf.OrgHFSeqID != "" && a.subDeductHFIdx != nil {
		if dedID, ok := a.subDeductHFIdx[rf.OrgHFSeqID]; ok {
			if cand := a.subDeductions[dedID]; cand != nil && cand.BillNo == bill.BillNo && cand.PayStatus == "S" {
				ded = cand
			}
		}
	}
	avail := a.availableSubRefundFenForPaymentLocked(bill, ded, rf.ReqSeqID)
	if rf.RefundAmtFen > avail {
		return usageError("refund amount exceeds available refundable balance")
	}
	bill.RefundedFen += rf.RefundAmtFen
	bill.RefundedAmt = formatFen(bill.RefundedFen)
	if bill.Status != "STOP" && bill.RefundedFen >= bill.ChargeAmtFen {
		bill.Status = "REFUND"
	}
	rf.TransStat = "S"
	rf.Settled = true
	if rf.FinishTime == "" {
		rf.FinishTime = a.currentDateTimeLocked()
	}
	return nil
}

func (a *App) handleSubscriptionAuthorize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ref := strings.TrimSpace(r.URL.Query().Get("ref"))
	mpNo := strings.TrimSpace(r.URL.Query().Get("multi_period_no"))
	if ref == "" && mpNo == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ref or multi_period_no is required"})
		return
	}
	a.mu.Lock()
	if ref != "" {
		resolved := a.subAuthRefs[ref]
		if resolved == "" {
			a.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown ref"})
			return
		}
		if mpNo != "" && mpNo != resolved {
			a.mu.Unlock()
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "ref does not match multi_period_no"})
			return
		}
		mpNo = resolved
	}
	sub := a.subscriptions[mpNo]
	if sub == nil {
		a.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown multi_period_no"})
		return
	}
	subCopy := *sub
	a.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"multi_period_no":     subCopy.MultiPeriodNo,
		"user_no":             subCopy.UserNo,
		"bind_status":         subCopy.BindStatus,
		"multi_period_status": subCopy.MultiPeriodStatus,
		"next":                "POST /__admin/subscription/bind or querySubscription/queryMultiperiod",
	})
}

func (a *App) handleAdminSubscriptionBind(w http.ResponseWriter, r *http.Request) {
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
	var payload struct {
		MultiPeriodNo string `json:"multi_period_no"`
		OrgReqSeqID   string `json:"org_req_seq_id"`
		NightRisk     bool   `json:"night_risk"`
		RequireSMS    bool   `json:"require_sms"`
		Target        string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	sub, err := a.simulateSubscriptionBindWithOpts(payload.MultiPeriodNo, payload.OrgReqSeqID, payload.NightRisk, payload.RequireSMS, payload.Target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"multi_period_no":     sub.MultiPeriodNo,
		"user_no":             sub.UserNo,
		"bind_status":         sub.BindStatus,
		"multi_period_status": sub.MultiPeriodStatus,
	})
}

func (a *App) simulateSubscriptionBind(mpNo, orgReqSeqID string, nightRisk bool, target string) (Subscription, error) {
	return a.simulateSubscriptionBindWithOpts(mpNo, orgReqSeqID, nightRisk, false, target)
}

func (a *App) simulateSubscriptionBindWithOpts(mpNo, orgReqSeqID string, nightRisk, requireSMS bool, target string) (Subscription, error) {
	a.mu.Lock()
	if mpNo == "" && orgReqSeqID != "" {
		subBySeq, lookupErr := a.lookupSubscriptionByReqSeqLocked(orgReqSeqID)
		if errors.Is(lookupErr, errAmbiguousSubscriptionReqSeq) {
			a.mu.Unlock()
			return Subscription{}, usageError("ambiguous org_req_seq_id across multiple req_date values; specify multi_period_no")
		}
		if subBySeq != nil {
			mpNo = subBySeq.MultiPeriodNo
		}
	}
	sub := a.subscriptions[mpNo]
	if sub == nil {
		a.mu.Unlock()
		return Subscription{}, usageError("unknown subscription")
	}
	if sub.MultiPeriodStatus == "STOP" {
		a.mu.Unlock()
		return Subscription{}, usageError("subscription is already stopped")
	}
	alreadyBound := sub.BindStatus == "S"
	var firstBillNo string
	var firstBillSMS int
	if !alreadyBound {
		sub.BindStatus = "S"
		if sub.BindCardMask == "" {
			sub.BindCardMask = "6222****0000"
		}
		sub.BankName = bankNameForID(sub.BankID)
		if sub.BindCardTime == "" {
			sub.BindCardTime = a.currentDateTimeLocked()
		}
		today := a.currentDateLocked()
		if len(sub.BillNos) > 0 {
			firstBillNo = sub.BillNos[0]
			if bill := a.subBills[firstBillNo]; bill != nil {
				firstBillSMS = bill.SmsCount
				if bill.Status == "WAIT_RELEASE" && !isFutureBillReleaseDate(bill.BillReleaseDate, today) {
					bill.Status = "WAIT_CHARGE"
				}
			}
		}
	}
	bindPayload := a.buildOrReuseBindCardPayloadLocked(sub)
	deductFirst := !alreadyBound && sub.DeductionFirstForce == "Y" && firstBillNo != ""
	subCopy := *sub
	subCopy.BindCardPayload = nil
	a.mu.Unlock()

	if !alreadyBound {
		bindDetails := map[string]any{"user_no": subCopy.UserNo}
		if deductFirst {
			bindDetails["deduction_first_force"] = "Y"
			bindDetails["first_bill_sms_count"] = firstBillSMS
			if firstBillSMS == 0 && !requireSMS {
				bindDetails["first_force_sms_unconfirmed_boundary"] = "D08_simulated_without_sms"
			}
		}
		a.record("subscription.bound", "", subCopy.MultiPeriodNo, bindDetails)
	}

	targets := a.resolveSubscriptionNotifyTargets(target)
	if len(targets) > 0 {
		for _, t := range targets {
			_, _ = a.deliverKACNotification(subCopy.ReqSeqID, t, bindPayload, alreadyBound)
		}
	}
	if deductFirst {
		payStatus := "S"
		if nightRisk {
			payStatus = "F"
		}
		_, _ = a.applyAndDeliverDeductionWithOpts(subDeductionOpts{
			MultiPeriodNo:    subCopy.MultiPeriodNo,
			BillNo:           firstBillNo,
			PayStatus:        payStatus,
			IsFirstForceBind: true,
			RequireSMS:       requireSMS,
		}, targets)
	}
	return subCopy, nil
}

func (a *App) handleAdminSubscriptionNotifyTarget(w http.ResponseWriter, r *http.Request) {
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
	var payload struct {
		Target string `json:"target"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	target, err := a.setRuntimeSubscriptionNotifyTarget(payload.Target)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                        true,
		"target":                    redactTarget(target),
		"subscription_target_count": len(a.subNotifyTargetsSnapshot()),
	})
}

func (a *App) addSubscriptionNotifyTarget(raw string) error {
	u, err := parseNotifyURL(raw)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.subNotifyTargets = append(a.subNotifyTargets, u.String())
	return nil
}

func (a *App) setRuntimeSubscriptionNotifyTarget(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", usageError("subscription notify target is required")
	}
	pinned, err := a.validateNotifyTarget(raw)
	if err != nil {
		return "", err
	}
	normalized := pinned.String()
	a.mu.Lock()
	a.subNotifyTargets = []string{normalized}
	a.mu.Unlock()
	a.record("admin.subscription_notify_target_configured", "", "", map[string]any{"target": redactTarget(normalized)})
	return normalized, nil
}

func (a *App) subNotifyTargetsSnapshot() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.subNotifyTargets...)
}

func (a *App) resolveSubscriptionNotifyTargets(explicit string) []string {
	if strings.TrimSpace(explicit) != "" {
		return []string{strings.TrimSpace(explicit)}
	}
	return a.subNotifyTargetsSnapshot()
}

type adminSubDeliverRequest struct {
	MsgType       string `json:"msg_type"`
	ReqSeqID      string `json:"req_seq_id,omitempty"`
	MultiPeriodNo string `json:"multi_period_no,omitempty"`
	BillNo        string `json:"bill_no,omitempty"`
	RefundSeqID   string `json:"refund_seq_id,omitempty"`
	PayStatus     string `json:"pay_status,omitempty"`
	TransStat     string `json:"trans_stat,omitempty"`
	Amount        string `json:"amount,omitempty"`
	SysSeqID      string `json:"sys_seq_id,omitempty"`
	HFSeqID       string `json:"hf_seq_id,omitempty"`
	HFReqID       string `json:"hf_req_id,omitempty"`
	OrgHFReqID    string `json:"org_hf_req_id,omitempty"`
	TicketID      string `json:"ticket_id,omitempty"`
	Remark        string `json:"remark,omitempty"`
	Target        string `json:"target,omitempty"`
	Duplicate     bool   `json:"duplicate,omitempty"`
	RequireSMS    bool   `json:"require_sms,omitempty"`
}

func (a *App) handleAdminSubscriptionDeliver(w http.ResponseWriter, r *http.Request) {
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
	var req adminSubDeliverRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid json"})
		return
	}
	targets := a.resolveSubscriptionNotifyTargets(req.Target)
	if len(targets) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "no subscription notify target configured"})
		return
	}

	var deliveries []NotificationDelivery
	var firstErr error
	switch req.MsgType {
	case subNotifyMsgBindCard:
		payload, entityID, err := a.applyAndBuildBindCard(req.MultiPeriodNo, req.ReqSeqID, req.Duplicate)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		deliveries, firstErr = a.deliverKACToTargets(entityID, targets, payload, req.Duplicate)
	case subNotifyMsgRelease:
		payload, entityID, err := a.applyAndBuildBillRelease(req.MultiPeriodNo, req.BillNo, req.Amount, req.Duplicate)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		deliveries, firstErr = a.deliverKACToTargets(entityID, targets, payload, req.Duplicate)
	case subNotifyMsgDeduction:
		var err error
		deliveries, err = a.applyAndDeliverDeductionWithOpts(subDeductionOpts{
			ReqSeqID:      req.ReqSeqID,
			MultiPeriodNo: req.MultiPeriodNo,
			BillNo:        req.BillNo,
			Amount:        req.Amount,
			PayStatus:     req.PayStatus,
			SysSeqID:      req.SysSeqID,
			HFSeqID:       req.HFSeqID,
			Duplicate:     req.Duplicate,
			RequireSMS:    req.RequireSMS,
		}, targets)
		if err != nil && len(deliveries) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		firstErr = err
	case subNotifyMsgInPreRef:
		payload, entityID, err := a.applyAndBuildInPreRefundWithOpts(subInPreRefundOpts{
			RefundSeqID:   req.RefundSeqID,
			ReqSeqID:      req.ReqSeqID,
			MultiPeriodNo: req.MultiPeriodNo,
			BillNo:        req.BillNo,
			Amount:        req.Amount,
			PayStatus:     req.PayStatus,
			TransStat:     req.TransStat,
			HFSeqID:       req.HFSeqID,
			OrgHFReqID:    req.OrgHFReqID,
			Remark:        req.Remark,
			Duplicate:     req.Duplicate,
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		deliveries, firstErr = a.deliverKACToTargets(entityID, targets, payload, req.Duplicate)
	case subNotifyMsgIcsRef:
		payload, entityID, err := a.applyAndBuildIcsRefundWithOpts(subIcsRefundOpts{
			ReqSeqID:      req.ReqSeqID,
			MultiPeriodNo: req.MultiPeriodNo,
			BillNo:        req.BillNo,
			Amount:        req.Amount,
			TransStat:     req.TransStat,
			HFReqID:       req.HFReqID,
			OrgHFReqID:    req.OrgHFReqID,
			TicketID:      req.TicketID,
			Remark:        req.Remark,
			Duplicate:     req.Duplicate,
		})
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		deliveries, firstErr = a.deliverKACToTargets(entityID, targets, payload, req.Duplicate)
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported msg_type; want BindCard, BillRelease, AutomaticDeduction, InPreRefund, or IcsAutoRefund"})
		return
	}

	out := make([]map[string]any, 0, len(deliveries))
	for _, d := range deliveries {
		out = append(out, adminNotificationDeliveryResponse(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         firstErr == nil,
		"msg_type":   req.MsgType,
		"deliveries": out,
		"error":      errorString(firstErr),
	})
}

func (a *App) deliverKACToTargets(entityID string, targets []string, payload map[string]any, duplicate bool) ([]NotificationDelivery, error) {
	deliveries := make([]NotificationDelivery, 0, len(targets))
	var firstErr error
	for _, t := range targets {
		d, err := a.deliverKACNotification(entityID, t, payload, duplicate)
		deliveries = append(deliveries, d)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return deliveries, firstErr
}

func (a *App) applyAndBuildBindCard(mpNo, orgReqSeqID string, duplicate bool) (map[string]any, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if mpNo == "" && orgReqSeqID != "" {
		subBySeq, lookupErr := a.lookupSubscriptionByReqSeqLocked(orgReqSeqID)
		if errors.Is(lookupErr, errAmbiguousSubscriptionReqSeq) {
			return nil, "", usageError("ambiguous req_seq_id across multiple req_date values; specify multi_period_no")
		}
		if subBySeq != nil {
			mpNo = subBySeq.MultiPeriodNo
		}
	}
	sub := a.subscriptions[mpNo]
	if sub == nil {
		return nil, "", usageError("unknown multi_period_no")
	}
	if duplicate {
		if sub.BindStatus != "S" || sub.BindCardPayload == nil {
			return nil, "", usageError("no prior BindCard history to replay for subscription")
		}
		return deepCopyJSONMap(sub.BindCardPayload), sub.ReqSeqID, nil
	}
	if sub.BindStatus == "S" && sub.BindCardPayload != nil {
		return deepCopyJSONMap(sub.BindCardPayload), sub.ReqSeqID, nil
	}
	if sub.MultiPeriodStatus == "STOP" {
		return nil, "", usageError("cannot bind stopped subscription")
	}
	sub.BindStatus = "S"
	if sub.BindCardMask == "" {
		sub.BindCardMask = "6222****0000"
	}
	sub.BankName = bankNameForID(sub.BankID)
	if sub.BindCardTime == "" {
		sub.BindCardTime = a.currentDateTimeLocked()
	}
	today := a.currentDateLocked()
	if len(sub.BillNos) > 0 {
		if bill := a.subBills[sub.BillNos[0]]; bill != nil && bill.Status == "WAIT_RELEASE" && !isFutureBillReleaseDate(bill.BillReleaseDate, today) {
			bill.Status = "WAIT_CHARGE"
		}
	}
	return a.buildOrReuseBindCardPayloadLocked(sub), sub.ReqSeqID, nil
}

func (a *App) buildOrReuseBindCardPayloadLocked(sub *Subscription) map[string]any {
	if sub == nil {
		return nil
	}
	if sub.BindCardPayload != nil {
		return deepCopyJSONMap(sub.BindCardPayload)
	}
	if sub.BindCardTime == "" {
		sub.BindCardTime = a.currentDateTimeLocked()
	}
	details := make([]any, 0, len(sub.BillNos))
	for _, bno := range sub.BillNos {
		if bill := a.subBills[bno]; bill != nil {
			details = append(details, map[string]any{
				"bill_no":           bill.BillNo,
				"bill_status":       bill.Status,
				"bill_amt":          bill.BillAmt,
				"bill_release_date": bill.BillReleaseDate,
				"payment_due_date":  bill.PaymentDueDate,
				"bill_end_date":     bill.BillEndDate,
				"bill_remark":       bill.BillRemark,
			})
		}
	}
	payload := map[string]any{
		"msg_type":                  subNotifyMsgBindCard,
		"resp_code":                 "00000000",
		"resp_desc":                 "绑卡成功",
		"req_seq_id":                sub.ReqSeqID,
		"req_date":                  sub.ReqDate,
		"bind_card_mask":            sub.BindCardMask,
		"bank_name":                 sub.BankName,
		"bind_card_time":            sub.BindCardTime,
		"bind_status":               "S",
		"card_name":                 sub.CardNameMasked,
		"card_mobile_mask":          sub.CardMobileMask,
		"project_no":                sub.ProjectNo,
		"user_no":                   sub.UserNo,
		"multi_period_name":         sub.MultiPeriodName,
		"multi_period_no":           sub.MultiPeriodNo,
		"multi_period_info_details": details,
	}
	sub.BindCardPayload = deepCopyJSONMap(payload)
	return deepCopyJSONMap(sub.BindCardPayload)
}

func (a *App) buildBindCardNotifyPayload(sub Subscription) map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	if stored := a.subscriptions[sub.MultiPeriodNo]; stored != nil && stored.BindCardPayload != nil {
		return deepCopyJSONMap(stored.BindCardPayload)
	}
	return a.buildOrReuseBindCardPayloadLocked(&sub)
}

type subDeductionOpts struct {
	ReqSeqID         string
	MultiPeriodNo    string
	BillNo           string
	Amount           string
	PayStatus        string
	SysSeqID         string
	HFSeqID          string
	IsFirstForceBind bool
	RequireSMS       bool
	Duplicate        bool
}

type subInPreRefundOpts struct {
	RefundSeqID   string
	ReqSeqID      string
	MultiPeriodNo string
	BillNo        string
	Amount        string
	PayStatus     string
	TransStat     string
	HFSeqID       string
	OrgHFReqID    string
	Remark        string
	Duplicate     bool
}

type subIcsRefundOpts struct {
	ReqSeqID      string
	MultiPeriodNo string
	BillNo        string
	Amount        string
	TransStat     string
	HFReqID       string
	OrgHFReqID    string
	TicketID      string
	Remark        string
	Duplicate     bool
}

func (a *App) applyAndBuildBillRelease(mpNo, billNo, amount string, duplicate bool) (map[string]any, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	today := a.currentDateLocked()
	var bill *SubscriptionBill
	createdNew := false
	if billNo != "" {
		bill = a.subBills[billNo]
	}
	if bill != nil {
		if mpNo != "" && bill.MultiPeriodNo != mpNo {
			return nil, "", usageError("bill_no does not belong to multi_period_no")
		}
		if amount != "" && amount != bill.BillAmt {
			return nil, "", usageError("amount does not match existing bill_amt")
		}
	}
	if bill == nil && mpNo != "" {
		sub := a.subscriptions[mpNo]
		if sub == nil {
			return nil, "", usageError("unknown multi_period_no")
		}
		if sub.MultiPeriodStatus == "STOP" {
			return nil, "", usageError("cannot release new bill for stopped subscription")
		}
		if billNo == "" {
			if duplicate {
				return nil, "", usageError("duplicate BillRelease requires bill_no")
			}
			for _, bno := range sub.BillNos {
				candidate := a.subBills[bno]
				if candidate == nil || candidate.Status != "WAIT_RELEASE" {
					continue
				}
				var prev map[string]any
				if a.subReleaseByBil != nil {
					prev = a.subReleaseByBil[candidate.BillNo]
				}
				if prev == nil || (stringValue(prev["bill_status"]) == "WAIT_RELEASE" && !isFutureBillReleaseDate(candidate.BillReleaseDate, today)) {
					bill = candidate
					break
				}
			}
		}
		if bill == nil && billNo != "" {
			if duplicate {
				return nil, "", usageError("cannot replay release for non-existent bill")
			}
			if !utf8.ValidString(billNo) || utf8.RuneCountInString(billNo) > 128 {
				return nil, "", usageError("invalid bill_no length")
			}
			amt := firstNonEmpty(amount, "10.00")
			if !kacAmountPattern.MatchString(amt) || amt == "0.00" {
				return nil, "", usageError("amount must be > 0.00 with 2 decimals")
			}
			fen, err := parseAmountFen(amt)
			if err != nil {
				return nil, "", err
			}
			rel, due, end := subscriptionBillDates(sub.ReqDate, len(sub.BillNos))
			initialStatus := "WAIT_CHARGE"
			if isFutureBillReleaseDate(rel, today) {
				initialStatus = "WAIT_RELEASE"
			}
			bill = &SubscriptionBill{
				BillNo:           billNo,
				BillName:         formatSubscriptionBillName(sub.MultiPeriodName, len(sub.BillNos)+1),
				MultiPeriodNo:    sub.MultiPeriodNo,
				MultiPeriodNum:   strconv.Itoa(len(sub.BillNos) + 1),
				ProjectNo:        sub.ProjectNo,
				ProjectName:      "本地沙箱订阅项目",
				UserNo:           sub.UserNo,
				TemplateID:       sub.TemplateID,
				BillAmt:          amt,
				BillAmtFen:       fen,
				ChargeAmt:        "0.00",
				WaitChargeAmt:    amt,
				WaitChargeAmtFen: fen,
				RefundedAmt:      "0.00",
				Status:           initialStatus,
				BillReleaseDate:  rel,
				PaymentDueDate:   due,
				BillEndDate:      end,
			}
			a.subBills[billNo] = bill
			sub.BillNos = append(sub.BillNos, billNo)
			sub.TotalAmtFen += fen
			a.refreshSubscriptionStatusLocked(sub)
			createdNew = true
		}
	}
	if bill == nil {
		if billNo != "" {
			return nil, "", usageError("unknown bill_no")
		}
		return nil, "", usageError("no WAIT_RELEASE bill found")
	}
	sub := a.subscriptions[bill.MultiPeriodNo]
	if sub == nil {
		return nil, "", usageError("unknown subscription for bill")
	}
	var prev map[string]any
	if a.subReleaseByBil != nil {
		prev = a.subReleaseByBil[bill.BillNo]
	}
	if duplicate {
		if prev == nil {
			return nil, "", usageError("no prior BillRelease history to replay for bill")
		}
		return copyMap(prev), bill.BillNo, nil
	}
	if sub.MultiPeriodStatus == "STOP" || bill.Status == "STOP" {
		return nil, "", usageError("cannot release bill for stopped subscription or bill")
	}
	if bill.ChargeAmtFen > 0 || bill.RefundedFen > 0 {
		return nil, "", usageError("cannot release bill that has already been charged or refunded")
	}
	futureRelease := isFutureBillReleaseDate(bill.BillReleaseDate, today)
	if prev != nil {
		if stringValue(prev["bill_status"]) != "WAIT_RELEASE" {
			return nil, "", usageError("bill already released")
		}
		if futureRelease {
			return nil, "", usageError("bill advance notice already delivered")
		}
	}
	isFirstBillWaitCharge := bill.Status == "WAIT_CHARGE" && len(sub.BillNos) > 0 && sub.BillNos[0] == bill.BillNo
	if !createdNew && bill.Status != "WAIT_RELEASE" && !isFirstBillWaitCharge {
		return nil, "", usageError("bill status " + bill.Status + " cannot perform initial BillRelease")
	}
	if bill.Status == "WAIT_RELEASE" && !futureRelease {
		bill.Status = "WAIT_CHARGE"
	}
	reqSeqID := nextID("REL")
	payload := map[string]any{
		"msg_type":          subNotifyMsgRelease,
		"resp_code":         "00000000",
		"resp_desc":         "出账成功",
		"req_seq_id":        reqSeqID,
		"req_date":          today,
		"project_no":        bill.ProjectNo,
		"user_no":           bill.UserNo,
		"bill_no":           bill.BillNo,
		"bill_status":       bill.Status,
		"bill_amt":          bill.BillAmt,
		"bill_release_date": bill.BillReleaseDate,
		"payment_due_date":  bill.PaymentDueDate,
		"bill_end_date":     bill.BillEndDate,
		"bill_remark":       bill.BillRemark,
		"multi_period_no":   bill.MultiPeriodNo,
	}
	if a.subReleaseByBil == nil {
		a.subReleaseByBil = map[string]map[string]any{}
	}
	a.subReleaseByBil[bill.BillNo] = copyMap(payload)
	return payload, bill.BillNo, nil
}

func (a *App) applyAndDeliverDeduction(billNo, amount, payStatus, sysSeqID, hfSeqID string, targets []string) ([]NotificationDelivery, error) {
	return a.applyAndDeliverDeductionWithOpts(subDeductionOpts{
		BillNo:    billNo,
		Amount:    amount,
		PayStatus: payStatus,
		SysSeqID:  sysSeqID,
		HFSeqID:   hfSeqID,
	}, targets)
}

func (a *App) findExistingDeductionLocked(reqSeqID, sysSeqID, hfSeqID string) (*SubscriptionDeduction, error) {
	var found *SubscriptionDeduction
	checkMatch := func(candidate *SubscriptionDeduction) error {
		if candidate == nil {
			return nil
		}
		if found != nil && found != candidate {
			return usageError("conflicting deduction sequence identifiers")
		}
		found = candidate
		return nil
	}
	if reqSeqID != "" && a.subDeductions != nil {
		if err := checkMatch(a.subDeductions[reqSeqID]); err != nil {
			return nil, err
		}
	}
	if sysSeqID != "" && a.subDeductSysIdx != nil {
		if id, ok := a.subDeductSysIdx[sysSeqID]; ok {
			if err := checkMatch(a.subDeductions[id]); err != nil {
				return nil, err
			}
		}
	}
	if hfSeqID != "" && a.subDeductHFIdx != nil {
		if id, ok := a.subDeductHFIdx[hfSeqID]; ok {
			if err := checkMatch(a.subDeductions[id]); err != nil {
				return nil, err
			}
		}
	}
	return found, nil
}

func (a *App) applyAndDeliverDeductionWithOpts(opts subDeductionOpts, targets []string) ([]NotificationDelivery, error) {
	a.mu.Lock()
	if opts.PayStatus != "" && opts.PayStatus != "S" && opts.PayStatus != "F" {
		a.mu.Unlock()
		return nil, usageError("pay_status must be S or F")
	}

	var parsedAmountFen int64
	if opts.Amount != "" {
		var err error
		parsedAmountFen, err = parseAmountFen(opts.Amount)
		if err != nil {
			a.mu.Unlock()
			return nil, err
		}
	}

	existingDed, seqErr := a.findExistingDeductionLocked(opts.ReqSeqID, opts.SysSeqID, opts.HFSeqID)
	if seqErr != nil {
		a.mu.Unlock()
		return nil, seqErr
	}
	if opts.Duplicate {
		if opts.ReqSeqID == "" && opts.SysSeqID == "" && opts.HFSeqID == "" {
			a.mu.Unlock()
			return nil, usageError("duplicate AutomaticDeduction requires req_seq_id, sys_seq_id, or hf_seq_id")
		}
		if existingDed == nil {
			a.mu.Unlock()
			return nil, usageError("no existing AutomaticDeduction history matches the provided sequence identifiers")
		}
	}
	if existingDed != nil {
		if opts.ReqSeqID != "" && existingDed.ReqSeqID != opts.ReqSeqID {
			a.mu.Unlock()
			return nil, usageError("deduction req_seq_id conflicts with existing sequence")
		}
		if opts.SysSeqID != "" && existingDed.SysSeqID != opts.SysSeqID {
			a.mu.Unlock()
			return nil, usageError("deduction sys_seq_id conflicts with existing sequence")
		}
		if opts.HFSeqID != "" && existingDed.HFSeqID != opts.HFSeqID {
			a.mu.Unlock()
			return nil, usageError("deduction hf_seq_id conflicts with existing sequence")
		}
		if opts.BillNo != "" && existingDed.BillNo != opts.BillNo {
			a.mu.Unlock()
			return nil, usageError("deduction sequence conflicts with original bill_no")
		}
		if opts.MultiPeriodNo != "" && existingDed.MultiPeriodNo != opts.MultiPeriodNo {
			a.mu.Unlock()
			return nil, usageError("deduction sequence conflicts with original multi_period_no")
		}
		if opts.Amount != "" && parsedAmountFen != existingDed.PayAmtFen {
			a.mu.Unlock()
			return nil, usageError("deduction sequence conflicts with amount")
		}
		if opts.PayStatus != "" && existingDed.PayStatus != opts.PayStatus {
			a.mu.Unlock()
			return nil, usageError("deduction sequence conflicts with existing pay_status")
		}
		entityID := existingDed.BillNo
		payloadCopy := deepCopyJSONMap(existingDed.Payload)
		a.mu.Unlock()
		if len(targets) == 0 {
			return nil, nil
		}
		return a.deliverKACToTargets(entityID, targets, payloadCopy, opts.Duplicate)
	}

	bill := a.subBills[opts.BillNo]
	if bill == nil {
		a.mu.Unlock()
		return nil, usageError("unknown bill_no")
	}
	sub := a.subscriptions[bill.MultiPeriodNo]
	if sub == nil {
		a.mu.Unlock()
		return nil, usageError("unknown subscription")
	}
	if opts.MultiPeriodNo != "" && bill.MultiPeriodNo != opts.MultiPeriodNo {
		a.mu.Unlock()
		return nil, usageError("bill_no does not belong to multi_period_no")
	}
	if opts.PayStatus == "" {
		opts.PayStatus = "S"
	}

	if sub.MultiPeriodStatus == "STOP" || bill.Status == "STOP" {
		a.mu.Unlock()
		return nil, usageError("cannot deduct stopped subscription or bill")
	}
	if bill.Status == "REFUND" {
		a.mu.Unlock()
		return nil, usageError("cannot deduct refunded bill")
	}
	if sub.BindStatus != "S" {
		a.mu.Unlock()
		return nil, usageError("subscription is not bound")
	}
	if opts.PayStatus == "S" && (!opts.IsFirstForceBind || opts.RequireSMS) && bill.SmsCount <= 0 {
		a.mu.Unlock()
		return nil, usageError("ordinary successful deduction requires prior sms/send/record for bill (P169)")
	}
	if opts.PayStatus == "S" && !opts.IsFirstForceBind {
		today := a.currentDateLocked()
		if isFutureBillReleaseDate(bill.BillReleaseDate, today) {
			a.mu.Unlock()
			return nil, usageError("ordinary successful deduction cannot run before bill_release_date")
		}
		if isPastBillEndDate(bill.BillEndDate, today) {
			a.mu.Unlock()
			return nil, usageError("ordinary successful deduction cannot run after bill_end_date")
		}
		if bill.Status == "WAIT_RELEASE" {
			a.mu.Unlock()
			return nil, usageError("ordinary successful deduction requires bill to be released (WAIT_CHARGE) before deduction")
		}
	}

	amtFen := bill.WaitChargeAmtFen
	if opts.Amount != "" {
		amtFen = parsedAmountFen
	}
	if amtFen <= 0 {
		amtFen = bill.BillAmtFen
	}
	payAmt := formatFen(amtFen)
	dedReqSeqID := firstNonEmpty(opts.ReqSeqID, nextID("DED"))
	sysSeqID := opts.SysSeqID
	hfSeqID := opts.HFSeqID

	if opts.PayStatus == "S" {
		if bill.ChargeAmtFen+amtFen > bill.BillAmtFen {
			a.mu.Unlock()
			return nil, usageError("deduction amount exceeds remaining bill_amt")
		}
		if opts.IsFirstForceBind && bill.Status == "WAIT_RELEASE" {
			bill.Status = "WAIT_CHARGE"
		}
		bill.ChargeAmtFen += amtFen
		bill.WaitChargeAmtFen = bill.BillAmtFen - bill.ChargeAmtFen
		bill.ChargeAmt = formatFen(bill.ChargeAmtFen)
		bill.WaitChargeAmt = formatFen(bill.WaitChargeAmtFen)
		if bill.WaitChargeAmtFen == 0 {
			bill.Status = "ALREADY_CHARGE"
		} else {
			bill.Status = "PORTION_CHARGE"
		}
		if hfSeqID == "" {
			hfSeqID = nextID("KHF")
		}
		if sysSeqID == "" {
			sysSeqID = nextID("KSYS")
		}
		bill.HFSeqID = hfSeqID
		bill.SysSeqID = sysSeqID
		if bill.ChargeBeginDate == "" {
			bill.ChargeBeginDate = a.currentDateTimeLocked()
		}
		bill.ChargeEndDate = a.currentDateTimeLocked()
		a.refreshSubscriptionStatusLocked(sub)
	}
	// If payStatus == "F", do not downgrade an ALREADY_CHARGE/PORTION_CHARGE bill (state-and-idempotency.md).
	respCode := "00000000"
	respDesc := "扣款成功"
	if opts.PayStatus == "F" {
		respCode = "90000000"
		respDesc = "扣款失败"
		if hfSeqID == "" {
			hfSeqID = nextID("KHF")
		}
	}
	payload := map[string]any{
		"msg_type":          subNotifyMsgDeduction,
		"resp_code":         respCode,
		"resp_desc":         respDesc,
		"req_seq_id":        dedReqSeqID,
		"req_date":          a.currentDateLocked(),
		"project_no":        bill.ProjectNo,
		"user_no":           bill.UserNo,
		"multi_period_name": sub.MultiPeriodName,
		"multi_period_no":   sub.MultiPeriodNo,
		"multi_period_num":  bill.MultiPeriodNum,
		"bill_no":           bill.BillNo,
		"hf_seq_id":         hfSeqID,
		"pay_status":        opts.PayStatus,
		"pay_amt":           payAmt,
	}
	if sysSeqID != "" {
		payload["sys_seq_id"] = sysSeqID
	}

	ded := &SubscriptionDeduction{
		ReqSeqID:      dedReqSeqID,
		ReqDate:       stringValue(payload["req_date"]),
		MultiPeriodNo: sub.MultiPeriodNo,
		BillNo:        bill.BillNo,
		SysSeqID:      sysSeqID,
		HFSeqID:       hfSeqID,
		PayStatus:     opts.PayStatus,
		PayAmt:        payAmt,
		PayAmtFen:     amtFen,
		Payload:       copyMap(payload),
	}
	if a.subDeductions == nil {
		a.subDeductions = map[string]*SubscriptionDeduction{}
	}
	if a.subDeductSysIdx == nil {
		a.subDeductSysIdx = map[string]string{}
	}
	if a.subDeductHFIdx == nil {
		a.subDeductHFIdx = map[string]string{}
	}
	a.subDeductions[dedReqSeqID] = ded
	if sysSeqID != "" {
		a.subDeductSysIdx[sysSeqID] = dedReqSeqID
	}
	if hfSeqID != "" {
		a.subDeductHFIdx[hfSeqID] = dedReqSeqID
	}

	smsCount := bill.SmsCount
	a.mu.Unlock()
	a.record("subscription.deduction", "", opts.BillNo, map[string]any{
		"req_seq_id": dedReqSeqID,
		"pay_status": opts.PayStatus,
		"pay_amt":    payAmt,
		"sms_count":  smsCount,
	})
	if len(targets) == 0 {
		return nil, nil
	}
	return a.deliverKACToTargets(opts.BillNo, targets, payload, opts.Duplicate)
}

func (a *App) refreshSubscriptionStatusLocked(sub *Subscription) {
	if sub == nil || sub.MultiPeriodStatus == "STOP" {
		return
	}
	allPaid := len(sub.BillNos) > 0
	hasUnpaid := false
	for _, bno := range sub.BillNos {
		bill := a.subBills[bno]
		if bill == nil || bill.Status != "ALREADY_CHARGE" {
			allPaid = false
		}
		if bill != nil && (bill.Status == "WAIT_RELEASE" || bill.Status == "WAIT_CHARGE" || bill.Status == "PORTION_CHARGE") {
			hasUnpaid = true
		}
	}
	if allPaid {
		sub.MultiPeriodStatus = "FINISH"
	} else if sub.MultiPeriodStatus == "FINISH" && hasUnpaid {
		sub.MultiPeriodStatus = "PROCESS"
	}
}

func (a *App) buildOrReuseInPreRefundPayloadLocked(rf *SubscriptionRefund, bill *SubscriptionBill, sub *Subscription, opts subInPreRefundOpts) map[string]any {
	if rf.Payload != nil {
		return deepCopyJSONMap(rf.Payload)
	}
	finishTime := rf.FinishTime
	if finishTime == "" {
		finishTime = a.currentDateTimeLocked()
		rf.FinishTime = finishTime
	}
	payload := map[string]any{
		"msg_type":       subNotifyMsgInPreRef,
		"resp_code":      "00000000",
		"resp_desc":      "退款成功",
		"req_seq_id":     rf.ReqSeqID,
		"req_date":       rf.ReqDate,
		"project_no":     rf.ProjectNo,
		"user_no":        rf.UserNo,
		"pay_status":     "S",
		"pay_amt":        rf.RefundAmt,
		"org_trans_type": "WITHHOLD_PAY",
		"finish_time":    finishTime,
		"remark":         firstNonEmpty(opts.Remark, rf.Remark),
		"hf_seq_id":      firstNonEmpty(opts.HFSeqID, rf.HFSeqID),
		"bill_infos": []any{
			map[string]any{
				"multi_period_name": sub.MultiPeriodName,
				"multi_period_no":   sub.MultiPeriodNo,
				"multi_period_num":  bill.MultiPeriodNum,
				"bill_no":           bill.BillNo,
				"bill_amt":          bill.BillAmt,
			},
		},
	}
	if rf.OrgHFSeqID != "" {
		payload["org_hf_seq_id"] = rf.OrgHFSeqID
	}
	rf.Payload = deepCopyJSONMap(payload)
	return deepCopyJSONMap(rf.Payload)
}

func (a *App) maybePushSubscriptionInPreRefund(refundSeqID string) {
	targets := a.subNotifyTargetsSnapshot()
	if len(targets) == 0 {
		return
	}
	a.mu.Lock()
	rf := a.subRefunds[refundSeqID]
	if rf == nil || rf.Notified || rf.TransStat != "S" || rf.Source == "ics" {
		a.mu.Unlock()
		return
	}
	bill := a.subBills[rf.BillNo]
	sub := a.subscriptions[rf.MultiPeriodNo]
	if bill == nil || sub == nil {
		a.mu.Unlock()
		return
	}
	if err := a.settleSubRefundLocked(rf, bill); err != nil {
		a.mu.Unlock()
		return
	}
	payload := a.buildOrReuseInPreRefundPayloadLocked(rf, bill, sub, subInPreRefundOpts{RefundSeqID: refundSeqID})
	rf.Notified = true
	entityID := rf.ReqSeqID
	a.mu.Unlock()
	_, _ = a.deliverKACToTargets(entityID, targets, payload, false)
}

func (a *App) applyAndBuildInPreRefund(refundSeqID, billNo, amount, hfSeqID, remark string) (map[string]any, string, error) {
	return a.applyAndBuildInPreRefundWithOpts(subInPreRefundOpts{
		RefundSeqID: refundSeqID,
		BillNo:      billNo,
		Amount:      amount,
		HFSeqID:     hfSeqID,
		Remark:      remark,
	})
}

func (a *App) applyAndBuildInPreRefundWithOpts(opts subInPreRefundOpts) (map[string]any, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if opts.PayStatus != "" && opts.PayStatus != "S" {
		return nil, "", usageError("InPreRefund pay_status must be S")
	}
	if opts.TransStat != "" && opts.TransStat != "S" {
		return nil, "", usageError("InPreRefund trans_stat must be S")
	}
	if opts.RefundSeqID != "" && opts.ReqSeqID != "" && opts.RefundSeqID != opts.ReqSeqID {
		return nil, "", usageError("conflicting refund_seq_id and req_seq_id")
	}

	var parsedAmtFen int64
	if opts.Amount != "" {
		var err error
		parsedAmtFen, err = parseAmountFen(opts.Amount)
		if err != nil {
			return nil, "", err
		}
	}

	if opts.RefundSeqID != "" {
		rf := a.subRefunds[opts.RefundSeqID]
		if rf == nil {
			return nil, "", usageError("unknown refund_seq_id")
		}
		if rf.Source == "ics" {
			return nil, "", usageError("refund_seq_id belongs to ICS refund, cannot settle as InPreRefund")
		}
		if opts.ReqSeqID != "" && rf.ReqSeqID != opts.ReqSeqID {
			return nil, "", usageError("req_seq_id does not match existing refund")
		}
		if opts.MultiPeriodNo != "" && rf.MultiPeriodNo != opts.MultiPeriodNo {
			return nil, "", usageError("multi_period_no does not match existing refund")
		}
		if opts.BillNo != "" && rf.BillNo != opts.BillNo {
			return nil, "", usageError("bill_no does not match existing refund")
		}
		if opts.Amount != "" && parsedAmtFen != rf.RefundAmtFen {
			return nil, "", usageError("amount does not match existing refund")
		}
		if opts.HFSeqID != "" && rf.HFSeqID != opts.HFSeqID {
			return nil, "", usageError("hf_seq_id does not match existing refund")
		}
		if opts.OrgHFReqID != "" && rf.OrgHFSeqID != opts.OrgHFReqID {
			return nil, "", usageError("org_hf_req_id does not match existing refund")
		}
		if rf.TransStat == "F" {
			return nil, "", usageError("cannot settle failed refund as success")
		}
		bill := a.subBills[rf.BillNo]
		sub := a.subscriptions[rf.MultiPeriodNo]
		if bill == nil || sub == nil {
			return nil, "", usageError("unknown bill or subscription for refund")
		}
		if opts.Duplicate {
			if rf.TransStat != "S" || !rf.Settled {
				return nil, "", usageError("cannot replay unsettled pending refund as duplicate InPreRefund")
			}
			if rf.Payload != nil {
				return deepCopyJSONMap(rf.Payload), rf.ReqSeqID, nil
			}
			payload := a.buildOrReuseInPreRefundPayloadLocked(rf, bill, sub, subInPreRefundOpts{RefundSeqID: rf.ReqSeqID})
			rf.Notified = true
			return payload, rf.ReqSeqID, nil
		}
		if err := a.settleSubRefundLocked(rf, bill); err != nil {
			return nil, "", err
		}
		payload := a.buildOrReuseInPreRefundPayloadLocked(rf, bill, sub, opts)
		rf.Notified = true
		return payload, rf.ReqSeqID, nil
	}

	// Background-initiated InPreRefund: check deduplication/conflicts on req_seq_id and hf_seq_id first.
	var existing *SubscriptionRefund
	if opts.ReqSeqID != "" && a.subRefunds[opts.ReqSeqID] != nil {
		existing = a.subRefunds[opts.ReqSeqID]
	}
	if opts.HFSeqID != "" && a.subRefundHFIdx != nil {
		if id, ok := a.subRefundHFIdx[opts.HFSeqID]; ok && a.subRefunds[id] != nil {
			cand := a.subRefunds[id]
			if existing != nil && existing != cand {
				return nil, "", usageError("conflicting InPreRefund sequence identifiers")
			}
			existing = cand
		}
	}
	if opts.HFSeqID != "" && a.subRefundHFRIdx != nil {
		if id, ok := a.subRefundHFRIdx[opts.HFSeqID]; ok && a.subRefunds[id] != nil {
			return nil, "", usageError("hf_seq_id conflicts with existing ICS refund")
		}
	}
	if existing != nil {
		if existing.Source != "background_inpre" {
			return nil, "", usageError("sequence conflicts with existing non-background refund")
		}
		if opts.ReqSeqID != "" && existing.ReqSeqID != opts.ReqSeqID {
			return nil, "", usageError("req_seq_id conflicts with existing refund")
		}
		if opts.HFSeqID != "" && existing.HFSeqID != opts.HFSeqID {
			return nil, "", usageError("hf_seq_id conflicts with existing refund")
		}
		if opts.BillNo != "" && existing.BillNo != opts.BillNo {
			return nil, "", usageError("bill_no conflicts with existing refund")
		}
		if opts.MultiPeriodNo != "" && existing.MultiPeriodNo != opts.MultiPeriodNo {
			return nil, "", usageError("multi_period_no conflicts with existing refund")
		}
		if opts.Amount != "" && parsedAmtFen != existing.RefundAmtFen {
			return nil, "", usageError("amount conflicts with existing refund")
		}
		if opts.OrgHFReqID != "" && existing.OrgHFSeqID != opts.OrgHFReqID {
			return nil, "", usageError("org_hf_req_id conflicts with existing refund")
		}
		return deepCopyJSONMap(existing.Payload), existing.ReqSeqID, nil
	}
	if opts.Duplicate {
		if opts.ReqSeqID == "" && opts.HFSeqID == "" {
			return nil, "", usageError("duplicate InPreRefund requires refund_seq_id, req_seq_id, or hf_seq_id")
		}
		return nil, "", usageError("no existing InPreRefund history matches the provided sequence identifiers")
	}

	bill := a.subBills[opts.BillNo]
	if bill == nil {
		return nil, "", usageError("unknown bill_no")
	}
	sub := a.subscriptions[bill.MultiPeriodNo]
	if sub == nil {
		return nil, "", usageError("unknown subscription")
	}
	if opts.MultiPeriodNo != "" && bill.MultiPeriodNo != opts.MultiPeriodNo {
		return nil, "", usageError("bill_no does not belong to multi_period_no")
	}
	if bill.ChargeAmtFen <= 0 {
		return nil, "", usageError("bill has no paid amount to refund")
	}
	ded, orgHFSeqID, orgReqSeqID, orgResolution, err := a.resolveSubOrgPaymentLocked(bill, sub, opts.OrgHFReqID, true)
	if err != nil {
		return nil, "", err
	}
	availableFen := a.availableSubRefundFenForPaymentLocked(bill, ded, "")
	amt := opts.Amount
	if amt == "" {
		if availableFen <= 0 {
			return nil, "", usageError("no available refundable balance")
		}
		amt = formatFen(availableFen)
		parsedAmtFen = availableFen
	} else {
		amt = formatFen(parsedAmtFen)
	}
	if parsedAmtFen > availableFen {
		return nil, "", usageError("refund amount exceeds available refundable balance (including pending reservations)")
	}
	bill.RefundedFen += parsedAmtFen
	bill.RefundedAmt = formatFen(bill.RefundedFen)
	if bill.Status != "STOP" && bill.RefundedFen >= bill.ChargeAmtFen {
		bill.Status = "REFUND"
	}
	reqSeqID := firstNonEmpty(opts.ReqSeqID, nextID("BGREF"))
	hfSeqID := firstNonEmpty(opts.HFSeqID, nextID("KRF"))
	eventTime := a.currentTimeLocked().UTC()
	reqDate := eventTime.Format("20060102")
	finishTime := eventTime.Format("20060102150405")
	payload := map[string]any{
		"msg_type":       subNotifyMsgInPreRef,
		"resp_code":      "00000000",
		"resp_desc":      "退款成功",
		"req_seq_id":     reqSeqID,
		"req_date":       reqDate,
		"project_no":     bill.ProjectNo,
		"user_no":        bill.UserNo,
		"pay_status":     "S",
		"pay_amt":        amt,
		"org_trans_type": "WITHHOLD_PAY",
		"finish_time":    finishTime,
		"remark":         opts.Remark,
		"hf_seq_id":      hfSeqID,
		"bill_infos": []any{
			map[string]any{
				"multi_period_name": sub.MultiPeriodName,
				"multi_period_no":   sub.MultiPeriodNo,
				"multi_period_num":  bill.MultiPeriodNum,
				"bill_no":           bill.BillNo,
				"bill_amt":          bill.BillAmt,
			},
		},
	}
	if orgHFSeqID != "" {
		payload["org_hf_seq_id"] = orgHFSeqID
	}
	rf := &SubscriptionRefund{
		ReqSeqID:             reqSeqID,
		ReqDate:              reqDate,
		ProjectNo:            bill.ProjectNo,
		UserNo:               bill.UserNo,
		MultiPeriodNo:        bill.MultiPeriodNo,
		BillNo:               bill.BillNo,
		RefundAmt:            amt,
		RefundAmtFen:         parsedAmtFen,
		TransStat:            "S",
		Source:               "background_inpre",
		HFSeqID:              hfSeqID,
		OrgHFSeqID:           orgHFSeqID,
		OrgReqSeqID:          orgReqSeqID,
		OrgPaymentResolution: orgResolution,
		Remark:               opts.Remark,
		FinishTime:           finishTime,
		Settled:              true,
		Notified:             true,
		Payload:              deepCopyJSONMap(payload),
	}
	a.subRefunds[reqSeqID] = rf
	if a.subRefundHFIdx == nil {
		a.subRefundHFIdx = map[string]string{}
	}
	a.subRefundHFIdx[hfSeqID] = reqSeqID
	return payload, reqSeqID, nil
}

func (a *App) applyAndBuildIcsRefund(billNo, amount, transStat, hfReqID, orgHFReqID, ticketID, remark string) (map[string]any, string, error) {
	return a.applyAndBuildIcsRefundWithOpts(subIcsRefundOpts{
		BillNo:     billNo,
		Amount:     amount,
		TransStat:  transStat,
		HFReqID:    hfReqID,
		OrgHFReqID: orgHFReqID,
		TicketID:   ticketID,
		Remark:     remark,
	})
}

func (a *App) applyAndBuildIcsRefundWithOpts(opts subIcsRefundOpts) (map[string]any, string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if opts.TransStat != "" && opts.TransStat != "S" && opts.TransStat != "F" {
		return nil, "", usageError("trans_stat must be S or F")
	}
	var parsedAmtFen int64
	if opts.Amount != "" {
		var err error
		parsedAmtFen, err = parseAmountFen(opts.Amount)
		if err != nil {
			return nil, "", err
		}
	}

	var existing *SubscriptionRefund
	if opts.ReqSeqID != "" && a.subRefunds[opts.ReqSeqID] != nil {
		existing = a.subRefunds[opts.ReqSeqID]
	}
	if opts.HFReqID != "" && a.subRefundHFRIdx != nil {
		if id, ok := a.subRefundHFRIdx[opts.HFReqID]; ok && a.subRefunds[id] != nil {
			cand := a.subRefunds[id]
			if existing != nil && existing != cand {
				return nil, "", usageError("conflicting ICS sequence identifiers")
			}
			existing = cand
		}
	}
	if opts.HFReqID != "" && a.subRefundHFIdx != nil {
		if id, ok := a.subRefundHFIdx[opts.HFReqID]; ok && a.subRefunds[id] != nil {
			return nil, "", usageError("hf_req_id conflicts with existing non-ICS refund")
		}
	}
	if existing != nil {
		if existing.Source != "ics" {
			return nil, "", usageError("sequence conflicts with existing non-ICS refund")
		}
		if opts.ReqSeqID != "" && existing.ReqSeqID != opts.ReqSeqID {
			return nil, "", usageError("req_seq_id conflicts with existing ICS refund")
		}
		if opts.HFReqID != "" && existing.HFReqID != opts.HFReqID {
			return nil, "", usageError("hf_req_id conflicts with existing ICS refund")
		}
		if opts.BillNo != "" && existing.BillNo != opts.BillNo {
			return nil, "", usageError("bill_no conflicts with existing ICS refund")
		}
		if opts.MultiPeriodNo != "" && existing.MultiPeriodNo != opts.MultiPeriodNo {
			return nil, "", usageError("multi_period_no conflicts with existing ICS refund")
		}
		if opts.Amount != "" && parsedAmtFen != existing.RefundAmtFen {
			return nil, "", usageError("amount conflicts with existing ICS refund")
		}
		if opts.TransStat != "" && existing.TransStat != opts.TransStat {
			return nil, "", usageError("trans_stat conflicts with existing ICS refund")
		}
		if opts.OrgHFReqID != "" && existing.OrgHFSeqID != opts.OrgHFReqID {
			return nil, "", usageError("org_hf_req_id conflicts with existing ICS refund")
		}
		if opts.TicketID != "" && existing.TicketID != opts.TicketID {
			return nil, "", usageError("ticket_id conflicts with existing ICS refund")
		}
		return deepCopyJSONMap(existing.Payload), existing.ReqSeqID, nil
	}
	if opts.Duplicate {
		if opts.ReqSeqID == "" && opts.HFReqID == "" {
			return nil, "", usageError("duplicate IcsAutoRefund requires req_seq_id or hf_req_id")
		}
		return nil, "", usageError("no existing IcsAutoRefund history matches the provided sequence identifiers")
	}
	if opts.TransStat == "" {
		opts.TransStat = "S"
	}

	bill := a.subBills[opts.BillNo]
	if bill == nil {
		return nil, "", usageError("unknown bill_no")
	}
	sub := a.subscriptions[bill.MultiPeriodNo]
	if sub == nil {
		return nil, "", usageError("unknown subscription")
	}
	if opts.MultiPeriodNo != "" && bill.MultiPeriodNo != opts.MultiPeriodNo {
		return nil, "", usageError("bill_no does not belong to multi_period_no")
	}
	if bill.ChargeAmtFen <= 0 {
		return nil, "", usageError("bill has no paid amount")
	}
	ded, orgHFReqID, orgReqSeqID, orgResolution, err := a.resolveSubOrgPaymentLocked(bill, sub, opts.OrgHFReqID, false)
	if err != nil {
		return nil, "", err
	}
	effectiveAvailableFen := a.availableSubRefundFenForPaymentLocked(bill, ded, "")
	amt := opts.Amount
	if amt == "" {
		if opts.TransStat == "S" {
			if effectiveAvailableFen <= 0 {
				return nil, "", usageError("no available refundable balance")
			}
			amt = formatFen(effectiveAvailableFen)
			parsedAmtFen = effectiveAvailableFen
		} else {
			fallbackFen := effectiveAvailableFen
			if fallbackFen <= 0 && ded != nil {
				fallbackFen = ded.PayAmtFen
			}
			if fallbackFen <= 0 {
				fallbackFen = bill.ChargeAmtFen
			}
			amt = formatFen(fallbackFen)
			parsedAmtFen = fallbackFen
		}
	} else {
		amt = formatFen(parsedAmtFen)
	}
	if opts.TransStat == "S" {
		if parsedAmtFen > effectiveAvailableFen {
			return nil, "", usageError("ICS refund amount exceeds available refundable balance for original payment and bill")
		}
		bill.RefundedFen += parsedAmtFen
		bill.RefundedAmt = formatFen(bill.RefundedFen)
		if bill.Status != "STOP" && bill.RefundedFen >= bill.ChargeAmtFen {
			bill.Status = "REFUND"
		}
	}

	reqSeqID := firstNonEmpty(opts.ReqSeqID, nextID("ICS"))
	hfReqID := firstNonEmpty(opts.HFReqID, nextID("ICSHF"))
	ticketID := firstNonEmpty(opts.TicketID, "TK"+shortHash(reqSeqID))
	respCode := "00000000"
	respDesc := "ICS自动退款成功"
	remark := opts.Remark
	if opts.TransStat == "S" {
		if remark == "" {
			remark = "ICS自动退款成功"
		}
	} else {
		respCode = "21000000"
		respDesc = "ICS自动退款失败"
		if remark == "" {
			remark = "申请退款金额大于可退款余额"
		}
	}
	eventTime := a.currentTimeLocked().UTC()
	reqDate := eventTime.Format("20060102")
	ticketCreateTime := eventTime.Format("20060102150405")
	payload := map[string]any{
		"msg_type":           subNotifyMsgIcsRef,
		"resp_code":          respCode,
		"resp_desc":          respDesc,
		"req_seq_id":         reqSeqID,
		"req_date":           reqDate,
		"hf_req_id":          hfReqID,
		"org_hf_req_id":      orgHFReqID,
		"ticket_id":          ticketID,
		"trans_stat":         opts.TransStat,
		"ord_amt":            amt,
		"ticket_create_time": ticketCreateTime,
		"project_no":         bill.ProjectNo,
		"user_no":            bill.UserNo,
		"remark":             remark,
	}
	if orgReqSeqID != "" {
		payload["org_req_seq_id"] = orgReqSeqID
	}

	rf := &SubscriptionRefund{
		ReqSeqID:             reqSeqID,
		ReqDate:              reqDate,
		ProjectNo:            bill.ProjectNo,
		UserNo:               bill.UserNo,
		MultiPeriodNo:        bill.MultiPeriodNo,
		BillNo:               bill.BillNo,
		RefundAmt:            amt,
		RefundAmtFen:         parsedAmtFen,
		TransStat:            opts.TransStat,
		Source:               "ics",
		HFSeqID:              hfReqID,
		HFReqID:              hfReqID,
		OrgHFSeqID:           orgHFReqID,
		OrgReqSeqID:          orgReqSeqID,
		OrgPaymentResolution: orgResolution,
		TicketID:             ticketID,
		Remark:               remark,
		Settled:              opts.TransStat == "S",
		Notified:             true,
		Payload:              deepCopyJSONMap(payload),
	}
	a.subRefunds[reqSeqID] = rf
	if a.subRefundHFRIdx == nil {
		a.subRefundHFRIdx = map[string]string{}
	}
	a.subRefundHFRIdx[hfReqID] = reqSeqID
	return payload, reqSeqID, nil
}

func (a *App) deliverKACNotification(entityID, target string, respData map[string]any, duplicate bool) (NotificationDelivery, error) {
	respString, err := canonicalKACJSON(respData)
	if err != nil {
		return NotificationDelivery{}, err
	}
	signature, err := signRaw(respString, a.creds.GatewayPrivate)
	if err != nil {
		return NotificationDelivery{}, err
	}
	respRaw := []byte(respString)
	sum := sha256.Sum256(respRaw)
	delivery := NotificationDelivery{
		ID:              nextID("KND"),
		Time:            time.Now().UTC().Format(time.RFC3339Nano),
		PaymentReqSeqID: entityID,
		Target:          target,
		TargetRedacted:  redactTarget(target),
		Status:          "pending",
		ExpectedACK:     "RECV_ORD_ID_*",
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
		attempt := a.postKACNotificationAttempt(pinned, signature, respString, attemptNo)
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
			delivery.Error = "KAC notify RECV_ORD_ID ACK was not received"
		}
	}
	a.storeNotification(delivery)
	a.record("subscription.notify_delivery", "", entityID, map[string]any{
		"msg_type":         stringValue(respData["msg_type"]),
		"target":           delivery.TargetRedacted,
		"status":           delivery.Status,
		"resp_data_sha256": delivery.RespDataSHA256,
	})
	if delivery.Status != "delivered" {
		return delivery, fmt.Errorf("KAC notify delivery %s: %s", delivery.Status, delivery.Error)
	}
	return delivery, nil
}

func (a *App) postKACNotificationAttempt(target *PinnedTarget, signature, respData string, attemptNo int) NotificationAttempt {
	attempt := NotificationAttempt{
		Attempt: attemptNo,
		Time:    time.Now().UTC().Format(time.RFC3339Nano),
		Status:  "pending",
	}
	form := url.Values{}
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
		return attempt
	}
	defer resp.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if readErr != nil {
		attempt.Status = "read_error"
		attempt.HTTPStatus = resp.StatusCode
		attempt.Error = sanitizePlainLogText(readErr.Error())
		return attempt
	}
	attempt.HTTPStatus = resp.StatusCode
	rawBody := string(body)
	attempt.AckBody = sanitizePlainLogText(rawBody)
	if resp.StatusCode == http.StatusOK && strings.HasPrefix(rawBody, "RECV_ORD_ID") {
		attempt.Status = "ack"
		return attempt
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		attempt.Status = "redirect_blocked"
		attempt.Error = "redirect response is not allowed"
		a.recordSecurityFinding("notify_redirect_blocked", target.String(), attempt.Error)
		return attempt
	}
	attempt.Status = "ack_mismatch"
	digest := bodyDigest(body)
	if resp.StatusCode == http.StatusOK {
		hasLeadingBOM := strings.HasPrefix(rawBody, "\xef\xbb\xbf")
		if hasLeadingBOM || strings.HasPrefix(strings.TrimSpace(rawBody), "RECV_ORD_ID") {
			attempt.Error = "want HTTP 200 and raw body starting at byte 0 with RECV_ORD_ID (unexpected leading whitespace or BOM)"
			attempt.Diagnosis = fmt.Sprintf("KAC 通知接收端返回了 HTTP 200（%d 字节，%s），但原始正文首字节存在前导空白或 BOM，未从第 0 字节直接以 RECV_ORD_ID 开头。", len(body), digest)
		} else {
			attempt.Error = "want HTTP 200 and raw body starting at byte 0 with RECV_ORD_ID"
			attempt.Diagnosis = fmt.Sprintf("KAC 通知接收端返回了 HTTP 200（%d 字节，%s），但原始正文未从第 0 字节以 RECV_ORD_ID 开头。", len(body), digest)
		}
		return attempt
	}
	attempt.Error = "want HTTP 200 and raw body starting at byte 0 with RECV_ORD_ID"
	attempt.Diagnosis = fmt.Sprintf("KAC 通知接收端必须返回 HTTP 200 且原始正文从第 0 字节以 RECV_ORD_ID 开头；当前 HTTP 状态为 %d（%d 字节，%s）。", resp.StatusCode, len(body), digest)
	return attempt
}

func (a *App) uiSubscriptionRows(limit int) []map[string]any {
	keys := make([]string, 0, len(a.subscriptions))
	for k := range a.subscriptions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if limit > 0 && len(keys) > limit {
		keys = keys[:limit]
	}
	rows := make([]map[string]any, 0, len(keys))
	for _, k := range keys {
		sub := a.subscriptions[k]
		if sub == nil {
			continue
		}
		bills := make([]map[string]any, 0, len(sub.BillNos))
		for _, bno := range sub.BillNos {
			if bill := a.subBills[bno]; bill != nil {
				bills = append(bills, map[string]any{
					"bill_no":         bill.BillNo,
					"status":          bill.Status,
					"bill_amt":        bill.BillAmt,
					"charge_amt":      bill.ChargeAmt,
					"wait_charge_amt": bill.WaitChargeAmt,
					"refunded_amt":    bill.RefundedAmt,
					"sms_count":       bill.SmsCount,
					"hf_seq_id":       bill.HFSeqID,
				})
			}
		}
		rows = append(rows, map[string]any{
			"multi_period_no":       sub.MultiPeriodNo,
			"req_seq_id":            sub.ReqSeqID,
			"project_no":            sub.ProjectNo,
			"user_no":               sub.UserNo,
			"multi_period_status":   sub.MultiPeriodStatus,
			"bind_status":           sub.BindStatus,
			"bind_card_mask":        sub.BindCardMask,
			"bank_name":             sub.BankName,
			"deduction_first_force": sub.DeductionFirstForce,
			"agreement_url":         redactTarget(sub.AgreementURL),
			"custom_notify_url":     redactTarget(sub.CustomNotifyURL),
			"bills":                 bills,
		})
	}
	return rows
}

func isFutureBillReleaseDate(billReleaseDate, businessDate string) bool {
	return isYYYYMMDD(billReleaseDate) && isYYYYMMDD(businessDate) && billReleaseDate > businessDate
}

func isPastBillEndDate(billEndDate, businessDate string) bool {
	return isYYYYMMDD(billEndDate) && isYYYYMMDD(businessDate) && businessDate > billEndDate
}

const maxSubBillNameRunes = 30

func formatSubscriptionBillName(multiPeriodName string, periodNum int) string {
	suffix := fmt.Sprintf("-第%d期", periodNum)
	nameRunes := []rune(multiPeriodName)
	suffixRunes := []rune(suffix)
	if len(nameRunes)+len(suffixRunes) <= maxSubBillNameRunes {
		return multiPeriodName + suffix
	}
	keep := maxSubBillNameRunes - len(suffixRunes)
	if keep <= 0 {
		trimmed := []rune(strings.TrimPrefix(suffix, "-"))
		if len(trimmed) > maxSubBillNameRunes {
			return string(trimmed[len(trimmed)-maxSubBillNameRunes:])
		}
		return string(trimmed)
	}
	return string(nameRunes[:keep]) + suffix
}

func formatKACFixedSize(count int) string {
	if count < 0 {
		count = 0
	}
	return fmt.Sprintf("%08d", count)
}

func (a *App) nextUniqueSubAuthRefLocked(multiPeriodNo string) string {
	if a.subAuthRefs == nil {
		a.subAuthRefs = map[string]string{}
	}
	for {
		a.subAuthRefSeq++
		cand := "AR" + shortHash(fmt.Sprintf("ag|%s|%d|%d", multiPeriodNo, a.subAuthRefSeq, a.currentTimeLocked().UnixNano()))
		if _, exists := a.subAuthRefs[cand]; !exists {
			a.subAuthRefs[cand] = multiPeriodNo
			return cand
		}
	}
}

func (a *App) nextUniqueSubUserNoLocked(reqDate, reqSeqID, multiPeriodNo string) string {
	if a.subIssuedUsers == nil {
		a.subIssuedUsers = map[string]struct{}{}
	}
	for {
		a.subUserSeq++
		cand := "U" + shortHash(fmt.Sprintf("user|%s|%s|%s|%d|%d", reqDate, reqSeqID, multiPeriodNo, a.subUserSeq, a.currentTimeLocked().UnixNano()))
		if _, exists := a.subIssuedUsers[cand]; !exists {
			a.subIssuedUsers[cand] = struct{}{}
			return cand
		}
	}
}

func (a *App) nextUniqueSubAuthTokenLocked(userNo string, exclude ...string) string {
	if a.subAuthTokens == nil {
		a.subAuthTokens = map[string]subAuthTokenEntry{}
	}
	for {
		a.subAuthTokenSeq++
		cand := "AT" + shortHash(fmt.Sprintf("tok|%s|%d|%d", userNo, a.subAuthTokenSeq, a.currentTimeLocked().UnixNano()))
		excluded := false
		for _, ex := range exclude {
			if ex != "" && cand == ex {
				excluded = true
				break
			}
		}
		if excluded {
			continue
		}
		if _, exists := a.subAuthTokens[cand]; !exists {
			return cand
		}
	}
}

func subscriptionBillDates(reqDate string, idx int) (string, string, string) {
	base, err := time.Parse("20060102", reqDate)
	if err != nil {
		base = time.Now()
	}
	rel := base.AddDate(0, idx, 0)
	due := rel.AddDate(0, 0, 5)
	end := rel.AddDate(0, 0, 25)
	return rel.Format("20060102"), due.Format("20060102"), end.Format("20060102")
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return strings.ToUpper(hex.EncodeToString(sum[:6]))
}

func maskTail(value string, keep int) string {
	if len(value) <= keep {
		return strings.Repeat("*", len(value))
	}
	return "****" + value[len(value)-keep:]
}

func tailDigits(value string, keep int) string {
	if len(value) <= keep {
		return value
	}
	return value[len(value)-keep:]
}

func maskName(value string) string {
	runes := []rune(value)
	if len(runes) <= 1 {
		return "*"
	}
	return string(runes[0]) + strings.Repeat("*", len(runes)-1)
}

func bankNameForID(bankID string) string {
	switch strings.ToUpper(strings.TrimSpace(bankID)) {
	case "ICBC", "01020000":
		return "中国工商银行"
	case "CCB", "01050000":
		return "中国建设银行"
	case "ABC", "01030000":
		return "中国农业银行"
	case "CMB", "03080000":
		return "招商银行"
	default:
		return "本地沙箱模拟银行(" + bankID + ")"
	}
}

func (a *App) replaySubscriptionNotifyPayload(msgType string) (map[string]any, string, error) {
	now := a.currentTime().UTC()
	reqDate := now.Format("20060102")
	nowDT := now.Format("20060102150405")
	dueDate := now.AddDate(0, 0, 15).Format("20060102")
	endDate := now.AddDate(0, 0, 30).Format("20060102")
	reqSeqID := nextID("SUBR")
	mpNo := nextID("MP")
	billNo := nextID("BILL")
	hfSeqID := nextID("HF")
	switch strings.TrimSpace(msgType) {
	case subNotifyMsgBindCard:
		return map[string]any{
			"msg_type":          subNotifyMsgBindCard,
			"resp_code":         "00000000",
			"resp_desc":         "绑卡成功",
			"req_seq_id":        reqSeqID,
			"req_date":          reqDate,
			"bind_card_mask":    "****1234",
			"bank_name":         "中国工商银行",
			"bind_card_time":    nowDT,
			"bind_status":       "S",
			"card_name":         "张*",
			"card_mobile_mask":  "138****0000",
			"project_no":        "PJ20250001",
			"user_no":           "USER001",
			"multi_period_name": "本地沙箱分期计划",
			"multi_period_no":   mpNo,
			"multi_period_info_details": []any{
				map[string]any{
					"bill_no":           billNo,
					"bill_status":       "WAIT_CHARGE",
					"bill_amt":          "100.00",
					"bill_release_date": reqDate,
					"payment_due_date":  dueDate,
					"bill_end_date":     endDate,
					"bill_remark":       "第1期账单",
				},
			},
		}, mpNo, nil
	case subNotifyMsgRelease:
		return map[string]any{
			"msg_type":          subNotifyMsgRelease,
			"resp_code":         "00000000",
			"resp_desc":         "出账成功",
			"req_seq_id":        reqSeqID,
			"req_date":          reqDate,
			"project_no":        "PJ20250001",
			"user_no":           "USER001",
			"bill_no":           billNo,
			"bill_status":       "WAIT_CHARGE",
			"bill_amt":          "100.00",
			"bill_release_date": reqDate,
			"payment_due_date":  dueDate,
			"bill_end_date":     endDate,
			"bill_remark":       "第1期账单",
			"multi_period_no":   mpNo,
		}, billNo, nil
	case subNotifyMsgDeduction:
		return map[string]any{
			"msg_type":          subNotifyMsgDeduction,
			"resp_code":         "00000000",
			"resp_desc":         "扣款成功",
			"req_seq_id":        reqSeqID,
			"req_date":          reqDate,
			"project_no":        "PJ20250001",
			"user_no":           "USER001",
			"multi_period_name": "本地沙箱分期计划",
			"multi_period_no":   mpNo,
			"multi_period_num":  "1",
			"bill_no":           billNo,
			"sys_seq_id":        nextID("KSYS"),
			"hf_seq_id":         hfSeqID,
			"pay_status":        "S",
			"pay_amt":           "100.00",
		}, billNo, nil
	case subNotifyMsgInPreRef:
		return map[string]any{
			"msg_type":       subNotifyMsgInPreRef,
			"resp_code":      "00000000",
			"resp_desc":      "退款成功",
			"req_seq_id":     reqSeqID,
			"req_date":       reqDate,
			"project_no":     "PJ20250001",
			"user_no":        "USER001",
			"pay_status":     "S",
			"pay_amt":        "10.00",
			"org_trans_type": "WITHHOLD_PAY",
			"finish_time":    nowDT,
			"remark":         "退款成功",
			"org_hf_seq_id":  nextID("ORGHF"),
			"hf_seq_id":      hfSeqID,
			"bill_infos": []any{
				map[string]any{
					"multi_period_name": "本地沙箱分期计划",
					"multi_period_no":   mpNo,
					"multi_period_num":  "1",
					"bill_no":           billNo,
					"bill_amt":          "100.00",
				},
			},
		}, reqSeqID, nil
	case subNotifyMsgIcsRef:
		hfReqID := nextID("HFR")
		return map[string]any{
			"msg_type":           subNotifyMsgIcsRef,
			"resp_code":          "00000000",
			"resp_desc":          "ICS自动退款成功",
			"req_seq_id":         reqSeqID,
			"req_date":           reqDate,
			"hf_req_id":          hfReqID,
			"org_hf_req_id":      nextID("ORGHF"),
			"org_req_seq_id":     nextID("ORGS"),
			"ticket_id":          "TK" + shortHash(reqSeqID),
			"trans_stat":         "S",
			"ord_amt":            "10.00",
			"ticket_create_time": nowDT,
			"remark":             "ICS自动退款成功",
		}, hfReqID, nil
	default:
		return nil, "", usageError("--msg-type must be BindCard, BillRelease, AutomaticDeduction, InPreRefund, or IcsAutoRefund")
	}
}

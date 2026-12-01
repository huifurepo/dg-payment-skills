package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

type App struct {
	bundle          *ContractBundle
	creds           *CredentialSet
	startedAt       time.Time
	runID           string
	mode            string
	officialGateway string
	adminToken      string
	adminDisabled   bool
	csrfToken       string
	shutdown        func()
	reportDir       string
	dataDir         string
	gatewayBaseURL  string
	httpClient      *http.Client
	mu              sync.Mutex
	events          []Event
	paymentByTuple  map[string]*Payment
	hfPayment       map[string]*Payment
	prePayment      map[string]*Payment
	outOrdPayment   map[string]*Payment
	outTransPayment   map[string]*Payment
	partyPayment      map[string]*Payment
	splitChildByHF       map[string][]*Payment
	splitChildByParty    map[string][]*Payment
	mergeSubByTuple      map[string]*Payment
	refundByTuple        map[string]*RefundOperation
	mergeRefundSubByTuple map[string]*RefundOperation
	closeByTuple    map[string]*CloseOperation
	closeByPayKey   map[string]string
	reconciliations map[string]*ReconciliationFile
	subscriptions   map[string]*Subscription
	subByDateReqSeq map[string]string
	subByReqSeq     map[string][]string
	subBills        map[string]*SubscriptionBill
	subRefunds      map[string]*SubscriptionRefund
	subRefundHFIdx  map[string]string
	subRefundHFRIdx map[string]string
	subDeductions   map[string]*SubscriptionDeduction
	subDeductSysIdx map[string]string
	subDeductHFIdx  map[string]string
	subSmsRecords   map[string]*SubscriptionSmsRecord
	subIdempotency  map[string]subIdempotentEntry
	subMutatingSeq  map[string]subMutatingEntry
	subReleaseByBil map[string]map[string]any
	subAuthTokens   map[string]subAuthTokenEntry
	subIssuedUsers  map[string]struct{}
	subAuthRefs     map[string]string
	subUserSeq      uint64
	subAuthTokenSeq uint64
	subAuthRefSeq   uint64

	notifyAllowlist    map[string]struct{}
	notifyMaxAttempt   int
	notifyRetryDelay   time.Duration
	faultTimeoutDelay  time.Duration
	notifications      []NotificationDelivery
	subNotifyTargets   []string
	webhookEndpointKey string
	webhookTargets     []string
	webhooks           []WebhookDelivery
	securityFindings   []SecurityFinding
	controlBaseURL     string
	gatewayTLSBaseURL  string
	gatewayCACertPath  string
	tlsTempDir         string
	r4BundleCompat     bool
	enforceCloseMinAge bool
	nowFn              func() time.Time
	clockOffset        time.Duration
	updateIndexURL     string
	scenarioResults    []ScenarioResult
	fixtureResults     []FixtureResult
	requestLogSeq      int
	requestLogs        []RequestLog
}

type AppOptions struct {
	DataDir            string
	ReportDir          string
	Ephemeral          bool
	NoImplicitReport   bool
	CredentialProfile  string
	Mode               string
	OfficialGateway    string
	UpdateIndexURL     string
	EnforceCloseMinAge bool
	LegacyR4Compat     bool
}

type Event struct {
	Time       string         `json:"time"`
	Type       string         `json:"type"`
	Endpoint   string         `json:"endpoint,omitempty"`
	EntityID   string         `json:"entity_id,omitempty"`
	ScenarioID string         `json:"scenario_id,omitempty"`
	Details    map[string]any `json:"details,omitempty"`
}

type RequestLog struct {
	ID                string         `json:"id"`
	Time              string         `json:"time"`
	Method            string         `json:"method"`
	Path              string         `json:"path"`
	Kind              string         `json:"kind"`
	HTTPStatus        int            `json:"http_status"`
	RespCode          string         `json:"resp_code,omitempty"`
	RespDesc          string         `json:"resp_desc,omitempty"`
	ReqSeqID          string         `json:"req_seq_id,omitempty"`
	HuifuID           string         `json:"huifu_id,omitempty"`
	ProductID         string         `json:"product_id,omitempty"`
	SysID             string         `json:"sys_id,omitempty"`
	SignatureStatus   string         `json:"signature_status,omitempty"`
	RequestDataStatus string         `json:"request_data_status,omitempty"`
	RequestEnvelope   map[string]any `json:"request_envelope,omitempty"`
	RequestData       map[string]any `json:"request_data,omitempty"`
	ResponseEnvelope  map[string]any `json:"response_envelope,omitempty"`
	ResponseData      map[string]any `json:"response_data,omitempty"`
	ResponseBody      string         `json:"response_body,omitempty"`
}

type Payment struct {
	Kind                string         `json:"kind"`
	SysID               string         `json:"sys_id,omitempty"`
	ProductID           string         `json:"product_id,omitempty"`
	HuifuID             string         `json:"huifu_id"`
	ReqDate             string         `json:"req_date"`
	ReqSeqID            string         `json:"req_seq_id"`
	HFSeqID             string         `json:"hf_seq_id,omitempty"`
	PreOrderID          string         `json:"pre_order_id,omitempty"`
	OutOrdID            string         `json:"out_ord_id,omitempty"`
	OutTransID          string         `json:"out_trans_id,omitempty"`
	PartyOrderID        string         `json:"party_order_id,omitempty"`
	TradeType           string         `json:"trade_type,omitempty"`
	HostingTransTypes   []string       `json:"hosting_trans_types,omitempty"`
	PreOrderType        string         `json:"pre_order_type,omitempty"`
	BusinessVariant     string         `json:"business_variant,omitempty"`
	DouyinBusiScene     string         `json:"douyin_busi_scene,omitempty"`
	DouyinSubAppID      string         `json:"douyin_sub_appid,omitempty"`
	TransAmt            string         `json:"trans_amt"`
	TransAmtFen         int64          `json:"trans_amt_fen"`
	GoodsDesc           string         `json:"goods_desc"`
	Remark              string         `json:"remark,omitempty"`
	DelayAcctFlag       string         `json:"delay_acct_flag,omitempty"`
	FeeFlag             int            `json:"fee_flag,omitempty"`
	NotifyURL           string         `json:"notify_url,omitempty"`
	RequestDigest       string         `json:"request_digest,omitempty"`
	RefundedAmt         string         `json:"refunded_amount"`
	RefundedFen         int64          `json:"refunded_amount_fen"`
	RefundedFeeFen      int64          `json:"refunded_fee_fen,omitempty"`
	RefundableAmt       string         `json:"refundable_amount"`
	RefundableFen       int64          `json:"refundable_amount_fen"`
	State               string         `json:"state"`
	CreatedAt           time.Time      `json:"created_at,omitempty"`
	QueryCount          int            `json:"query_count"`
	Notified            bool           `json:"notified"`
	Webhooked           bool           `json:"webhooked"`
	HostingCallbackSeen bool           `json:"hosting_callback_seen,omitempty"`
	HostingConfirmed    bool           `json:"hosting_confirmed,omitempty"`
	ConfirmCount        int            `json:"confirm_count,omitempty"`
	TxMetadata          map[string]any  `json:"tx_metadata,omitempty"`
	ChannelResponse     map[string]any  `json:"channel_response,omitempty"`
	SplitPayFlag        string          `json:"split_pay_flag,omitempty"`
	SplitChildren       []SplitpayChild `json:"split_children,omitempty"`
	TimeExpire          string          `json:"time_expire,omitempty"`
	MergePayFlag        string          `json:"merge_pay_flag,omitempty"`
	MergeSubOrders      []MergeSubOrder `json:"merge_sub_orders,omitempty"`
}

type SplitpayChild struct {
	PayType         string         `json:"pay_type"`
	OrgHFSeqID      string         `json:"org_hf_seq_id"`
	PartyOrderID    string         `json:"party_order_id"`
	OutTransID      string         `json:"out_trans_id,omitempty"`
	TransAmt        string         `json:"trans_amt"`
	TransAmtFen     int64          `json:"trans_amt_fen"`
	FeeAmt          string         `json:"fee_amt"`
	RefundedFen     int64          `json:"refunded_amount_fen"`
	RefundedFeeFen  int64          `json:"refunded_fee_fen,omitempty"`
	TransTime       string         `json:"trans_time"`
	BankCode        string         `json:"bank_code"`
	BankDesc        string         `json:"bank_desc"`
	BusinessVariant string         `json:"business_variant,omitempty"`
	ChannelResponse map[string]any `json:"channel_response,omitempty"`
}

type RefundOperation struct {
	Kind              string         `json:"kind"`
	ProductID         string         `json:"product_id,omitempty"`
	HuifuID           string         `json:"huifu_id"`
	ReqDate           string         `json:"req_date"`
	ReqSeqID          string         `json:"req_seq_id"`
	HFSeqID           string         `json:"hf_seq_id"`
	MerOrdID          string         `json:"mer_ord_id,omitempty"`
	PaymentReqSeqID   string         `json:"payment_req_seq_id"`
	PaymentReqDate    string         `json:"payment_req_date"`
	PaymentHFSeqID      string         `json:"payment_hf_seq_id,omitempty"`
	PaymentPreOrderID   string         `json:"payment_pre_order_id,omitempty"`
	PaymentOutOrdID     string         `json:"payment_out_ord_id,omitempty"`
	PaymentOutTransID         string         `json:"payment_out_trans_id,omitempty"`
	PaymentPartyOrderID       string         `json:"payment_party_order_id,omitempty"`
	ParentPaymentHFSeqID      string         `json:"parent_payment_hf_seq_id,omitempty"`
	ParentPaymentPartyOrderID string         `json:"parent_payment_party_order_id,omitempty"`
	SplitChildHFSeqID         string         `json:"split_child_hf_seq_id,omitempty"`
	SplitChildPartyOrderID    string         `json:"split_child_party_order_id,omitempty"`
	SplitChildPayType         string         `json:"split_child_pay_type,omitempty"`
	SplitChildTransAmt        string         `json:"split_child_trans_amt,omitempty"`
	SplitChildTransAmtFen     int64          `json:"split_child_trans_amt_fen,omitempty"`
	OrdAmt                    string         `json:"ord_amt"`
	OrdAmtFen                 int64          `json:"ord_amt_fen"`
	PaymentFeeFen             int64          `json:"payment_fee_fen,omitempty"`
	FeeAmt                    string         `json:"fee_amount,omitempty"`
	FeeAmtFen                 int64          `json:"fee_amount_fen,omitempty"`
	SettledTotalRefAmtFen     int64          `json:"settled_total_ref_amt_fen,omitempty"`
	SettledTotalRefFeeFen     int64          `json:"settled_total_ref_fee_fen,omitempty"`
	SettledRefCut             int            `json:"settled_ref_cut,omitempty"`
	Remark                    string         `json:"remark,omitempty"`
	AcctSplitBunch            map[string]any `json:"acct_split_bunch,omitempty"`
	NotifyURL                 string         `json:"notify_url,omitempty"`
	RequestDigest     string         `json:"request_digest,omitempty"`
	State             string           `json:"state"`
	QueryCount        int              `json:"query_count"`
	Settled           bool             `json:"settled"`
	FinishTime        string           `json:"finish_time,omitempty"`
	Notified          bool             `json:"notified"`
	Webhooked         bool             `json:"webhooked"`
	PayType           string           `json:"pay_type,omitempty"`
	BusinessVariant   string           `json:"business_variant,omitempty"`
	ChannelResponse   map[string]any   `json:"channel_response,omitempty"`
	MergeRefundSubs   []MergeRefundSub `json:"merge_refund_subs,omitempty"`
}

type CloseOperation struct {
	Kind            string         `json:"kind"`
	ProductID       string         `json:"product_id,omitempty"`
	HuifuID         string         `json:"huifu_id"`
	ReqDate         string         `json:"req_date"`
	ReqSeqID        string         `json:"req_seq_id"`
	PaymentReqSeqID string         `json:"payment_req_seq_id"`
	PaymentReqDate  string         `json:"payment_req_date"`
	PaymentHFSeqID  string         `json:"payment_hf_seq_id,omitempty"`
	NotifyURL       string         `json:"notify_url,omitempty"`
	State           string         `json:"state"`
	RequestDigest   string         `json:"request_digest,omitempty"`
	QueryCount      int            `json:"query_count"`
	Notified        bool           `json:"notified"`
	Webhooked       bool           `json:"webhooked"`
	BusinessVariant string         `json:"business_variant,omitempty"`
	ChannelResponse map[string]any `json:"channel_response,omitempty"`
}

type ReconciliationFile struct {
	ID             string `json:"id"`
	ProductID      string `json:"product_id,omitempty"`
	HuifuID        string `json:"huifu_id"`
	FileDate       string `json:"file_date"`
	BillType       string `json:"bill_type"`
	FileName       string `json:"file_name"`
	QueryCount     int    `json:"query_count"`
	TaskStat       string `json:"task_stat"`
	TaskStartTime  string `json:"task_start_time,omitempty"`
	TaskEndTime    string `json:"task_end_time,omitempty"`
	Ready          bool   `json:"ready"`
	DownloadURL    string `json:"download_url,omitempty"`
	RowCount       int    `json:"row_count"`
	DownloadStatus string `json:"download_status,omitempty"`
}

type NotificationDelivery struct {
	ID              string                `json:"id"`
	Time            string                `json:"time"`
	PaymentReqSeqID string                `json:"payment_req_seq_id"`
	Target          string                `json:"target"`
	TargetRedacted  string                `json:"target_redacted"`
	Status          string                `json:"status"`
	ExpectedACK     string                `json:"expected_ack"`
	AckBody         string                `json:"ack_body,omitempty"`
	Error           string                `json:"error,omitempty"`
	Diagnosis       string                `json:"diagnosis,omitempty"`
	Duplicate       bool                  `json:"duplicate"`
	RespDataSHA256  string                `json:"resp_data_sha256"`
	RespDataKeys    []string              `json:"resp_data_keys,omitempty"`
	Attempts        []NotificationAttempt `json:"attempts"`
}

type NotificationAttempt struct {
	Attempt    int    `json:"attempt"`
	Time       string `json:"time"`
	Status     string `json:"status"`
	HTTPStatus int    `json:"http_status,omitempty"`
	AckBody    string `json:"ack_body,omitempty"`
	Error      string `json:"error,omitempty"`
	Diagnosis  string `json:"diagnosis,omitempty"`
}

type WebhookDelivery struct {
	ID             string           `json:"id"`
	Time           string           `json:"time"`
	EventType      string           `json:"event_type"`
	EntityID       string           `json:"entity_id"`
	Target         string           `json:"target"`
	TargetRedacted string           `json:"target_redacted"`
	Status         string           `json:"status"`
	Sign           string           `json:"sign,omitempty"`
	RawBodySHA256  string           `json:"raw_body_sha256"`
	PayloadKeys    []string         `json:"payload_keys,omitempty"`
	Error          string           `json:"error,omitempty"`
	Diagnosis      string           `json:"diagnosis,omitempty"`
	Attempts       []WebhookAttempt `json:"attempts"`
}

type WebhookAttempt struct {
	Attempt    int    `json:"attempt"`
	Time       string `json:"time"`
	Status     string `json:"status"`
	HTTPStatus int    `json:"http_status,omitempty"`
	AckBody    string `json:"ack_body,omitempty"`
	Error      string `json:"error,omitempty"`
	Diagnosis  string `json:"diagnosis,omitempty"`
}

type SecurityFinding struct {
	Time           string `json:"time"`
	Type           string `json:"type"`
	Severity       string `json:"severity"`
	Target         string `json:"target"`
	TargetRedacted string `json:"target_redacted"`
	Reason         string `json:"reason"`
}

type ScenarioResult struct {
	ID          string   `json:"id"`
	Status      string   `json:"status"`
	Requests    int      `json:"requests"`
	EndpointIDs []string `json:"endpoint_ids,omitempty"`
	FixtureIDs  []string `json:"fixture_ids,omitempty"`
	Events      []string `json:"events,omitempty"`
	ReportFiles []string `json:"report_files,omitempty"`
	Error       string   `json:"error,omitempty"`
}

type FixtureResult struct {
	ID         string `json:"id"`
	EndpointID string `json:"endpoint_id"`
	Kind       string `json:"kind"`
	Status     string `json:"status"`
	ScenarioID string `json:"scenario_id,omitempty"`
	Requests   int    `json:"requests"`
	Error      string `json:"error,omitempty"`
}

func NewApp(dataDir, reportDir string, ephemeral bool) (*App, error) {
	return NewAppWithOptions(AppOptions{
		DataDir:            dataDir,
		ReportDir:          reportDir,
		Ephemeral:          ephemeral,
		EnforceCloseMinAge: true,
	})
}

func NewAppWithOptions(options AppOptions) (*App, error) {
	bundle, err := loadContractBundle()
	if err != nil {
		return nil, err
	}
	dataDir := options.DataDir
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	reportDir := options.ReportDir
	ephemeral := options.Ephemeral
	if reportDir == "" && !ephemeral && !options.NoImplicitReport {
		reportDir = filepath.Join(dataDir, "runs", time.Now().Format("20060102-150405"))
	}
	creds, err := loadOrCreateCredentialsProfile(dataDir, ephemeral, options.CredentialProfile)
	if err != nil {
		return nil, err
	}
	mode := firstNonEmpty(options.Mode, "local-simulation")
	runID := time.Now().Format("20060102-150405.000000000")
	token, err := randomToken()
	if err != nil {
		return nil, err
	}
	csrfToken, err := randomToken()
	if err != nil {
		return nil, err
	}
	webhookKey, err := randomFixedToken(32)
	if err != nil {
		return nil, err
	}
	enforceMinAge := options.EnforceCloseMinAge
	if options.LegacyR4Compat {
		enforceMinAge = false
	}
	app := &App{
		bundle:             bundle,
		creds:              creds,
		startedAt:          time.Now().UTC(),
		runID:              runID,
		mode:               mode,
		officialGateway:    options.OfficialGateway,
		adminToken:         token,
		csrfToken:          csrfToken,
		webhookEndpointKey: webhookKey,
		reportDir:          reportDir,
		dataDir:            dataDir,
		updateIndexURL:     firstNonEmpty(options.UpdateIndexURL, defaultUpdateIndexURL),
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return securityError("redirects are not allowed for notify delivery")
			},
		},
		paymentByTuple:     map[string]*Payment{},
		hfPayment:          map[string]*Payment{},
		prePayment:         map[string]*Payment{},
		outOrdPayment:      map[string]*Payment{},
		outTransPayment:    map[string]*Payment{},
		partyPayment:       map[string]*Payment{},
		splitChildByHF:        map[string][]*Payment{},
		splitChildByParty:     map[string][]*Payment{},
		mergeSubByTuple:       map[string]*Payment{},
		refundByTuple:         map[string]*RefundOperation{},
		mergeRefundSubByTuple: map[string]*RefundOperation{},
		closeByTuple:       map[string]*CloseOperation{},
		closeByPayKey:      map[string]string{},
		reconciliations:    map[string]*ReconciliationFile{},
		subscriptions:      map[string]*Subscription{},
		subByDateReqSeq:    map[string]string{},
		subByReqSeq:        map[string][]string{},
		subBills:           map[string]*SubscriptionBill{},
		subRefunds:         map[string]*SubscriptionRefund{},
		subRefundHFIdx:     map[string]string{},
		subRefundHFRIdx:    map[string]string{},
		subDeductions:      map[string]*SubscriptionDeduction{},
		subDeductSysIdx:    map[string]string{},
		subDeductHFIdx:     map[string]string{},
		subSmsRecords:      map[string]*SubscriptionSmsRecord{},
		subIdempotency:     map[string]subIdempotentEntry{},
		subMutatingSeq:     map[string]subMutatingEntry{},
		subReleaseByBil:    map[string]map[string]any{},
		subAuthTokens:      map[string]subAuthTokenEntry{},
		subIssuedUsers:     map[string]struct{}{},
		subAuthRefs:        map[string]string{},
		notifyAllowlist:    map[string]struct{}{},
		notifyMaxAttempt:   4,
		notifyRetryDelay:   100 * time.Millisecond,
		faultTimeoutDelay:  200 * time.Millisecond,
		r4BundleCompat:     options.LegacyR4Compat,
		enforceCloseMinAge: enforceMinAge,
		nowFn:              time.Now,
	}
	app.record("sandbox.start", "", "", map[string]any{
		"version":              appVersion,
		"skill_source":         skillSource,
		"sandbox_skill_source": sandboxSkillSource,
		"contract_bundle":      contractBundle,
		"contract_digest":      bundle.Digest,
		"ephemeral":            ephemeral,
		"credential_profile":   firstNonEmpty(creds.ProfileName, "synthetic"),
		"signature_model":      firstNonEmpty(creds.SignatureModel, "synthetic-dual-key"),
		"mode":                 mode,
	})
	return app, nil
}

func (a *App) record(kind, endpoint, entityID string, details map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recordLocked(kind, endpoint, entityID, details)
}

func (a *App) recordLocked(kind, endpoint, entityID string, details map[string]any) {
	a.events = append(a.events, Event{
		Time:     time.Now().UTC().Format(time.RFC3339Nano),
		Type:     kind,
		Endpoint: endpoint,
		EntityID: entityID,
		Details:  details,
	})
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randomFixedToken(length int) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	for len(token) < length {
		more, err := randomToken()
		if err != nil {
			return "", err
		}
		token += more
	}
	return token[:length], nil
}

func defaultDataDir() string {
	if runtime.GOOS == "windows" {
		if base := os.Getenv("LOCALAPPDATA"); base != "" {
			return filepath.Join(base, "HuifuPaymentSandbox")
		}
	}
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, "Library", "Application Support", "HuifuPaymentSandbox")
		}
	}
	if state := os.Getenv("XDG_STATE_HOME"); state != "" {
		return filepath.Join(state, "huifu-payment-sandbox")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".local", "state", "huifu-payment-sandbox")
	}
	return filepath.Join(os.TempDir(), "huifu-payment-sandbox")
}

var nextIDSeq uint64

func (a *App) currentTimeLocked() time.Time {
	fn := a.nowFn
	if fn == nil {
		fn = time.Now
	}
	return fn().Add(a.clockOffset)
}

func (a *App) currentTime() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.currentTimeLocked()
}

func (a *App) advanceClock(delta time.Duration) time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.clockOffset += delta
	return a.currentTimeLocked()
}

func (a *App) currentDateLocked() string {
	return a.currentTimeLocked().UTC().Format("20060102")
}

func (a *App) currentDateTimeLocked() string {
	return a.currentTimeLocked().UTC().Format("20060102150405")
}

func (a *App) currentDateTime() string {
	return a.currentTime().UTC().Format("20060102150405")
}

func nowDate() string {
	return time.Now().Format("20060102")
}

func nowDateTime() string {
	return time.Now().Format("20060102150405")
}

func nextID(prefix string) string {
	now := time.Now().UTC()
	seq := atomic.AddUint64(&nextIDSeq, 1)
	nano := (uint64(now.Nanosecond()) + seq) % 1000000000
	return fmt.Sprintf("%s%sN%09d", prefix, now.Format("20060102150405"), nano)
}

package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

type businessValidationError struct {
	code string
	msg  string
}

func (e businessValidationError) Error() string {
	return e.msg
}

func isValidStrictIPv4(raw string) bool {
	if raw == "" || raw != strings.TrimSpace(raw) || len(raw) > 16 || strings.Contains(raw, ":") {
		return false
	}
	ip := net.ParseIP(raw)
	return ip != nil && ip.To4() != nil
}

func isPartialInstallmentFlag(obj map[string]any, key string) (bool, error) {
	if obj == nil {
		return false, nil
	}
	raw, exists := obj[key]
	if !exists || raw == nil {
		return false, nil
	}
	str, ok := raw.(string)
	if !ok {
		return false, fmt.Errorf("%s must be a string", key)
	}
	return str == "P", nil
}

func validateAliBusinessParamsString(obj map[string]any, containerPath string, maxRunes int) error {
	fullPath := containerPath + ".ali_business_params"
	if obj == nil {
		return fmt.Errorf("%s is required when fq_mer_discount_flag is P", fullPath)
	}
	raw, exists := obj["ali_business_params"]
	if !exists || raw == nil {
		return fmt.Errorf("%s is required when fq_mer_discount_flag is P", fullPath)
	}
	rawStr, ok := raw.(string)
	if !ok {
		return fmt.Errorf("%s must be a JSON object string", fullPath)
	}
	if !utf8.ValidString(rawStr) {
		return fmt.Errorf("%s contains invalid UTF-8", fullPath)
	}
	if strings.TrimSpace(rawStr) == "" {
		return fmt.Errorf("%s must not be blank when fq_mer_discount_flag is P", fullPath)
	}
	if maxRunes > 0 && utf8.RuneCountInString(rawStr) > maxRunes {
		return fmt.Errorf("%s exceeds maximum length %d", fullPath, maxRunes)
	}
	parsed, err := parseJSONStringObject(rawStr)
	if err != nil {
		return fmt.Errorf("%s must be a JSON object string", fullPath)
	}
	if len(parsed) == 0 {
		return fmt.Errorf("%s must be a non-empty JSON object string", fullPath)
	}
	return nil
}

func validateWechatSplitAliBusinessParams(splitPayData map[string]any) error {
	const fullPath = "split_pay_data.ali_business_params"
	if splitPayData == nil {
		return fmt.Errorf("%s is required when fq_mer_discount_flag is P", fullPath)
	}
	raw, exists := splitPayData["ali_business_params"]
	if !exists || raw == nil {
		return fmt.Errorf("%s is required when fq_mer_discount_flag is P", fullPath)
	}
	switch v := raw.(type) {
	case string:
		if !utf8.ValidString(v) {
			return fmt.Errorf("%s contains invalid UTF-8", fullPath)
		}
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("%s must not be blank when fq_mer_discount_flag is P", fullPath)
		}
		parsed, err := parseJSONStringObject(v)
		if err != nil {
			return fmt.Errorf("%s must be a non-empty JSON object", fullPath)
		}
		if len(parsed) == 0 {
			return fmt.Errorf("%s must be a non-empty JSON object", fullPath)
		}
		return nil
	case map[string]any:
		if len(v) == 0 {
			return fmt.Errorf("%s must be a non-empty JSON object", fullPath)
		}
		return nil
	default:
		return fmt.Errorf("%s must be a non-empty JSON object or JSON object string", fullPath)
	}
}

func aggregationBusinessFields(data map[string]any, r4Compat bool) (string, map[string]any, map[string]any, error) {
	tradeType := strings.ToUpper(strings.TrimSpace(stringValue(data["trade_type"])))
	if stringValue(data["tx_metadata"]) != "" {
		return "", nil, nil, businessValidationError{code: "LS200008", msg: "tx_metadata must not be sent as a request wrapper"}
	}
	txMetadata, err := topLevelTxMetadata(data, r4Compat)
	if err != nil {
		return "", nil, nil, businessValidationError{code: "LS200008", msg: err.Error()}
	}
	isAggAlipay := tradeType == "A_JSAPI" || tradeType == "A_NATIVE" || tradeType == "A_MICROPAY"
	var needsAliBusinessParams bool
	if !r4Compat && isAggAlipay {
		needsAliBusinessParams, err = isPartialInstallmentFlag(data, "fq_mer_discount_flag")
		if err != nil {
			return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
		}
	}
	variant := aggregationVariant(tradeType)
	channelResponse := map[string]any{}
	rawMethodExpand, hasMethodExpand := data["method_expand"]
	if !r4Compat && hasMethodExpand && rawMethodExpand != nil {
		if _, ok := rawMethodExpand.(string); !ok {
			return "", nil, nil, businessValidationError{code: "LS200007", msg: "method_expand must be a JSON object string"}
		}
	}
	methodExpandRaw := stringValue(rawMethodExpand)
	needsMethodExpand := isAggregationMicropay(tradeType) ||
		needsAliBusinessParams ||
		(!r4Compat && (tradeType == "T_JSAPI" || tradeType == "T_MINIAPP" || tradeType == "U_JSAPI" || tradeType == "A_JSAPI"))
	if methodExpandRaw != "" || needsMethodExpand {
		methodExpand, err := parseJSONStringObject(methodExpandRaw)
		if err != nil {
			return "", nil, nil, businessValidationError{code: "LS200007", msg: "method_expand must be a JSON object string"}
		}
		if isAggregationMicropay(tradeType) {
			if !r4Compat {
				if err := requireNonEmptyStringSubfield(methodExpand, "auth_code", "method_expand.auth_code"); err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
			} else if stringValue(methodExpand["auth_code"]) == "" {
				return "", nil, nil, businessValidationError{code: "LS200007", msg: "micropay method_expand.auth_code is required"}
			}
		}
		if !r4Compat {
			switch tradeType {
			case "A_JSAPI":
				buyerID, _, err := validateOptionalBoundedStringSubfield(methodExpand, "buyer_id", "method_expand.buyer_id", 28)
				if err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
				buyerLogonID, _, err := validateOptionalBoundedStringSubfield(methodExpand, "buyer_logon_id", "method_expand.buyer_logon_id", 100)
				if err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
				if strings.TrimSpace(buyerID) == "" && strings.TrimSpace(buyerLogonID) == "" {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: "A_JSAPI requires non-empty method_expand.buyer_id or method_expand.buyer_logon_id"}
				}
			case "T_JSAPI", "T_MINIAPP":
				if err := requireNonEmptyStringSubfield(methodExpand, "sub_openid", "method_expand.sub_openid"); err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
				if _, _, err := validateOptionalStringSubfield(methodExpand, "sub_appid", "method_expand.sub_appid"); err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
			case "U_JSAPI":
				if err := requireNonEmptyStringSubfield(methodExpand, "qr_code", "method_expand.qr_code"); err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
				if err := requireNonEmptyStringSubfield(methodExpand, "customer_ip", "method_expand.customer_ip"); err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
				if _, _, err := validateOptionalStringSubfield(methodExpand, "user_id", "method_expand.user_id"); err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
			}
			if needsAliBusinessParams {
				if err := validateAliBusinessParamsString(methodExpand, "method_expand", 512); err != nil {
					return "", nil, nil, businessValidationError{code: "LS200007", msg: err.Error()}
				}
			}
		}
		channelResponse["method_expand"] = methodExpand
	}
	if !r4Compat && isAggregationMicropay(tradeType) {
		rawTD, hasTD := data["terminal_device_data"]
		if !hasTD || rawTD == nil {
			return "", nil, nil, businessValidationError{code: "LS200008", msg: "micropay requires terminal_device_data JSON object string with valid IPv4 device_ip"}
		}
		rawTDStr, ok := rawTD.(string)
		if !ok || strings.TrimSpace(rawTDStr) == "" {
			return "", nil, nil, businessValidationError{code: "LS200008", msg: "terminal_device_data must be a JSON object string"}
		}
		tdObj, ok := txMetadata["terminal_device_data"].(map[string]any)
		if !ok {
			return "", nil, nil, businessValidationError{code: "LS200008", msg: "terminal_device_data must be a JSON object string"}
		}
		rawIP, hasIP := tdObj["device_ip"]
		if !hasIP || rawIP == nil {
			return "", nil, nil, businessValidationError{code: "LS200008", msg: "micropay requires terminal_device_data.device_ip (valid IPv4 string)"}
		}
		ipStr, ok := rawIP.(string)
		if !ok || !isValidStrictIPv4(ipStr) {
			return "", nil, nil, businessValidationError{code: "LS200008", msg: "terminal_device_data.device_ip must be a valid IPv4 string"}
		}
	}
	if key := aggregationChannelResponseKey(tradeType); key != "" {
		channelResponse[key] = compactJSONString(aggregationChannelPayload(tradeType))
	}
	return variant, txMetadata, channelResponse, nil
}

func isDeclaredWechatSplitpayRequest(data map[string]any) bool {
	return strings.TrimSpace(stringValue(data["pre_order_type"])) == "3" &&
		strings.EqualFold(strings.TrimSpace(stringValue(data["split_pay_flag"])), "Y")
}

func isDeclaredWechatSplitpayPayment(payment *Payment) bool {
	return payment != nil && payment.Kind == "hosting" &&
		strings.TrimSpace(payment.PreOrderType) == "3" &&
		strings.EqualFold(strings.TrimSpace(payment.SplitPayFlag), "Y")
}

func hasEffectiveHostingSplit(payment Payment) bool {
	if isDeclaredWechatSplitpayPayment(&payment) {
		return false
	}
	return stringValue(payment.ChannelResponse["acct_split_bunch"]) != ""
}

type hostingDouyinMeta struct {
	BusiScene string
	SubAppID  string
}

type hostingChannelMeta struct {
	BusiScene   string
	SubAppID    string
	HasDyData   bool
	WxSubAppID  string
	WxSubOpenID string
	WxAttach    string
	HasWxData   bool
}

type hostingContainerSpec struct {
	field        string
	maxRunes     int
	required     bool
	missingCode  string
	typeErrCode  string
	parseErrCode string
}

func hostingContainerSpecsForType(preOrderType string) []hostingContainerSpec {
	switch preOrderType {
	case "1":
		return []hostingContainerSpec{
			{field: "hosting_data", maxRunes: 2000, required: true, missingCode: "LS000002", typeErrCode: "LS000005", parseErrCode: "LS000005"},
			{field: "biz_info", maxRunes: 2000, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "acct_split_bunch", maxRunes: 2000, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "wx_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "alipay_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "dy_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "unionpay_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "terminal_device_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "largeamt_data", maxRunes: 2500, typeErrCode: "LS200009", parseErrCode: "LS200009"},
		}
	case "2":
		return []hostingContainerSpec{
			{field: "app_data", maxRunes: 2000, required: true, missingCode: "LS200009", typeErrCode: "LS000005", parseErrCode: "LS200009"},
			{field: "hosting_data", maxRunes: 2000, typeErrCode: "LS000005", parseErrCode: "LS000005"},
			{field: "biz_info", maxRunes: 2000, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "acct_split_bunch", maxRunes: 2000, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "alipay_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "terminal_device_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
		}
	case "3":
		return []hostingContainerSpec{
			{field: "miniapp_data", maxRunes: 2000, required: true, missingCode: "LS200009", typeErrCode: "LS000005", parseErrCode: "LS200009"},
			{field: "hosting_data", maxRunes: 2000, typeErrCode: "LS000005", parseErrCode: "LS000005"},
			{field: "biz_info", maxRunes: 2000, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "acct_split_bunch", maxRunes: 2000, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "split_pay_data", maxRunes: 2000, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "wx_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
			{field: "terminal_device_data", maxRunes: 2048, typeErrCode: "LS200009", parseErrCode: "LS200009"},
		}
	case "4":
		return []hostingContainerSpec{
			{field: "dy_data", maxRunes: 2048, required: true, missingCode: "LS200009", typeErrCode: "LS200009", parseErrCode: "LS200009"},
		}
	default:
		return nil
	}
}

func parseAndValidateHostingContainers(data map[string]any, preOrderType string, r4Compat bool) (map[string]map[string]any, error) {
	parsed := map[string]map[string]any{}
	if r4Compat {
		return parsed, nil
	}
	specs := hostingContainerSpecsForType(preOrderType)
	for _, spec := range specs {
		raw, exists := data[spec.field]
		if !exists || raw == nil {
			if spec.required {
				if spec.missingCode == "LS000002" {
					return nil, businessValidationError{code: "LS000002", msg: "missing required data: " + spec.field}
				}
				return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("pre_order_type=%s requires %s", preOrderType, spec.field)}
			}
			continue
		}
		rawStr, ok := raw.(string)
		if !ok {
			return nil, businessValidationError{code: spec.typeErrCode, msg: spec.field + " must be a JSON object string"}
		}
		if rawStr == "" {
			if spec.required {
				if spec.missingCode == "LS000002" {
					return nil, businessValidationError{code: "LS000002", msg: "missing required data: " + spec.field}
				}
				return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("pre_order_type=%s requires %s", preOrderType, spec.field)}
			}
			continue
		}
		if !utf8.ValidString(rawStr) {
			return nil, businessValidationError{code: "LS200009", msg: spec.field + " contains invalid UTF-8"}
		}
		if spec.maxRunes > 0 && utf8.RuneCountInString(rawStr) > spec.maxRunes {
			return nil, businessValidationError{code: "LS200009", msg: fmt.Sprintf("%s exceeds maximum length %d", spec.field, spec.maxRunes)}
		}
		obj, err := parseJSONStringObject(rawStr)
		if err != nil {
			return nil, businessValidationError{code: spec.parseErrCode, msg: spec.field + " must be a JSON object string"}
		}
		parsed[spec.field] = obj
	}
	return parsed, nil
}

func validateHostingRoutingFields(data map[string]any, preOrderType string, r4Compat bool) error {
	if r4Compat {
		return nil
	}
	if preOrderType != "1" && preOrderType != "2" && preOrderType != "3" {
		return nil
	}
	channelSpecified := false
	if rawChannel, exists := data["channel_no"]; exists && rawChannel != nil {
		chStr, ok := rawChannel.(string)
		if !ok {
			return businessValidationError{code: "LS200009", msg: "channel_no must be a string"}
		}
		if !utf8.ValidString(chStr) || hasASCIIControlChars(chStr) {
			return businessValidationError{code: "LS200009", msg: "channel_no contains invalid characters"}
		}
		if utf8.RuneCountInString(chStr) > 32 {
			return businessValidationError{code: "LS200009", msg: "channel_no exceeds maximum length 32"}
		}
		if strings.TrimSpace(chStr) == "" {
			return businessValidationError{code: "LS200009", msg: "channel_no must not be blank when provided"}
		}
		channelSpecified = true
	}
	paySceneValid := false
	if rawScene, exists := data["pay_scene"]; exists && rawScene != nil {
		psStr, ok := rawScene.(string)
		if !ok {
			return businessValidationError{code: "LS200009", msg: "pay_scene must be a string"}
		}
		if !utf8.ValidString(psStr) || hasASCIIControlChars(psStr) {
			return businessValidationError{code: "LS200009", msg: "pay_scene contains invalid characters"}
		}
		if utf8.RuneCountInString(psStr) > 2 {
			return businessValidationError{code: "LS200009", msg: "pay_scene exceeds maximum length 2"}
		}
		if strings.TrimSpace(psStr) != "" {
			paySceneValid = true
		}
	}
	if channelSpecified && !paySceneValid {
		return businessValidationError{code: "LS200009", msg: "pay_scene is required when channel_no is specified"}
	}
	return nil
}

func hasASCIIControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validateOptionalBoundedStringSubfield(obj map[string]any, key, fullPath string, maxRunes int) (string, bool, error) {
	str, present, err := validateOptionalStringSubfield(obj, key, fullPath)
	if err != nil {
		return "", false, err
	}
	if !present {
		return "", false, nil
	}
	if !utf8.ValidString(str) || hasASCIIControlChars(str) {
		return "", true, fmt.Errorf("%s contains invalid characters", fullPath)
	}
	if maxRunes > 0 && utf8.RuneCountInString(str) > maxRunes {
		return "", true, fmt.Errorf("%s exceeds maximum length %d", fullPath, maxRunes)
	}
	return str, true, nil
}

func validateAlipayMiniAppData(data map[string]any, r4Compat bool) error {
	if stringValue(data["app_data"]) == "" {
		return businessValidationError{code: "LS200009", msg: "pre_order_type=2 requires app_data"}
	}
	if r4Compat {
		return nil
	}
	rawAppData, ok := data["app_data"].(string)
	if !ok || strings.TrimSpace(rawAppData) == "" {
		return businessValidationError{code: "LS200009", msg: "app_data must be a JSON object string"}
	}
	if utf8.RuneCountInString(rawAppData) > 2000 {
		return businessValidationError{code: "LS200009", msg: "app_data exceeds maximum length 2000"}
	}
	appData, err := parseJSONStringObject(rawAppData)
	if err != nil {
		return businessValidationError{code: "LS200009", msg: "app_data must be a JSON object string"}
	}
	if err := requireNonEmptyStringSubfield(appData, "app_schema", "app_data.app_schema"); err != nil {
		return businessValidationError{code: "LS200009", msg: err.Error()}
	}
	appSchema := appData["app_schema"].(string)
	if !utf8.ValidString(appSchema) || hasASCIIControlChars(appSchema) {
		return businessValidationError{code: "LS200009", msg: "app_data.app_schema contains invalid characters"}
	}
	if utf8.RuneCountInString(appSchema) > 100 {
		return businessValidationError{code: "LS200009", msg: "app_data.app_schema exceeds maximum length 100"}
	}
	if _, _, err := validateOptionalBoundedStringSubfield(appData, "appid", "app_data.appid", 32); err != nil {
		return businessValidationError{code: "LS200009", msg: err.Error()}
	}
	if _, _, err := validateOptionalBoundedStringSubfield(appData, "private_info", "app_data.private_info", 255); err != nil {
		return businessValidationError{code: "LS200009", msg: err.Error()}
	}
	return nil
}

func validateDouyinH5Info(h5Info map[string]any, requireType bool) error {
	rawType, exists := h5Info["type"]
	if !exists || rawType == nil {
		if requireType {
			return businessValidationError{code: "LS200009", msg: "dy_data.h5_info.type is required for busi_scene=H5 (Ios, Android, or Wap)"}
		}
	} else {
		typeStr, ok := rawType.(string)
		if !ok {
			return businessValidationError{code: "LS200009", msg: "dy_data.h5_info.type must be a string (Ios, Android, or Wap)"}
		}
		if requireType || typeStr != "" {
			switch typeStr {
			case "Ios", "Android", "Wap":
			default:
				return businessValidationError{code: "LS200009", msg: "dy_data.h5_info.type must be Ios, Android, or Wap"}
			}
		}
	}
	for _, opt := range []struct {
		key    string
		maxLen int
	}{
		{"app_name", 64},
		{"app_url", 128},
		{"bundle_id", 128},
		{"package_name", 128},
	} {
		if _, _, err := validateOptionalBoundedStringSubfield(h5Info, opt.key, "dy_data.h5_info."+opt.key, opt.maxLen); err != nil {
			return businessValidationError{code: "LS200009", msg: err.Error()}
		}
	}
	return nil
}

func parseAndValidateDouyinData(data map[string]any, r4Compat bool) (hostingDouyinMeta, error) {
	if r4Compat {
		if stringValue(data["dy_data"]) == "" {
			return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "pre_order_type=4 requires dy_data"}
		}
		return hostingDouyinMeta{}, nil
	}
	rawDy, hasDy := data["dy_data"]
	if !hasDy || rawDy == nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "pre_order_type=4 requires dy_data"}
	}
	dyStr, ok := rawDy.(string)
	if !ok {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data must be a JSON object string"}
	}
	if strings.TrimSpace(dyStr) == "" {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "pre_order_type=4 requires dy_data"}
	}
	if utf8.RuneCountInString(dyStr) > 2048 {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data exceeds maximum length 2048"}
	}
	dyObj, err := parseJSONStringObject(dyStr)
	if err != nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data must be a JSON object string"}
	}
	if err := requireNonEmptyStringSubfield(dyObj, "sub_appid", "dy_data.sub_appid"); err != nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: err.Error()}
	}
	subAppID := dyObj["sub_appid"].(string)
	if !utf8.ValidString(subAppID) || hasASCIIControlChars(subAppID) {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.sub_appid contains invalid characters"}
	}
	if utf8.RuneCountInString(subAppID) > 32 {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.sub_appid exceeds maximum length 32"}
	}
	if err := requireNonEmptyStringSubfield(dyObj, "busi_scene", "dy_data.busi_scene"); err != nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: err.Error()}
	}
	busiScene := dyObj["busi_scene"].(string)
	if busiScene != "APP" && busiScene != "H5" {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.busi_scene must be APP or H5"}
	}
	if couponStr, present, err := validateOptionalBoundedStringSubfield(dyObj, "coupon_info", "dy_data.coupon_info", 1024); err != nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: err.Error()}
	} else if present && couponStr != "" {
		if _, err := parseJSONStringObject(couponStr); err != nil {
			return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.coupon_info must be a JSON object string"}
		}
	}
	rawSceneInfo, hasSceneInfo := dyObj["scene_info"]
	if !hasSceneInfo || rawSceneInfo == nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.scene_info is required"}
	}
	sceneInfo, ok := rawSceneInfo.(map[string]any)
	if !ok {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.scene_info must be a JSON object"}
	}
	if err := requireNonEmptyStringSubfield(sceneInfo, "payer_client_ip", "dy_data.scene_info.payer_client_ip"); err != nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: err.Error()}
	}
	payerIP := sceneInfo["payer_client_ip"].(string)
	if payerIP != strings.TrimSpace(payerIP) || len(payerIP) > 45 || net.ParseIP(payerIP) == nil {
		return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.scene_info.payer_client_ip must be a valid IPv4 or IPv6 address"}
	}
	rawH5Info, hasH5Info := dyObj["h5_info"]
	if busiScene == "H5" {
		if !hasH5Info || rawH5Info == nil {
			return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.h5_info is required when dy_data.busi_scene is H5"}
		}
		h5Info, ok := rawH5Info.(map[string]any)
		if !ok {
			return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.h5_info must be a JSON object"}
		}
		if err := validateDouyinH5Info(h5Info, true); err != nil {
			return hostingDouyinMeta{}, err
		}
	} else if hasH5Info && rawH5Info != nil {
		h5Info, ok := rawH5Info.(map[string]any)
		if !ok {
			return hostingDouyinMeta{}, businessValidationError{code: "LS200009", msg: "dy_data.h5_info must be a JSON object"}
		}
		if err := validateDouyinH5Info(h5Info, false); err != nil {
			return hostingDouyinMeta{}, err
		}
	}
	return hostingDouyinMeta{
		BusiScene: busiScene,
		SubAppID:  subAppID,
	}, nil
}

func extractHostingChannelMeta(parsed map[string]map[string]any, data map[string]any) hostingChannelMeta {
	meta := hostingChannelMeta{}
	wxObj := parsed["wx_data"]
	if wxObj == nil && stringValue(data["wx_data"]) != "" {
		wxObj, _ = parseJSONStringObject(stringValue(data["wx_data"]))
	}
	if wxObj != nil || stringValue(data["wx_data"]) != "" {
		meta.HasWxData = true
		if wxObj != nil {
			meta.WxSubAppID = stringIfPresent(wxObj["sub_appid"])
			meta.WxSubOpenID = stringIfPresent(wxObj["sub_openid"])
			meta.WxAttach = stringIfPresent(wxObj["attach"])
		}
	}
	dyObj := parsed["dy_data"]
	if dyObj == nil && stringValue(data["dy_data"]) != "" {
		dyObj, _ = parseJSONStringObject(stringValue(data["dy_data"]))
	}
	if dyObj != nil || stringValue(data["dy_data"]) != "" {
		meta.HasDyData = true
		if dyObj != nil {
			meta.SubAppID = stringIfPresent(dyObj["sub_appid"])
			meta.BusiScene = stringIfPresent(dyObj["busi_scene"])
		}
	}
	return meta
}

func hostingSyntheticOpenID(channel string, payment Payment) string {
	orderID := firstNonEmpty(payment.PreOrderID, payment.HFSeqID, payment.ReqSeqID)
	return "openid-" + channel + "-" + shortHash("host-"+channel+"-openid|"+payment.HuifuID+"|"+orderID)
}

func isHostingWechatSelected(payment Payment) bool {
	preOrderType := strings.TrimSpace(payment.PreOrderType)
	if preOrderType == "3" {
		return true
	}
	if preOrderType == "1" {
		return strings.HasPrefix(strings.ToUpper(hostingQueryPayType(payment)), "T_")
	}
	return false
}

func isHostingDouyinSelected(payment Payment) bool {
	preOrderType := strings.TrimSpace(payment.PreOrderType)
	if preOrderType == "4" {
		return true
	}
	if preOrderType == "1" {
		return strings.HasPrefix(strings.ToUpper(hostingQueryPayType(payment)), "Y_")
	}
	return false
}

func hostingWechatCashFee(payment Payment) string {
	if payment.State != "S" {
		return "0.00"
	}
	if isDeclaredSplitpayPayment(&payment) && !strings.EqualFold(strings.TrimSpace(payment.MergePayFlag), "Y") {
		children := payment.SplitChildren
		if len(children) == 0 {
			children = buildHostingSplitChildren(payment)
		}
		var wxFen int64
		for _, child := range children {
			if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(child.PayType)), "T_") {
				wxFen += childTotalFenLocked(&child)
			}
		}
		return formatFen(wxFen)
	}
	return firstNonEmpty(payment.TransAmt, "0.00")
}

func hostingWechatResponseObject(payment Payment, meta hostingChannelMeta) map[string]any {
	cashFee := hostingWechatCashFee(payment)
	out := map[string]any{
		"openid":     hostingSyntheticOpenID("wx", payment),
		"bank_type":  "OTHERS",
		"cash_fee":   cashFee,
		"coupon_fee": "0.00",
	}
	if meta.WxSubAppID != "" {
		out["sub_appid"] = meta.WxSubAppID
	}
	if meta.WxSubOpenID != "" {
		out["sub_openid"] = meta.WxSubOpenID
	}
	if meta.WxAttach != "" {
		out["attach"] = meta.WxAttach
	}
	return out
}

func hostingDouyinResponseObject(payment Payment, meta hostingChannelMeta) map[string]any {
	out := map[string]any{
		"openid":    hostingSyntheticOpenID("dy", payment),
		"bank_type": "OTHERS",
	}
	subAppID := firstNonEmpty(meta.SubAppID, payment.DouyinSubAppID)
	if subAppID != "" {
		out["sub_appid"] = subAppID
	}
	return out
}

func populateHostingChannelResponses(payment *Payment, meta hostingChannelMeta, r4Compat bool) {
	if payment == nil || r4Compat {
		return
	}
	if payment.ChannelResponse == nil {
		payment.ChannelResponse = map[string]any{}
	}
	preOrderType := strings.TrimSpace(payment.PreOrderType)
	switch preOrderType {
	case "1":
		if isHostingWechatSelected(*payment) {
			payment.ChannelResponse["wx_response"] = compactJSONString(hostingWechatResponseObject(*payment, meta))
		}
		if isHostingDouyinSelected(*payment) {
			payment.ChannelResponse["dy_response"] = compactJSONString(hostingDouyinResponseObject(*payment, meta))
		}
	case "3":
		if miniRaw := stringValue(payment.ChannelResponse["miniapp_data"]); miniRaw != "" {
			if miniObj, err := parseJSONStringObject(miniRaw); err == nil {
				needScheme := strings.ToUpper(strings.TrimSpace(stringValue(miniObj["need_scheme"])))
				if needScheme != "N" {
					miniObj["scheme_code"] = hostingWechatSchemeCode(*payment)
					payment.ChannelResponse["miniapp_data"] = compactJSONString(miniObj)
				}
			}
		}
		payment.ChannelResponse["wx_response"] = compactJSONString(hostingWechatResponseObject(*payment, meta))
	case "4":
		payment.ChannelResponse["dy_response"] = compactJSONString(hostingDouyinResponseObject(*payment, meta))
	}
}

func hostingBusinessFields(data map[string]any, r4Compat bool) (string, map[string]any, hostingChannelMeta, error) {
	preOrderType := strings.TrimSpace(stringValue(data["pre_order_type"]))
	parsed, err := parseAndValidateHostingContainers(data, preOrderType, r4Compat)
	if err != nil {
		return "", nil, hostingChannelMeta{}, err
	}
	return hostingBusinessFieldsWithContainers(data, parsed, r4Compat)
}

func hostingBusinessFieldsWithContainers(data map[string]any, parsed map[string]map[string]any, r4Compat bool) (string, map[string]any, hostingChannelMeta, error) {
	preOrderType := strings.TrimSpace(stringValue(data["pre_order_type"]))
	if err := validateHostingRoutingFields(data, preOrderType, r4Compat); err != nil {
		return "", nil, hostingChannelMeta{}, err
	}
	channelResponse := map[string]any{}
	for _, field := range []string{"wx_data", "alipay_data", "unionpay_data", "dy_data", "terminal_device_data", "largeamt_data", "app_data", "miniapp_data", "acct_split_bunch"} {
		if parsed != nil {
			if _, ok := parsed[field]; ok {
				continue
			}
		}
		if stringValue(data[field]) == "" {
			continue
		}
		if _, err := parseJSONStringObject(stringValue(data[field])); err != nil {
			return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: field + " must be a JSON object string"}
		}
	}
	addHostingPreorderEchoFields(channelResponse, data, r4Compat)
	chanMeta := extractHostingChannelMeta(parsed, data)
	if !r4Compat && (preOrderType == "1" || preOrderType == "2") {
		aliData := parsed["alipay_data"]
		if aliData == nil && stringValue(data["alipay_data"]) != "" {
			aliData, _ = parseJSONStringObject(stringValue(data["alipay_data"]))
		}
		if aliData != nil {
			isPartial, err := isPartialInstallmentFlag(aliData, "fq_mer_discount_flag")
			if err != nil {
				return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "alipay_data." + err.Error()}
			}
			if isPartial {
				if err := validateAliBusinessParamsString(aliData, "alipay_data", 512); err != nil {
					return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: err.Error()}
				}
			}
		}
	}
	switch preOrderType {
	case "1":
		if stringValue(data["wx_data"]) != "" {
			channelResponse["wx_response"] = compactJSONString(hostingChannelPayload("wx"))
		}
		if stringValue(data["alipay_data"]) != "" {
			channelResponse["alipay_response"] = compactJSONString(hostingChannelPayload("alipay"))
		}
		if stringValue(data["unionpay_data"]) != "" {
			channelResponse["unionpay_response"] = compactJSONString(hostingChannelPayload("unionpay"))
		}
		if stringValue(data["dy_data"]) != "" {
			channelResponse["dy_response"] = compactJSONString(hostingChannelPayload("dy"))
		}
		if stringValue(data["largeamt_data"]) != "" {
			channelResponse["largeamt_response"] = compactJSONString(hostingChannelPayload("largeamt"))
		}
		if stringValue(data["terminal_device_data"]) != "" {
			channelResponse["terminal_device_response"] = compactJSONString(hostingChannelPayload("terminal_device"))
		}
		return hostingVariant(preOrderType, data), channelResponse, chanMeta, nil
	case "2":
		if err := validateAlipayMiniAppData(data, r4Compat); err != nil {
			return "", nil, hostingChannelMeta{}, err
		}
		channelResponse["alipay_response"] = compactJSONString(hostingChannelPayload("alipay"))
		return "hosting.alipay-mini", channelResponse, chanMeta, nil
	case "3":
		if stringValue(data["miniapp_data"]) == "" {
			return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "pre_order_type=3 requires miniapp_data"}
		}
		if !r4Compat {
			miniappData := parsed["miniapp_data"]
			if miniappData == nil {
				var err error
				miniappData, err = parseJSONStringObject(stringValue(data["miniapp_data"]))
				if err != nil {
					return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "miniapp_data must be a JSON object string"}
				}
			}
			rawNeedScheme, exists := miniappData["need_scheme"]
			if !exists || rawNeedScheme == nil {
				return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "miniapp_data.need_scheme is required (Y or N)"}
			}
			needSchemeStr, ok := rawNeedScheme.(string)
			if !ok {
				return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "miniapp_data.need_scheme must be a string (Y or N)"}
			}
			if needSchemeStr != "Y" && needSchemeStr != "N" {
				return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "miniapp_data.need_scheme must be Y or N"}
			}
			if isDeclaredWechatSplitpayRequest(data) {
				splitData := parsed["split_pay_data"]
				if splitData == nil && stringValue(data["split_pay_data"]) != "" {
					splitData, _ = parseJSONStringObject(stringValue(data["split_pay_data"]))
				}
				if splitData != nil {
					isPartial, err := isPartialInstallmentFlag(splitData, "fq_mer_discount_flag")
					if err != nil {
						return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "split_pay_data." + err.Error()}
					}
					if isPartial {
						if err := validateWechatSplitAliBusinessParams(splitData); err != nil {
							return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: err.Error()}
						}
					}
				}
			}
		}
		channelResponse["miniapp_data"] = compactJSONString(hostingMiniappPayload(data, r4Compat))
		channelResponse["wx_response"] = compactJSONString(hostingChannelPayload("wx"))
		return "hosting.wechat-mini", channelResponse, chanMeta, nil
	case "4":
		dyMeta, err := parseAndValidateDouyinData(data, r4Compat)
		if err != nil {
			return "", nil, hostingChannelMeta{}, err
		}
		chanMeta.BusiScene = dyMeta.BusiScene
		chanMeta.SubAppID = dyMeta.SubAppID
		chanMeta.HasDyData = true
		channelResponse["dy_response"] = compactJSONString(hostingChannelPayload("dy"))
		return "hosting.douyin-direct", channelResponse, chanMeta, nil
	default:
		return "", nil, hostingChannelMeta{}, businessValidationError{code: "LS200009", msg: "unsupported pre_order_type " + preOrderType}
	}
}

var strictTwoDecimalAmountPattern = regexp.MustCompile(`^\d+\.\d{2}$`)

func parseStrictTwoDecimalPositiveAmountFen(raw string) (int64, error) {
	if !strictTwoDecimalAmountPattern.MatchString(raw) {
		return 0, fmt.Errorf("amount must be a decimal string with exactly 2 decimal places")
	}
	return parseAmountFen(raw)
}

func validateOptionalStringSubfield(obj map[string]any, key, fullPath string) (string, bool, error) {
	raw, exists := obj[key]
	if !exists || raw == nil {
		return "", false, nil
	}
	str, ok := raw.(string)
	if !ok {
		return "", false, fmt.Errorf("%s must be a string", fullPath)
	}
	return str, true, nil
}

func requireNonEmptyStringSubfield(obj map[string]any, key, fullPath string) error {
	raw, exists := obj[key]
	if !exists || raw == nil {
		return fmt.Errorf("%s is required", fullPath)
	}
	str, ok := raw.(string)
	if !ok {
		return fmt.Errorf("%s must be a string", fullPath)
	}
	if strings.TrimSpace(str) == "" {
		return fmt.Errorf("%s is required", fullPath)
	}
	return nil
}

func parseStrictJSONString(field string, value any) (any, bool, error) {
	if value == nil {
		return nil, false, nil
	}
	raw, ok := value.(string)
	if !ok {
		return nil, false, fmt.Errorf("%s must be a JSON string", field)
	}
	if raw == "" {
		return nil, false, nil
	}
	var out any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, false, fmt.Errorf("%s must be a valid JSON string", field)
	}
	return out, true, nil
}

func topLevelTxMetadata(data map[string]any, r4Compat bool) (map[string]any, error) {
	out := map[string]any{}
	for _, field := range []string{"acct_split_bunch", "terminal_device_data", "combinedpay_data", "combinedpay_data_fee_info", "trans_fee_allowance_info"} {
		value, ok := data[field]
		if !ok || value == nil {
			continue
		}
		var parsed any
		var err error
		if !r4Compat && (field == "terminal_device_data" || field == "combinedpay_data" || field == "combinedpay_data_fee_info" || field == "trans_fee_allowance_info") {
			var present bool
			parsed, present, err = parseStrictJSONString(field, value)
			if err != nil {
				return nil, err
			}
			if !present {
				continue
			}
		} else {
			if stringValue(value) == "" {
				continue
			}
			parsed, err = parseJSONValue(value)
			if err != nil {
				return nil, fmt.Errorf("%s must be a JSON value string", field)
			}
		}
		if field == "combinedpay_data" {
			items, ok := parsed.([]any)
			if !ok {
				return nil, fmt.Errorf("%s must be a JSON array string", field)
			}
			for i, item := range items {
				obj, ok := item.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("%s[%d] must be a JSON object", field, i)
				}
				if !r4Compat {
					for _, strKey := range []string{"huifu_id", "user_type", "acct_id"} {
						if _, _, err := validateOptionalStringSubfield(obj, strKey, fmt.Sprintf("%s[%d].%s", field, i, strKey)); err != nil {
							return nil, err
						}
					}
					if amtStr, present, err := validateOptionalStringSubfield(obj, "amount", fmt.Sprintf("%s[%d].amount", field, i)); err != nil {
						return nil, err
					} else if present && amtStr != "" {
						if _, err := parseStrictTwoDecimalPositiveAmountFen(amtStr); err != nil {
							return nil, fmt.Errorf("%s[%d].amount invalid: %v", field, i, err)
						}
					}
				} else if rawAmt, exists := obj["amount"]; exists && rawAmt != nil {
					amtStr, ok := rawAmt.(string)
					if !ok {
						return nil, fmt.Errorf("%s[%d].amount must be a string", field, i)
					}
					if strings.TrimSpace(amtStr) != "" {
						if _, err := parseAmountFen(amtStr); err != nil {
							return nil, fmt.Errorf("%s[%d].amount invalid: %v", field, i, err)
						}
					}
				}
			}
		} else {
			obj, ok := parsed.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("%s must be a JSON object string", field)
			}
			if !r4Compat && field == "combinedpay_data_fee_info" {
				for _, strKey := range []string{"huifu_id", "acct_id"} {
					if _, _, err := validateOptionalStringSubfield(obj, strKey, fmt.Sprintf("%s.%s", field, strKey)); err != nil {
						return nil, err
					}
				}
			}
			if field == "trans_fee_allowance_info" {
				if amtStr, present, err := validateOptionalStringSubfield(obj, "allowance_fee_amt", fmt.Sprintf("%s.allowance_fee_amt", field)); err != nil {
					return nil, err
				} else if present && amtStr != "" {
					if !r4Compat {
						if _, err := parseAmountFen(amtStr); err != nil {
							return nil, fmt.Errorf("%s.allowance_fee_amt invalid: %v", field, err)
						}
					} else if strings.TrimSpace(amtStr) != "" {
						if _, err := parseNonNegativeAmountFen(amtStr); err != nil {
							return nil, fmt.Errorf("%s.allowance_fee_amt invalid: %v", field, err)
						}
					}
				}
			}
		}
		out[field] = parsed
	}
	return out, nil
}

func parseJSONValue(value any) (any, error) {
	raw, ok := value.(string)
	if !ok {
		return value, nil
	}
	var out any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func aggregationVariant(tradeType string) string {
	switch {
	case strings.HasPrefix(tradeType, "T_"):
		return "aggregation.wechat"
	case strings.HasPrefix(tradeType, "A_"):
		return "aggregation.alipay"
	case strings.HasPrefix(tradeType, "U_"):
		return "aggregation.unionpay"
	default:
		return "aggregation.generic"
	}
}

func hostingVariant(preOrderType string, data map[string]any) string {
	if preOrderType == "1" && isHostingMultiPay(data) {
		return "hosting.h5pc.multi-pay"
	}
	switch {
	case stringValue(data["wx_data"]) != "":
		return "hosting.h5pc.wechat"
	case stringValue(data["alipay_data"]) != "":
		return "hosting.h5pc.alipay"
	case stringValue(data["unionpay_data"]) != "":
		return "hosting.h5pc.unionpay"
	case stringValue(data["dy_data"]) != "":
		return "hosting.h5pc.douyin"
	case stringValue(data["largeamt_data"]) != "":
		return "hosting.h5pc.largeamt"
	case stringValue(data["terminal_device_data"]) != "":
		return "hosting.h5pc.terminal"
	default:
		return "hosting.h5pc"
	}
}

var hostingH5SingleTransTypes = map[string]struct{}{
	"T_JSAPI":        {},
	"A_JSAPI":        {},
	"A_NATIVE":       {},
	"U_NATIVE":       {},
	"U_JSAPI":        {},
	"ONLINE_PAY_B2B": {},
	"ONLINE_PAY_B2C": {},
	"QUICK_PAY":      {},
	"LARGE_PAY":      {},
	"Y_H5":           {},
}

func isHostingTransTypeAllowedForRequestType(transType, requestType string) bool {
	if _, ok := hostingH5SingleTransTypes[transType]; !ok {
		return false
	}
	switch requestType {
	case "M":
		return transType != "ONLINE_PAY_B2B" && transType != "ONLINE_PAY_B2C"
	case "P":
		return transType != "Y_H5"
	default:
		return false
	}
}

func validateExplicitHostingRequestType(raw any) (string, error) {
	if raw == nil {
		return "", businessValidationError{code: "LS200009", msg: `hosting_data.request_type must be "M" or "P"`}
	}
	str, ok := raw.(string)
	if !ok {
		return "", businessValidationError{code: "LS200009", msg: `hosting_data.request_type must be a string ("M" or "P")`}
	}
	if str != "M" && str != "P" {
		return "", businessValidationError{code: "LS200009", msg: `hosting_data.request_type must be "M" or "P"`}
	}
	return str, nil
}

func parseHostingTransTypesForSceneWire(data map[string]any, hostingData map[string]any) ([]string, string, error) {
	var rawReqType any
	var hasReqType bool
	if hostingData != nil {
		rawReqType, hasReqType = hostingData["request_type"]
	}
	raw, exists := data["trans_type"]
	if !exists {
		if hasReqType {
			if _, err := validateExplicitHostingRequestType(rawReqType); err != nil {
				return nil, "", err
			}
		}
		return nil, "", nil
	}
	if raw == nil {
		return nil, "", businessValidationError{code: "LS200009", msg: "trans_type must be a non-empty string when provided"}
	}
	str, ok := raw.(string)
	if !ok {
		return nil, "", businessValidationError{code: "LS200009", msg: "trans_type must be a string"}
	}
	if !utf8.ValidString(str) || hasASCIIControlChars(str) {
		return nil, "", businessValidationError{code: "LS200009", msg: "trans_type contains invalid characters"}
	}
	if utf8.RuneCountInString(str) > 256 {
		return nil, "", businessValidationError{code: "LS200009", msg: "trans_type exceeds maximum length 256"}
	}
	trimmed := strings.TrimSpace(str)
	if trimmed == "" {
		return nil, "", businessValidationError{code: "LS200009", msg: "trans_type must not be blank when provided"}
	}
	if !hasReqType {
		return nil, "", businessValidationError{code: "LS000002", msg: "missing hosting_data: request_type"}
	}
	reqType, err := validateExplicitHostingRequestType(rawReqType)
	if err != nil {
		return nil, "", err
	}
	parts := strings.Split(trimmed, ",")
	hasToken := false
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			hasToken = true
			break
		}
	}
	if !hasToken {
		return nil, "", businessValidationError{code: "LS200009", msg: "trans_type has no valid payment type"}
	}
	allowed, selected := parseHostingTransTypesForScene(trimmed, reqType)
	if len(allowed) == 0 || selected == "" {
		return nil, "", businessValidationError{code: "LS200009", msg: fmt.Sprintf("trans_type has no applicable payment type for request_type=%s", reqType)}
	}
	return allowed, selected, nil
}

func parseHostingTransTypesForScene(raw, requestType string) ([]string, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, ""
	}
	parts := strings.Split(trimmed, ",")
	seen := map[string]struct{}{}
	applicable := make([]string, 0, len(parts))
	for _, part := range parts {
		tok := strings.ToUpper(strings.TrimSpace(part))
		if tok == "" {
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		if !isHostingTransTypeAllowedForRequestType(tok, requestType) {
			continue
		}
		seen[tok] = struct{}{}
		applicable = append(applicable, tok)
	}
	if len(applicable) == 0 {
		return nil, ""
	}
	return applicable, applicable[0]
}

func isASCIIAlnum(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')) {
			return false
		}
	}
	return true
}

func hostingWechatSchemeCode(payment Payment) string {
	const prefix = "weixin://dl/business/?t="
	if payment.PreOrderID != "" && len(payment.PreOrderID) <= 40 && isASCIIAlnum(payment.PreOrderID) {
		return prefix + payment.PreOrderID
	}
	return prefix + "ls" + shortHash("host-wx-scheme|"+payment.PreOrderID+"|"+payment.HuifuID+"|"+payment.ReqDate+"|"+payment.ReqSeqID)
}

func parseHostingSingleTransType(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	parts := strings.Split(trimmed, ",")
	tokens := make([]string, 0, len(parts))
	for _, part := range parts {
		tok := strings.ToUpper(strings.TrimSpace(part))
		if tok != "" {
			tokens = append(tokens, tok)
		}
	}
	if len(tokens) != 1 {
		return ""
	}
	if _, ok := hostingH5SingleTransTypes[tokens[0]]; ok {
		return tokens[0]
	}
	return ""
}

func hostingMiniappPayload(data map[string]any, r4Compat bool) map[string]any {
	miniappData, _ := parseJSONStringObject(stringValue(data["miniapp_data"]))
	if miniappData == nil {
		miniappData = map[string]any{}
	}
	if _, ok := miniappData["need_scheme"]; !ok && r4Compat {
		miniappData["need_scheme"] = "Y"
	}
	needScheme := strings.ToUpper(strings.TrimSpace(stringValue(miniappData["need_scheme"])))
	if _, ok := miniappData["seq_id"]; !ok && (r4Compat || needScheme != "N") {
		miniappData["seq_id"] = "APP_LOCAL_SANDBOX"
	}
	miniappData["appid"] = "wx-local-sandbox"
	miniappData["gh_id"] = "gh_local_sandbox"
	miniappData["path"] = "pages/cashier/cashier"
	if !r4Compat && needScheme == "N" {
		miniappData["scheme_code"] = ""
	} else {
		miniappData["scheme_code"] = "weixin://dl/business/?t=localSandbox"
	}
	return miniappData
}

func addHostingPreorderEchoFields(out map[string]any, data map[string]any, r4Compat bool) {
	if hostingData, err := parseJSONStringObject(stringValue(data["hosting_data"])); err == nil && len(hostingData) > 0 {
		out["hosting_data"] = compactJSONString(hostingData)
	}
	if appData, err := parseJSONStringObject(stringValue(data["app_data"])); err == nil && len(appData) > 0 {
		out["app_data"] = compactJSONString(appData)
	}
	if r4Compat || !isDeclaredWechatSplitpayRequest(data) {
		if acctSplit, err := parseJSONStringObject(stringValue(data["acct_split_bunch"])); err == nil && len(acctSplit) > 0 {
			out["acct_split_bunch"] = compactJSONString(acctSplit)
		}
	}
	for _, field := range []string{"usage_type", "time_expire"} {
		if value := stringValue(data[field]); value != "" {
			out[field] = value
		}
	}
}

func isHostingMultiPay(data map[string]any) bool {
	if strings.EqualFold(strings.TrimSpace(stringValue(data["multi_pay_way_flag"])), "Y") {
		return true
	}
	count := 0
	for _, field := range []string{"wx_data", "alipay_data", "unionpay_data", "dy_data", "largeamt_data", "terminal_device_data"} {
		if stringValue(data[field]) != "" {
			count++
		}
	}
	return count > 1
}

func isAggregationMicropay(tradeType string) bool {
	return tradeType == "T_MICROPAY" || tradeType == "A_MICROPAY" || tradeType == "U_MICROPAY"
}

func aggregationChannelResponseKey(tradeType string) string {
	switch {
	case strings.HasPrefix(tradeType, "T_"):
		return "wx_response"
	case strings.HasPrefix(tradeType, "A_"):
		return "alipay_response"
	case strings.HasPrefix(tradeType, "U_"):
		return "unionpay_response"
	default:
		return ""
	}
}

func aggregationChannelPayload(tradeType string) map[string]any {
	return aggregationChannelPayloadWithParty(tradeType, "PARTY-UP-MICROPAY-LOCAL")
}

func aggregationChannelPayloadWithParty(tradeType, partyOrderID string) map[string]any {
	if tradeType == "U_MICROPAY" {
		return map[string]any{
			"trade_type":        tradeType,
			"channel":           aggregationVariant(tradeType),
			"fund_channel":      "UNIONPAY",
			"pay_channel_type":  "U",
			"resp_code":         "00",
			"resp_msg":          "成功[0000000]",
			"party_order_id":    firstNonEmpty(partyOrderID, "PARTY-UP-MICROPAY-LOCAL"),
			"atu_sub_mer_id":    "UP-MER-LOCAL",
			"channel_status":    "P",
			"channel_synthetic": true,
		}
	}
	return map[string]any{
		"trade_type":   tradeType,
		"channel":      aggregationVariant(tradeType),
		"fund_channel": "LOCAL_SANDBOX",
		"synthetic":    true,
	}
}

func hostingChannelPayload(kind string) map[string]any {
	return map[string]any{
		"channel":   kind,
		"synthetic": true,
		"sandbox":   "local",
	}
}

func compactJSONString(value any) string {
	b, _ := json.Marshal(value)
	return string(b)
}

func aggregationCreateResp(tradeType string) (string, string) {
	if isWeChatMicropay(tradeType) {
		return "00000000", "交易成功"
	}
	if isWeChatInvokePay(tradeType) || isAlipayInvokePay(tradeType) || isUnionPayInvokePay(tradeType) || isAlipayNativePay(tradeType) || isUnionPayNativePay(tradeType) || isUnionPayMicropay(tradeType) {
		return "00000100", "下单成功"
	}
	return "00000000", "受理成功"
}

func aggregationInitialState(tradeType string) string {
	if isWeChatMicropay(tradeType) {
		return "S"
	}
	return "P"
}

func isWeChatInvokePay(tradeType string) bool {
	return tradeType == "T_JSAPI" || tradeType == "T_MINIAPP" || tradeType == "T_APP"
}

func isWeChatMicropay(tradeType string) bool {
	return tradeType == "T_MICROPAY"
}

func isAlipayNativePay(tradeType string) bool {
	return tradeType == "A_NATIVE"
}

func isAlipayInvokePay(tradeType string) bool {
	return tradeType == "A_JSAPI"
}

func isUnionPayInvokePay(tradeType string) bool {
	return tradeType == "U_JSAPI"
}

func isUnionPayNativePay(tradeType string) bool {
	return tradeType == "U_NATIVE"
}

func isUnionPayMicropay(tradeType string) bool {
	return strings.ToUpper(strings.TrimSpace(tradeType)) == "U_MICROPAY"
}

func isAlipayMicropay(tradeType string) bool {
	return strings.ToUpper(strings.TrimSpace(tradeType)) == "A_MICROPAY"
}

var coordDecimalPattern = regexp.MustCompile(`^[+-]?\d+(?:\.\d+)?$`)

func stringIfPresent(value any) string {
	str, ok := value.(string)
	if !ok {
		return ""
	}
	return str
}

func normalizeCoordComponent(raw string, maxAbs float64) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || !coordDecimalPattern.MatchString(trimmed) {
		return "", false
	}
	val, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || math.Abs(val) > maxAbs {
		return "", false
	}
	if !strings.HasPrefix(trimmed, "+") && !strings.HasPrefix(trimmed, "-") {
		trimmed = "+" + trimmed
	}
	return trimmed, true
}

func normalizeTerminalLocation(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var parts []string
	if strings.Contains(trimmed, "/") {
		parts = strings.Split(trimmed, "/")
	} else if strings.Contains(trimmed, ",") {
		parts = strings.Split(trimmed, ",")
	}
	if len(parts) != 2 {
		return ""
	}
	lat, okLat := normalizeCoordComponent(parts[0], 90)
	lon, okLon := normalizeCoordComponent(parts[1], 180)
	if !okLat || !okLon {
		return ""
	}
	return lat + "/" + lon
}

// projectedTerminalLocationObject maps request-side terminal_device_data fingerprints
// into the documented response location object {terminal_ip, terminal_location}.
func projectedTerminalLocationObject(raw any) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	terminalIP := firstNonEmpty(
		strings.TrimSpace(stringIfPresent(m["device_ip"])),
		strings.TrimSpace(stringIfPresent(m["mer_device_ip"])),
		strings.TrimSpace(stringIfPresent(m["terminal_ip"])),
	)
	terminalLocation := firstNonEmpty(
		normalizeTerminalLocation(stringIfPresent(m["location"])),
		normalizeTerminalLocation(stringIfPresent(m["device_gps"])),
		normalizeTerminalLocation(stringIfPresent(m["terminal_location"])),
	)
	out := map[string]any{}
	if terminalIP != "" {
		out["terminal_ip"] = terminalIP
	}
	if terminalLocation != "" {
		out["terminal_location"] = terminalLocation
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

type txMetadataStage int

const (
	txMetadataStageCreate txMetadataStage = iota
	txMetadataStageQuery
)

// localSandboxAggFeeRateBps aligns all local aggregation fee projections with queryPaymentFee ("AMT*0.0021").
// Integer-fen truncation is used throughout (matching existing queryFeeAmount) without mutating stored Payment.TxMetadata.
const localSandboxAggFeeRateBps int64 = 21

func paymentTransAmtFen(payment Payment) int64 {
	if payment.TransAmtFen > 0 {
		return payment.TransAmtFen
	}
	if parsed, err := parseAmountFen(payment.TransAmt); err == nil {
		return parsed
	}
	return 0
}

func queryFeeFenFromFen(amountFen int64) int64 {
	if amountFen <= 0 {
		return 0
	}
	// Overflow-safe exact floor((amountFen * 21) / 10000).
	return (amountFen/10000)*localSandboxAggFeeRateBps + ((amountFen%10000)*localSandboxAggFeeRateBps)/10000
}

func queryFeeFen(transAmt string) int64 {
	fen, err := parseAmountFen(transAmt)
	if err != nil {
		return 0
	}
	return queryFeeFenFromFen(fen)
}

func deepCopyJSONValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return deepCopyJSONMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = deepCopyJSONValue(item)
		}
		return out
	default:
		return value
	}
}

func deepCopyJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = deepCopyJSONValue(v)
	}
	return out
}

func combinedPaySubsidyPrincipalFen(payment Payment) int64 {
	raw, ok := payment.TxMetadata["combinedpay_data"]
	if !ok {
		return 0
	}
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return 0
	}
	transFen := paymentTransAmtFen(payment)
	var sum int64
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		amtStr := strings.TrimSpace(stringIfPresent(m["amount"]))
		if amtStr == "" {
			continue
		}
		fen, err := parseNonNegativeAmountFen(amtStr)
		if err != nil || fen <= 0 {
			continue
		}
		if transFen > 0 && sum >= transFen-fen {
			return transFen
		}
		sum += fen
	}
	if transFen > 0 && sum > transFen {
		return transFen
	}
	return sum
}

func combinedPayFeeFen(payment Payment) int64 {
	principalFen := combinedPaySubsidyPrincipalFen(payment)
	if principalFen <= 0 {
		return 0
	}
	feeFen := queryFeeFenFromFen(principalFen)
	totalFeeFen := queryFeeFenFromFen(paymentTransAmtFen(payment))
	if feeFen > totalFeeFen {
		feeFen = totalFeeFen
	}
	if feeFen > principalFen {
		feeFen = principalFen
	}
	return feeFen
}

type combinedPayEntityContext struct {
	acctByHuifu         map[string]map[string]struct{}
	huifuByAcct         map[string]map[string]struct{}
	userTypeByHuifu     map[string]map[string]struct{}
	combinedHuifus      map[string]struct{}
	feeInfoHuifu        string
	defaultHuifu        string
	resolvedAcctByHuifu map[string]string
}

func addSetEntry(m map[string]map[string]struct{}, key, val string) {
	if key == "" || val == "" {
		return
	}
	if m[key] == nil {
		m[key] = map[string]struct{}{}
	}
	m[key][val] = struct{}{}
}

func unambiguousSingle(set map[string]struct{}) string {
	if len(set) != 1 {
		return ""
	}
	for v := range set {
		return v
	}
	return ""
}

const (
	localSandboxDefaultAcctMin  uint64 = 2
	localSandboxDefaultAcctSpan uint64 = 99999998 // F00000002 .. F99999999 (9 chars <= 32)
)

// localSandboxDefaultAcctID returns the primary deterministic, entity-bound simulated
// account ID (F + 8 digits, length 9 <= 32) for omitted optional acct_id fields.
// The local sandbox default merchant profile (6666000100000001) prefers F00000001;
// any other huifu_id deterministically derives an F-account candidate from its own ID.
// Per-order conflict avoidance (against other entities' explicit or allocated accounts)
// is applied by buildCombinedPayEntityContext via allocateLocalSandboxAcctID.
func localSandboxDefaultAcctID(huifuID string) string {
	return localSandboxDefaultAcctIDCandidate(huifuID, 0)
}

func localSandboxDefaultAcctIDCandidate(huifuID string, attempt uint64) string {
	id := strings.TrimSpace(huifuID)
	if attempt == 0 {
		if id == "" || id == "6666000100000001" {
			return "F00000001"
		}
		sum := sha256.Sum256([]byte("huifu-local-sandbox-default-acct:" + id))
		n := binary.BigEndian.Uint64(sum[:8])%localSandboxDefaultAcctSpan + localSandboxDefaultAcctMin
		return fmt.Sprintf("F%08d", n)
	}
	if id == "" {
		id = "6666000100000001"
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("huifu-local-sandbox-default-acct:%s#%d", id, attempt)))
	n := binary.BigEndian.Uint64(sum[:8])%localSandboxDefaultAcctSpan + localSandboxDefaultAcctMin
	return fmt.Sprintf("F%08d", n)
}

func allocateLocalSandboxAcctID(huifuID string, occupied map[string]struct{}) string {
	for attempt := uint64(0); attempt < 1024; attempt++ {
		cand := localSandboxDefaultAcctIDCandidate(huifuID, attempt)
		if _, taken := occupied[cand]; !taken {
			return cand
		}
	}
	id := firstNonEmpty(strings.TrimSpace(huifuID), "6666000100000001")
	sum := sha256.Sum256([]byte("huifu-local-sandbox-default-acct-fallback:" + id))
	start := binary.BigEndian.Uint64(sum[:8]) % localSandboxDefaultAcctSpan
	for offset := uint64(0); offset < localSandboxDefaultAcctSpan; offset++ {
		n := (start+offset)%localSandboxDefaultAcctSpan + localSandboxDefaultAcctMin
		cand := fmt.Sprintf("F%08d", n)
		if _, taken := occupied[cand]; !taken {
			return cand
		}
	}
	return localSandboxDefaultAcctIDCandidate(huifuID, 0)
}

func buildCombinedPayEntityContext(payment Payment) combinedPayEntityContext {
	ctx := combinedPayEntityContext{
		acctByHuifu:         map[string]map[string]struct{}{},
		huifuByAcct:         map[string]map[string]struct{}{},
		userTypeByHuifu:     map[string]map[string]struct{}{},
		combinedHuifus:      map[string]struct{}{},
		defaultHuifu:        firstNonEmpty(strings.TrimSpace(payment.HuifuID), "6666000100000001"),
		resolvedAcctByHuifu: map[string]string{},
	}
	items, hasItems := payment.TxMetadata["combinedpay_data"].([]any)
	if hasItems {
		for _, item := range items {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			h := strings.TrimSpace(stringIfPresent(m["huifu_id"]))
			a := strings.TrimSpace(stringIfPresent(m["acct_id"]))
			ut := strings.TrimSpace(stringIfPresent(m["user_type"]))
			if h != "" {
				ctx.combinedHuifus[h] = struct{}{}
				addSetEntry(ctx.acctByHuifu, h, a)
				addSetEntry(ctx.huifuByAcct, a, h)
				addSetEntry(ctx.userTypeByHuifu, h, ut)
			}
		}
	}
	feeMap, hasFeeInfo := payment.TxMetadata["combinedpay_data_fee_info"].(map[string]any)
	if hasFeeInfo {
		h := strings.TrimSpace(stringIfPresent(feeMap["huifu_id"]))
		a := strings.TrimSpace(stringIfPresent(feeMap["acct_id"]))
		if h != "" {
			ctx.feeInfoHuifu = h
			addSetEntry(ctx.acctByHuifu, h, a)
			addSetEntry(ctx.huifuByAcct, a, h)
		}
	}

	// Unified pass over all participating entries (both combinedpay_data and combinedpay_data_fee_info):
	// resolve every entry's huifu_id first, reserve all explicit accounts, then assign fallback
	// accounts deterministically in canonical huifu_id order so auto-allocation never collides with
	// another entity's explicit or allocated account and never depends on row order, role, or map order.
	explicitAcctsByHuifu := map[string]map[string]struct{}{}
	explicitOwnersByAcct := map[string]map[string]struct{}{}
	occupiedAccts := map[string]struct{}{}
	needsFallback := map[string]struct{}{}

	recordParticipant := func(resolvedHuifu, explicitAcct, explicitUserType string) {
		addSetEntry(ctx.userTypeByHuifu, resolvedHuifu, explicitUserType)
		if explicitAcct != "" {
			addSetEntry(explicitAcctsByHuifu, resolvedHuifu, explicitAcct)
			addSetEntry(explicitOwnersByAcct, explicitAcct, resolvedHuifu)
			occupiedAccts[explicitAcct] = struct{}{}
			return
		}
		needsFallback[resolvedHuifu] = struct{}{}
	}

	if hasItems {
		for _, item := range items {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			explicitHuifu := strings.TrimSpace(stringIfPresent(m["huifu_id"]))
			explicitAcct := strings.TrimSpace(stringIfPresent(m["acct_id"]))
			explicitUserType := strings.TrimSpace(stringIfPresent(m["user_type"]))
			resolvedHuifu := ctx.resolveRowHuifuID(explicitHuifu, explicitAcct)
			recordParticipant(resolvedHuifu, explicitAcct, explicitUserType)
		}
	}
	if hasFeeInfo {
		explicitHuifu := strings.TrimSpace(stringIfPresent(feeMap["huifu_id"]))
		explicitAcct := strings.TrimSpace(stringIfPresent(feeMap["acct_id"]))
		resolvedHuifu := ctx.resolveFeeBearerHuifuID(explicitHuifu, explicitAcct)
		recordParticipant(resolvedHuifu, explicitAcct, "")
	}

	if len(needsFallback) > 0 {
		fallbackHuifus := make([]string, 0, len(needsFallback))
		for h := range needsFallback {
			fallbackHuifus = append(fallbackHuifus, h)
		}
		sort.Strings(fallbackHuifus)

		needDerived := make([]string, 0, len(fallbackHuifus))
		for _, h := range fallbackHuifus {
			if acct := unambiguousSingle(explicitAcctsByHuifu[h]); acct != "" && unambiguousSingle(explicitOwnersByAcct[acct]) == h {
				ctx.resolvedAcctByHuifu[h] = acct
				occupiedAccts[acct] = struct{}{}
				continue
			}
			needDerived = append(needDerived, h)
		}
		for _, h := range needDerived {
			acct := allocateLocalSandboxAcctID(h, occupiedAccts)
			ctx.resolvedAcctByHuifu[h] = acct
			occupiedAccts[acct] = struct{}{}
		}
	}
	return ctx
}

func (c combinedPayEntityContext) resolveRowHuifuID(explicitHuifu, explicitAcct string) string {
	if explicitHuifu != "" {
		return explicitHuifu
	}
	if explicitAcct != "" {
		if h := unambiguousSingle(c.huifuByAcct[explicitAcct]); h != "" {
			return h
		}
		return c.defaultHuifu
	}
	if onlyCombined := unambiguousSingle(c.combinedHuifus); onlyCombined != "" {
		if c.feeInfoHuifu == "" || c.feeInfoHuifu == onlyCombined {
			return onlyCombined
		}
	}
	if len(c.combinedHuifus) == 0 && c.feeInfoHuifu != "" {
		return c.feeInfoHuifu
	}
	return c.defaultHuifu
}

func (c combinedPayEntityContext) resolveFeeBearerHuifuID(explicitHuifu, explicitAcct string) string {
	if explicitHuifu != "" {
		return explicitHuifu
	}
	if explicitAcct != "" {
		if h := unambiguousSingle(c.huifuByAcct[explicitAcct]); h != "" {
			return h
		}
		return c.defaultHuifu
	}
	if onlyCombined := unambiguousSingle(c.combinedHuifus); onlyCombined != "" {
		return onlyCombined
	}
	return c.defaultHuifu
}

func (c combinedPayEntityContext) resolveAcctID(huifuID, explicitAcct string) string {
	if explicitAcct != "" {
		return explicitAcct
	}
	if acct := c.resolvedAcctByHuifu[huifuID]; acct != "" {
		return acct
	}
	if acct := unambiguousSingle(c.acctByHuifu[huifuID]); acct != "" {
		return acct
	}
	return localSandboxDefaultAcctID(huifuID)
}

func (c combinedPayEntityContext) resolveUserType(huifuID, explicitUserType string) string {
	if explicitUserType != "" {
		return explicitUserType
	}
	if ut := unambiguousSingle(c.userTypeByHuifu[huifuID]); ut != "" {
		return ut
	}
	return "agent"
}

// projectedCombinedPayData returns a fresh slice for combinedpay_data when present,
// preserving all explicit fields and filling omitted optional request fields so every
// emitted entry satisfies required Y output fields (huifu_id, user_type, acct_id, amount)
// with stable, same-entity values without mutating stored Payment.TxMetadata.
func projectedCombinedPayData(payment Payment) []any {
	return projectedCombinedPayDataWithContext(payment, buildCombinedPayEntityContext(payment))
}

func projectedCombinedPayDataWithContext(payment Payment, ctx combinedPayEntityContext) []any {
	raw, ok := payment.TxMetadata["combinedpay_data"]
	if !ok {
		return nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]any, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		row := deepCopyJSONMap(m)
		explicitHuifu := strings.TrimSpace(stringIfPresent(m["huifu_id"]))
		explicitAcct := strings.TrimSpace(stringIfPresent(m["acct_id"]))
		explicitUserType := strings.TrimSpace(stringIfPresent(m["user_type"]))
		huifuID := ctx.resolveRowHuifuID(explicitHuifu, explicitAcct)
		acctID := ctx.resolveAcctID(huifuID, explicitAcct)
		userType := ctx.resolveUserType(huifuID, explicitUserType)
		amtOut := "0.00"
		if rawAmt := strings.TrimSpace(stringIfPresent(m["amount"])); rawAmt != "" {
			if fen, err := parseNonNegativeAmountFen(rawAmt); err == nil {
				amtOut = formatFen(fen)
			}
		}
		row["huifu_id"] = huifuID
		row["user_type"] = userType
		row["acct_id"] = acctID
		row["amount"] = amtOut
		out = append(out, row)
	}
	return out
}

// projectedCombinedPayDataFeeInfo returns a fresh map for combinedpay_data_fee_info when the
// caller sent it, computing combinedpay_fee_amt from the subsidy principal and resolving
// huifu_id/acct_id strictly for the same entity (never pairing one entity's huifu_id with
// another entity's acct_id).
func projectedCombinedPayDataFeeInfo(payment Payment) map[string]any {
	return projectedCombinedPayDataFeeInfoWithContext(payment, buildCombinedPayEntityContext(payment))
}

func projectedCombinedPayDataFeeInfoWithContext(payment Payment, ctx combinedPayEntityContext) map[string]any {
	raw, ok := payment.TxMetadata["combinedpay_data_fee_info"]
	if !ok {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	explicitHuifu := strings.TrimSpace(stringIfPresent(m["huifu_id"]))
	explicitAcct := strings.TrimSpace(stringIfPresent(m["acct_id"]))
	huifuID := ctx.resolveFeeBearerHuifuID(explicitHuifu, explicitAcct)
	acctID := ctx.resolveAcctID(huifuID, explicitAcct)
	return map[string]any{
		"huifu_id":            huifuID,
		"acct_id":             acctID,
		"combinedpay_fee_amt": formatFen(combinedPayFeeFen(payment)),
	}
}

// projectedTransFeeAllowanceInfo returns a fresh map for trans_fee_allowance_info when the
// caller sent it, enforcing the documented cap (allowance <= receivable fee) in integer fen.
// includeQueryMeta controls query/async status fields (allowance_type, no_allowance_desc);
// requireNoAllowanceDesc ensures no_allowance_desc is emitted as a string even when subsidized
// (matching query Y requirement while allowing async N omission when subsidized).
func projectedTransFeeAllowanceInfo(payment Payment, includeQueryMeta bool, requireNoAllowanceDesc bool) map[string]any {
	raw, ok := payment.TxMetadata["trans_fee_allowance_info"]
	if !ok {
		return nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	receivableFen := queryFeeFenFromFen(paymentTransAmtFen(payment))
	var requestedFen int64
	if rawAmt := strings.TrimSpace(stringIfPresent(m["allowance_fee_amt"])); rawAmt != "" {
		if parsed, err := parseNonNegativeAmountFen(rawAmt); err == nil && parsed > 0 {
			requestedFen = parsed
		}
	}
	effectiveFen := requestedFen
	if effectiveFen > receivableFen {
		effectiveFen = receivableFen
	}
	if effectiveFen < 0 {
		effectiveFen = 0
	}
	actualFen := receivableFen - effectiveFen
	out := map[string]any{
		"receivable_fee_amt": formatFen(receivableFen),
		"actual_fee_amt":     formatFen(actualFen),
		"allowance_fee_amt":  formatFen(effectiveFen),
	}
	if includeQueryMeta {
		allowanceType := "0"
		noAllowanceDesc := ""
		switch {
		case effectiveFen == 0:
			allowanceType = "0"
			if receivableFen == 0 {
				noAllowanceDesc = "5"
			} else {
				noAllowanceDesc = "9"
			}
		case effectiveFen == receivableFen:
			allowanceType = "1"
		default:
			allowanceType = "2"
		}
		out["allowance_type"] = allowanceType
		if noAllowanceDesc != "" || requireNoAllowanceDesc {
			out["no_allowance_desc"] = noAllowanceDesc
		}
	}
	return out
}

func projectTxMetadataForWire(payment Payment, stage txMetadataStage, r4Compat bool) (map[string]any, bool) {
	if len(payment.TxMetadata) == 0 {
		return nil, false
	}
	if r4Compat {
		return deepCopyJSONMap(payment.TxMetadata), true
	}
	projected := make(map[string]any, len(payment.TxMetadata))
	isQuery := stage == txMetadataStageQuery
	var combinedCtx combinedPayEntityContext
	_, hasCombinedData := payment.TxMetadata["combinedpay_data"]
	_, hasCombinedFee := payment.TxMetadata["combinedpay_data_fee_info"]
	if hasCombinedData || hasCombinedFee {
		combinedCtx = buildCombinedPayEntityContext(payment)
	}
	for k, v := range payment.TxMetadata {
		switch k {
		case "acct_split_bunch":
			copied := deepCopyJSONValue(v)
			if isQuery {
				projected[k] = compactJSONString(copied)
			} else {
				projected[k] = copied
			}
		case "terminal_device_data":
			if loc := projectedTerminalLocationObject(v); len(loc) > 0 {
				if isQuery {
					projected[k] = compactJSONString(loc)
				} else {
					projected[k] = loc
				}
			}
		case "combinedpay_data":
			if items := projectedCombinedPayDataWithContext(payment, combinedCtx); items != nil {
				if isQuery {
					projected[k] = compactJSONString(items)
				} else {
					projected[k] = items
				}
			}
		case "combinedpay_data_fee_info":
			if feeInfo := projectedCombinedPayDataFeeInfoWithContext(payment, combinedCtx); len(feeInfo) > 0 {
				if isQuery {
					projected[k] = compactJSONString(feeInfo)
				} else {
					projected[k] = feeInfo
				}
			}
		case "trans_fee_allowance_info":
			if allowance := projectedTransFeeAllowanceInfo(payment, isQuery, isQuery); len(allowance) > 0 {
				if isQuery {
					projected[k] = compactJSONString(allowance)
				} else {
					projected[k] = allowance
				}
			}
		default:
			projected[k] = deepCopyJSONValue(v)
		}
	}
	if len(projected) == 0 {
		return nil, false
	}
	return projected, true
}

func setTxMetadataForWire(out map[string]any, payment Payment, stage txMetadataStage, r4Compat bool) {
	projected, ok := projectTxMetadataForWire(payment, stage, r4Compat)
	if !ok {
		return
	}
	if r4Compat {
		out["tx_metadata"] = projected
		return
	}
	out["tx_metadata"] = compactJSONString(projected)
}

func encodeTxMetadataForWire(payment Payment, stage txMetadataStage, r4Compat bool) any {
	projected, ok := projectTxMetadataForWire(payment, stage, r4Compat)
	if !ok {
		return nil
	}
	if r4Compat {
		return projected
	}
	return compactJSONString(projected)
}

func copyChannelExtensions(out map[string]any, channelResponse map[string]any) {
	for key, value := range channelResponse {
		if key == "method_expand" || isProtectedOrderField(key) {
			continue
		}
		out[key] = value
	}
}

func addPaymentCreateExtensions(out map[string]any, payment Payment) map[string]any {
	return addPaymentCreateExtensionsWithCompat(out, payment, false)
}

func parseAggregationDelayAcctFlag(data map[string]any, r4Compat bool) (string, error) {
	raw, exists := data["delay_acct_flag"]
	if !exists || raw == nil {
		return "N", nil
	}
	var val string
	if !r4Compat {
		str, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("delay_acct_flag must be a string")
		}
		val = str
	} else {
		val = stringValue(raw)
	}
	if val == "" {
		return "N", nil
	}
	if val != "Y" && val != "N" {
		if r4Compat {
			return "N", nil
		}
		return "", fmt.Errorf("delay_acct_flag must be Y or N")
	}
	return val, nil
}

func parseOptionalStringField(data map[string]any, field string, r4Compat bool) (string, error) {
	raw, exists := data[field]
	if !exists || raw == nil {
		return "", nil
	}
	if !r4Compat {
		str, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("%s must be a string", field)
		}
		return str, nil
	}
	return stringValue(raw), nil
}

func effectiveDelayAcctFlag(payment Payment) string {
	if strings.ToUpper(strings.TrimSpace(payment.DelayAcctFlag)) == "Y" {
		return "Y"
	}
	return "N"
}

func paymentUnconfirmAmt(payment Payment) string {
	if payment.State != "S" {
		return "0.00"
	}
	return formatFen(settledRefundableFenForPayment(&payment))
}

func addPaymentCreateExtensionsWithCompat(out map[string]any, payment Payment, r4Compat bool) map[string]any {
	tradeType := strings.ToUpper(strings.TrimSpace(payment.TradeType))
	delayFlag := effectiveDelayAcctFlag(payment)
	if payment.BusinessVariant != "" {
		out["business_variant"] = payment.BusinessVariant
	}
	if !r4Compat {
		out["delay_acct_flag"] = delayFlag
		if delayFlag == "Y" {
			out["unconfirm_amt"] = paymentUnconfirmAmt(payment)
		}
	}
	if payment.Remark != "" {
		out["remark"] = payment.Remark
	}
	setTxMetadataForWire(out, payment, txMetadataStageCreate, r4Compat)
	if isWeChatInvokePay(tradeType) {
		out["pay_info"] = compactJSONString(wechatInvokePayInfoWithCompat(payment, r4Compat))
		copyChannelExtensions(out, payment.ChannelResponse)
		if !r4Compat {
			out["wx_response"] = compactJSONString(aggregationWechatChannelObject(payment))
		}
		return out
	}
	if isWeChatMicropay(tradeType) {
		out["method_expand"] = compactJSONString(wechatMicropayMethodExpandWithCompat(payment, r4Compat))
		copyChannelExtensions(out, payment.ChannelResponse)
		if !r4Compat {
			out["wx_response"] = compactJSONString(aggregationWechatChannelObject(payment))
		}
		return out
	}
	if isAlipayInvokePay(tradeType) {
		delete(out, "qr_code")
		out["pay_info"] = compactJSONString(alipayInvokePayInfoWithCompat(payment, r4Compat))
		copyChannelExtensions(out, payment.ChannelResponse)
		return out
	}
	if isAlipayMicropay(tradeType) {
		delete(out, "qr_code")
		out["method_expand"] = compactJSONString(alipayChannelMethodExpandWithCompat(payment, r4Compat))
		copyChannelExtensions(out, payment.ChannelResponse)
		return out
	}
	if isAlipayNativePay(tradeType) || isUnionPayNativePay(tradeType) {
		return out
	}
	if isUnionPayInvokePay(tradeType) {
		delete(out, "qr_code")
		out["pay_info"] = unionpayInvokePayInfo(payment)
		copyChannelExtensions(out, payment.ChannelResponse)
		return out
	}
	if isUnionPayMicropay(tradeType) {
		out["acct_id"] = "F-LOCAL-UP-MICROPAY"
		out["acct_stat"] = "I"
		out["atu_sub_mer_id"] = "UP-MER-LOCAL"
		out["bank_message"] = "成功[0000000]"
		out["delay_acct_flag"] = delayFlag
		out["payment_fee"] = compactJSONString(map[string]any{
			"fee_flag":     2,
			"fee_huifu_id": payment.HuifuID,
		})
		out["settlement_amt"] = payment.TransAmt
		if delayFlag == "Y" {
			out["unconfirm_amt"] = paymentUnconfirmAmt(payment)
		} else {
			out["unconfirm_amt"] = unionpayMicropayUnconfirmAmt(payment.TransAmt)
		}
		out["method_expand"] = compactJSONString(unionpayChannelMethodExpand(payment))
		copyChannelExtensions(out, payment.ChannelResponse)
		return out
	}
	copyChannelExtensions(out, payment.ChannelResponse)
	return out
}

func unionpayMicropayUnconfirmAmt(transAmt string) string {
	fen, err := parseAmountFen(transAmt)
	if err != nil {
		return transAmt
	}
	return formatFen(fen - 1)
}

func aggregationOrderToken(payment Payment, r4Compat bool) string {
	if r4Compat {
		return payment.ReqSeqID
	}
	return firstNonEmpty(payment.HFSeqID, payment.ReqSeqID)
}

func aggregationQRCode(payment Payment, r4Compat bool) string {
	return "https://local-sandbox.invalid/pay/" + aggregationOrderToken(payment, r4Compat)
}

func wechatInvokePayInfo(payment Payment) map[string]any {
	return wechatInvokePayInfoWithCompat(payment, false)
}

func wechatInvokePayInfoWithCompat(payment Payment, r4Compat bool) map[string]any {
	appID := "wx-local-sandbox"
	if methodExpand, ok := payment.ChannelResponse["method_expand"].(map[string]any); ok {
		if subAppID := stringValue(methodExpand["sub_appid"]); subAppID != "" {
			appID = subAppID
		}
	}
	return map[string]any{
		"appId":     appID,
		"timeStamp": "1234567890",
		"nonceStr":  "nonce-local-sandbox",
		"package":   "prepay_id=wx-prepay-local-" + aggregationOrderToken(payment, r4Compat),
		"signType":  "RSA",
		"paySign":   "RSA-SIGNATURE-LOCAL",
	}
}

func alipayInvokePayInfo(payment Payment) map[string]any {
	return alipayInvokePayInfoWithCompat(payment, false)
}

func alipayInvokePayInfoWithCompat(payment Payment, r4Compat bool) map[string]any {
	return map[string]any{
		"tradeNO": "ALIPAY-TRADE-LOCAL-" + aggregationOrderToken(payment, r4Compat),
	}
}

func unionpayInvokePayInfo(payment Payment) string {
	return "https://local-sandbox.invalid/unionpay/jsapi/pay?hf_seq_id=" + url.QueryEscape(payment.HFSeqID) + "&req_seq_id=" + url.QueryEscape(payment.ReqSeqID)
}

func aggregationSyntheticWechatOpenID(payment Payment) string {
	orderID := firstNonEmpty(payment.HFSeqID, payment.ReqSeqID)
	return "openid-wx-" + shortHash("agg-wx-openid|"+payment.HuifuID+"|"+orderID)
}

func aggregationWechatChannelObject(payment Payment) map[string]any {
	cashFee := "0.00"
	if payment.State == "S" {
		cashFee = firstNonEmpty(payment.TransAmt, "0.00")
	}
	out := map[string]any{
		"openid":     aggregationSyntheticWechatOpenID(payment),
		"bank_type":  "OTHERS",
		"cash_fee":   cashFee,
		"coupon_fee": "0.00",
	}
	if methodExpand, ok := payment.ChannelResponse["method_expand"].(map[string]any); ok {
		if value := stringIfPresent(methodExpand["sub_appid"]); value != "" {
			out["sub_appid"] = value
		}
		if value := stringIfPresent(methodExpand["sub_openid"]); value != "" {
			out["sub_openid"] = value
		}
		if value := stringIfPresent(methodExpand["attach"]); value != "" {
			out["attach"] = value
		}
	}
	return out
}

func wechatMicropayMethodExpand(payment Payment) map[string]any {
	return wechatMicropayMethodExpandWithCompat(payment, false)
}

func wechatMicropayMethodExpandWithCompat(payment Payment, r4Compat bool) map[string]any {
	if r4Compat {
		return map[string]any{
			"bank_type":  "OTHERS",
			"cash_fee":   payment.TransAmt,
			"coupon_fee": "0.00",
			"openid":     "openid-wx-micropay-local",
			"sub_openid": "sub-openid-wx-micropay-local",
		}
	}
	return aggregationWechatChannelObject(payment)
}

func addPaymentExtensions(out map[string]any, payment Payment) map[string]any {
	return addPaymentExtensionsWithCompat(out, payment, false)
}

func projectedHostingWechatResponseObject(payment Payment) map[string]any {
	meta := extractHostingChannelMeta(nil, payment.ChannelResponse)
	if wxRespRaw := stringValue(payment.ChannelResponse["wx_response"]); wxRespRaw != "" {
		if existing, err := parseJSONStringObject(wxRespRaw); err == nil {
			if meta.WxSubAppID == "" {
				meta.WxSubAppID = stringIfPresent(existing["sub_appid"])
			}
			if meta.WxSubOpenID == "" {
				meta.WxSubOpenID = stringIfPresent(existing["sub_openid"])
			}
			if meta.WxAttach == "" {
				meta.WxAttach = stringIfPresent(existing["attach"])
			}
		}
	}
	return hostingWechatResponseObject(payment, meta)
}

func addPaymentExtensionsWithCompat(out map[string]any, payment Payment, r4Compat bool) map[string]any {
	if payment.BusinessVariant != "" {
		out["business_variant"] = payment.BusinessVariant
	}
	setTxMetadataForWire(out, payment, txMetadataStageCreate, r4Compat)
	copyChannelExtensions(out, payment.ChannelResponse)
	if !r4Compat && payment.Kind == "hosting" && isHostingWechatSelected(payment) {
		out["wx_response"] = compactJSONString(projectedHostingWechatResponseObject(payment))
	}
	return out
}

func addAggregationQueryExtensions(out map[string]any, payment Payment) map[string]any {
	return addAggregationQueryExtensionsWithCompat(out, payment, false)
}

func formatSendPayDate(reqDate string) string {
	if len(reqDate) == 8 {
		return reqDate[:4] + "-" + reqDate[4:6] + "-" + reqDate[6:8] + " 12:00:00"
	}
	return "2026-01-01 12:00:00"
}

const maxAlipayBuyerLogonRunes = 100

func isUltraShortMaskedEmail(localRunes []rune, domain string) bool {
	if len(localRunes) != 1 {
		return false
	}
	labels := strings.Split(domain, ".")
	return len(labels) == 2 && utf8.RuneCountInString(labels[0]) == 1 && utf8.RuneCountInString(labels[1]) == 2
}

func maskAlipayBuyerLogonID(raw string) string {
	if raw == "" {
		return ""
	}
	if at := strings.IndexByte(raw, '@'); at > 0 && at < len(raw)-1 {
		localRunes := []rune(raw[:at])
		domain := raw[at+1:]
		domainRunes := []rune(domain)
		var maskedLocal string
		switch {
		case len(localRunes) <= 1:
			maskedLocal = string(localRunes) + "***"
		case len(localRunes) <= 3:
			maskedLocal = string(localRunes[:1]) + "***"
		default:
			maskedLocal = string(localRunes[:2]) + "***" + string(localRunes[len(localRunes)-1:])
		}
		candidate := maskedLocal + "@" + domain
		if len(localRunes) >= 2 && utf8.RuneCountInString(candidate) <= maxAlipayBuyerLogonRunes {
			return candidate
		}
		if len(localRunes) == 1 && isUltraShortMaskedEmail(localRunes, domain) {
			return candidate
		}
		if len(domainRunes) > 6 {
			keepPrefix := 20
			if maxHalf := (len(domainRunes) - 4) / 2; keepPrefix > maxHalf {
				keepPrefix = maxHalf
			}
			if keepPrefix < 1 {
				keepPrefix = 1
			}
			keepSuffix := 24
			if maxSuffix := len(domainRunes) - keepPrefix - 4; keepSuffix > maxSuffix {
				keepSuffix = maxSuffix
			}
			budget := maxAlipayBuyerLogonRunes - utf8.RuneCountInString(maskedLocal) - 1 - 3 - keepPrefix
			if keepSuffix > budget {
				keepSuffix = budget
			}
			if keepSuffix < 1 {
				keepSuffix = 1
			}
			return maskedLocal + "@" + string(domainRunes[:keepPrefix]) + "***" + string(domainRunes[len(domainRunes)-keepSuffix:])
		}
		if len(domainRunes) >= 3 {
			keepPrefix := 1
			keepSuffix := len(domainRunes) - 3
			if keepSuffix < 1 {
				keepSuffix = 1
			}
			return maskedLocal + "@" + string(domainRunes[:keepPrefix]) + "***" + string(domainRunes[len(domainRunes)-keepSuffix:])
		}
		return "***@" + string(domainRunes[:1]) + "***"
	}
	runes := []rune(raw)
	switch {
	case len(runes) <= 2:
		return string(runes[:1]) + "***"
	case len(runes) < 6:
		return string(runes[:1]) + "***" + string(runes[len(runes)-1:])
	default:
		return string(runes[:3]) + "******" + string(runes[len(runes)-2:])
	}
}

func alipayChannelMethodExpand(payment Payment) map[string]any {
	return alipayChannelMethodExpandWithCompat(payment, false)
}

func alipayChannelMethodExpandWithCompat(payment Payment, r4Compat bool) map[string]any {
	paidAmt := "0.00"
	if payment.State == "S" {
		paidAmt = payment.TransAmt
	}
	out := map[string]any{
		"buyer_pay_amount": paidAmt,
		"invoice_amount":   paidAmt,
		"point_amount":     "0.00",
	}
	if r4Compat || payment.State == "S" {
		out["send_pay_date"] = formatSendPayDate(payment.ReqDate)
		out["fund_bill_list"] = []map[string]any{
			{
				"amount":       payment.TransAmt,
				"fund_channel": "ALIPAYACCOUNT",
				"real_amount":  payment.TransAmt,
			},
		}
	}
	if r4Compat {
		out["buyer_id"] = "2088052888888888283"
		out["buyer_logon_id"] = "131******66"
		out["buyer_user_id"] = "2088052888888888283"
		return out
	}
	var reqBuyerID, reqBuyerLogonID string
	if methodExpand, ok := payment.ChannelResponse["method_expand"].(map[string]any); ok {
		reqBuyerID = stringIfPresent(methodExpand["buyer_id"])
		reqBuyerLogonID = stringIfPresent(methodExpand["buyer_logon_id"])
	}
	tradeType := strings.ToUpper(strings.TrimSpace(payment.TradeType))
	if tradeType == "A_JSAPI" {
		if strings.TrimSpace(reqBuyerID) != "" {
			out["buyer_id"] = reqBuyerID
			out["buyer_user_id"] = reqBuyerID
		}
		if strings.TrimSpace(reqBuyerLogonID) != "" {
			out["buyer_logon_id"] = maskAlipayBuyerLogonID(reqBuyerLogonID)
		}
		return out
	}
	if strings.TrimSpace(reqBuyerID) != "" {
		out["buyer_id"] = reqBuyerID
		out["buyer_user_id"] = reqBuyerID
	} else {
		out["buyer_id"] = "2088052888888888283"
		out["buyer_user_id"] = "2088052888888888283"
	}
	if strings.TrimSpace(reqBuyerLogonID) != "" {
		out["buyer_logon_id"] = maskAlipayBuyerLogonID(reqBuyerLogonID)
	} else {
		out["buyer_logon_id"] = "131******66"
	}
	return out
}

func unionpayChannelMethodExpand(payment Payment) map[string]any {
	return map[string]any{
		"acc_no": "622155******0001",
	}
}

func addAggregationQueryExtensionsWithCompat(out map[string]any, payment Payment, r4Compat bool) map[string]any {
	tradeType := strings.ToUpper(strings.TrimSpace(payment.TradeType))
	delayFlag := effectiveDelayAcctFlag(payment)
	reqDate := firstNonEmpty(payment.ReqDate, "20260101")
	freezeTime := reqDate + "120000"
	unfreezeAmt := "0.00"
	// While still frozen (P/F, or delayed settlement Y before confirmation), emit a parseable
	// 14-digit local placeholder matching freeze_time to satisfy the Y/14-char contract without
	// implying real settlement/unfreeze arrival.
	unfreezeTime := freezeTime
	fundFreezeStat := "FREEZE"
	if payment.State == "S" && delayFlag != "Y" {
		unfreezeAmt = payment.TransAmt
		unfreezeTime = reqDate + "120001"
		fundFreezeStat = "UNFREEZE"
	}

	out["settlement_amt"] = payment.TransAmt
	out["delay_acct_flag"] = delayFlag
	if delayFlag == "Y" {
		if payment.State == "S" {
			out["unconfirm_amt"] = paymentUnconfirmAmt(payment)
		} else {
			out["unconfirm_amt"] = "0.00"
		}
	}
	if payment.Remark != "" {
		out["remark"] = payment.Remark
	}
	out["acct_date"] = payment.ReqDate
	out["acct_stat"] = payment.State
	out["end_time"] = reqDate + "120000"
	out["freeze_time"] = freezeTime
	out["unfreeze_amt"] = unfreezeAmt
	out["unfreeze_time"] = unfreezeTime
	out["fund_freeze_stat"] = fundFreezeStat
	out["out_trans_id"] = paymentOutTransID(payment)
	out["party_order_id"] = aggregationPartyOrderID(payment)
	out["payment_fee"] = compactJSONString(queryPaymentFee(payment))
	if split, ok := payment.TxMetadata["acct_split_bunch"]; ok {
		out["div_flag"] = "Y"
		out["acct_split_bunch"] = compactJSONString(deepCopyJSONValue(split))
	} else {
		out["div_flag"] = "N"
	}
	if payment.BusinessVariant != "" {
		out["business_variant"] = payment.BusinessVariant
	}
	setTxMetadataForWire(out, payment, txMetadataStageQuery, r4Compat)
	if strings.HasPrefix(tradeType, "T_") {
		if r4Compat || payment.State == "S" {
			out["bank_message"] = "交易成功"
		} else if payment.State == "F" {
			out["bank_message"] = "交易已关闭"
		} else {
			out["bank_message"] = "交易处理中"
		}
		if isWeChatMicropay(tradeType) {
			out["method_expand"] = compactJSONString(wechatMicropayMethodExpandWithCompat(payment, r4Compat))
		} else {
			out["method_expand"] = compactJSONString(wechatInvokeQueryMethodExpandWithCompat(payment, r4Compat))
		}
		out["wx_user_id"] = ""
		return out
	}
	copyChannelExtensions(out, payment.ChannelResponse)
	if strings.HasPrefix(tradeType, "A_") {
		out["method_expand"] = compactJSONString(alipayChannelMethodExpandWithCompat(payment, r4Compat))
	} else if strings.HasPrefix(tradeType, "U_") {
		out["method_expand"] = compactJSONString(unionpayChannelMethodExpand(payment))
	}
	return out
}

func queryPaymentFee(payment Payment) map[string]any {
	feeAmt := queryFeeAmount(payment.TransAmt)
	return map[string]any{
		"fee_amount":   feeAmt,
		"fee_huifu_id": payment.HuifuID,
		"fee_formula_infos": []map[string]any{
			{
				"fee_formula": "AMT*0.0021",
				"fee_type":    "TRANS_FEE",
			},
		},
	}
}

func queryFeeAmount(transAmt string) string {
	return formatFen(queryFeeFen(transAmt))
}

func wechatInvokeQueryMethodExpand(payment Payment) map[string]any {
	return wechatInvokeQueryMethodExpandWithCompat(payment, false)
}

func wechatInvokeQueryMethodExpandWithCompat(payment Payment, r4Compat bool) map[string]any {
	if r4Compat {
		subAppID := "wx-local-sandbox"
		subOpenID := "sub-openid-wx-jsapi-local"
		if methodExpand, ok := payment.ChannelResponse["method_expand"].(map[string]any); ok {
			if value := stringValue(methodExpand["sub_appid"]); value != "" {
				subAppID = value
			}
			if value := stringValue(methodExpand["sub_openid"]); value != "" {
				subOpenID = value
			}
		}
		return map[string]any{
			"bank_type":  "OTHERS",
			"coupon_fee": "0.00",
			"openid":     "openid-wx-jsapi-local",
			"sub_appid":  subAppID,
			"sub_openid": subOpenID,
		}
	}
	return aggregationWechatChannelObject(payment)
}

func addOperationExtensions(out map[string]any, businessVariant string, channelResponse map[string]any) map[string]any {
	if businessVariant != "" {
		out["business_variant"] = businessVariant
	}
	for key, value := range channelResponse {
		if isProtectedOrderField(key) || isProtectedOperationField(key) {
			continue
		}
		out[key] = value
	}
	return out
}

func isProtectedOperationField(key string) bool {
	switch key {
	case "acct_split_bunch", "fee_amt", "bank_code", "bank_message":
		return true
	default:
		return false
	}
}

func isProtectedOrderField(key string) bool {
	switch key {
	case "resp_code", "resp_desc", "product_id", "sys_id",
		"req_date", "req_seq_id", "huifu_id", "hf_seq_id", "pre_order_id",
		"out_ord_id", "out_trans_id", "party_order_id",
		"org_req_date", "org_req_seq_id", "org_hf_seq_id",
		"org_party_order_id", "org_out_order_id",
		"trans_stat", "order_stat", "close_stat", "trans_amt", "ord_amt",
		"ref_amt", "remark", "delay_acct_flag", "is_delay_acct", "is_div",
		"fee_flag", "fee_amount", "org_fee_amt", "total_ref_fee_amt",
		"sub_orders_response":
		return true
	default:
		return false
	}
}

func copyMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func firstNonNilMap(values ...map[string]any) map[string]any {
	for _, value := range values {
		if len(value) > 0 {
			return value
		}
	}
	return nil
}

func mapKeys(value map[string]any) []string {
	keys := make([]string, 0, len(value))
	for key := range value {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

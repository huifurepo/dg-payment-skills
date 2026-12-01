package main

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

func parseAmountFen(raw string) (int64, error) {
	total, err := parseNonNegativeAmountFen(raw)
	if err != nil {
		return 0, err
	}
	if total <= 0 {
		return 0, fmt.Errorf("amount must be greater than zero")
	}
	return total, nil
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func parseNonNegativeAmountFen(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, fmt.Errorf("amount is required")
	}
	if strings.HasPrefix(value, "-") || strings.HasPrefix(value, "+") {
		return 0, fmt.Errorf("amount must be positive")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 {
		return 0, fmt.Errorf("amount must have at most one decimal point")
	}
	yuanPart := parts[0]
	if yuanPart == "" {
		yuanPart = "0"
	}
	if !isASCIIDigits(yuanPart) {
		return 0, fmt.Errorf("amount yuan part invalid")
	}
	yuan, err := strconv.ParseInt(yuanPart, 10, 64)
	if err != nil || yuan < 0 {
		return 0, fmt.Errorf("amount yuan part invalid")
	}
	// maxAmountYuan 上限远超任何现实支付额，用于防止 yuan*100 在 int64 上溢出回绕。
	const maxAmountYuan = 9_000_000_000_000_0 // 9e15 元，yuan*100 仍在 int64 正区间内
	if yuan > maxAmountYuan {
		return 0, fmt.Errorf("amount exceeds maximum supported value")
	}
	fenPart := ""
	if len(parts) == 2 {
		fenPart = parts[1]
	}
	if len(fenPart) > 2 {
		return 0, fmt.Errorf("amount supports at most two decimals")
	}
	if fenPart != "" && !isASCIIDigits(fenPart) {
		return 0, fmt.Errorf("amount fen part invalid")
	}
	for len(fenPart) < 2 {
		fenPart += "0"
	}
	fen := int64(0)
	if fenPart != "" {
		fen, err = strconv.ParseInt(fenPart, 10, 64)
		if err != nil || fen < 0 {
			return 0, fmt.Errorf("amount fen part invalid")
		}
	}
	return yuan*100 + fen, nil
}

// parseLegacyR4AggregationRefundAmountFen reproduces the historical v15/r4
// aggregation refund ord_amt parsing behavior ONLY under explicit
// --legacy-r4-compat replay. It preserves range and overflow protection and
// must never be used in default 1.6.0 mode or treated as an official Huifu
// monetary format.
func parseLegacyR4AggregationRefundAmountFen(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, fmt.Errorf("amount is required")
	}
	if strings.HasPrefix(value, "-") || strings.HasPrefix(value, "+") {
		return 0, fmt.Errorf("amount must be positive")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 {
		return 0, fmt.Errorf("amount must have at most one decimal point")
	}
	yuanPart := parts[0]
	if yuanPart == "" {
		yuanPart = "0"
	}
	yuan, err := strconv.ParseInt(yuanPart, 10, 64)
	if err != nil || yuan < 0 {
		return 0, fmt.Errorf("amount yuan part invalid")
	}
	const maxAmountYuan = 9_000_000_000_000_0 // 9e15 元，防止 yuan*100 在 int64 上溢出回绕
	if yuan > maxAmountYuan {
		return 0, fmt.Errorf("amount exceeds maximum supported value")
	}
	fenPart := ""
	if len(parts) == 2 {
		fenPart = parts[1]
	}
	if len(fenPart) > 2 {
		return 0, fmt.Errorf("amount supports at most two decimals")
	}
	for len(fenPart) < 2 {
		fenPart += "0"
	}
	fen := int64(0)
	if fenPart != "" {
		fen, err = strconv.ParseInt(fenPart, 10, 64)
		if err != nil || fen < 0 {
			return 0, fmt.Errorf("amount fen part invalid")
		}
	}
	total := yuan*100 + fen
	if total <= 0 {
		return 0, fmt.Errorf("amount must be greater than zero")
	}
	return total, nil
}

func formatFen(fen int64) string {
	if fen < 0 {
		fen = 0
	}
	return fmt.Sprintf("%d.%02d", fen/100, fen%100)
}

// proportionalFeeFen computes overflow-safe exact integer-fen floor(partFen * totalFeeFen / totalFen).
// When partFen >= totalFen, returns totalFeeFen directly so full refunds return the exact original fee.
func proportionalFeeFen(partFen, totalFen, totalFeeFen int64) int64 {
	if partFen <= 0 || totalFen <= 0 || totalFeeFen <= 0 {
		return 0
	}
	if partFen >= totalFen {
		return totalFeeFen
	}
	num := new(big.Int).Mul(big.NewInt(partFen), big.NewInt(totalFeeFen))
	res := new(big.Int).Quo(num, big.NewInt(totalFen))
	return res.Int64()
}

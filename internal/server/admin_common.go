package server

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

func validateDisplayName(value string, maxLen int) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("名称不能为空")
	}
	if utf8.RuneCountInString(value) > maxLen {
		return "", fmt.Errorf("名称不能超过 %d 个字符", maxLen)
	}
	if strings.ContainsAny(value, "\r\n\t") {
		return "", errors.New("名称不能包含控制字符")
	}
	return value, nil
}

func normalizePricingProvider(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "", nil
	}
	if len(value) > 64 {
		return "", errors.New("价格 Provider 不能超过 64 个字符")
	}
	for _, r := range value {
		if r <= ' ' || r == 0x7f {
			return "", errors.New("价格 Provider 不能包含空白或控制字符")
		}
	}
	return value, nil
}

func normalizeBaseURL(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("Base URL 不能为空")
	}
	u, err := url.Parse(value)
	if err != nil {
		return "", errors.New("Base URL 格式无效")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("Base URL 只支持 http 或 https")
	}
	if u.Host == "" {
		return "", errors.New("Base URL 缺少主机名")
	}
	if u.User != nil {
		return "", errors.New("Base URL 不能包含用户名或密码")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("Base URL 不能包含查询参数或片段")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawPath = strings.TrimRight(u.RawPath, "/")
	normalized := strings.TrimRight(u.String(), "/")
	if len(normalized) > 2048 {
		return "", errors.New("Base URL 过长")
	}
	return normalized, nil
}

func validateModelName(value, label string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", fmt.Errorf("%s不能为空", label)
	}
	if utf8.RuneCountInString(value) > 128 {
		return "", fmt.Errorf("%s不能超过 128 个字符", label)
	}
	for _, r := range value {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", fmt.Errorf("%s不能包含空白或控制字符", label)
		}
	}
	return value, nil
}

func validCapability(v string) bool {
	return v == "chat" || v == "images_generation" || v == "images_edits"
}

func keyHint(secret string) string {
	r := []rune(secret)
	if len(r) <= 4 {
		return secret
	}
	return string(r[len(r)-4:])
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "constraint failed: unique")
}

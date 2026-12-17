package service

import (
	"bytes"
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Taler97/retain-the-word/services/user-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/user-service/internal/repo"
)

// ParseSettingsPatch decodes the PUT body as a strict JSON object. It is pure
// so type/range/unknown-key rules can be unit-tested without a database.
// Only current_book_uid accepts JSON null; that null explicitly clears the
// book. Absent keys are left unchanged.
func ParseSettingsPatch(raw []byte) (repo.Patch, *errs.E) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return repo.Patch{}, errs.Paramf("缺少请求体")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return repo.Patch{}, errs.Paramf("请求体必须是单个 JSON 对象")
	}
	allowed := map[string]bool{
		"daily_remember_limit": true, "current_book_uid": true, "auto_popup_discern": true,
		"hint_enabled": true, "fsrs_model_kind": true,
	}
	unknown := make([]string, 0)
	for k := range fields {
		if !allowed[k] {
			unknown = append(unknown, k)
		}
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return repo.Patch{}, errs.Paramf("未知或已废弃字段: %s", strings.Join(unknown, ", "))
	}
	var p repo.Patch
	if v, ok := fields["daily_remember_limit"]; ok {
		n, ok := decodeJSONInt(v)
		if !ok {
			return repo.Patch{}, errs.Paramf("daily_remember_limit 必须为 JSON 整数")
		}
		if n < 5 || n > 50 {
			return repo.Patch{}, errs.Paramf("daily_remember_limit 必须在 5–50 之间")
		}
		nv := int(n)
		p.DailyRememberLimit = &nv
	}
	if v, ok := fields["current_book_uid"]; ok {
		p.CurrentBookUIDSet = true
		if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			p.CurrentBookUID = nil
		} else {
			s, ok := decodeJSONString(v)
			if !ok {
				return repo.Patch{}, errs.Paramf("current_book_uid 必须为字符串或 null")
			}
			if strings.TrimSpace(s) == "" {
				return repo.Patch{}, errs.Paramf("current_book_uid 不能为空字符串")
			}
			if utf8.RuneCountInString(s) > 32 {
				return repo.Patch{}, errs.Paramf("current_book_uid 不能超过 32 个字符")
			}
			p.CurrentBookUID = &s
		}
	}
	if v, ok := fields["auto_popup_discern"]; ok {
		b, ok := decodeJSONBool(v)
		if !ok {
			return repo.Patch{}, errs.Paramf("auto_popup_discern 必须为 JSON 布尔值")
		}
		p.AutoPopupDiscern = &b
	}
	if v, ok := fields["hint_enabled"]; ok {
		b, ok := decodeJSONBool(v)
		if !ok {
			return repo.Patch{}, errs.Paramf("hint_enabled 必须为 JSON 布尔值")
		}
		p.HintEnabled = &b
	}
	if v, ok := fields["fsrs_model_kind"]; ok {
		s, ok := decodeJSONString(v)
		if !ok || (s != "universal" && s != "personalized") {
			return repo.Patch{}, errs.Paramf("fsrs_model_kind 只能为 universal 或 personalized")
		}
		p.FSRSModelKind = &s
	}
	return p, nil
}

// decodeNumber decodes exactly one JSON value using UseNumber. A quoted number
// remains a string and therefore fails the json.Number type assertion.
func decodeNumber(raw []byte) (json.Number, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", false
	}
	n, ok := v.(json.Number)
	return n, ok
}

func decodeJSONInt(raw []byte) (int64, bool) {
	n, ok := decodeNumber(raw)
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseInt(n.String(), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func decodeJSONString(raw []byte) (string, bool) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func decodeJSONBool(raw []byte) (bool, bool) {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}

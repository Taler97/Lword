package service

import (
	"strings"
	"testing"

	"github.com/Taler97/retain-the-word/services/user-service/internal/errs"
	"github.com/Taler97/retain-the-word/services/user-service/internal/repo"
)

func TestParseSettingsPatchValid(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want repo.Patch
	}{
		{name: "empty object is valid no-op", raw: " {} "},
		{
			name: "all fields",
			raw:  `{"daily_remember_limit":25,"current_book_uid":"b_cet4","auto_popup_discern":false,"hint_enabled":true,"fsrs_model_kind":"personalized"}`,
			want: repo.Patch{DailyRememberLimit: intPtr(25), CurrentBookUIDSet: true, CurrentBookUID: strPtr("b_cet4"), AutoPopupDiscern: boolPtr(false), HintEnabled: boolPtr(true), FSRSModelKind: strPtr("personalized")},
		},
		{name: "lower bound", raw: `{"daily_remember_limit":5}`, want: repo.Patch{DailyRememberLimit: intPtr(5)}},
		{name: "upper bound", raw: `{"daily_remember_limit":50}`, want: repo.Patch{DailyRememberLimit: intPtr(50)}},
		{name: "null clears current book", raw: `{"current_book_uid":null}`, want: repo.Patch{CurrentBookUIDSet: true, CurrentBookUID: nil}},
		{name: "32 ascii characters", raw: `{"current_book_uid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, want: repo.Patch{CurrentBookUIDSet: true, CurrentBookUID: strPtr("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")}},
		{name: "32 unicode characters", raw: `{"current_book_uid":"一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二"}`, want: repo.Patch{CurrentBookUIDSet: true, CurrentBookUID: strPtr("一二三四五六七八九十一二三四五六七八九十一二三四五六七八九十一二")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, e := ParseSettingsPatch([]byte(tc.raw))
			if e != nil {
				t.Fatalf("ParseSettingsPatch() error = %v", e)
			}
			if !patchEqual(got, tc.want) {
				t.Fatalf("ParseSettingsPatch() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseSettingsPatchRejects(t *testing.T) {
	tooLongUID := strings.Repeat("a", 33)
	tests := []struct{ name, raw string }{
		{"empty body", ""},
		{"whitespace only", "  "},
		{"not object array", "[]"},
		{"not object null", "null"},
		{"not object string", `"x"`},
		{"truncated json", "{"},
		{"trailing json", `{"hint_enabled":true} {}`},
		{"legacy current_book_id", `{"current_book_id":4}`},
		{"unknown field", `{"timezone":"Asia/Shanghai"}`},
		{"unknown field mixed with valid", `{"hint_enabled":false,"password":"x"}`},
		{"daily string", `{"daily_remember_limit":"20"}`},
		{"daily float", `{"daily_remember_limit":20.0}`},
		{"daily exponent", `{"daily_remember_limit":2e1}`},
		{"daily bool", `{"daily_remember_limit":true}`},
		{"daily null", `{"daily_remember_limit":null}`},
		{"daily below lower bound", `{"daily_remember_limit":4}`},
		{"daily above upper bound", `{"daily_remember_limit":51}`},
		{"uid number", `{"current_book_uid":1}`},
		{"uid bool", `{"current_book_uid":false}`},
		{"uid empty", `{"current_book_uid":""}`},
		{"uid whitespace only", `{"current_book_uid":"   "}`},
		{"uid 33 characters", `{"current_book_uid":"` + tooLongUID + `"}`},
		{"bool null", `{"auto_popup_discern":null}`},
		{"bool string", `{"auto_popup_discern":"true"}`},
		{"bool number", `{"hint_enabled":1}`},
		{"hint null", `{"hint_enabled":null}`},
		{"model invalid", `{"fsrs_model_kind":"other"}`},
		{"model null", `{"fsrs_model_kind":null}`},
		{"model number", `{"fsrs_model_kind":1}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, e := ParseSettingsPatch([]byte(tc.raw))
			if e == nil {
				t.Fatalf("ParseSettingsPatch(%s) succeeded, want param error", tc.raw)
			}
			if e.Code != errs.Param || e.HTTP != 400 {
				t.Fatalf("error code=%d http=%d, want %d/400", e.Code, e.HTTP, errs.Param)
			}
		})
	}
}

func patchEqual(a, b repo.Patch) bool {
	return equalIntPtr(a.DailyRememberLimit, b.DailyRememberLimit) &&
		a.CurrentBookUIDSet == b.CurrentBookUIDSet && equalStrPtr(a.CurrentBookUID, b.CurrentBookUID) &&
		equalBoolPtr(a.AutoPopupDiscern, b.AutoPopupDiscern) && equalBoolPtr(a.HintEnabled, b.HintEnabled) &&
		equalStrPtr(a.FSRSModelKind, b.FSRSModelKind)
}
func equalIntPtr(a, b *int) bool { return (a == nil && b == nil) || (a != nil && b != nil && *a == *b) }
func equalBoolPtr(a, b *bool) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
func equalStrPtr(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
func intPtr(v int) *int       { return &v }
func boolPtr(v bool) *bool    { return &v }
func strPtr(v string) *string { return &v }

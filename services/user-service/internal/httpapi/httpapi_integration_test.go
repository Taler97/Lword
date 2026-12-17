package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Taler97/retain-the-word/services/user-service/internal/auth"
	"github.com/Taler97/retain-the-word/services/user-service/internal/repo"
	"github.com/Taler97/retain-the-word/services/user-service/internal/service"
)

// These tests are opt-in and exercise the real HTTP handler, real PG store,
// and real auth-service tokens. They must only run against scratch databases,
// never against a database that holds real accounts or settings.
//
// Required environment:
//   USER_TEST_DATABASE_URL (svc_user baseline with the cleanup migration)
//   USER_TEST_AUTH_BASE_URL
//   USER_TEST_SERVICE_CLIENT_ID + USER_TEST_SERVICE_CLIENT_SECRET
// Optional (for the wrong-scope case):
//   USER_TEST_NARROW_SERVICE_CLIENT_ID + USER_TEST_NARROW_SERVICE_CLIENT_SECRET

type testEnvelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type settingsDTO struct {
	DailyRememberLimit *int    `json:"daily_remember_limit"`
	CurrentBookUID     *string `json:"current_book_uid"`
	AutoPopupDiscern   *bool   `json:"auto_popup_discern"`
	HintEnabled        *bool   `json:"hint_enabled"`
	FSRSModelKind      *string `json:"fsrs_model_kind"`
	UpdatedAt          *string `json:"updated_at"`
}

func httpJSON(t *testing.T, client *http.Client, method, url, bearer string, body string) (int, testEnvelope) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s request failed: %T", method, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	var env testEnvelope
	if err := json.Unmarshal(b, &env); err != nil {
		t.Fatalf("%s response is not an envelope (status %d)", method, resp.StatusCode)
	}
	return resp.StatusCode, env
}

func expectAPI(t *testing.T, status int, env testEnvelope, wantStatus, wantCode int) {
	t.Helper()
	if status != wantStatus || env.Code != wantCode {
		t.Fatalf("got HTTP %d/code %d message %q, want HTTP %d/code %d", status, env.Code, env.Message, wantStatus, wantCode)
	}
}

func decodeSettings(t *testing.T, raw json.RawMessage) (settingsDTO, map[string]json.RawMessage) {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatalf("settings data is not an object: %v", err)
	}
	for _, k := range []string{"daily_remember_limit", "current_book_uid", "auto_popup_discern", "hint_enabled", "fsrs_model_kind", "updated_at"} {
		if _, ok := fields[k]; !ok {
			t.Fatalf("settings response missing field %q", k)
		}
	}
	if len(fields) != 6 {
		t.Fatalf("settings response has %d fields, want exactly 6", len(fields))
	}
	var out settingsDTO
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode settings response: %v", err)
	}
	if out.DailyRememberLimit == nil || out.AutoPopupDiscern == nil || out.HintEnabled == nil || out.FSRSModelKind == nil || out.UpdatedAt == nil {
		fatalNilSettings(out)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", *out.UpdatedAt); err != nil || !strings.HasSuffix(*out.UpdatedAt, "Z") {
		t.Fatalf("updated_at is not UTC ISO8601 milliseconds: %q", *out.UpdatedAt)
	}
	return out, fields
}

func fatalNilSettings(s settingsDTO) { panic(fmt.Sprintf("required settings field is null: %+v", s)) }

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random bytes: %v", err)
	}
	return hex.EncodeToString(b)
}

func jwtSubject(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatal("auth service returned a malformed JWT")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode token payload: %v", err)
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Sub == "" {
		t.Fatal("token payload has no sub")
	}
	return claims.Sub
}

func getServiceToken(t *testing.T, client *http.Client, authBase, clientID, clientSecret string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"client_id": clientID, "client_secret": clientSecret})
	status, env := httpJSON(t, client, http.MethodPost, authBase+"/auth/service-token", "", string(body))
	expectAPI(t, status, env, 200, 0)
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(env.Data, &out); err != nil || out.AccessToken == "" {
		t.Fatal("service-token response missing access_token")
	}
	return out.AccessToken
}

func TestHTTPAgainstRealAuthAndPostgres(t *testing.T) {
	dsn := os.Getenv("USER_TEST_DATABASE_URL")
	authBase := strings.TrimRight(os.Getenv("USER_TEST_AUTH_BASE_URL"), "/")
	clientID := os.Getenv("USER_TEST_SERVICE_CLIENT_ID")
	clientSecret := os.Getenv("USER_TEST_SERVICE_CLIENT_SECRET")
	if dsn == "" || authBase == "" || clientID == "" || clientSecret == "" {
		t.Skip("set USER_TEST_DATABASE_URL, USER_TEST_AUTH_BASE_URL, USER_TEST_SERVICE_CLIENT_ID, USER_TEST_SERVICE_CLIENT_SECRET against scratch databases")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	store, err := repo.Open(ctx, dsn)
	if err != nil {
		t.Fatalf("repo.Open: %v", err)
	}
	defer store.Close()
	verifier := auth.NewVerifier(auth.Options{JWKSURL: authBase + "/auth/.well-known/jwks.json", Issuer: "auth-service", Audience: "retain-the-word", HTTPClient: &http.Client{Timeout: 3 * time.Second}})
	srv := httptest.NewServer(New(service.New(store), verifier, slog.New(slog.NewTextHandler(io.Discard, nil))))
	defer srv.Close()
	client := &http.Client{Timeout: 10 * time.Second}

	email := "user-it-" + randomHex(t, 8) + "@example.invalid"
	password := "pw-" + randomHex(t, 16)
	regBody, _ := json.Marshal(map[string]string{"email": email, "password": password, "nickname": "integration"})
	status, env := httpJSON(t, client, http.MethodPost, authBase+"/auth/register", "", string(regBody))
	expectAPI(t, status, env, 200, 0)
	var tokenPair struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(env.Data, &tokenPair); err != nil || tokenPair.AccessToken == "" {
		t.Fatal("register response missing access_token")
	}
	userToken := tokenPair.AccessToken
	subject := jwtSubject(t, userToken)
	numericID, err := strconv.ParseInt(subject, 10, 64)
	if err != nil || numericID <= 0 {
		t.Fatalf("auth token sub is not a positive numeric user id: %q", subject)
	}
	cleanup, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect cleanup connection: %v", err)
	}
	defer cleanup.Close(ctx)
	defer func() {
		_, _ = cleanup.Exec(context.Background(), "DELETE FROM user_settings WHERE user_id=$1", numericID)
	}()

	// Unauthenticated and spoofed legacy identity headers never identify a user.
	for _, hdr := range []string{"", "X-User-Id: " + subject, "X-Service: user-service", "X-Internal-Token: legacy"} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+"/users/me/settings", nil)
		for _, line := range strings.Split(hdr, "\n") {
			if line == "" {
				continue
			}
			parts := strings.SplitN(line, ": ", 2)
			req.Header.Set(parts[0], parts[1])
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var e testEnvelope
		_ = json.NewDecoder(resp.Body).Decode(&e)
		resp.Body.Close()
		expectAPI(t, resp.StatusCode, e, 401, 20001)
	}

	// First read lazily creates defaults for exactly the verified sub.
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/me/settings", userToken, "")
	expectAPI(t, status, env, 200, 0)
	s, fields := decodeSettings(t, env.Data)
	if *s.DailyRememberLimit != 20 || *s.AutoPopupDiscern != true || *s.HintEnabled != true || *s.FSRSModelKind != "universal" || string(fields["current_book_uid"]) != "null" {
		t.Fatalf("default settings = %s", env.Data)
	}
	var n int
	if err := cleanup.QueryRow(ctx, "SELECT count(*) FROM user_settings WHERE user_id=$1", numericID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("settings rows for auth user = %d, %v", n, err)
	}

	// Partial update, explicit null clear, empty object, and boundaries.
	status, env = httpJSON(t, client, http.MethodPut, srv.URL+"/users/me/settings", userToken, `{"daily_remember_limit":25,"fsrs_model_kind":"personalized"}`)
	expectAPI(t, status, env, 200, 0)
	s, _ = decodeSettings(t, env.Data)
	if *s.DailyRememberLimit != 25 || *s.FSRSModelKind != "personalized" || *s.HintEnabled != true || s.CurrentBookUID != nil {
		t.Fatalf("partial update response = %s", env.Data)
	}
	status, env = httpJSON(t, client, http.MethodPut, srv.URL+"/users/me/settings", userToken, `{"current_book_uid":"b_cet4","hint_enabled":false,"auto_popup_discern":false}`)
	expectAPI(t, status, env, 200, 0)
	s, _ = decodeSettings(t, env.Data)
	if s.CurrentBookUID == nil || *s.CurrentBookUID != "b_cet4" || *s.HintEnabled != false || *s.AutoPopupDiscern != false || *s.DailyRememberLimit != 25 {
		t.Fatalf("set fields response = %s", env.Data)
	}
	status, env = httpJSON(t, client, http.MethodPut, srv.URL+"/users/me/settings", userToken, `{}`)
	expectAPI(t, status, env, 200, 0)
	s, _ = decodeSettings(t, env.Data)
	if s.CurrentBookUID == nil || *s.CurrentBookUID != "b_cet4" || *s.DailyRememberLimit != 25 {
		t.Fatalf("empty PUT changed settings = %s", env.Data)
	}
	status, env = httpJSON(t, client, http.MethodPut, srv.URL+"/users/me/settings", userToken, `{"current_book_uid":null}`)
	expectAPI(t, status, env, 200, 0)
	s, _ = decodeSettings(t, env.Data)
	if s.CurrentBookUID != nil || *s.DailyRememberLimit != 25 {
		t.Fatalf("null clear response = %s", env.Data)
	}
	for _, raw := range []string{`{"daily_remember_limit":5}`, `{"daily_remember_limit":50}`} {
		status, env = httpJSON(t, client, http.MethodPut, srv.URL+"/users/me/settings", userToken, raw)
		expectAPI(t, status, env, 200, 0)
	}
	// Return to a distinctive final state observed through the internal API.
	status, env = httpJSON(t, client, http.MethodPut, srv.URL+"/users/me/settings", userToken, `{"daily_remember_limit":50,"current_book_uid":"b_cet4","fsrs_model_kind":"personalized"}`)
	expectAPI(t, status, env, 200, 0)
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/me/settings", userToken, "")
	expectAPI(t, status, env, 200, 0)
	finalSettings, _ := decodeSettings(t, env.Data)

	invalid := []string{
		`{"daily_remember_limit":4}`, `{"daily_remember_limit":51}`, `{"daily_remember_limit":"20"}`,
		`{"daily_remember_limit":20.0}`, `{"daily_remember_limit":null}`, `{"current_book_id":4}`,
		`{"timezone":"Asia/Shanghai"}`, `{"current_book_uid":""}`, `{"current_book_uid":"   "}`,
		`{"current_book_uid":1}`, `{"current_book_uid":"` + strings.Repeat("a", 33) + `"}`,
		`{"hint_enabled":null}`, `{"hint_enabled":"true"}`, `{"fsrs_model_kind":"other"}`,
		`[]`, `null`, `{"hint_enabled":true} {}`, ``,
	}
	for _, raw := range invalid {
		status, env = httpJSON(t, client, http.MethodPut, srv.URL+"/users/me/settings", userToken, raw)
		expectAPI(t, status, env, 400, 10001)
	}
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/me/settings", userToken, "")
	expectAPI(t, status, env, 200, 0)
	afterInvalid, _ := decodeSettings(t, env.Data)
	if *afterInvalid.DailyRememberLimit != *finalSettings.DailyRememberLimit || *afterInvalid.FSRSModelKind != *finalSettings.FSRSModelKind || afterInvalid.CurrentBookUID == nil || finalSettings.CurrentBookUID == nil || *afterInvalid.CurrentBookUID != *finalSettings.CurrentBookUID || *afterInvalid.HintEnabled != *finalSettings.HintEnabled {
		t.Fatal("an invalid PUT mutated stored settings")
	}

	// FSRS status is the fixed P2 placeholder and never exposes other fields.
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/me/fsrs-model-status", userToken, "")
	expectAPI(t, status, env, 200, 0)
	var fsrs map[string]json.RawMessage
	if err := json.Unmarshal(env.Data, &fsrs); err != nil || len(fsrs) != 2 {
		t.Fatalf("fsrs status shape invalid: %s", env.Data)
	}
	if string(fsrs["model_kind"]) != `"personalized"` {
		t.Fatalf("fsrs model_kind = %s", fsrs["model_kind"])
	}
	var training map[string]json.RawMessage
	if err := json.Unmarshal(fsrs["training"], &training); err != nil || len(training) != 2 || string(training["status"]) != `"not_started"` || string(training["params_version"]) != `null` {
		t.Fatalf("training placeholder invalid: %s", fsrs["training"])
	}

	serviceToken := getServiceToken(t, client, authBase, clientID, clientSecret)
	// Internal GET uses the service token and returns the user-visible settings only.
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/internal/settings/"+subject, serviceToken, "")
	expectAPI(t, status, env, 200, 0)
	internal, _ := decodeSettings(t, env.Data)
	if *internal.DailyRememberLimit != *finalSettings.DailyRememberLimit || *internal.HintEnabled != *finalSettings.HintEnabled || *internal.FSRSModelKind != *finalSettings.FSRSModelKind || internal.CurrentBookUID == nil || finalSettings.CurrentBookUID == nil || *internal.CurrentBookUID != *finalSettings.CurrentBookUID {
		t.Fatal("internal settings differ from user-visible settings")
	}

	// Role separation: service token cannot use user routes, user token cannot use service route.
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/me/settings", serviceToken, "")
	expectAPI(t, status, env, 403, 30001)
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/internal/settings/"+subject, userToken, "")
	expectAPI(t, status, env, 403, 30001)

	if narrowID, narrowSecret := os.Getenv("USER_TEST_NARROW_SERVICE_CLIENT_ID"), os.Getenv("USER_TEST_NARROW_SERVICE_CLIENT_SECRET"); narrowID != "" && narrowSecret != "" {
		narrowToken := getServiceToken(t, client, authBase, narrowID, narrowSecret)
		status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/internal/settings/"+subject, narrowToken, "")
		expectAPI(t, status, env, 403, 30001)
	} else {
		t.Log("narrow-scope auth client env not set; wrong-scope integration case not exercised")
	}

	// Positive path with internally lazily creating another arbitrary numeric id.
	otherID := numericID + 1
	defer func() {
		_, _ = cleanup.Exec(context.Background(), "DELETE FROM user_settings WHERE user_id=$1", otherID)
	}()
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/internal/settings/"+strconv.FormatInt(otherID, 10), serviceToken, "")
	expectAPI(t, status, env, 200, 0)
	other, _ := decodeSettings(t, env.Data)
	if *other.DailyRememberLimit != 20 || *other.FSRSModelKind != "universal" || other.CurrentBookUID != nil {
		t.Fatal("internal GET did not lazily create defaults")
	}
	for _, bad := range []string{"abc", "0", "-1", "9223372036854775808"} {
		status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/internal/settings/"+bad, serviceToken, "")
		expectAPI(t, status, env, 400, 10001)
	}

	// Old routes and old identity headers must remain gone.
	for _, path := range []string{"/users/auth/register", "/users/auth/login", "/users/me", "/users/internal/auth/verify"} {
		status, env = httpJSON(t, client, http.MethodPost, srv.URL+path, userToken, `{}`)
		expectAPI(t, status, env, 404, 40001)
	}
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/me/settings", userToken, "")
	expectAPI(t, status, env, 200, 0)

	// A real-signed token with a tampered signature is rejected.
	parts := strings.Split(userToken, ".")
	sig := []byte(parts[2])
	if sig[0] == 'A' {
		sig[0] = 'B'
	} else {
		sig[0] = 'A'
	}
	badToken := parts[0] + "." + parts[1] + "." + string(sig)
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/users/me/settings", badToken, "")
	expectAPI(t, status, env, 401, 20001)

	// Health endpoints are public and readyz checks the real database.
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/healthz", "", "")
	expectAPI(t, status, env, 200, 0)
	if !strings.Contains(string(env.Data), `"service":"user-service"`) {
		t.Fatalf("healthz data = %s", env.Data)
	}
	status, env = httpJSON(t, client, http.MethodGet, srv.URL+"/readyz", "", "")
	expectAPI(t, status, env, 200, 0)
	if !strings.Contains(string(env.Data), `"status":"ready"`) {
		t.Fatalf("readyz data = %s", env.Data)
	}
}

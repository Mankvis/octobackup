package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Mankvis/octobackup/internal/config"
)

type stubTargetProbeController struct {
	cfg       config.Config
	lastProbe TargetProbeRequest
	probeRes  TargetProbeResult
	probeErr  error
}

func (s *stubTargetProbeController) Config() config.Config { return s.cfg }
func (s *stubTargetProbeController) ConfigPath() string    { return "" }
func (s *stubTargetProbeController) Writable() bool        { return true }
func (s *stubTargetProbeController) Apply(context.Context, config.Config, map[string]string) error {
	return nil
}
func (s *stubTargetProbeController) ProbeSource(context.Context, ProbeRequest) (ProbeResult, error) {
	return ProbeResult{}, nil
}
func (s *stubTargetProbeController) ProbeTarget(_ context.Context, req TargetProbeRequest) (TargetProbeResult, error) {
	s.lastProbe = req
	return s.probeRes, s.probeErr
}

func TestOAuthProvidersStartCallbackAndTokenRef(t *testing.T) {
	// Reset global oauthStore between tests.
	oauthStore.Lock()
	oauthStore.sessions = map[string]oauthSession{}
	oauthStore.tokens = map[string]oauthToken{}
	oauthStore.Unlock()

	// Mock OAuth token server returning an XSS-attempting email in account metadata.
	evilEmail := `user"</script><img src=x onerror=alert(1)>@example.com`
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.FormValue("code") != "auth-code-123" || r.FormValue("code_verifier") == "" {
			http.Error(w, "invalid code or pkce", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-secret-xyz",
			"refresh_token": "refresh-secret-xyz",
			"token_type":    "Bearer",
			"email":         evilEmail,
		})
	}))
	defer tokenSrv.Close()

	origProvider := oauthProviders["gdrive"]
	oauthProviders["gdrive"] = struct{ Auth, Token string }{
		Auth:  "https://accounts.google.com/o/oauth2/v2/auth",
		Token: tokenSrv.URL,
	}
	defer func() { oauthProviders["gdrive"] = origProvider }()

	t.Setenv("OCTOBACKUP_OAUTH_GDRIVE_CLIENT_ID", "env-client-id")
	t.Setenv("OCTOBACKUP_OAUTH_GDRIVE_CLIENT_SECRET", "env-client-secret")
	t.Setenv("OCTOBACKUP_OAUTH_ONEDRIVE_CLIENT_ID", "")
	t.Setenv("OCTOBACKUP_OAUTH_ONEDRIVE_CLIENT_SECRET", "")

	ctrl := &stubTargetProbeController{
		cfg: config.Config{
			Backup: config.Backup{DataDir: t.TempDir()},
		},
		probeRes: TargetProbeResult{OK: true, Message: "probe ok"},
	}
	h := NewWithOptions(context.Background(), Options{
		HTTP:             config.HTTP{Token: "api-secret"},
		DataDir:          ctrl.cfg.Backup.DataDir,
		Runner:           noopRunner{},
		ConfigController: ctrl,
	}).Handler

	// 1. GET /api/v1/oauth/providers requires auth.
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/api/v1/oauth/providers", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/providers", nil)
	req.Header.Set("Authorization", "Bearer api-secret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("providers status %d: %s", rec.Code, rec.Body.String())
	}
	var provResp struct {
		Providers map[string]map[string]bool `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &provResp); err != nil {
		t.Fatal(err)
	}
	if !provResp.Providers["gdrive"]["configured"] || provResp.Providers["onedrive"]["configured"] {
		t.Fatalf("unexpected provider status: %+v", provResp.Providers)
	}

	// 2. Reject redirect URIs with userinfo, while accepting a manual localhost redirect.
	badStart := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/start", strings.NewReader(`{"provider":"gdrive","redirect_uri":"https://user@host/cb"}`))
	badStart.Header.Set("Authorization", "Bearer api-secret")
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badStart)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad redirect_uri, got %d", badRec.Code)
	}
	localStart := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/start", strings.NewReader(`{"provider":"gdrive","redirect_uri":"http://localhost:8080"}`))
	localStart.Header.Set("Authorization", "Bearer api-secret")
	localRec := httptest.NewRecorder()
	h.ServeHTTP(localRec, localStart)
	if localRec.Code != http.StatusOK {
		t.Fatalf("localhost redirect start status %d: %s", localRec.Code, localRec.Body.String())
	}

	// 3. Valid POST /api/v1/oauth/start issues state and PKCE challenge.
	startReq := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/start", strings.NewReader(`{"provider":"gdrive"}`))
	startReq.Header.Set("Authorization", "Bearer api-secret")
	startRec := httptest.NewRecorder()
	h.ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusOK {
		t.Fatalf("start status %d: %s", startRec.Code, startRec.Body.String())
	}
	var startResp struct {
		AuthorizeURL string `json:"authorize_url"`
		State        string `json:"state"`
	}
	if err := json.Unmarshal(startRec.Body.Bytes(), &startResp); err != nil {
		t.Fatal(err)
	}
	authURL, err := url.Parse(startResp.AuthorizeURL)
	if err != nil || authURL.Query().Get("code_challenge_method") != "S256" || startResp.State == "" {
		t.Fatalf("unexpected authorize_url: %+v", startResp)
	}

	// 4. GET /api/v1/oauth/callback exchanges code, returns XSS-safe nonce-CSP HTML, and never leaks raw token.
	cbReq := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/callback?state="+url.QueryEscape(startResp.State)+"&code=auth-code-123", nil)
	cbRec := httptest.NewRecorder()
	h.ServeHTTP(cbRec, cbReq)
	if cbRec.Code != http.StatusOK {
		t.Fatalf("callback status %d", cbRec.Code)
	}
	csp := cbRec.Header().Get("Content-Security-Policy")
	if strings.Contains(csp, "script-src 'unsafe-inline'") || !strings.Contains(csp, "script-src 'nonce-") {
		t.Fatalf("weak CSP on callback: %q", csp)
	}
	body := cbRec.Body.String()
	if strings.Contains(body, "access-secret-xyz") || strings.Contains(body, "refresh-secret-xyz") {
		t.Fatalf("raw OAuth token leaked in callback HTML: %s", body)
	}
	if strings.Contains(body, "</script><img") {
		t.Fatalf("unescaped script breakout in callback HTML: %s", body)
	}

	// Extract issued token_ref from store.
	oauthStore.Lock()
	if len(oauthStore.tokens) != 1 {
		oauthStore.Unlock()
		t.Fatalf("expected 1 stored oauth token, got %d", len(oauthStore.tokens))
	}
	var tokenRef string
	for k := range oauthStore.tokens {
		tokenRef = k
	}
	oauthStore.Unlock()

	// Replaying the same state must fail cleanly.
	replayRec := httptest.NewRecorder()
	h.ServeHTTP(replayRec, httptest.NewRequest(http.MethodGet, "/api/v1/oauth/callback?state="+url.QueryEscape(startResp.State)+"&code=auth-code-123", nil))
	if !strings.Contains(replayRec.Body.String(), "expired or invalid") {
		t.Fatalf("expected replay rejection, got: %s", replayRec.Body.String())
	}

	// 5. POST /api/v1/targets/probe with oauth_ref: peeks non-destructively (does NOT consume ref or write disk).
	probeReq := httptest.NewRequest(http.MethodPost, "/api/v1/targets/probe", strings.NewReader(`{"type":"gdrive","token":"oauth_ref:`+tokenRef+`"}`))
	probeReq.Header.Set("Authorization", "Bearer api-secret")
	probeRec := httptest.NewRecorder()
	h.ServeHTTP(probeRec, probeReq)
	if probeRec.Code != http.StatusOK {
		t.Fatalf("probe with oauth_ref failed (%d): %s", probeRec.Code, probeRec.Body.String())
	}
	if !strings.Contains(ctrl.lastProbe.Token, "access-secret-xyz") || ctrl.lastProbe.ClientSecret != "env-client-secret" {
		t.Fatalf("probe did not resolve oauth_ref cleanly")
	}

	// ConsumeOAuthReference must STILL succeed after probe (and fail on second consume).
	bundle, err := ConsumeOAuthReference(tokenRef, "gdrive")
	if err != nil || !strings.Contains(bundle.Token, "refresh-secret-xyz") {
		t.Fatalf("consume after probe failed: %v", err)
	}
	if _, err := ConsumeOAuthReference(tokenRef, "gdrive"); err == nil {
		t.Fatal("expected second consume of same oauth_ref to fail")
	}

	// 6. Reject API_TOKEN as token_env in target probe.
	apiTokProbe := httptest.NewRequest(http.MethodPost, "/api/v1/targets/probe", strings.NewReader(`{"type":"github","token_env":"API_TOKEN"}`))
	apiTokProbe.Header.Set("Authorization", "Bearer api-secret")
	apiTokRec := httptest.NewRecorder()
	h.ServeHTTP(apiTokRec, apiTokProbe)
	if apiTokRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when probing with API_TOKEN, got %d", apiTokRec.Code)
	}
}

func TestOAuthManualExchange(t *testing.T) {
	oauthStore.Lock()
	oauthStore.sessions = map[string]oauthSession{}
	oauthStore.tokens = map[string]oauthToken{}
	oauthStore.Unlock()
	defer func() {
		oauthStore.Lock()
		oauthStore.sessions = map[string]oauthSession{}
		oauthStore.tokens = map[string]oauthToken{}
		oauthStore.Unlock()
	}()

	var seenVerifier, seenCode string
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse token form: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		seenCode, seenVerifier = r.FormValue("code"), r.FormValue("code_verifier")
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "access-secret", "refresh_token": "refresh-secret", "email": "account@example.com"})
	}))
	defer tokenSrv.Close()
	origProvider := oauthProviders["gdrive"]
	oauthProviders["gdrive"] = struct{ Auth, Token string }{Auth: "https://accounts.google.com/o/oauth2/v2/auth", Token: tokenSrv.URL}
	defer func() { oauthProviders["gdrive"] = origProvider }()
	srv := NewWithOptions(context.Background(), Options{HTTP: config.HTTP{Token: "api-secret"}, Runner: noopRunner{}})
	h := srv.Handler

	request := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/exchange", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer api-secret")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := httptest.NewRecorder(); func() bool {
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/oauth/exchange", strings.NewReader(`{}`)))
		return rec.Code == http.StatusUnauthorized
	}() == false {
		t.Fatalf("exchange without auth: %d", rec.Code)
	}
	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"token":"api-secret"}`))
	loginReq.RemoteAddr = "127.0.0.1:12345"
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK || len(loginRec.Result().Cookies()) == 0 {
		t.Fatalf("login for CSRF test: %d %s", loginRec.Code, loginRec.Body.String())
	}
	csrfReq := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/exchange", strings.NewReader(`{}`))
	csrfReq.AddCookie(loginRec.Result().Cookies()[0])
	csrfRec := httptest.NewRecorder()
	h.ServeHTTP(csrfRec, csrfReq)
	if csrfRec.Code != http.StatusForbidden {
		t.Fatalf("cookie exchange without CSRF: %d", csrfRec.Code)
	}

	startReq := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/start", strings.NewReader(`{"provider":"gdrive","client_id":"inline-id","client_secret":"inline-secret"}`))
	startReq.Header.Set("Authorization", "Bearer api-secret")
	startRec := httptest.NewRecorder()
	h.ServeHTTP(startRec, startReq)
	if startRec.Code != http.StatusOK {
		t.Fatalf("start status %d: %s", startRec.Code, startRec.Body.String())
	}
	var start struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal(startRec.Body.Bytes(), &start); err != nil {
		t.Fatal(err)
	}
	verifier := func() string {
		oauthStore.Lock()
		defer oauthStore.Unlock()
		return oauthStore.sessions[start.State].Verifier
	}()
	callback := "http://localhost:8080/?code=auth-code-123&state=" + url.QueryEscape(start.State) + "&session_state=foo"
	rec := request(`{"provider":"gdrive","code":` + strconvQuote(callback) + `}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("URL exchange %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Pragma") != "no-cache" {
		t.Fatalf("missing no-cache headers: %+v", rec.Header())
	}
	if seenCode != "auth-code-123" || seenVerifier == "" || seenVerifier != verifier {
		t.Fatalf("exchange form code=%q verifier=%q, want saved PKCE verifier", seenCode, seenVerifier)
	}
	var result struct {
		OK       bool   `json:"ok"`
		Provider string `json:"provider"`
		Account  string `json:"account"`
		TokenRef string `json:"token_ref"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.OK || result.Provider != "gdrive" || result.Account != "account@example.com" || len(result.TokenRef) < 40 {
		t.Fatalf("unexpected exchange response: %+v", result)
	}
	if strings.Contains(rec.Body.String(), "access-secret") || strings.Contains(rec.Body.String(), "refresh-secret") {
		t.Fatalf("raw tokens leaked: %s", rec.Body.String())
	}
	bundle, err := ConsumeOAuthReference(result.TokenRef, "gdrive")
	if err != nil || !strings.Contains(bundle.Token, "access-secret") || !strings.Contains(bundle.Token, "refresh-secret") || bundle.ClientSecret != "inline-secret" {
		t.Fatalf("consume reference: %v, %+v", err, bundle)
	}
	if replay := request(`{"provider":"gdrive","state":` + strconvQuote(start.State) + `,"code":"auth-code-123"}`); replay.Code != http.StatusBadRequest {
		t.Fatalf("replay status %d: %s", replay.Code, replay.Body.String())
	}

	// Raw pasted code with trailing query parameters is reduced to the code itself.
	if raw := request(`{"provider":"gdrive","code":"raw-code-456&session_state=foo","client_id":"direct-id","client_secret":"direct-secret","redirect_uri":"http://localhost:8080"}`); raw.Code != http.StatusOK {
		t.Fatalf("direct raw exchange %d: %s", raw.Code, raw.Body.String())
	}
	if seenCode != "raw-code-456" || seenVerifier != "" {
		t.Fatalf("direct exchange code=%q verifier=%q", seenCode, seenVerifier)
	}
}

func TestOAuthStatusPollingAfterCallback(t *testing.T) {
	oauthStore.Lock()
	oauthStore.sessions = map[string]oauthSession{}
	oauthStore.tokens = map[string]oauthToken{}
	oauthStore.results = map[string]oauthResult{}
	oauthStore.Unlock()

	inFlightStarted := make(chan struct{})
	releaseToken := make(chan struct{})
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(inFlightStarted)
		<-releaseToken
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "od-access",
			"refresh_token": "od-refresh",
			"token_type":    "Bearer",
			"expires_in":    3600,
			"email":         "me@outlook.com",
		})
	}))
	defer tokenSrv.Close()
	orig := oauthProviders["onedrive"]
	oauthProviders["onedrive"] = struct{ Auth, Token string }{Auth: orig.Auth, Token: tokenSrv.URL}
	defer func() { oauthProviders["onedrive"] = orig }()

	h := NewWithOptions(context.Background(), Options{HTTP: config.HTTP{Token: "api-secret"}, Runner: noopRunner{}}).Handler

	startReq := httptest.NewRequest(http.MethodPost, "/api/v1/oauth/start", strings.NewReader(`{"provider":"onedrive","client_id":"cid","client_secret":"csec","redirect_uri":"http://localhost:8080/api/v1/oauth/callback"}`))
	startReq.Header.Set("Authorization", "Bearer api-secret")
	startRec := httptest.NewRecorder()
	h.ServeHTTP(startRec, startReq)
	var start struct{ State string `json:"state"` }
	_ = json.Unmarshal(startRec.Body.Bytes(), &start)

	// Before callback: status is pending.
	stReq := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/status?state="+url.QueryEscape(start.State), nil)
	stReq.Header.Set("Authorization", "Bearer api-secret")
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, stReq)
	if !strings.Contains(stRec.Body.String(), `"status":"pending"`) {
		t.Fatalf("expected pending, got: %s", stRec.Body.String())
	}

	// Simulate callback running in background and check status WHILE token exchange is in-flight!
	cbDone := make(chan int, 1)
	go func() {
		cbRec := httptest.NewRecorder()
		h.ServeHTTP(cbRec, httptest.NewRequest(http.MethodGet, "/api/v1/oauth/callback?state="+url.QueryEscape(start.State)+"&code=od-code", nil))
		cbDone <- cbRec.Code
	}()
	<-inFlightStarted

	midReq := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/status?state="+url.QueryEscape(start.State), nil)
	midReq.Header.Set("Authorization", "Bearer api-secret")
	midRec := httptest.NewRecorder()
	h.ServeHTTP(midRec, midReq)
	if !strings.Contains(midRec.Body.String(), `"status":"pending"`) {
		t.Fatalf("expected pending while exchange in-flight (not expired!), got: %s", midRec.Body.String())
	}

	close(releaseToken)
	if code := <-cbDone; code != http.StatusOK {
		t.Fatalf("callback status %d", code)
	}

	// Polling status returns done with opaque token_ref (and never raw token).
	stReq2 := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/status?state="+url.QueryEscape(start.State), nil)
	stReq2.Header.Set("Authorization", "Bearer api-secret")
	stRec2 := httptest.NewRecorder()
	h.ServeHTTP(stRec2, stReq2)
	var st struct {
		Status   string `json:"status"`
		OK       bool   `json:"ok"`
		Account  string `json:"account"`
		TokenRef string `json:"token_ref"`
	}
	_ = json.Unmarshal(stRec2.Body.Bytes(), &st)
	if st.Status != "done" || !st.OK || st.Account != "me@outlook.com" || st.TokenRef == "" {
		t.Fatalf("unexpected done status: %s", stRec2.Body.String())
	}
	if strings.Contains(stRec2.Body.String(), "od-access") || strings.Contains(stRec2.Body.String(), "od-refresh") {
		t.Fatalf("raw token leaked in status: %s", stRec2.Body.String())
	}

	// Stored token JSON must include computed RFC3339 expiry for rclone.
	bundle, err := ConsumeOAuthReference(st.TokenRef, "onedrive")
	if err != nil || !strings.Contains(bundle.Token, `"expiry":`) {
		t.Fatalf("expected expiry in stored token: %v %s", err, bundle.Token)
	}

	// Second status poll sees expired (single-use result).
	stReq3 := httptest.NewRequest(http.MethodGet, "/api/v1/oauth/status?state="+url.QueryEscape(start.State), nil)
	stReq3.Header.Set("Authorization", "Bearer api-secret")
	stRec3 := httptest.NewRecorder()
	h.ServeHTTP(stRec3, stReq3)
	if !strings.Contains(stRec3.Body.String(), `"status":"expired"`) {
		t.Fatalf("expected expired on second poll, got: %s", stRec3.Body.String())
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

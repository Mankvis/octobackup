package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type oauthSession struct {
	Provider, ClientID, ClientSecret, RedirectURI, Verifier string
	Manual                                                  bool
	Expires                                                 time.Time
}
type oauthToken struct {
	Provider, Value, ClientSecret, Account string
	Expires                                time.Time
}
type oauthResult struct {
	Pending                            bool
	OK                                 bool
	Provider, Account, TokenRef, Error string
	Expires                            time.Time
}
type OAuthBundle struct{ Token, ClientSecret, Account string }
type oauthMemory struct {
	sync.Mutex
	sessions map[string]oauthSession
	tokens   map[string]oauthToken
	results  map[string]oauthResult
}

var oauthStore = oauthMemory{
	sessions: map[string]oauthSession{},
	tokens:   map[string]oauthToken{},
	results:  map[string]oauthResult{},
}

type oauthStartRequest struct {
	TargetID     string `json:"target_id"`
	Provider     string `json:"provider"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RedirectURI  string `json:"redirect_uri"`
	Manual       bool   `json:"manual"`
}

func (h *handlers) resolveSavedOAuthCreds(targetID, provider, clientID, clientSecret string) (string, string) {
	targetID = strings.TrimSpace(targetID)
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	if targetID != "" && h.configCtrl != nil {
		for _, t := range h.configCtrl.Config().Targets {
			if t.ID == targetID && t.Type == provider {
				if clientID == "" {
					clientID = strings.TrimSpace(t.OAuthClientID)
				}
				if clientSecret == "" {
					clientSecret = strings.TrimSpace(t.ClientSecret)
				}
				break
			}
		}
	}
	prefix := "OCTOBACKUP_OAUTH_" + strings.ToUpper(provider) + "_"
	if clientID == "" {
		clientID = osGet(prefix + "CLIENT_ID")
	}
	if clientSecret == "" {
		clientSecret = osGet(prefix + "CLIENT_SECRET")
	}
	return clientID, clientSecret
}

var oauthProviders = map[string]struct{ Auth, Token string }{"gdrive": {"https://accounts.google.com/o/oauth2/v2/auth", "https://oauth2.googleapis.com/token"}, "onedrive": {"https://login.microsoftonline.com/common/oauth2/v2.0/authorize", "https://login.microsoftonline.com/common/oauth2/v2.0/token"}, "dropbox": {"https://www.dropbox.com/oauth2/authorize", "https://api.dropboxapi.com/oauth2/token"}, "aliyundrive": {"https://auth.aliyundrive.com/v2/oauth/authorize", "https://auth.aliyundrive.com/v2/oauth/token"}}

func (h *handlers) oauthProviders(w http.ResponseWriter, r *http.Request) {
	if ok, _ := h.requireAuth(w, r); !ok {
		return
	}
	out := map[string]map[string]bool{}
	for p := range oauthProviders {
		prefix := "OCTOBACKUP_OAUTH_" + strings.ToUpper(p) + "_"
		out[p] = map[string]bool{"configured": osGet(prefix+"CLIENT_ID") != "" && osGet(prefix+"CLIENT_SECRET") != ""}
	}
	respond(w, http.StatusOK, map[string]any{"providers": out})
}
func osGet(s string) string { return strings.TrimSpace(os.Getenv(s)) }
func (h *handlers) oauthStart(w http.ResponseWriter, r *http.Request) {
	ok, cookie := h.requireAuth(w, r)
	if !ok {
		return
	}
	if cookie && !checkCSRF(w, r) {
		return
	}
	var q oauthStartRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid OAuth request"})
		return
	}
	p, exists := oauthProviders[q.Provider]
	if !exists {
		respond(w, http.StatusBadRequest, map[string]string{"error": "unsupported OAuth provider"})
		return
	}
	q.ClientID, q.ClientSecret = h.resolveSavedOAuthCreds(q.TargetID, q.Provider, q.ClientID, q.ClientSecret)
	if q.ClientID == "" || q.ClientSecret == "" {
		respond(w, http.StatusBadRequest, map[string]string{"error": "OAuth client credentials are not configured"})
		return
	}
	redirect := q.RedirectURI
	if redirect == "" {
		redirect = scheme(r) + "://" + r.Host + "/api/v1/oauth/callback"
	}
	u, e := url.Parse(redirect)
	if e != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid redirect_uri"})
		return
	}
	var stateRaw, verRaw [32]byte
	if _, e = rand.Read(stateRaw[:]); e != nil {
		respond(w, 500, map[string]string{"error": "could not create OAuth session"})
		return
	}
	if _, e = rand.Read(verRaw[:]); e != nil {
		respond(w, 500, map[string]string{"error": "could not create OAuth session"})
		return
	}
	stateKey := base64.RawURLEncoding.EncodeToString(stateRaw[:])
	verifier := base64.RawURLEncoding.EncodeToString(verRaw[:])
	hash := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(hash[:])
	oauthStore.Lock()
	pruneOAuth(time.Now())
	if len(oauthStore.sessions) >= 64 {
		oauthStore.Unlock()
		respond(w, 503, map[string]string{"error": "OAuth session capacity reached"})
		return
	}
	oauthStore.sessions[stateKey] = oauthSession{Provider: q.Provider, ClientID: q.ClientID, ClientSecret: q.ClientSecret, RedirectURI: redirect, Verifier: verifier, Manual: q.Manual, Expires: time.Now().Add(10 * time.Minute)}
	oauthStore.Unlock()
	auth, _ := url.Parse(p.Auth)
	v := auth.Query()
	v.Set("client_id", q.ClientID)
	v.Set("redirect_uri", redirect)
	v.Set("response_type", "code")
	v.Set("state", stateKey)
	v.Set("code_challenge", challenge)
	v.Set("code_challenge_method", "S256")
	switch q.Provider {
	case "gdrive":
		v.Set("scope", "https://www.googleapis.com/auth/drive.file email profile")
		v.Set("access_type", "offline")
		v.Set("prompt", "consent")
	case "onedrive":
		v.Set("scope", "offline_access Files.ReadWrite User.Read")
	case "dropbox":
		v.Set("token_access_type", "offline")
	case "aliyundrive":
		v.Set("scope", "user:base,file:all:read,file:all:write")
	}
	auth.RawQuery = v.Encode()
	respond(w, http.StatusOK, map[string]string{"authorize_url": auth.String(), "state": stateKey})
}

type oauthExchangeRequest struct {
	TargetID     string `json:"target_id"`
	Provider     string `json:"provider"`
	State        string `json:"state"`
	Code         string `json:"code"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
	RedirectURI  string `json:"redirect_uri"`
}

func extractOAuthCode(raw string) (code string, extractedState string, providerErr string) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://") {
		u, err := url.Parse(raw)
		if err != nil {
			return "", "", ""
		}
		q := u.Query()
		if pe := formatOAuthQueryError(q); pe != "" {
			return "", strings.TrimSpace(q.Get("state")), pe
		}
		return strings.TrimSpace(q.Get("code")), strings.TrimSpace(q.Get("state")), ""
	}

	if strings.HasPrefix(raw, "?") {
		raw = strings.TrimPrefix(raw, "?")
	}
	if strings.HasPrefix(raw, "error=") {
		if values, err := url.ParseQuery(raw); err == nil {
			if pe := formatOAuthQueryError(values); pe != "" {
				return "", strings.TrimSpace(values.Get("state")), pe
			}
		}
	}
	if strings.HasPrefix(raw, "code=") {
		values, err := url.ParseQuery(raw)
		if err == nil {
			return strings.TrimSpace(values.Get("code")), strings.TrimSpace(values.Get("state")), ""
		}
		value := raw[len("code="):]
		if i := strings.IndexAny(value, "&#"); i >= 0 {
			value = value[:i]
		}
		return strings.TrimSpace(value), "", ""
	}
	if i := strings.IndexAny(raw, "&#"); i >= 0 {
		raw = raw[:i]
	}
	if strings.Contains(raw, "%") {
		if decoded, err := url.PathUnescape(raw); err == nil {
			raw = decoded
		}
	}
	return strings.TrimSpace(raw), "", ""
}

func formatOAuthQueryError(q url.Values) string {
	errCode := strings.TrimSpace(q.Get("error"))
	if errCode == "" {
		return ""
	}
	desc := strings.TrimSpace(q.Get("error_description"))
	if len(desc) > 220 {
		desc = desc[:220] + "..."
	}
	if desc != "" {
		return errCode + ": " + desc
	}
	return errCode
}

func validOAuthRedirect(redirect string) bool {
	u, err := url.Parse(redirect)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && u.Fragment == ""
}

func (h *handlers) oauthExchange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if ok, cookie := h.requireAuth(w, r); !ok {
		return
	} else if cookie && !checkCSRF(w, r) {
		return
	}
	var q oauthExchangeRequest
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.Decode(new(any)) != io.EOF {
		respond(w, http.StatusBadRequest, map[string]string{"error": "invalid OAuth request"})
		return
	}
	if _, exists := oauthProviders[q.Provider]; !exists {
		respond(w, http.StatusBadRequest, map[string]string{"error": "unsupported OAuth provider"})
		return
	}
	code, extractedState, providerErr := extractOAuthCode(q.Code)
	if providerErr != "" {
		respond(w, http.StatusBadRequest, map[string]string{"error": "OAuth provider returned error: " + providerErr})
		return
	}
	if code == "" {
		respond(w, http.StatusBadRequest, map[string]string{"error": "authorization code is required"})
		return
	}
	state := strings.TrimSpace(q.State)
	if state == "" {
		state = extractedState
	}
	var s oauthSession
	if state != "" {
		oauthStore.Lock()
		pruneOAuth(time.Now())
		var found bool
		s, found = oauthStore.sessions[state]
		if found {
			delete(oauthStore.sessions, state)
		}
		oauthStore.Unlock()
		if !found || s.Provider != q.Provider {
			respond(w, http.StatusBadRequest, map[string]string{"error": "OAuth session expired or invalid"})
			return
		}
	} else {
		clientID, clientSecret := h.resolveSavedOAuthCreds(q.TargetID, q.Provider, q.ClientID, q.ClientSecret)
		if clientID == "" || clientSecret == "" || !validOAuthRedirect(q.RedirectURI) {
			respond(w, http.StatusBadRequest, map[string]string{"error": "OAuth credentials and a valid redirect_uri are required"})
			return
		}
		s = oauthSession{Provider: q.Provider, ClientID: clientID, ClientSecret: clientSecret, RedirectURI: q.RedirectURI}
	}
	token, account, err := exchangeOAuth(r.Context(), s, code)
	if err != nil {
		respond(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		respond(w, http.StatusInternalServerError, map[string]string{"error": "Could not generate token reference"})
		return
	}
	ref := base64.RawURLEncoding.EncodeToString(raw[:])
	oauthStore.Lock()
	pruneOAuth(time.Now())
	if len(oauthStore.tokens) >= 64 {
		oauthStore.Unlock()
		respond(w, http.StatusServiceUnavailable, map[string]string{"error": "OAuth token store is full"})
		return
	}
	oauthStore.tokens[ref] = oauthToken{Provider: s.Provider, Value: token, ClientSecret: s.ClientSecret, Account: account, Expires: time.Now().Add(10 * time.Minute)}
	oauthStore.Unlock()
	respond(w, http.StatusOK, map[string]any{"ok": true, "provider": s.Provider, "account": account, "token_ref": ref})
}
func scheme(r *http.Request) string {
	if isHTTPS(r) {
		return "https"
	}
	return "http"
}
func pruneOAuth(now time.Time) {
	for k, v := range oauthStore.sessions {
		if !v.Expires.After(now) {
			delete(oauthStore.sessions, k)
		}
	}
	for k, v := range oauthStore.tokens {
		if !v.Expires.After(now) {
			delete(oauthStore.tokens, k)
		}
	}
	for k, v := range oauthStore.results {
		if !v.Expires.After(now) {
			delete(oauthStore.results, k)
		}
	}
}

func (h *handlers) oauthStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	if ok, _ := h.requireAuth(w, r); !ok {
		return
	}
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state == "" {
		respond(w, http.StatusBadRequest, map[string]string{"error": "state is required"})
		return
	}
	oauthStore.Lock()
	pruneOAuth(time.Now())
	res, done := oauthStore.results[state]
	if done {
		if res.Pending {
			oauthStore.Unlock()
			respond(w, http.StatusOK, map[string]string{"status": "pending"})
			return
		}
		delete(oauthStore.results, state)
		oauthStore.Unlock()
		respond(w, http.StatusOK, map[string]any{
			"status":    "done",
			"ok":        res.OK,
			"provider":  res.Provider,
			"account":   res.Account,
			"token_ref": res.TokenRef,
			"error":     res.Error,
		})
		return
	}
	_, pending := oauthStore.sessions[state]
	oauthStore.Unlock()
	if pending {
		respond(w, http.StatusOK, map[string]string{"status": "pending"})
		return
	}
	respond(w, http.StatusOK, map[string]string{"status": "expired"})
}
func (h *handlers) oauthCallback(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	oauthStore.Lock()
	pruneOAuth(time.Now())
	s, ok := oauthStore.sessions[state]
	if ok && s.Manual {
		// Manual copy-code mode: keep session intact and do NOT auto-close so the user can copy the URL or code.
		oauthStore.Unlock()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		if pe := formatOAuthQueryError(r.URL.Query()); pe != "" {
			fmt.Fprintf(w, "<!doctype html><meta charset=utf-8><title>octobackup OAuth</title><div style='font-family:system-ui,sans-serif;max-width:560px;margin:40px auto;padding:24px;border:1px solid #e5e7eb;border-radius:12px'><h2 style='margin:0 0 8px;color:#dc2626'>授权失败</h2><p style='color:#4b5563;font-size:14px'>%s</p></div>", html.EscapeString(pe))
			return
		}
		code := strings.TrimSpace(r.URL.Query().Get("code"))
		fmt.Fprintf(w, "<!doctype html><meta charset=utf-8><title>octobackup OAuth</title><div style='font-family:system-ui,sans-serif;max-width:600px;margin:40px auto;padding:24px;border:1px solid #e5e7eb;border-radius:12px'><h2 style='margin:0 0 10px;color:#059669'>授权码已获取</h2><p style='color:#374151;font-size:14px;line-height:1.6'>请直接复制<strong>浏览器地址栏中的完整链接</strong>（或下方授权码），返回 octobackup 页面粘贴到步骤 3 并点击「兑换授权」。</p><pre style='background:#f3f4f6;padding:12px;border-radius:8px;overflow-wrap:anywhere;white-space:pre-wrap;font-size:12px;user-select:all'>%s</pre></div>", html.EscapeString(code))
		return
	}
	if ok {
		delete(oauthStore.sessions, state)
		// Mark in-flight atomically so status polling never sees a false "expired" during token exchange.
		oauthStore.results[state] = oauthResult{
			Pending:  true,
			Provider: s.Provider,
			Expires:  time.Now().Add(10 * time.Minute),
		}
	}
	oauthStore.Unlock()
	provider := s.Provider
	success := ok && r.URL.Query().Get("error") == ""
	errMsg := ""
	ref, account := "", ""
	if !ok {
		errMsg = "OAuth session expired or invalid"
	} else if !success {
		if pe := formatOAuthQueryError(r.URL.Query()); pe != "" {
			errMsg = pe
		} else {
			errMsg = "Authorization was denied"
		}
	} else {
		code := r.URL.Query().Get("code")
		if code == "" {
			success = false
			errMsg = "Authorization code is missing"
		} else {
			token, acct, e := exchangeOAuth(r.Context(), s, code)
			if e != nil {
				success = false
				errMsg = e.Error()
			} else {
				var raw [32]byte
				if _, randErr := rand.Read(raw[:]); randErr != nil {
					success = false
					errMsg = "Could not generate token reference"
				} else {
					ref = base64.RawURLEncoding.EncodeToString(raw[:])
					account = acct
					oauthStore.Lock()
					pruneOAuth(time.Now())
					if len(oauthStore.tokens) >= 64 {
						oauthStore.Unlock()
						success = false
						ref = ""
						errMsg = "OAuth token store is full"
					} else {
						oauthStore.tokens[ref] = oauthToken{Provider: s.Provider, Value: token, ClientSecret: s.ClientSecret, Account: account, Expires: time.Now().Add(10 * time.Minute)}
						oauthStore.Unlock()
					}
				}
			}
		}
	}
	if state != "" && ok {
		oauthStore.Lock()
		pruneOAuth(time.Now())
		if len(oauthStore.results) <= 64 {
			oauthStore.results[state] = oauthResult{
				Pending:  false,
				OK:       success,
				Provider: provider,
				Account:  account,
				TokenRef: ref,
				Error:    errMsg,
				Expires:  time.Now().Add(10 * time.Minute),
			}
		}
		oauthStore.Unlock()
	}
	if h.log != nil {
		h.log.Info("OAuth callback finished", "provider", provider, "ok", success)
	}
	var nonceRaw [16]byte
	_, _ = rand.Read(nonceRaw[:])
	nonce := base64.RawURLEncoding.EncodeToString(nonceRaw[:])
	payloadJSON, _ := json.Marshal(struct {
		Type     string `json:"type"`
		OK       bool   `json:"ok"`
		Provider string `json:"provider"`
		Account  string `json:"account"`
		TokenRef string `json:"token_ref"`
		Error    string `json:"error"`
	}{
		Type:     "octobackup-oauth",
		OK:       success,
		Provider: provider,
		Account:  account,
		TokenRef: ref,
		Error:    errMsg,
	})
	safeJSON := strings.NewReplacer("\u2028", `\u2028`, "\u2029", `\u2029`).Replace(string(payloadJSON))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	statusText := "Authorization complete. You may close this window."
	if !success {
		statusText = "Authorization failed: " + errMsg
	}
	closeStmt := ""
	if success {
		closeStmt = "setTimeout(function(){window.close()},300);"
	}
	fmt.Fprintf(w, "<!doctype html><meta charset=utf-8><title>octobackup OAuth</title><p style='font-family:system-ui,sans-serif;padding:24px'>%s</p><script nonce=%q>if(window.opener){try{window.opener.postMessage(%s,window.location.origin)}catch(e){}}%s</script>", html.EscapeString(statusText), nonce, safeJSON, closeStmt)
}
func exchangeOAuth(ctx context.Context, s oauthSession, code string) (string, string, error) {
	p := oauthProviders[s.Provider]
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {s.RedirectURI}, "client_id": {s.ClientID}, "client_secret": {s.ClientSecret}}
	if s.Verifier != "" {
		form.Set("code_verifier", s.Verifier)
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, p.Token, strings.NewReader(form.Encode()))
	if e != nil {
		return "", "", e
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, e := client.Do(req)
	if e != nil {
		return "", "", errors.New("OAuth token endpoint network error")
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if e != nil {
		return "", "", errors.New("failed to read OAuth token response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errBody struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		if json.Unmarshal(raw, &errBody) == nil && errBody.Error != "" {
			msg := errBody.Error
			if errBody.Description != "" {
				desc := strings.TrimSpace(errBody.Description)
				if len(desc) > 180 {
					desc = desc[:180] + "..."
				}
				msg += ": " + desc
			}
			for _, secret := range []string{s.ClientSecret, code} {
				if secret != "" {
					msg = strings.ReplaceAll(msg, secret, "[REDACTED]")
				}
			}
			return "", "", errors.New("OAuth token exchange failed (" + msg + ")")
		}
		return "", "", fmt.Errorf("OAuth token endpoint rejected request (HTTP %d)", resp.StatusCode)
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return "", "", errors.New("invalid OAuth token response")
	}
	if _, hasExpiry := data["expiry"]; !hasExpiry {
		if secs, ok := data["expires_in"].(float64); ok && secs > 0 {
			data["expiry"] = time.Now().UTC().Add(time.Duration(secs) * time.Second).Format(time.RFC3339Nano)
		}
	}
	accessTok, _ := data["access_token"].(string)
	if s.Provider == "onedrive" && accessTok != "" {
		if driveID, driveType := lookupOneDriveMeta(ctx, client, accessTok); driveID != "" {
			data["_octo_drive_id"] = driveID
			if driveType != "" {
				data["_octo_drive_type"] = driveType
			}
		}
	}
	token, e := json.Marshal(data)
	if e != nil {
		return "", "", e
	}
	account := ""
	if v, ok := data["email"].(string); ok {
		account = v
	}
	if account == "" {
		account, _ = data["name"].(string)
	}
	if account == "" && accessTok != "" {
		account = lookupOAuthAccount(ctx, client, s.Provider, accessTok)
	}
	return string(token), account, nil
}

func lookupOneDriveMeta(ctx context.Context, client *http.Client, accessToken string) (driveID, driveType string) {
	lCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(lCtx, http.MethodGet, "https://graph.microsoft.com/v1.0/me/drive?$select=id,driveType", nil)
	if err != nil {
		return "", ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", ""
	}
	var info struct {
		ID        string `json:"id"`
		DriveType string `json:"driveType"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info) != nil {
		return "", ""
	}
	return strings.TrimSpace(info.ID), strings.TrimSpace(info.DriveType)
}

func lookupOAuthAccount(ctx context.Context, client *http.Client, provider, accessToken string) string {
	var endpoint string
	switch provider {
	case "onedrive":
		endpoint = "https://graph.microsoft.com/v1.0/me?$select=userPrincipalName,mail,displayName"
	case "gdrive":
		endpoint = "https://www.googleapis.com/oauth2/v2/userinfo"
	default:
		return ""
	}
	lCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(lCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}
	var info map[string]any
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info) != nil {
		return ""
	}
	for _, key := range []string{"mail", "userPrincipalName", "email", "displayName", "name"} {
		if v, ok := info[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func consumeOAuthRef(ref, provider string) (oauthToken, error) {
	oauthStore.Lock()
	defer oauthStore.Unlock()
	pruneOAuth(time.Now())
	v, ok := oauthStore.tokens[ref]
	if ok {
		delete(oauthStore.tokens, ref)
	}
	if !ok || v.Provider != provider {
		return oauthToken{}, errors.New("OAuth token reference expired or invalid")
	}
	return v, nil
}
func PeekOAuthReference(ref, provider string) (OAuthBundle, error) {
	oauthStore.Lock()
	defer oauthStore.Unlock()
	pruneOAuth(time.Now())
	v, ok := oauthStore.tokens[ref]
	if !ok || v.Provider != provider {
		return OAuthBundle{}, errors.New("OAuth token reference expired or invalid")
	}
	return OAuthBundle{Token: v.Value, ClientSecret: v.ClientSecret, Account: v.Account}, nil
}

func ConsumeOAuthReference(ref, provider string) (OAuthBundle, error) {
	v, e := consumeOAuthRef(ref, provider)
	return OAuthBundle{Token: v.Value, ClientSecret: v.ClientSecret, Account: v.Account}, e
}

var _ = context.Background

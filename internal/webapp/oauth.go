package webapp

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const (
	callback      = "https://chatgpt.com/connector_platform_oauth_redirect"
	readScope     = "mcp:read"
	writeScope    = "mcp:write"
	offline       = "offline_access"
	consentCookie = "verstak_oauth"
)

var (
	callbacks       = regexp.MustCompile(`^https://chatgpt\.com/connector/oauth/[a-zA-Z0-9_-]{1,200}$`)
	verifierPattern = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	scopes          = []string{readScope, writeScope, offline}
	consentPage     = template.Must(template.ParseFS(assets, "consent.html"))
)

func (a *app) initOAuth(file string) error {
	db, err := sql.Open("sqlite3", file+"?_foreign_keys=on&_busy_timeout=5000")
	if err != nil {
		return err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
 CREATE TABLE IF NOT EXISTS grants (
 id INTEGER PRIMARY KEY, client TEXT NOT NULL, resource TEXT NOT NULL,
 redirect TEXT NOT NULL, challenge TEXT NOT NULL, scope TEXT NOT NULL,
 sealed TEXT NOT NULL, expires INTEGER NOT NULL,
 code_hash BLOB UNIQUE, access_hash BLOB UNIQUE, access_expires INTEGER,
 refresh_hash BLOB UNIQUE
 );
 CREATE TABLE IF NOT EXISTS spent (
 hash BLOB PRIMARY KEY, grant_id INTEGER REFERENCES grants(id) ON DELETE CASCADE
 );`)
	if err != nil {
		db.Close()
		return err
	}
	a.db = db
	return nil
}
func oauthJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func oauthError(w http.ResponseWriter, code string) { oauthJSON(w, 400, dict{"error": code}) }

func (a *app) oauthRoutes(mux *http.ServeMux) {
	metadata := func(w http.ResponseWriter, r *http.Request) {
		oauthJSON(w, 200, dict{"resource": a.origin + "/mcp", "authorization_servers": []string{a.origin}, "scopes_supported": scopes, "bearer_methods_supported": []string{"header"}})
	}
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", metadata)
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", metadata)
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", func(w http.ResponseWriter, r *http.Request) {
		oauthJSON(w, 200, dict{
			"issuer": a.origin, "authorization_endpoint": a.origin + "/oauth/authorize", "token_endpoint": a.origin + "/oauth/token",
			"registration_endpoint": a.origin + "/oauth/register", "revocation_endpoint": a.origin + "/oauth/revoke",
			"grant_types_supported": []string{"authorization_code", "refresh_token"}, "response_types_supported": []string{"code"},
			"token_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
			"code_challenge_methods_supported":      []string{"S256"}, "scopes_supported": scopes, "authorization_response_iss_parameter_supported": true,
		})
	})
	mux.HandleFunc("POST /oauth/register", a.register)
	mux.HandleFunc("GET /oauth/authorize", a.authorize)
	mux.HandleFunc("POST /oauth/authorize", a.authorize)
	mux.HandleFunc("POST /oauth/token", a.exchange)
	mux.HandleFunc("POST /oauth/revoke", a.exchange)
}

// Registration is limited to ChatGPT callbacks. Client metadata travels
// authenticated in the client ID, so unauthenticated registration has no disk cost.
type registration struct {
	Redirects []string `json:"redirect_uris"`
	Method    string   `json:"token_endpoint_auth_method"`
	Secret    string   `json:"client_secret,omitempty"`
}

func (a *app) encode(kind string, v any) string {
	data, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(a.key.Seal(nil, nil, data, []byte(kind+" "+a.origin)))
}
func (a *app) decode(kind, token string, v any) bool {
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return false
	}
	raw, err := a.key.Open(nil, nil, data, []byte(kind+" "+a.origin))
	return err == nil && json.Unmarshal(raw, v) == nil
}
func (a *app) register(w http.ResponseWriter, r *http.Request) {
	var reg registration
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&reg) != nil || len(reg.Redirects) == 0 || len(reg.Redirects) > 3 {
		oauthError(w, "invalid_client_metadata")
		return
	}
	for _, uri := range reg.Redirects {
		if uri != callback && !callbacks.MatchString(uri) {
			oauthError(w, "invalid_redirect_uri")
			return
		}
	}
	reg.Secret = ""
	switch reg.Method {
	case "":
		reg.Method = "client_secret_basic"
		reg.Secret = rand.Text() + rand.Text()
	case "client_secret_basic", "client_secret_post":
		reg.Secret = rand.Text() + rand.Text()
	case "none":
	default:
		oauthError(w, "invalid_client_metadata")
		return
	}
	out := dict{"client_id": a.encode("client", reg), "client_id_issued_at": time.Now().Unix(), "client_name": "ChatGPT", "redirect_uris": reg.Redirects, "token_endpoint_auth_method": reg.Method, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}}
	if reg.Secret != "" {
		out["client_secret"] = reg.Secret
		out["client_secret_expires_at"] = 0
	}
	oauthJSON(w, 201, out)
}

type consent struct {
	Nonce   string
	Query   string
	Expires int64
}

func single(values url.Values) bool {
	for _, v := range values {
		if len(v) != 1 {
			return false
		}
	}
	return true
}
func (a *app) authorize(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	var reg registration
	redirect := q.Get("redirect_uri")
	if err != nil || !single(q) || !a.decode("client", q.Get("client_id"), &reg) || !slices.Contains(reg.Redirects, redirect) {
		oauthError(w, "invalid_request")
		return
	}
	finish := func(field, value string) {
		params := url.Values{"iss": {a.origin}, field: {value}}
		if q.Has("state") {
			params.Set("state", q.Get("state"))
		}
		http.Redirect(w, r, redirect+"?"+params.Encode(), http.StatusSeeOther)
	}
	if q.Get("response_type") != "code" {
		finish("error", "unsupported_response_type")
		return
	}
	if resource := q.Get("resource"); resource != "" && resource != a.origin+"/mcp" {
		finish("error", "invalid_target")
		return
	}
	challenge := q.Get("code_challenge")
	raw, err := base64.RawURLEncoding.Strict().DecodeString(challenge)
	if q.Get("code_challenge_method") != "S256" || err != nil || len(raw) != 32 || len(challenge) != 43 {
		finish("error", "invalid_request")
		return
	}
	requested := strings.Fields(q.Get("scope"))
	if len(requested) == 0 {
		requested = scopes
	}
	for _, scope := range requested {
		if !slices.Contains(scopes, scope) {
			finish("error", "invalid_scope")
			return
		}
	}
	if !slices.Contains(requested, readScope) {
		finish("error", "invalid_scope")
		return
	}
	canWrite := slices.Contains(requested, writeScope)
	renew := slices.Contains(requested, offline)
	now := time.Now().Unix()
	binding := fmt.Sprintf("%x", sha256.Sum256([]byte(r.URL.RawQuery)))
	if r.Method == "GET" {
		state := consent{rand.Text(), binding, now + 600}
		http.SetCookie(w, &http.Cookie{Name: consentCookie, Value: a.encode("consent", state), Path: "/oauth/authorize", MaxAge: 600, HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https:"), SameSite: http.SameSiteLaxMode})
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Referrer-Policy", "same-origin")
		consentPage.Execute(w, dict{"Nonce": state.Nonce, "Write": canWrite, "Renew": renew})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var state consent
	cookie, err := r.Cookie(consentCookie)
	if err != nil || r.Header.Get("Origin") != a.origin || !a.decode("consent", cookie.Value, &state) || state.Query != binding || state.Expires <= now || r.ParseForm() != nil || !single(r.PostForm) || state.Nonce != r.PostForm.Get("csrf") {
		http.Error(w, "Повторите подключение из ChatGPT", 403)
		return
	}
	f := r.PostForm
	if f.Get("decision") != "allow" {
		finish("error", "access_denied")
		return
	}
	s := session{Login: strings.TrimSpace(f.Get("login")), Vault: strings.TrimSpace(f.Get("vault")), Scope: "read", Expires: now + 90*86400}
	scope := readScope
	if canWrite && f.Get("write") == "yes" {
		scope += " " + writeScope
		s.Scope = "write"
	}
	if renew {
		scope += " " + offline
	}
	if s.Login == "" || s.Vault == "" || f.Get("password") == "" {
		oauthError(w, "invalid_request")
		return
	}
	err = (client{app: a}).post("/api/client/pair", dict{"login": s.Login, "password": f.Get("password"), "vault_id": s.Vault, "device_name": "ChatGPT · " + s.Scope, "client_version": "web/oauth"}, &s)
	if err != nil {
		fail(w, err)
		return
	}
	code := rand.Text() + rand.Text()
	_, err = a.db.Exec("DELETE FROM grants WHERE expires<=?", now)
	if err == nil {
		_, err = a.db.Exec(`INSERT INTO grants(client,resource,redirect,challenge,scope,sealed,expires,code_hash) VALUES(?,?,?,?,?,?,?,?)`, q.Get("client_id"), a.origin+"/mcp", redirect, challenge, scope, a.encode("grant", s), now+120, digest(code))
	}
	if err != nil {
		http.Error(w, "authorization unavailable", 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: consentCookie, Path: "/oauth/authorize", MaxAge: -1, HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https:")})
	finish("code", code)
}
func digest(value string) []byte {
	sum := sha256.Sum256([]byte(value))
	return sum[:]
}

func (a *app) exchange(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	if r.ParseForm() != nil || !single(r.PostForm) {
		oauthError(w, "invalid_request")
		return
	}
	f := r.PostForm
	id, secret, basic := r.BasicAuth()
	method := "client_secret_basic"
	if !basic {
		id = f.Get("client_id")
		secret = f.Get("client_secret")
		method = "none"
		if secret != "" {
			method = "client_secret_post"
		}
	} else if f.Has("client_secret") || f.Has("client_id") && f.Get("client_id") != id {
		oauthError(w, "invalid_client")
		return
	}
	var reg registration
	if !a.decode("client", id, &reg) || reg.Method != method || subtle.ConstantTimeCompare([]byte(reg.Secret), []byte(secret)) != 1 {
		oauthJSON(w, 401, dict{"error": "invalid_client"})
		return
	}
	resource := a.origin + "/mcp"
	if target := f.Get("resource"); target != "" && target != resource {
		oauthError(w, "invalid_target")
		return
	}
	if r.URL.Path == "/oauth/revoke" {
		hash := digest(f.Get("token"))
		if _, err := a.db.Exec("DELETE FROM grants WHERE client=? AND (access_hash=? OR refresh_hash=?)", id, hash, hash); err != nil {
			http.Error(w, "unavailable", 500)
			return
		}
		w.WriteHeader(200)
		return
	}
	refresh := f.Get("grant_type") == "refresh_token"
	value := f.Get("code")
	column := "code_hash"
	if refresh {
		value = f.Get("refresh_token")
		column = "refresh_hash"
	} else if f.Get("grant_type") != "authorization_code" {
		oauthError(w, "unsupported_grant_type")
		return
	}
	if value == "" {
		oauthError(w, "invalid_grant")
		return
	}
	// The OAuth store uses one connection. Consume and replace credentials
	// atomically so concurrent refreshes cannot produce two token families.
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		http.Error(w, "unavailable", 500)
		return
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	hash := digest(value)
	var grant int64
	var redirect, challenge, scope, sealed string
	err = tx.QueryRow("SELECT id,redirect,challenge,scope,sealed FROM grants WHERE "+column+"=? AND client=? AND resource=? AND expires>?", hash, id, resource, now).Scan(&grant, &redirect, &challenge, &scope, &sealed)
	if err == sql.ErrNoRows {
		// Reuse of a rotated refresh token revokes its entire grant.
		if refresh {
			if _, err = tx.Exec("DELETE FROM grants WHERE client=? AND id IN (SELECT grant_id FROM spent WHERE hash=?)", id, hash); err != nil || tx.Commit() != nil {
				http.Error(w, "unavailable", 500)
				return
			}
		}
		oauthError(w, "invalid_grant")
		return
	}
	if err != nil {
		http.Error(w, "unavailable", 500)
		return
	}
	if !refresh {
		verifier := f.Get("code_verifier")
		if f.Get("redirect_uri") != redirect || !verifierPattern.MatchString(verifier) || subtle.ConstantTimeCompare([]byte(oauth2.S256ChallengeFromVerifier(verifier)), []byte(challenge)) != 1 {
			oauthError(w, "invalid_grant")
			return
		}
	} else if f.Get("scope") != "" && f.Get("scope") != scope {
		oauthError(w, "invalid_scope")
		return
	}
	var s session
	if !a.decode("grant", sealed, &s) || s.Expires <= now {
		oauthError(w, "invalid_grant")
		return
	}
	if err = (client{a, s}).refreshAuth(); err != nil {
		if p, ok := err.(problem); ok && (p.code == 401 || p.code == 403) {
			oauthError(w, "invalid_grant")
		} else {
			http.Error(w, "unavailable", 503)
		}
		return
	}
	access := "va." + rand.Text() + rand.Text()
	ttl := min(int64(3600), s.Expires-now)
	out := dict{"access_token": access, "token_type": "Bearer", "expires_in": ttl, "scope": scope}
	var next []byte
	expires := now + ttl
	if slices.Contains(strings.Fields(scope), offline) {
		token := "vr." + rand.Text() + rand.Text()
		out["refresh_token"] = token
		next = digest(token)
		expires = s.Expires
	}
	if refresh {
		if _, err = tx.Exec("INSERT INTO spent(hash,grant_id) VALUES(?,?)", hash, grant); err != nil {
			http.Error(w, "unavailable", 500)
			return
		}
	}
	_, err = tx.Exec("UPDATE grants SET code_hash=NULL,access_hash=?,access_expires=?,refresh_hash=?,expires=? WHERE id=?", digest(access), now+ttl, next, expires, grant)
	if err != nil || tx.Commit() != nil {
		http.Error(w, "unavailable", 500)
		return
	}
	oauthJSON(w, 200, out)
}
func (a *app) agent(token string) (client, error) {
	if !strings.HasPrefix(token, "va.") {
		return a.open(token, true)
	}
	var sealed string
	var s session
	now := time.Now().Unix()
	if a.db == nil || a.db.QueryRow("SELECT sealed FROM grants WHERE resource=? AND access_hash=? AND access_expires>?", a.origin+"/mcp", digest(token), now).Scan(&sealed) != nil || !a.decode("grant", sealed, &s) || s.Expires <= now {
		return client{}, problem{401, "invalid_token"}
	}
	return client{a, s}, nil
}

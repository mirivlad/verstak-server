package webapp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/oauth2"
)

func TestOAuthChatGPT(t *testing.T) {
	sync, db := testSync(t)
	const origin = "https://notes.example.org"
	dir := t.TempDir()
	var h http.Handler
	var closeStore func() error
	restart := func() {
		if closeStore != nil {
			closeStore()
		}
		var err error
		h, closeStore, err = Mount(http.NotFoundHandler(), origin, sync.URL, dir, "")
		if err != nil {
			t.Fatal(err)
		}
	}
	restart()
	defer func() { closeStore() }()
	var cookie *http.Cookie
	call := func(method, path, data, token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, origin+path, strings.NewReader(data))
		if strings.HasPrefix(data, "{") {
			r.Header.Set("Content-Type", "application/json")
		} else {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		if path == "/mcp" {
			r.Header.Set("Accept", "application/json, text/event-stream")
		}
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d want %d, %s", path, w.Code, want, w.Body.String())
		}
		if list := w.Result().Cookies(); len(list) > 0 {
			cookie = list[0]
		}
		return w
	}
	decode := func(w *httptest.ResponseRecorder) dict {
		var d dict
		if err := json.Unmarshal(w.Body.Bytes(), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if !strings.Contains(call("POST", "/mcp", "{}", "", 401).Header().Get("WWW-Authenticate"), origin+"/.well-known/oauth-protected-resource/mcp") {
		t.Fatal("missing discovery")
	}
	if decode(call("GET", "/.well-known/oauth-protected-resource/mcp", "", "", 200))["resource"] != origin+"/mcp" {
		t.Fatal("resource")
	}
	if decode(call("GET", "/.well-known/oauth-authorization-server", "", "", 200))["issuer"] != origin {
		t.Fatal("issuer")
	}
	call("POST", "/oauth/register", `{"redirect_uris":["https://unrelated.example/callback"]}`, "", 400)
	id := decode(call("POST", "/oauth/register", `{"redirect_uris":["`+callback+`"],"token_endpoint_auth_method":"none"}`, "", 201))["client_id"].(string)
	verifier := oauth2.GenerateVerifier()
	q := url.Values{"client_id": {id}, "redirect_uri": {callback}, "state": {"state a&b"}, "response_type": {"code"}, "resource": {origin + "/mcp"}, "scope": {"mcp:read mcp:write offline_access"}, "code_challenge": {oauth2.S256ChallengeFromVerifier(verifier)}, "code_challenge_method": {"S256"}}
	authorize := func(write bool) url.Values {
		path := "/oauth/authorize?" + q.Encode()
		get := call("GET", path, "", "", 200)
		csrf := regexp.MustCompile(`name="csrf" value="([^"]+)"`).FindStringSubmatch(get.Body.String())
		if len(csrf) != 2 {
			t.Fatal(get.Body.String())
		}
		form := url.Values{"decision": {"allow"}, "login": {"user"}, "password": {"testpass"}, "vault": {"demo"}}
		call("POST", path, form.Encode(), "", 403)
		form.Set("csrf", csrf[1])
		if write {
			form.Set("write", "yes")
		}
		w := call("POST", path, form.Encode(), "", 303)
		location, err := url.Parse(w.Header().Get("Location"))
		if err != nil || location.Query().Get("iss") != origin || location.Query().Get("state") != "state a&b" || location.Query().Get("code") == "" {
			t.Fatal("invalid callback")
		}
		return url.Values{"client_id": {id}, "grant_type": {"authorization_code"}, "code": {location.Query().Get("code")}, "code_verifier": {verifier}, "redirect_uri": {callback}, "resource": {origin + "/mcp"}}
	}
	exchange := func(f url.Values, want int) dict { return decode(call("POST", "/oauth/token", f.Encode(), "", want)) }
	grant := authorize(false)
	grant.Set("code_verifier", oauth2.GenerateVerifier())
	exchange(grant, 400)
	grant.Set("code_verifier", verifier)
	grant.Set("resource", origin+"/other")
	exchange(grant, 400)
	grant.Set("resource", origin+"/mcp")
	issued := exchange(grant, 200)
	exchange(grant, 400)
	restart()
	list := `{"jsonrpc":"2.0","method":"tools/list","id":1}`
	check := func(token string, write bool) {
		w := call("POST", "/mcp", list, token, 200)
		if !strings.Contains(w.Body.String(), "read_file") || strings.Contains(w.Body.String(), "update_note") != write {
			t.Fatal(w.Body.String())
		}
	}
	access := issued["access_token"].(string)
	check(access, false)
	renew := url.Values{"grant_type": {"refresh_token"}, "client_id": {id}, "refresh_token": {issued["refresh_token"].(string)}}
	next := exchange(renew, 200)
	call("POST", "/mcp", list, access, 401)
	check(next["access_token"].(string), false)
	exchange(renew, 400)
	call("POST", "/mcp", list, next["access_token"].(string), 401)
	full := exchange(authorize(true), 200)
	check(full["access_token"].(string), true)
	call("POST", "/oauth/revoke", url.Values{"client_id": {id}, "token": {full["refresh_token"].(string)}}.Encode(), "", 200)
	call("POST", "/mcp", list, full["access_token"].(string), 401)
	issued = exchange(authorize(false), 200)
	if _, err := db.Exec("UPDATE server_devices SET revoked_at=datetime('now') WHERE name LIKE 'ChatGPT%'"); err != nil {
		t.Fatal(err)
	}
	call("POST", "/mcp", list, issued["access_token"].(string), 401)
	renew.Set("refresh_token", issued["refresh_token"].(string))
	exchange(renew, 400)
}

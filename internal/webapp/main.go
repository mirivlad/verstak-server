package webapp

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

//go:embed static consent.html
var assets embed.FS

type dict = map[string]any
type problem struct {
	code int
	msg  string
}

func (p problem) Error() string { return p.msg }

type session struct {
	Device              string `json:"device_id"`
	Token               string `json:"device_token"`
	User                string `json:"user_id"`
	Login, Vault, Scope string
	Expires             int64
}
type app struct {
	origin, base string
	db           *sql.DB
	key          cipher.AEAD
	mu           sync.Mutex
	cache        map[[32]byte]*vault
}
type client struct {
	*app
	session
}

var transport = &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (c client) send(method, route, typ string, body io.Reader) (*http.Response, error) {
	r, err := http.NewRequest(method, c.base+route, body)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		r.Header.Set("Authorization", "Bearer "+c.Token)
	}
	r.Header.Set("Content-Type", typ)
	res, err := transport.Do(r)
	if err != nil {
		return nil, problem{502, "Нет соединения с сервером синхронизации"}
	}
	if res.StatusCode/100 != 2 {
		defer res.Body.Close()
		var d struct{ Error string }
		json.NewDecoder(res.Body).Decode(&d)
		if d.Error == "" {
			d.Error = res.Status
		}
		if res.StatusCode == 409 {
			d.Error = "Хранилище изменилось. Обновите список и повторите."
		}
		return nil, problem{res.StatusCode, d.Error}
	}
	return res, nil
}
func (c client) post(route string, data, out any) error {
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	res, err := c.send("POST", route, "application/json", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	return json.NewDecoder(res.Body).Decode(out)
}
func (c client) view() *vault {
	key := sha256.Sum256([]byte(c.Token))
	c.mu.Lock()
	defer c.mu.Unlock()
	if v := c.cache[key]; v != nil {
		return v
	}
	if len(c.cache) >= 16 {
		for k := range c.cache {
			delete(c.cache, k)
			break
		}
	}
	v := newVault()
	c.cache[key] = v
	return v
}
func (a *app) seal(s session) string {
	data, _ := json.Marshal(s)
	return base64.RawURLEncoding.EncodeToString(a.key.Seal(nil, nil, data, nil))
}
func (a *app) open(token string, agent bool) (client, error) {
	var s session
	data, err := base64.RawURLEncoding.DecodeString(token)
	if err == nil {
		data, err = a.key.Open(nil, nil, data, nil)
	}
	if err != nil || json.Unmarshal(data, &s) != nil || s.Expires <= time.Now().Unix() || agent != (s.Scope != "browser") {
		return client{}, problem{401, "Войдите снова"}
	}
	return client{a, s}, nil
}

const cookie = "verstak_web"

func (a *app) set(w http.ResponseWriter, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: value, Path: "/", MaxAge: age, HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https:"), SameSite: http.SameSiteLaxMode})
}
func (a *app) pair(w http.ResponseWriter, r *http.Request, c client) (any, error) {
	var in struct{ Login, Password, Vault, Name, Scope string }
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		return nil, err
	}
	if r.URL.Path == "/api/vaults" {
		var ids []string
		err := c.post("/api/auth/vaults", dict{"username": in.Login, "password": in.Password}, &ids)
		return ids, err
	}
	age := 30 * 24 * 3600
	s := session{Login: in.Login, Vault: strings.TrimSpace(in.Vault), Scope: "browser"}
	name := "Верстак Web"
	if r.URL.Path == "/api/key" {
		if in.Scope != "read" && in.Scope != "write" {
			return nil, fmt.Errorf("укажите права")
		}
		if err := c.refreshAuth(); err != nil {
			return nil, err
		}
		s.Login = c.Login
		s.Vault = c.Vault
		s.Scope = in.Scope
		name = "MCP " + in.Scope + " · " + in.Name
		age = 90 * 24 * 3600
	}
	err := (client{app: a}).post("/api/client/pair", dict{"login": s.Login, "password": in.Password, "vault_id": s.Vault, "device_name": name, "client_version": "web/1"}, &s)
	if err != nil {
		return nil, err
	}
	s.Expires = time.Now().Unix() + int64(age)
	if s.Scope != "browser" {
		if s.User != c.User {
			return nil, problem{403, "Аккаунт изменился"}
		}
		return dict{"token": a.seal(s)}, nil
	}
	a.set(w, a.seal(s), age)
	return dict{"vault": s.Vault}, nil
}
func (c client) download(b *blob) (*http.Response, error) {
	if len(b.SHA) != 64 || strings.Trim(b.SHA, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("неверная ссылка")
	}
	return c.send("GET", "/api/v1/blobs/"+b.SHA, "", nil)
}

func (c client) refreshAuth() error {
	res, err := c.send("GET", "/api/client/me", "", nil)
	if err == nil {
		res.Body.Close()
	}
	return err
}

var markdown = goldmark.New(goldmark.WithExtensions(extension.GFM))

func (a *app) api(w http.ResponseWriter, r *http.Request) (any, error) {
	u := r.URL
	if r.Method != "POST" && !(u.Path == "/api/download" && r.Method == "GET") {
		return nil, problem{405, "method"}
	}
	if r.Method == "POST" && (r.Header.Get("Origin") != a.origin || r.Header.Get("X-Verstak") != "1") {
		return nil, problem{403, "origin"}
	}
	if u.Path == "/api/upload" {
		r.Body = http.MaxBytesReader(w, r.Body, 65<<20)
	} else {
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	}
	if u.Path == "/api/login" || u.Path == "/api/vaults" {
		return a.pair(w, r, client{app: a})
	}
	ck, _ := r.Cookie(cookie)
	if ck == nil {
		return nil, problem{401, "Требуется вход"}
	}
	c, err := a.open(ck.Value, false)
	if err != nil {
		return nil, err
	}
	if r.Method == "POST" && (u.Path != "/api/list" || r.Header.Get("X-Device") != "") && r.Header.Get("X-Device") != c.Device {
		return nil, problem{409, "Сеанс изменился в другой вкладке. Перезагрузите страницу."}
	}
	switch u.Path {
	case "/api/key":
		return a.pair(w, r, c)
	case "/api/logout":
		a.set(w, "", -1)
		var out dict
		err = c.post("/api/client/revoke-current", dict{}, &out)
		c.mu.Lock()
		delete(c.cache, sha256.Sum256([]byte(c.Token)))
		c.mu.Unlock()
		return out, err
	case "/api/preview":
		var x change
		if err = json.NewDecoder(r.Body).Decode(&x); err != nil {
			return nil, err
		}
		var buf bytes.Buffer
		if err = markdown.Convert([]byte(x.Text), &buf); err != nil {
			return nil, err
		}
		return dict{"html": buf.String()}, nil
	}
	v := c.view()
	v.Lock()
	defer v.Unlock()
	if err = c.refresh(v); err != nil {
		return nil, err
	}
	p := u.Query().Get("path")
	switch u.Path {
	case "/api/list":
		return dict{"files": v.list("", u.Query().Get("q"), u.Query().Has("trash")), "vault": c.Vault, "user": c.Login, "uid": c.User, "device": c.Device, "seq": v.seq}, nil
	case "/api/read", "/api/download":
		e, ok := v.files[p]
		if !ok || e.Kind != "file" || e.Deleted {
			return nil, problem{404, "Файл не найден"}
		}
		if u.Path == "/api/read" {
			return e, nil
		}
		var src io.Reader = strings.NewReader(e.Text)
		if e.Blob != nil {
			res, err := c.download(e.Blob)
			if err != nil {
				return nil, err
			}
			defer res.Body.Close()
			src = res.Body
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(p)}))
		w.Header().Set("Content-Type", "application/octet-stream")
		io.Copy(w, src)
		return nil, nil
	case "/api/upload":
		if !v.free(p) {
			return nil, problem{409, "Недоступный путь"}
		}
		res, err := c.send("POST", "/api/v1/blobs/", r.Header.Get("Content-Type"), r.Body)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		var b blob
		if err = json.NewDecoder(res.Body).Decode(&b); err != nil {
			return nil, err
		}
		return c.write(v, change{Path: p, Action: "create", Blob: &b})
	case "/api/change":
		var x change
		if err = json.NewDecoder(r.Body).Decode(&x); err != nil {
			return nil, err
		}
		return c.write(v, x)
	}
	return nil, problem{404, "unknown route"}
}
func fail(w http.ResponseWriter, err error) {
	status := 400
	var p problem
	if errors.As(err, &p) {
		status = p.code
	}
	http.Error(w, err.Error(), status)
}
func newApp(origin, base, secret string) *app {
	sum := sha256.Sum256([]byte(secret))
	block, _ := aes.NewCipher(sum[:])
	key, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return &app{origin: origin, base: strings.TrimSuffix(base, "/"), key: key, cache: map[[32]byte]*vault{}}
}
func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(assets, "static")
	mux.Handle("/", http.FileServerFS(static))
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		out, err := a.api(w, r)
		if err != nil {
			fail(w, err)
			return
		}
		if out != nil {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(out)
		}
	})

	mux.Handle("/mcp", a.agentHandler())
	a.oauthRoutes(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'self' https://chatgpt.com; img-src 'self' blob:")
		mux.ServeHTTP(w, r)
	})
}

// Mount serves the workspace and MCP alongside Sync on one origin.
func Mount(syncHandler http.Handler, origin, base, dir, secret string) (http.Handler, func() error, error) {
	origin = strings.TrimSuffix(origin, "/")
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || origin != u.Scheme+"://"+u.Host || !(u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
		return nil, nil, fmt.Errorf("VERSTAK_PUBLIC_URL must be an HTTPS origin")
	}
	if secret == "" {
		file := filepath.Join(dir, "web.key")
		raw, err := os.ReadFile(file)
		if os.IsNotExist(err) {
			raw = []byte(rand.Text() + rand.Text())
			err = os.WriteFile(file, raw, 0600)
		}
		if err != nil {
			return nil, nil, err
		}
		secret = string(raw)
	}
	if len(secret) < 32 {
		return nil, nil, fmt.Errorf("WEB_SECRET must contain at least 32 characters")
	}
	a := newApp(origin, base, secret)
	if err := a.initOAuth(filepath.Join(dir, "web-oauth.db")); err != nil {
		return nil, nil, err
	}
	mux := http.NewServeMux()
	// The browser occupies the root. Legacy API paths keep old devices working.
	for _, route := range []string{"/sync/", "/livez", "/readyz", "/api/v1/", "/api/client/", "/api/auth/", "/reset", "/reset/", "/confirm/", "/forgot", "/forgot/", "/locale", "/static/"} {
		mux.Handle(route, syncHandler)
	}
	mux.Handle("/", a.handler())
	return mux, a.db.Close, nil
}

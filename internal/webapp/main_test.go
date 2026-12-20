package webapp

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mirivlad/verstak-server/internal/server"
	"golang.org/x/crypto/bcrypt"
)

func testSync(t *testing.T) (*httptest.Server, *sql.DB) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "server.db")
	srv, err := server.NewServer(dbPath, dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	srv.SetupRoutes()
	sync := httptest.NewServer(srv.Handler())
	t.Cleanup(sync.Close)
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	hash, _ := bcrypt.GenerateFromPassword([]byte("testpass"), bcrypt.MinCost)
	_, err = db.Exec("INSERT INTO server_users(id,username,email,password_hash,confirmed,created_at) VALUES ('u','user','user@example.org',?,1,datetime('now'))", hash)
	if err != nil {
		t.Fatal(err)
	}
	return sync, db
}

func TestWebBrowser(t *testing.T) {
	if os.Getenv("WEB_BROWSER_TEST") != "1" {
		t.Skip("set WEB_BROWSER_TEST=1 with Playwright installed")
	}
	sync, _ := testSync(t)
	web := httptest.NewUnstartedServer(nil)
	origin := "http://" + web.Listener.Addr().String()
	h, closeStore, err := Mount(http.NotFoundHandler(), origin, sync.URL, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer closeStore()
	web.Config.Handler = h
	web.Start()
	defer web.Close()
	cmd := exec.Command("node", "browser_test.cjs", origin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestWebSyncAndMCP(t *testing.T) {
	sync, db := testSync(t)
	const origin = "https://web.example.org"
	a := newApp(origin, sync.URL, "test")
	h := a.handler()
	var ck *http.Cookie
	var device string
	request := func(route string, body dict, bearer string, want int) dict {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", origin+route, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Verstak", "1")
		r.Header.Set("X-Device", device)
		r.Header.Set("Accept", "application/json, text/event-stream")
		if ck != nil {
			r.AddCookie(ck)
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", route, w.Code, w.Body.String())
		}
		if cookies := w.Result().Cookies(); len(cookies) > 0 {
			ck = cookies[0]
		}
		out := dict{}
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
		}
		return out
	}
	request("/api/list", dict{}, "", 401)
	creds := dict{"login": "user", "password": "testpass", "vault": "one"}
	request("/api/login", creds, "", 200)
	if !ck.HttpOnly || !ck.Secure {
		t.Fatal("unsafe cookie")
	}
	device = request("/api/list", dict{}, "", 200)["device"].(string)
	request("/api/change", dict{"action": "project", "path": "Demo"}, "", 200)
	p := "Demo/Notes/a.md"
	file := request("/api/change", dict{"action": "create", "path": p, "text": "original"}, "", 200)
	c, err := a.open(ck.Value, false)
	if err != nil {
		t.Fatal(err)
	}
	stale := newVault()
	if err := c.refresh(stale); err != nil {
		t.Fatal(err)
	}
	key := func(scope string) string {
		return request("/api/key", dict{"scope": scope, "password": "testpass", "name": "smoke"}, "", 200)["token"].(string)
	}
	read, write := key("read"), key("write")
	rpc := func(name string, args dict) dict {
		return dict{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": dict{"name": name, "arguments": args}}
	}
	edit := rpc("append_note", dict{"path": p, "version": file["version"], "text": " + agent"})
	request("/mcp", edit, "", 401)
	request("/mcp", edit, ck.Value, 401)
	if request("/mcp", edit, read, 200)["error"] == nil {
		t.Fatal("read-only allowed edit")
	}
	if request("/mcp", edit, write, 200)["result"] == nil {
		t.Fatal("missing tool result")
	}
	if _, err = c.write(stale, change{Action: "create", Path: "stale.md"}); err == nil || !strings.Contains(err.Error(), "изменилось") {
		t.Fatalf("expected atomic conflict: %v", err)
	}
	request("/api/change", dict{"action": "update", "path": p, "version": file["version"], "text": "stale"}, "", 409)
	if got := request("/api/read?path="+p, dict{}, "", 200)["text"]; got != "original + agent" {
		t.Fatal(got)
	}
	if _, err = db.Exec("UPDATE server_devices SET revoked_at=datetime('now') WHERE name LIKE 'MCP read%'"); err != nil {
		t.Fatal(err)
	}
	request("/mcp", rpc("search", dict{}), read, 401)
	creds["vault"] = "two"
	request("/api/login", creds, "", 200)
	request("/api/change", dict{"action": "create", "path": "wrong.md"}, "", 409)
	device = ""
	list := request("/api/list", dict{}, "", 200)
	if len(list["files"].([]any)) != 0 {
		t.Fatal("cross-vault data")
	}
	device = list["device"].(string)
	request("/api/logout", dict{}, "", 200)
	request("/api/list", dict{}, "", 401)
}

func TestLifecycleAndPaths(t *testing.T) {
	v := newVault()
	for _, p := range []string{"", "..", "/a", "A/.git/config", "B/.verstak/state", "a/../b", "x.tmp", "a\\b"} {
		if _, err := v.plan(change{Action: "create", Path: p}); err == nil {
			t.Fatalf("unsafe path %q", p)
		}
	}
	ops := []operation{
		op("workspace", "id", "create", dict{"path": "A"}),
		op("file", "A/n.md", "create", dict{"path": "A/n.md", "content": "слово"}),
		op("workspace", "id", "rename", dict{"previousPath": "A", "path": "B"}),
		op("workspace", "id", "trash", dict{"path": "B"}),
		op("workspace", "id", "restore", dict{"path": "C"}),
	}
	for i, o := range ops {
		o.Seq = i + 1
		if err := v.apply(o); err != nil {
			t.Fatal(err)
		}
		if i == 3 && len(v.files) != 0 {
			t.Fatal("trash still visible")
		}
	}
	if len(v.list("C", "СЛОВО", false)) != 1 {
		t.Fatal(v.files)
	}
}

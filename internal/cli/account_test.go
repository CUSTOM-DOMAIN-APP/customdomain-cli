package cli

// account_test.go drives the account commands (`apps`, `keys`, `webhooks`, `usage`) against a fake API that answers
// from testdata/account_api.json (answers written from the spec's schemas, not recorded from production): reads send only GET, every write sends nothing without --yes
// (or a typed yes), a new secret goes only where the person asked, lists follow next_cursor, and --json prints valid
// JSON without a secret unless --show-secret is given.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixtureRoute struct {
	Method string            `json:"method"`
	Path   string            `json:"path"`
	Query  map[string]string `json:"query"`
	Status int               `json:"status"`
	Body   json.RawMessage   `json:"body"`
}

// fixtureAPI serves testdata/account_api.json and records each request.
type fixtureAPI struct {
	mu     sync.Mutex
	routes []fixtureRoute
	sent   []string // "METHOD /path?query"
	bodies map[string]string
}

func newFixtureAPI(t *testing.T) (*fixtureAPI, *httptest.Server) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "account_api.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Routes []fixtureRoute `json:"routes"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	f := &fixtureAPI{routes: doc.Routes, bodies: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		f.sent = append(f.sent, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		f.bodies[r.Method+" "+r.URL.Path] = string(body)
		if r.Header.Get("Authorization") != "Bearer cd_test_FAKEKEY" {
			t.Errorf("%s %s sent without the API key", r.Method, r.URL.Path)
		}
		for _, rt := range f.routes {
			if rt.Method != r.Method || rt.Path != r.URL.Path {
				continue
			}
			match := true
			for k, v := range rt.Query {
				if r.URL.Query().Get(k) != v {
					match = false
				}
			}
			if !match {
				continue
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(rt.Status)
			if len(rt.Body) > 0 {
				_, _ = w.Write(rt.Body)
			}
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(404)
		_, _ = w.Write([]byte(`{"code":"not_found","details":"no such route in the fixture"}`))
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

// writes lists the requests that were not GET.
func (f *fixtureAPI) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, s := range f.sent {
		if !strings.HasPrefix(s, "GET ") {
			out = append(out, s)
		}
	}
	return out
}

func accountApp(t *testing.T) (*App, *fixtureAPI, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	f, srv := newFixtureAPI(t)
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	return &App{API: srv.URL, APIKey: "cd_test_FAKEKEY", HTTP: srv.Client(), Out: out, Err: errOut,
		Now: func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) }}, f, out, errOut
}

func TestAccountReadCommands(t *testing.T) {
	for _, tc := range []struct {
		args      []string
		code      int
		want      []string
		notWant   []string
		wantQuery string
	}{
		{args: []string{"apps"}, want: []string{"ID", "app_1", "Shop", "production", "app_sb", "sandbox", "2026-11-02 09:00 UTC"}},
		{args: []string{"apps", "list"}, want: []string{"app_1", "app_sb"}},
		{args: []string{"apps", "get", "app_1"}, want: []string{"Shop", "app_1", "origin.shop.example"}},
		{args: []string{"keys", "--app", "app_1"}, want: []string{"key_1", "cd_live_k1", "active", "key_2", "revoked", "never"}, notWant: []string{"SECRET"}},
		{args: []string{"keys", "list", "--app=app_1"}, want: []string{"key_1"}},
		{args: []string{"keys"}, code: 1, want: []string{"2 applications", "--app"}},
		{args: []string{"webhooks"}, want: []string{"wh_1", "https://hooks.example.com/a", "all", "wh_2", "connection.live", "paused"}},
		{args: []string{"webhooks", "list", "--app", "app_1"}, want: []string{"wh_1"}, wantQuery: "app_id=app_1"},
		{args: []string{"webhooks", "deliveries", "--limit", "5", "--webhook", "wh_1", "--event", "connection.live"}, want: []string{"whd_2", "delivered (HTTP 200)", "not delivered (no answer)", "shop.example.com"}, wantQuery: "endpoint_id=wh_1"},
		{args: []string{"webhooks", "deliveries", "--limit", "500"}, code: 1, want: []string{"--limit must be from 1 to 200"}},
		{args: []string{"webhooks", "delivery", "whd_2"}, want: []string{"connection.live to https://hooks.example.com/a", "evt_2", "TRY", "not delivered (no answer)"}},
		{args: []string{"usage"}, want: []string{"Usage for 2026-12", "Core", "3 of 10 in 2026-12", "Remaining:   7"}},
		{args: []string{"usage", "--period", "2026-11"}, want: []string{"Usage for"}, wantQuery: "period=2026-11"},
		{args: []string{"apps", "remove"}, code: 2, want: []string{"Usage:"}},
		{args: []string{"webhooks", "delete", "wh_1"}, code: 2, want: []string{"Usage:"}},
		{args: []string{"apps", "get"}, code: 1, want: []string{"usage: customdomain apps get"}},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			app, f, out, errOut := accountApp(t)
			if code := app.Run(context.Background(), tc.args); code != tc.code {
				t.Fatalf("exit %d, want %d: %s %s", code, tc.code, out, errOut)
			}
			all := out.String() + errOut.String()
			for _, w := range tc.want {
				if !strings.Contains(all, w) {
					t.Errorf("output lacks %q:\n%s", w, all)
				}
			}
			for _, w := range tc.notWant {
				if strings.Contains(all, w) {
					t.Errorf("output has %q:\n%s", w, all)
				}
			}
			if w := f.writes(); len(w) != 0 {
				t.Errorf("a read command sent a write: %v", w)
			}
			if tc.wantQuery != "" && !strings.Contains(strings.Join(f.sent, " "), tc.wantQuery) {
				t.Errorf("no request carried %q: %v", tc.wantQuery, f.sent)
			}
			for _, word := range []string{"attention", "warning", "error:"} {
				if tc.code == 0 && strings.Contains(strings.ToLower(all), word) {
					t.Errorf("a read printed %q:\n%s", word, all)
				}
			}
		})
	}
}

func TestAccountJSONIsTheAPIAnswer(t *testing.T) {
	for _, tc := range []struct {
		args []string
		key  string
	}{
		{[]string{"apps", "--json"}, "applications"},
		{[]string{"apps", "get", "app_1", "--json"}, "id"},
		{[]string{"keys", "--app", "app_1", "--json"}, "keys"},
		{[]string{"webhooks", "--json"}, "webhooks"},
		{[]string{"webhooks", "deliveries", "--json"}, "deliveries"},
		{[]string{"webhooks", "delivery", "whd_2", "--json"}, "history"},
		{[]string{"usage", "--json"}, "quota_state"},
	} {
		app, _, out, errOut := accountApp(t)
		if code := app.Run(context.Background(), tc.args); code != 0 {
			t.Fatalf("%v = %d: %s %s", tc.args, code, out, errOut)
		}
		var v map[string]any
		if err := json.Unmarshal(out.Bytes(), &v); err != nil {
			t.Fatalf("%v printed invalid JSON (%v): %s", tc.args, err, out)
		}
		if _, ok := v[tc.key]; !ok {
			t.Errorf("%v JSON lacks %q: %s", tc.args, tc.key, out)
		}
	}
	// The webhook list follows next_cursor to the second page.
	app, _, out, _ := accountApp(t)
	_ = app.Run(context.Background(), []string{"webhooks", "--json"})
	var list struct{ Webhooks []map[string]any }
	_ = json.Unmarshal(out.Bytes(), &list)
	if len(list.Webhooks) != 2 {
		t.Fatalf("webhooks --json read %d endpoints, want 2 over two pages: %s", len(list.Webhooks), out)
	}
}

func TestAccountWritesSendNothingWithoutYes(t *testing.T) {
	for _, args := range [][]string{
		{"keys", "create", "--app", "app_1", "--show-secret"},
		{"keys", "rotate", "key_1", "--app", "app_1", "--show-secret"},
		{"keys", "revoke", "key_1", "--app", "app_1"},
		{"webhooks", "create", "https://hooks.example.com/new", "--show-secret"},
		{"webhooks", "test", "wh_1"},
	} {
		app, f, out, errOut := accountApp(t)
		if code := app.Run(context.Background(), args); code != 1 {
			t.Errorf("%v = %d, want 1: %s %s", args, code, out, errOut)
		}
		if !strings.Contains(errOut.String(), "--yes") || !strings.Contains(errOut.String(), "nothing was changed") {
			t.Errorf("%v did not say how to go ahead: %s", args, errOut)
		}
		if w := f.writes(); len(w) != 0 {
			t.Errorf("%v sent %v without --yes", args, w)
		}
	}
	// In a terminal a typed answer other than yes changes nothing either; yes goes ahead.
	app, f, _, _ := accountApp(t)
	app.In = strings.NewReader("no\n")
	if code := app.Run(context.Background(), []string{"keys", "revoke", "key_1", "--app", "app_1"}); code != 1 || len(f.writes()) != 0 {
		t.Fatalf("a typed no went ahead: %d %v", code, f.writes())
	}
	app, f, out, _ := accountApp(t)
	app.In = strings.NewReader("yes\n")
	if code := app.Run(context.Background(), []string{"keys", "revoke", "key_1", "--app", "app_1"}); code != 0 || len(f.writes()) != 1 {
		t.Fatalf("a typed yes did not revoke: %d %v %s", code, f.writes(), out)
	}
}

func TestANewSecretNeedsAPlace(t *testing.T) {
	for _, args := range [][]string{
		{"keys", "create", "--app", "app_1", "--yes"},
		{"keys", "rotate", "key_1", "--app", "app_1", "--yes"},
		{"webhooks", "create", "https://hooks.example.com/new", "--yes"},
	} {
		app, f, _, errOut := accountApp(t)
		if code := app.Run(context.Background(), args); code != 1 || !strings.Contains(errOut.String(), "--env-file") {
			t.Errorf("%v = %d: %s", args, code, errOut)
		}
		if len(f.sent) != 0 {
			t.Errorf("%v sent %v before it knew where the secret goes", args, f.sent)
		}
	}
	app, f, _, errOut := accountApp(t)
	if code := app.Run(context.Background(), []string{"webhooks", "create", "http://hooks.example.com/x", "--show-secret", "--yes"}); code != 1 || !strings.Contains(errOut.String(), "https") || len(f.sent) != 0 {
		t.Errorf("a plain http receiver = %d %v: %s", code, f.sent, errOut)
	}
}

func TestKeysCreateSavesTheSecretAndNeverPrintsIt(t *testing.T) {
	app, f, out, errOut := accountApp(t)
	env := filepath.Join(t.TempDir(), ".env.local")
	if code := app.Run(context.Background(), []string{"keys", "create", "--app", "app_1", "--name", "ci", "--environment", "production", "--scopes", "domains:read, domains:connect", "--env-file", env, "--yes"}); code != 0 {
		t.Fatalf("keys create = %d: %s %s", code, out, errOut)
	}
	if strings.Contains(out.String()+errOut.String(), "SECRETVALUE") {
		t.Fatalf("the secret was printed: %s %s", out, errOut)
	}
	if !strings.Contains(out.String(), "key_9") || !strings.Contains(out.String(), "cd_live_k9") {
		t.Fatalf("output = %s", out)
	}
	b, _ := os.ReadFile(env)
	if strings.TrimSpace(string(b)) != "CUSTOMDOMAIN_API_KEY=cd_live_k9SECRETVALUE" {
		t.Fatalf("env file = %q", b)
	}
	if fi, _ := os.Stat(env); fi.Mode().Perm() != 0o600 {
		t.Fatalf("env file mode = %v", fi.Mode().Perm())
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(f.bodies["POST /v1/applications/app_1/keys"]), &body)
	if body["name"] != "ci" || body["environment"] != "production" || len(body["scopes"].([]any)) != 2 {
		t.Fatalf("create body = %v", body)
	}
	// A second create into the same file is refused before anything is sent.
	app2, f2, _, errOut2 := accountApp(t)
	if code := app2.Run(context.Background(), []string{"keys", "create", "--app", "app_1", "--env-file", env, "--yes"}); code != 1 || len(f2.sent) != 0 || !strings.Contains(errOut2.String(), "already set") {
		t.Fatalf("second create = %d %v %s", code, f2.sent, errOut2)
	}
	// --json leaves the secret out unless --show-secret is given.
	app3, _, out3, _ := accountApp(t)
	if code := app3.Run(context.Background(), []string{"keys", "create", "--app", "app_1", "--env-file", filepath.Join(t.TempDir(), "e"), "--yes", "--json"}); code != 0 || strings.Contains(out3.String(), "SECRETVALUE") || !strings.Contains(out3.String(), "key_9") {
		t.Fatalf("keys create --json = %d: %s", code, out3)
	}
}

func TestKeysRotateCreatesThenRevokes(t *testing.T) {
	app, f, out, errOut := accountApp(t)
	env := filepath.Join(t.TempDir(), ".env")
	_ = os.WriteFile(env, []byte("OTHER=1\nCUSTOMDOMAIN_API_KEY=cd_live_old\n"), 0o600)
	if code := app.Run(context.Background(), []string{"keys", "rotate", "key_1", "--app", "app_1", "--env-file", env, "--yes"}); code != 0 {
		t.Fatalf("keys rotate = %d: %s %s", code, out, errOut)
	}
	w := f.writes()
	if len(w) != 2 || !strings.HasPrefix(w[0], "POST /v1/applications/app_1/keys") || !strings.HasPrefix(w[1], "DELETE /v1/applications/app_1/keys/key_1") {
		t.Fatalf("rotate sent %v, want the create and then the revoke", w)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(f.bodies["POST /v1/applications/app_1/keys"]), &body)
	if body["name"] != "server" || body["scope"] != "application" || body["environment"] != "production" {
		t.Fatalf("rotate did not copy the old key's settings: %v", body)
	}
	b, _ := os.ReadFile(env)
	if string(b) != "OTHER=1\nCUSTOMDOMAIN_API_KEY=cd_live_k9SECRETVALUE\n" {
		t.Fatalf("env file = %q", b)
	}
	// --keep-old creates and keeps the old key; a revoked key cannot be rotated.
	app2, f2, _, _ := accountApp(t)
	if code := app2.Run(context.Background(), []string{"keys", "rotate", "key_1", "--app", "app_1", "--show-secret", "--keep-old", "--yes"}); code != 0 || len(f2.writes()) != 1 {
		t.Fatalf("rotate --keep-old = %d %v", code, f2.writes())
	}
	app3, f3, _, errOut3 := accountApp(t)
	if code := app3.Run(context.Background(), []string{"keys", "rotate", "key_2", "--app", "app_1", "--show-secret", "--yes"}); code != 1 || len(f3.writes()) != 0 || !strings.Contains(errOut3.String(), "already revoked") {
		t.Fatalf("rotate of a revoked key = %d %v %s", code, f3.writes(), errOut3)
	}
	// The workspace default key is not replaced from here, and nothing is sent.
	app4, f4, _, errOut4 := accountApp(t)
	if code := app4.Run(context.Background(), []string{"keys", "rotate", "key_3", "--app", "app_1", "--show-secret", "--yes"}); code != 1 || len(f4.writes()) != 0 || !strings.Contains(errOut4.String(), "default key") {
		t.Fatalf("rotate of the default key = %d %v %s", code, f4.writes(), errOut4)
	}
	// A key with an end date keeps it, so a rotation never makes a key last longer.
	app5, f5, _, errOut5 := accountApp(t)
	for i := range f5.routes {
		if f5.routes[i].Method == "POST" && f5.routes[i].Path == "/v1/applications/app_1/keys" {
			f5.routes[i].Body = json.RawMessage(`{"id":"key_9","application_id":"app_1","name":"ci","prefix":"cd_live_k9","environment":"production","scope":"application","expires_at":"2027-03-01T00:00:00Z","key":"cd_live_k9SECRETVALUE"}`)
		}
	}
	if code := app5.Run(context.Background(), []string{"keys", "rotate", "key_4", "--app", "app_1", "--show-secret", "--keep-old", "--yes"}); code != 0 {
		t.Fatalf("rotate of an expiring key = %d %s", code, errOut5)
	}
	var body5 map[string]any
	_ = json.Unmarshal([]byte(f5.bodies["POST /v1/applications/app_1/keys"]), &body5)
	if body5["expires_at"] != "2027-03-01T00:00:00Z" || body5["name"] != "ci" {
		t.Fatalf("rotate did not keep the end date: %v", body5)
	}
	// An expired key is refused before anything is sent, so a rotation never turns it into a key that never ends.
	app6, f6, _, errOut6 := accountApp(t)
	app6.Now = func() time.Time { return time.Date(2028, 1, 1, 0, 0, 0, 0, time.UTC) }
	if code := app6.Run(context.Background(), []string{"keys", "rotate", "key_4", "--app", "app_1", "--show-secret", "--yes"}); code != 1 || len(f6.writes()) != 0 || !strings.Contains(errOut6.String(), "expired") {
		t.Fatalf("rotate of an expired key = %d %v %s", code, f6.writes(), errOut6)
	}
	// A key the API makes for an agent, a member or a build keeps its role only through its name, which a new key cannot copy,
	// so these are refused before anything is sent and the person is pointed at `keys create`.
	for _, id := range []string{"key_5", "key_6", "key_7"} {
		appR, fR, _, errR := accountApp(t)
		if code := appR.Run(context.Background(), []string{"keys", "rotate", id, "--app", "app_1", "--show-secret", "--yes"}); code != 1 || len(fR.writes()) != 0 || !strings.Contains(errR.String(), "keys create") || !strings.Contains(errR.String(), "reserved") {
			t.Fatalf("rotate of %s = %d %v %s", id, code, fR.writes(), errR)
		}
	}
}

func TestKeysCreateSaysTheKeyExistsWhenItsSecretCannotBeSaved(t *testing.T) {
	app, f, _, errOut := accountApp(t)
	env := filepath.Join(t.TempDir(), "missing-dir", ".env.local")
	if code := app.Run(context.Background(), []string{"keys", "create", "--app", "app_1", "--env-file", env, "--yes"}); code != 1 {
		t.Fatalf("keys create into a missing folder = %d: %s", code, errOut)
	}
	if w := f.writes(); len(w) != 1 || !strings.Contains(errOut.String(), "key_9 was created") || !strings.Contains(errOut.String(), "keys revoke key_9") {
		t.Fatalf("writes %v, stderr %s", w, errOut)
	}
}

func TestWebhooksCreateAndTest(t *testing.T) {
	app, f, out, errOut := accountApp(t)
	env := filepath.Join(t.TempDir(), ".env.local")
	if code := app.Run(context.Background(), []string{"webhooks", "create", "https://hooks.example.com/new", "--app", "app_1", "--events", "connection.live,connection.failed", "--env-file", env, "--yes", "--json"}); code != 0 {
		t.Fatalf("webhooks create = %d: %s %s", code, out, errOut)
	}
	if strings.Contains(out.String(), "whsec_") {
		t.Fatalf("--json printed the secret: %s", out)
	}
	var created map[string]any
	if err := json.Unmarshal(out.Bytes(), &created); err != nil || created["id"] != "wh_9" {
		t.Fatalf("create JSON = %v %s", err, out)
	}
	if b, _ := os.ReadFile(env); !strings.Contains(string(b), "CUSTOMDOMAIN_WEBHOOK_SECRET=whsec_FAKESECRET") {
		t.Fatalf("env file = %q", b)
	}
	var body map[string]any
	_ = json.Unmarshal([]byte(f.bodies["POST /v1/webhooks"]), &body)
	if body["url"] != "https://hooks.example.com/new" || body["application_id"] != "app_1" || len(body["events"].([]any)) != 2 {
		t.Fatalf("create body = %v", body)
	}

	app2, _, out2, _ := accountApp(t)
	if code := app2.Run(context.Background(), []string{"webhooks", "test", "wh_1", "--yes"}); code != 0 || !strings.Contains(out2.String(), "delivered (HTTP 200)") {
		t.Fatalf("webhooks test = %d: %s", code, out2)
	}
	app3, _, out3, errOut3 := accountApp(t)
	if code := app3.Run(context.Background(), []string{"webhooks", "test", "wh_2", "--yes"}); code != 1 || !strings.Contains(out3.String(), "not delivered (HTTP 500)") || !strings.Contains(errOut3.String(), "did not accept") {
		t.Fatalf("a failed test = %d: %s %s", code, out3, errOut3)
	}
}

// With a member's API key the API can answer a rotate with a key under another name and the caller's own role. The
// new key must have the old key's name before its secret is saved or the old key is revoked.
func TestKeysRotateStopsWhenTheNewKeyHasAnotherName(t *testing.T) {
	for _, keepOld := range []bool{false, true} {
		app, f, out, errOut := accountApp(t)
		for i := range f.routes {
			if f.routes[i].Method == "POST" && f.routes[i].Path == "/v1/applications/app_1/keys" {
				f.routes[i].Body = json.RawMessage(`{"id":"key_9","application_id":"app_1","name":"member:usr_1","prefix":"cd_live_k9","environment":"production","scope":"application","key":"cd_live_k9SECRETVALUE"}`)
			}
		}
		env := filepath.Join(t.TempDir(), ".env")
		_ = os.WriteFile(env, []byte("CUSTOMDOMAIN_API_KEY=cd_live_old\n"), 0o600)
		args := []string{"keys", "rotate", "key_1", "--app", "app_1", "--env-file", env, "--yes"}
		if keepOld {
			args = append(args, "--keep-old")
		}
		code := app.Run(context.Background(), args)
		if code != 1 {
			t.Fatalf("keep-old=%v: rotate with a renamed new key = %d, want 1: %s %s", keepOld, code, out, errOut)
		}
		if w := f.writes(); len(w) != 1 || !strings.HasPrefix(w[0], "POST ") {
			t.Fatalf("keep-old=%v: rotate sent %v, want only the create and no revoke", keepOld, w)
		}
		if b, _ := os.ReadFile(env); string(b) != "CUSTOMDOMAIN_API_KEY=cd_live_old\n" {
			t.Fatalf("keep-old=%v: the saved key was changed: %q", keepOld, b)
		}
		msg := errOut.String()
		if !strings.Contains(msg, "key_9") || !strings.Contains(msg, "member:usr_1") || !strings.Contains(msg, "keys revoke key_9") || !strings.Contains(msg, "key_1 still works") {
			t.Fatalf("keep-old=%v: the message does not name the new key, its name, or what to do: %s", keepOld, msg)
		}
		if strings.Contains(out.String()+msg, "SECRETVALUE") {
			t.Fatalf("keep-old=%v: the secret was printed: %s %s", keepOld, out, msg)
		}
	}
}

// The server gives a new key the calling key's end date when the old key has none, and the whole role when the new key
// has no scopes. A key that differs from the old one in end date, scopes, scope or environment cannot stand in for it.
func TestKeysRotateStopsWhenTheNewKeyDiffersFromTheOldOne(t *testing.T) {
	const ok = `"id":"key_9","application_id":"app_1","name":"server","prefix":"cd_live_k9","environment":"production","scope":"application","scopes":["domains:read"],"key":"cd_live_k9SECRETVALUE"`
	cases := map[string]string{
		"an end date the old key lacks": "{" + ok + `,"expires_at":"2027-01-01T00:00:00Z"}`,
		"no scopes":                     `{"id":"key_9","application_id":"app_1","name":"server","prefix":"cd_live_k9","environment":"production","scope":"application","key":"cd_live_k9SECRETVALUE"}`,
		"other scopes":                  `{"id":"key_9","application_id":"app_1","name":"server","prefix":"cd_live_k9","environment":"production","scope":"application","scopes":["domains:read","keys:manage"],"key":"cd_live_k9SECRETVALUE"}`,
		"another scope":                 `{"id":"key_9","application_id":"app_1","name":"server","prefix":"cd_live_k9","environment":"production","scope":"workspace","scopes":["domains:read"],"key":"cd_live_k9SECRETVALUE"}`,
		"another environment":           `{"id":"key_9","application_id":"app_1","name":"server","prefix":"cd_live_k9","environment":"sandbox","scope":"application","scopes":["domains:read"],"key":"cd_live_k9SECRETVALUE"}`,
	}
	for label, answer := range cases {
		for _, keepOld := range []bool{false, true} {
			app, f, out, errOut := accountApp(t)
			for i := range f.routes {
				if f.routes[i].Method == "POST" && f.routes[i].Path == "/v1/applications/app_1/keys" {
					f.routes[i].Body = json.RawMessage(answer)
				}
			}
			env := filepath.Join(t.TempDir(), ".env")
			_ = os.WriteFile(env, []byte("CUSTOMDOMAIN_API_KEY=cd_live_old\n"), 0o600)
			args := []string{"keys", "rotate", "key_1", "--app", "app_1", "--env-file", env, "--yes"}
			if keepOld {
				args = append(args, "--keep-old")
			}
			if code := app.Run(context.Background(), args); code != 1 {
				t.Fatalf("%s, keep-old=%v: rotate = %d, want 1: %s %s", label, keepOld, code, out, errOut)
			}
			if w := f.writes(); len(w) != 1 || !strings.HasPrefix(w[0], "POST ") {
				t.Fatalf("%s, keep-old=%v: rotate sent %v, want only the create and no revoke", label, keepOld, w)
			}
			if b, _ := os.ReadFile(env); string(b) != "CUSTOMDOMAIN_API_KEY=cd_live_old\n" {
				t.Fatalf("%s, keep-old=%v: the saved key was changed: %q", label, keepOld, b)
			}
			msg := errOut.String()
			if !strings.Contains(msg, "key_9") || !strings.Contains(msg, "keys revoke key_9") || !strings.Contains(msg, "key_1 still works") || strings.Contains(out.String()+msg, "SECRETVALUE") {
				t.Fatalf("%s, keep-old=%v: the message is wrong or leaks the secret: %s", label, keepOld, msg)
			}
		}
	}
}

// A terminal sign in has no API key to replace. Rotating would copy the settings of an ordinary key into a key made for
// the sign in's own role, and write it over the saved key, so rotate refuses before anything is sent.
func TestKeysRotateRefusesOnASignIn(t *testing.T) {
	app, f, out, errOut := accountApp(t)
	app.APIKey = ""
	app.CredPath = filepath.Join(t.TempDir(), "credentials.json")
	if err := app.save(&Credentials{API: app.API, ClientID: "c", AccessToken: "tok", RefreshToken: "r", ExpiresAt: app.now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(t.TempDir(), ".env")
	_ = os.WriteFile(env, []byte("CUSTOMDOMAIN_API_KEY=cd_live_old\n"), 0o600)
	code := app.Run(context.Background(), []string{"keys", "rotate", "key_1", "--app", "app_1", "--env-file", env, "--yes"})
	if code != 1 || len(f.sent) != 0 {
		t.Fatalf("rotate on a sign in = %d, sent %v, want 1 and nothing sent: %s %s", code, f.sent, out, errOut)
	}
	if msg := errOut.String(); !strings.Contains(msg, "keys create") || !strings.Contains(msg, "CUSTOMDOMAIN_API_KEY") {
		t.Fatalf("the refusal does not point to keys create or an API key: %s", msg)
	}
	if b, _ := os.ReadFile(env); string(b) != "CUSTOMDOMAIN_API_KEY=cd_live_old\n" {
		t.Fatalf("the saved key was changed: %q", b)
	}
}

// On a terminal sign in the API can ask for an emailed code before it revokes a key: the first call changes nothing, mails
// the code to the person who approved the sign in and answers 400 confirm_code_required; the same call with the code
// in X-Confirm-Code goes through. The CLI must say how to give the code, and send it.
func TestKeysRevokeOnASignInSendsTheEmailedCode(t *testing.T) {
	var mu sync.Mutex
	var got []string // "DELETE path code=<X-Confirm-Code>"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		code := r.Header.Get("X-Confirm-Code")
		got = append(got, r.Method+" "+r.URL.Path+" code="+code)
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("sent without the sign in token: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch code {
		case "":
			w.WriteHeader(400)
			_, _ = w.Write([]byte(`{"code":"confirm_code_required","title":"This action needs a code from the person.","details":"The person was emailed a code."}`))
		case "12345678":
			w.WriteHeader(204)
		default:
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"code":"confirm_code_invalid","title":"That code is not right."}`))
		}
	}))
	defer srv.Close()
	newApp := func() (*App, *bytes.Buffer, *bytes.Buffer) {
		out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
		app := &App{API: srv.URL, HTTP: srv.Client(), Out: out, Err: errOut,
			CredPath: filepath.Join(t.TempDir(), "credentials.json"),
			Now:      func() time.Time { return time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC) }}
		if err := app.save(&Credentials{API: srv.URL, ClientID: "c", AccessToken: "tok", RefreshToken: "r", ExpiresAt: app.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		return app, out, errOut
	}

	app, out, errOut := newApp()
	if code := app.Run(context.Background(), []string{"keys", "revoke", "key_1", "--app", "app_1", "--yes"}); code != 1 {
		t.Fatalf("revoke without the code = %d, want 1: %s %s", code, out, errOut)
	}
	if msg := errOut.String(); !strings.Contains(msg, "--confirm-code") || !strings.Contains(msg, "emailed") || !strings.Contains(msg, "nothing was changed") {
		t.Fatalf("the answer does not say how to give the emailed code: %s", msg)
	}

	app, out, errOut = newApp()
	if code := app.Run(context.Background(), []string{"keys", "revoke", "key_1", "--app", "app_1", "--yes", "--confirm-code", "12345678"}); code != 0 {
		t.Fatalf("revoke with the code = %d, want 0: %s %s", code, out, errOut)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"DELETE /v1/applications/app_1/keys/key_1 code=", "DELETE /v1/applications/app_1/keys/key_1 code=12345678"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("requests = %v, want %v", got, want)
	}
}

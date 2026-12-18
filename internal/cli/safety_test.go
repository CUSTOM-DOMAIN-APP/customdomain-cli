package cli

// safety_test.go holds the CLI safety basics (EN14b): a plain http address is refused before any token is sent,
// `domains` follows the API's next_cursor to the last page, and every API error prints the request id.

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// keyApp is an App that signs with an API key against api, writing everything to one buffer.
func keyApp(api string, client *http.Client) (*App, *bytes.Buffer) {
	out := &bytes.Buffer{}
	return &App{API: api, APIKey: "cd_test_FAKEKEY", HTTP: client, Out: out, Err: out}, out
}

type noRoundTrip struct{ t *testing.T }

func (n noRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	n.t.Errorf("a request left the CLI for %s", r.URL)
	return nil, http.ErrNotSupported
}

func TestPlainHTTPIsRefusedBeforeAnythingIsSent(t *testing.T) {
	for _, api := range []string{"http://api.example.com", "http://10.0.0.5:8080", "http://localhost.example.com", "ftp://api.example.com"} {
		app, out := keyApp(api, &http.Client{Transport: noRoundTrip{t}})
		if code := app.Run(context.Background(), []string{"domains"}); code != 1 {
			t.Fatalf("%s: exit %d, want 1", api, code)
		}
		if !strings.Contains(out.String(), "https") || strings.Contains(out.String(), "FAKEKEY") {
			t.Fatalf("%s: message = %q", api, out)
		}
	}
	// login registers before it signs in; that call is refused too.
	app, _ := keyApp("http://api.example.com", &http.Client{Transport: noRoundTrip{t}})
	if code := app.Run(context.Background(), []string{"login"}); code != 1 {
		t.Fatalf("login over plain http = %d, want 1", code)
	}
}

func TestPlainHTTPIsAllowedOnlyForThisComputer(t *testing.T) {
	for addr, want := range map[string]bool{
		"https://api.customdomain.ai": true, "http://localhost:3000": true, "http://LOCALHOST": true,
		"http://127.0.0.1:8080": true, "http://[::1]:8080": true,
		"http://api.customdomain.ai": false, "http://127.0.0.1.example.com": false, "http://0.0.0.0": false,
	} {
		u, _ := url.Parse(addr)
		if got := checkSecure(u) == nil; got != want {
			t.Errorf("checkSecure(%s) allowed = %v, want %v", addr, got, want)
		}
	}
}

func TestAnHTTPSRedirectToPlainHTTPIsStopped(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://elsewhere.example.com/v1/connections", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	client := srv.Client()
	client.CheckRedirect = refuseDowngrade
	app, out := keyApp(srv.URL, client)
	if code := app.Run(context.Background(), []string{"domains"}); code != 1 || !strings.Contains(out.String(), "plain http") {
		t.Fatalf("redirect to plain http = %d: %s", code, out)
	}
}

func TestLocalhostOverPlainHTTPStillWorks(t *testing.T) {
	r := newRig(t) // httptest serves on 127.0.0.1
	if code := r.app.Run(context.Background(), []string{"domains"}); code != 1 || !strings.Contains(r.out.String(), "customdomain login") {
		t.Fatalf("loopback http was not reached: %d %s", code, r.out)
	}
}

func TestDomainsFollowsTheCursorToTheLastPage(t *testing.T) {
	var cursors []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cursors = append(cursors, r.URL.Query().Get("cursor"))
		switch r.URL.Query().Get("cursor") {
		case "":
			_, _ = w.Write([]byte(`{"connections":[{"domain":"c.example.com","status":"live"},{"domain":"a.example.com","status":"live"}],"count":2,"next_cursor":"page2=="}`))
		case "page2==":
			_, _ = w.Write([]byte(`{"connections":[{"domain":"b.example.com","status":"pending"}],"count":1,"next_cursor":"page3"}`))
		case "page3":
			_, _ = w.Write([]byte(`{"connections":[{"domain":"d.example.com","status":"live"}],"count":1}`))
		default:
			t.Errorf("unexpected cursor %q", r.URL.Query().Get("cursor"))
		}
	}))
	t.Cleanup(srv.Close)
	app, out := keyApp(srv.URL, srv.Client())
	if code := app.Run(context.Background(), []string{"domains"}); code != 0 {
		t.Fatalf("domains = %d: %s", code, out)
	}
	for _, d := range []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com"} {
		if !strings.Contains(out.String(), d) {
			t.Errorf("%s missing from the list: %s", d, out)
		}
	}
	if strings.Index(out.String(), "a.example.com") > strings.Index(out.String(), "b.example.com") {
		t.Errorf("the pages were not merged in order: %s", out)
	}
	if len(cursors) != 3 || cursors[1] != "page2==" || cursors[2] != "page3" {
		t.Errorf("cursors sent = %q", cursors)
	}
}

func TestDomainsStopsWhenTheServerRepeatsACursor(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"connections":[{"domain":"a.example.com","status":"live"}],"next_cursor":"same"}`))
	}))
	t.Cleanup(srv.Close)
	app, out := keyApp(srv.URL, srv.Client())
	if code := app.Run(context.Background(), []string{"domains"}); code != 0 || calls != 2 {
		t.Fatalf("domains = %d after %d calls: %s", code, calls, out)
	}
}

func TestEveryErrorPrintsTheRequestID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/connections": // the error body carries request_id (EN69)
			w.Header().Set("X-Request-Id", "req_header")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"code":"upstream","details":"the provider did not answer","request_id":"req_body1"}`))
		case "/v1/me": // only the header, as the sign in routes send it
			w.Header().Set("X-Request-Id", "req_header2")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"access_denied"}`))
		default: // an error that is not JSON at all
			w.Header().Set("X-Request-Id", "req_plain3")
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	for cmd, want := range map[string]string{
		"domains": "the provider did not answer (request id req_body1)",
		"whoami":  "access_denied (request id req_header2)",
		"doctor":  "HTTP 500 (request id req_plain3)",
	} {
		app, out := keyApp(srv.URL, srv.Client())
		args := []string{cmd}
		if cmd == "doctor" {
			args = append(args, "shop.example.com")
		}
		if code := app.Run(context.Background(), args); code != 1 || !strings.Contains(out.String(), want) {
			t.Errorf("%s = %d, want %q in %q", cmd, code, want, out)
		}
	}
}

func TestAnErrorWithoutAnIDStaysAsItWas(t *testing.T) {
	if got := (&apiError{Status: 404}).Error(); got != "HTTP 404" {
		t.Fatalf("Error() = %q", got)
	}
}

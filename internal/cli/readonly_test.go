package cli

// readonly_test.go covers the read only diagnosis commands: `domains list`, `domain status` and `logs view` print
// neutral facts (no alarm or fix words), send only GET requests, find the domain by name, and the CLI has no command
// that writes. It also checks the update message carries the CustomDomain™ brand, and that --help after a command prints
// the help without a request.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// readOnlyServer answers the three read routes and records every method it was sent.
func readOnlyServer(t *testing.T, methods *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*methods = append(*methods, r.Method)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/connections":
			_, _ = w.Write([]byte(`{"connections":[{"id":"con_1","domain":"shop.example.com","status":"live"},{"id":"con_2","domain":"b.example.org","status":"failed"}]}`))
		case "/v1/connections/con_2":
			_, _ = w.Write([]byte(`{"id":"con_2","domain":"b.example.org","status":"failed","setup_type":"manual","provider_id":"cloudflare","created_at":"2026-12-01T10:00:00Z","last_checked_at":"2026-12-02T11:30:00Z"}`))
		case "/v1/connections/con_2/events":
			if r.URL.Query().Get("limit") != "5" || r.URL.Query().Get("kind") != "drift." {
				t.Errorf("events query = %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"events":[{"kind":"drift.found","created_at":"2026-12-02T11:30:45Z"},{"kind":"certificate.issued","created_at":"2026-12-01T10:05:00Z"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestDomainsListIsTheSameAsDomains(t *testing.T) {
	var methods []string
	srv := readOnlyServer(t, &methods)
	defer srv.Close()
	app, out := keyApp(srv.URL, srv.Client())
	if code := app.Run(context.Background(), []string{"domains", "list"}); code != 0 {
		t.Fatalf("domains list = %d: %s", code, out)
	}
	if !strings.Contains(out.String(), "b.example.org") || !strings.Contains(out.String(), "shop.example.com") {
		t.Fatalf("output = %s", out)
	}
	if code := app.Run(context.Background(), []string{"domains", "remove"}); code != 2 {
		t.Fatalf("domains remove = %d, want 2", code)
	}
}

func TestDomainStatusIsNeutralAndReadOnly(t *testing.T) {
	var methods []string
	srv := readOnlyServer(t, &methods)
	defer srv.Close()
	app, out := keyApp(srv.URL, srv.Client())
	if code := app.Run(context.Background(), []string{"domain", "status", "B.Example.org."}); code != 0 {
		t.Fatalf("domain status = %d: %s", code, out)
	}
	got := out.String()
	for _, want := range []string{"b.example.org", "Status:", "failed", "cloudflare", "manual", "2026-12-02T11:30:00Z"} {
		if !strings.Contains(got, want) {
			t.Errorf("status output lacks %q:\n%s", want, got)
		}
	}
	assertNeutral(t, got)
	assertOnlyGET(t, methods)
	out.Reset()
	if code := app.Run(context.Background(), []string{"domain", "status", "nope.example.com"}); code != 1 || !strings.Contains(out.String(), "no domain") {
		t.Fatalf("unknown domain = %d: %s", code, out)
	}
}

func TestLogsViewListsEventsNewestFirstAndIsReadOnly(t *testing.T) {
	var methods []string
	srv := readOnlyServer(t, &methods)
	defer srv.Close()
	app, out := keyApp(srv.URL, srv.Client())
	args := []string{"logs", "view", "b.example.org", "--limit", "5", "--kind", "drift."}
	if code := app.Run(context.Background(), args); code != 0 {
		t.Fatalf("logs view = %d: %s", code, out)
	}
	got := out.String()
	if i, j := strings.Index(got, "drift.found"), strings.Index(got, "certificate.issued"); i < 0 || j < 0 || i > j {
		t.Fatalf("events out of order:\n%s", got)
	}
	if !strings.Contains(got, "2026-12-02 11:30 UTC") {
		t.Errorf("time not shown as UTC minute:\n%s", got)
	}
	assertNeutral(t, got)
	assertOnlyGET(t, methods)
	if code := app.Run(context.Background(), []string{"logs", "view", "b.example.org", "--limit", "999"}); code != 1 {
		t.Fatalf("limit 999 = %d, want 1", code)
	}
	if code := app.Run(context.Background(), []string{"logs", "tail", "b.example.org"}); code != 2 {
		t.Fatalf("logs tail = %d, want 2", code)
	}
}

func TestNoWriteCommandExists(t *testing.T) {
	var methods []string
	srv := readOnlyServer(t, &methods)
	defer srv.Close()
	app, out := keyApp(srv.URL, srv.Client())
	for _, cmd := range [][]string{{"domain", "add", "x.com"}, {"domain", "remove", "x.com"}, {"domain", "fix", "x.com"}, {"connect", "x.com"}, {"disconnect", "x.com"}} {
		if code := app.Run(context.Background(), cmd); code != 2 {
			t.Errorf("%v = %d, want usage exit 2: %s", cmd, code, out)
		}
	}
	if len(methods) != 0 {
		t.Fatalf("a write attempt reached the server: %v", methods)
	}
}

func TestHelpFlagPrintsUsageAndSendsNothing(t *testing.T) {
	var methods []string
	srv := readOnlyServer(t, &methods)
	defer srv.Close()
	app, out := keyApp(srv.URL, srv.Client())
	for _, args := range [][]string{{"domain", "status", "--help"}, {"logs", "view", "-h"}, {"domain", "--help"}, {"domains", "--help"}, {"doctor", "--help"}, {"init", "--help"}} {
		out.Reset()
		if code := app.Run(context.Background(), args); code != 0 || !strings.Contains(out.String(), "Usage:") {
			t.Errorf("%v = %d: %s", args, code, out)
		}
	}
	if len(methods) != 0 {
		t.Errorf("help sent requests: %v", methods)
	}
	if !strings.Contains(Usage, "the CustomDomain™ command line client") {
		t.Errorf("usage line lacks the brand: %s", Usage)
	}
}

func TestUpdateMessageUsesTheBrand(t *testing.T) {
	e := &apiError{Status: 426, Code: "client_update_required"}
	if got := e.Error(); !strings.Contains(got, "CustomDomain™ CLI") {
		t.Fatalf("message = %q", got)
	}
}

// assertNeutral fails when output about an end user's domain carries an alarm word or a fix prompt.
func assertNeutral(t *testing.T, s string) {
	t.Helper()
	low := strings.ToLower(s)
	for _, bad := range []string{"needs attention", "action required", "warning", "alert", "please fix", "you should", "run `customdomain fix", "in the way"} {
		if strings.Contains(low, bad) {
			t.Errorf("output has %q:\n%s", bad, s)
		}
	}
}

func assertOnlyGET(t *testing.T, methods []string) {
	t.Helper()
	if len(methods) == 0 {
		t.Fatal("no request reached the server")
	}
	for _, m := range methods {
		if m != http.MethodGet {
			t.Fatalf("a %s request was sent by a read only command", m)
		}
	}
}

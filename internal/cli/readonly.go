package cli

// readonly.go holds the read only diagnosis commands for developers: `domain status <domain>` and
// `logs view <domain>`. They only GET, never change anything, and print plain facts about a domain: no alarm words,
// no "needs attention" and no fix prompts, because a domain belongs to the client's end user and the developer only
// views it. The sign in token is used through a.call and is never printed.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// findConnection returns the connection for a domain name (case and a trailing dot do not matter).
func (a *App) findConnection(ctx context.Context, domain string) (*connection, error) {
	want := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(domain), "."))
	all, err := a.listConnections(ctx)
	if err != nil {
		return nil, err
	}
	for i := range all {
		if strings.ToLower(all[i].Domain) == want && all[i].ID != "" {
			return &all[i], nil
		}
	}
	return nil, fmt.Errorf("no domain %q in this workspace; `customdomain domains` lists them", domain)
}

// domainStatus prints one domain's state, read only.
func (a *App) domainStatus(ctx context.Context, domain string) error {
	c, err := a.findConnection(ctx, domain)
	if err != nil {
		return err
	}
	var out struct {
		Domain        string `json:"domain"`
		Host          string `json:"host"`
		ProviderID    string `json:"provider_id"`
		SetupType     string `json:"setup_type"`
		Status        string `json:"status"`
		Managed       bool   `json:"managed"`
		Sandbox       bool   `json:"sandbox"`
		CreatedAt     string `json:"created_at"`
		LastCheckedAt string `json:"last_checked_at"`
	}
	if err := a.call(ctx, http.MethodGet, "/v1/connections/"+url.PathEscape(c.ID), nil, &out); err != nil {
		return err
	}
	if out.Domain == "" {
		out.Domain = c.Domain
	}
	row := func(label, value string) {
		if value != "" {
			fmt.Fprintf(a.Out, "  %-13s%s\n", label+":", value)
		}
	}
	fmt.Fprintln(a.Out, out.Domain)
	row("Status", out.Status)
	row("Setup", out.SetupType)
	row("DNS is at", out.ProviderID)
	if out.Managed {
		row("Mode", "managed")
	}
	if out.Sandbox {
		row("Environment", "sandbox")
	}
	row("Connected", out.CreatedAt)
	row("Last checked", out.LastCheckedAt)
	return nil
}

type domainLogEvent struct {
	Kind      string `json:"kind"`
	CreatedAt string `json:"created_at"`
}

// maxLogLimit is the API's page size ceiling for the events call.
const maxLogLimit = 200

// logsView prints a domain's log, newest first, one page (`--limit`, up to 200), read only.
func (a *App) logsView(ctx context.Context, args []string) error {
	domain := args[0]
	fs := flag.NewFlagSet("logs view", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	limit := fs.Int("limit", 50, "")
	kind := fs.String("kind", "", "")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return errors.New("usage: customdomain logs view <domain> [--limit 50] [--kind drift.]")
	}
	if *limit < 1 || *limit > maxLogLimit {
		return fmt.Errorf("--limit must be from 1 to %d", maxLogLimit)
	}
	c, err := a.findConnection(ctx, domain)
	if err != nil {
		return err
	}
	q := url.Values{}
	q.Set("limit", strconv.Itoa(*limit))
	if *kind != "" {
		q.Set("kind", *kind)
	}
	var out struct {
		Events []domainLogEvent `json:"events"`
	}
	if err := a.call(ctx, http.MethodGet, "/v1/connections/"+url.PathEscape(c.ID)+"/events?"+q.Encode(), nil, &out); err != nil {
		return err
	}
	if len(out.Events) == 0 {
		fmt.Fprintln(a.Out, "No log entries.")
		return nil
	}
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tEVENT")
	for _, e := range out.Events {
		fmt.Fprintf(tw, "%s\t%s\n", logTime(e.CreatedAt), e.Kind)
	}
	return tw.Flush()
}

// logTime shows an RFC 3339 time as a UTC minute; anything else is shown as it came.
func logTime(s string) string {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return s
	}
	return t.UTC().Format("2006-01-02 15:04 UTC")
}

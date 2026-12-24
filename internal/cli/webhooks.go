package cli

// webhooks.go holds `webhooks list|create|test|deliveries|delivery` (listWebhooks, createWebhook, testWebhook,
// listWebhookDeliveries and getWebhookDelivery in apps/app/openapi-v1.yaml). Listing and reading deliveries only read;
// create and test change or send something and need --yes. A new endpoint's signing secret goes to --env-file as
// CUSTOMDOMAIN_WEBHOOK_SECRET or, only with --show-secret, to the screen.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
)

// envWebhookSecret is the variable `webhooks create --env-file` writes.
const envWebhookSecret = "CUSTOMDOMAIN_WEBHOOK_SECRET"

// maxDeliveryLimit is the API's page size ceiling for deliveries.
const maxDeliveryLimit = 200

type webhookRow struct {
	ID            string   `json:"id"`
	ApplicationID string   `json:"application_id"`
	URL           string   `json:"url"`
	Events        []string `json:"events"`
	Secret        *string  `json:"secret"`
	PausedAt      *string  `json:"paused_at"`
	CreatedAt     string   `json:"created_at"`
}

// events is "all" for an endpoint that takes every event, else the list.
func (w webhookRow) events() string {
	for _, e := range w.Events {
		if e == "*" {
			return "all"
		}
	}
	if len(w.Events) == 0 {
		return "all"
	}
	return strings.Join(w.Events, ",")
}

func (w webhookRow) state() string {
	if w.PausedAt != nil && *w.PausedAt != "" {
		return "paused"
	}
	return "on"
}

type deliveryRow struct {
	ID            string `json:"id"`
	EndpointID    string `json:"endpoint_id"`
	ApplicationID string `json:"application_id"`
	URL           string `json:"url"`
	EventID       string `json:"event_id"`
	EventType     string `json:"event_type"`
	Domain        string `json:"domain"`
	Attempts      int    `json:"attempts"`
	StatusCode    int    `json:"status_code"`
	Delivered     bool   `json:"delivered"`
	Error         string `json:"error"`
	NextAttemptAt string `json:"next_attempt_at"`
	CreatedAt     string `json:"created_at"`
}

// result says what the receiver answered, in plain words.
func (d deliveryRow) result() string {
	code := "no answer"
	if d.StatusCode > 0 {
		code = "HTTP " + strconv.Itoa(d.StatusCode)
	}
	if d.Delivered {
		return "delivered (" + code + ")"
	}
	return "not delivered (" + code + ")"
}

func (a *App) webhooks(ctx context.Context, args []string) error {
	sub, rest := subcommand(args, "list")
	switch sub {
	case "list":
		return a.webhooksList(ctx, rest)
	case "create":
		return a.webhooksCreate(ctx, rest)
	case "test":
		return a.webhooksTest(ctx, rest)
	case "deliveries":
		return a.webhooksDeliveries(ctx, rest)
	case "delivery":
		return a.webhooksDelivery(ctx, rest)
	}
	return errUsage
}

func (a *App) webhooksList(ctx context.Context, args []string) error {
	o := newOpts("webhooks list")
	app := o.fs.String("app", "", "")
	if _, err := o.parse(args, 0, "customdomain webhooks [list] [--app app_123] [--json]"); err != nil {
		return err
	}
	base := url.Values{"limit": {"200"}}
	if *app != "" {
		base.Set("app_id", *app)
	}
	raw, err := listPages("webhooks", base, func(q url.Values, out any) error {
		return a.call(ctx, http.MethodGet, "/v1/webhooks?"+q.Encode(), nil, out)
	})
	if err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(map[string]any{"webhooks": raw})
	}
	rows, err := decodeAll[webhookRow](raw)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Out, "No webhook endpoints yet.")
		return nil
	}
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tURL\tEVENTS\tSTATE\tAPPLICATION")
	for _, w := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", w.ID, w.URL, w.events(), w.state(), w.ApplicationID)
	}
	return tw.Flush()
}

func (a *App) webhooksCreate(ctx context.Context, args []string) error {
	const usage = "customdomain webhooks create <https_url> [--app app_123] [--events a,b] (--env-file .env.local | --show-secret) --yes [--json]"
	o := newOpts("webhooks create")
	app := o.fs.String("app", "", "")
	events := o.fs.String("events", "", "")
	envFile, show, yes := secretFlags(o.fs)
	pos, err := o.parse(args, 1, usage)
	if err != nil {
		return err
	}
	target := pos[0]
	if u, err := url.Parse(target); err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("the webhook address must be a full https address, for example https://example.com/hooks/customdomain")
	}
	if err := secretPlace(*envFile, *show, envWebhookSecret, false); err != nil {
		return err
	}
	if err := a.confirm(*yes, "This adds a webhook endpoint that will be sent your events at "+target); err != nil {
		return err
	}
	body := map[string]any{"url": target}
	if list := splitList(*events); len(list) > 0 {
		body["events"] = list
	}
	if *app != "" {
		body["application_id"] = *app
	}
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodPost, "/v1/webhooks", body, &raw); err != nil {
		return fmt.Errorf("could not add the webhook endpoint: %w", err)
	}
	var w webhookRow
	if err := json.Unmarshal(raw, &w); err != nil {
		return fmt.Errorf("unexpected answer from the API: %w", err)
	}
	if w.Secret == nil || *w.Secret == "" {
		return fmt.Errorf("the endpoint %s was added but its signing secret was not returned; rotate it in the console", w.ID)
	}
	if *o.json {
		if *show {
			return a.keepSecretJSON(raw, *envFile, envWebhookSecret, *w.Secret, false)
		}
		if err := a.printJSON(withoutField(raw, "secret")); err != nil {
			return err
		}
		return a.keepSecret(*envFile, false, envWebhookSecret, *w.Secret, false)
	}
	fmt.Fprintf(a.Out, "Added the webhook endpoint %s for %s (events: %s).\n", w.ID, w.URL, w.events())
	if err := a.keepSecret(*envFile, *show, envWebhookSecret, *w.Secret, false); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "Send it a test event: customdomain webhooks test %s --yes\n", w.ID)
	return nil
}

func (a *App) webhooksTest(ctx context.Context, args []string) error {
	o := newOpts("webhooks test")
	yes := o.fs.Bool("yes", false, "")
	pos, err := o.parse(args, 1, "customdomain webhooks test <webhook_id> --yes [--json]")
	if err != nil {
		return err
	}
	if err := a.confirm(*yes, "This sends one signed test event to the endpoint "+pos[0]); err != nil {
		return err
	}
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodPost, "/v1/webhooks/"+url.PathEscape(pos[0])+":test", nil, &raw); err != nil {
		return err
	}
	var d deliveryRow
	if err := json.Unmarshal(raw, &d); err != nil {
		return fmt.Errorf("unexpected answer from the API: %w", err)
	}
	if *o.json {
		if err := a.printJSON(raw); err != nil {
			return err
		}
	} else {
		a.rows("Test event "+d.EventType, [][2]string{{"Result", d.result()}, {"Receiver", d.URL}, {"Error", d.Error}, {"Delivery", d.ID}})
	}
	if !d.Delivered {
		return errors.New("the receiver did not accept the test event")
	}
	return nil
}

func (a *App) webhooksDeliveries(ctx context.Context, args []string) error {
	o := newOpts("webhooks deliveries")
	app := o.fs.String("app", "", "")
	endpoint := o.fs.String("webhook", "", "")
	event := o.fs.String("event", "", "")
	limit := o.fs.Int("limit", 20, "")
	if _, err := o.parse(args, 0, "customdomain webhooks deliveries [--app app_123] [--webhook wh_123] [--event connection.live] [--limit 20] [--json]"); err != nil {
		return err
	}
	if *limit < 1 || *limit > maxDeliveryLimit {
		return fmt.Errorf("--limit must be from 1 to %d", maxDeliveryLimit)
	}
	q := url.Values{"limit": {strconv.Itoa(*limit)}}
	if *app != "" {
		q.Set("app_id", *app)
	}
	if *endpoint != "" {
		q.Set("endpoint_id", *endpoint)
	}
	if *event != "" {
		q.Set("type", *event)
	}
	var raw struct {
		Deliveries []json.RawMessage `json:"deliveries"`
	}
	if err := a.call(ctx, http.MethodGet, "/v1/webhook-deliveries?"+q.Encode(), nil, &raw); err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(map[string]any{"deliveries": raw.Deliveries, "count": len(raw.Deliveries)})
	}
	rows, err := decodeAll[deliveryRow](raw.Deliveries)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Out, "No deliveries in the last 30 days.")
		return nil
	}
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TIME\tEVENT\tDOMAIN\tRESULT\tTRY\tID")
	for _, d := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\n", logTime(d.CreatedAt), d.EventType, d.Domain, d.result(), d.Attempts, d.ID)
	}
	return tw.Flush()
}

func (a *App) webhooksDelivery(ctx context.Context, args []string) error {
	o := newOpts("webhooks delivery")
	pos, err := o.parse(args, 1, "customdomain webhooks delivery <delivery_id> [--json]")
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodGet, "/v1/webhook-deliveries/"+url.PathEscape(pos[0]), nil, &raw); err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(raw)
	}
	var d struct {
		deliveryRow
		History []deliveryRow `json:"history"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return fmt.Errorf("unexpected answer from the API: %w", err)
	}
	a.rows(d.EventType+" to "+d.URL, [][2]string{{"Result", d.result()}, {"Domain", d.Domain}, {"Event", d.EventID},
		{"Error", d.Error}, {"Next try", logTime(d.NextAttemptAt)}, {"Sent", logTime(d.CreatedAt)}})
	if len(d.History) > 1 {
		tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "  TRY\tTIME\tRESULT")
		for _, h := range d.History {
			fmt.Fprintf(tw, "  %d\t%s\t%s\n", h.Attempts, logTime(h.CreatedAt), h.result())
		}
		return tw.Flush()
	}
	return nil
}

package cli

// usage.go holds `usage`: the workspace's metered domain usage and plan for one month (getUsage in
// apps/app/openapi-v1.yaml), read only. It states the numbers plainly, with no alarm words.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
)

type usageAnswer struct {
	Org               string `json:"org"`
	Period            string `json:"period"`
	Used              int    `json:"used"`
	Plan              string `json:"plan"`
	PlanName          string `json:"plan_name"`
	Quota             int    `json:"quota"`
	QuotaUsed         int    `json:"quota_used"`
	QuotaWindowMonths int    `json:"quota_window_months"`
	Remaining         *int   `json:"remaining"`
	Status            string `json:"status"`
}

func (a *App) showUsage(ctx context.Context, args []string) error {
	o := newOpts("usage")
	period := o.fs.String("period", "", "")
	if _, err := o.parse(args, 0, "customdomain usage [--period 2026-12] [--json]"); err != nil {
		return err
	}
	path := "/v1/billing/usage"
	if *period != "" {
		path += "?period=" + url.QueryEscape(*period)
	}
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(raw)
	}
	var u usageAnswer
	if err := json.Unmarshal(raw, &u); err != nil {
		return fmt.Errorf("unexpected answer from the API: %w", err)
	}
	plan := u.PlanName
	if plan == "" {
		plan = u.Plan
	}
	included := "unlimited"
	if u.Quota > 0 {
		window := "in " + u.Period
		if u.QuotaWindowMonths > 1 {
			window = "over " + strconv.Itoa(u.QuotaWindowMonths) + " months"
		}
		included = fmt.Sprintf("%d of %d %s", u.QuotaUsed, u.Quota, window)
	}
	remaining := ""
	if u.Remaining != nil {
		remaining = strconv.Itoa(*u.Remaining)
	}
	a.rows("Usage for "+u.Period, [][2]string{{"Plan", plan}, {"Connections", strconv.Itoa(u.Used)},
		{"Included", included}, {"Remaining", remaining}, {"Subscription", u.Status}})
	return nil
}

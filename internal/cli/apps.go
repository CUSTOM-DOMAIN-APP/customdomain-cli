package cli

// apps.go holds `apps list` and `apps get`: the workspace's applications, read only (listApplications and
// getApplication in apps/app/openapi-v1.yaml).

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"text/tabwriter"
)

// appRow is the part of an Application the table shows; --json prints the whole answer.
type appRow struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Environment   string `json:"environment"`
	Sandbox       bool   `json:"sandbox"`
	DefaultOrigin string `json:"default_origin"`
	CreatedAt     string `json:"created_at"`
}

// kind is how an application runs: sandbox, or its environment.
func (r appRow) kind() string {
	if r.Sandbox {
		return "sandbox"
	}
	return r.Environment
}

func (a *App) apps(ctx context.Context, args []string) error {
	sub, rest := subcommand(args, "list")
	switch sub {
	case "list":
		return a.appsList(ctx, rest)
	case "get":
		return a.appsGet(ctx, rest)
	}
	return errUsage
}

func (a *App) appsList(ctx context.Context, args []string) error {
	o := newOpts("apps list")
	if _, err := o.parse(args, 0, "customdomain apps [list] [--json]"); err != nil {
		return err
	}
	raw, err := listPages("applications", url.Values{"limit": {"200"}}, func(q url.Values, out any) error {
		return a.call(ctx, http.MethodGet, "/v1/applications?"+q.Encode(), nil, out)
	})
	if err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(map[string]any{"applications": raw, "count": len(raw)})
	}
	rows, err := decodeAll[appRow](raw)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Out, "No applications yet.")
		return nil
	}
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tKIND\tCREATED")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.ID, r.Name, r.kind(), logTime(r.CreatedAt))
	}
	return tw.Flush()
}

func (a *App) appsGet(ctx context.Context, args []string) error {
	o := newOpts("apps get")
	pos, err := o.parse(args, 1, "customdomain apps get <app_id> [--json]")
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := a.call(ctx, http.MethodGet, "/v1/applications/"+url.PathEscape(pos[0]), nil, &raw); err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(raw)
	}
	var r appRow
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("unexpected answer from the API: %w", err)
	}
	a.rows(r.Name, [][2]string{{"ID", r.ID}, {"Kind", r.kind()}, {"Origin", r.DefaultOrigin}, {"Created", logTime(r.CreatedAt)}})
	return nil
}

// rows prints a title and label: value lines, skipping empty values.
func (a *App) rows(title string, rows [][2]string) {
	fmt.Fprintln(a.Out, title)
	for _, r := range rows {
		if r[1] != "" {
			fmt.Fprintf(a.Out, "  %-13s%s\n", r[0]+":", r[1])
		}
	}
}

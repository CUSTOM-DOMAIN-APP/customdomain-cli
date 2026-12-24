package cli

// keys.go holds `keys list|create|rotate|revoke` for an application's API keys (listApiKeys, createApiKey and
// revokeApiKey in apps/app/openapi-v1.yaml). Listing only reads; the others change the workspace and need --yes. A
// new key's secret goes to --env-file or, only with --show-secret, to the screen; --json leaves it out otherwise.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"
)

// keyRow is an ApiKey; the secret is never part of it.
type keyRow struct {
	ID            string   `json:"id"`
	ApplicationID string   `json:"application_id"`
	Name          string   `json:"name"`
	Prefix        string   `json:"prefix"`
	Environment   string   `json:"environment"`
	Scopes        []string `json:"scopes"`
	IsDefault     bool     `json:"is_default"`
	Scope         string   `json:"scope"`
	LastUsedAt    string   `json:"last_used_at"`
	CreatedAt     string   `json:"created_at"`
	RevokedAt     string   `json:"revoked_at"`
	ExpiresAt     string   `json:"expires_at"`
}

// state is active, revoked or expired.
func (k keyRow) state(now time.Time) string {
	if k.RevokedAt != "" {
		return "revoked"
	}
	if t, err := time.Parse(time.RFC3339Nano, k.ExpiresAt); err == nil && !now.Before(t) {
		return "expired"
	}
	return "active"
}

// reservedKeyNames are name prefixes the API keeps for keys it makes itself.
var reservedKeyNames = []string{"member:", "agent:", "builds:"}

// keyBody is what createApiKey takes.
type keyBody struct {
	Name        string   `json:"name,omitempty"`
	Environment string   `json:"environment,omitempty"`
	Scopes      []string `json:"scopes,omitempty"`
	ExpiresAt   string   `json:"expires_at,omitempty"`
	Scope       string   `json:"scope,omitempty"`
}

// createdKey is createApiKey's answer: the key's id and prefix, and its secret once.
type createdKey struct {
	ID          string   `json:"id"`
	Prefix      string   `json:"prefix"`
	Key         string   `json:"key"`
	Name        string   `json:"name"`
	ExpiresAt   string   `json:"expires_at"`
	Scopes      []string `json:"scopes"`
	Scope       string   `json:"scope"`
	Environment string   `json:"environment"`
}

// sameKeySettings names what differs between an old key and the key made to replace it: its name, end date, scopes
// (no scopes means the whole role), scope or environment. It returns nothing when the new key stands in for the old.
func sameKeySettings(old *keyRow, key createdKey) string {
	var diff []string
	if key.Name != old.Name {
		diff = append(diff, fmt.Sprintf("name %q instead of %q", key.Name, old.Name))
	}
	if !sameInstant(key.ExpiresAt, old.ExpiresAt) {
		diff = append(diff, fmt.Sprintf("end date %s instead of %s", orNone(key.ExpiresAt), orNone(old.ExpiresAt)))
	}
	if !sameSet(key.Scopes, old.Scopes) {
		diff = append(diff, fmt.Sprintf("scopes [%s] instead of [%s]", strings.Join(key.Scopes, ", "), strings.Join(old.Scopes, ", ")))
	}
	if key.Scope != old.Scope {
		diff = append(diff, fmt.Sprintf("scope %q instead of %q", key.Scope, old.Scope))
	}
	if key.Environment != old.Environment {
		diff = append(diff, fmt.Sprintf("environment %q instead of %q", key.Environment, old.Environment))
	}
	return strings.Join(diff, "; ")
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// sameInstant reports whether two timestamps are the same moment; two empty ones are the same (no end date).
func sameInstant(a, b string) bool {
	if a == b {
		return true
	}
	ta, errA := time.Parse(time.RFC3339Nano, a)
	tb, errB := time.Parse(time.RFC3339Nano, b)
	return errA == nil && errB == nil && ta.Equal(tb)
}

// sameSet reports whether two lists hold the same items, in any order.
func sameSet(a, b []string) bool {
	m := map[string]int{}
	for _, s := range a {
		m[s]++
	}
	for _, s := range b {
		m[s]--
	}
	for _, n := range m {
		if n != 0 {
			return false
		}
	}
	return true
}

func (a *App) keys(ctx context.Context, args []string) error {
	sub, rest := subcommand(args, "list")
	switch sub {
	case "list":
		return a.keysList(ctx, rest)
	case "create":
		return a.keysCreate(ctx, rest)
	case "rotate":
		return a.keysRotate(ctx, rest)
	case "revoke":
		return a.keysRevoke(ctx, rest)
	}
	return errUsage
}

// listKeys reads every page of an application's keys.
func (a *App) listKeys(ctx context.Context, appID string) ([]json.RawMessage, error) {
	return listPages("keys", url.Values{"limit": {"1000"}}, func(q url.Values, out any) error {
		return a.call(ctx, http.MethodGet, "/v1/applications/"+url.PathEscape(appID)+"/keys?"+q.Encode(), nil, out)
	})
}

func (a *App) keysList(ctx context.Context, args []string) error {
	o := newOpts("keys list")
	app := o.fs.String("app", "", "")
	if _, err := o.parse(args, 0, "customdomain keys [list] [--app app_123] [--json]"); err != nil {
		return err
	}
	appID, err := a.resolveApp(ctx, *app)
	if err != nil {
		return err
	}
	raw, err := a.listKeys(ctx, appID)
	if err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(map[string]any{"application_id": appID, "keys": raw})
	}
	rows, err := decodeAll[keyRow](raw)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		fmt.Fprintf(a.Out, "No API keys for %s yet.\n", appID)
		return nil
	}
	now := a.now()
	tw := tabwriter.NewWriter(a.Out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tPREFIX\tENVIRONMENT\tSTATE\tLAST USED")
	for _, k := range rows {
		used := logTime(k.LastUsedAt)
		if used == "" {
			used = "never"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", k.ID, k.Name, k.Prefix, k.Environment, k.state(now), used)
	}
	return tw.Flush()
}

// now is the App's clock, or the real one.
func (a *App) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

// secretFlags adds --env-file, --show-secret and --yes to a write command.
func secretFlags(fs *flag.FlagSet) (envFile *string, show, yes *bool) {
	return fs.String("env-file", "", ""), fs.Bool("show-secret", false, ""), fs.Bool("yes", false, "")
}

// createKey sends createApiKey and checks the secret came back.
func (a *App) createKey(ctx context.Context, appID string, body keyBody) (json.RawMessage, createdKey, error) {
	var raw json.RawMessage
	var key createdKey
	if err := a.call(ctx, http.MethodPost, "/v1/applications/"+url.PathEscape(appID)+"/keys", body, &raw); err != nil {
		return nil, key, fmt.Errorf("could not create a key: %w", err)
	}
	if err := json.Unmarshal(raw, &key); err != nil {
		return nil, key, fmt.Errorf("unexpected answer from the API: %w", err)
	}
	if key.Key == "" {
		return nil, key, fmt.Errorf("the key %s was created but its secret was not returned; revoke it with `customdomain keys revoke %s --yes` and create another", key.ID, key.ID)
	}
	return raw, key, nil
}

func (a *App) keysCreate(ctx context.Context, args []string) error {
	const usage = "customdomain keys create [--app app_123] [--name n] [--environment production] [--scope application|workspace] [--scopes a,b] [--expires 2027-01-31T00:00:00Z] (--env-file .env.local | --show-secret) --yes [--json]"
	o := newOpts("keys create")
	app := o.fs.String("app", "", "")
	name := o.fs.String("name", "", "")
	environment := o.fs.String("environment", "", "")
	scope := o.fs.String("scope", "", "")
	scopes := o.fs.String("scopes", "", "")
	expires := o.fs.String("expires", "", "")
	envFile, show, yes := secretFlags(o.fs)
	if _, err := o.parse(args, 0, usage); err != nil {
		return err
	}
	if err := secretPlace(*envFile, *show, envKey, false); err != nil {
		return err
	}
	appID, err := a.resolveApp(ctx, *app)
	if err != nil {
		return err
	}
	if err := a.confirm(*yes, "This creates an API key for "+appID); err != nil {
		return err
	}
	raw, key, err := a.createKey(ctx, appID, keyBody{Name: *name, Environment: *environment, Scope: *scope, Scopes: splitList(*scopes), ExpiresAt: *expires})
	if err != nil {
		return err
	}
	if *o.json {
		if !*show {
			if err := a.printJSON(withoutField(raw, "key")); err != nil {
				return err
			}
			if err := a.keepSecret(*envFile, false, envKey, key.Key, false); err != nil {
				return keyNotKept(key.ID, err)
			}
			return nil
		}
		if err := a.keepSecretJSON(raw, *envFile, envKey, key.Key, false); err != nil {
			return keyNotKept(key.ID, err)
		}
		return nil
	}
	fmt.Fprintf(a.Out, "Created the API key %s (%s...) for %s.\n", key.ID, key.Prefix, appID)
	if err := a.keepSecret(*envFile, *show, envKey, key.Key, false); err != nil {
		return keyNotKept(key.ID, err)
	}
	return nil
}

// keyNotKept explains a key that was created but whose secret could not be saved: it exists, nobody holds its secret,
// and it should be revoked.
func keyNotKept(id string, err error) error {
	return fmt.Errorf("the API key %s was created but its secret could not be saved (%v); revoke it with `customdomain keys revoke %s --yes` and create another", id, err, id)
}

// keepSecretJSON prints the whole answer, secret included (--json with --show-secret), and saves the env file too.
func (a *App) keepSecretJSON(raw json.RawMessage, envFile, variable, secret string, replace bool) error {
	if err := a.printJSON(raw); err != nil {
		return err
	}
	return a.keepSecret(envFile, false, variable, secret, replace)
}

func (a *App) keysRotate(ctx context.Context, args []string) error {
	const usage = "customdomain keys rotate <key_id> [--app app_123] [--keep-old] (--env-file .env.local | --show-secret) --yes [--json]"
	o := newOpts("keys rotate")
	app := o.fs.String("app", "", "")
	keepOld := o.fs.Bool("keep-old", false, "")
	envFile, show, yes := secretFlags(o.fs)
	pos, err := o.parse(args, 1, usage)
	if err != nil {
		return err
	}
	oldID := pos[0]
	// Rotate replaces the API key in CUSTOMDOMAIN_API_KEY with a copy of an old key's settings. A terminal sign in has
	// no such key, and a copy would not carry the authority of the key it replaces, so refuse before anything is sent.
	if a.APIKey == "" {
		return fmt.Errorf("keys rotate works only with an API key in CUSTOMDOMAIN_API_KEY, not with a terminal sign in; create a new key with `customdomain keys create`, or set CUSTOMDOMAIN_API_KEY to an API key and run rotate again")
	}
	if err := secretPlace(*envFile, *show, envKey, true); err != nil {
		return err
	}
	appID, err := a.resolveApp(ctx, *app)
	if err != nil {
		return err
	}
	raw, err := a.listKeys(ctx, appID)
	if err != nil {
		return err
	}
	all, err := decodeAll[keyRow](raw)
	if err != nil {
		return err
	}
	var old *keyRow
	for i := range all {
		if all[i].ID == oldID {
			old = &all[i]
		}
	}
	if old == nil {
		return fmt.Errorf("no API key %s on %s; `customdomain keys --app %s` lists them", oldID, appID, appID)
	}
	if old.RevokedAt != "" {
		return fmt.Errorf("the API key %s is already revoked; create a new one with `customdomain keys create`", oldID)
	}
	if t, err := time.Parse(time.RFC3339Nano, old.ExpiresAt); err == nil && !a.now().Before(t) {
		return fmt.Errorf("the API key %s has expired; create a new one with `customdomain keys create`", oldID)
	}
	if old.IsDefault {
		return fmt.Errorf("the API key %s is the workspace default key, which cannot be replaced from here; rotate it in the console", oldID)
	}
	// The API gives these names to keys it makes for an agent, a member or a build, and it reads the role of such a key
	// from its name. A new key cannot copy the name, so it would come back with the calling key's authority.
	for _, p := range reservedKeyNames {
		if strings.HasPrefix(old.Name, p) {
			return fmt.Errorf("the API key %s is a reserved key (its name starts with %q), and a new key cannot take over its role; create a new one with `customdomain keys create` and revoke %s with `customdomain keys revoke %s --yes`", oldID, p, oldID, oldID)
		}
	}
	what := "This creates a new API key with the settings of " + oldID + " and then revokes " + oldID
	if *keepOld {
		what = "This creates a new API key with the settings of " + oldID + " and keeps " + oldID
	}
	if err := a.confirm(*yes, what); err != nil {
		return err
	}
	body := keyBody{Name: old.Name, Environment: old.Environment, Scopes: old.Scopes, Scope: old.Scope}
	// A key that stops working on a date keeps that date, so rotating never makes a key last longer.
	if t, err := time.Parse(time.RFC3339Nano, old.ExpiresAt); err == nil && t.After(a.now()) {
		body.ExpiresAt = old.ExpiresAt
	}
	created, key, err := a.createKey(ctx, appID, body)
	if err != nil {
		return err
	}
	// The new key must come back with the old key's name, end date, scopes, scope and environment. Otherwise it was made
	// for another purpose or took the calling key's own authority or end date, so it cannot stand in for the old key:
	// save nothing and revoke nothing.
	if diff := sameKeySettings(old, key); diff != "" {
		return fmt.Errorf("the new key %s came back with %s, so it does not replace %s; its secret was not saved and %s was not revoked, so %s still works. Revoke %s with `customdomain keys revoke %s --yes`, then create the key you need with `customdomain keys create`", key.ID, diff, oldID, oldID, oldID, key.ID, key.ID)
	}
	if *o.json && *show {
		err = a.keepSecretJSON(created, *envFile, envKey, key.Key, true)
	} else if *o.json {
		if err = a.printJSON(withoutField(created, "key")); err == nil {
			err = a.keepSecret(*envFile, false, envKey, key.Key, true)
		}
	} else {
		fmt.Fprintf(a.Out, "Created the API key %s (%s...) for %s.\n", key.ID, key.Prefix, appID)
		err = a.keepSecret(*envFile, *show, envKey, key.Key, true)
	}
	if err != nil {
		return fmt.Errorf("the new key %s was created but its secret could not be kept (%v); %s still works. Revoke %s with `customdomain keys revoke %s --yes`", key.ID, err, oldID, key.ID, key.ID)
	}
	if *keepOld {
		fmt.Fprintf(a.Err, "Kept %s. Revoke it when nothing uses it: customdomain keys revoke %s --yes\n", oldID, oldID)
		return nil
	}
	if err := a.revokeKey(ctx, appID, oldID); err != nil {
		return fmt.Errorf("the new key %s is ready, but %s could not be revoked: %w", key.ID, oldID, err)
	}
	fmt.Fprintf(a.Err, "Revoked %s.\n", oldID)
	return nil
}

func (a *App) revokeKey(ctx context.Context, appID, keyID string) error {
	return a.call(ctx, http.MethodDelete, "/v1/applications/"+url.PathEscape(appID)+"/keys/"+url.PathEscape(keyID), nil, nil)
}

// revokeKeyWithCode revokes a key, sending the emailed confirmation code as X-Confirm-Code when there is one. On a
// terminal sign in the API may answer the first call with 400 confirm_code_required: it changes nothing and emails a
// code to the person who approved the sign in. Say how to give that code instead of leaving the bare refusal.
func (a *App) revokeKeyWithCode(ctx context.Context, appID, keyID, code string) error {
	var header []string
	if code != "" {
		header = []string{"X-Confirm-Code", code}
	}
	err := a.call(ctx, http.MethodDelete, "/v1/applications/"+url.PathEscape(appID)+"/keys/"+url.PathEscape(keyID), nil, nil, header...)
	var ae *apiError
	if errors.As(err, &ae) && ae.Code == "confirm_code_required" {
		return fmt.Errorf("revoking %s needs a code that was emailed to the person who approved this sign in; nothing was changed. Run the same command again with --confirm-code CODE (a code works once and expires after a few minutes)", keyID)
	}
	return err
}

func (a *App) keysRevoke(ctx context.Context, args []string) error {
	o := newOpts("keys revoke")
	app := o.fs.String("app", "", "")
	yes := o.fs.Bool("yes", false, "")
	confirmCode := o.fs.String("confirm-code", "", "")
	pos, err := o.parse(args, 1, "customdomain keys revoke <key_id> [--app app_123] --yes [--confirm-code CODE] [--json]")
	if err != nil {
		return err
	}
	appID, err := a.resolveApp(ctx, *app)
	if err != nil {
		return err
	}
	if err := a.confirm(*yes, "This revokes the API key "+pos[0]+"; anything that uses it stops working"); err != nil {
		return err
	}
	if err := a.revokeKeyWithCode(ctx, appID, pos[0], strings.TrimSpace(*confirmCode)); err != nil {
		return err
	}
	if *o.json {
		return a.printJSON(map[string]any{"id": pos[0], "application_id": appID, "revoked": true})
	}
	fmt.Fprintf(a.Out, "Revoked the API key %s.\n", pos[0])
	return nil
}

// splitList splits a comma separated option, dropping empty items.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

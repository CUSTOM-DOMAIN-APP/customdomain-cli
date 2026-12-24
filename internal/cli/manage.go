package cli

// manage.go holds what the account commands (`apps`, `keys`, `webhooks`, `usage`) share: options that may follow
// the arguments, `--json` output of the API's own answer, the confirm every write needs (--yes, or a typed yes in a
// terminal), paged lists, and where a new secret goes: an env file or, only when asked, the screen. A secret is never
// printed unless --show-secret is given.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
)

// errUsage asks Run to print the help and exit 2 (an unknown subcommand).
var errUsage = errors.New("usage")

// maxListPages bounds a cursor loop, so a server that keeps answering with a cursor cannot hold the CLI forever.
const maxListPages = 1000

// opts is one command's options; each command adds the ones it takes to fs.
type opts struct {
	fs   *flag.FlagSet
	json *bool
}

func newOpts(name string) *opts {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return &opts{fs: fs, json: fs.Bool("json", false, "")}
}

// parse reads the options wherever they sit on the line and returns the arguments in order; want is how many
// arguments the command takes.
func (o *opts) parse(args []string, want int, usage string) ([]string, error) {
	var pos []string
	rest := args
	for {
		if err := o.fs.Parse(rest); err != nil {
			return nil, fmt.Errorf("%v (usage: %s)", err, usage)
		}
		if o.fs.NArg() == 0 {
			break
		}
		pos = append(pos, o.fs.Arg(0))
		rest = o.fs.Args()[1:]
	}
	if len(pos) != want {
		return nil, errors.New("usage: " + usage)
	}
	return pos, nil
}

// subcommand splits off the first argument when it is a word, else returns def (`keys --app x` is `keys list --app x`).
func subcommand(args []string, def string) (string, []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return def, args
}

// printJSON writes v as indented JSON.
func (a *App) printJSON(v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(a.Out, string(b))
	return err
}

// confirm lets a write go ahead: --yes, or "yes" typed in a terminal. Without either nothing is sent.
func (a *App) confirm(yes bool, what string) error {
	if yes {
		return nil
	}
	if a.In != nil {
		fmt.Fprintf(a.Err, "%s. Type yes to go ahead: ", what)
		line, _ := bufio.NewReader(a.In).ReadString('\n')
		if strings.EqualFold(strings.TrimSpace(line), "yes") {
			return nil
		}
		return errors.New("nothing was changed")
	}
	return fmt.Errorf("%s: nothing was changed; add --yes to go ahead", what)
}

// listPages reads every page of a list: get fetches one page with the query it is given, key names the array in the
// answer, and the API's next_cursor is followed until it is absent.
func listPages(key string, base url.Values, get func(q url.Values, out any) error) ([]json.RawMessage, error) {
	var all []json.RawMessage
	cursor := ""
	for page := 0; page < maxListPages; page++ {
		q := url.Values{}
		for k, v := range base {
			q[k] = v
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var body map[string]json.RawMessage
		if err := get(q, &body); err != nil {
			return nil, err
		}
		if raw := body[key]; len(raw) > 0 && string(raw) != "null" {
			var items []json.RawMessage
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, fmt.Errorf("unexpected answer from the API: %w", err)
			}
			all = append(all, items...)
		}
		var next string
		if raw := body["next_cursor"]; len(raw) > 0 {
			_ = json.Unmarshal(raw, &next)
		}
		if next == "" || next == cursor {
			return all, nil
		}
		cursor = next
	}
	return nil, errors.New("the list is too long to read here; narrow it in the console")
}

// decodeAll decodes each raw item into T.
func decodeAll[T any](raw []json.RawMessage) ([]T, error) {
	out := make([]T, 0, len(raw))
	for _, r := range raw {
		var v T
		if err := json.Unmarshal(r, &v); err != nil {
			return nil, fmt.Errorf("unexpected answer from the API: %w", err)
		}
		out = append(out, v)
	}
	return out, nil
}

// withoutField returns a JSON object without one field (a secret the person did not ask to see).
func withoutField(raw json.RawMessage, field string) any {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw
	}
	delete(m, field)
	return m
}

// resolveApp is the application a command acts on: --app when given, else the workspace's only application.
func (a *App) resolveApp(ctx context.Context, id string) (string, error) {
	if id != "" {
		return id, nil
	}
	var list struct {
		Applications []struct {
			ID string `json:"id"`
		} `json:"applications"`
	}
	if err := a.call(ctx, http.MethodGet, "/v1/applications", nil, &list); err != nil {
		return "", fmt.Errorf("could not list your applications: %w", err)
	}
	switch len(list.Applications) {
	case 0:
		return "", errors.New("this workspace has no application yet; create one in the console")
	case 1:
		return list.Applications[0].ID, nil
	}
	return "", fmt.Errorf("this workspace has %d applications; add --app <id> (`customdomain apps` lists them)", len(list.Applications))
}

// secretPlace checks, before anything is created, that the person said where a new secret goes, and that the env file
// does not already hold the variable unless it is to be replaced.
func secretPlace(envFile string, show bool, variable string, replace bool) error {
	if envFile == "" && !show {
		return errors.New("say where the new secret goes: --env-file .env.local saves it there, --show-secret prints it once; nothing was changed")
	}
	if envFile == "" || replace {
		return nil
	}
	existing, err := readEnvFile(envFile)
	if err != nil {
		return err
	}
	if existing[variable] != "" {
		return fmt.Errorf("%s is already set in %s; nothing was changed (pick another --env-file or use --show-secret)", variable, envFile)
	}
	return nil
}

// keepSecret puts a new secret where the person asked: into envFile as variable (replacing its line when replace is
// set), and on the screen when show is set.
func (a *App) keepSecret(envFile string, show bool, variable, secret string, replace bool) error {
	if envFile != "" {
		if err := setEnv(envFile, variable, secret, replace); err != nil {
			return err
		}
		fmt.Fprintf(a.Err, "Wrote %s to %s.\n", variable, envFile)
		if added, err := ignoreInGit(envFile); err != nil {
			fmt.Fprintf(a.Err, "warning: could not add %s to .gitignore: %v\n", envFile, err)
		} else if added {
			fmt.Fprintf(a.Err, "Added %s to .gitignore.\n", envFile)
		}
	}
	if show {
		fmt.Fprintf(a.Out, "Secret (shown once, store it now): %s\n", secret)
	}
	return nil
}

// setEnv sets variable=value in an env file, replacing the line that holds it (only when replace is set) or adding
// one, and leaves the file readable by this user only.
func setEnv(path, variable, value string, replace bool) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var lines []string
	if len(b) > 0 {
		lines = strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	}
	found := false
	for i, l := range lines {
		k, _, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(l), "export "), "=")
		if ok && strings.TrimSpace(k) == variable {
			if !replace {
				return fmt.Errorf("%s is already set in %s", variable, path)
			}
			lines[i] = variable + "=" + value
			found = true
		}
	}
	if !found {
		lines = append(lines, variable+"="+value)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

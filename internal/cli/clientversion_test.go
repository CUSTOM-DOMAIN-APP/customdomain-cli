package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

// A server that has set a minimum client version answers 426 client_update_required; the CLI says plainly to update.
func TestUpdateRequiredSaysPleaseUpdate(t *testing.T) {
	var e apiError
	body := `{"code":"client_update_required","title":"Please update.","details":"Please update the CustomDomain™ CLI to 1.4.0 or newer."}`
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatal(err)
	}
	e.Status = 426
	if got := e.Error(); !strings.Contains(got, "Please update the CustomDomain™ CLI to 1.4.0") {
		t.Fatalf("message = %q", got)
	}
	bare := apiError{Status: 426, Code: "client_update_required"}
	if got := bare.Error(); !strings.Contains(strings.ToLower(got), "please update") {
		t.Fatalf("a body with no details still says to update, got %q", got)
	}
}

func TestUserAgentNamesTheCLIVersion(t *testing.T) {
	old := Version
	t.Cleanup(func() { Version = old })
	Version = "1.4.2"
	if got := userAgent(); got != "customdomain-cli/1.4.2" {
		t.Fatalf("userAgent = %q", got)
	}
}

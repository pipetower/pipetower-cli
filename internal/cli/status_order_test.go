package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/pipetower/pipetower-cli/internal/api"
)

func TestStatusShowsTheConnectionBeforeTheAccount(t *testing.T) {
	text := ansi.Strip(renderStatus(statusReport{Instance: "https://app", User: "Jamil", Teams: []string{"AT"}, Gateway: "connected"}))

	last := -1
	for _, label := range []string{"API", "Gateway", "User", "Teams", "Limited to", "URL from", "Token from"} {
		at := strings.Index(text, " "+label+" ")
		if at <= last {
			t.Fatalf("%s is out of order:\n%s", label, text)
		}
		last = at
	}
}

func TestStatusTellsWhatTheTokenMayDo(t *testing.T) {
	expires := time.Date(2026, 12, 28, 23, 59, 0, 0, time.Local)
	limited := ansi.Strip(strings.Join(tokenLines(&api.TokenScope{
		Access: api.AccessRun, Teams: &[]api.Reference{{Name: "Ops"}},
		Runables: []api.Reference{{Name: "Deploy app"}}, Servers: []api.Reference{{Name: "staging"}}, ExpiresAt: &expires,
	}), "\n"))
	read := ansi.Strip(strings.Join(tokenLines(&api.TokenScope{
		Access: api.AccessRead, Terminal: &api.TokenTerminal{Servers: []api.Reference{{Name: "web-1"}}},
	}), "\n"))

	for _, want := range []string{"Run · teams Ops", "Deploy app on staging", "Terminal", "not allowed", "28 Dec 2026 23:59"} {
		if !strings.Contains(limited, want) {
			t.Errorf("%q missing in:\n%s", want, limited)
		}
	}
	if !strings.Contains(read, "Read · all teams") || strings.Contains(read, "Runs") || !strings.Contains(read, "allowed on web-1") || !strings.Contains(read, "never") {
		t.Errorf("read token:\n%s", read)
	}
}

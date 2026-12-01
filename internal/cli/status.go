package cli

import (
	"context"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pipetower/pipetower-cli/internal/api"
	"github.com/pipetower/pipetower-cli/internal/ui"
)

// statusReport is what pt status checks.
type statusReport struct {
	Environment string   `json:"environment,omitempty"`
	Instance    string   `json:"instance"`
	URLSource   string   `json:"url_source"`
	TokenSource string   `json:"token_source"`
	User        string   `json:"user"`
	Email       string   `json:"email"`
	Teams       []string `json:"teams"`
	Team        string   `json:"team,omitempty"`
	TeamSource  string   `json:"team_source,omitempty"`
	Gateway     string   `json:"gateway"`
	GatewayMS   int64    `json:"gateway_ms"`
	GatewayErr  string   `json:"gateway_error,omitempty"`
	// Token is what the API token may do, nil if the instance doesn't say.
	Token *api.TokenScope `json:"token,omitempty"`
}

// newStatusCommand checks configuration, authentication and the gateway.
func newStatusCommand(a *App) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Check the configuration, the API token and the real-time gateway",
		Args:  args(),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, err := a.Config(); err != nil {
				return err
			}
			report, err := ui.Spin(a.IO, "Checking…", func() (statusReport, error) { return checkStatus(cmd.Context(), a) })
			if err != nil {
				return err
			}
			if a.Structured() {
				return a.PrintValue(report)
			}
			a.IO.Println(renderStatus(report))
			return nil
		},
	}
}

// checkStatus loads the configuration and checks the API and the gateway.
func checkStatus(ctx context.Context, a *App) (statusReport, error) {
	cfg, err := a.Config()
	if err != nil {
		return statusReport{}, err
	}
	client, err := a.Client()
	if err != nil {
		return statusReport{}, err
	}

	account, err := client.Account(ctx)
	if err != nil {
		return statusReport{}, err
	}
	teams, err := api.ListAll[api.Team](ctx, client, api.Teams, api.ListOptions{}, 100)
	if err != nil {
		return statusReport{}, err
	}
	token, err := client.TokenScope(ctx)
	if err != nil {
		return statusReport{}, err
	}

	report := statusReport{
		Environment: cfg.Environment,
		Instance:    cfg.URL, URLSource: cfg.URLSource.String(), TokenSource: cfg.TokenSource.String(),
		User: account.Name, Email: account.Email, Teams: teamNames(teams), Token: token,
	}
	if teamID, err := a.TeamID(ctx); err != nil {
		return statusReport{}, err
	} else if teamID != "" {
		_, source, _ := a.teamSetting()
		report.Team, report.TeamSource = a.team.Name, ui.Or(source.String(), "--team")
	}
	checkGateway(ctx, a, &report)
	return report, nil
}

// checkGateway connects to the gateway and measures the time until it is ready.
func checkGateway(ctx context.Context, a *App, report *statusReport) {
	started := time.Now()
	client, err := a.Connector()(ctx)
	if err != nil {
		report.Gateway, report.GatewayErr = "unreachable", ui.ProblemOf(err).Title+": "+ui.ProblemOf(err).Detail
		return
	}
	defer client.Close()

	report.Gateway, report.GatewayMS = "connected", time.Since(started).Milliseconds()
	report.Gateway += " · " + ui.Plural(len(client.Ready().Sessions), "live terminal session")
}

// renderStatus renders the report as aligned key-value lines.
func renderStatus(r statusReport) string {
	gatewayText := ui.Success.Render("● ") + r.Gateway + ui.Faint.Render(" · "+ui.Duration(time.Duration(r.GatewayMS)*time.Millisecond))
	if r.GatewayErr != "" {
		gatewayText = ui.Danger.Render("✗ "+r.Gateway) + "\n" + strings.Repeat(" ", 15) + ui.Muted.Render(r.GatewayErr)
	}

	lines := []string{
		"",
		" " + ui.Title.Render("Pipetower") + "  " + ui.Muted.Render(r.Instance),
		"",
		line("API", ui.Success.Render("● ")+"authenticated"),
		line("Gateway", gatewayText),
		environmentLine(r),
		line("User", ui.Bold.Render(r.User)+ui.Muted.Render("  "+r.Email)),
		line("Teams", strings.Join(r.Teams, ", ")),
		teamLine(r),
		"",
		line("URL from", ui.Muted.Render(r.URLSource)),
		line("Token from", ui.Muted.Render(r.TokenSource)),
	}
	lines = append(lines, tokenLines(r.Token)...)
	return strings.Join(lines, "\n") + "\n"
}

// tokenLines tell what the API token may do: its access and teams, the limits of its runs, its terminals, whether it is elevated and its expiry.
func tokenLines(t *api.TokenScope) []string {
	if t == nil {
		return nil
	}
	teams := "all teams"
	if t.Teams != nil {
		teams = "teams " + referenceNames(*t.Teams)
	}
	lines := []string{"", line("Access", ui.Bold.Render(accessLabel(t.Access))+ui.Muted.Render(" · "+teams))}
	if t.Access != api.AccessRead {
		runs, on := ui.Or(referenceNames(t.Runables), "any action or workflow"), ui.Or(referenceNames(t.Servers), "any server")
		lines = append(lines, line("Runs", runs+ui.Muted.Render(" on "+on)))
	}
	terminal := ui.Muted.Render("not allowed")
	if t.Terminal != nil {
		terminal = "allowed" + ui.Muted.Render(" on "+ui.Or(referenceNames(t.Terminal.Servers), "any server"))
	}
	lines = append(lines, line("Terminal", terminal))
	mode := "restricted" + ui.Muted.Render(" · ask for more with pt elevate")
	if t.ElevatedUntil != nil {
		mode = ui.Bold.Render("elevated") + ui.Muted.Render(" until "+t.ElevatedUntil.Local().Format("15:04"))
	}
	lines = append(lines, line("Mode", mode))
	expires := ui.Muted.Render("never")
	if t.ExpiresAt != nil {
		expires = t.ExpiresAt.Local().Format("2 Jan 2006 15:04")
	}
	return append(lines, line("Expires", expires))
}

// accessLabel names a token access as the web app does.
func accessLabel(access string) string {
	switch access {
	case api.AccessRead:
		return "Read"
	case api.AccessRun:
		return "Run"
	}
	return "Full access"
}

// referenceNames joins the names of references.
func referenceNames(references []api.Reference) string {
	names := make([]string, len(references))
	for i, r := range references {
		names[i] = r.Name
	}
	return strings.Join(names, ", ")
}

// environmentLine names the active environment, or that URL and token come from the process environment.
func environmentLine(r statusReport) string {
	if r.Environment == "" {
		return line("Environment", ui.Muted.Render("none, URL and token from the process environment"))
	}
	return line("Environment", ui.Bold.Render(r.Environment)+ui.Muted.Render("  pt env use <environment> to switch"))
}

// teamLine tells which team limits the resources, and where it was set.
func teamLine(r statusReport) string {
	if r.Team == "" {
		return line("Limited to", ui.Muted.Render("no team, resources of all your teams"))
	}
	return line("Limited to", ui.Bold.Render(r.Team)+ui.Muted.Render("  set in "+r.TeamSource+" · pt team use --all to lift it"))
}

// line renders a labeled status line.
func line(label, value string) string {
	return " " + ui.Label.Render(label) + value
}

// teamNames returns the names of teams.
func teamNames(teams []api.Team) []string {
	names := make([]string, len(teams))
	for i, team := range teams {
		names[i] = team.Name
	}
	return names
}

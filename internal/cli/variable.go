package cli

import (
	"context"
	"encoding/json"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pipetower/pipetower-cli/internal/api"
	"github.com/pipetower/pipetower-cli/internal/prompt"
	"github.com/pipetower/pipetower-cli/internal/ui"
)

// stdinValue is the value argument which reads the value from stdin.
const stdinValue = "-"

// variableOwner is the account, team or server whose variables a command reads or changes.
type variableOwner struct {
	// path is the endpoint of its variables.
	path string
	// label names it in messages, like "server web-01".
	label string
}

// variablePlace are the flags which name the place of the variables. The team is the global --team.
type variablePlace struct {
	account bool
	server  string
}

// count is the number of places given, with the team of the global --team flag.
func (p variablePlace) count(team string) int {
	count := 0
	for _, given := range []bool{p.account, p.server != "", team != ""} {
		if given {
			count++
		}
	}
	return count
}

// newVariableCommand groups the variable commands.
func newVariableCommand(a *App) *cobra.Command {
	cmd := &cobra.Command{Use: "variable", Short: "List, set and delete the variables of your account, a team or a server"}
	cmd.AddCommand(newVariableListCommand(a), newVariableSetCommand(a), newVariableDeleteCommand(a))
	return cmd
}

// newVariableListCommand lists the variables of the account, a team or a server, secrets stay hidden.
func newVariableListCommand(a *App) *cobra.Command {
	var page pageOptions
	var place variablePlace
	var search string
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the variables of all places, or of your account, a team or a server",
		Long: "List the variables of all places with the place each is defined on: your account, your teams\n" +
			"and their servers, only the team which limits the resources and its servers if one does.\n" +
			"--account, --team or --server lists the variables of that place only.",
		Example: "  pt variable list\n  pt variable list --search DB_\n  pt variable list --account\n  pt variable list --server prod\n  pt variable list --team Ops",
		Args:    args(),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if place.count(a.flags.team) == 0 {
				return showList(cmd.Context(), a, allVariablesListing(searchOptions(page, search)))
			}
			owner, err := chooseVariableOwner(cmd.Context(), a, place)
			if err != nil {
				return err
			}
			return showList(cmd.Context(), a, variableListing(owner, searchOptions(page, search)))
		},
	}
	addPageFlags(cmd, &page)
	addVariablePlaceFlags(cmd, &place)
	addSearchFlag(cmd, &search, "variables")
	return cmd
}

// newVariableSetCommand creates a variable or replaces its value.
func newVariableSetCommand(a *App) *cobra.Command {
	var place variablePlace
	var secret bool
	cmd := &cobra.Command{
		Use:   "set <name> [value]",
		Short: "Create or update a variable of your account, or of a server or team",
		Long: "Create a variable or replace its value, on your account (--account), a team (--team) or a\n" +
			"server (--server). Without one of them it is asked where, in a terminal. The value " + stdinValue + " reads\n" +
			"it from stdin, left out it is asked for in a terminal, hidden for a secret. --secret stores the\n" +
			"value encrypted and never shows it again. Left out, an existing variable stays what it is,\n" +
			"--secret=false makes a secret readable.",
		Example: "  pt variable set BRANCH main --account\n" +
			"  pt variable set DB_PASSWORD --secret --server prod\n" +
			"  pt variable set API_TOKEN - --secret --team Ops < token.txt",
		Args: argsUpTo("name", "value"),
		RunE: func(cmd *cobra.Command, argv []string) error {
			owner, err := chooseVariableOwner(cmd.Context(), a, place)
			if err != nil {
				return err
			}
			name := argv[0]
			value, err := variableValue(cmd, a, argv, name, secret)
			if err != nil {
				return err
			}
			body := map[string]any{"value": value}
			if cmd.Flags().Changed("secret") {
				body["secret"] = secret
			}
			return saveVariable(cmd.Context(), a, owner, name, body)
		},
	}
	addVariablePlaceFlags(cmd, &place)
	cmd.Flags().BoolVar(&secret, "secret", false, "store the value as secret, encrypted and never shown again")
	return cmd
}

// newVariableDeleteCommand deletes a variable.
func newVariableDeleteCommand(a *App) *cobra.Command {
	var place variablePlace
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete <name>",
		Short: "Delete a variable of your account, or of a server or team",
		Long: "Delete a variable of your account (--account), a team (--team) or a server (--server).\n" +
			"Without one of them it is asked where, in a terminal.",
		Example: "  pt variable delete BRANCH --account\n  pt variable delete DB_PASSWORD --server prod --yes",
		Args:    args("name"),
		RunE: func(cmd *cobra.Command, argv []string) error {
			owner, err := chooseVariableOwner(cmd.Context(), a, place)
			if err != nil {
				return err
			}
			name := argv[0]
			if err := confirm(a, yes, "Delete variable “"+name+"” of "+owner.label+"? There is no undo."); err != nil {
				return err
			}
			client, err := a.Client()
			if err != nil {
				return err
			}
			if _, err := client.JSON(cmd.Context(), api.Delete(owner.path, name)); err != nil {
				return err
			}
			if a.Structured() {
				return a.PrintValue(map[string]any{"name": name, "deleted": true})
			}
			a.IO.Println(" " + ui.Success.Render("✓") + " Deleted variable " + ui.Bold.Render(name) + ui.Muted.Render(" of "+owner.label))
			return nil
		},
	}
	addVariablePlaceFlags(cmd, &place)
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

// addVariablePlaceFlags adds the flags which name the place of the variables, next to the global --team.
func addVariablePlaceFlags(cmd *cobra.Command, place *variablePlace) {
	cmd.Flags().BoolVar(&place.account, "account", false, "on your account")
	cmd.Flags().StringVar(&place.server, "server", "", "on this server (name or id)")
}

// chooseVariableOwner is the place the flags name explicitly: --account, --team or --server, exactly one
// of them. The team of the configuration does not count. Without a place, the user is asked for it.
func chooseVariableOwner(ctx context.Context, a *App, place variablePlace) (variableOwner, error) {
	given := place.count(a.flags.team)
	if given == 0 {
		return pickVariableOwner(ctx, a)
	}
	if given > 1 {
		return variableOwner{}, usageError("Use only one of --account, --team and --server", "A variable belongs to your account, a team or a server.")
	}
	if place.account {
		return accountOwner(), nil
	}
	resolver, err := a.Resolver(ctx)
	if err != nil {
		return variableOwner{}, err
	}
	if place.server != "" {
		server, err := resolver.Server(ctx, place.server)
		return serverOwner(server), err
	}
	return teamOwner(a.team), nil
}

// pickVariableOwner asks where the variable is: on the account, a team or a server, and then which one.
// The team which limits the resources is offered as the team, like other commands use it, and the
// servers to pick from are only the ones of that team.
func pickVariableOwner(ctx context.Context, a *App) (variableOwner, error) {
	prompter := a.Prompter()
	if prompter == nil {
		return variableOwner{}, usageError("Missing where the variable is", "Add --account, --team <team> or --server <server>.")
	}
	resolver, err := a.Resolver(ctx)
	if err != nil {
		return variableOwner{}, err
	}
	team := "A team"
	if resolver.TeamID != "" {
		team = "Team " + a.team.Name
	}
	places := []prompt.Option{{Columns: []string{"Your account"}}, {Columns: []string{team}}, {Columns: []string{"A server"}}}
	index, err := prompter.Pick("Where is the variable?", places)
	switch {
	case err != nil:
		return variableOwner{}, err
	case index == 0:
		return accountOwner(), nil
	case index == 1 && resolver.TeamID != "":
		return teamOwner(a.team), nil
	case index == 1:
		picked, err := resolver.Team(ctx, "")
		return teamOwner(picked), err
	}
	server, err := resolver.Server(ctx, "")
	return serverOwner(server), err
}

// accountOwner is the account of the user.
func accountOwner() variableOwner {
	return variableOwner{path: "account/vars", label: placeLabel(api.PlaceAccount, "")}
}

// teamOwner is a team.
func teamOwner(team api.Team) variableOwner {
	return variableOwner{path: api.NestedPath(api.Teams, team.ID, "vars"), label: placeLabel(api.PlaceTeam, team.Name)}
}

// serverOwner is a server.
func serverOwner(server api.Server) variableOwner {
	return variableOwner{path: api.NestedPath(api.Servers, server.ID, "vars"), label: placeLabel(api.PlaceServer, server.Name)}
}

// placeLabel names a place in messages: "your account", "team Ops" or "server web-01".
func placeLabel(kind, name string) string {
	if kind == api.PlaceAccount {
		return "your account"
	}
	return kind + " " + name
}

// variablePlaceLabel names the place of a variable in the list of all places, a server with its team
// ("server web-01 · Ops"), as servers of different teams can have the same name.
func variablePlaceLabel(place *api.Place) string {
	if place == nil {
		return ""
	}
	label := placeLabel(place.Type, place.Name)
	if place.Team != nil {
		label += " · " + place.Team.Name
	}
	return label
}

// variableValue is the value given as argument, read from stdin with "-", or else asked for.
func variableValue(cmd *cobra.Command, a *App, argv []string, name string, secret bool) (string, error) {
	if len(argv) > 1 && argv[1] != stdinValue {
		return argv[1], nil
	}
	if len(argv) > 1 {
		content, err := io.ReadAll(cmd.InOrStdin())
		return strings.TrimRight(string(content), "\r\n"), err
	}
	prompter := a.Prompter()
	if prompter == nil {
		return "", usageProblem(cmd, "Missing value")
	}
	if secret {
		return prompter.Secret("Value of " + name + ":")
	}
	return prompter.Input("Value of " + name + ":")
}

// saveVariable sends the variable to the API and prints the saved variable.
func saveVariable(ctx context.Context, a *App, owner variableOwner, name string, body map[string]any) error {
	client, err := a.Client()
	if err != nil {
		return err
	}
	raw, err := client.JSON(ctx, api.Put(api.ItemPath(owner.path, name), body))
	if err != nil {
		return err
	}
	if a.Structured() {
		return a.PrintRaw(raw)
	}
	var saved api.Variable
	if err := json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	kind := "variable"
	if saved.Secret {
		kind = "secret variable"
	}
	a.IO.Println(" " + ui.Success.Render("✓") + " Saved " + kind + " " + ui.Bold.Render(saved.Name) + ui.Muted.Render(" of "+owner.label))
	return nil
}

// variableListing lists the variables of one place, secrets stay hidden.
func variableListing(owner variableOwner, opts api.ListOptions) listing[api.Variable] {
	return listing[api.Variable]{
		path:    owner.path,
		caption: "Variables of " + owner.label,
		opts:    opts,
		headers: []string{"NAME", "VALUE", ""},
		row:     variableCells,
		empty:   "No variables.",
	}
}

// allVariablesListing lists the variables of all places with their place, limited to the team which
// limits the resources, secrets stay hidden.
func allVariablesListing(opts api.ListOptions) listing[api.Variable] {
	return listing[api.Variable]{
		path:    "vars",
		opts:    opts,
		headers: []string{"NAME", "VALUE", "", "PLACE"},
		row: func(v api.Variable) []string {
			return append(variableCells(v), ui.Muted.Render(variablePlaceLabel(v.Place)))
		},
		byTeam: true,
		empty:  "No variables.",
	}
}

// variableCells are the name, the value and the secret mark of a variable, the value of a secret stays hidden.
func variableCells(v api.Variable) []string {
	if v.Secret {
		return []string{ui.Bold.Render(v.Name), ui.Faint.Render("••••••"), ui.Faint.Render("secret")}
	}
	return []string{ui.Bold.Render(v.Name), v.Value, ""}
}

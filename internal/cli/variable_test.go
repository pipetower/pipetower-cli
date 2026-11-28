package cli

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/pipetower/pipetower-cli/internal/fault"
)

const savedBranch = `{"secret":false,"name":"BRANCH","value":"main"}`

func TestSetSendsTheValueAndTheSecretFlagOnlyWhenGiven(t *testing.T) {
	api := newDefinitionAPI(webServers(fakeAPI{
		"PUT /api/v1/servers/a1/vars/BRANCH": savedBranch,
		"PUT /api/v1/account/vars/TOKEN":     `{"secret":true,"name":"TOKEN","value":"***"}`,
	}), nil)

	plain := execute(t, api, "test-token", "variable", "set", "BRANCH", "main", "--server", "web-01")
	secret := execute(t, api, "test-token", "variable", "set", "TOKEN", "s3cret", "--secret", "--account")

	if plain.code != fault.ExitOK || !strings.Contains(plain.stdout, "Saved variable BRANCH of server web-01") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", plain.code, plain.stdout, plain.stderr)
	}
	if body := api.bodies["PUT /api/v1/servers/a1/vars/BRANCH"]; body != `{"value":"main"}` {
		t.Errorf("body = %s", body)
	}
	if secret.code != fault.ExitOK || !strings.Contains(secret.stdout, "Saved secret variable TOKEN of your account") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", secret.code, secret.stdout, secret.stderr)
	}
	if body := api.bodies["PUT /api/v1/account/vars/TOKEN"]; body != `{"secret":true,"value":"s3cret"}` {
		t.Errorf("body = %s", body)
	}
}

func TestSetAsksForAMissingValueOnlyInATerminal(t *testing.T) {
	api := newDefinitionAPI(fakeAPI{"PUT /api/v1/account/vars/TOKEN": `{"secret":true,"name":"TOKEN","value":"***"}`}, nil)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	writeConfig(t, dir, configFile(server.URL, "test-token", ""))

	script := run(t, dir, "variable", "set", "TOKEN", "--secret", "--account")
	asked := runWith(t, dir, &picker{secret: "typed"}, "variable", "set", "TOKEN", "--secret", "--account")

	if script.code != fault.ExitUsage || !strings.Contains(script.stderr, "Missing value") {
		t.Errorf("exit %d, stderr:\n%s", script.code, script.stderr)
	}
	if asked.code != fault.ExitOK || api.bodies["PUT /api/v1/account/vars/TOKEN"] != `{"secret":true,"value":"typed"}` {
		t.Errorf("exit %d, body %s, stderr:\n%s", asked.code, api.bodies["PUT /api/v1/account/vars/TOKEN"], asked.stderr)
	}
}

func TestTheValueDashIsReadFromStdinWithoutTheFinalLineBreak(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetIn(strings.NewReader("multi\nline\n"))

	value, err := variableValue(cmd, NewApp(), []string{"KEY", stdinValue}, "KEY", true)

	if err != nil || value != "multi\nline" {
		t.Errorf("value = %q, err = %v", value, err)
	}
}

func TestDeleteOfAVariableNeedsConfirmation(t *testing.T) {
	api := fakeAPI{
		"GET /api/v1/teams?limit=100&search=Ops": `{"data":[{"id":"t2","name":"Ops"}],"meta":{"has_more":false}}`,
		"DELETE /api/v1/teams/t2/vars/BRANCH":    "",
	}

	unconfirmed := execute(t, api, "test-token", "variable", "delete", "BRANCH", "--team", "Ops")
	deleted := execute(t, api, "test-token", "variable", "delete", "BRANCH", "--team", "Ops", "-y")

	if unconfirmed.code != fault.ExitUsage || !strings.Contains(unconfirmed.stderr, "--yes") {
		t.Errorf("exit %d, stderr:\n%s", unconfirmed.code, unconfirmed.stderr)
	}
	if deleted.code != fault.ExitOK || !strings.Contains(deleted.stdout, "Deleted variable BRANCH of team Ops") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", deleted.code, deleted.stdout, deleted.stderr)
	}
}

func TestTheTeamOfTheConfigurationIsNoPlaceForAVariable(t *testing.T) {
	api := fakeAPI{"GET /api/v1/teams?limit=100&search=Ops": `{"data":[{"id":"t2","name":"Ops"}],"meta":{"has_more":false}}`}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	writeConfig(t, dir, configFile(server.URL, "test-token", "Ops"))

	for _, args := range [][]string{{"variable", "set", "BRANCH", "main"}, {"variable", "delete", "BRANCH", "-y"}} {
		out := run(t, dir, args...)
		if out.code != fault.ExitUsage || !strings.Contains(out.stderr, "Add --account, --team <team> or --server <server>") {
			t.Errorf("%v: exit %d, stderr:\n%s", args, out.code, out.stderr)
		}
	}
}

func TestOnlyOnePlaceForAVariable(t *testing.T) {
	out := execute(t, fakeAPI{}, "test-token", "variable", "set", "BRANCH", "main", "--account", "--team", "Ops")

	if out.code != fault.ExitUsage || !strings.Contains(out.stderr, "Use only one of --account, --team and --server") {
		t.Errorf("exit %d, stderr:\n%s", out.code, out.stderr)
	}
}

func TestThePlaceOfAVariableIsAskedInATerminal(t *testing.T) {
	api := newDefinitionAPI(fakeAPI{"PUT /api/v1/account/vars/BRANCH": savedBranch}, nil)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	writeConfig(t, dir, configFile(server.URL, "test-token", ""))
	places := &picker{index: 0}

	out := runWith(t, dir, places, "variable", "set", "BRANCH", "main")

	if out.code != fault.ExitOK || !strings.Contains(out.stdout, "Saved variable BRANCH of your account") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", out.code, out.stdout, out.stderr)
	}
	if strings.Join(places.offered, ", ") != "Your account, A team, A server" {
		t.Errorf("offered = %v", places.offered)
	}
}

func TestTheTeamWhichLimitsTheResourcesIsOfferedAsTheTeam(t *testing.T) {
	api := newDefinitionAPI(fakeAPI{
		"GET /api/v1/teams?limit=100&search=Ops": `{"data":[{"id":"t2","name":"Ops"}],"meta":{"has_more":false}}`,
		"PUT /api/v1/teams/t2/vars/BRANCH":       savedBranch,
	}, nil)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	writeConfig(t, dir, configFile(server.URL, "test-token", "Ops"))
	places := &picker{index: 1}

	out := runWith(t, dir, places, "variable", "set", "BRANCH", "main")

	if out.code != fault.ExitOK || !strings.Contains(out.stdout, "Saved variable BRANCH of team Ops") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", out.code, out.stdout, out.stderr)
	}
	if strings.Join(places.offered, ", ") != "Your account, Team Ops, A server" {
		t.Errorf("offered = %v", places.offered)
	}
}

func TestTheListWithoutPlaceShowsAllPlacesOfTheTeamWhichLimitsTheResources(t *testing.T) {
	all := `{"data":[` +
		`{"name":"GIT_TOKEN","value":"***","secret":true,"place":{"type":"account","id":"u1","name":"Jo"}},` +
		`{"name":"EMAIL","value":"ops@example.com","secret":false,"place":{"type":"team","id":"t2","name":"Ops"}},` +
		`{"name":"DB_PASSWORD","value":"***","secret":true,"place":{"type":"server","id":"a1","name":"web-01","team":{"id":"t2","name":"Ops"}}}` +
		`],"meta":{"from":1,"to":3,"total":3,"per_page":25,"has_more":false}}`
	api := fakeAPI{
		"GET /api/v1/teams?limit=100&search=Ops":      `{"data":[{"id":"t2","name":"Ops"}],"meta":{"has_more":false}}`,
		"GET /api/v1/vars?limit=25&search=DB&team=t2": all,
		"GET /api/v1/vars?limit=25&team=t2":           all,
		"GET /api/v1/account/vars?limit=25":           `{"data":[],"meta":{"has_more":false}}`,
	}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	dir := t.TempDir()
	writeConfig(t, dir, configFile(server.URL, "test-token", "Ops"))

	overview := run(t, dir, "variable", "list")
	searched := run(t, dir, "variable", "list", "--search", "DB")
	account := run(t, dir, "variable", "list", "--account")

	for _, want := range []string{"PLACE", "your account", "team Ops", "server web-01 · Ops", "ops@example.com"} {
		if overview.code != fault.ExitOK || !strings.Contains(overview.stdout, want) {
			t.Errorf("%q missing, exit %d\nstdout:\n%s\nstderr:\n%s", want, overview.code, overview.stdout, overview.stderr)
		}
	}
	if searched.code != fault.ExitOK {
		t.Errorf("exit %d, stderr:\n%s", searched.code, searched.stderr)
	}
	if account.code != fault.ExitOK || !strings.Contains(account.stderr, "Variables of your account") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", account.code, account.stdout, account.stderr)
	}
}

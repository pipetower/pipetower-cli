package cli

import (
	"strings"
	"testing"

	"github.com/pipetower/pipetower-cli/internal/fault"
)

func TestPipesAreActivatedAndDeactivated(t *testing.T) {
	pipe := func(active string) string {
		return `{"id":"p1","team_id":"t1","name":"Alert","active":` + active + `,"trigger":{"type":"webhook","event":"catch_hook"},"steps":[],"tags":[]}`
	}
	api := fakeAPI{
		"GET /api/v1/pipes?limit=100&search=Alert": `{"data":[` + pipe("false") + `],"meta":{"has_more":false}}`,
		"POST /api/v1/pipes/p1/activate":           pipe("true"),
		"POST /api/v1/pipes/p1/deactivate":         pipe("false"),
	}

	activated := execute(t, api, "test-token", "pipe", "activate", "Alert")
	deactivated := execute(t, api, "test-token", "pipe", "deactivate", "Alert", "-o", "json")

	if activated.code != fault.ExitOK || !strings.Contains(activated.stdout, "● on  Alert") {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", activated.code, activated.stdout, activated.stderr)
	}
	if deactivated.code != fault.ExitOK || !strings.Contains(deactivated.stdout, `"active": false`) {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", deactivated.code, deactivated.stdout, deactivated.stderr)
	}
}

func TestPipeViewShowsTheTriggerWithTheWebhookURLAndTheSteps(t *testing.T) {
	pipe := `{"id":"p1","team_id":"t1","name":"Deploy on push","active":true,"tags":[],"steps":[],` +
		`"trigger":{"type":"webhook","event":"catch_hook","execution":{"webhook_url":"https://app/hooks/p/abc"}}}`
	api := fakeAPI{
		"GET /api/v1/pipes?limit=100&search=Deploy+on+push": `{"data":[` + pipe + `],"meta":{"has_more":false}}`,
		"GET /api/v1/pipes/p1":                              pipe,
		"GET /api/v1/pipes/p1/definition": `{"kind":"pipe","name":"Deploy on push","trigger":{"type":"webhook"},"steps":[` +
			`{"type":"action","action":"Deploy","servers":["web-1"],"trigger_servers":true,"server_tags":["web"]},` +
			`{"type":"notification","recipients":["ops@example.com"],"conditions":[[{"step":1,"rule":"exec_failed"}]]}]}`,
	}

	view := execute(t, api, "test-token", "pipe", "view", "Deploy on push")
	js := execute(t, api, "test-token", "pipe", "view", "Deploy on push", "-o", "json")

	for _, want := range []string{"● on", "webhook · when its URL is called", "https://app/hooks/p/abc", "Deploy", "web-1, servers of the trigger, tag web", "notification", "ops@example.com"} {
		if view.code != fault.ExitOK || !strings.Contains(view.stdout, want) {
			t.Errorf("%q missing, exit %d\nstdout:\n%s\nstderr:\n%s", want, view.code, view.stdout, view.stderr)
		}
	}
	if js.code != fault.ExitOK || !strings.Contains(js.stdout, `"webhook_url": "https://app/hooks/p/abc"`) {
		t.Errorf("exit %d\nstdout:\n%s", js.code, js.stdout)
	}
}

func TestTheTriggerOfAPipeIsSummarizedOnOneLine(t *testing.T) {
	three := 3
	cases := map[string]pipeDefinitionTrigger{
		"every day at 3:00, also on weekends": {Type: "schedule", Every: "day", Time: &three, Weekends: true},
		"every week on monday at 3:00":        {Type: "schedule", Every: "week", Day: "monday", Time: &three},
		"cpu_usage ≥ 90 on web-1, tag web":    {Type: "metric", Metric: "cpu_usage", Threshold: 90, Servers: []string{"web-1"}, ServerTags: []string{"web"}},
		"after Deploy":                        {Type: "action", Action: "Deploy"},
	}
	for want, trigger := range cases {
		if got := pipeTriggerSummary(trigger); !strings.Contains(got, want) {
			t.Errorf("%+v: got %q, want %q", trigger, got, want)
		}
	}
}

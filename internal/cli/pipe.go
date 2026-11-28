package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/pipetower/pipetower-cli/internal/api"
	"github.com/pipetower/pipetower-cli/internal/ui"
)

// pipeDefinition is the definition of a pipe, as far as the view shows it.
type pipeDefinition struct {
	Trigger pipeDefinitionTrigger `json:"trigger"`
	Steps   []pipeDefinitionStep  `json:"steps"`
}

// pipeDefinitionTrigger is when a pipe runs, with what it refers to by names.
type pipeDefinitionTrigger struct {
	Type       string   `json:"type"`
	Every      string   `json:"every"`
	Time       *int     `json:"time"`
	Day        any      `json:"day"`
	Weekends   bool     `json:"weekends"`
	Metric     string   `json:"metric"`
	Threshold  float64  `json:"threshold"`
	Servers    []string `json:"servers"`
	ServerTags []string `json:"server_tags"`
	Action     string   `json:"action"`
	Workflow   string   `json:"workflow"`
}

// pipeDefinitionStep is one step of a pipe: an action or workflow on servers, or a notification.
type pipeDefinitionStep struct {
	Type           string   `json:"type"`
	Action         string   `json:"action"`
	Workflow       string   `json:"workflow"`
	Servers        []string `json:"servers"`
	ServerTags     []string `json:"server_tags"`
	TriggerServers bool     `json:"trigger_servers"`
	OtherServers   bool     `json:"other_servers"`
	Recipients     []string `json:"recipients"`
	Conditions     [][]any  `json:"conditions"`
}

// newPipeViewCommand views the trigger and steps of a pipe. Like the view of an action or workflow, the
// steps come from its definition, which names what they use instead of ids.
func newPipeViewCommand(a *App) *cobra.Command {
	var web bool
	cmd := &cobra.Command{
		Use:        "view <pipe>",
		Short:      "View the trigger and steps of a pipe",
		SuggestFor: []string{"show"},
		Args:       argOrPick(a, "pipe"),
		RunE: func(cmd *cobra.Command, argv []string) error {
			resolver, err := a.Resolver(cmd.Context())
			if err != nil {
				return err
			}
			pipe, err := resolver.Pipe(cmd.Context(), optionalArg(argv))
			if err != nil {
				return err
			}
			if web {
				return a.openWeb(api.ItemPath(api.Pipes, pipe.ID))
			}
			if a.Structured() {
				return a.printEndpoint(cmd.Context(), api.Show(api.Pipes, pipe.ID))
			}
			definition, err := api.Get[pipeDefinition](cmd.Context(), resolver.Client, api.Definition(api.Pipes, pipe.ID))
			if err != nil {
				return err
			}
			a.IO.Println(renderPipe(pipe, definition, a.IO.TableWidth(0)))
			return nil
		},
	}
	addWebFlag(cmd, &web)
	return cmd
}

// newPipeActivateCommand activates or deactivates a pipe: its trigger only fires while it is active.
func newPipeActivateCommand(a *App, activate bool) *cobra.Command {
	use, short := "activate <pipe>", "Activate a pipe, so its trigger fires"
	if !activate {
		use, short = "deactivate <pipe>", "Deactivate a pipe, so its trigger doesn't fire"
	}

	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  argOrPick(a, "pipe"),
		RunE: func(cmd *cobra.Command, argv []string) error {
			resolver, err := a.Resolver(cmd.Context())
			if err != nil {
				return err
			}
			pipe, err := resolver.Pipe(cmd.Context(), optionalArg(argv))
			if err != nil {
				return err
			}
			updated, err := resolver.Client.SetActive(cmd.Context(), pipe.ID, activate)
			if err != nil {
				return err
			}
			if a.Structured() {
				return a.PrintValue(updated)
			}
			a.IO.Println(" " + active(updated.Active) + "  " + ui.Bold.Render(updated.Name) + "  " + ui.Faint.Render(updated.ID))
			return nil
		},
	}
}

// renderPipe renders a pipe: whether it is active, when it runs (with the URL of a webhook) and its steps.
func renderPipe(p api.Pipe, definition pipeDefinition, width int) string {
	lines := []string{"", " " + ui.Title.Render(p.Name) + "  " + ui.Muted.Render("Pipe · "+p.ID) + "  " + active(p.Active)}
	if len(p.Tags) > 0 {
		lines = append(lines, " "+tags(p.Tags))
	}
	lines = append(lines, "", " "+ui.Bold.Render("Trigger")+"  "+pipeTriggerSummary(definition.Trigger))
	if url, ok := p.Trigger.Execution["webhook_url"].(string); ok {
		lines = append(lines, " "+ui.Muted.Render("URL")+"      "+ui.Code.Render(url))
	}
	lines = append(lines, "", ui.Bold.Render(" Steps"), renderPipeSteps(definition.Steps, width))
	return strings.Join(lines, "\n") + "\n"
}

// renderPipeSteps lists the steps of a pipe: what each executes, where or for whom, and its conditions.
func renderPipeSteps(steps []pipeDefinitionStep, width int) string {
	if len(steps) == 0 {
		return ui.Muted.Render("   none")
	}
	rows := make([][]string, len(steps))
	for i, step := range steps {
		what, where := step.Action+step.Workflow, pipeStepServers(step)
		if step.Type == "notification" {
			what, where = "notification", strings.Join(step.Recipients, ", ")
		}
		rows[i] = []string{ui.Faint.Render(fmt.Sprint(i + 1)), ui.Bold.Render(what), ui.Muted.Render(step.Type), where, conditionsMark(step.Conditions)}
	}
	return ui.Indent(ui.Table([]string{"#", "STEP", "TYPE", "ON / TO", "CONDITIONS"}, rows, width-2), "  ")
}

// pipeTriggerSummary describes when a pipe runs on one line, e.g. "schedule · every day at 3:00".
func pipeTriggerSummary(t pipeDefinitionTrigger) string {
	detail := ""
	switch t.Type {
	case "schedule":
		detail = "every " + t.Every
		if t.Day != nil {
			detail += " on " + fmt.Sprint(t.Day)
		}
		if t.Time != nil {
			detail += fmt.Sprintf(" at %d:00", *t.Time)
		}
		if t.Weekends {
			detail += ", also on weekends"
		}
	case "metric":
		detail = fmt.Sprintf("%s ≥ %g on %s", t.Metric, t.Threshold, joinServers(t.Servers, t.ServerTags))
	case "action", "workflow":
		detail = "after " + t.Action + t.Workflow
	case "webhook":
		detail = "when its URL is called"
	}
	return t.Type + ui.Muted.Render(" · "+detail)
}

// pipeStepServers names the servers an action or workflow step runs on.
func pipeStepServers(step pipeDefinitionStep) string {
	servers := step.Servers
	if step.TriggerServers {
		servers = append(servers, "servers of the trigger")
	}
	if step.OtherServers {
		servers = append(servers, "other servers")
	}
	return joinServers(servers, step.ServerTags)
}

// joinServers names servers and server tags, the tags marked as such.
func joinServers(servers, serverTags []string) string {
	names := append([]string{}, servers...)
	for _, tag := range serverTags {
		names = append(names, "tag "+tag)
	}
	return strings.Join(names, ", ")
}

// trigger describes a pipe trigger in a list.
func trigger(t api.PipeTrigger) string {
	return t.Type + ui.Muted.Render(" · "+strings.ReplaceAll(t.Event, "_", " "))
}

// active renders whether a pipe is active.
func active(isActive bool) string {
	if isActive {
		return ui.Accent.Render("● on") // cyan like the switch in the web app
	}
	return ui.Muted.Render("○ off")
}

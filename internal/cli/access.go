package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/pipetower/pipetower-cli/internal/api"
	"github.com/pipetower/pipetower-cli/internal/fault"
	"github.com/pipetower/pipetower-cli/internal/ui"
)

// accessPollInterval is the wait between two looks at a pending access request.
var accessPollInterval = 2 * time.Second

// newElevateCommand asks to lift the restrictions of the API token for a while.
func newElevateCommand(a *App) *cobra.Command {
	var minutes int
	var reason string

	cmd := &cobra.Command{
		Use:   "elevate",
		Short: "Ask to lift the restrictions of the API token for a while",
		Long: "API tokens are restricted: their terminals run as a restricted server user, they only run approved\n" +
			"actions and workflows and cannot change variables. pt elevate asks you (or the owner of the token) to\n" +
			"lift that for a while in the Pipetower web interface and waits for the decision.\n\n" +
			"Inside a restricted terminal, ask with: pipetower elevate",
		Args: args(),
		RunE: func(cmd *cobra.Command, _ []string) error {
			client, err := a.Client()
			if err != nil {
				return err
			}
			request, err := client.RequestElevation(cmd.Context(), minutes, reason)
			if err != nil {
				return err
			}
			request, err = waitForApproval(cmd.Context(), a, client, request, "the elevation of this API token")
			if err != nil {
				return err
			}
			if a.Structured() {
				return a.PrintValue(request)
			}
			a.IO.Println(" " + ui.Success.Render("✓") + " Elevated" + ui.Muted.Render(" until "+request.GrantedUntil.Local().Format("15:04")))
			return nil
		},
	}
	cmd.Flags().IntVar(&minutes, "for", 0, "minutes to ask for: 15, 30, 60 or 240 (the approver can change it)")
	cmd.Flags().StringVar(&reason, "reason", "", "why, shown to the approver")
	return cmd
}

// waitForApproval waits until a human decided about the request in the web interface. Interrupting
// cancels the request. Anything but an approval is an error which tells the decision and its note.
func waitForApproval(ctx context.Context, a *App, client *api.Client, request api.AccessRequest, what string) (api.AccessRequest, error) {
	_, _ = fmt.Fprintln(a.IO.Err, " "+ui.Accent.Render("◌")+" Waiting for approval of "+what+" in Pipetower"+ui.Muted.Render(": ")+ui.Code.Render(request.URL))

	request, err := ui.Spin(a.IO, "Waiting for the decision… (Ctrl+C cancels the request)", func() (api.AccessRequest, error) {
		return pollAccessRequest(ctx, client, request)
	})
	if ctx.Err() != nil {
		_, _ = client.CancelAccessRequest(context.WithoutCancel(ctx), request.ID)
		return request, &fault.Silent{Code: fault.ExitInterrupted}
	}
	if err != nil {
		return request, err
	}
	if request.Status != api.AccessApproved {
		return request, accessProblem(request)
	}
	return request, nil
}

// pollAccessRequest looks at the request until it is decided or the context ends.
func pollAccessRequest(ctx context.Context, client *api.Client, request api.AccessRequest) (api.AccessRequest, error) {
	for request.Pending {
		select {
		case <-ctx.Done():
			return request, nil
		case <-time.After(accessPollInterval):
		}
		next, err := client.AccessRequest(ctx, request.ID)
		switch {
		case err == nil:
			request = next
		case ctx.Err() != nil:
			return request, nil
		case !api.IsTransient(err):
			return request, err
		}
	}
	return request, nil
}

// accessProblem explains a request which was not approved.
func accessProblem(request api.AccessRequest) error {
	titles := map[string]string{
		api.AccessDenied:    "The request was denied",
		api.AccessExpired:   "Nobody decided about the request in time",
		api.AccessCancelled: "The request was cancelled",
	}
	title := titles[request.Status]
	if title == "" {
		title = "The request was not approved (" + request.Status + ")"
	}
	problem := fault.Problem{Title: title, Code: fault.ExitAPI}
	if request.Note != "" {
		problem.Detail = "“" + request.Note + "”"
	}
	return fault.New(problem)
}

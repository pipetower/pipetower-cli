package cli

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/pipetower/pipetower-cli/internal/api"
	"github.com/pipetower/pipetower-cli/internal/fault"
	"github.com/pipetower/pipetower-cli/internal/gateway"
	"github.com/pipetower/pipetower-cli/internal/resolve"
	"github.com/pipetower/pipetower-cli/internal/terminal"
	"github.com/pipetower/pipetower-cli/internal/ui"
)

// execWidth and execHeight are the terminal size of a command whose output is not a terminal.
const execWidth, execHeight = 200, 24

// execFlags are the flags of pt exec.
type execFlags struct {
	session string
	timeout time.Duration
	stdin   bool
}

// execOutput is the structured result of pt exec.
type execOutput struct {
	Session  string `json:"session"`
	ExitCode int    `json:"exit_code"`
	Output   string `json:"output"`
}

// newExecCommand runs one command on a server and returns its exit code.
func newExecCommand(a *App) *cobra.Command {
	var flags execFlags

	cmd := &cobra.Command{
		Use:   "exec <server> -- CMD",
		Short: "Run a command on a server, print its output and exit with its exit code",
		Long: "Run one command in a terminal session on a server, without an interactive terminal: for scripts and\n" +
			"AI agents. The output of the command is printed (output and errors merged, like in a terminal) and pt\n" +
			"exits with the exit code of the command, 124 after --timeout and 130 when interrupted.\n\n" +
			"The command runs in a new session which ends afterwards, or in a running session of yours with\n" +
			"--session (its folder and environment stay). The session is restricted unless the API token is\n" +
			"elevated: sudo waits until a human approves the command in the Pipetower web interface.\n\n" +
			"Examples:\n" +
			"  pt exec web-1 -- systemctl status nginx\n" +
			"  pt exec web-1 --timeout 2m -- 'cd /srv/app && git log -1'\n" +
			"  cat migrate.sql | pt exec db-1 --stdin -- psql app",
		Args: func(cmd *cobra.Command, given []string) error {
			if len(execCommand(cmd, given, flags.session)) == 0 {
				return usageProblem(cmd, "Missing command")
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, given []string) error {
			return runExec(cmd.Context(), a, given[0], strings.Join(execCommand(cmd, given, flags.session), " "), flags)
		},
	}
	cmd.Flags().StringVar(&flags.session, "session", "", "run in this running session of yours instead of a new one")
	cmd.Flags().DurationVar(&flags.timeout, "timeout", 0, "interrupt the command after this time, e.g. 30s or 5m")
	cmd.Flags().BoolVar(&flags.stdin, "stdin", false, "send the input of pt to the command (text)")
	return cmd
}

// execCommand returns the words of the command: everything after the server, all arguments with --session.
func execCommand(cmd *cobra.Command, given []string, session string) []string {
	if session != "" {
		return given
	}
	if dash := cmd.ArgsLenAtDash(); dash == 1 || (dash < 0 && len(given) > 1) {
		return given[1:]
	}
	return nil
}

// runExec runs the command and turns its exit code into the exit code of pt.
func runExec(ctx context.Context, a *App, server, command string, flags execFlags) error {
	client, err := a.Client()
	if err != nil {
		return err
	}
	open, err := execSession(ctx, a, client, server, flags.session)
	if err != nil {
		return err
	}

	opts := terminal.ExecOptions{
		Open: func(ctx context.Context) (api.Session, error) {
			return ui.Spin(a.IO, "Opening a session…", func() (api.Session, error) { return open(ctx) })
		},
		Connect: func(ctx context.Context) (*gateway.Client, error) { return connectGateway(ctx, a) },
		Command: command, Out: a.IO.RawOut, Notices: a.IO.Err, Raw: a.IO.OutTTY && !a.Structured(),
		Timeout: flags.timeout, Keep: flags.session != "", Cols: execWidth, Rows: execHeight,
	}
	if opts.Raw {
		opts.Cols, opts.Rows = terminal.Size(a.IO.Stdout)
	}
	if flags.stdin {
		opts.Stdin = a.IO.In
	}
	var output bytes.Buffer
	if a.Structured() {
		opts.Out = &output
	}

	result, err := terminal.Exec(ctx, opts)
	if err != nil {
		return err
	}
	if result.Reason != "" {
		return fault.New(fault.Problem{Title: "The session ended before the command", Detail: sessionEndReason(result.Reason), Code: fault.ExitFailure})
	}
	if a.Structured() {
		if err := a.PrintValue(execOutput{Session: result.Session.ID, ExitCode: result.ExitCode, Output: output.String()}); err != nil {
			return err
		}
	}
	if result.ExitCode != 0 {
		return &fault.Silent{Code: result.ExitCode}
	}
	return nil
}

// execSession opens a new session on the server, or joins the given running one.
func execSession(ctx context.Context, a *App, client *api.Client, server, session string) (func(context.Context) (api.Session, error), error) {
	if session != "" {
		return func(ctx context.Context) (api.Session, error) {
			joined, err := client.AttachSession(ctx, session)
			return joined, orNotFound(err, resolve.KindSession, session)
		}, nil
	}
	resolved, err := resolveServer(ctx, a, server)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (api.Session, error) { return client.OpenSession(ctx, resolved.ID) }, nil
}

// sessionEndReason explains why a session ended.
func sessionEndReason(reason string) string {
	if text, ok := endReasons[reason]; ok {
		return text
	}
	return reason
}

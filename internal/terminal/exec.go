package terminal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/pipetower/pipetower-cli/internal/api"
	"github.com/pipetower/pipetower-cli/internal/gateway"
)

// Exit codes of pt exec besides the exit code of the command, like timeout(1) and shells.
const (
	ExitTimeout     = 124
	ExitInterrupted = 130
)

// interruptGrace is how long an interrupted command may take to end after Ctrl+C.
var interruptGrace = 5 * time.Second

// stdinChunk is the size of the pieces in which the input is sent to the session.
const stdinChunk = 4096

// ExecOptions describes the command and where its output goes.
type ExecOptions struct {
	// Open opens or joins the session with its ticket, only once the gateway is connected.
	Open    func(ctx context.Context) (api.Session, error)
	Connect gateway.Connector
	Command string
	// Stdin is sent to the command as its input, nil for none.
	Stdin io.Reader
	// Out gets the output of the command, Notices what the session tells besides (e.g. waiting for an approval).
	Out, Notices io.Writer
	// Raw keeps the terminal sequences (colors) for output to a terminal, otherwise the output is plain text.
	Raw bool
	// Timeout interrupts the command after this time, 0 for none.
	Timeout time.Duration
	// Keep leaves the session running afterwards (a joined one), otherwise it ends.
	Keep       bool
	Cols, Rows int
}

// ExecResult tells how the command ended.
type ExecResult struct {
	Session  api.Session
	ExitCode int
	// Reason is set when the session ended before the command did.
	Reason string
}

// execGateway is what exec needs of the gateway connection.
type execGateway interface {
	Send(message any) error
	Messages() <-chan gateway.Message
	Close()
}

// Exec runs one command in a terminal session and returns its exit code. The command is typed into the shell,
// its output is what the shell prints between the start and the end mark of the shell integration (OSC 133 C and
// D), which also carries the exit code. Output and errors of the command arrive merged, like in a terminal.
func Exec(ctx context.Context, opts ExecOptions) (ExecResult, error) {
	gw, err := opts.Connect(ctx)
	if err != nil {
		return ExecResult{}, err
	}
	defer gw.Close()

	session, err := opts.Open(ctx)
	if err != nil {
		return ExecResult{}, err
	}

	result, err := newExecution(gw, session, opts).run(ctx)
	result.Session = session
	return result, err
}

// execution runs the command in one session.
type execution struct {
	gw       execGateway
	session  api.Session
	opts     ExecOptions
	marks    markReader
	output   *outputFilter
	started  bool
	deadline <-chan time.Time
	// interrupted is set once Ctrl+C was sent, with the exit code to report
	interrupted int
	grace       <-chan time.Time
}

func newExecution(gw execGateway, session api.Session, opts ExecOptions) *execution {
	return &execution{gw: gw, session: session, opts: opts, output: newOutputFilter(opts.Out, opts.Notices, opts.Raw)}
}

// run attaches, sends the command and collects its output until its end mark.
func (e *execution) run(ctx context.Context) (ExecResult, error) {
	if err := e.send(map[string]any{"type": "attach", "session": e.session.ID, "ticket": e.session.Ticket, "cols": e.opts.Cols, "rows": e.opts.Rows}); err != nil {
		return ExecResult{}, err
	}
	if e.opts.Timeout > 0 {
		e.deadline = time.After(e.opts.Timeout)
	}

	for {
		select {
		case <-ctx.Done():
			e.interrupt(ExitInterrupted)
			ctx = context.Background()
		case <-e.deadline:
			e.interrupt(ExitTimeout)
		case <-e.grace:
			e.leave()
			return ExecResult{ExitCode: e.interrupted}, nil
		case message, ok := <-e.gw.Messages():
			if !ok {
				return ExecResult{}, errors.New("the gateway connection closed")
			}
			if result, done, err := e.receive(message); done {
				return result, err
			}
		}
	}
}

// receive handles one gateway message and tells whether the command is over.
func (e *execution) receive(m gateway.Message) (ExecResult, bool, error) {
	switch m.Type {
	case gateway.TypeDisconnected, gateway.TypeFailed:
		return ExecResult{}, true, errors.New("lost the connection to the gateway, the command may still run in session " + e.session.ID)
	case gateway.TypeError:
		if m.SessionID() == "" || m.SessionID() == e.session.ID {
			return ExecResult{}, true, errors.New(m.Text)
		}
	}
	if m.SessionID() != e.session.ID {
		return ExecResult{}, false, nil
	}

	switch m.Type {
	case gateway.TypeAttached:
		err := e.start(m)
		return ExecResult{}, err != nil, err
	case gateway.TypeOutput:
		return e.consume(m.Data)
	case gateway.TypeEnded:
		e.output.flush()
		return ExecResult{Reason: m.Reason, ExitCode: 1}, true, nil
	}
	return ExecResult{}, false, nil
}

// start types the command once attached. With input, the terminal stops echoing it and the command
// announces when it runs (mark S), so that the input reaches the command and not the shell.
func (e *execution) start(m gateway.Message) error {
	if e.started {
		return nil
	}
	if !m.ShellIntegration {
		return errors.New("pt exec needs bash on the server (the shell integration tells when a command ends)")
	}
	if m.Command != nil && m.Command.State == "running" {
		return errors.New("a command still runs in the session, pt exec would type into it")
	}
	e.started = true

	command := e.opts.Command
	if strings.Contains(command, "\n") {
		command = "{\n" + command + "\n}"
	}
	if e.opts.Stdin != nil {
		command = `stty -echo 2>/dev/null; printf '\033]133;S\007'; ` + command + `; __pt_status=$?; stty echo 2>/dev/null; (exit $__pt_status)`
	}
	return e.input(command + "\r")
}

// consume collects the output and tells whether the command ended.
func (e *execution) consume(data string) (ExecResult, bool, error) {
	text, events := e.marks.feed(data)
	e.output.write(text)

	for _, event := range events {
		if event == markInputReady && e.opts.Stdin != nil {
			if err := e.sendStdin(); err != nil {
				return ExecResult{}, true, err
			}
		}
	}
	if !e.marks.done {
		return ExecResult{}, false, nil
	}

	e.output.flush()
	e.leave()
	code := e.marks.exitCode
	if e.interrupted != 0 {
		code = e.interrupted
	}
	return ExecResult{ExitCode: code}, true, nil
}

// sendStdin sends the input to the running command, followed by the end of the input (Ctrl+D).
func (e *execution) sendStdin() error {
	data, err := io.ReadAll(e.opts.Stdin)
	if err != nil {
		return fmt.Errorf("reading the input: %w", err)
	}
	for start := 0; start < len(data); start += stdinChunk {
		if err := e.input(string(data[start:min(start+stdinChunk, len(data))])); err != nil {
			return err
		}
	}
	eof := "\x04"
	if len(data) > 0 && data[len(data)-1] != '\n' {
		eof = "\x04\x04" // the first one only ends the unfinished line
	}
	return e.input(eof)
}

// interrupt sends Ctrl+C and waits a moment for the command to end.
func (e *execution) interrupt(code int) {
	if e.interrupted != 0 {
		return
	}
	e.interrupted = code
	e.deadline = nil
	_ = e.input("\x03")
	e.grace = time.After(interruptGrace)
}

// leave ends a session of its own or detaches from a joined one.
func (e *execution) leave() {
	action := "end"
	if e.opts.Keep {
		action = "detach"
	}
	_ = e.send(map[string]any{"type": action, "session": e.session.ID})
}

// input types into the session.
func (e *execution) input(data string) error {
	return e.send(map[string]any{"type": "input", "session": e.session.ID, "data": data})
}

func (e *execution) send(message map[string]any) error {
	return e.gw.Send(message)
}

// Events of the shell integration marks.
const (
	markNone = iota
	markInputReady
)

// oscPrefix starts the marks of the shell integration.
const oscPrefix = "\x1b]133;"

// markReader follows the marks of the shell integration in the output of a session and keeps the output between
// the start of the first command (C) and its end (D;<exit code>). Marks may be split across chunks.
type markReader struct {
	pending   string
	capturing bool
	done      bool
	exitCode  int
}

// feed takes a chunk of output and returns the output of the command in it and the events of its marks.
func (r *markReader) feed(data string) (string, []int) {
	var out strings.Builder
	var events []int
	s := r.pending + data
	r.pending = ""

	for !r.done {
		index := strings.Index(s, oscPrefix)
		if index < 0 {
			keep := partialPrefix(s, oscPrefix)
			r.emit(&out, s[:len(s)-keep])
			r.pending = s[len(s)-keep:]
			break
		}
		r.emit(&out, s[:index])
		end := strings.IndexByte(s[index:], '\a')
		if end < 0 {
			r.pending = s[index:]
			break
		}
		events = append(events, r.mark(s[index+len(oscPrefix):index+end]))
		s = s[index+end+1:]
	}

	return out.String(), events
}

// mark handles one mark: C starts the command, D;<code> ends it, S tells that its input can be sent.
func (r *markReader) mark(mark string) int {
	switch {
	case mark == "C" && !r.capturing:
		r.capturing = true
	case strings.HasPrefix(mark, "D") && r.capturing:
		r.capturing, r.done = false, true
		r.exitCode, _ = strconv.Atoi(strings.TrimPrefix(mark, "D;"))
	case mark == "S" && r.capturing:
		return markInputReady
	}
	return markNone
}

func (r *markReader) emit(out *strings.Builder, text string) {
	if r.capturing {
		out.WriteString(text)
	}
}

// partialPrefix is the length of the end of s which could be the beginning of prefix.
func partialPrefix(s, prefix string) int {
	for n := min(len(s), len(prefix)-1); n > 0; n-- {
		if strings.HasSuffix(s, prefix[:n]) {
			return n
		}
	}
	return 0
}

// approvalNotice is printed by the sudo and pipetower commands of restricted terminals while they wait.
var approvalNotice = regexp.MustCompile(`^(sudo|pipetower): waiting for approval in Pipetower`)

// terminalSequence matches the control sequences of a terminal: OSC (window titles, marks), CSI (colors, cursor)
// and the other escape sequences.
var terminalSequence = regexp.MustCompile("\x1b\\][^\x07\x1b]*(\x07|\x1b\\\\)|\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b[@-Z\\\\-_]")

// outputFilter writes the output of the command. Plain output is line by line without terminal sequences
// and carriage returns; the notices of waiting approvals go to the notices instead.
type outputFilter struct {
	out, notices io.Writer
	raw          bool
	line         string
}

func newOutputFilter(out, notices io.Writer, raw bool) *outputFilter {
	return &outputFilter{out: out, notices: notices, raw: raw}
}

func (f *outputFilter) write(text string) {
	if f.raw {
		_, _ = io.WriteString(f.out, text)
		return
	}
	f.line += text
	for {
		index := strings.IndexByte(f.line, '\n')
		if index < 0 {
			return
		}
		f.emit(f.line[:index], "\n")
		f.line = f.line[index+1:]
	}
}

// flush writes an unfinished last line.
func (f *outputFilter) flush() {
	if !f.raw && f.line != "" {
		f.emit(f.line, "")
		f.line = ""
	}
}

// emit writes a line, the notices of waiting approvals to the notices.
func (f *outputFilter) emit(line, end string) {
	line = strings.ReplaceAll(terminalSequence.ReplaceAllString(line, ""), "\r", "")
	target := f.out
	if approvalNotice.MatchString(line) {
		target = f.notices
	}
	_, _ = io.WriteString(target, line+end)
}

// Size returns the size of the terminal, with a fallback when it has none.
func Size(out *os.File) (int, int) {
	return size(out)
}

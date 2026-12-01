package terminal

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pipetower/pipetower-cli/internal/api"
	"github.com/pipetower/pipetower-cli/internal/gateway"
)

// fakeExecGateway records the sent messages and delivers the queued ones.
type fakeExecGateway struct {
	sent     []map[string]any
	messages chan gateway.Message
}

func newFakeExecGateway(messages ...gateway.Message) *fakeExecGateway {
	gw := &fakeExecGateway{messages: make(chan gateway.Message, len(messages)+1)}
	for _, message := range messages {
		gw.messages <- message
	}
	return gw
}

func (f *fakeExecGateway) Send(message any) error {
	f.sent = append(f.sent, message.(map[string]any))
	return nil
}

func (f *fakeExecGateway) Messages() <-chan gateway.Message { return f.messages }
func (f *fakeExecGateway) Close()                           {}

// sessionMessage is a gateway message of session s1.
func sessionMessage(m gateway.Message) gateway.Message {
	m.Session = json.RawMessage(`"s1"`)
	return m
}

func output(data string) gateway.Message {
	return sessionMessage(gateway.Message{Type: gateway.TypeOutput, Data: data})
}

func TestTheOutputBetweenTheMarksIsTheOutputOfTheCommand(t *testing.T) {
	var r markReader
	var out strings.Builder
	// the previous prompt ends with D, the command echo comes before C, marks may be split
	for _, chunk := range []string{"\x1b]133;D;0\x07\x1b]133;A\x07$ \x1b]13", "3;B\x07uptime\r\n\x1b]1", "33;C\x07 up 3 days\r\n\x1b]133;D;", "7\x07\x1b]133;A\x07$ "} {
		text, _ := r.feed(chunk)
		out.WriteString(text)
	}

	if out.String() != " up 3 days\r\n" || !r.done || r.exitCode != 7 {
		t.Errorf("output %q, done %v, exit code %d", out.String(), r.done, r.exitCode)
	}
}

func TestPlainOutputHasNoTerminalSequencesAndApprovalNoticesGoAside(t *testing.T) {
	var out, notices strings.Builder
	f := newOutputFilter(&out, &notices, false)

	f.write("\x1b[1;32mok\x1b[0m\r\nsudo: waiting for approval in Pipetower... (Ctrl-C cancels)\r\n\x1b]7701;type=sudo\x07last")
	f.flush()

	if out.String() != "ok\nlast" || notices.String() != "sudo: waiting for approval in Pipetower... (Ctrl-C cancels)\n" {
		t.Errorf("out %q, notices %q", out.String(), notices.String())
	}
}

func TestExecTypesTheCommandAndEndsItsSessionWithTheExitCode(t *testing.T) {
	var out strings.Builder
	gw := newFakeExecGateway(
		sessionMessage(gateway.Message{Type: gateway.TypeAttached, ShellIntegration: true}),
		output("$ df -h\r\n\x1b]133;C\x07/dev/sda1 40%\r\n\x1b]133;D;3\x07"),
	)

	result, err := newExecution(gw, api.Session{ID: "s1", Ticket: "t"}, ExecOptions{Command: "df -h", Out: &out, Notices: &out}).run(context.Background())

	if err != nil || result.ExitCode != 3 || out.String() != "/dev/sda1 40%\n" {
		t.Fatalf("result %+v, err %v, output %q", result, err, out.String())
	}
	if gw.sent[1]["data"] != "df -h\r" || gw.sent[2]["type"] != "end" {
		t.Errorf("sent %v", gw.sent)
	}
}

func TestExecRefusesAShellWithoutIntegration(t *testing.T) {
	gw := newFakeExecGateway(sessionMessage(gateway.Message{Type: gateway.TypeAttached}))

	_, err := newExecution(gw, api.Session{ID: "s1"}, ExecOptions{Command: "id"}).run(context.Background())

	if err == nil || !strings.Contains(err.Error(), "needs bash") {
		t.Errorf("err = %v", err)
	}
}

func TestATimeoutInterruptsTheCommand(t *testing.T) {
	gw := newFakeExecGateway(sessionMessage(gateway.Message{Type: gateway.TypeAttached, ShellIntegration: true}), output("\x1b]133;C\x07"))
	go func() {
		time.Sleep(50 * time.Millisecond)
		gw.messages <- output("^C\r\n\x1b]133;D;130\x07")
	}()

	result, err := newExecution(gw, api.Session{ID: "s1"}, ExecOptions{Command: "sleep 100", Out: &strings.Builder{}, Timeout: 10 * time.Millisecond}).run(context.Background())

	if err != nil || result.ExitCode != ExitTimeout || gw.sent[2]["data"] != "\x03" {
		t.Errorf("result %+v, err %v, sent %v", result, err, gw.sent)
	}
}

func TestInputIsSentOnceTheCommandRuns(t *testing.T) {
	gw := newFakeExecGateway(
		sessionMessage(gateway.Message{Type: gateway.TypeAttached, ShellIntegration: true}),
		output("\x1b]133;C\x07\x1b]133;S\x07"),
		output("\x1b]133;D;0\x07"),
	)

	_, err := newExecution(gw, api.Session{ID: "s1"}, ExecOptions{Command: "psql", Stdin: strings.NewReader("select 1;"), Out: &strings.Builder{}}).run(context.Background())

	typed := gw.sent[1]["data"].(string)
	if err != nil || !strings.HasPrefix(typed, "stty -echo") || gw.sent[2]["data"] != "select 1;" || gw.sent[3]["data"] != "\x04\x04" {
		t.Errorf("err %v, sent %v", err, gw.sent)
	}
}

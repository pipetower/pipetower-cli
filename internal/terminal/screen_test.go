package terminal

import (
	"strings"
	"testing"
)

func TestNormalScreenIsNotLeftOnExit(t *testing.T) {
	s := &altScreen{}

	s.track("$ sudo pwd\r\n/home/js\r\n$ exit\r\n")

	if s.leave() != "" {
		t.Errorf("leave = %q", s.leave())
	}
}

func TestAltScreenLeftOnByAProgramIsLeftOnExit(t *testing.T) {
	s := &altScreen{}

	s.track("$ vim\r\n\x1b[?1049h\x1b[H~")

	if s.leave() != leaveAltScreen {
		t.Errorf("leave = %q", s.leave())
	}
}

func TestLastSwitchOfTheAltScreenCounts(t *testing.T) {
	s := &altScreen{}

	s.track("\x1b[?1049h~\x1b[?104")
	s.track("9l$ ")

	if s.on {
		t.Error("the alternate screen is still on")
	}
}

func TestModeResetDoesNotLeaveTheAltScreen(t *testing.T) {
	if strings.Contains(resetModes, "1049") {
		t.Errorf("resetModes = %q", resetModes)
	}
}

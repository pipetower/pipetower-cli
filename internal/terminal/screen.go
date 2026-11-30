package terminal

import "strings"

// leaveAltScreen switches back from the alternate screen to the normal one.
const leaveAltScreen = "\x1b[?1049l"

// altScreenSequences switch the alternate screen on (true) or off (false).
var altScreenSequences = map[string]bool{
	"\x1b[?1049h": true, "\x1b[?1049l": false,
	"\x1b[?1047h": true, "\x1b[?1047l": false,
	"\x1b[?47h": true, "\x1b[?47l": false,
}

// altScreen tracks from the session output whether a full-screen program left the alternate screen on.
// It is only left on exit then: leaving it otherwise restores a cursor which was never saved, and many
// terminals move the cursor to the top of the window.
type altScreen struct {
	on bool
	// tail keeps the end of the previous output, for sequences which span two chunks.
	tail string
}

// track takes the last switch of the alternate screen in the output.
func (s *altScreen) track(output string) {
	text := s.tail + output
	last := -1
	for sequence, on := range altScreenSequences {
		if i := strings.LastIndex(text, sequence); i > last {
			last, s.on = i, on
		}
	}
	s.tail = text[max(0, len(text)-len(leaveAltScreen)+1):]
}

// leave is the sequence which restores the normal screen on exit, if needed.
func (s *altScreen) leave() string {
	if s.on {
		return leaveAltScreen
	}
	return ""
}

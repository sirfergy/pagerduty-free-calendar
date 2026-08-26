package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestTransformCalendarForcesFreeAvailability(t *testing.T) {
	input := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"BEGIN:VEVENT",
		"UID:first",
		"TRANSP;X-SOURCE=PAGERDUTY:OPAQUE",
		"X-MICROSOFT-CDO-BUSYSTATUS:BUSY",
		"X-MICROSOFT-CDO-INTENDEDSTATUS:OOF",
		"SUMMARY:Primary on-call",
		"BEGIN:VALARM",
		"X-MICROSOFT-CDO-BUSYSTATUS:BUSY",
		"DESCRIPTION:X-MICROSOFT-CDO-BUSYSTATUS:BUSY",
		"END:VALARM",
		"END:VEVENT",
		"BEGIN:VEVENT",
		"UID:second",
		"SUMMARY:Secondary on-call",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n") + "\r\n"

	output, err := transformCalendar([]byte(input))
	if err != nil {
		t.Fatalf("transformCalendar() error = %v", err)
	}
	unfolded, err := unfoldLines(output)
	if err != nil {
		t.Fatalf("unfoldLines() error = %v", err)
	}
	joined := strings.Join(unfolded, "\n")

	if got := countExactLine(unfolded, "TRANSP:TRANSPARENT"); got != 2 {
		t.Fatalf("TRANSP:TRANSPARENT count = %d, want 2\n%s", got, joined)
	}
	if got := countExactLine(unfolded, "X-MICROSOFT-CDO-BUSYSTATUS:FREE"); got != 2 {
		t.Fatalf("BUSYSTATUS:FREE count = %d, want 2\n%s", got, joined)
	}
	if got := countExactLine(unfolded, "X-MICROSOFT-CDO-INTENDEDSTATUS:FREE"); got != 2 {
		t.Fatalf("INTENDEDSTATUS:FREE count = %d, want 2\n%s", got, joined)
	}
	if got := countExactLine(unfolded, "TRANSP;X-SOURCE=PAGERDUTY:OPAQUE"); got != 0 {
		t.Fatalf("top-level TRANSP property survived\n%s", joined)
	}
	if got := countExactLine(unfolded, "X-MICROSOFT-CDO-INTENDEDSTATUS:OOF"); got != 0 {
		t.Fatalf("top-level intended status survived\n%s", joined)
	}
	if got := countExactLine(unfolded, "X-MICROSOFT-CDO-BUSYSTATUS:BUSY"); got != 1 {
		t.Fatalf("nested VALARM busy status count = %d, want 1\n%s", got, joined)
	}
	if !strings.Contains(joined, "DESCRIPTION:X-MICROSOFT-CDO-BUSYSTATUS:BUSY") {
		t.Fatalf("nested VALARM property changed\n%s", joined)
	}
}

func countExactLine(lines []string, target string) int {
	count := 0
	for _, line := range lines {
		if line == target {
			count++
		}
	}
	return count
}

func TestTransformCalendarUnfoldsAndRefoldsUTF8(t *testing.T) {
	description := "DESCRIPTION:" + strings.Repeat("é", 50)
	input := "BEGIN:VCALENDAR\nBEGIN:VEVENT\nUID:folded\n" +
		description[:70] + "\n " + description[70:] +
		"\nEND:VEVENT\nEND:VCALENDAR\n"

	output, err := transformCalendar([]byte(input))
	if err != nil {
		t.Fatalf("transformCalendar() error = %v", err)
	}
	if !bytes.HasSuffix(output, []byte("\r\n")) {
		t.Fatal("output does not end with CRLF")
	}
	for _, line := range bytes.Split(bytes.TrimSuffix(output, []byte("\r\n")), []byte("\r\n")) {
		if len(line) > 75 {
			t.Fatalf("folded line is %d bytes, want <= 75: %q", len(line), line)
		}
	}

	unfolded, err := unfoldLines(output)
	if err != nil {
		t.Fatalf("unfoldLines() error = %v", err)
	}
	if !strings.Contains(strings.Join(unfolded, "\n"), description) {
		t.Fatal("UTF-8 description changed while folding")
	}
}

func TestTransformCalendarAllowsEmptyCalendar(t *testing.T) {
	input := "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//PagerDuty//EN\r\nEND:VCALENDAR\r\n"
	output, err := transformCalendar([]byte(input))
	if err != nil {
		t.Fatalf("transformCalendar() error = %v", err)
	}
	if string(output) != input {
		t.Fatalf("empty calendar changed:\n%s", output)
	}
}

func TestTransformCalendarRejectsMalformedCalendars(t *testing.T) {
	tests := map[string]string{
		"html":        "<html>login required</html>",
		"bad nesting": "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VCALENDAR\r\n",
	}
	for name, input := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := transformCalendar([]byte(input)); err == nil {
				t.Fatal("transformCalendar() error = nil, want malformed calendar error")
			}
		})
	}
}

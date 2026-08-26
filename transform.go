package main

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

var errMalformedCalendar = errors.New("malformed calendar")

func transformCalendar(input []byte) ([]byte, error) {
	lines, err := unfoldLines(input)
	if err != nil {
		return nil, errMalformedCalendar
	}

	if len(lines) == 0 ||
		!strings.EqualFold(lines[0], "BEGIN:VCALENDAR") ||
		!strings.EqualFold(lines[len(lines)-1], "END:VCALENDAR") {
		return nil, errMalformedCalendar
	}

	output := make([]string, 0, len(lines)+4)
	stack := make([]string, 0, 4)

	for _, line := range lines {
		name := propertyName(line)
		switch name {
		case "BEGIN":
			component, ok := componentName(line)
			if !ok || component == "" {
				return nil, errMalformedCalendar
			}
			if component == "VEVENT" && slices.Contains(stack, "VEVENT") {
				return nil, errMalformedCalendar
			}
			stack = append(stack, component)
			output = append(output, line)
			if component == "VEVENT" {
				output = append(output,
					"TRANSP:TRANSPARENT",
					"X-MICROSOFT-CDO-BUSYSTATUS:FREE",
					"X-MICROSOFT-CDO-INTENDEDSTATUS:FREE",
				)
			}
		case "END":
			component, ok := componentName(line)
			if !ok || len(stack) == 0 || stack[len(stack)-1] != component {
				return nil, errMalformedCalendar
			}
			output = append(output, line)
			stack = stack[:len(stack)-1]
		case "TRANSP", "X-MICROSOFT-CDO-BUSYSTATUS", "X-MICROSOFT-CDO-INTENDEDSTATUS":
			if len(stack) > 0 && stack[len(stack)-1] == "VEVENT" {
				continue
			}
			output = append(output, line)
		default:
			output = append(output, line)
		}
	}

	if len(stack) != 0 {
		return nil, errMalformedCalendar
	}

	var result bytes.Buffer
	for _, line := range output {
		writeFoldedLine(&result, line)
		result.WriteString("\r\n")
	}
	return result.Bytes(), nil
}

func unfoldLines(input []byte) ([]string, error) {
	input = bytes.TrimPrefix(input, []byte{0xEF, 0xBB, 0xBF})
	if !utf8.Valid(input) || bytes.IndexByte(input, 0) >= 0 {
		return nil, errMalformedCalendar
	}

	normalized := strings.ReplaceAll(string(input), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	physical := strings.Split(normalized, "\n")

	logical := make([]string, 0, len(physical))
	for _, line := range physical {
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			if len(logical) == 0 {
				return nil, errMalformedCalendar
			}
			logical[len(logical)-1] += line[1:]
			continue
		}
		if line == "" {
			continue
		}
		logical = append(logical, line)
	}
	return logical, nil
}

func propertyName(line string) string {
	index := strings.IndexAny(line, ";:")
	if index < 0 {
		return strings.ToUpper(line)
	}
	return strings.ToUpper(line[:index])
}

func componentName(line string) (string, bool) {
	_, value, ok := strings.Cut(line, ":")
	if !ok {
		return "", false
	}
	return strings.ToUpper(strings.TrimSpace(value)), true
}

func writeFoldedLine(output *bytes.Buffer, line string) {
	limit := 75
	for len(line) > limit {
		split := limit
		for !utf8.RuneStart(line[split]) {
			split--
		}
		output.WriteString(line[:split])
		output.WriteString("\r\n ")
		line = line[split:]
		limit = 74
	}
	output.WriteString(line)
}

package sse

import (
	"bufio"
	"io"
	"strings"
)

type Event struct {
	Name string
	Data string
}

// Read parses the SSE fields needed by the providers. It supports multi-line
// data fields and lines larger than bufio.Scanner's default token limit.
func Read(reader io.Reader, onEvent func(Event) error) error {
	buffered := bufio.NewReader(reader)
	var eventName string
	var dataLines []string
	hasData := false

	dispatch := func() error {
		if !hasData && eventName == "" {
			return nil
		}
		if err := onEvent(Event{Name: eventName, Data: strings.Join(dataLines, "\n")}); err != nil {
			return err
		}
		eventName = ""
		dataLines = dataLines[:0]
		hasData = false
		return nil
	}

	for {
		line, err := buffered.ReadString('\n')
		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")

		if line == "" {
			if dispatchErr := dispatch(); dispatchErr != nil {
				return dispatchErr
			}
		} else if !strings.HasPrefix(line, ":") {
			field, value, found := strings.Cut(line, ":")
			if found && strings.HasPrefix(value, " ") {
				value = strings.TrimPrefix(value, " ")
			}
			if !found {
				field, value = line, ""
			}
			switch field {
			case "event":
				eventName = value
			case "data":
				dataLines = append(dataLines, value)
				hasData = true
			}
		}

		if err != nil {
			if err == io.EOF {
				return dispatch()
			}
			return err
		}
	}
}

package sse

import (
	"strings"
	"testing"
)

func TestReadSupportsNamedMultiLineDataAndEOF(t *testing.T) {
	input := ": keep-alive\nevent: sample\ndata: first\ndata: second"
	var events []Event
	if err := Read(strings.NewReader(input), func(event Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Name != "sample" || events[0].Data != "first\nsecond" {
		t.Fatalf("unexpected events: %#v", events)
	}
}

package logctx

import (
	"testing"
	"time"
)

func TestEventFormat(t *testing.T) {
	ts := time.Date(2026, 1, 31, 12, 34, 56, 123456789, time.UTC)
	tsShort := time.Date(2026, 1, 31, 12, 34, 56, 43, time.UTC)
	tsLong := time.Date(2026, 1, 31, 12, 34, 56, 39859, time.UTC)
	tests := []struct {
		name   string
		event  Event
		expect string
	}{
		{
			name: "all fields",
			event: Event{
				Timestamp: ts,
				Severity:  "Info",
				Tags:      []string{"tag1", "tag2"},
				Message:   "hello world",
			},
			expect: "[2026-01-31T12:34:56.123456789Z] [tag1/tag2] [Info] hello world",
		},
		{
			name: "all fields except message",
			event: Event{
				Timestamp: ts,
				Severity:  "Info",
				Tags:      []string{"tag1", "tag2"},
				Message:   "",
			},
			expect: "[2026-01-31T12:34:56.123456789Z] [tag1/tag2] [Info]",
		},
		{
			name: "no tags",
			event: Event{
				Timestamp: ts,
				Severity:  "Warn",
				Message:   "something happened",
			},
			expect: "[2026-01-31T12:34:56.123456789Z] [Warn] something happened",
		},
		{
			name: "no severity",
			event: Event{
				Timestamp: ts,
				Tags:      []string{"tag"},
				Message:   "just a message",
			},
			expect: "[2026-01-31T12:34:56.123456789Z] [tag] just a message",
		},
		{
			name: "short timestamp padded",
			event: Event{
				Timestamp: tsShort,
				Tags:      []string{"tag"},
				Message:   "just a message",
			},
			expect: "[2026-01-31T12:34:56.000000043Z] [tag] just a message",
		},
		{
			name: "long timestamp padded",
			event: Event{
				Timestamp: tsLong,
				Tags:      []string{"tag"},
				Message:   "just a message",
			},
			expect: "[2026-01-31T12:34:56.000039859Z] [tag] just a message",
		},
		{
			name: "only message",
			event: Event{
				Message: "bare message",
			},
			expect: "bare message",
		},
		{
			name:   "empty event",
			event:  Event{},
			expect: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.event.Format()
			if got != tt.expect {
				t.Errorf("\ngot  %q\nwant %q", got, tt.expect)
			}
		})
	}
}

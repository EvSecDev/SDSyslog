package beats

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sdsyslog/internal/global"
	"sdsyslog/internal/iomodules"
	"sdsyslog/pkg/protocol"
	"strings"
	"syscall"

	lumberjack "github.com/elastic/go-lumber/client/v2"
)

// Writes log message and associated metadata to configured beats server
func (mod *OutModule) Write(ctx context.Context, msg *protocol.Payload) (logsSent int, err error) {
	if mod == nil {
		return
	}
	err = iomodules.ValidateExternalMessage(msg)
	if err != nil {
		err = fmt.Errorf("illegal message: %w", err)
		return
	}

	customFields := make(map[string]any)
	for key, value := range msg.CustomFields {
		key = strings.TrimPrefix(key, "_") // Remove journal internal fields prefix
		customFields[key] = value
	}

	fields := map[string]any{
		// Minimum required fields

		// Explicit format with fixed 3-digit milliseconds.
		// Go default JSON marshaling of time.Time (RFC3339Nano) omits fractional seconds when they are zero.
		// Producing a timestamp like "2026-12-03T22:09:24Z" (at exact 0 sub-second) would be rejected.
		"@timestamp": msg.Timestamp.UTC().Format("2006-01-02T15:04:05.000Z07:00"),
		"message":    string(msg.Data),

		// Common fields
		"host": map[string]any{
			"name":     msg.Hostname,
			"hostname": msg.Hostname,
			"id":       msg.HostID,
			"ip":       msg.RemoteIP,
		},
		"agent": map[string]any{
			"name": msg.Hostname, // Treated as remote host name for some parsers
			// Meta fields identifying sdsyslog daemon itself
			"program": global.ProgBaseName,
			"version": global.ProgVersion,
			"type":    "filebeat",
			"pid":     os.Getpid(),
		},

		// Custom fields written to syslog namespace
		"log": map[string]any{
			"id":     msg.MsgID,
			"syslog": customFields,
		},
	}
	events := []any{fields}

	for range mod.maxSendRetries {
		logsSent, err = mod.sink.Send(events)
		if err == nil {
			break
		}

		// Retryable errors
		if errors.Is(err, syscall.EPIPE) ||
			errors.Is(err, os.ErrDeadlineExceeded) {
			// Re-open connection
			_ = mod.sink.Close()
			mod.sink, err = lumberjack.SyncDial(mod.endpoint, mod.compression, mod.timeout)
			if err != nil {
				err = fmt.Errorf("failed re-connection to beats server after remote ended the connection: %w", err)
				return
			}
			continue
		}

		// Fatal Error
		return
	}
	return
}

// No-op (for now) - satisfies common type
func (mod *OutModule) FlushBuffer() (flushedCnt int, err error) {
	return
}

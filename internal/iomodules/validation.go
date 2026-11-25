package iomodules

import (
	"fmt"
	"sdsyslog/internal/heartbeats"
	"sdsyslog/pkg/protocol"
)

// Checks for and removes and parts of a message that are internal-only-use
func SanitizeExternalMessage(message *protocol.Message) {
	_, hasHeartbeatKey := message.Fields[heartbeats.CtxKeyID]
	if hasHeartbeatKey {
		delete(message.Fields, heartbeats.CtxKeyID)
	}
}

// Checks a new message and ensures it meets validation requirements for iomodule inputs/outputs.
func ValidateExternalMessage(message *protocol.Payload) (err error) {
	for key := range message.CustomFields {
		if key == heartbeats.CtxKeyID {
			err = fmt.Errorf("use of internal context key name (heartbeats) '%s'", heartbeats.CtxKeyID)
			return
		}
	}
	return
}

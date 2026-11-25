package journald

import (
	"bufio"
	"errors"
	"io"
	"os"
	"runtime/debug"
	"sdsyslog/internal/iomodules"
	"sdsyslog/internal/logctx"
	"strings"
)

func (mod *InModule) reader() {
	defer mod.wg.Done()
	ctx := mod.ctx

	reader := bufio.NewReader(mod.sink)

	var iter uint64
	const refreshMask = 1024 - 1

	for {
		select {
		case <-ctx.Done():
			readPosition := mod.getCurrentReadPosition()
			err := savePosition(readPosition, mod.stateFile)
			if err != nil {
				logctx.LogStdErr(ctx,
					"failed to save position in journal source: %w\n", err)
			}
			return
		default:
		}

		func() {
			// Record panics and continue working
			defer func() {
				if fatalError := recover(); fatalError != nil {
					stack := debug.Stack()
					logctx.LogStdErr(ctx,
						"panic in journal reader worker thread: %v\n%s", fatalError, stack)
				}
			}()

			var err error

			// Signal startup success
			mod.readyOnce.Do(func() {
				close(mod.readerReady)
			})

			// Grab an entry from journal
			fields, err := extractEntry(reader)
			if err != nil {
				if err.Error() == "encountered empty entry" && ctx.Err() != nil {
					// Shutdown
					return
				}
				if errors.Is(err, os.ErrClosed) && ctx.Err() != nil {
					// Shutdown
					return
				}
				logctx.LogStdErr(ctx,
					"error reading journal output: %w\n", err)
				return
			}
			if len(fields) == 0 {
				return
			}

			// Mark current cursor after successful entry retrieval
			readPosition, fieldPresent := fields["__CURSOR"]
			if !fieldPresent {
				logctx.LogStdErr(ctx,
					"failed cursor extraction\n")
			} else {
				mod.setCurrentReadPosition(readPosition)
			}

			// Parse and retrieve fields we need
			msg, err := parseFields(fields, mod.localHostname)
			if err != nil {
				if errors.Is(err, io.EOF) {
					return
				}
				logctx.LogStdErr(ctx,
					"field parse error: %w\n", err)
				return
			}
			mod.metrics.LinesRead.Add(1)

			// Clean message to ensure it contains no reserved internal-use-only parts
			iomodules.SanitizeExternalMessage(msg)

			msg.Fields[iomodules.CtxKey] = strings.Join(logctx.GetTagList(ctx), "/")

			if len(mod.filters) > 0 {
				for _, filter := range mod.filters {
					msgMatches := filter.Match(msg)
					if msgMatches {
						// First filter match wins - drop message
						return
					}
				}
			}

			mod.outbox.PushBlocking(ctx, msg, msg.Size())
			mod.metrics.Success.Add(1)

			// Local hostname periodic refresh
			iter++
			if iter&refreshMask == 0 {
				newName, err := os.Hostname()
				if err == nil && newName != mod.localHostname {
					mod.localHostname = newName
				} else if err != nil {
					logctx.LogStdWarn(ctx, "failed to refresh current local hostname: %w\n", err)
				}
			}
		}()
	}
}

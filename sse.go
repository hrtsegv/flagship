package flagship

import (
	"bufio"
	"fmt"
	"strings"
)

// Allow for JSON escaping of the environment and flag keys, which are each
// supplied in a separate mutation request capped at 1 MiB.
const maxSSEFrameBytes = 16 << 20

// sseFrame is one parsed Server-Sent Events frame: its event type and
// data. A comment-only frame (a heartbeat, or any line starting with ":")
// comes back with both fields empty, which callers treat as a no-op.
//
// The id field is intentionally not parsed: the SDK doesn't need to track
// it between frames, only send something back as Last-Event-ID on the
// next connection -- and the client's own currently-applied version is
// exactly that, and more precise than the last raw id read off the wire
// when a version-gap recovery happened mid-stream (see connectAndStream).
type sseFrame struct {
	event string
	data  string
}

// readSSEFrame reads one Server-Sent Events frame: a run of "field: value"
// lines terminated by a blank line.
func readSSEFrame(r *bufio.Reader) (sseFrame, error) {
	var frame sseFrame
	var data strings.Builder
	hasData := false
	remaining := maxSSEFrameBytes
	for {
		line, err := readSSELine(r, &remaining)
		if err != nil {
			return sseFrame{}, err
		}
		line = strings.TrimRight(line, "\r\n")

		switch {
		case line == "":
			frame.data = data.String()
			return frame, nil
		case strings.HasPrefix(line, ":"):
			// Comment or heartbeat; ignore.
		case strings.HasPrefix(line, "event:"):
			frame.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if hasData {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			hasData = true
		}
	}
}

// ReadSlice keeps even a line with no delimiter bounded by the frame budget.
func readSSELine(r *bufio.Reader, remaining *int) (string, error) {
	var line strings.Builder
	for {
		part, err := r.ReadSlice('\n')
		*remaining -= len(part)
		if *remaining < 0 {
			return "", fmt.Errorf("flagship: SSE frame exceeds %d bytes", maxSSEFrameBytes)
		}
		switch err {
		case nil:
			line.Write(part)
			return line.String(), nil
		case bufio.ErrBufferFull:
			line.Write(part)
		default:
			return "", err
		}
	}
}

package logs

import (
	"fmt"
	"strconv"
	"time"
	"unicode/utf8"
)

// Record contains the logical fields shared by the basic log formatters.
type Record struct {
	Timestamp   time.Time
	Level       string
	Service     string
	Message     string
	TraceID     string
	SpanID      string
	Sequence    uint64
	HasSequence bool
}

// Formatter appends one complete log body to a worker-owned buffer.
type Formatter interface {
	Format(dst []byte, record Record) ([]byte, error)
}

// JSON produces compact JSON without a trailing line separator.
type JSON struct{}

func (JSON) Format(dst []byte, r Record) ([]byte, error) {
	dst = append(dst, `{"timestamp":"`...)
	dst = r.Timestamp.UTC().AppendFormat(dst, time.RFC3339Nano)
	dst = append(dst, `","level":`...)
	dst = appendJSONString(dst, r.Level)
	dst = append(dst, `,"service":`...)
	dst = appendJSONString(dst, r.Service)
	dst = append(dst, `,"message":`...)
	dst = appendJSONString(dst, r.Message)
	if r.TraceID != "" {
		dst = append(dst, `,"trace_id":`...)
		dst = appendJSONString(dst, r.TraceID)
	}
	if r.SpanID != "" {
		dst = append(dst, `,"span_id":`...)
		dst = appendJSONString(dst, r.SpanID)
	}
	if r.HasSequence {
		dst = append(dst, `,"sequence":`...)
		dst = strconv.AppendUint(dst, r.Sequence, 10)
	}
	return append(dst, '}'), nil
}

func appendJSONString(dst []byte, value string) []byte {
	const hex = "0123456789abcdef"
	dst = append(dst, '"')
	start := 0
	for i := 0; i < len(value); {
		c := value[i]
		switch {
		case c >= utf8.RuneSelf:
			r, size := utf8.DecodeRuneInString(value[i:])
			if r != utf8.RuneError || size != 1 {
				i += size
				continue
			}
			dst = append(dst, value[start:i]...)
			dst = append(dst, "\\ufffd"...)
		case c == '"' || c == '\\':
			dst = append(dst, value[start:i]...)
			dst = append(dst, '\\', c)
		case c < ' ':
			dst = append(dst, value[start:i]...)
			dst = append(dst, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
		default:
			i++
			continue
		}
		i++
		start = i
	}
	dst = append(dst, value[start:]...)
	return append(dst, '"')
}

// Plain writes a timestamp, severity and message as one logical log body.
type Plain struct{}

func (Plain) Format(dst []byte, r Record) ([]byte, error) {
	dst = r.Timestamp.UTC().AppendFormat(dst, time.RFC3339Nano)
	dst = append(dst, ' ')
	dst = append(dst, r.Level...)
	dst = append(dst, ' ')
	return append(dst, r.Message...), nil
}

// AppendMessage writes a synthetic message with a deterministic numeric identifier.
func AppendMessage(dst []byte, message string, id uint64) []byte {
	dst = append(dst, message...)
	dst = append(dst, " id="...)
	return strconv.AppendUint(dst, id, 10)
}

// AppendNDJSON appends one record and its delimiter using a JSON formatter.
func AppendNDJSON(dst []byte, r Record, maxRecordBytes int) ([]byte, error) {
	remaining := maxRecordBytes
	for _, field := range [...]string{r.Level, r.Service, r.Message, r.TraceID, r.SpanID} {
		if len(field) > remaining {
			return dst, fmt.Errorf("log record exceeds %d encoded bytes", maxRecordBytes)
		}
		remaining -= len(field)
	}
	offset := len(dst)
	formatted, err := (JSON{}).Format(dst, r)
	if err != nil {
		return dst, err
	}
	if len(formatted)-offset > maxRecordBytes {
		return formatted[:offset], fmt.Errorf("log record exceeds %d encoded bytes", maxRecordBytes)
	}
	return append(formatted, '\n'), nil
}

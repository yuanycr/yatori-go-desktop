package service

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// Keep platform wording and scalar types; never copy the whole server object
// into an exportable log (it may also contain session and monitoring data).
func receiptForLog(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "（空响应）"
	}
	if len(s) > 64<<10 {
		return fmt.Sprintf("（响应过大，%d 字节，未展开）", len(s))
	}
	if strings.HasPrefix(s, "<") {
		return fmt.Sprintf("（返回了 HTML/XML，%d 字节）", len(s))
	}
	if s[0] != '{' && s[0] != '[' {
		return receiptText(s)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &fields); err != nil {
		return fmt.Sprintf("（不是有效的 JSON 对象，%d 字节）", len(s))
	}
	visible := receiptFields(fields, "msg", "message", "status", "success", "result", "code", "error", "answerId", "stuStatus", "consumeMinutes")
	var monitor map[string]json.RawMessage
	if json.Unmarshal(fields["monitorparam"], &monitor) == nil && monitor != nil {
		if values := receiptFields(monitor, "questionId", "answer"); len(values) > 0 {
			visible["monitorparam"] = values
		}
	}
	b, _ := json.Marshal(visible)
	if len(visible) == 0 && len(fields) > 0 {
		return "（JSON 回执无可展示的状态字段）"
	}
	return string(b)
}

func receiptFields(fields map[string]json.RawMessage, keys ...string) map[string]any {
	out := make(map[string]any)
	for _, k := range keys {
		raw, ok := fields[k]
		if !ok || len(raw) == 0 {
			continue
		}
		switch raw[0] {
		case '"':
			var v string
			if json.Unmarshal(raw, &v) == nil {
				out[k] = receiptText(v)
			}
		case '{', '[':
			// Nested arbitrary payloads are not safe to publish.
		default:
			out[k] = raw
		}
	}
	return out
}

func receiptText(s string) string {
	s = RedactDiagnosticText(stripANSI(s))
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	r := []rune(s)
	if len(r) > 384 {
		return string(r[:384]) + "…（已截断）"
	}
	return s
}

package main

import (
	"bytes"
	"encoding/json"

	"github.com/justdoswift/sweet/sweet"
)

// skipJSONWS advances past JSON whitespace.
func skipJSONWS(b []byte, i int) int {
	for i < len(b) {
		switch b[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// skipJSONString skips a JSON string starting at b[i] == '"'. It returns the
// index just past the closing quote.
func skipJSONString(b []byte, i int) (int, bool) {
	if i >= len(b) || b[i] != '"' {
		return i, false
	}
	i++
	for i < len(b) {
		rel := bytes.IndexByte(b[i:], '"')
		if rel < 0 {
			return len(b), false
		}
		quote := i + rel
		if bs := bytes.IndexByte(b[i:quote], '\\'); bs >= 0 {
			i = i + bs + 2
			continue
		}
		return quote + 1, true
	}
	return len(b), false
}

// skipJSONValue skips one JSON value starting at b[i].
func skipJSONValue(b []byte, i int) (int, bool) {
	i = skipJSONWS(b, i)
	if i >= len(b) {
		return i, false
	}
	switch b[i] {
	case '"':
		return skipJSONString(b, i)
	case '{', '[':
		var stack [64]byte
		if b[i] == '{' {
			stack[0] = '}'
		} else {
			stack[0] = ']'
		}
		depth := 1
		i++
		for i < len(b) {
			c := b[i]
			switch c {
			case '"':
				next, ok := skipJSONString(b, i)
				if !ok {
					return next, false
				}
				i = next
			case '{':
				if depth >= len(stack) {
					return i, false
				}
				stack[depth] = '}'
				depth++
				i++
			case '[':
				if depth >= len(stack) {
					return i, false
				}
				stack[depth] = ']'
				depth++
				i++
			case '}', ']':
				if depth == 0 || c != stack[depth-1] {
					return i, false
				}
				depth--
				i++
				if depth == 0 {
					return i, true
				}
			default:
				i++
			}
		}
		return i, false
	default:
		start := i
		for i < len(b) {
			c := b[i]
			if c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\n' || c == '\r' {
				break
			}
			i++
		}
		return i, i > start
	}
}

// parseMessageRolePrefix extracts the role from the top-level message object
// near the start of a session JSONL line. It tolerates a truncated prefix.
func parseMessageRolePrefix(prefix []byte) string {
	b := bytes.TrimSpace(prefix)
	if len(b) < 2 || b[0] != '{' {
		return ""
	}
	i := skipJSONWS(b, 1)
	for i < len(b) {
		if b[i] == '}' || b[i] != '"' {
			return ""
		}
		kend, ok := skipJSONString(b, i)
		if !ok {
			return ""
		}
		var key string
		if json.Unmarshal(b[i:kend], &key) != nil {
			return ""
		}
		i = skipJSONWS(b, kend)
		if i >= len(b) || b[i] != ':' {
			return ""
		}
		i = skipJSONWS(b, i+1)
		if key == "message" {
			if i >= len(b) || b[i] != '{' {
				return ""
			}
			return parseObjectRolePrefix(b[i:])
		}
		next, ok := skipJSONValue(b, i)
		if !ok {
			return ""
		}
		i = skipJSONWS(b, next)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
		}
	}
	return ""
}

func parseObjectRolePrefix(b []byte) string {
	if len(b) < 2 || b[0] != '{' {
		return ""
	}
	i := skipJSONWS(b, 1)
	for i < len(b) {
		if b[i] == '}' || b[i] != '"' {
			return ""
		}
		kend, ok := skipJSONString(b, i)
		if !ok {
			return ""
		}
		var key string
		if json.Unmarshal(b[i:kend], &key) != nil {
			return ""
		}
		i = skipJSONWS(b, kend)
		if i >= len(b) || b[i] != ':' {
			return ""
		}
		i = skipJSONWS(b, i+1)
		if key == "role" {
			if i >= len(b) || b[i] != '"' {
				return ""
			}
			rend, ok := skipJSONString(b, i)
			if !ok {
				return ""
			}
			var role string
			if json.Unmarshal(b[i:rend], &role) != nil {
				return ""
			}
			return role
		}
		next, ok := skipJSONValue(b, i)
		if !ok {
			return ""
		}
		i = skipJSONWS(b, next)
		if i < len(b) && b[i] == ',' {
			i = skipJSONWS(b, i+1)
		}
	}
	return ""
}

// parseSessionMetaPrefix extracts top-level type, id and parentId from the
// beginning of a session JSONL line without parsing the whole (possibly
// multi-megabyte) message payload. It returns ok=false when the three fields
// are not all present in prefix, so the caller can fall back to a full parse.
func parseSessionMetaPrefix(prefix []byte) (typ, id, parentID string, ok bool) {
	dec := json.NewDecoder(bytes.NewReader(prefix))
	tok, err := dec.Token()
	if err != nil {
		return "", "", "", false
	}
	if d, isDelim := tok.(json.Delim); !isDelim || d != '{' {
		return "", "", "", false
	}
	var gotType, gotID, gotParent bool
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return "", "", "", false
		}
		key, isStr := keyTok.(string)
		if !isStr {
			return "", "", "", false
		}
		switch key {
		case "type":
			if err := dec.Decode(&typ); err != nil {
				return "", "", "", false
			}
			gotType = true
		case "id":
			if err := dec.Decode(&id); err != nil {
				return "", "", "", false
			}
			gotID = true
		case "parentId":
			var p *string
			if err := dec.Decode(&p); err != nil {
				return "", "", "", false
			}
			if p != nil {
				parentID = *p
			}
			gotParent = true
		default:
			var ignored json.RawMessage
			if err := dec.Decode(&ignored); err != nil {
				return "", "", "", false
			}
		}
		if gotType && gotID && gotParent {
			return typ, id, parentID, true
		}
	}
	return "", "", "", false
}

// topLevelMessageValue returns a slice of the top-level "message" value
// without copying it. Pi writes message as the final top-level field, so the
// value ends just before the wrapper's closing brace.
func topLevelMessageValue(line []byte) (json.RawMessage, bool) {
	trimmed := bytes.TrimSpace(line)
	n := len(trimmed)
	if n < 2 || trimmed[0] != '{' || trimmed[n-1] != '}' || trimmed[n-2] != '}' {
		return nil, false
	}
	i := 1
	for {
		i = skipJSONWS(trimmed, i)
		if i >= n || trimmed[i] != '"' {
			return nil, false
		}
		keyStart := i
		keyEnd, ok := skipJSONString(trimmed, i)
		if !ok {
			return nil, false
		}
		key := trimmed[keyStart+1 : keyEnd-1]
		if bytes.IndexByte(key, '\\') >= 0 {
			return nil, false
		}
		i = skipJSONWS(trimmed, keyEnd)
		if i >= n || trimmed[i] != ':' {
			return nil, false
		}
		i = skipJSONWS(trimmed, i+1)
		if i >= n {
			return nil, false
		}
		if bytes.Equal(key, []byte("message")) {
			return json.RawMessage(trimmed[i : n-1]), true
		}
		end, ok := skipJSONValue(trimmed, i)
		if !ok {
			return nil, false
		}
		i = skipJSONWS(trimmed, end)
		if i < n && trimmed[i] == ',' {
			i++
			continue
		}
		return nil, false
	}
}

// scanHistoryMessage parses the top-level fields history replay uses while
// leaving content/details/nestedCalls as slices of data instead of copying
// them into fresh RawMessage buffers.
func scanHistoryMessage(data []byte) (historyMessage, bool) {
	var m historyMessage
	i := skipJSONWS(data, 0)
	if i >= len(data) || data[i] != '{' {
		return m, false
	}
	i++
	for {
		i = skipJSONWS(data, i)
		if i >= len(data) {
			return m, false
		}
		if data[i] == '}' {
			rest := skipJSONWS(data, i+1)
			return m, rest == len(data)
		}
		if data[i] != '"' {
			return m, false
		}
		keyStart := i
		keyEnd, ok := skipJSONString(data, i)
		if !ok {
			return m, false
		}
		key := data[keyStart+1 : keyEnd-1]
		if bytes.IndexByte(key, '\\') >= 0 {
			return m, false
		}
		i = skipJSONWS(data, keyEnd)
		if i >= len(data) || data[i] != ':' {
			return m, false
		}
		valStart := skipJSONWS(data, i+1)
		if valStart >= len(data) {
			return m, false
		}
		valEnd, ok := skipJSONValue(data, valStart)
		if !ok {
			return m, false
		}
		val := data[valStart:valEnd]
		switch {
		case bytes.Equal(key, []byte("role")):
			if err := json.Unmarshal(val, &m.Role); err != nil {
				return m, false
			}
		case bytes.Equal(key, []byte("stopReason")):
			if err := json.Unmarshal(val, &m.StopReason); err != nil {
				return m, false
			}
		case bytes.Equal(key, []byte("content")):
			m.Content = json.RawMessage(val)
		case bytes.Equal(key, []byte("toolCallId")):
			if err := json.Unmarshal(val, &m.ToolCallID); err != nil {
				return m, false
			}
		case bytes.Equal(key, []byte("toolName")):
			if err := json.Unmarshal(val, &m.ToolName); err != nil {
				return m, false
			}
		case bytes.Equal(key, []byte("details")):
			m.Details = json.RawMessage(val)
		case bytes.Equal(key, []byte("nestedCalls")):
			m.NestedCalls = json.RawMessage(val)
		case bytes.Equal(key, []byte("isError")):
			if err := json.Unmarshal(val, &m.IsError); err != nil {
				return m, false
			}
		case bytes.Equal(key, []byte("usage")):
			if !bytes.Equal(val, []byte("null")) {
				var u sweet.Usage
				if err := json.Unmarshal(val, &u); err != nil {
					return m, false
				}
				m.Usage = &u
			}
		}
		i = skipJSONWS(data, valEnd)
		if i >= len(data) {
			return m, false
		}
		if data[i] == ',' {
			i++
			continue
		}
		if data[i] == '}' {
			rest := skipJSONWS(data, i+1)
			return m, rest == len(data)
		}
		return m, false
	}
}

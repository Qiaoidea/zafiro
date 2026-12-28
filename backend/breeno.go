package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

const memoryPrefix = "breeno_memory_"

var selectionID = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

func scopeFor(id string, tools []string) string {
	if v, ok := devices.Load(id); ok && v.(*device).window > 0 && v.(*device).ready.Load() {
		return v.(*device).selection
	}
	for _, t := range tools {
		if strings.HasPrefix(t, memoryPrefix) || controls[t] != "" {
			if v, ok := devices.Load(id); ok && v.(*device).ready.Load() {
				return v.(*device).selection
			}
			return ""
		}
	}
	return ""
}

func scopedTools(tools []string) bool {
	for _, t := range tools {
		if strings.HasPrefix(t, memoryPrefix) || controls[t] != "" {
			return true
		}
	}
	return false
}

func inputSchema(tool string) fields {
	if controls[tool] != "" {
		return controlSchema(tool)
	}
	props := fields{}
	schema := fields{"type": "object", "properties": props, "additionalProperties": false}
	var key string
	id := fields{"type": "string", "pattern": selectionID.String()}
	switch tool {
	case memoryPrefix + "search":
		key = "query"
		props[key] = fields{"type": "string", "minLength": 1, "maxLength": 128}
	case memoryPrefix + "detail":
		key = "id"
		props[key] = id
	case memoryPrefix + "export":
		key = "ids"
		props[key] = fields{"type": "array", "items": id, "minItems": 1, "maxItems": 5, "uniqueItems": true}
	default:
		return schema
	}
	schema["required"] = []string{key}
	return schema
}

func validInput(tool string, a fields) bool {
	if controls[tool] != "" {
		return validControl(tool, a)
	}
	if len(a) > 1 {
		return false
	}
	switch tool {
	case memoryPrefix + "search":
		q, _ := a["query"].(string)
		return strings.TrimSpace(q) != "" && len([]rune(q)) <= 128
	case memoryPrefix + "detail":
		id, _ := a["id"].(string)
		return selectionID.MatchString(id)
	case memoryPrefix + "export":
		ids, _ := a["ids"].([]any)
		if len(ids) < 1 || len(ids) > 5 {
			return false
		}
		seen := map[string]bool{}
		for _, v := range ids {
			id, _ := v.(string)
			if !selectionID.MatchString(id) || seen[id] {
				return false
			}
			seen[id] = true
		}
		return true
	}
	return len(a) == 0
}

func payload(tool string, args fields) []byte {
	if !strings.HasPrefix(tool, memoryPrefix) {
		return []byte(tool)
	}
	if args == nil {
		args = fields{}
	}
	b, _ := json.Marshal(fields{"tool": tool, "arguments": args})
	return b
}

package tool

import (
	"encoding/json"
	"strconv"
	"strings"
)

// CoerceArgsToSchema repairs arguments whose JSON type disagrees with the tool
// schema, a common model mistake: arrays/objects sent as JSON strings, numbers
// and booleans sent as strings. Fields not described by the schema are untouched.
func CoerceArgsToSchema(args string, params map[string]any) string {
	props, _ := params["properties"].(map[string]any)
	if len(props) == 0 {
		return args
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal([]byte(args), &obj) != nil {
		return args
	}
	changed := false
	for name, raw := range obj {
		schema, _ := props[name].(map[string]any)
		typ, _ := schema["type"].(string)
		var s string
		if typ == "" || typ == "string" || json.Unmarshal(raw, &s) != nil {
			continue
		}
		s = strings.TrimSpace(s)
		var fixed json.RawMessage
		switch typ {
		case "array", "object":
			if json.Valid([]byte(s)) && strings.HasPrefix(s, map[string]string{"array": "[", "object": "{"}[typ]) {
				fixed = json.RawMessage(s)
			}
		case "integer":
			if n, err := strconv.ParseInt(s, 10, 64); err == nil {
				fixed = json.RawMessage(strconv.FormatInt(n, 10))
			}
		case "number":
			if f, err := strconv.ParseFloat(s, 64); err == nil {
				fixed = json.RawMessage(strconv.FormatFloat(f, 'g', -1, 64))
			}
		case "boolean":
			if b, err := strconv.ParseBool(s); err == nil {
				fixed = json.RawMessage(strconv.FormatBool(b))
			}
		}
		if fixed != nil {
			obj[name] = fixed
			changed = true
		}
	}
	if !changed {
		return args
	}
	out, err := json.Marshal(obj)
	if err != nil {
		return args
	}
	return string(out)
}

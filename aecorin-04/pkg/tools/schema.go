package tools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
)

// This validator intentionally implements a documented, safe subset of JSON Schema:
// type, properties, required, additionalProperties, enum, minimum, maximum, minLength, maxLength.
func validateSchemaDocument(raw []byte) error {
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	if v["type"] != "object" {
		return fmt.Errorf("root schema type must be object")
	}
	return nil
}
func ValidateArguments(schema json.RawMessage, raw string) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var value map[string]any
	if err := dec.Decode(&value); err != nil {
		return nil, fmt.Errorf("arguments must be a JSON object: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing JSON data")
	}
	var spec map[string]any
	d := json.NewDecoder(bytes.NewReader(schema))
	d.UseNumber()
	if err := d.Decode(&spec); err != nil {
		return nil, err
	}
	if err := validateObject(spec, value, "arguments"); err != nil {
		return nil, err
	}
	return value, nil
}
func validateObject(spec, value map[string]any, path string) error {
	props, _ := spec["properties"].(map[string]any)
	required, _ := spec["required"].([]any)
	for _, item := range required {
		key, ok := item.(string)
		if ok {
			if _, exists := value[key]; !exists {
				return fmt.Errorf("%s.%s is required", path, key)
			}
		}
	}
	additional, hasAdditional := spec["additionalProperties"].(bool)
	for key, v := range value {
		raw, known := props[key]
		if !known {
			if hasAdditional && !additional {
				return fmt.Errorf("%s.%s is not allowed", path, key)
			}
			continue
		}
		rule, _ := raw.(map[string]any)
		if err := validateValue(rule, v, path+"."+key); err != nil {
			return err
		}
	}
	return nil
}
func validateValue(rule map[string]any, value any, path string) error {
	typ, _ := rule["type"].(string)
	valid := true
	switch typ {
	case "string":
		s, ok := value.(string)
		valid = ok
		if ok {
			if n, yes := number(rule["minLength"]); yes && float64(len([]rune(s))) < n {
				return fmt.Errorf("%s is shorter than minLength", path)
			}
			if n, yes := number(rule["maxLength"]); yes && float64(len([]rune(s))) > n {
				return fmt.Errorf("%s exceeds maxLength", path)
			}
		}
	case "number", "integer":
		n, ok := number(value)
		valid = ok
		if typ == "integer" && ok {
			valid = math.Trunc(n) == n
		}
		if ok {
			if min, yes := number(rule["minimum"]); yes && n < min {
				return fmt.Errorf("%s is below minimum", path)
			}
			if max, yes := number(rule["maximum"]); yes && n > max {
				return fmt.Errorf("%s exceeds maximum", path)
			}
		}
	case "boolean":
		_, valid = value.(bool)
	case "object":
		child, ok := value.(map[string]any)
		valid = ok
		if ok {
			if err := validateObject(rule, child, path); err != nil {
				return err
			}
		}
	case "array":
		_, valid = value.([]any)
	case "null":
		valid = value == nil
	}
	if !valid {
		return fmt.Errorf("%s must be %s", path, typ)
	}
	if enums, ok := rule["enum"].([]any); ok {
		found := false
		for _, candidate := range enums {
			if fmt.Sprint(candidate) == fmt.Sprint(value) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("%s is not an allowed value", path)
		}
	}
	return nil
}
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case json.Number:
		f, e := n.Float64()
		return f, e == nil
	case float64:
		return n, true
	}
	return 0, false
}

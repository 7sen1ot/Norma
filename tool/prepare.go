package tool

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// InputPreparer returns canonical, fully validated arguments without executing a tool.
// It is optional so existing CoreTool implementations remain source compatible.
type InputPreparer interface {
	PrepareInput(json.RawMessage) (json.RawMessage, error)
}

func PrepareInput(t CoreTool, input json.RawMessage) (canonical json.RawMessage, err error) {
	defer func() {
		if recover() != nil {
			canonical, err = nil, fmt.Errorf("tool %s argument preparation failed; no tool was executed", t.Name())
		}
	}()
	if preparer, ok := t.(InputPreparer); ok {
		return preparer.PrepareInput(input)
	}
	if raw, ok := t.(interface{ AcceptsRawInput() bool }); ok && raw.AcceptsRawInput() {
		return input, nil
	}
	return input, ValidateInput(t.InputSchema(), input)
}

func decodeInputObject(input json.RawMessage) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	var visit func(int) error
	visit = func(depth int) error {
		if depth > 128 {
			return fmt.Errorf("tool input nesting exceeds 128 levels")
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		delim, compound := token.(json.Delim)
		if !compound {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return err
				}
				name, ok := key.(string)
				if !ok || seen[name] {
					return fmt.Errorf("duplicate or invalid input field %q", key)
				}
				seen[name] = true
				if err := visit(depth + 1); err != nil {
					return err
				}
			}
		case '[':
			for decoder.More() {
				if err := visit(depth + 1); err != nil {
					return err
				}
			}
		default:
			return fmt.Errorf("unexpected JSON delimiter")
		}
		_, err = decoder.Token()
		return err
	}
	if err := visit(0); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("tool input must contain one JSON object")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(input, &fields); err != nil || fields == nil {
		return nil, fmt.Errorf("tool input must be a JSON object")
	}
	return fields, nil
}

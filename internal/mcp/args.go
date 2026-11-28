package mcp

import "fmt"

// String reads a required string argument.
func String(args map[string]any, key string) (string, error) {
	v, ok := args[key].(string)
	if !ok || v == "" {
		return "", fmt.Errorf("argument %q is required", key)
	}
	return v, nil
}

// OptString reads an optional string argument.
func OptString(args map[string]any, key string) string {
	v, _ := args[key].(string)
	return v
}

// OptInt reads an optional whole-number argument, bounded to [0, max].
func OptInt(args map[string]any, key string, def, max int) int {
	f, ok := args[key].(float64)
	if !ok {
		return def
	}
	n := int(f)
	if n < 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

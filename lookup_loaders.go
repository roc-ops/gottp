package gottp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/roc-ops/gottp/internal/pyjson"
	"github.com/roc-ops/gottp/internal/variable"
)

// LoadLookupFromJSON parses JSON data into a named lookup table suitable for ParseOptions.Lookups.
// The JSON should be an object where keys map to objects (map of maps).
// Example JSON: {"65100": {"as_name": "Subs", "prefix_num": "734"}}
//
// Returns a single-entry map (name -> table) that can be directly assigned or merged
// into ParseOptions.Lookups.
func LoadLookupFromJSON(name string, data []byte) (map[string]map[string]interface{}, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty JSON data")
	}

	// First unmarshal into a raw interface to validate structure. Numbers
	// are read as Python's json.loads reads them: an integer is an int (or a
	// *big.Int beyond int), not a float64, so it is written back as 5, not
	// 5.0, as TTP writes a JSON <lookup>'s values.
	raw, err := pyjson.Loads(data)
	if err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	// Validate that the top level is an object (map)
	rawMap, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("expected JSON object (map of maps), got %T", raw)
	}

	// Validate and convert inner values to map[string]interface{}
	table := make(map[string]interface{}, len(rawMap))
	for key, value := range rawMap {
		innerMap, ok := value.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("expected object for key %q, got %T", key, value)
		}
		table[key] = innerMap
	}

	return map[string]map[string]interface{}{
		name: table,
	}, nil
}

// LoadLookupFromYAML parses YAML data into a named lookup table suitable for ParseOptions.Lookups.
// Example YAML:
//
//	"65100":
//	  as_name: Subs
//	  prefix_num: "734"
//
// Returns a single-entry map (name -> table) that can be directly assigned or merged
// into ParseOptions.Lookups.
func LoadLookupFromYAML(name string, data []byte) (map[string]map[string]interface{}, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty YAML data")
	}

	// Unmarshal into a generic map
	// A repeated key keeps its last value, as PyYAML reads it.
	var raw map[string]interface{}
	if err := variable.UnmarshalYAML(data, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	if raw == nil {
		return nil, fmt.Errorf("YAML data is empty or null")
	}

	// Validate and convert inner values to map[string]interface{}
	table := make(map[string]interface{}, len(raw))
	for key, value := range raw {
		innerMap, ok := value.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("expected mapping for key %q, got %T", key, value)
		}
		table[key] = innerMap
	}

	return map[string]map[string]interface{}{
		name: table,
	}, nil
}

// LoadLookupFromCSV parses CSV data into a named lookup table suitable for ParseOptions.Lookups.
// It loads the CSV as a <lookup load="csv" key=...> tag does, which is how Python TTP's load_csv
// reads it: the first row is the headers, and each other row is an entry keyed by its keyColumn
// value (the first column when keyColumn is empty), with the other columns as fields. A blank row
// is skipped, a row shorter than the headers has the columns it has, and a later row with the same
// key replaces an earlier one. A keyColumn the headers lack, a row with more columns than the
// headers and a row without the key column are errors.
//
// All values are strings since CSV does not carry type information.
//
// Returns a single-entry map (name -> table) that can be directly assigned or merged
// into ParseOptions.Lookups.
func LoadLookupFromCSV(name string, data []byte, keyColumn string) (map[string]map[string]interface{}, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty CSV data")
	}
	table, err := variable.NewLoader().LoadCSV(string(data), keyColumn)
	if err != nil {
		return nil, err
	}
	return map[string]map[string]interface{}{
		name: table,
	}, nil
}

// MergeLookups merges multiple lookup maps into a single map suitable for ParseOptions.Lookups.
// Later entries override earlier entries with the same name.
func MergeLookups(lookups ...map[string]map[string]interface{}) map[string]map[string]interface{} {
	result := make(map[string]map[string]interface{})
	for _, l := range lookups {
		for name, table := range l {
			result[name] = table
		}
	}
	return result
}

// LoadLookupsFromJSON parses JSON data containing multiple named lookup tables.
// The JSON should be a nested object: {"table_name": {"key": {"field": "value"}}}.
// This is useful when a single JSON file contains all lookup tables.
//
// Returns a map that can be directly assigned to ParseOptions.Lookups.
func LoadLookupsFromJSON(data []byte) (map[string]map[string]interface{}, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty JSON data")
	}

	// Use a decoder to preserve number types
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()

	var raw interface{}
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("failed to parse JSON: %w", err)
	}

	// Check for trailing content
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("expected JSON object (map of maps), got unexpected trailing content")
	}

	rawMap, ok := raw.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("expected JSON object (map of maps of maps), got %T", raw)
	}

	result := make(map[string]map[string]interface{}, len(rawMap))
	for tableName, tableValue := range rawMap {
		tableMap, ok := tableValue.(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("expected object for table %q, got %T", tableName, tableValue)
		}

		table := make(map[string]interface{}, len(tableMap))
		for key, value := range tableMap {
			innerMap, ok := value.(map[string]interface{})
			if !ok {
				return nil, fmt.Errorf("expected object for key %q in table %q, got %T", key, tableName, value)
			}
			// Convert json.Number values to preserve types
			table[key] = convertJSONNumbers(innerMap)
		}
		result[tableName] = table
	}

	return result, nil
}

// convertJSONNumbers converts json.Number values in a map to their native Go
// types: an integer is an int64 (a *big.Int beyond int64, keeping every
// digit), anything else a float64.
func convertJSONNumbers(m map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{}, len(m))
	for k, v := range m {
		result[k] = convertJSONNumber(v)
	}
	return result
}

func convertJSONNumber(v interface{}) interface{} {
	switch val := v.(type) {
	case json.Number:
		n := pyjson.Number(val)
		if i, ok := n.(int); ok {
			return int64(i)
		}
		return n
	case map[string]interface{}:
		return convertJSONNumbers(val)
	case []interface{}:
		out := make([]interface{}, len(val))
		for i, e := range val {
			out[i] = convertJSONNumber(e)
		}
		return out
	}
	return v
}

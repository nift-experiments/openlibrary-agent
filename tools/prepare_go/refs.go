package main

import (
	"encoding/json"
	"strings"
)

// extractAuthors returns author keys referenced by a work or edition record.
func extractAuthors(r map[string]any) []string {
	v, ok := r["authors"]
	if !ok {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			if s, ok := it.(string); ok && strings.HasPrefix(s, "/authors/") {
				out = append(out, s)
			}
			continue
		}
		var key string
		if a, ok := m["author"]; ok {
			switch av := a.(type) {
			case map[string]any:
				key = valString(av["key"])
			case string:
				key = av
			}
		}
		if key == "" {
			key = valString(m["key"])
		}
		if strings.HasPrefix(key, "/authors/") {
			out = append(out, key)
		}
	}
	return out
}

// extractWorks returns work keys referenced by an edition record.
func extractWorks(r map[string]any) []string {
	v, ok := r["works"]
	if !ok {
		return nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			if s, ok := it.(string); ok && strings.HasPrefix(s, "/works/") {
				out = append(out, s)
			}
			continue
		}
		key := valString(m["key"])
		if strings.HasPrefix(key, "/works/") {
			out = append(out, key)
		}
	}
	return out
}

func parseRecord(payload []byte) (map[string]any, error) {
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.UseNumber()
	var r map[string]any
	if err := dec.Decode(&r); err != nil {
		return nil, err
	}
	return r, nil
}

func rawFieldKeys(payload []byte) ([]string, error) {
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		ks, ok := t.(string)
		if !ok {
			return nil, nil
		}
		keys = append(keys, ks)
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
	}
	return keys, nil
}

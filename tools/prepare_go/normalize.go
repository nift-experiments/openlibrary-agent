package main

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

var yearRe = regexp.MustCompile(`(?:^|[^0-9])(1[0-9]{3}|20[0-9]{2})(?:[^0-9]|$)`)

func extractYear(s string) string {
	m := yearRe.FindStringSubmatch(s)
	if len(m) >= 2 {
		return m[1]
	}
	return ""
}

func textOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return cleanText(x)
	case json.Number:
		return x.String()
	case float64:
		return asString(x)
	case map[string]any:
		if val, ok := x["value"]; ok {
			return cleanText(asString(val))
		}
		if val, ok := x["name"]; ok {
			return cleanText(asString(val))
		}
		b, _ := json.Marshal(x)
		return cleanText(string(b))
	case []any:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			if s := textOf(it); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n")
	}
	return cleanText(asString(v))
}

func listOf(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		s := cleanText(x)
		if s == "" {
			return nil
		}
		return []string{s}
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s := textOf(it); s != "" {
				out = append(out, s)
			}
		}
		return out
	case map[string]any:
		if val, ok := x["value"]; ok {
			return listOf(val)
		}
		b, _ := json.Marshal(x)
		return []string{string(b)}
	default:
		s := textOf(x)
		if s == "" {
			return nil
		}
		return []string{s}
	}
}

func firstString(r map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := r[k]; ok {
			if s := textOf(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func stringList(r map[string]any, keys ...string) []string {
	for _, k := range keys {
		if v, ok := r[k]; ok {
			if l := listOf(v); len(l) > 0 {
				return l
			}
		}
	}
	return nil
}

func refList(r map[string]any, field string) []string {
	switch field {
	case "authors":
		return extractAuthors(r)
	case "works":
		return extractWorks(r)
	}
	return nil
}

func linkedRefs(r map[string]any, field string) []map[string]any {
	refs := refList(r, field)
	out := make([]map[string]any, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		if seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, map[string]any{"key": ref})
	}
	return out
}

func normalizeLinks(v any) []map[string]string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []map[string]string
	for _, it := range arr {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		u := safeExternalURL(valString(m["url"]))
		if u == "" {
			continue
		}
		out = append(out, map[string]string{"title": cleanText(valString(m["title"])), "url": u})
	}
	return out
}

func safeExternalURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	if u.Host == "" {
		return ""
	}
	return raw
}

func normalizeIdentifiers(v any) map[string][]string {
	out := map[string][]string{}
	m, ok := v.(map[string]any)
	if !ok {
		return out
	}
	for k, val := range m {
		if l := listOf(val); len(l) > 0 {
			out[k] = l
		}
	}
	return out
}

func normalizeCovers(v any) []string {
	if v == nil {
		return nil
	}
	return listOf(v)
}

func normalizeLanguages(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return listOf(v)
	}
	var out []string
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			key := valString(m["key"])
			if strings.HasPrefix(key, "/languages/") {
				out = append(out, strings.TrimPrefix(key, "/languages/"))
			} else if key != "" {
				out = append(out, key)
			}
		} else if s := valString(it); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalizeDateValue(v any) string {
	if m, ok := v.(map[string]any); ok {
		if val, ok := m["value"]; ok {
			return cleanText(asString(val))
		}
	}
	return textOf(v)
}

func normalizeRefValue(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		return valString(x["value"])
	}
	return ""
}

func normalizeContributionList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return listOf(v)
	}
	var out []string
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			name := valString(m["name"])
			role := valString(m["role"])
			if name != "" {
				if role != "" {
					out = append(out, name+" ("+role+")")
				} else {
					out = append(out, name)
				}
			}
		} else if s := textOf(it); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalizeTOC(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return listOf(v)
	}
	var out []string
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			t := valString(m["title"])
			if t != "" {
				lvl := valString(m["level"])
				if lvl != "" && lvl != "0" {
					out = append(out, lvl+": "+t)
				} else {
					out = append(out, t)
				}
			}
		} else if s := textOf(it); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalizeExcerpts(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return listOf(v)
	}
	var out []string
	for _, it := range arr {
		if m, ok := it.(map[string]any); ok {
			ex := valString(m["excerpt"])
			if ex != "" {
				if c := valString(m["comment"]); c != "" {
					out = append(out, c+": "+ex)
				} else {
					out = append(out, ex)
				}
			}
		} else if s := textOf(it); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalizeExtra(r map[string]any, known map[string]bool) map[string][]string {
	out := map[string][]string{}
	for k, v := range r {
		if known[k] {
			continue
		}
		if v == nil {
			continue
		}
		var vals []string
		switch x := v.(type) {
		case []any:
			vals = listOf(x)
		default:
			vals = listOf(x)
		}
		if len(vals) > 0 {
			out[k] = vals
		}
	}
	if len(out) == 0 {
		return nil
	}
	// sort keys deterministically via map marshaling; Go sorts map keys.
	return out
}

func sortUnique(ss []string) []string {
	if len(ss) == 0 {
		return ss
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func sortedKeys(m map[string][]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func searchHref(q string) string {
	return "/search?q=" + url.QueryEscape(q)
}

func authorDisplayName(authorNames map[string]string, key string) string {
	if n, ok := authorNames[key]; ok && strings.TrimSpace(n) != "" {
		return n
	}
	return ""
}

var worksKnown = map[string]bool{
	"title": true, "subtitle": true, "authors": true, "first_publish_date": true,
	"description": true, "subjects": true, "subject_places": true, "subject_people": true,
	"subject_times": true, "genres": true, "content_formats": true, "literary_forms": true,
	"covers": true, "identifiers": true, "dewey_number": true, "lc_classifications": true,
	"links": true, "first_sentence": true, "excerpts": true, "cover_edition": true,
	"type": true, "key": true, "revision": true, "latest_revision": true,
	"created": true, "last_modified": true, "notes": true, "table_of_contents": true,

}

var editionsKnown = map[string]bool{
	"title": true, "subtitle": true, "full_title": true, "title_prefix": true,
	"by_statement": true, "authors": true, "works": true, "publishers": true,
	"publish_places": true, "publish_date": true, "publish_year": true, "publish_country": true,
	"pagination": true, "number_of_pages": true, "physical_format": true, "edition_name": true,
	"series": true, "languages": true, "isbn_10": true, "isbn_13": true, "lccn": true,
	"oclc_numbers": true, "oclc_number": true, "dewey_decimal_class": true, "lc_classifications": true,
	"classifications": true, "subjects": true, "subject_place": true, "subject_places": true,
	"subject_people": true, "subject_time": true, "subject_times": true, "contributions": true,
	"contributors": true, "notes": true, "description": true, "table_of_contents": true,
	"first_sentence": true, "identifiers": true, "source_records": true, "ocaid": true,
	"ia_box_id": true, "ia_loaded_id": true, "covers": true, "links": true, "uris": true,
	"uri_descriptions": true, "url": true, "translated_from": true, "translation_of": true,
	"copyright_date": true, "weight": true, "physical_dimensions": true, "other_titles": true,
	"work_title": true, "work_titles": true, "local_id": true, "scan_records": true,
	"openlibrary": true, "providers": true, "purchase_url": true, "lexile": true,
	"word_count": true, "create": true, "coverimage": true, "type": true, "key": true,
	"revision": true, "latest_revision": true, "created": true, "last_modified": true,
	"location": true, "author": true,
}

var authorsKnown = map[string]bool{
	"name": true, "personal_name": true, "fuller_name": true, "birth_date": true,
	"death_date": true, "date": true, "alternate_names": true, "bio": true,
	"wikipedia": true, "wikidata": true, "remote_ids": true, "links": true,
	"photos": true, "photograph": true, "source_records": true, "entity_type": true,
	"title": true, "numeration": true, "role": true, "comment": true, "create": true,
	"type": true, "key": true, "revision": true, "latest_revision": true,
	"created": true, "last_modified": true, "lccn": true, "subjects": true,
}

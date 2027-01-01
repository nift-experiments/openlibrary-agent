package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"time"
)

type applyState struct {
	o                 *prepOpts
	authorCache       map[string]string
	authorMissing     map[string]bool
	targets           map[string]map[string]bool // project -> names
	searchRows        map[string]map[string]any  // family|id -> row
	searchDeletes     map[string]bool            // family|id
	deleteBuckets     map[string]int             // family|id -> route bucket
	trackedOps        []map[string]any
	redirectOps       []map[string]any
	indexOverlay      map[string]map[string][]string // index name -> bucket filename -> lines
	stats             map[string]int64
	redirectShards    map[int]map[string]string
	redirectOverlay   map[string]string
	monthly           *monthlyState
	outDir            string
	searchRowsWritten bool
	searchRowCount    int
}

func (st *applyState) ctxPath(family, key string) string {
	proj := st.o.projectDir(family)
	id := idOfKey(key)
	return filepath.Join(proj, st.o.contextRelPath(family, id))
}

func (st *applyState) projName(family string) string { return projectForFamily(family) }

func (st *applyState) addTarget(family, id string) {
	proj := st.projName(family)
	if st.targets[proj] == nil {
		st.targets[proj] = map[string]bool{}
	}
	st.targets[proj][st.o.trackedName(family, id)] = true
}

func (st *applyState) removeTarget(family, id string) {
	// removed pages do not need a build target; ensure no stale target remains
	proj := st.projName(family)
	if st.targets[proj] != nil {
		delete(st.targets[proj], st.o.trackedName(family, id))
	}
}

func (st *applyState) loadCtx(family, key string) (map[string]any, bool) {
	b, err := os.ReadFile(st.ctxPath(family, key))
	if err != nil {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, false
	}
	return m, true
}

func (st *applyState) saveCtx(family, key string, ctx map[string]any) error {
	b, err := json.Marshal(ctx)
	if err != nil {
		return err
	}
	return writeFile(st.ctxPath(family, key), b)
}

func (st *applyState) removeCtx(family, key string) error {
	err := os.Remove(st.ctxPath(family, key))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func looksLikeWorkID(s string) bool {
	if len(s) < 5 || !strings.HasPrefix(s, "OL") || !strings.HasSuffix(s, "W") {
		return false
	}
	for i := 2; i < len(s)-1; i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func (st *applyState) routeBucketForCtx(family, id string, ctx map[string]any) int {
	if family != FamilyEds {
		return hashBucket("/"+ctxFamilyForDump(family)+"/"+id, NBuckets)
	}
	wid := ""
	if ctx != nil {
		if st.o.Mode != "agent" {
			for _, w := range mapSlice(ctx["works"]) {
				wid = textOf(w["id"])
				if wid != "" {
					break
				}
			}
		} else if sec := sectionByName(ctx, "Works"); sec != nil {
			// The first Works row is the primary work. It can be a placeholder
			// row with only the label when the work record is missing.
			for _, r := range mapSlice(sec["r"]) {
				u := textOf(r["u"])
				if strings.HasPrefix(u, "/works/") {
					wid = strings.TrimPrefix(u, "/works/")
					break
				}
				l := textOf(r["l"])
				if looksLikeWorkID(l) {
					wid = l
					break
				}
			}
		}
	}
	if wid != "" {
		return hashBucket("/works/"+wid, NBuckets)
	}
	if st.monthly != nil {
		if b, ok := st.monthly.editionRouteBucket[id]; ok {
			return int(b)
		}
	}
	return hashBucket("/books/"+id, NBuckets)
}

func (st *applyState) queueSearchFromCtx(family, id string, ctx map[string]any) {
	fam := ctxFamilyForDump(family)
	key := fam + "|" + id
	if st.monthly != nil {
		// Monthly reconciliation projects search rows once from the final raw
		// snapshot / baseline source after all phases. Keep only a pending marker.
		st.searchRows[key] = map[string]any{"id": id, "family": fam}
		delete(st.searchDeletes, key)
		return
	}
	row := searchRowFromContext(family, id, ctx, st.o.Mode)
	nb := st.routeBucketForCtx(family, id, ctx)
	row["route_bucket"] = nb
	st.searchRows[key] = row
	delete(st.searchDeletes, key)
}

func (st *applyState) queueSearchDelete(family, id string) {
	st.queueSearchDeleteWithCtx(family, id, nil)
}

func (st *applyState) queueSearchDeleteWithCtx(family, id string, ctx map[string]any) {
	fam := ctxFamilyForDump(family)
	k := fam + "|" + id
	delete(st.searchRows, k)
	st.searchDeletes[k] = true
	st.deleteBuckets[k] = st.routeBucketForCtx(family, id, ctx)
}

func (st *applyState) queueTrackedAdd(family, id string) {
	proj := st.projName(family)
	st.trackedOps = append(st.trackedOps, map[string]any{"op": "ensure", "project": proj, "name": st.o.trackedName(family, id), "title": "", "template": st.o.templateForFamily(family)})
}

func (st *applyState) queueTrackedRemove(family, id string) {
	proj := st.projName(family)
	st.trackedOps = append(st.trackedOps, map[string]any{"op": "remove", "project": proj, "name": st.o.trackedName(family, id)})
}

func (st *applyState) authorName(key string) (string, bool) {
	if n, ok := st.authorCache[key]; ok {
		return n, !st.authorMissing[key]
	}
	ctx, ok := st.loadCtx(FamilyAuth, key)
	if !ok {
		if st.monthly != nil {
			if n, exists := st.monthly.authorNames[idOfKey(key)]; exists && n != "" {
				st.authorCache[key] = n
				st.authorMissing[key] = false
				return n, true
			}
		}
		st.authorCache[key] = ""
		st.authorMissing[key] = true
		return "", false
	}
	name := textOf(ctx["name"])
	if name == "" {
		name = textOf(ctx["t"])
	}
	st.authorCache[key] = name
	st.authorMissing[key] = false
	return name, true
}

func (st *applyState) workTitle(key string) string {
	ctx, ok := st.loadCtx(FamilyWorks, key)
	if !ok {
		if st.monthly != nil {
			if t, exists := st.monthly.workTitles[idOfKey(key)]; exists {
				return t
			}
		}
		return ""
	}
	if t := textOf(ctx["title"]); t != "" {
		return t
	}
	return textOf(ctx["t"])
}

func (st *applyState) workExists(key string) bool {
	if _, ok := st.loadCtx(FamilyWorks, key); ok {
		return true
	}
	if st.monthly != nil {
		_, ok := st.monthly.workTitles[idOfKey(key)]
		return ok
	}
	return false
}

// ---- index lookup with mutable overlay ----

func (st *applyState) overlayPath(index string, b int) string {
	return filepath.Join(st.o.Root, "shared", "generated", "index-overlays", index, fmt.Sprintf("b%03d.tsv", b))
}

func (st *applyState) appendOverlay(index, key, rest string) {
	b := hashBucket(key, NBuckets)
	p := st.overlayPath(index, b)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "+%s\t%s\n", key, rest)
}

func (st *applyState) removeOverlay(index, key, rest string) {
	b := hashBucket(key, NBuckets)
	p := st.overlayPath(index, b)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "-%s\t%s\n", key, rest)
}

// lookupIndex returns rest fields (after the key) for matching key lines,
// applying overlay add/remove operations.
func (st *applyState) lookupIndex(index, key string) [][]string {
	b := hashBucket(key, NBuckets)
	var out [][]string
	baseHandled := false
	if st.monthly != nil {
		id := idOfKey(key)
		switch index {
		case "work_editions":
			for _, rest := range st.monthly.workEditionsAll[id] {
				out = append(out, []string{rest})
			}
			baseHandled = true
		case "author_works":
			for _, rest := range st.monthly.p0AuthorWorks[id] {
				out = append(out, []string{rest})
			}
			baseHandled = true
		case "author_editions":
			for _, rest := range st.monthly.p0AuthorEditions[id] {
				out = append(out, []string{rest})
			}
			baseHandled = true
		}
	}
	base := filepath.Join(st.o.Root, "shared", "generated", "index", index, fmt.Sprintf("b%03d.tsv.gz", b))
	if !baseHandled {
		if f, err := os.Open(base); err == nil {
			gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
			if err == nil {
				r := bufio.NewReaderSize(gz, 1<<20)
				for {
					line, err := r.ReadBytes('\n')
					if len(line) > 0 {
						line = trimLineEnd(line)
						parts := strings.SplitN(string(line), "\t", 2)
						if len(parts) == 2 && parts[0] == key {
							out = append(out, []string{parts[1]})
						}
					}
					if err != nil {
						break
					}
				}
				gz.Close()
			}
			f.Close()
		}
	}
	// overlay lines: +key\trest or -key\trest
	if f, err := os.Open(st.overlayPath(index, b)); err == nil {
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				line = trimLineEnd(line)
				if len(line) > 1 {
					op := line[0]
					body := string(line[1:])
					parts := strings.SplitN(body, "\t", 2)
					if len(parts) == 2 && parts[0] == key {
						rest := parts[1]
						if op == '+' {
							out = append(out, []string{rest})
						} else if op == '-' {
							for i := 0; i < len(out); i++ {
								if len(out[i]) > 0 && out[i][0] == rest {
									out = append(out[:i], out[i+1:]...)
									i--
								}
							}
						}
					}
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
	// de-duplicate identical rest lines
	seen := map[string]bool{}
	uniq := out[:0]
	for _, r := range out {
		k := strings.Join(r, "\t")
		if !seen[k] {
			seen[k] = true
			uniq = append(uniq, r)
		}
	}
	return uniq
}

// ---- context parsing helpers (both faithful and agent) ----

func mapSlice(v any) []map[string]any {
	switch arr := v.(type) {
	case []map[string]any:
		return arr
	case []any:
		out := make([]map[string]any, 0, len(arr))
		for _, it := range arr {
			if m, ok := it.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func strSlice(v any) []string {
	switch x := v.(type) {
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s := textOf(it); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return x
	case string:
		if x == "" {
			return nil
		}
		return []string{x}
	}
	return nil
}

func setStrSlice(m map[string]any, key string, vals []string) {
	arr := make([]any, len(vals))
	for i, v := range vals {
		arr[i] = v
	}
	m[key] = arr
}

func sectionByName(ctx map[string]any, name string) map[string]any {
	for _, s := range mapSlice(ctx["sec"]) {
		if textOf(s["h"]) == name {
			return s
		}
	}
	return nil
}

func setSection(ctx map[string]any, name string, rows []map[string]any) {
	arr := mapSlice(ctx["sec"])
	entries := make([]any, len(rows))
	for i, r := range rows {
		entries[i] = r
	}
	for _, s := range arr {
		if textOf(s["h"]) == name {
			s["r"] = entries
			ctx["sec"] = toAnySlice(arr)
			return
		}
	}
	secs := make([]map[string]any, 0, len(arr)+1)
	secs = append(secs, arr...)
	secs = append(secs, map[string]any{"h": name, "r": entries})
	ctx["sec"] = toAnySlice(secs)
}

func toAnySlice(ms []map[string]any) []any {
	out := make([]any, len(ms))
	for i, m := range ms {
		out[i] = m
	}
	return out
}

func summaryFromEditionCtx(mode, id string, ctx map[string]any) map[string]any {
	if mode != "agent" {
		getL := func(k string) []string { return strSlice(ctx[k]) }
		return map[string]any{
			"id": id, "key": "/books/" + id, "url": "/books/" + id,
			"title": textOf(ctx["title"]), "subtitle": textOf(ctx["subtitle"]),
			"publish_date": textOf(ctx["publish_date"]), "publishers": getL("publishers"),
			"publish_places": getL("publish_places"), "pagination": textOf(ctx["pagination"]),
			"number_of_pages": textOf(ctx["number_of_pages"]), "physical_format": textOf(ctx["physical_format"]),
			"isbn_10": getL("isbn_10"), "isbn_13": getL("isbn_13"), "languages": getL("languages"),
		}
	}
	s := map[string]any{"id": id, "key": "/books/" + id, "url": "/books/" + id,
		"title": textOf(ctx["t"]), "subtitle": textOf(ctx["st"]),
		"publish_date": "", "publishers": []string{}, "publish_places": []string{},
		"pagination": "", "number_of_pages": "", "physical_format": "",
		"isbn_10": []string{}, "isbn_13": []string{}, "languages": []string{}}
	if sec := sectionByName(ctx, "Overview"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			switch textOf(r["l"]) {
			case "Publish date":
				s["publish_date"] = textOf(r["v"])
			case "Publisher":
				s["publishers"] = strings.Split(textOf(r["v"]), ", ")
			case "Pagination":
				s["pagination"] = textOf(r["v"])
			case "Pages":
				s["number_of_pages"] = textOf(r["v"])
			case "Physical format":
				s["physical_format"] = textOf(r["v"])
			case "Languages":
				s["languages"] = strings.Split(textOf(r["v"]), ", ")
			}
		}
	}
	if sec := sectionByName(ctx, "Identifiers"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			switch strings.ToLower(textOf(r["l"])) {
			case "isbn 10":
				s["isbn_10"] = strings.Split(textOf(r["v"]), ", ")
			case "isbn 13":
				s["isbn_13"] = strings.Split(textOf(r["v"]), ", ")
			}
		}
	}
	return s
}

func workEditionIDsFromCtx(mode string, ctx map[string]any) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if mode != "agent" {
		for _, e := range mapSlice(ctx["editions"]) {
			add(textOf(e["id"]))
		}
	} else if sec := sectionByName(ctx, "Editions"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			u := textOf(r["u"])
			if strings.HasPrefix(u, "/books/") {
				add(strings.TrimPrefix(u, "/books/"))
			}
		}
	}
	sort.Strings(ids)
	return ids
}

func workIDsFromCtx(mode string, ctx map[string]any) []string {
	var ids []string
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if mode != "agent" {
		for _, w := range mapSlice(ctx["works"]) {
			add(textOf(w["id"]))
		}
	} else if sec := sectionByName(ctx, "Works"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			u := textOf(r["u"])
			if strings.HasPrefix(u, "/works/") {
				add(strings.TrimPrefix(u, "/works/"))
			}
		}
	}
	sort.Strings(ids)
	return ids
}

func authorWorksFromCtx(mode string, ctx map[string]any) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	if mode != "agent" {
		for _, w := range mapSlice(ctx["works"]) {
			id := textOf(w["id"])
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, map[string]any{"id": id, "key": "/works/" + id, "url": "/works/" + id, "title": textOf(w["title"]), "year": textOf(w["year"])})
		}
	} else if sec := sectionByName(ctx, "Works"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			u := textOf(r["u"])
			if !strings.HasPrefix(u, "/works/") {
				continue
			}
			id := strings.TrimPrefix(u, "/works/")
			if seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, map[string]any{"id": id, "key": "/works/" + id, "url": "/works/" + id, "title": textOf(r["v"]), "year": textOf(r["m"])})
		}
	}
	return out
}

func authorRefsFromCtx(mode string, ctx map[string]any) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	if mode != "agent" {
		for _, a := range mapSlice(ctx["authors"]) {
			id := textOf(a["id"])
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, map[string]any{"id": id, "key": "/authors/" + id, "name": textOf(a["name"]), "url": textOf(a["url"])})
		}
	} else {
		for _, a := range mapSlice(ctx["au"]) {
			id := textOf(a["i"])
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, map[string]any{"id": id, "key": "/authors/" + id, "name": textOf(a["n"]), "url": textOf(a["u"])})
		}
	}
	return out
}

func searchRowFromContext(family, id string, ctx map[string]any, mode string) map[string]any {
	fam := ctxFamilyForDump(family)
	url := "/" + fam + "/" + id
	title := ""
	subtitle := ""
	var authors, subjects, publishers, identifiers, workTitles []string
	description := ""
	publishDate := ""
	year := ""
	lastModified := ""
	if mode != "agent" {
		switch family {
		case FamilyWorks:
			title = textOf(ctx["title"])
			subtitle = textOf(ctx["subtitle"])
			for _, a := range mapSlice(ctx["authors"]) {
				authors = append(authors, textOf(a["name"]))
			}
			for _, k := range []string{"subjects", "subject_places", "subject_people", "subject_times", "genres"} {
				subjects = append(subjects, strSlice(ctx[k])...)
			}
			description = textOf(ctx["description"])
			publishDate = textOf(ctx["first_publish_date"])
			for _, e := range mapSlice(ctx["editions"]) {
				workTitles = append(workTitles, textOf(e["title"]))
			}
		case FamilyAuth:
			title = textOf(ctx["name"])
			subtitle = textOf(ctx["personal_name"])
			subjects = strSlice(ctx["alternate_names"])
			description = textOf(ctx["bio"])
			publishDate = textOf(ctx["birth_date"])
			for _, w := range mapSlice(ctx["works"]) {
				workTitles = append(workTitles, textOf(w["title"]))
			}
		case FamilyEds:
			title = textOf(ctx["title"])
			subtitle = textOf(ctx["subtitle"])
			for _, a := range mapSlice(ctx["authors"]) {
				authors = append(authors, textOf(a["name"]))
			}
			for _, k := range []string{"subjects", "subject_places", "subject_people", "subject_times", "genres"} {
				subjects = append(subjects, strSlice(ctx[k])...)
			}
			description = textOf(ctx["description"])
			if description == "" {
				description = textOf(ctx["notes"])
			}
			publishDate = textOf(ctx["publish_date"])
			publishers = strSlice(ctx["publishers"])
			for _, w := range mapSlice(ctx["works"]) {
				workTitles = append(workTitles, textOf(w["title"]))
			}
			workTitles = append(workTitles, strSlice(ctx["work_titles"])...)
		}
		for _, r := range mapSlice(ctx["identifier_rows"]) {
			identifiers = append(identifiers, textOf(r["label"])+":"+strings.Join(strSlice(r["values"]), " "))
		}
	} else {
		title = textOf(ctx["t"])
		if family == FamilyAuth {
			subtitle = ""
		} else {
			subtitle = textOf(ctx["st"])
		}
		for _, a := range mapSlice(ctx["au"]) {
			authors = append(authors, textOf(a["n"]))
		}
		for _, sec := range mapSlice(ctx["sec"]) {
			h := textOf(sec["h"])
			rows := mapSlice(sec["r"])
			switch h {
			case "Overview":
				for _, r := range rows {
					switch textOf(r["l"]) {
					case "Description":
						if description == "" {
							description = textOf(r["v"])
						}
					case "First published":
						publishDate = textOf(r["v"])
					case "Publish date":
						publishDate = textOf(r["v"])
					case "Birth date":
						publishDate = textOf(r["v"])
					case "Personal name":
						if family == FamilyAuth {
							subtitle = textOf(r["v"])
						}
					case "Publisher":
						if s := textOf(r["v"]); s != "" {
							publishers = strings.Split(s, ", ")
						}
					}
				}
			case "Subjects", "Subjects and classifications":
				for _, r := range rows {
					if v := textOf(r["v"]); v != "" {
						subjects = append(subjects, v)
					}
				}
			case "Alternate names":
				for _, r := range rows {
					if v := textOf(r["v"]); v != "" {
						subjects = append(subjects, v)
					}
				}
			case "Description", "Biography", "Notes":
				for _, r := range rows {
					if v := textOf(r["v"]); v != "" {
						if description != "" {
							description += "\n"
						}
						description += v
					}
				}
			case "Editions", "Works":
				for _, r := range rows {
					u := textOf(r["u"])
					if u == "" || !(strings.HasPrefix(u, "/books/") || strings.HasPrefix(u, "/works/")) {
						continue
					}
					if v := textOf(r["v"]); v != "" {
						workTitles = append(workTitles, v)
					}
				}
			case "Identifiers", "Links and identifiers":
				for _, r := range rows {
					if l := textOf(r["l"]); l != "" {
						identifiers = append(identifiers, l+":"+textOf(r["v"]))
					} else if v := textOf(r["v"]); v != "" {
						identifiers = append(identifiers, v)
					}
				}
			case "Link and identifiers":
				for _, r := range rows {
					identifiers = append(identifiers, textOf(r["l"])+":"+textOf(r["v"]))
				}
			case "Provenance":
				for _, r := range rows {
					if textOf(r["l"]) == "Last modified" {
						lastModified = textOf(r["v"])
					}
				}
			}
		}
	}
	if year == "" {
		year = extractYear(publishDate)
	}
	if len(description) > 4000 {
		description = description[:4000]
	}
	parts := []string{title, subtitle, description, strings.Join(subjects, " "), strings.Join(authors, " "), strings.Join(publishers, " "), strings.Join(workTitles, " "), strings.Join(identifiers, " ")}
	text := strings.Join(parts, " ")
	if len(text) > 12000 {
		text = text[:12000]
	}
	row := map[string]any{"id": id, "family": fam, "url": url, "title": title, "subtitle": subtitle,
		"authors": authors, "subjects": subjects, "description": description,
		"publish_date": publishDate, "year": year, "publishers": publishers,
		"identifiers": identifiers, "work_titles": workTitles, "last_modified": lastModified,
		"text": text}
	return row
}

// ---- context mutation helpers ----

func oldEditionEntriesFromWorkCtx(mode string, ctx map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	if ctx == nil {
		return out
	}
	if mode != "agent" {
		for _, e := range mapSlice(ctx["editions"]) {
			if id := textOf(e["id"]); id != "" {
				out[id] = e
			}
		}
	} else if sec := sectionByName(ctx, "Editions"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			u := textOf(r["u"])
			if strings.HasPrefix(u, "/books/") {
				out[strings.TrimPrefix(u, "/books/")] = r
			}
		}
	}
	return out
}

func (st *applyState) setWorkEditionsWithOld(ctx map[string]any, old map[string]map[string]any, editionIDs []string) {
	seen := map[string]bool{}
	var ordered []string
	for _, eid := range editionIDs {
		if eid == "" || seen[eid] {
			continue
		}
		seen[eid] = true
		ordered = append(ordered, eid)
	}
	sort.Strings(ordered)
	if st.o.Mode != "agent" {
		arr := make([]any, 0, len(ordered))
		for _, eid := range ordered {
			var e map[string]any
			if rs := st.rawEditionSummary(eid); rs != nil {
				e = rs
			} else if ectx, ok := st.loadCtx(FamilyEds, "/books/"+eid); ok {
				e = summaryFromEditionCtx(st.o.Mode, eid, ectx)
			} else if o, ok := old[eid]; ok {
				e = o
			} else {
				continue
			}
			arr = append(arr, e)
		}
		ctx["editions"] = arr
		ctx["edition_count"] = len(arr)
		return
	}
	rows := make([]map[string]any, 0, len(ordered))
	for _, eid := range ordered {
		if rs := st.rawEditionSummary(eid); rs != nil {
			rows = append(rows, editionRowFromSummary(eid, rs))
		} else if o, ok := old[eid]; ok {
			rows = append(rows, o)
		} else if ectx, ok := st.loadCtx(FamilyEds, "/books/"+eid); ok {
			e := summaryFromEditionCtx(st.o.Mode, eid, ectx)
			rows = append(rows, editionRowFromSummary(eid, e))
		}
	}
	if len(rows) == 0 {
		removeSection(ctx, "Editions")
		reorderSections(ctx, "works")
	} else {
		setSection(ctx, "Editions", rows)
		reorderSections(ctx, "works")
	}
	if sec := sectionByName(ctx, "Overview"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			if textOf(r["l"]) == "Editions" {
				r["v"] = itoa(len(rows))
			}
		}
	}
}

func (st *applyState) setWorkEditions(workKey string, editionIDs []string) {
	ctx, ok := st.loadCtx(FamilyWorks, workKey)
	if !ok {
		return
	}
	old := oldEditionEntriesFromWorkCtx(st.o.Mode, ctx)
	st.setWorkEditionsWithOld(ctx, old, editionIDs)
	wid := idOfKey(workKey)
	if err := st.saveCtx(FamilyWorks, workKey, ctx); err != nil {
		return
	}
	st.addTarget(FamilyWorks, wid)
	st.queueSearchFromCtx(FamilyWorks, wid, ctx)
}

func (st *applyState) updateWorkLinkTitleInEdition(workKey, title string) {
	workCtx, ok := st.loadCtx(FamilyWorks, workKey)
	if !ok {
		return
	}
	idSet := map[string]bool{}
	for _, id := range workEditionIDsFromCtx(st.o.Mode, workCtx) {
		idSet[id] = true
	}
	for _, rest := range st.lookupIndex("work_editions", workKey) {
		if len(rest) > 0 {
			idSet[idOfKey(strings.SplitN(rest[0], "\t", 2)[0])] = true
		}
	}
	ids := make([]string, 0, len(idSet))
	for id := range idSet {
		ids = append(ids, id)
	}
	st.updateWorkTitleInEditionsByIDs(workKey, title, ids)
}

func (st *applyState) removeWorkLinkFromEditions(workKey string, editionIDs []string) {
	st.setWorkMissingInEditions(workKey, editionIDs)
}

func (st *applyState) updateAuthorInWorkContext(workKey, authorID, name string, exists bool) {
	ctx, ok := st.loadCtx(FamilyWorks, workKey)
	if !ok {
		return
	}
	display := name
	url := "/authors/" + authorID
	missing := !exists || name == ""
	if missing {
		display = "Unknown author (" + authorID + ")"
		url = ""
	}
	changed := false
	if st.o.Mode != "agent" {
		for _, a := range mapSlice(ctx["authors"]) {
			if textOf(a["id"]) == authorID {
				a["name"] = display
				if missing {
					delete(a, "url")
				} else {
					a["url"] = url
				}
				changed = true
			}
		}
	} else {
		for _, a := range mapSlice(ctx["au"]) {
			if textOf(a["i"]) == authorID {
				a["n"] = display
				if missing {
					delete(a, "u")
				} else {
					a["u"] = url
				}
				changed = true
			}
		}
	}
	if changed {
		_ = st.saveCtx(FamilyWorks, workKey, ctx)
		st.addTarget(FamilyWorks, idOfKey(workKey))
		st.queueSearchFromCtx(FamilyWorks, idOfKey(workKey), ctx)
	}
}

func (st *applyState) updateAuthorInEditionContext(edKey, authorID, name string, exists bool) {
	ctx, ok := st.loadCtx(FamilyEds, edKey)
	if !ok {
		return
	}
	display := name
	url := "/authors/" + authorID
	missing := !exists || name == ""
	if missing {
		display = "Unknown author (" + authorID + ")"
		url = ""
	}
	changed := false
	if st.o.Mode != "agent" {
		for _, a := range mapSlice(ctx["authors"]) {
			if textOf(a["id"]) == authorID {
				a["name"] = display
				if missing {
					delete(a, "url")
				} else {
					a["url"] = url
				}
				changed = true
			}
		}
	} else {
		for _, a := range mapSlice(ctx["au"]) {
			if textOf(a["i"]) == authorID {
				a["n"] = display
				if missing {
					delete(a, "u")
				} else {
					a["u"] = url
				}
				changed = true
			}
		}
	}
	if changed {
		_ = st.saveCtx(FamilyEds, edKey, ctx)
		st.addTarget(FamilyEds, idOfKey(edKey))
		st.queueSearchFromCtx(FamilyEds, idOfKey(edKey), ctx)
	}
}

func (st *applyState) updateWorkInAuthorPage(authorKey, workID, title, year string, present bool) {
	ctx, ok := st.loadCtx(FamilyAuth, authorKey)
	if !ok {
		return
	}
	aid := idOfKey(authorKey)
	works := authorWorksFromCtx(st.o.Mode, ctx)
	found := false
	out := make([]map[string]any, 0, len(works)+1)
	for _, w := range works {
		if textOf(w["id"]) == workID {
			found = true
			if present {
				w["title"] = title
				w["year"] = year
				out = append(out, w)
			}
			continue
		}
		out = append(out, w)
	}
	if present && !found {
		out = append(out, map[string]any{"id": workID, "key": "/works/" + workID, "url": "/works/" + workID, "title": title, "year": year})
	}
	sort.Slice(out, func(i, j int) bool {
		ti := strings.ToLower(textOf(out[i]["title"]))
		tj := strings.ToLower(textOf(out[j]["title"]))
		if ti != tj {
			return ti < tj
		}
		return textOf(out[i]["id"]) < textOf(out[j]["id"])
	})
	if st.o.Mode != "agent" {
		ctx["works"] = toAnySlice(out)
		ctx["work_count"] = len(out)
	} else {
		if len(out) == 0 {
			removeSection(ctx, "Works")
		} else {
			var rows []map[string]any
			for _, w := range out {
				rows = append(rows, row("", textOf(w["title"]), textOf(w["url"]), textOf(w["year"])))
			}
			setSection(ctx, "Works", rows)
		}
		reorderSections(ctx, "authors")
		if sec := sectionByName(ctx, "Overview"); sec != nil {
			for _, r := range mapSlice(sec["r"]) {
				if textOf(r["l"]) == "Works" {
					r["v"] = itoa(len(out))
				}
			}
		}
	}
	_ = st.saveCtx(FamilyAuth, authorKey, ctx)
	st.addTarget(FamilyAuth, aid)
	st.queueSearchFromCtx(FamilyAuth, aid, ctx)
}

func (st *applyState) authorNamesForRaw(raw map[string]any) map[string]string {
	out := map[string]string{}
	for _, ref := range extractAuthors(raw) {
		canon, _, ok := resolveRedirect(ref, 64)
		if !ok {
			canon = ref
		}
		if n, exists := st.authorName(canon); exists && n != "" {
			out[canon] = n
		}
	}
	return out
}

func (st *applyState) workLookupForRaw(raw map[string]any) map[string]*WorkEntry {
	out := map[string]*WorkEntry{}
	for _, ref := range extractWorks(raw) {
		canon, _, ok := resolveRedirect(ref, 64)
		if !ok {
			canon = ref
		}
		id := idOfKey(canon)
		if !st.workExists(canon) {
			continue
		}
		title := st.workTitle(canon)
		out[canon] = &WorkEntry{Key: canon, ID: id, Title: title}
	}
	return out
}

func (st *applyState) buildAndSaveWork(raw map[string]any, key string, oldCtx map[string]any) map[string]any {
	id := idOfKey(key)
	editionIDs := []string{}
	seen := map[string]bool{}
	if oldCtx != nil {
		for _, eid := range workEditionIDsFromCtx(st.o.Mode, oldCtx) {
			if !seen[eid] {
				seen[eid] = true
				editionIDs = append(editionIDs, eid)
			}
		}
	}
	for _, rest := range st.lookupIndex("work_editions", key) {
		if len(rest) > 0 {
			eid := idOfKey(strings.SplitN(rest[0], "\t", 2)[0])
			if eid != "" && !seen[eid] {
				seen[eid] = true
				editionIDs = append(editionIDs, eid)
			}
		}
	}
	sort.Strings(editionIDs)
	names := st.authorNamesForRaw(raw)
	w := &WorkEntry{Key: key, ID: id, Title: firstString(raw, "title"), Subtitle: firstString(raw, "subtitle"), Year: extractYear(firstString(raw, "first_publish_date")), Raw: raw}
	var ctx map[string]any
	if st.o.Mode == "agent" {
		ctx = buildWorkAgent(w, nil, names)
	} else {
		ctx = buildWorkFaithful(w, nil, names)
	}
	// Existing edition summary rows in oldCtx are already current (edition events
	// update the owning work context during the editions phase). Reusing them
	// avoids rereading every linked edition context for each work event while
	// still loading context only for genuinely new links.
	st.setWorkEditionsWithOld(ctx, oldEditionEntriesFromWorkCtx(st.o.Mode, oldCtx), editionIDs)
	_ = st.saveCtx(FamilyWorks, key, ctx)
	st.addTarget(FamilyWorks, id)
	st.queueSearchFromCtx(FamilyWorks, id, ctx)
	return ctx
}

func (st *applyState) buildAndSaveEdition(raw map[string]any, key string) map[string]any {
	id := idOfKey(key)
	names := st.authorNamesForRaw(raw)
	wl := st.workLookupForRaw(raw)
	wrefs := extractWorks(raw)
	var canonWorks []string
	seen := map[string]bool{}
	for _, r := range wrefs {
		c, _, ok := resolveRedirect(r, 64)
		if !ok {
			c = r
		}
		if !seen[c] {
			seen[c] = true
			canonWorks = append(canonWorks, c)
		}
	}
	primary := ""
	if len(canonWorks) > 0 {
		primary = canonWorks[0]
	}
	e := &EditionEntry{Key: key, ID: id, Title: firstString(raw, "title"), Works: canonWorks, Raw: raw, Primary: primary}
	var ctx map[string]any
	if st.o.Mode == "agent" {
		ctx = buildEditionAgent(e, wl, names)
	} else {
		ctx = buildEditionFaithful(e, wl, names)
	}
	_ = st.saveCtx(FamilyEds, key, ctx)
	st.addTarget(FamilyEds, id)
	st.queueSearchFromCtx(FamilyEds, id, ctx)
	return ctx
}

func (st *applyState) buildAndSaveAuthor(raw map[string]any, key string, oldCtx map[string]any) map[string]any {
	id := idOfKey(key)
	var works []map[string]any
	seen := map[string]bool{}
	if oldCtx != nil {
		for _, w := range authorWorksFromCtx(st.o.Mode, oldCtx) {
			seen[textOf(w["id"])] = true
			works = append(works, w)
		}
	}
	for _, rest := range st.lookupIndex("author_works", key) {
		if len(rest) == 0 {
			continue
		}
		parts := strings.SplitN(rest[0], "\t", 3)
		if len(parts) < 2 {
			continue
		}
		workKey := parts[0]
		wid := idOfKey(workKey)
		if seen[wid] {
			continue
		}
		title := ""
		year := ""
		if len(parts) >= 2 {
			_ = json.Unmarshal([]byte(parts[1]), &title)
		}
		if len(parts) >= 3 {
			year = parts[2]
		}
		if title == "" {
			title = st.workTitle(workKey)
		}
		seen[wid] = true
		works = append(works, map[string]any{"id": wid, "key": workKey, "url": "/works/" + wid, "title": title, "year": year})
	}
	sort.Slice(works, func(i, j int) bool {
		ti := strings.ToLower(textOf(works[i]["title"]))
		tj := strings.ToLower(textOf(works[j]["title"]))
		if ti != tj {
			return ti < tj
		}
		return textOf(works[i]["id"]) < textOf(works[j]["id"])
	})
	var ctx map[string]any
	if st.o.Mode == "agent" {
		ctx = buildAuthorAgent(id, key, raw, works)
	} else {
		ctx = buildAuthorFaithful(id, key, raw, works)
	}
	_ = st.saveCtx(FamilyAuth, key, ctx)
	st.addTarget(FamilyAuth, id)
	st.queueSearchFromCtx(FamilyAuth, id, ctx)
	return ctx
}

func (st *applyState) removeRelationsPrefix(index, key, prefix string) {
	for _, rest := range st.lookupIndex(index, key) {
		if len(rest) == 0 {
			continue
		}
		r := rest[0]
		if prefix == "" || strings.HasPrefix(r, prefix) {
			st.removeOverlay(index, key, r)
		}
	}
}

func (st *applyState) authorWorkRelationAdd(authorKey, workKey, title, year string) {
	tj, _ := json.Marshal(title)
	st.appendOverlay("author_works", authorKey, workKey+"\t"+string(tj)+"\t"+year)
}

func (st *applyState) updateWorkOverlays(key string, oldAuthors, newAuthors []string, title, year string) {
	ids := map[string]bool{}
	for _, a := range oldAuthors {
		ids[a] = true
	}
	for _, a := range newAuthors {
		ids[a] = true
	}
	for a := range ids {
		authorKey := "/authors/" + a
		st.removeRelationsPrefix("author_works", authorKey, key+"\t")
	}
	for _, a := range newAuthors {
		st.authorWorkRelationAdd("/authors/"+a, key, title, year)
	}
}

func (st *applyState) handleWorkEvent(e event, raw map[string]any) error {
	key := e.Key
	id := idOfKey(key)
	oldCtx, hadOld := st.loadCtx(FamilyWorks, key)
	var oldAuthors []string
	var oldEdIDs []string
	oldTitle := ""
	if hadOld {
		for _, a := range authorRefsFromCtx(st.o.Mode, oldCtx) {
			oldAuthors = append(oldAuthors, textOf(a["id"]))
		}
		oldEdIDs = workEditionIDsFromCtx(st.o.Mode, oldCtx)
		oldTitle = textOf(oldCtx["title"])
		if oldTitle == "" {
			oldTitle = textOf(oldCtx["t"])
		}
	}
	if e.Op == "delete" {
		if !hadOld {
			st.queueSearchDelete(FamilyWorks, id)
			st.queueTrackedRemove(FamilyWorks, id)
			return nil
		}
		if st.monthly != nil {
			for _, eid := range st.monthly.workToEditions[id] {
				if !contains(oldEdIDs, eid) {
					oldEdIDs = append(oldEdIDs, eid)
				}
			}
		}
		_ = st.removeCtx(FamilyWorks, key)
		st.queueSearchDelete(FamilyWorks, id)
		st.queueTrackedRemove(FamilyWorks, id)
		st.removeTarget(FamilyWorks, id)
		for _, aid := range oldAuthors {
			st.updateWorkInAuthorPage("/authors/"+aid, id, "", "", false)
		}
		st.updateWorkOverlays(key, oldAuthors, nil, oldTitle, extractYear(firstString(raw, "first_publish_date")))
		st.removeWorkLinkFromEditions(key, oldEdIDs)
		st.removeRelationsPrefix("work_editions", key, "")
		return nil
	}
	// update or add
	newCtx := st.buildAndSaveWork(raw, key, oldCtx)
	newTitle := firstString(raw, "title")
	year := extractYear(firstString(raw, "first_publish_date"))
	var newAuthors []string
	for _, a := range authorRefsFromCtx(st.o.Mode, newCtx) {
		newAuthors = append(newAuthors, textOf(a["id"]))
	}
	if e.Op == "add" {
		st.queueTrackedAdd(FamilyWorks, id)
	}
	newTitleForSearch := newTitle
	if newTitleForSearch == "" {
		newTitleForSearch = textOf(newCtx["t"])
	}
	// Re-sync dependent edition links on every update/add so a replay after an
	// interruption converges even if this context had already been written.
	st.updateWorkLinkTitleInEdition(key, newTitle)
	oldSet := map[string]bool{}
	for _, a := range oldAuthors {
		oldSet[a] = true
	}
	newSet := map[string]bool{}
	for _, a := range newAuthors {
		newSet[a] = true
	}
	for a := range oldSet {
		if !newSet[a] {
			st.updateWorkInAuthorPage("/authors/"+a, id, "", "", false)
		}
	}
	for a := range newSet {
		st.updateWorkInAuthorPage("/authors/"+a, id, newTitleForSearch, year, true)
	}
	st.updateWorkOverlays(key, oldAuthors, newAuthors, newTitleForSearch, year)
	return nil
}

func (st *applyState) handleAuthorEvent(e event, raw map[string]any) error {
	key := e.Key
	id := idOfKey(key)
	oldCtx, hadOld := st.loadCtx(FamilyAuth, key)
	oldName := ""
	var oldWorks []string
	if hadOld {
		oldName = textOf(oldCtx["name"])
		if oldName == "" {
			oldName = textOf(oldCtx["t"])
		}
		for _, w := range authorWorksFromCtx(st.o.Mode, oldCtx) {
			oldWorks = append(oldWorks, textOf(w["id"]))
		}
	}
	if e.Op == "delete" {
		if !hadOld {
			st.queueSearchDelete(FamilyAuth, id)
			st.queueTrackedRemove(FamilyAuth, id)
			return nil
		}
		editionIDs := []string{}
		for _, rest := range st.lookupIndex("author_editions", key) {
			if len(rest) > 0 {
				editionIDs = append(editionIDs, idOfKey(strings.SplitN(rest[0], "\t", 2)[0]))
			}
		}
		_ = st.removeCtx(FamilyAuth, key)
		st.queueSearchDelete(FamilyAuth, id)
		st.queueTrackedRemove(FamilyAuth, id)
		st.removeTarget(FamilyAuth, id)
		st.authorCache[key] = ""
		st.authorMissing[key] = true
		for _, wid := range oldWorks {
			st.updateAuthorInWorkContext("/works/"+wid, id, "", false)
		}
		for _, eid := range editionIDs {
			st.updateAuthorInEditionContext("/books/"+eid, id, "", false)
		}
		st.removeRelationsPrefix("author_works", key, "")
		st.removeRelationsPrefix("author_editions", key, "")
		return nil
	}
	newCtx := st.buildAndSaveAuthor(raw, key, oldCtx)
	newName := firstString(raw, "name", "personal_name", "fuller_name")
	if newName == "" {
		newName = textOf(newCtx["t"])
	}
	st.authorCache[key] = newName
	st.authorMissing[key] = false
	if e.Op == "add" {
		st.queueTrackedAdd(FamilyAuth, id)
	}
	// Re-sync dependent work/edition author rows on every update so replay
	// converges from a partially completed reconciliation.
	{
		workSet := map[string]bool{}
		for _, w := range oldWorks {
			workSet[w] = true
		}
		for _, w := range authorWorksFromCtx(st.o.Mode, newCtx) {
			workSet[textOf(w["id"])] = true
		}
		for wid := range workSet {
			st.updateAuthorInWorkContext("/works/"+wid, id, newName, true)
		}
		editionIDs := map[string]bool{}
		for _, rest := range st.lookupIndex("author_editions", key) {
			if len(rest) > 0 {
				editionIDs[idOfKey(strings.SplitN(rest[0], "\t", 2)[0])] = true
			}
		}
		for eid := range editionIDs {
			st.updateAuthorInEditionContext("/books/"+eid, id, newName, true)
		}
	}
	return nil
}

func (st *applyState) handleEditionEvent(e event, raw map[string]any) error {
	key := e.Key
	id := idOfKey(key)
	oldCtx, hadOld := st.loadCtx(FamilyEds, key)
	var oldWorks, oldAuthors []string
	if hadOld {
		for _, w := range workRefsFromCtx(st.o.Mode, oldCtx) {
			oldWorks = append(oldWorks, textOf(w["id"]))
		}
		for _, a := range authorRefsFromCtx(st.o.Mode, oldCtx) {
			oldAuthors = append(oldAuthors, textOf(a["id"]))
		}
	}
	if e.Op == "delete" {
		if !hadOld {
			st.queueSearchDelete(FamilyEds, id)
			st.queueTrackedRemove(FamilyEds, id)
			return nil
		}
		_ = st.removeCtx(FamilyEds, key)
		st.queueSearchDeleteWithCtx(FamilyEds, id, oldCtx)
		st.queueTrackedRemove(FamilyEds, id)
		st.removeTarget(FamilyEds, id)
		edKey := "/books/" + id
		for _, wid := range oldWorks {
			workKey := "/works/" + wid
			if wctx, ok := st.loadCtx(FamilyWorks, workKey); ok {
				ids := workEditionIDsFromCtx(st.o.Mode, wctx)
				out := ids[:0]
				for _, x := range ids {
					if x != id {
						out = append(out, x)
					}
				}
				st.setWorkEditions(workKey, out)
			}
			st.removeOverlay("work_editions", workKey, edKey)
		}
		for _, aid := range oldAuthors {
			st.removeOverlay("author_editions", "/authors/"+aid, edKey)
		}
		return nil
	}
	newCtx := st.buildAndSaveEdition(raw, key)
	edKey := "/books/" + id
	if e.Op == "add" {
		st.queueTrackedAdd(FamilyEds, id)
	}
	var newWorks, newAuthors []string
	for _, w := range workRefsFromCtx(st.o.Mode, newCtx) {
		newWorks = append(newWorks, textOf(w["id"]))
	}
	for _, a := range authorRefsFromCtx(st.o.Mode, newCtx) {
		newAuthors = append(newAuthors, textOf(a["id"]))
	}
	oldW := map[string]bool{}
	for _, w := range oldWorks {
		oldW[w] = true
	}
	newW := map[string]bool{}
	for _, w := range newWorks {
		newW[w] = true
	}
	for _, w := range oldWorks {
		if !newW[w] {
			workKey := "/works/" + w
			if wctx, ok := st.loadCtx(FamilyWorks, workKey); ok {
				ids := workEditionIDsFromCtx(st.o.Mode, wctx)
				out := ids[:0]
				for _, x := range ids {
					if x != id {
						out = append(out, x)
					}
				}
				st.setWorkEditions(workKey, out)
			}
			st.removeOverlay("work_editions", workKey, edKey)
		}
	}
	for _, w := range newWorks {
		workKey := "/works/" + w
		if wctx, ok := st.loadCtx(FamilyWorks, workKey); ok {
			ids := workEditionIDsFromCtx(st.o.Mode, wctx)
			found := false
			for _, x := range ids {
				if x == id {
					found = true
				}
			}
			if !found {
				ids = append(ids, id)
			}
			st.setWorkEditions(workKey, ids)
		}
		if !oldW[w] {
			st.appendOverlay("work_editions", workKey, edKey)
		}
	}
	oldA := map[string]bool{}
	for _, a := range oldAuthors {
		oldA[a] = true
	}
	newA := map[string]bool{}
	for _, a := range newAuthors {
		newA[a] = true
	}
	for a := range oldA {
		if !newA[a] {
			st.removeOverlay("author_editions", "/authors/"+a, edKey)
		}
	}
	for a := range newA {
		if !oldA[a] {
			st.appendOverlay("author_editions", "/authors/"+a, edKey)
		}
	}
	_ = oldAuthors
	_ = oldWorks
	return nil
}

func workRefsFromCtx(mode string, ctx map[string]any) []map[string]any {
	var out []map[string]any
	seen := map[string]bool{}
	if mode != "agent" {
		for _, w := range mapSlice(ctx["works"]) {
			id := textOf(w["id"])
			if id != "" && !seen[id] {
				seen[id] = true
				out = append(out, map[string]any{"id": id, "title": textOf(w["title"])})
			}
		}
	} else if sec := sectionByName(ctx, "Works"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			u := textOf(r["u"])
			if strings.HasPrefix(u, "/works/") {
				id := strings.TrimPrefix(u, "/works/")
				if !seen[id] {
					seen[id] = true
					out = append(out, map[string]any{"id": id, "title": textOf(r["v"])})
				}
			}
		}
	}
	return out
}

type event struct {
	Family     string          `json:"family"`
	Key        string          `json:"key"`
	ID         string          `json:"id"`
	Op         string          `json:"op"`
	Payload    json.RawMessage `json:"payload"`
	RedirectTo string          `json:"redirect_to"`
}

func (st *applyState) initRedirectStore(root string) error {
	st.redirectShards = map[int]map[string]string{}
	st.redirectOverlay = map[string]string{}
	shared := filepath.Join(root, "shared", "generated")
	if err := writeRedirectShardsFromCache(shared); err != nil {
		return err
	}
	ov := filepath.Join(shared, "redirects.overlay.tsv")
	if f, err := os.Open(ov); err == nil {
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				line = trimLineEnd(line)
				parts := strings.SplitN(string(line), "\t", 2)
				if len(parts) == 2 {
					st.redirectOverlay[parts[0]] = parts[1]
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
	lazyRedirectLookup = st.redirectLookup
	return nil
}

func (st *applyState) redirectLookup(key string) (string, bool) {
	if st.monthly != nil && st.monthly.redirectFinal != nil {
		v, ok := st.monthly.redirectFinal[key]
		return v, ok
	}
	if v, ok := st.redirectOverlay[key]; ok {
		if v == "!" || v == "" {
			return "", false
		}
		return v, true
	}
	b := hashBucket(key, NBuckets)
	m, ok := st.redirectShards[b]
	if !ok {
		m = map[string]string{}
		p := filepath.Join(st.o.Root, "shared", "generated", "redirect-shards", fmt.Sprintf("b%03d.tsv.gz", b))
		if f, err := os.Open(p); err == nil {
			if gz, e := gzip.NewReader(bufio.NewReaderSize(f, 1<<20)); e == nil {
				r := bufio.NewReaderSize(gz, 1<<20)
				for {
					line, err := r.ReadBytes('\n')
					if len(line) > 0 {
						line = trimLineEnd(line)
						parts := strings.SplitN(string(line), "\t", 2)
						if len(parts) == 2 && parts[0] != parts[1] {
							m[parts[0]] = parts[1]
						}
					}
					if err != nil {
						break
					}
				}
				gz.Close()
			}
			f.Close()
		}
		st.redirectShards[b] = m
	}
	v, ok := m[key]
	return v, ok
}

func writeRedirectShardsFromCache(shared string) error {
	dir := filepath.Join(shared, "redirect-shards")
	if entries, err := os.ReadDir(dir); err == nil && len(entries) >= NBuckets {
		return nil
	}
	src := filepath.Join(shared, "redirects.tsv.gz")
	sf, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer sf.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(sf, 1<<20))
	if err != nil {
		return err
	}
	defer gz.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	writers := make([]*gzip.Writer, NBuckets)
	files := make([]*os.File, NBuckets)
	defer func() {
		for i := 0; i < NBuckets; i++ {
			if writers[i] != nil {
				writers[i].Close()
			}
			if files[i] != nil {
				files[i].Close()
			}
		}
	}()
	get := func(b int) (*gzip.Writer, error) {
		if writers[b] != nil {
			return writers[b], nil
		}
		f, err := os.Create(filepath.Join(dir, fmt.Sprintf("b%03d.tsv.gz", b)))
		if err != nil {
			return nil, err
		}
		zw, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
		files[b] = f
		writers[b] = zw
		return zw, nil
	}
	r := bufio.NewReaderSize(gz, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = trimLineEnd(line)
			i := bytes.IndexByte(line, '\t')
			if i > 0 {
				from := string(line[:i])
				b := hashBucket(from, NBuckets)
				w, e := get(b)
				if e == nil {
					w.Write(line)
					w.Write([]byte("\n"))
				}
			}
		}
		if err != nil {
			break
		}
	}
	for i := 0; i < NBuckets; i++ {
		if writers[i] != nil {
			writers[i].Close()
			writers[i] = nil
			files[i].Close()
			files[i] = nil
		}
	}
	return nil
}

func loadCachedRedirects(root string) error {
	redirectMap = map[string]string{}
	deleteSet = map[string]bool{}
	p := filepath.Join(root, "shared", "generated", "redirects.tsv.gz")
	if f, err := os.Open(p); err == nil {
		if gz, e := gzip.NewReader(bufio.NewReaderSize(f, 1<<20)); e == nil {
			r := bufio.NewReaderSize(gz, 1<<20)
			for {
				line, err := r.ReadBytes('\n')
				if len(line) > 0 {
					line = trimLineEnd(line)
					parts := strings.SplitN(string(line), "\t", 2)
					if len(parts) == 2 && parts[0] != parts[1] {
						redirectMap[parts[0]] = parts[1]
					}
				}
				if err != nil {
					break
				}
			}
			gz.Close()
		}
		f.Close()
	}
	ov := filepath.Join(root, "shared", "generated", "redirects.overlay.tsv")
	if f, err := os.Open(ov); err == nil {
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				line = trimLineEnd(line)
				parts := strings.SplitN(string(line), "\t", 2)
				if len(parts) == 2 {
					if parts[1] == "!" {
						delete(redirectMap, parts[0])
					} else if parts[0] != parts[1] {
						redirectMap[parts[0]] = parts[1]
					}
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
	}
	return nil
}

func runApply(args []string) error {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(100)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(55 << 30)
	}
	fs := flag.NewFlagSet("apply", flag.ContinueOnError)
	root := fs.String("root", ".", "repository root")
	mode := fs.String("mode", "faithful", "faithful or agent")
	eventsPath := fs.String("events", "", "change events JSONL")
	outDir := fs.String("out", "", "output directory for apply artifacts")
	redirDir := fs.String("redirects-dir", "/data/raw/ol_dump_"+SnapshotDate, "redirects/deletes directory")
	rawDir := fs.String("raw", "", "old snapshot directory for monthly dependency/name/title maps")
	newRawDir := fs.String("new-raw", "", "new snapshot directory (for exact final delete-dump count metadata)")
	partN := fs.Int("partitions", 1, "partition count (1 disables partition-aware monthly apply)")
	partK := fs.Int("partition", 0, "target partition")
	workers := fs.Int("workers", 4, "raw scan workers for monthly dependency build")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *eventsPath == "" {
		return fmt.Errorf("--events required")
	}
	if *mode != "faithful" && *mode != "agent" {
		return fmt.Errorf("mode must be faithful or agent")
	}
	o := &prepOpts{Root: *root, Mode: *mode, RedirectsDir: *redirDir, Snapshot: SnapshotDate}
	if *outDir == "" {
		*outDir = filepath.Join(o.Root, ".tmp-apply")
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		return err
	}
	st := &applyState{o: o, authorCache: map[string]string{}, authorMissing: map[string]bool{},
		targets: map[string]map[string]bool{}, searchRows: map[string]map[string]any{},
		searchDeletes: map[string]bool{}, deleteBuckets: map[string]int{}, indexOverlay: map[string]map[string][]string{}, stats: map[string]int64{}, outDir: *outDir}
	if err := st.initRedirectStore(o.Root); err != nil {
		return err
	}
	t0 := time.Now()
	var lineNo int64
	if *partN > 1 {
		if *rawDir == "" {
			return fmt.Errorf("--raw required with --partitions > 1")
		}
		n, err := st.runMonthly(*eventsPath, *rawDir, *newRawDir, *partN, *partK, *workers)
		if err != nil {
			return err
		}
		lineNo = n
	} else {
		f, err := os.Open(*eventsPath)
		if err != nil {
			return err
		}
		defer f.Close()
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				lineNo++
				line = trimLineEnd(line)
				if len(line) > 0 {
					var ev event
					if e := json.Unmarshal(line, &ev); e != nil {
						return fmt.Errorf("event line %d: %w", lineNo, e)
					}
					var raw map[string]any
					if len(ev.Payload) > 0 && string(ev.Payload) != "null" && ev.Op != "redirect" && ev.Op != "unredirect" && ev.Op != "delete" {
						var perr error
						raw, perr = parseRecord(ev.Payload)
						if perr != nil {
							return fmt.Errorf("event line %d payload: %w", lineNo, perr)
						}
					}
					st.stats["events"]++
					switch ev.Op {
					case "redirect":
						st.redirectOps = append(st.redirectOps, map[string]any{"op": "redirect", "from": ev.Key, "to": ev.RedirectTo})
						st.stats["redirect"]++
					case "unredirect":
						st.redirectOps = append(st.redirectOps, map[string]any{"op": "unredirect", "from": ev.Key})
						st.stats["unredirect"]++
					default:
						switch ev.Family {
						case FamilyWorks:
							if e := st.handleWorkEvent(ev, raw); e != nil {
								return e
							}
							st.stats["works_"+ev.Op]++
						case FamilyAuth:
							if e := st.handleAuthorEvent(ev, raw); e != nil {
								return e
							}
							st.stats["authors_"+ev.Op]++
						case FamilyEds:
							if e := st.handleEditionEvent(ev, raw); e != nil {
								return e
							}
							st.stats["editions_"+ev.Op]++
						default:
							return fmt.Errorf("event line %d unknown family %q", lineNo, ev.Family)
						}
					}
				}
			}
			if err != nil {
				if err.Error() == "EOF" {
					break
				}
				return err
			}
		}
	}
	// Write artifacts.
	targetsOut := map[string][]string{}
	for proj, set := range st.targets {
		list := make([]string, 0, len(set))
		for n := range set {
			list = append(list, n)
		}
		sort.Strings(list)
		targetsOut[proj] = list
	}
	tb, _ := json.MarshalIndent(targetsOut, "", "  ")
	if err := writeFile(filepath.Join(*outDir, "targets.json"), tb); err != nil {
		return err
	}
	if !st.searchRowsWritten {
		sf, err := os.Create(filepath.Join(*outDir, "search-rows.jsonl"))
		if err != nil {
			return err
		}
		sw := bufio.NewWriterSize(sf, 1<<20)
		keys := make([]string, 0, len(st.searchRows))
		for k := range st.searchRows {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			b, _ := json.Marshal(st.searchRows[k])
			sw.Write(b)
			sw.WriteByte('\n')
		}
		sw.Flush()
		sf.Close()
	}
	df, _ := os.Create(filepath.Join(*outDir, "search-deletes.jsonl"))
	dw := bufio.NewWriter(df)
	for k := range st.searchDeletes {
		parts := strings.SplitN(k, "|", 2)
		if len(parts) == 2 {
			b, _ := json.Marshal(map[string]any{"family": parts[0], "id": parts[1], "bucket": st.deleteBuckets[k]})
			dw.Write(b)
			dw.WriteByte('\n')
		}
	}
	dw.Flush()
	df.Close()
	tf, _ := os.Create(filepath.Join(*outDir, "tracked-ops.jsonl"))
	tw := bufio.NewWriter(tf)
	seenOp := map[string]bool{}
	for _, op := range st.trackedOps {
		k, _ := json.Marshal(op)
		ks := string(k)
		if seenOp[ks] {
			continue
		}
		seenOp[ks] = true
		tw.Write(k)
		tw.WriteByte('\n')
	}
	tw.Flush()
	tf.Close()
	rf, _ := os.Create(filepath.Join(*outDir, "redirect-ops.jsonl"))
	rw := bufio.NewWriter(rf)
	for _, op := range st.redirectOps {
		b, _ := json.Marshal(op)
		rw.Write(b)
		rw.WriteByte('\n')
	}
	rw.Flush()
	rf.Close()
	st.stats["seconds"] = int64(time.Since(t0).Milliseconds())
	searchCount := len(st.searchRows)
	if st.searchRowsWritten {
		searchCount = st.searchRowCount
	}
	summary := map[string]any{"events": lineNo, "stats": st.stats, "targets": map[string]int{"works-and-authors": len(targetsOut["works-and-authors"]), "editions": len(targetsOut["editions"])}, "search_rows": searchCount, "search_deletes": len(st.searchDeletes), "seconds": round3(time.Since(t0).Seconds())}
	sb, _ := json.MarshalIndent(summary, "", "  ")
	_ = writeFile(filepath.Join(*outDir, "summary.json"), append(sb, '\n'))
	fmt.Println(string(sb))
	return nil
}

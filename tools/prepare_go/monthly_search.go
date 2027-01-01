package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

func familyFromCtxFam(cfam string) string {
	switch cfam {
	case "works":
		return FamilyWorks
	case "authors":
		return FamilyAuth
	case "books":
		return FamilyEds
	}
	return ""
}

func searchSourceDir(root, cfam string) string {
	if cfam == "books" {
		return filepath.Join(root, "editions", "generated", "search", "books")
	}
	return filepath.Join(root, "works-and-authors", "generated", "search", cfam)
}

func contextWorkTitleMapsForWorks(ctx map[string]any, mode string) []map[string]any {
	var out []map[string]any
	if ctx == nil {
		return out
	}
	if mode != "agent" {
		for _, e := range mapSlice(ctx["editions"]) {
			if t := textOf(e["title"]); t != "" {
				out = append(out, map[string]any{"title": t})
			}
		}
		return out
	}
	if sec := sectionByName(ctx, "Editions"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			u := textOf(r["u"])
			if !strings.HasPrefix(u, "/books/") {
				continue
			}
			if t := textOf(r["v"]); t != "" {
				out = append(out, map[string]any{"title": t})
			}
		}
	}
	return out
}

func contextWorkTitleMapsForAuthor(ctx map[string]any, mode string) []map[string]any {
	var out []map[string]any
	if ctx == nil {
		return out
	}
	if mode != "agent" {
		for _, w := range mapSlice(ctx["works"]) {
			if t := textOf(w["title"]); t != "" {
				out = append(out, map[string]any{"title": t})
			}
		}
		return out
	}
	if sec := sectionByName(ctx, "Works"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			if t := textOf(r["v"]); t != "" {
				out = append(out, map[string]any{"title": t})
			}
		}
	}
	return out
}

func contextWorkTitleMapsForEdition(ctx map[string]any, mode string, m *monthlyState) []map[string]any {
	var out []map[string]any
	if ctx == nil {
		return out
	}
	if mode != "agent" {
		for _, w := range mapSlice(ctx["works"]) {
			if t := textOf(w["title"]); t != "" {
				out = append(out, map[string]any{"title": t})
			}
		}
		return out
	}
	if sec := sectionByName(ctx, "Works"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			label := textOf(r["l"])
			u := textOf(r["u"])
			id := ""
			if strings.HasPrefix(u, "/works/") {
				id = strings.TrimPrefix(u, "/works/")
			} else if looksLikeWorkID(label) {
				id = label
			} else {
				continue
			}
			val := textOf(r["v"])
			if val == "" {
				continue
			}
			// Placeholder rows for missing/out-of-bucket works must not become titles.
			if val == "Work record "+id {
				actual := ""
				if m != nil {
					actual = m.workTitles[id]
				}
				if actual != val {
					continue
				}
			}
			out = append(out, map[string]any{"title": val})
		}
	}
	return out
}

func contextAuthorNames(ctx map[string]any, mode string) []string {
	var out []string
	if ctx == nil {
		return out
	}
	if mode != "agent" {
		for _, a := range mapSlice(ctx["authors"]) {
			if n := textOf(a["name"]); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	for _, a := range mapSlice(ctx["au"]) {
		if n := textOf(a["n"]); n != "" {
			out = append(out, n)
		}
	}
	return out
}

func authorRefsForMonthly(raw map[string]any, m *monthlyState) []map[string]any {
	refs := extractAuthors(raw)
	out := make([]map[string]any, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		canon, _, ok := resolveRedirect(ref, 64)
		if !ok {
			canon = ref
		}
		if seen[canon] {
			continue
		}
		seen[canon] = true
		id := idOfKey(canon)
		name, exists := "", false
		if m != nil {
			name, exists = m.authorNames[id]
		}
		entry := map[string]any{"id": id, "key": canon, "name": "", "url": ""}
		if exists && name != "" {
			entry["name"] = name
			entry["url"] = "/authors/" + id
		} else {
			entry["name"] = "Unknown author (" + id + ")"
			entry["missing"] = true
		}
		out = append(out, entry)
	}
	return out
}

func (st *applyState) addRouting(row map[string]any, cfam string, id string, ctx map[string]any) {
	fam := familyFromCtxFam(cfam)
	nb := st.routeBucketForCtx(fam, id, ctx)
	row["route_bucket"] = nb
	if fam == FamilyEds && st.monthly != nil {
		if ob, ok := st.monthly.editionRouteBucket[id]; ok && int(ob) != nb {
			row["old_route_bucket"] = int(ob)
		}
	}
}

func (st *applyState) buildDirectSearchRow(cfam, id string, raw, ctx map[string]any) map[string]any {
	fam := familyFromCtxFam(cfam)
	url := "/" + cfam + "/" + id
	var authors, worksArg, edsArg []map[string]any
	switch fam {
	case FamilyWorks:
		authors = authorRefsForMonthly(raw, st.monthly)
		edsArg = contextWorkTitleMapsForWorks(ctx, st.o.Mode)
	case FamilyAuth:
		worksArg = contextWorkTitleMapsForAuthor(ctx, st.o.Mode)
	case FamilyEds:
		authors = authorRefsForMonthly(raw, st.monthly)
		worksArg = contextWorkTitleMapsForEdition(ctx, st.o.Mode, st.monthly)
	}
	row := buildSearchRow(fam, id, url, raw, authors, worksArg, edsArg)
	st.addRouting(row, cfam, id, ctx)
	return row
}

func rowString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	return textOf(m[key])
}

func rowStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s, ok := it.(string); ok {
				out = append(out, s)
			} else if s := textOf(it); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func rawRowString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	v := m[key]
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return asString(x)
	}
	return textOf(v)
}

func rawRowStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s, ok := it.(string); ok {
				out = append(out, s)
			} else if s := textOf(it); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func buildSearchText(title, subtitle, desc string, subjects, authors, publishers, workTitles, identifiers []string) string {
	parts := []string{title, subtitle, desc, strings.Join(subjects, " "), strings.Join(authors, " "), strings.Join(publishers, " "), strings.Join(workTitles, " "), strings.Join(identifiers, " ")}
	text := strings.Join(parts, " ")
	if len(text) > 12000 {
		text = text[:12000]
	}
	return text
}

func (st *applyState) updateIndirectSearchRow(base map[string]any, cfam, id string, ctx map[string]any) map[string]any {
	fam := familyFromCtxFam(cfam)
	row := base
	if fam == FamilyWorks || fam == FamilyEds {
		row["authors"] = contextAuthorNames(ctx, st.o.Mode)
	}
	if fam == FamilyAuth {
		w := contextWorkTitleMapsForAuthor(ctx, st.o.Mode)
		titles := make([]string, 0, len(w))
		for _, x := range w {
			titles = append(titles, textOf(x["title"]))
		}
		if len(titles) > 0 {
			row["work_titles"] = titles
		} else {
			delete(row, "work_titles")
		}
	} else if fam == FamilyWorks {
		w := contextWorkTitleMapsForWorks(ctx, st.o.Mode)
		titles := make([]string, 0, len(w))
		for _, x := range w {
			if len(titles) >= 50 {
				break
			}
			if t := textOf(x["title"]); t != "" {
				titles = append(titles, t)
			}
		}
		if len(titles) > 0 {
			row["work_titles"] = titles
		} else {
			delete(row, "work_titles")
		}
	} else {
		w := contextWorkTitleMapsForEdition(ctx, st.o.Mode, st.monthly)
		titles := make([]string, 0, len(w))
		for _, x := range w {
			titles = append(titles, textOf(x["title"]))
		}
		if len(titles) > 0 {
			row["work_titles"] = titles
		} else {
			delete(row, "work_titles")
		}
	}
	subjects := rawRowStrings(row["subjects"])
	authors := rawRowStrings(row["authors"])
	publishers := rawRowStrings(row["publishers"])
	workTitles := rawRowStrings(row["work_titles"])
	identifiers := rawRowStrings(row["identifiers"])
	row["text"] = buildSearchText(rawRowString(row, "title"), rawRowString(row, "subtitle"), rawRowString(row, "description"), subjects, authors, publishers, workTitles, identifiers)
	st.addRouting(row, cfam, id, ctx)
	return row
}

func collectPendingSearchRows(st *applyState) map[string]bool {
	pending := map[string]bool{}
	for k := range st.searchRows {
		pending[k] = true
	}
	for _, set := range st.targets {
		for name := range set {
			parts := strings.Split(name, "/")
			if len(parts) != 3 {
				continue
			}
			cfam := parts[0]
			if familyFromCtxFam(cfam) == "" {
				continue
			}
			key := cfam + "|" + parts[2]
			pending[key] = true
		}
	}
	for k := range st.searchDeletes {
		delete(pending, k)
	}
	return pending
}

func extractJSONLineID(line []byte) string {
	needle := []byte(`"id":"`)
	i := bytes.Index(line, needle)
	if i < 0 {
		return ""
	}
	start := i + len(needle)
	j := bytes.IndexByte(line[start:], '"')
	if j < 0 {
		return ""
	}
	return string(line[start : start+j])
}

func baselineSearchBucket(m *monthlyState, cfam, id string) (int, error) {
	if cfam == "books" {
		if b, ok := m.editionRouteBucket[id]; ok {
			return int(b), nil
		}
		return 0, fmt.Errorf("no baseline route bucket for edition %s", id)
	}
	return hashBucket("/"+cfam+"/"+id, NBuckets), nil
}

// projectMonthlySearchRows projects final search documents using the same
// buildSearchRow function as clean preparation. Directly changed records use
// their final event payload; dependency-only targets keep their exact baseline
// raw fields and replace relationship authors/work_titles from final contexts.
func (st *applyState) projectMonthlySearchRows(phasePaths map[string]string) error {
	_ = phasePaths
	m := st.monthly
	pending := collectPendingSearchRows(st)
	outPath := filepath.Join(st.outDir, "search-rows.jsonl")
	of, err := os.Create(outPath)
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(of, 2<<20)
	var mu sync.Mutex
	seen := make(map[string]bool, len(pending))
	writeRow := func(key string, row map[string]any) error {
		b, e := json.Marshal(row)
		if e != nil {
			return e
		}
		mu.Lock()
		defer mu.Unlock()
		if seen[key] {
			return nil
		}
		if _, e = bw.Write(b); e != nil {
			return e
		}
		if e = bw.WriteByte('\n'); e != nil {
			return e
		}
		seen[key] = true
		return nil
	}
	// Direct add/update payloads (P0 only, collected during pre-scan).
	directPath := filepath.Join(st.outDir, ".apply-direct-payloads.tsv")
	if df, e := os.Open(directPath); e == nil {
		r := bufio.NewReaderSize(df, 2<<20)
		for {
			line, er := r.ReadBytes('\n')
			if len(line) > 0 {
				line = trimLineEnd(line)
				p := bytes.SplitN(line, []byte{'\t'}, 3)
				if len(p) == 3 {
					cfam := string(p[0])
					id := string(p[1])
					key := cfam + "|" + id
					if pending[key] && !seen[key] {
						raw, perr := parseRecord(p[2])
						if perr != nil {
							df.Close()
							of.Close()
							return fmt.Errorf("direct payload %s %s: %w", cfam, id, perr)
						}
						fam := familyFromCtxFam(cfam)
						ctx, ok := st.loadCtx(fam, "/"+cfam+"/"+id)
						if !ok {
							df.Close()
							of.Close()
							return fmt.Errorf("direct search target %s/%s has no final context", cfam, id)
						}
						row := st.buildDirectSearchRow(cfam, id, raw, ctx)
						if e = writeRow(key, row); e != nil {
							df.Close()
							of.Close()
							return e
						}
					}
				}
			}
			if er != nil {
				break
			}
		}
		df.Close()
	}

	// Remaining targets are dependency-only changes; update their exact baseline
	// search source rows from final relationship contexts.
	type srcJob struct {
		cfam   string
		bucket int
		ids    []string
	}
	jobMap := map[string]*srcJob{}
	for key := range pending {
		if seen[key] {
			continue
		}
		parts := strings.SplitN(key, "|", 2)
		if len(parts) != 2 {
			continue
		}
		cfam, id := parts[0], parts[1]
		if familyFromCtxFam(cfam) == "" {
			continue
		}
		b, e := baselineSearchBucket(m, cfam, id)
		if e != nil {
			of.Close()
			return e
		}
		gk := fmt.Sprintf("%s|%03d", cfam, b)
		j := jobMap[gk]
		if j == nil {
			j = &srcJob{cfam: cfam, bucket: b}
			jobMap[gk] = j
		}
		j.ids = append(j.ids, id)
	}
	jobs := make([]*srcJob, 0, len(jobMap))
	for _, j := range jobMap {
		sort.Strings(j.ids)
		jobs = append(jobs, j)
	}
	sort.Slice(jobs, func(i, j int) bool {
		if jobs[i].cfam != jobs[j].cfam {
			return jobs[i].cfam < jobs[j].cfam
		}
		return jobs[i].bucket < jobs[j].bucket
	})
	workers := 4
	if workers > len(jobs) {
		workers = len(jobs)
	}
	if workers < 1 {
		workers = 1
	}
	jobCh := make(chan *srcJob)
	var wg sync.WaitGroup
	errCh := make(chan error, workers+1)
	for wi := 0; wi < workers; wi++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobCh {
				need := make(map[string]bool, len(job.ids))
				for _, id := range job.ids {
					need[id] = true
				}
				path := filepath.Join(searchSourceDir(st.o.Root, job.cfam), fmt.Sprintf("b%03d.jsonl.gz", job.bucket))
				f, e := os.Open(path)
				if e != nil {
					errCh <- e
					return
				}
				gz, e := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
				if e != nil {
					f.Close()
					errCh <- e
					return
				}
				r := bufio.NewReaderSize(gz, 2<<20)
				for {
					line, er := r.ReadBytes('\n')
					if len(line) > 0 {
						line = trimLineEnd(line)
						if len(line) > 0 {
							id := extractJSONLineID(line)
							if id != "" && need[id] {
								var base map[string]any
								if e := json.Unmarshal(line, &base); e != nil {
									cerr := fmt.Errorf("baseline search decode %s/%s: %w", job.cfam, id, e)
									gz.Close()
									f.Close()
									errCh <- cerr
									return
								}
								fam := familyFromCtxFam(job.cfam)
								ctx, ok := st.loadCtx(fam, "/"+job.cfam+"/"+id)
								if !ok {
									cerr := fmt.Errorf("indirect search target %s/%s has no final context", job.cfam, id)
									gz.Close()
									f.Close()
									errCh <- cerr
									return
								}
								row := st.updateIndirectSearchRow(base, job.cfam, id, ctx)
								if e := writeRow(job.cfam+"|"+id, row); e != nil {
									gz.Close()
									f.Close()
									errCh <- e
									return
								}
							}
						}
					}
					if er != nil {
						break
					}
				}
				gz.Close()
				f.Close()
			}
		}()
	}
	for _, j := range jobs {
		jobCh <- j
	}
	close(jobCh)
	wg.Wait()
	close(errCh)
	for e := range errCh {
		if e != nil {
			of.Close()
			return e
		}
	}
	var missing []string
	for key := range pending {
		if !seen[key] {
			if len(missing) < 10 {
				missing = append(missing, key)
			}
		}
	}
	if len(missing) > 0 {
		of.Close()
		return fmt.Errorf("monthly search projection missing %d targets (e.g. %v)", len(pending)-len(seen), missing)
	}
	if e := bw.Flush(); e != nil {
		of.Close()
		return e
	}
	if e := of.Close(); e != nil {
		return e
	}
	st.searchRowCount = len(seen)
	st.searchRowsWritten = true
	return nil
}

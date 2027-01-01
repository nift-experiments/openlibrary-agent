package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type monthlyState struct {
	K, N                int
	rawDir              string
	newRawDir           string
	authorNames         map[string]string
	workTitles          map[string]string
	workToAuthors       map[string][]string
	authorToWorks       map[string][]string
	authorToEditions    map[string][]string
	editionToWorks      map[string][]string
	workToEditions      map[string][]string
	rawEditionSummaries map[string]map[string]any
	redirectFinal       map[string]string
	directTargets       map[string]bool
	stats               map[string]int64
	phaseSeconds        map[string]float64
	closureEvents       map[string]bool
	deletedKeys         map[string]bool
	editionRouteBucket  map[string]uint8
	workEditionsAll     map[string][]string
	p0AuthorWorks       map[string][]string
	p0AuthorEditions    map[string][]string
}

func newMonthlyState(rawDir string, K, N int) *monthlyState {
	return &monthlyState{K: K, N: N, rawDir: rawDir,
		authorNames: map[string]string{}, workTitles: map[string]string{},
		workToAuthors: map[string][]string{}, authorToWorks: map[string][]string{},
		authorToEditions: map[string][]string{}, editionToWorks: map[string][]string{},
		workToEditions: map[string][]string{}, rawEditionSummaries: map[string]map[string]any{},
		redirectFinal: map[string]string{}, directTargets: map[string]bool{},
		stats: map[string]int64{}, phaseSeconds: map[string]float64{}, closureEvents: map[string]bool{}, deletedKeys: map[string]bool{}, editionRouteBucket: map[string]uint8{}, workEditionsAll: map[string][]string{}, p0AuthorWorks: map[string][]string{}, p0AuthorEditions: map[string][]string{}}
}

func (m *monthlyState) isPart(fam, id string) bool {
	if m == nil || m.N <= 0 {
		return true
	}
	return int(partitionHashKey(fam+"/"+id)%uint64(m.N)) == m.K
}

func readGzipLines(path string, fn func(line string)) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return err
	}
	defer gz.Close()
	r := bufio.NewReaderSize(gz, 1<<20)
	for {
		line, err := r.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if line != "" {
			fn(line)
		}
		if err != nil {
			break
		}
	}
	return nil
}

func (m *monthlyState) loadEditionRouteBuckets(root string) error {
	dir := filepath.Join(root, "editions", "generated", "routes", "books")
	files, _ := filepath.Glob(filepath.Join(dir, "b*.tsv.gz"))
	for _, fp := range files {
		base := filepath.Base(fp)
		if len(base) < 5 || base[0] != 'b' {
			continue
		}
		var b int
		if _, err := fmt.Sscanf(base, "b%03d.tsv.gz", &b); err != nil {
			continue
		}
		err := readGzipLines(fp, func(line string) {
			id := strings.SplitN(line, "	", 2)[0]
			if id != "" {
				m.editionRouteBucket[id] = uint8(b)
			}
		})
		if err != nil {
			return err
		}
	}
	m.stats["edition_route_buckets"] = int64(len(m.editionRouteBucket))
	return nil
}

func (m *monthlyState) scanIndexes(root string) error {
	t0 := time.Now()
	shared := filepath.Join(root, "shared", "generated")
	scan := func(index string, fn func(key, rest string)) error {
		dir := filepath.Join(shared, "index", index)
		return filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() || !strings.HasSuffix(path, ".gz") {
				return nil
			}
			return readGzipLines(path, func(line string) {
				parts := strings.SplitN(line, "\t", 2)
				if len(parts) < 2 {
					return
				}
				fn(parts[0], parts[1])
			})
		})
	}
	var wg sync.WaitGroup
	errCh := make(chan error, 3)
	var cWE, cAW, cAE int64
	var kWE, kEW, kAW, kWA, kPW, kAE, kPAE int64
	wg.Add(3)
	go func() {
		defer wg.Done()
		err := scan("work_editions", func(key, rest string) {
			wk := idOfKey(key)
			ek := idOfKey(strings.SplitN(rest, "\t", 2)[0])
			if ek == "" || wk == "" {
				return
			}
			if m.isPart("books", ek) {
				m.workToEditions[wk] = append(m.workToEditions[wk], ek)
			}
			if m.isPart("works", wk) {
				m.editionToWorks[ek] = append(m.editionToWorks[ek], wk)
				m.workEditionsAll[wk] = append(m.workEditionsAll[wk], rest)
			}
			cWE++
		})
		kWE = int64(len(m.workToEditions))
		kEW = int64(len(m.editionToWorks))
		if err != nil {
			errCh <- err
		}
	}()
	go func() {
		defer wg.Done()
		err := scan("author_works", func(key, rest string) {
			aid := idOfKey(key)
			wk := idOfKey(strings.SplitN(rest, "\t", 2)[0])
			if aid == "" || wk == "" {
				return
			}
			if m.isPart("works", wk) {
				m.authorToWorks[aid] = append(m.authorToWorks[aid], wk)
			}
			if m.isPart("authors", aid) {
				m.workToAuthors[wk] = append(m.workToAuthors[wk], aid)
				m.p0AuthorWorks[aid] = append(m.p0AuthorWorks[aid], rest)
			}
			cAW++
		})
		kAW = int64(len(m.authorToWorks))
		kWA = int64(len(m.workToAuthors))
		kPW = int64(len(m.p0AuthorWorks))
		if err != nil {
			errCh <- err
		}
	}()
	go func() {
		defer wg.Done()
		err := scan("author_editions", func(key, rest string) {
			aid := idOfKey(key)
			ek := idOfKey(strings.SplitN(rest, "\t", 2)[0])
			if aid == "" || ek == "" {
				return
			}
			if m.isPart("books", ek) {
				m.authorToEditions[aid] = append(m.authorToEditions[aid], ek)
			}
			if m.isPart("authors", aid) {
				m.p0AuthorEditions[aid] = append(m.p0AuthorEditions[aid], rest)
			}
			cAE++
		})
		kAE = int64(len(m.authorToEditions))
		kPAE = int64(len(m.p0AuthorEditions))
		if err != nil {
			errCh <- err
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			return err
		}
	}
	m.phaseSeconds["scan_indexes"] = time.Since(t0).Seconds()
	m.stats["index_work_editions_lines"] = cWE
	m.stats["index_author_works_lines"] = cAW
	m.stats["index_author_editions_lines"] = cAE
	m.stats["deps_work_to_editions_keys"] = kWE
	m.stats["deps_edition_to_works_keys"] = kEW
	m.stats["deps_author_to_works_keys"] = kAW
	m.stats["deps_work_to_authors_keys"] = kWA
	m.stats["deps_author_to_editions_keys"] = kAE
	m.stats["p0_author_works_cache_keys"] = kPW
	m.stats["p0_author_editions_cache_keys"] = kPAE
	m.stats["p0_work_editions_cache_keys"] = int64(len(m.workEditionsAll))
	return nil
}

type rawLineRec struct {
	key     string
	payload []byte
}

func scanRawField(rawDir, fam string, workers int, field string) (map[string]string, int64, error) {
	out := map[string]string{}
	chans := make([]chan rawLineRec, workers)
	maps := make([]map[string]string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		chans[i] = make(chan rawLineRec, 2048)
		maps[i] = map[string]string{}
		wg.Add(1)
		go func(wi int) {
			defer wg.Done()
			local := maps[wi]
			for lr := range chans[wi] {
				k := idOfKey(lr.key)
				if k == "" {
					continue
				}
				r, err := parseRecord(lr.payload)
				if err != nil {
					continue
				}
				v := ""
				if fam == FamilyAuth {
					v = firstString(r, "name", "personal_name", "fuller_name")
				} else {
					v = firstString(r, field)
				}
				local[k] = v
			}
		}(i)
	}
	t0 := time.Now()
	_, err := iterRawFamily(rawDir, fam, func(key string, payload []byte, line int64) error {
		if key == "" {
			return nil
		}
		cp := make([]byte, len(payload))
		copy(cp, payload)
		chans[(line-1)%int64(workers)] <- rawLineRec{key: key, payload: cp}
		return nil
	})
	for i := range chans {
		close(chans[i])
	}
	wg.Wait()
	if err != nil {
		return nil, 0, err
	}
	for _, mp := range maps {
		for k, v := range mp {
			out[k] = v
		}
	}
	secs := time.Since(t0).Seconds()
	return out, int64(round3(secs) * 1000), nil
}

func buildAuthorNames(rawDir string, workers int) (map[string]string, error) {
	out := map[string]string{}
	chans := make([]chan rawLineRec, workers)
	maps := make([]map[string]string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		chans[i] = make(chan rawLineRec, 2048)
		maps[i] = map[string]string{}
		wg.Add(1)
		go func(wi int) {
			defer wg.Done()
			local := maps[wi]
			for lr := range chans[wi] {
				k := idOfKey(lr.key)
				if k == "" {
					continue
				}
				r, err := parseRecord(lr.payload)
				if err != nil {
					continue
				}
				name := firstString(r, "name", "personal_name", "fuller_name")
				if name == "" {
					name = k
				}
				local[k] = name
			}
		}(i)
	}
	_, err := iterRawFamily(rawDir, FamilyAuth, func(key string, payload []byte, line int64) error {
		if key == "" {
			return nil
		}
		cp := make([]byte, len(payload))
		copy(cp, payload)
		chans[(line-1)%int64(workers)] <- rawLineRec{key: key, payload: cp}
		return nil
	})
	for i := range chans {
		close(chans[i])
	}
	wg.Wait()
	if err != nil {
		return nil, err
	}
	for _, mp := range maps {
		for k, v := range mp {
			out[k] = v
		}
	}
	return out, nil
}

func buildWorkTitles(rawDir string, workers int) (map[string]string, error) {
	out := map[string]string{}
	chans := make([]chan rawLineRec, workers)
	maps := make([]map[string]string, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		chans[i] = make(chan rawLineRec, 4096)
		maps[i] = map[string]string{}
		wg.Add(1)
		go func(wi int) {
			defer wg.Done()
			local := maps[wi]
			for lr := range chans[wi] {
				k := idOfKey(lr.key)
				if k == "" {
					continue
				}
				r, err := parseRecord(lr.payload)
				if err != nil {
					continue
				}
				local[k] = firstString(r, "title")
			}
		}(i)
	}
	_, err := iterRawFamily(rawDir, FamilyWorks, func(key string, payload []byte, line int64) error {
		if key == "" {
			return nil
		}
		cp := make([]byte, len(payload))
		copy(cp, payload)
		chans[(line-1)%int64(workers)] <- rawLineRec{key: key, payload: cp}
		return nil
	})
	for i := range chans {
		close(chans[i])
	}
	wg.Wait()
	if err != nil {
		return nil, err
	}
	for _, mp := range maps {
		for k, v := range mp {
			out[k] = v
		}
	}
	return out, nil
}

func (m *monthlyState) prepareCaches(root string, workers int) error {
	t0 := time.Now()
	names, err := buildAuthorNames(m.rawDir, workers)
	if err != nil {
		return err
	}
	m.authorNames = names
	m.stats["base_author_names"] = int64(len(names))
	m.phaseSeconds["build_author_names"] = time.Since(t0).Seconds()

	t1 := time.Now()
	titles, err := buildWorkTitles(m.rawDir, workers)
	if err != nil {
		return err
	}
	m.workTitles = titles
	m.stats["base_work_titles"] = int64(len(titles))
	m.phaseSeconds["build_work_titles"] = time.Since(t1).Seconds()
	return nil
}

func normalizeRedirectTarget(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "\ufeff")
	if s == "" {
		return ""
	}
	if !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return s
}

func normalizeRedirectMapKey(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.HasPrefix(s, "/") {
		s = "/" + s
	}
	return s
}

func readRawRedirects(rawDir string) (map[string]string, error) {
	out := map[string]string{}
	p := filepath.Join(rawDir, fmt.Sprintf("ol_dump_redirects_%s.txt.gz", SnapshotDate))
	err := readGzipLines(p, func(line string) {
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) < 5 {
			return
		}
		r, err := parseRecord([]byte(parts[4]))
		if err != nil {
			return
		}
		loc := normalizeRedirectTarget(valString(r["location"]))
		if loc != "" {
			out[normalizeRedirectMapKey(parts[1])] = loc
		}
	})
	return out, err
}

func readBaselineResolvedRedirects(root string) (map[string]string, error) {
	out := map[string]string{}
	p := filepath.Join(root, "shared", "generated", "redirects.tsv.gz")
	err := readGzipLines(p, func(line string) {
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) == 2 {
			k := normalizeRedirectMapKey(parts[0])
			v := normalizeRedirectTarget(parts[1])
			if k != "" && v != "" && k != v {
				out[k] = v
			}
		}
	})
	return out, err
}

func resolveChainMap(mp map[string]string, key string) (string, bool) {
	cur := normalizeRedirectMapKey(key)
	seen := 0
	visited := map[string]bool{}
	for {
		nxt, ok := mp[cur]
		if !ok {
			return cur, true
		}
		nxt = normalizeRedirectTarget(nxt)
		if nxt == "" {
			return cur, false
		}
		if visited[cur] {
			return cur, false
		}
		visited[cur] = true
		seen++
		if seen > 64 {
			return cur, false
		}
		if nxt == key {
			return cur, false
		}
		cur = nxt
	}
}

func (st *applyState) setWorkMissingInEditions(workKey string, editionIDs []string) {
	wid := idOfKey(workKey)
	for _, eid := range editionIDs {
		ectx, ok := st.loadCtx(FamilyEds, "/books/"+eid)
		if !ok {
			continue
		}
		changed := false
		matched := false
		placeholder := "Work record " + wid
		if st.o.Mode != "agent" {
			for _, w := range mapSlice(ectx["works"]) {
				if textOf(w["id"]) == wid {
					matched = true
					if textOf(w["title"]) != "" || textOf(w["url"]) != "" {
						w["title"] = ""
						w["url"] = ""
						changed = true
					}
				}
			}
		} else if sec := sectionByName(ectx, "Works"); sec != nil {
			for _, r := range mapSlice(sec["r"]) {
				if textOf(r["u"]) == "/works/"+wid || textOf(r["l"]) == wid {
					matched = true
					if textOf(r["l"]) != wid || textOf(r["v"]) != placeholder || textOf(r["u"]) != "" {
						r["l"] = wid
						r["v"] = placeholder
						delete(r, "u")
						changed = true
					}
				}
			}
		}
		if matched {
			if changed {
				_ = st.saveCtx(FamilyEds, "/books/"+eid, ectx)
			}
			// Re-queue even when the context was already converged, so a replay
			// after interruption still emits the target and search overlay.
			st.addTarget(FamilyEds, eid)
			st.queueSearchFromCtx(FamilyEds, eid, ectx)
		}
	}
}

func (st *applyState) updateWorkTitleInEditionsByIDs(workKey, title string, editionIDs []string) {
	wid := idOfKey(workKey)
	for _, eid := range editionIDs {
		ectx, ok := st.loadCtx(FamilyEds, "/books/"+eid)
		if !ok {
			continue
		}
		changed := false
		matched := false
		bucket := hashBucket("/books/"+eid, NBuckets)
		// Edition works links follow the routing bucket of the edition's
		// primary work; refs in other buckets or non-project works must use
		// the placeholder form, matching clean preparation.
		if st.o.Mode != "agent" {
			works := mapSlice(ectx["works"])
			for _, w := range works {
				if id := textOf(w["id"]); id != "" && looksLikeWorkID(id) {
					bucket = hashBucket("/works/"+id, NBuckets)
					break
				}
			}
		} else if sec := sectionByName(ectx, "Works"); sec != nil {
			for _, r := range mapSlice(sec["r"]) {
				id := textOf(r["l"])
				if u := textOf(r["u"]); strings.HasPrefix(u, "/works/") {
					id = strings.TrimPrefix(u, "/works/")
				}
				if looksLikeWorkID(id) {
					bucket = hashBucket("/works/"+id, NBuckets)
					break
				}
			}
		}
		bucketOK := workExistsFinal(st.monthly, wid) && hashBucket("/works/"+wid, NBuckets) == bucket
		val := title
		if !bucketOK || val == "" {
			val = "Work record " + wid
		}
		if st.o.Mode != "agent" {
			for _, w := range mapSlice(ectx["works"]) {
				if textOf(w["id"]) == wid {
					matched = true
					nt, nu := "", ""
					if bucketOK {
						nt, nu = val, "/works/"+wid
					}
					if textOf(w["title"]) != nt || textOf(w["url"]) != nu {
						w["title"] = nt
						w["url"] = nu
						changed = true
					}
				}
			}
		} else if sec := sectionByName(ectx, "Works"); sec != nil {
			for _, r := range mapSlice(sec["r"]) {
				if textOf(r["u"]) == "/works/"+wid || textOf(r["l"]) == wid {
					matched = true
					if bucketOK {
						if textOf(r["l"]) != wid || textOf(r["v"]) != val || textOf(r["u"]) != "/works/"+wid {
							r["l"] = wid
							r["v"] = val
							r["u"] = "/works/" + wid
							changed = true
						}
					} else if textOf(r["l"]) != wid || textOf(r["v"]) != val || textOf(r["u"]) != "" {
						r["l"] = wid
						r["v"] = val
						delete(r, "u")
						changed = true
					}
				}
			}
		}
		if matched {
			if changed {
				_ = st.saveCtx(FamilyEds, "/books/"+eid, ectx)
			}
			st.addTarget(FamilyEds, eid)
			st.queueSearchFromCtx(FamilyEds, eid, ectx)
		}
	}
}

func (st *applyState) workIDsFromCtxSafe(workKey string) []string {
	ctx, ok := st.loadCtx(FamilyWorks, workKey)
	if !ok {
		return nil
	}
	return workEditionIDsFromCtx(st.o.Mode, ctx)
}

func (st *applyState) updateWorkEditionRelation(workKey, editionID string, present bool) {
	wctx, ok := st.loadCtx(FamilyWorks, workKey)
	if ok {
		ids := workEditionIDsFromCtx(st.o.Mode, wctx)
		out := make([]string, 0, len(ids)+1)
		found := false
		for _, x := range ids {
			if x == editionID {
				found = true
				continue
			}
			out = append(out, x)
		}
		if present {
			out = append(out, editionID)
			st.setWorkEditions(workKey, out)
		} else if found {
			st.setWorkEditions(workKey, out)
		}
	}
	edKey := "/books/" + editionID
	if present {
		st.appendOverlay("work_editions", workKey, edKey)
	} else {
		st.removeOverlay("work_editions", workKey, edKey)
	}
}

func contains(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
func workIDsFromBaselineCtx(st *applyState, workKey string) []string {
	return st.workIDsFromCtxSafe(workKey)
}

func (st *applyState) markClosure(family, id string) {
	m := st.monthly
	if m == nil {
		return
	}
	m.closureEvents[family+"/"+id] = true
}

func (st *applyState) applyEditionEventDeps(ev event, raw map[string]any) error {
	m := st.monthly
	id := idOfKey(ev.Key)
	oldWorks := append([]string(nil), m.editionToWorks[id]...)
	newWorksSet := map[string]bool{}
	if ev.Op != "delete" && raw != nil {
		for _, ref := range extractWorks(raw) {
			canon, _, ok := resolveRedirect(ref, 64)
			if !ok {
				canon = ref
			}
			wid := idOfKey(canon)
			if wid != "" && m.isPart("works", wid) {
				newWorksSet[wid] = true
			}
		}
	}
	oldSet := map[string]bool{}
	for _, w := range oldWorks {
		oldSet[w] = true
	}
	affected := false
	if ev.Op != "delete" {
		// raw summary for every edition event
		e := &EditionEntry{Key: ev.Key, ID: id, Title: firstString(raw, "title"), Raw: raw}
		m.rawEditionSummaries[id] = buildEditionSummary(e)
	}
	for _, wid := range oldWorks {
		if ev.Op == "delete" || !newWorksSet[wid] {
			st.updateWorkEditionRelation("/works/"+wid, id, false)
			affected = true
		}
	}
	if ev.Op != "delete" {
		for wid := range newWorksSet {
			// ensure relation exists / refresh summary row even if old relation
			st.updateWorkEditionRelation("/works/"+wid, id, true)
			affected = true
		}
	}
	if ev.Op == "delete" {
		delete(m.rawEditionSummaries, id)
	}
	if affected {
		st.markClosure("editions", id)
		m.stats["cross_editions_relevant"]++
	}
	return nil
}

func (st *applyState) applyAuthorEventDeps(ev event, raw map[string]any) error {
	m := st.monthly
	id := idOfKey(ev.Key)
	name := m.authorNames[id]
	exists := name != ""
	affected := false
	for _, wid := range m.authorToWorks[id] {
		st.updateAuthorInWorkContext("/works/"+wid, id, name, exists)
		affected = true
	}
	for _, eid := range m.authorToEditions[id] {
		st.updateAuthorInEditionContext("/books/"+eid, id, name, exists)
		affected = true
	}
	if affected {
		st.markClosure("authors", id)
		m.stats["cross_authors_relevant"]++
	}
	return nil
}

func (st *applyState) applyWorkEventDeps(ev event, raw map[string]any) error {
	m := st.monthly
	id := idOfKey(ev.Key)
	oldAuthors := append([]string(nil), m.workToAuthors[id]...)
	newAuthorsSet := map[string]bool{}
	if ev.Op != "delete" && raw != nil {
		for _, ref := range extractAuthors(raw) {
			canon, _, ok := resolveRedirect(ref, 64)
			if !ok {
				canon = ref
			}
			aid := idOfKey(canon)
			if aid != "" && m.isPart("authors", aid) {
				newAuthorsSet[aid] = true
			}
		}
	}
	oldASet := map[string]bool{}
	for _, a := range oldAuthors {
		oldASet[a] = true
	}
	title := ""
	year := ""
	if ev.Op != "delete" && raw != nil {
		title = firstString(raw, "title")
		year = extractYear(firstString(raw, "first_publish_date"))
	}
	affected := false
	for _, aid := range oldAuthors {
		if ev.Op == "delete" || !newAuthorsSet[aid] {
			st.updateWorkInAuthorPage("/authors/"+aid, id, "", "", false)
			affected = true
			st.removeRelationsPrefix("author_works", "/authors/"+aid, ev.Key+"\t")
		}
	}
	if ev.Op != "delete" {
		for aid := range newAuthorsSet {
			st.updateWorkInAuthorPage("/authors/"+aid, id, title, year, true)
			affected = true
			if !oldASet[aid] {
				st.authorWorkRelationAdd("/authors/"+aid, ev.Key, title, year)
			}
		}
	}
	eds := append([]string(nil), m.workToEditions[id]...)
	if len(eds) > 0 {
		if ev.Op == "delete" {
			st.setWorkMissingInEditions(ev.Key, eds)
			affected = true
		} else {
			st.updateWorkTitleInEditionsByIDs(ev.Key, title, eds)
			affected = true
		}
	}
	if affected {
		st.markClosure("works", id)
		m.stats["cross_works_relevant"]++
	}
	return nil
}

func (st *applyState) processMonthlyEvent(ev event, raw map[string]any, phase string, pK int) error {
	fam := ev.Family
	if fam == "redirect" {
		return nil
	}
	if ev.Op == "delete" {
		st.monthly.deletedKeys[ev.Key] = true
	}
	outFam := fam
	if fam == "editions" {
		outFam = "books"
	}
	isDirect := int(partitionHashKey(outFam+"/"+ev.ID)%uint64(st.monthly.N)) == st.monthly.K
	if isDirect {
		// existing handlers (with global caches patched in apply.go)
		var err error
		switch fam {
		case FamilyWorks:
			err = st.handleWorkEvent(ev, raw)
			st.stats["works_"+ev.Op]++
		case FamilyAuth:
			err = st.handleAuthorEvent(ev, raw)
			st.stats["authors_"+ev.Op]++
		case FamilyEds:
			oldCtx, hadOld := st.loadCtx(FamilyEds, ev.Key)
			if ev.Op != "delete" && raw != nil {
				st.monthly.rawEditionSummaries[ev.ID] = buildEditionSummary(&EditionEntry{Key: ev.Key, ID: ev.ID, Title: firstString(raw, "title"), Raw: raw})
			}
			if ev.Op == "delete" {
				delete(st.monthly.rawEditionSummaries, ev.ID)
			}
			err = st.handleEditionEvent(ev, raw)
			st.stats["editions_"+ev.Op]++
			if err == nil {
				st.syncMonthlyEditionDeps(ev, oldCtx, hadOld, raw)
			}
		}
		if err != nil {
			return err
		}
		if ev.Op != "delete" {
			proj := st.projName(fam)
			st.monthly.directTargets[proj+":"+st.o.trackedName(fam, ev.ID)] = true
		}
		st.monthly.stats["direct_"+fam+"_"+ev.Op]++
		return nil
	}
	// cross-partition dependency effect
	st.monthly.stats["cross_"+fam+"_"+ev.Op]++
	switch fam {
	case FamilyWorks:
		return st.applyWorkEventDeps(ev, raw)
	case FamilyAuth:
		return st.applyAuthorEventDeps(ev, raw)
	case FamilyEds:
		return st.applyEditionEventDeps(ev, raw)
	}
	return nil
}

func numOf(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		var n int64
		for _, c := range strings.TrimSpace(x) {
			if c < '0' || c > '9' {
				continue
			}
			n = n*10 + int64(c-'0')
		}
		return n
	}
	return 0
}

func loadJSONMap(path string) map[string]any {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}
func writeJSONMap(path string, m map[string]any) error {
	b, _ := json.Marshal(m)
	return os.WriteFile(path, b, 0o644)
}
func setKVSectionRow(m map[string]any, secName, label, value string) {
	secs := mapSlice(m["sec"])
	for _, sec := range secs {
		if textOf(sec["h"]) != secName {
			continue
		}
		for _, r := range mapSlice(sec["r"]) {
			if textOf(r["l"]) == label {
				r["v"] = value
				return
			}
		}
	}
}
func countGzipLines(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	r := bufio.NewReaderSize(gz, 2<<20)
	n := 0
	for {
		_, err := r.ReadBytes('\n')
		n++
		if err != nil {
			if err.Error() == "EOF" {
				return n - 1, nil
			}
			return n, err
		}
	}
}

func (st *applyState) updateBasePages(root string, finalDeletesOverride int) {
	m := st.monthly
	baseStats := loadJSONMap(filepath.Join(root, "shared", "generated", "stats.json"))
	bw := 0
	ba := 0
	be := 0
	if baseStats != nil {
		bw = int(numOf(baseStats["works_prepared"]))
		ba = int(numOf(baseStats["authors_prepared"]))
		be = int(numOf(baseStats["editions_prepared"]))
	}
	// baseline base index values for redirects/deletes
	indexPath := filepath.Join(root, "works-and-authors", "generated", "data", "pages", "index.json")
	idx := loadJSONMap(indexPath)
	baseDel := 0
	if idx != nil {
		for _, sec := range mapSlice(idx["sec"]) {
			if textOf(sec["h"]) != "Snapshot inventory" {
				continue
			}
			for _, r := range mapSlice(sec["r"]) {
				switch textOf(r["l"]) {
				case "Deleted records excluded":
					baseDel = int(numOf(r["v"]))
				}
			}
		}
	}
	// direct p0 record count deltas
	w := bw + int(m.stats["direct_works_add"]) - int(m.stats["direct_works_delete"])
	a := ba + int(m.stats["direct_authors_add"]) - int(m.stats["direct_authors_delete"])
	e := be + int(m.stats["direct_editions_add"]) - int(m.stats["direct_editions_delete"])
	// final delete count = baseline deleted + delete-event keys that are not redirect sources
	delDelta := 0
	for key := range m.deletedKeys {
		if _, isred := m.redirectFinal[key]; !isred {
			delDelta++
		}
	}
	finalDel := baseDel + delDelta
	if finalDeletesOverride >= 0 {
		finalDel = finalDeletesOverride
	}
	finalRedir := len(m.redirectFinal)
	total := w + a + e
	// update WA pages
	waPages := filepath.Join(root, "works-and-authors", "generated", "data", "pages")
	names := []string{"index", "works", "authors", "about", "developers"}
	changed := map[string]bool{}
	for _, name := range names {
		p := filepath.Join(waPages, name+".json")
		obj := loadJSONMap(p)
		if obj == nil {
			continue
		}
		before, _ := json.Marshal(obj)
		switch name {
		case "index":
			setKVSectionRow(obj, "Snapshot inventory", "Works", itoa(w))
			setKVSectionRow(obj, "Snapshot inventory", "Editions", itoa(e))
			setKVSectionRow(obj, "Snapshot inventory", "Authors", itoa(a))
			setKVSectionRow(obj, "Snapshot inventory", "Total canonical record pages", itoa(total))
			setKVSectionRow(obj, "Snapshot inventory", "Resolved redirects", itoa(finalRedir))
			setKVSectionRow(obj, "Snapshot inventory", "Deleted records excluded", itoa(finalDel))
		case "works":
			obj["st"] = itoa(w) + " work records in the pinned " + SnapshotDate + " snapshot."
		case "authors":
			obj["st"] = itoa(a) + " author records in the pinned " + SnapshotDate + " snapshot."
		case "about":
			setKVSectionRow(obj, "Scope", "Works", itoa(w))
			setKVSectionRow(obj, "Scope", "Authors", itoa(a))
			setKVSectionRow(obj, "Scope", "Editions", itoa(e))
		case "developers":
			secs := mapSlice(obj["sec"])
			for _, sec := range secs {
				if textOf(sec["h"]) != "Architecture" {
					continue
				}
				for _, r := range mapSlice(sec["r"]) {
					if textOf(r["l"]) == "Snapshot counts" {
						r["v"] = itoa(w) + " works, " + itoa(a) + " authors, " + itoa(e) + " editions"
					}
				}
			}
		}
		after, _ := json.Marshal(obj)
		if string(before) != string(after) {
			_ = writeJSONMap(p, obj)
			changed[name] = true
			if name == "index" {
				_ = writeJSONMap(filepath.Join(waPages, ".json"), obj)
			}
		}
	}
	for _, name := range names {
		if changed[name] {
			key := name
			if name == "index" {
				key = "/"
			}
			if st.targets["works-and-authors"] == nil {
				st.targets["works-and-authors"] = map[string]bool{}
			}
			st.targets["works-and-authors"][key] = true
		}
	}
	// editions base book page
	bp := filepath.Join(root, "editions", "generated", "data", "pages", "books.json")
	bobj := loadJSONMap(bp)
	if bobj != nil {
		before, _ := json.Marshal(bobj)
		bobj["st"] = itoa(e) + " edition records in the pinned " + SnapshotDate + " snapshot."
		after, _ := json.Marshal(bobj)
		if string(before) != string(after) {
			_ = writeJSONMap(bp, bobj)
			if st.targets["editions"] == nil {
				st.targets["editions"] = map[string]bool{}
			}
			st.targets["editions"]["books"] = true
		}
	}
	m.stats["base_final_counts"] = int64(w + a + e)
	m.stats["base_final_redirects"] = int64(finalRedir)
	m.stats["base_final_deletes"] = int64(finalDel)
}

func (st *applyState) runMonthly(eventsPath, rawDir, newRawDir string, partN, partK, workers int) (int64, error) {
	m := newMonthlyState(rawDir, partK, partN)
	m.newRawDir = newRawDir
	st.monthly = m
	t0 := time.Now()
	if err := m.scanIndexes(st.o.Root); err != nil {
		return 0, err
	}
	if err := m.loadEditionRouteBuckets(st.o.Root); err != nil {
		return 0, err
	}
	if err := m.prepareCaches(st.o.Root, workers); err != nil {
		return 0, err
	}

	// Pre-scan once: update final names/titles, resolve raw redirects, split record
	// events into per-family phase files, and cache final raw payloads for direct
	// P0 additions/updates so search rows can be rebuilt without a full raw scan.
	directRedir := map[string]string{}
	rawRedir, err := readRawRedirects(rawDir)
	if err != nil {
		return 0, err
	}
	for k, v := range rawRedir {
		directRedir[k] = v
	}
	rawRedirectOps := int64(0)
	phasePaths := map[string]string{}
	phaseFiles := map[string]*os.File{}
	phaseWriters := map[string]*bufio.Writer{}
	for _, fam := range []string{FamilyAuth, FamilyEds, FamilyWorks} {
		path := filepath.Join(st.outDir, ".apply-events-"+fam+".jsonl")
		f, e := os.Create(path)
		if e != nil {
			return 0, e
		}
		phasePaths[fam] = path
		phaseFiles[fam] = f
		phaseWriters[fam] = bufio.NewWriterSize(f, 2<<20)
	}
	directPath := filepath.Join(st.outDir, ".apply-direct-payloads.tsv")
	directF, err := os.Create(directPath)
	if err != nil {
		return 0, err
	}
	directW := bufio.NewWriterSize(directF, 2<<20)
	cleanupPaths := []string{directPath}
	for _, p := range phasePaths {
		cleanupPaths = append(cleanupPaths, p)
	}
	defer func() {
		for _, p := range cleanupPaths {
			_ = os.Remove(p)
		}
	}()

	f, err := os.Open(eventsPath)
	if err != nil {
		return 0, err
	}
	r := bufio.NewReaderSize(f, 2<<20)
	var preLines int64
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			preLines++
			rawLine := trimLineEnd(line)
			if len(rawLine) > 0 {
				var ev event
				if e := json.Unmarshal(rawLine, &ev); e != nil {
					f.Close()
					return 0, fmt.Errorf("monthly event line %d: %w", preLines, e)
				}
				if ev.Family == "redirect" {
					rawRedirectOps++
					key := normalizeRedirectMapKey(ev.Key)
					if ev.Op == "redirect" {
						to := normalizeRedirectTarget(ev.RedirectTo)
						if to != "" {
							directRedir[key] = to
						} else {
							delete(directRedir, key)
						}
						m.stats["redirect_events"]++
					} else if ev.Op == "unredirect" {
						delete(directRedir, key)
						m.stats["unredirect_events"]++
					}
					continue
				}
				if w := phaseWriters[ev.Family]; w != nil {
					w.Write(rawLine)
					w.WriteByte('\n')
				}
				if ev.Family == FamilyAuth && len(ev.Payload) > 0 && (ev.Op == "add" || ev.Op == "update") {
					if raw, e := parseRecord(ev.Payload); e == nil {
						name := firstString(raw, "name", "personal_name", "fuller_name")
						if name == "" {
							name = ev.ID
						}
						m.authorNames[ev.ID] = name
					}
				} else if ev.Family == FamilyAuth && ev.Op == "delete" {
					delete(m.authorNames, ev.ID)
				} else if ev.Family == FamilyWorks && len(ev.Payload) > 0 && (ev.Op == "add" || ev.Op == "update") {
					if raw, e := parseRecord(ev.Payload); e == nil {
						m.workTitles[ev.ID] = firstString(raw, "title")
					}
				} else if ev.Family == FamilyWorks && ev.Op == "delete" {
					delete(m.workTitles, ev.ID)
				}
				if (ev.Op == "add" || ev.Op == "update") && len(ev.Payload) > 0 && string(ev.Payload) != "null" && ev.ID != "" {
					outFam := ctxFamilyForDump(ev.Family)
					if int(partitionHashKey(outFam+"/"+ev.ID)%uint64(partN)) == partK {
						directW.WriteString(outFam)
						directW.WriteByte('\t')
						directW.WriteString(ev.ID)
						directW.WriteByte('\t')
						directW.Write(ev.Payload)
						directW.WriteByte('\n')
					}
				}
			}
		}
		if err != nil {
			break
		}
	}
	f.Close()
	for _, fam := range []string{FamilyAuth, FamilyEds, FamilyWorks} {
		phaseWriters[fam].Flush()
		phaseFiles[fam].Close()
	}
	directW.Flush()
	directF.Close()
	m.stats["pre_lines"] = preLines
	m.stats["raw_redirect_ops"] = rawRedirectOps

	baseResolved, err := readBaselineResolvedRedirects(st.o.Root)
	if err != nil {
		return 0, err
	}
	finalResolved := map[string]string{}
	for key, val := range directRedir {
		target, ok := resolveChainMap(directRedir, key)
		target = normalizeRedirectTarget(target)
		if !ok || target == "" || target == key {
			_ = val
			continue
		}
		finalResolved[key] = target
	}
	m.redirectFinal = finalResolved
	allKeys := map[string]bool{}
	for k := range baseResolved {
		allKeys[k] = true
	}
	for k := range finalResolved {
		allKeys[k] = true
	}
	keys := make([]string, 0, len(allKeys))
	for k := range allKeys {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		nv, nok := finalResolved[k]
		ov, ook := baseResolved[k]
		if nok {
			if !ook || ov != nv {
				st.redirectOps = append(st.redirectOps, map[string]any{"op": "redirect", "from": k, "to": nv})
			}
		} else if ook {
			st.redirectOps = append(st.redirectOps, map[string]any{"op": "unredirect", "from": k})
		}
	}
	m.stats["final_resolved_redirects"] = int64(len(finalResolved))
	m.stats["redirect_delta_ops"] = int64(len(st.redirectOps))
	m.phaseSeconds["pre_scan_redirects_caches"] = time.Since(t0).Seconds()

	phases := []struct {
		name string
		fam  string
	}{{"authors", FamilyAuth}, {"editions", FamilyEds}, {"works", FamilyWorks}}
	for _, ph := range phases {
		pt := time.Now()
		var lines int64
		f, err := os.Open(phasePaths[ph.fam])
		if err != nil {
			return 0, err
		}
		r := bufio.NewReaderSize(f, 2<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				lines++
				line = trimLineEnd(line)
				if len(line) > 0 {
					var ev event
					if e := json.Unmarshal(line, &ev); e != nil {
						f.Close()
						return 0, fmt.Errorf("monthly phase %s line %d: %w", ph.name, lines, e)
					}
					var raw map[string]any
					if len(ev.Payload) > 0 && string(ev.Payload) != "null" && ev.Op != "delete" {
						var perr error
						raw, perr = parseRecord(ev.Payload)
						if perr != nil {
							f.Close()
							return 0, fmt.Errorf("monthly phase %s payload line %d: %w", ph.name, lines, perr)
						}
					}
					if e := st.processMonthlyEvent(ev, raw, ph.name, partK); e != nil {
						f.Close()
						return 0, e
					}
				}
			}
			if err != nil {
				break
			}
		}
		f.Close()
		m.phaseSeconds["phase_"+ph.name] = time.Since(pt).Seconds()
	}
	// Propagate redirect changes after all event phases so newly added author/
	// work pages exist and can receive linked works/editions.
	rt := time.Now()
	if err := st.propagateRedirectChanges(rawRedir, directRedir, baseResolved, finalResolved); err != nil {
		return 0, err
	}
	m.phaseSeconds["propagate_redirects"] = time.Since(rt).Seconds()
	finalDeletes := -1
	if newRawDir != "" {
		delPath := filepath.Join(newRawDir, "ol_dump_deletes_"+SnapshotDate+".txt.gz")
		if n, err := countGzipLines(delPath); err == nil {
			finalDeletes = n
			m.stats["new_delete_dump_lines"] = int64(n)
		}
	}
	st.updateBasePages(st.o.Root, finalDeletes)
	// Release dependency caches before projecting the final search rows.
	m.workToEditions = nil
	m.editionToWorks = nil
	m.authorToWorks = nil
	m.authorToEditions = nil
	m.workToAuthors = nil
	m.workEditionsAll = nil
	m.p0AuthorWorks = nil
	m.p0AuthorEditions = nil
	m.rawEditionSummaries = nil
	m.deletedKeys = nil
	st.authorCache = nil
	st.authorMissing = nil
	st.indexOverlay = nil
	st.redirectShards = nil
	st.redirectOverlay = nil
	if err := st.projectMonthlySearchRows(phasePaths); err != nil {
		return 0, err
	}
	m.stats["events_total"] = preLines
	m.stats["closure_events"] = int64(len(m.closureEvents))
	totalTargets := 0
	recordTargets := 0
	baseTargets := 0
	indirect := 0
	for proj, set := range st.targets {
		for name := range set {
			totalTargets++
			parts := strings.Split(name, "/")
			if len(parts) == 3 {
				recordTargets++
				if !m.directTargets[proj+":"+name] {
					indirect++
				}
			} else {
				baseTargets++
			}
		}
	}
	m.stats["direct_targets"] = int64(len(m.directTargets))
	m.stats["total_targets"] = int64(totalTargets)
	m.stats["record_targets"] = int64(recordTargets)
	m.stats["base_targets"] = int64(baseTargets)
	m.stats["indirect_targets"] = int64(indirect)
	m.stats["search_rows"] = int64(st.searchRowCount)
	m.stats["search_deletes"] = int64(len(st.searchDeletes))
	m.stats["razed_redirect_delta_ops"] = int64(len(st.redirectOps))
	if p := os.Getenv("MONTHLY_STATS_OUT"); p != "" {
		b, _ := json.MarshalIndent(map[string]any{"stats": m.stats, "phase_seconds": m.phaseSeconds}, "", "  ")
		_ = os.WriteFile(p, append(b, '\n'), 0o644)
	}
	return preLines, nil
}

// patch helpers added to monthlyState using reader via explicit field? events path stored for buildFinalRedirects not used

func (st *applyState) rawEditionSummary(eid string) map[string]any {
	if st.monthly == nil {
		return nil
	}
	return st.monthly.rawEditionSummaries[eid]
}

func editionRowFromSummary(eid string, e map[string]any) map[string]any {
	metaParts := []string{}
	if s := textOf(e["publish_date"]); s != "" {
		metaParts = append(metaParts, s)
	}
	if pubs := strSlice(e["publishers"]); len(pubs) > 0 {
		metaParts = append(metaParts, strings.Join(pubs, ", "))
	}
	if s := textOf(e["pagination"]); s != "" {
		metaParts = append(metaParts, s)
	}
	title := textOf(e["title"])
	href := "/books/" + eid
	return row(eid, title, href, strings.Join(metaParts, " · "))
}

var sectionOrder = map[string][]string{
	"works":    {"Overview", "Subjects and classifications", "Editions", "Identifiers", "Covers", "First sentence", "Excerpts", "Table of contents", "Links", "Additional metadata", "Provenance"},
	"authors":  {"Overview", "Biography", "Alternate names", "Works", "Links and identifiers", "Photos", "Source records", "Comment", "Additional metadata", "Provenance"},
	"editions": {"Overview", "Works", "Subjects", "Identifiers", "Description", "Notes", "First sentence", "Table of contents", "Other titles", "Covers", "Links", "Related identifiers", "Additional metadata", "Provenance"},
}

func reorderSections(ctx map[string]any, kind string) {
	order := sectionOrder[kind]
	if len(order) == 0 {
		return
	}
	secs := mapSlice(ctx["sec"])
	rank := map[string]int{}
	for i, n := range order {
		rank[n] = i
	}
	sort.SliceStable(secs, func(i, j int) bool {
		ri, oki := rank[textOf(secs[i]["h"])]
		rj, okj := rank[textOf(secs[j]["h"])]
		if !oki {
			ri = 10000
		}
		if !okj {
			rj = 10000
		}
		return ri < rj
	})
	ctx["sec"] = toAnySlice(secs)
}

func removeSection(ctx map[string]any, name string) {
	arr := mapSlice(ctx["sec"])
	out := make([]map[string]any, 0, len(arr))
	for _, s := range arr {
		if textOf(s["h"]) != name {
			out = append(out, s)
		}
	}
	ctx["sec"] = toAnySlice(out)
}

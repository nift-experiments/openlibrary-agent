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
	"sync/atomic"
)

type bucketContext struct {
	opts             *prepOpts
	authorNames      map[string]string
	stats            *PreparedStats
	worksPrepared    atomic.Int64
	authorsPrepared  atomic.Int64
	editionsPrepared atomic.Int64
}

type trackedEntry struct {
	Name     string `json:"name"`
	Title    string `json:"title"`
	Template string `json:"template"`
}

func bucketFilePath(dir string, b int) string {
	return filepath.Join(dir, fmt.Sprintf("b%03d.tsv", b))
}

func readTSVLines(path string, fn func(fields []string, line []byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = trimLineEnd(line)
			if len(line) > 0 {
				fields := strings.SplitN(string(line), "\t", 3)
				if e := fn(fields, line); e != nil {
					return e
				}
			}
		}
		if err != nil {
			if err.Error() == "EOF" {
				return nil
			}
			return err
		}
	}
}

func keyPayloadFromLine(line []byte) (string, []byte, bool) {
	i := strings.IndexByte(string(line), '\t')
	if i <= 0 {
		return "", nil, false
	}
	return string(line[:i]), line[i+1:], true
}

func partitionHashKey(s string) uint64 {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ { h ^= uint64(s[i]); h *= 1099511628211 }
	h ^= h >> 33
	h *= 0xff51afd7ed558ccd
	h ^= h >> 33
	h *= 0xc4ceb9fe1a85ec53
	h ^= h >> 33
	return h
}

func (o *prepOpts) partitionSelected(family, id string) bool {
	if o.PartitionN <= 1 { return true }
	return int(partitionHashKey(ctxFamilyForDump(family)+"/"+id)%uint64(o.PartitionN)) == o.PartitionK
}

type bucketWriters struct {
	ctxDir  string
	tmpDir  string
	projDir string
	searches map[string]*gzip.Writer
	searchF  map[string]*os.File
	routes   map[string]*gzip.Writer
	routeF   map[string]*os.File
	tracked  map[string]*bufio.Writer
	trackF   map[string]*os.File
}

func newBucketWriters(o *prepOpts, projDir, tmpDir string, families []string) (*bucketWriters, error) {
	bw := &bucketWriters{ctxDir: filepath.Join(projDir, "generated", "data"), tmpDir: tmpDir, projDir: projDir, searches: map[string]*gzip.Writer{}, searchF: map[string]*os.File{}, routes: map[string]*gzip.Writer{}, routeF: map[string]*os.File{}, tracked: map[string]*bufio.Writer{}, trackF: map[string]*os.File{}}
	return bw, nil
}

func (bw *bucketWriters) openFamily(family string, b int) error {
	cfam := ctxFamilyForDump(family)
	searchDir := filepath.Join(bw.projDir, "generated", "search", cfam)
	routeDir := filepath.Join(bw.projDir, "generated", "routes", cfam)
	trackDir := filepath.Join(bw.tmpDir, "tracked")
	for _, d := range []string{searchDir, routeDir, trackDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	sf, err := os.Create(filepath.Join(searchDir, fmt.Sprintf("b%03d.jsonl.gz", b)))
	if err != nil {
		return err
	}
	sg, _ := gzip.NewWriterLevel(sf, gzip.BestSpeed)
	bw.searchF[family] = sf
	bw.searches[family] = sg
	rf, err := os.Create(filepath.Join(routeDir, fmt.Sprintf("b%03d.tsv.gz", b)))
	if err != nil {
		return err
	}
	rg, _ := gzip.NewWriterLevel(rf, gzip.BestSpeed)
	bw.routeF[family] = rf
	bw.routes[family] = rg
	tf, err := os.Create(filepath.Join(trackDir, fmt.Sprintf("%s-b%03d.txt", cfam, b)))
	if err != nil {
		return err
	}
	bw.trackF[family] = tf
	bw.tracked[family] = bufio.NewWriterSize(tf, 256<<10)
	return nil
}

func (bw *bucketWriters) close() error {
	var first error
	for fam, gz := range bw.searches {
		gz.Close()
		if err := bw.searchF[fam].Close(); err != nil && first == nil {
			first = err
		}
	}
	for fam, gz := range bw.routes {
		gz.Close()
		if err := bw.routeF[fam].Close(); err != nil && first == nil {
			first = err
		}
	}
	for fam, tw := range bw.tracked {
		tw.Flush()
		if err := bw.trackF[fam].Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (bw *bucketWriters) writeRecord(o *prepOpts, family, id string, ctx map[string]any, search map[string]any, routeMeta string) error {
	cfam := ctxFamilyForDump(family)
	ctxPath := filepath.Join(bw.projDir, o.contextRelPath(family, id))
	if err := os.MkdirAll(filepath.Dir(ctxPath), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(ctx)
	if err != nil {
		return err
	}
	if err := os.WriteFile(ctxPath, b, 0o644); err != nil {
		return err
	}
	tline, _ := json.Marshal(trackedEntry{Name: o.trackedName(family, id), Title: "", Template: o.templateForFamily(family)})
	bw.tracked[family].Write(tline)
	bw.tracked[family].WriteByte('\n')
	if search != nil {
		sb, _ := json.Marshal(search)
		bw.searches[family].Write(sb)
		bw.searches[family].Write([]byte("\n"))
	}
	url := o.publicURL(family, id)
	line := id + "\t" + url + "\t" + routeMeta + "\n"
	bw.routes[family].Write([]byte(line))
	_ = cfam
	return nil
}

func (bc *bucketContext) processWorkEditionBuckets() error {
	o := bc.opts
	worksProj := o.projectDir(FamilyWorks)
	edsProj := o.projectDir(FamilyEds)
	bucketCh := make(chan int)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error
	setErr := func(err error) {
		if err == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
	}
	worker := func() {
		defer wg.Done()
		for b := range bucketCh {
			if err := bc.processWorkEditionBucket(b, worksProj, edsProj); err != nil {
				setErr(fmt.Errorf("bucket %03d: %w", b, err))
				return
			}
		}
	}
	for i := 0; i < o.BucketWorkers; i++ {
		wg.Add(1)
		go worker()
	}
	for b := 0; b < NBuckets; b++ {
		bucketCh <- b
	}
	close(bucketCh)
	wg.Wait()
	return firstErr
}

type workParsed struct {
	Key   string
	ID    string
	Title string
	Raw   map[string]any
}

func (bc *bucketContext) processWorkEditionBucket(b int, worksProj, edsProj string) error {
	o := bc.opts
	workPath := bucketFilePath(filepath.Join(o.TmpDir, "works"), b)
	edPath := bucketFilePath(filepath.Join(o.TmpDir, "editions"), b)
	workLookup := map[string]*workParsed{}
	var works []*workParsed
	err := readTSVLines(workPath, func(fields []string, line []byte) error {
		if len(fields) < 2 {
			return nil
		}
		key := fields[0]
		payload := fields[1]
		r, err := parseRecord([]byte(payload))
		if err != nil {
			return nil
		}
		wp := &workParsed{Key: key, ID: idOfKey(key), Title: firstString(r, "title"), Raw: r}
		workLookup[key] = wp
		works = append(works, wp)
		return nil
	})
	if err != nil {
		return err
	}
	editionsByWork := map[string][]map[string]any{}
	var primaryEditions []*EditionEntry
	if _, statErr := os.Stat(edPath); statErr == nil {
		err = readTSVLines(edPath, func(fields []string, line []byte) error {
			if len(fields) < 2 {
				return nil
			}
			key := fields[0]
			payload := fields[1]
			r, err := parseRecord([]byte(payload))
			if err != nil {
				return nil
			}
			wrefs := extractWorks(r)
			var canonWorks []string
			seenW := map[string]bool{}
			for _, wref := range wrefs {
				canon, _, ok := resolveRedirect(wref, 64)
				if !ok {
					canon = wref
				}
				if seenW[canon] {
					continue
				}
				seenW[canon] = true
				canonWorks = append(canonWorks, canon)
			}
			e := &EditionEntry{Key: key, ID: idOfKey(key), Title: firstString(r, "title"), Works: canonWorks, Raw: r}
			if len(canonWorks) > 0 {
				e.Primary = canonWorks[0]
			}
			isPrimary := false
			if len(canonWorks) > 0 {
				isPrimary = hashBucket(canonWorks[0], NBuckets) == b
			} else {
				isPrimary = hashBucket(key, NBuckets) == b
			}
			if isPrimary {
				primaryEditions = append(primaryEditions, e)
			}
			summary := buildEditionSummary(e)
			for _, w := range canonWorks {
				if _, ok := workLookup[w]; ok {
					editionsByWork[w] = append(editionsByWork[w], summary)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if len(works) == 0 && len(primaryEditions) == 0 {
		return nil
	}
	var worksBW, edsBW *bucketWriters
	var werr error
	if o.IncludeWA {
		worksBW, werr = newBucketWriters(o, worksProj, o.TmpDir, []string{FamilyWorks})
		if werr != nil { return werr }
		defer worksBW.close()
	}
	if o.IncludeEds {
		edsBW, werr = newBucketWriters(o, edsProj, o.TmpDir, []string{FamilyEds})
		if werr != nil { return werr }
		defer edsBW.close()
	}
	needWorks := false
	for _, w := range works { if w != nil { needWorks = true; break } }
	if o.IncludeWA && needWorks {
		if err := worksBW.openFamily(FamilyWorks, b); err != nil { return err }
	}
	if o.IncludeEds && len(primaryEditions) > 0 {
		if err := edsBW.openFamily(FamilyEds, b); err != nil { return err }
	}
	// Build work lookup by key for editions and (if included) work pages.
	weLookup := map[string]*WorkEntry{}
	for _, wp := range works {
		weLookup[wp.Key] = &WorkEntry{Key: wp.Key, ID: wp.ID, Title: wp.Title, Subtitle: firstString(wp.Raw, "subtitle"), Raw: wp.Raw}
	}
	sort.Slice(works, func(i, j int) bool { return works[i].ID < works[j].ID })
	if o.IncludeWA {
		for _, wp := range works {
			if !o.partitionSelected(FamilyWorks, wp.ID) { continue }
			eds := editionsByWork[wp.Key]
			sort.Slice(eds, func(i, j int) bool { return textOf(eds[i]["id"]) < textOf(eds[j]["id"]) })
			w := &WorkEntry{Key: wp.Key, ID: wp.ID, Title: wp.Title, Subtitle: firstString(wp.Raw, "subtitle"), Authors: authorRefsNormalized(wp.Raw, bc.authorNames), Raw: wp.Raw}
			w.Year = extractYear(firstString(wp.Raw, "first_publish_date"))
			var ctx map[string]any
			if o.Mode == "agent" {
				ctx = buildWorkAgent(w, eds, bc.authorNames)
			} else {
				ctx = buildWorkFaithful(w, eds, bc.authorNames)
			}
			search := buildSearchRow(FamilyWorks, w.ID, o.publicURL(FamilyWorks, w.ID), w.Raw, w.Authors, nil, eds)
			if err := worksBW.writeRecord(o, FamilyWorks, w.ID, ctx, search, normalizeDateValue(w.Raw["last_modified"])); err != nil {
				return err
			}
			bc.worksPrepared.Add(1)
		}
	}
	if o.IncludeEds {
		sort.Slice(primaryEditions, func(i, j int) bool { return primaryEditions[i].ID < primaryEditions[j].ID })
		for _, e := range primaryEditions {
			if !o.partitionSelected(FamilyEds, e.ID) { continue }
			var ctx map[string]any
			if o.Mode == "agent" {
				ctx = buildEditionAgent(e, weLookup, bc.authorNames)
			} else {
				ctx = buildEditionFaithful(e, weLookup, bc.authorNames)
			}
			authors := authorRefsNormalized(e.Raw, bc.authorNames)
			worksN := workRefsNormalized(e.Raw, weLookup)
			search := buildSearchRow(FamilyEds, e.ID, o.publicURL(FamilyEds, e.ID), e.Raw, authors, worksN, nil)
			if err := edsBW.writeRecord(o, FamilyEds, e.ID, ctx, search, normalizeDateValue(e.Raw["last_modified"])); err != nil {
				return err
			}
			bc.editionsPrepared.Add(1)
		}
	}
	return nil
}

func (bc *bucketContext) processAuthorBuckets() error {
	o := bc.opts
	authProj := o.projectDir(FamilyAuth)
	bucketCh := make(chan int)
	var wg sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error
	worker := func() {
		defer wg.Done()
		for b := range bucketCh {
			if err := bc.processAuthorBucket(b, authProj); err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("author bucket %03d: %w", b, err)
				}
				errMu.Unlock()
				return
			}
		}
	}
	for i := 0; i < o.BucketWorkers; i++ {
		wg.Add(1)
		go worker()
	}
	for b := 0; b < NBuckets; b++ {
		bucketCh <- b
	}
	close(bucketCh)
	wg.Wait()
	return firstErr
}

func (bc *bucketContext) processAuthorBucket(b int, authProj string) error {
	o := bc.opts
	authPath := bucketFilePath(filepath.Join(o.TmpDir, "authors"), b)
	relPath := bucketFilePath(filepath.Join(o.TmpDir, "author_works"), b)
	worksByAuthor := map[string][]map[string]any{}
	seenPerAuthor := map[string]map[string]bool{}
	err := readTSVLines(relPath, func(fields []string, line []byte) error {
		// authorKey\tworkKey\t<json title>\tyear
		if len(fields) < 1 {
			return nil
		}
		parts := strings.SplitN(string(line), "\t", 4)
		if len(parts) < 2 {
			return nil
		}
		authorKey := parts[0]
		workKey := parts[1]
		title := ""
		year := ""
		if len(parts) >= 3 {
			_ = json.Unmarshal([]byte(parts[2]), &title)
		}
		if len(parts) >= 4 {
			year = parts[3]
		}
		if seenPerAuthor[authorKey] == nil {
			seenPerAuthor[authorKey] = map[string]bool{}
		}
		if seenPerAuthor[authorKey][workKey] {
			return nil
		}
		seenPerAuthor[authorKey][workKey] = true
		id := idOfKey(workKey)
		worksByAuthor[authorKey] = append(worksByAuthor[authorKey], map[string]any{"id": id, "key": workKey, "url": "/works/" + id, "title": title, "year": year})
		return nil
	})
	if err != nil {
		return err
	}
	var authors []*struct {
		Key string
		ID  string
		Raw map[string]any
	}
	err = readTSVLines(authPath, func(fields []string, line []byte) error {
		if len(fields) < 2 {
			return nil
		}
		key := fields[0]
		payload := fields[1]
		r, err := parseRecord([]byte(payload))
		if err != nil {
			return nil
		}
		authors = append(authors, &struct {
			Key string
			ID  string
			Raw map[string]any
		}{Key: key, ID: idOfKey(key), Raw: r})
		return nil
	})
	if err != nil {
		return err
	}
	if len(authors) == 0 {
		return nil
	}
	bw, err := newBucketWriters(o, authProj, o.TmpDir, []string{FamilyAuth})
	if err != nil {
		return err
	}
	defer bw.close()
	if err := bw.openFamily(FamilyAuth, b); err != nil {
		return err
	}
	sort.Slice(authors, func(i, j int) bool { return authors[i].ID < authors[j].ID })
	for _, a := range authors {
		if !o.partitionSelected(FamilyAuth, a.ID) { continue }
		ws := worksByAuthor[a.Key]
		// dedupe relation already done; sort deterministically by title then id
		sort.Slice(ws, func(i, j int) bool {
			ti := strings.ToLower(textOf(ws[i]["title"]))
			tj := strings.ToLower(textOf(ws[j]["title"]))
			if ti != tj {
				return ti < tj
			}
			return textOf(ws[i]["id"]) < textOf(ws[j]["id"])
		})
		var ctx map[string]any
		if o.Mode == "agent" {
			ctx = buildAuthorAgent(a.ID, a.Key, a.Raw, ws)
		} else {
			ctx = buildAuthorFaithful(a.ID, a.Key, a.Raw, ws)
		}
		search := buildSearchRow(FamilyAuth, a.ID, o.publicURL(FamilyAuth, a.ID), a.Raw, nil, ws, nil)
		if err := bw.writeRecord(o, FamilyAuth, a.ID, ctx, search, normalizeDateValue(a.Raw["last_modified"])); err != nil {
			return err
		}
		bc.authorsPrepared.Add(1)
	}
	return nil
}

func (bc *bucketContext) finalize() error {
	o := bc.opts
	stats := bc.stats
	statsJSON, _ := json.Marshal(stats)
	_ = statsJSON
	// base page contexts
	baseCtx := map[string]map[string]any{
		"index": {
			"kind": "home", "title": "Open Library — experimental Nift migration",
			"works": stats.WorksPrepared, "editions": stats.EditionsPrepared, "authors": stats.AuthorsPrepared,
			"total_records": stats.WorksPrepared + stats.EditionsPrepared + stats.AuthorsPrepared,
			"snapshot": o.Snapshot, "redirects": int64(len(redirectMap)), "deletes": int64(len(deleteSet)),
		},
		"works": {
			"kind": "collection", "title": "Works", "count": stats.WorksPrepared, "url": "/works", "snapshot": o.Snapshot,
		},
		"authors": {
			"kind": "collection", "title": "Authors", "count": stats.AuthorsPrepared, "url": "/authors", "snapshot": o.Snapshot,
		},
		"books": {
			"kind": "collection", "title": "Editions", "count": stats.EditionsPrepared, "url": "/books", "snapshot": o.Snapshot,
		},
		"about": {
			"kind": "page", "title": "About this migration", "snapshot": o.Snapshot,
			"works": stats.WorksPrepared, "editions": stats.EditionsPrepared, "authors": stats.AuthorsPrepared,
		},
		"rights": {"kind": "page", "title": "Data, rights and attribution", "snapshot": o.Snapshot},
		"developers": {
			"kind": "page", "title": "Developer notes", "snapshot": o.Snapshot,
			"works": stats.WorksPrepared, "editions": stats.EditionsPrepared, "authors": stats.AuthorsPrepared,
		},
		"search": {"kind": "page", "title": "Search the catalogue", "snapshot": o.Snapshot},
	}
	if o.Mode == "agent" {
		snap := o.Snapshot
		total := stats.WorksPrepared + stats.EditionsPrepared + stats.AuthorsPrepared
		baseCtx["index"] = map[string]any{
			"k": "base", "name": "index", "title": "Open Library — experimental Nift migration",
			"eyebrow": "Open Library catalogue · Nift static migration experiment",
			"st": "A compact, agent-optimised static migration of the pinned " + snap + " public Open Library bulk data snapshot. Two independent Nift projects serve one cohesive catalogue.",
			"sec": []map[string]any{
				{"h": "Snapshot inventory", "r": []map[string]any{
					row("Works", itoa(int(stats.WorksPrepared)), "/works", ""),
					row("Editions", itoa(int(stats.EditionsPrepared)), "/books", ""),
					row("Authors", itoa(int(stats.AuthorsPrepared)), "/authors", ""),
					row("Total canonical record pages", itoa(int(total)), "", ""),
					row("Pinned snapshot", snap, "", ""),
					row("Resolved redirects", itoa(len(redirectMap)), "", ""),
					row("Deleted records excluded", itoa(len(deleteSet)), "", ""),
				}},
				{"h": "Navigation", "r": []map[string]any{
					row("Search", "Search works, authors, editions, subjects and identifiers", "/search", ""),
					row("Works & authors project", "Generated by the works-and-authors Nift project", "/works", ""),
					row("Editions project", "Generated by the independent editions Nift project", "/books", ""),
					row("About", "Scope, method and exclusions", "/about", ""),
					row("Rights", "Data, rights and attribution", "/rights", ""),
					row("Developers", "Routes, architecture and search API", "/developers", ""),
				}},
			},
		}
		baseCtx["works"] = map[string]any{"k": "base", "name": "works", "title": "Works", "eyebrow": "Catalogue · Works", "st": itoa(int(stats.WorksPrepared)) + " work records in the pinned " + snap + " snapshot.", "sec": []map[string]any{
			{"h": "Browse", "r": []map[string]any{row("Search works", "Find by title, author, subject or identifier", "/search?family=works", ""), row("Authors", "Browse author records", "/authors", "")}},
			{"h": "Routes", "r": []map[string]any{row("Work page", "/works/<work-id>", "", "")}},
		}}
		baseCtx["authors"] = map[string]any{"k": "base", "name": "authors", "title": "Authors", "eyebrow": "Catalogue · Authors", "st": itoa(int(stats.AuthorsPrepared)) + " author records in the pinned " + snap + " snapshot.", "sec": []map[string]any{
			{"h": "Browse", "r": []map[string]any{row("Search authors", "Find by name, alternate name or identifier", "/search?family=authors", ""), row("Works", "Browse work records", "/works", "")}},
			{"h": "Routes", "r": []map[string]any{row("Author page", "/authors/<author-id>", "", "")}},
		}}
		baseCtx["books"] = map[string]any{"k": "base", "name": "books", "title": "Editions", "eyebrow": "Catalogue · Editions", "st": itoa(int(stats.EditionsPrepared)) + " edition records in the pinned " + snap + " snapshot.", "sec": []map[string]any{
			{"h": "Browse", "r": []map[string]any{row("Search editions", "Find by title, author, ISBN, publisher or subject", "/search?family=books", "")}},
			{"h": "Routes", "r": []map[string]any{row("Edition page", "/books/<edition-id>", "", "")}},
		}}
		baseCtx["about"] = map[string]any{"k": "base", "name": "about", "title": "About this migration", "eyebrow": "Independent experiment", "st": "A compact, agent-optimised migration of public Open Library bibliographic metadata built with Nift v4.24.0.", "sec": []map[string]any{
			{"h": "Scope", "r": []map[string]any{row("Works", itoa(int(stats.WorksPrepared)), "", ""), row("Authors", itoa(int(stats.AuthorsPrepared)), "", ""), row("Editions", itoa(int(stats.EditionsPrepared)), "", ""), row("Snapshot", snap, "", ""), row("Status", "Unofficial Nift Labs experiment; not affiliated with Open Library or the Internet Archive", "", "")}},
			{"h": "Architecture", "r": []map[string]any{row("Project 1", "works-and-authors: /works/… and /authors/…", "", ""), row("Project 2", "editions: /books/…", "", ""), row("Serving", "Unified routing layer across both independent Nift output trees", "", ""), row("Exclusions", "Cover binaries, digital book delivery, accounts, editing, borrowing, ratings and reviews", "", "")}},
		}}
		baseCtx["rights"] = map[string]any{"k": "base", "name": "rights", "title": "Data, rights and attribution", "eyebrow": "Open metadata", "st": "This is an independent experimental migration of public Open Library metadata, not an official Open Library publication.", "sec": []map[string]any{
			{"h": "Data and licence", "r": []map[string]any{row("Source", "Open Library official monthly bulk data dumps published by the Internet Archive", "", ""), row("Snapshot", snap, "", ""), row("Code licence", "AGPL-3.0-or-later; upstream attribution preserved", "", ""), row("Media", "No cover images, book files or other media binaries are downloaded, stored, redistributed or hotlinked", "", ""), row("Affiliation", "Nift Labs is independent of Open Library and the Internet Archive", "", "")}},
		}}
		baseCtx["developers"] = map[string]any{"k": "base", "name": "developers", "title": "Developer notes and routes", "eyebrow": "For developers and researchers", "st": "Static pages, indexed relationships and a local search API for the pinned snapshot.", "sec": []map[string]any{
			{"h": "Routes", "r": []map[string]any{
				row("/", "Home", "", ""), row("/works", "Works index", "", ""), row("/authors", "Authors index", "", ""), row("/books", "Editions index", "", ""),
				row("/works/<id>", "Work page", "", ""), row("/authors/<id>", "Author page", "", ""), row("/books/<id>", "Edition page", "", ""),
				row("/search?q=…", "Search page", "/search", ""), row("/api/search?q=…", "Search API", "", ""), row("/sitemap-index.xml", "Sitemap index", "", ""),
			}},
			{"h": "Architecture", "r": []map[string]any{row("Works and authors", "Independent Nift project with its own config, tracked registry, metadata and output", "", ""), row("Editions", "Independent Nift project with its own config, tracked registry, metadata and output", "", ""), row("Relationships", "Sharded gzipped indexes for author→works, author→editions and work→editions", "", ""), row("Search", "Local SQLite FTS5 index with incremental updates", "", ""), row("Snapshot counts", itoa(int(stats.WorksPrepared)) + " works, " + itoa(int(stats.AuthorsPrepared)) + " authors, " + itoa(int(stats.EditionsPrepared)) + " editions", "", "")}},
		}}
		baseCtx["search"] = map[string]any{"k": "base", "name": "search", "title": "Search the catalogue", "eyebrow": "Catalogue search", "st": "Search works, authors and editions from the pinned " + snap + " snapshot.", "search": true, "sec": []map[string]any{}}
	}
	baseURLs := map[string]string{"index": "/", "works": "/works", "authors": "/authors", "books": "/books", "about": "/about", "rights": "/rights", "developers": "/developers", "search": "/search"}
	for name, ctx := range baseCtx {
		if o.Mode == "agent" {
			if _, ok := ctx["search"]; !ok {
				ctx["search"] = false
			}
		}
		if _, ok := ctx["url"]; !ok {
			ctx["url"] = baseURLs[name]
		}
		// Write to both projects: works pages into works-and-authors, books into editions.
		proj := "works-and-authors"
		if name == "books" { proj = "editions" }
		if proj == "works-and-authors" && !o.IncludeWA { continue }
		if proj == "editions" && !o.IncludeEds { continue }
		p := filepath.Join(o.Root, proj, "generated", "data", "pages", name+".json")
		b, _ := json.Marshal(ctx)
		if err := writeFile(p, b); err != nil { return err }
		if o.Mode == "agent" && name == "index" {
			if err := writeFile(filepath.Join(o.Root, proj, "generated", "data", "pages", ".json"), b); err != nil { return err }
		}
	}
	// tracked registries
	baseWorks := []trackedEntry{
		{Name: "/", Title: "Open Library", Template: "templates/home.html"},
		{Name: "works", Title: "Works", Template: "templates/works.html"},
		{Name: "authors", Title: "Authors", Template: "templates/authors.html"},
		{Name: "about", Title: "About", Template: "templates/about.html"},
		{Name: "rights", Title: "Rights", Template: "templates/rights.html"},
		{Name: "developers", Title: "Developers", Template: "templates/developers.html"},
		{Name: "search", Title: "Search", Template: "templates/search.html"},
	}
	baseEds := []trackedEntry{{Name: "books", Title: "Editions", Template: "templates/books.html"}}
	if o.Mode == "agent" {
		baseWorks = []trackedEntry{
			{Name: "/", Title: "Open Library", Template: "templates/base.html"},
			{Name: "works", Title: "Works", Template: "templates/base.html"},
			{Name: "authors", Title: "Authors", Template: "templates/base.html"},
			{Name: "about", Title: "About", Template: "templates/base.html"},
			{Name: "rights", Title: "Rights", Template: "templates/base.html"},
			{Name: "developers", Title: "Developers", Template: "templates/base.html"},
			{Name: "search", Title: "Search", Template: "templates/base.html"},
		}
		baseEds = []trackedEntry{{Name: "books", Title: "Editions", Template: "templates/base.html"}}
	}
	if o.IncludeWA {
		if err := mergeTrackedRegistry(o, "works-and-authors", baseWorks, []string{"works", "authors"}); err != nil { return err }
	}
	if o.IncludeEds {
		if err := mergeTrackedRegistry(o, "editions", baseEds, []string{"books"}); err != nil { return err }
	}
	return nil
}

func mergeTrackedRegistry(o *prepOpts, proj string, base []trackedEntry, families []string) error {
	projDir := filepath.Join(o.Root, proj)
	path := filepath.Join(projDir, ".nift", "tracked.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	w.WriteString("{\"tracked\":[\n")
	first := true
	writeLine := func(line []byte) {
		if !first {
			w.WriteString(",\n")
		}
		first = false
		w.Write(line)
	}
	for _, e := range base {
		b, _ := json.Marshal(e)
		writeLine(b)
	}
	for _, fam := range families {
		cfam := ctxFamilyForDump(fam)
		for b := 0; b < NBuckets; b++ {
			p := filepath.Join(o.TmpDir, "tracked", fmt.Sprintf("%s-b%03d.txt", cfam, b))
			rf, err := os.Open(p)
			if err != nil {
				continue
			}
			r := bufio.NewReaderSize(rf, 1<<20)
			for {
				line, err := r.ReadBytes('\n')
				if len(line) > 0 {
					line = trimLineEnd(line)
					if len(line) > 0 {
						writeLine(line)
					}
				}
				if err != nil {
					if err.Error() == "EOF" {
						break
					}
					rf.Close()
					return err
				}
			}
			rf.Close()
		}
	}
	w.WriteString("\n]}\n")
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

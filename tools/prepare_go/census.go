package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type censusWorker struct {
	keyCounts        map[string]int32
	keyHashes        map[hash128]int32
	fieldCounts      map[string]int64
	invalidJSON      int64
	invalidLines     int64
	emptyKey         int64
	redirectKeys     int64
	deletedKeys      int64
	typeMismatch     int64
	missingTitle     int64
	hasDesc          int64
	hasSubjects      int64
	hasCovers        int64
	hasISBN          int64
	authorRefs       int64
	workRefs         int64
	multiWork        int64
	noWorks          int64
	noAuthors        int64
	authorRefResolved int64
	workRefResolved   int64
	authorRefsMissing int64
	workRefsMissing   int64
	authorRefsRedirect int64
	workRefsRedirect   int64
	authorWorks      map[uint64]int32
	workEditions     map[uint64]int32
	dupExamples      []string
}

func newCensusWorker() *censusWorker {
	return &censusWorker{keyCounts: map[string]int32{}, keyHashes: map[hash128]int32{}, fieldCounts: map[string]int64{}, authorWorks: map[uint64]int32{}, workEditions: map[uint64]int32{}}
}

var (
	redirectMap map[string]string
	lazyRedirectLookup func(string) (string, bool)
	deleteSet   map[string]bool
	deleteHashes map[hash128]struct{}
	prepRedirectShards map[int]map[string]string
	prepRedirectRoot string
	authorKeys  map[string]int32
	worksKeys   map[string]int32
)

func resolveRedirect(key string, maxSteps int) (string, int, bool) {
	seen := 0
	cur := key
	for {
		var nxt string
		var ok bool
		if lazyRedirectLookup != nil {
			nxt, ok = lazyRedirectLookup(cur)
		} else {
			nxt, ok = redirectMap[cur]
		}
		if !ok {
			return cur, seen, true
		}
		if nxt == "" {
			return cur, seen, false
		}
		seen++
		if seen > maxSteps {
			return cur, seen, false
		}
		if nxt == key {
			return cur, seen, false
		}
		cur = nxt
	}
}

func loadRedirectsAndDeletes(rawDir string) (map[string]any, map[string]any, error) {
	redir := map[string]string{}
	del := map[string]bool{}
	redirPath := filepath.Join(rawDir, fmt.Sprintf("ol_dump_redirects_%s.txt.gz", SnapshotDate))
	delPath := filepath.Join(rawDir, fmt.Sprintf("ol_dump_deletes_%s.txt.gz", SnapshotDate))
	if _, err := os.Stat(redirPath); err != nil {
		return nil, nil, fmt.Errorf("redirects dump missing: %w", err)
	}
	_, err := iterTSV(redirPath, func(key string, payload []byte, line int64) error {
		r, err := parseRecord(payload)
		if err != nil {
			return nil
		}
		loc := valString(r["location"])
		redir[key] = loc
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	_, err = iterTSV(delPath, func(key string, payload []byte, line int64) error {
		del[key] = true
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	// resolve redirect chains and count (global redirectMap temporarily holds
	// the raw chain map so resolveRedirect can follow multi-step redirects)
	redirectMap = redir
	resolved := map[string]string{}
	chainStats := map[string]int64{}
	maxChain := 0
	unresolved := 0
	cycle := 0
	byFamily := map[string]int64{}
	for k := range redir {
		fam := familyOfKey(k)
		byFamily[fam]++
		target, steps, ok := resolveRedirect(k, 64)
		if steps > maxChain {
			maxChain = steps
		}
		if !ok {
			unresolved++
			continue
		}
		if target == k {
			cycle++
			continue
		}
		resolved[k] = target
		chainStats[k] = int64(steps)
	}
	redirOut := map[string]any{"total": len(redir), "resolved": len(resolved), "unresolved": unresolved, "cycles_or_self": cycle, "max_chain_steps": maxChain, "by_family": byFamily}
	targetFam := map[string]int64{}
	for _, t := range resolved {
		targetFam[familyOfKey(t)]++
	}
	redirOut["resolved_target_families"] = targetFam
	// keep resolved mapping in redirectMap for canonicalisation
	redirectMap = map[string]string{}
	for k, v := range resolved {
		redirectMap[k] = v
	}
	deleteOut := map[string]any{"total": len(del), "by_family": map[string]int64{}}
	df := map[string]int64{}
	for k := range del {
		df[familyOfKey(k)]++
	}
	deleteOut["by_family"] = df
	deleteSet = del
	return redirOut, deleteOut, nil
}

func censusFamily(rawDir, family string, workers int, keepKeys bool) (map[string]any, map[string]int32, map[hash128]struct{}, int64, error) {
	path := filepath.Join(rawDir, fmt.Sprintf("ol_dump_%s_%s.txt.gz", family, SnapshotDate))
	if family == FamilyWorks {
		path = filepath.Join(rawDir, fmt.Sprintf("ol_dump_works_%s.txt.gz", SnapshotDate))
	}
	if family == FamilyEds {
		path = filepath.Join(rawDir, fmt.Sprintf("ol_dump_editions_%s.txt.gz", SnapshotDate))
	}
	if family == FamilyAuth {
		path = filepath.Join(rawDir, fmt.Sprintf("ol_dump_authors_%s.txt.gz", SnapshotDate))
	}
	fmt.Fprintf(os.Stderr, "[census] scanning %s with %d workers: %s\n", family, workers, path)
	t0 := time.Now()
	wch := make([]chan *lineRecord, workers)
	ws := make([]*censusWorker, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wch[i] = make(chan *lineRecord, 512)
		ws[i] = newCensusWorker()
		wg.Add(1)
		go func(wi int) {
			defer wg.Done()
			w := ws[wi]
			for lr := range wch[wi] {
				key := lr.key
				if key == "" {
					w.emptyKey++
					continue
				}
				kh := keyHash128(key)
				if keepKeys {
					if _, dup := w.keyCounts[key]; !dup {
						w.keyCounts[key] = 1
						if _, isred := redirectMap[key]; isred { w.redirectKeys++ }
						if deleteSet[key] { w.deletedKeys++ }
					} else {
						w.keyCounts[key]++
						if len(w.dupExamples) < 5 { w.dupExamples = append(w.dupExamples, key) }
					}
				} else {
					if _, dup := w.keyHashes[kh]; !dup {
						w.keyHashes[kh] = 1
						if _, isred := redirectMap[key]; isred { w.redirectKeys++ }
						if deleteSet[key] { w.deletedKeys++ }
					} else {
						w.keyHashes[kh]++
						if len(w.dupExamples) < 5 { w.dupExamples = append(w.dupExamples, key) }
					}
				}
				r, err := parseRecord(lr.line)
				if err != nil {
					w.invalidJSON++
					w.invalidLines++
					continue
				}
				for fk := range r {
					w.fieldCounts[fk]++
				}
				if typ := valString(mapAt(r, "type")["key"]); typ != "" {
					want := map[string]string{FamilyWorks: "/type/work", FamilyEds: "/type/edition", FamilyAuth: "/type/author"}[family]
					if want != "" && typ != want {
						// Some author records in the wild carry non-author payloads.
						// Count mismatch but continue processing according to dump family.
						w.typeMismatch++
					}
				}
				title := valString(r["title"])
				if title == "" {
					w.missingTitle++
				}
				if hasNonEmptyValue(r["description"]) {
					w.hasDesc++
				}
				if hasNonEmptyValue(r["subjects"]) {
					w.hasSubjects++
				}
				if hasNonEmptyValue(r["covers"]) || hasNonEmptyValue(r["photos"]) {
					w.hasCovers++
				}
				if hasNonEmptyValue(r["isbn_10"]) || hasNonEmptyValue(r["isbn_13"]) {
					w.hasISBN++
				}
				if family == FamilyWorks {
					refs := extractAuthors(r)
					if len(refs) == 0 {
						w.noAuthors++
					}
					for _, aref := range refs {
						w.authorRefs++
						canon, steps, ok := resolveRedirect(aref, 64)
						if steps > 0 {
							w.authorRefsRedirect++
						}
						if !ok {
							w.authorRefsMissing++
							continue
						}
						if _, exists := authorKeys[canon]; !exists {
							w.authorRefsMissing++
						} else {
							w.authorRefResolved++
						}
						w.authorWorks[hashUniform(canon)]++
					}
				}
				if family == FamilyEds {
					wrefs := extractWorks(r)
					if len(wrefs) == 0 {
						w.noWorks++
					}
					if len(wrefs) > 1 {
						w.multiWork++
					}
					for _, wref := range wrefs {
						w.workRefs++
						canon, steps, ok := resolveRedirect(wref, 64)
						if steps > 0 {
							w.workRefsRedirect++
						}
						if !ok {
							w.workRefsMissing++
							continue
						}
						if _, exists := worksKeys[canon]; !exists {
							w.workRefsMissing++
						} else {
							w.workRefResolved++
						}
						w.workEditions[hashUniform(canon)]++
					}
					arefs := extractAuthors(r)
					for _, aref := range arefs {
						w.authorRefs++
						canon, steps, ok := resolveRedirect(aref, 64)
						if steps > 0 {
							w.authorRefsRedirect++
						}
						if !ok {
							w.authorRefsMissing++
							continue
						}
						if _, exists := authorKeys[canon]; !exists {
							w.authorRefsMissing++
						} else {
							w.authorRefResolved++
						}
					}
				}
			}
		}(i)
	}
	var lines int64
	_, err := iterTSV(path, func(key string, payload []byte, line int64) error {
		lines++
		cp := make([]byte, len(payload))
		copy(cp, payload)
		wi := hashBucket(key, workers)
		wch[wi] <- &lineRecord{key: key, line: cp}
		return nil
	})
	for i := range wch {
		close(wch[i])
	}
	wg.Wait()
	if err != nil {
		return nil, nil, nil, 0, err
	}
	// merge
	globalKeys := map[string]int32{}
	var keyHashes map[hash128]struct{}
	if !keepKeys {
		keyHashes = map[hash128]struct{}{}
	}
	fieldCounts := map[string]int64{}
	stats := map[string]int64{
		"raw_lines": lines,
	}
	var dupOccurrences int64
	var dupExamples []string
	for _, w := range ws {
		if keepKeys {
			for k, c := range w.keyCounts {
				if c > 1 { dupOccurrences += int64(c - 1) }
				if _, ok := globalKeys[k]; !ok { globalKeys[k] = 1 }
			}
		} else {
			for kh, c := range w.keyHashes {
				if c > 1 { dupOccurrences += int64(c - 1) }
				keyHashes[kh] = struct{}{}
			}
		}
		for f, c := range w.fieldCounts {
			fieldCounts[f] += c
		}
		addStat(stats, "invalid_json", w.invalidJSON)
		addStat(stats, "empty_key", w.emptyKey)
		addStat(stats, "main_dump_redirect_keys", w.redirectKeys)
		addStat(stats, "main_dump_deleted_keys", w.deletedKeys)
		addStat(stats, "type_mismatch", w.typeMismatch)
		addStat(stats, "missing_title", w.missingTitle)
		addStat(stats, "has_description", w.hasDesc)
		addStat(stats, "has_subjects", w.hasSubjects)
		addStat(stats, "has_covers_or_photos", w.hasCovers)
		addStat(stats, "has_isbn", w.hasISBN)
		addStat(stats, "author_refs", w.authorRefs)
		addStat(stats, "author_refs_resolved", w.authorRefResolved)
		addStat(stats, "author_refs_missing", w.authorRefsMissing)
		addStat(stats, "author_refs_via_redirect", w.authorRefsRedirect)
		addStat(stats, "work_refs", w.workRefs)
		addStat(stats, "work_refs_resolved", w.workRefResolved)
		addStat(stats, "work_refs_missing", w.workRefsMissing)
		addStat(stats, "work_refs_via_redirect", w.workRefsRedirect)
		addStat(stats, "multi_work_editions", w.multiWork)
		addStat(stats, "no_works_editions", w.noWorks)
		addStat(stats, "no_authors_works", w.noAuthors)
		dupExamples = append(dupExamples, w.dupExamples...)
	}
	uniqueCount := int64(len(globalKeys))
	if !keepKeys {
		uniqueCount = int64(len(keyHashes))
	}
	stats["unique_keys"] = uniqueCount
	stats["duplicate_occurrences"] = dupOccurrences
	stats["active_unique_keys"] = uniqueCount - stats["main_dump_redirect_keys"] - stats["main_dump_deleted_keys"]
	// compute derived distributions
	if family == FamilyWorks {
		var authorsWith int64
		var maxWorks int32
		for _, w := range ws {
			for a, n := range w.authorWorks {
				if n > 0 {
					if _, ok := authorWorksCounts[a]; !ok {
						authorsWith++
					}
					authorWorksCounts[a] += n
					if authorWorksCounts[a] > maxWorks {
						maxWorks = authorWorksCounts[a]
					}
				}
			}
		}
		stats["referenced_authors"] = authorsWith
		stats["max_works_per_author"] = int64(maxWorks)
	}
	if family == FamilyEds {
		var worksWith int64
		var maxEds int32
		for _, wk := range ws {
			for w, n := range wk.workEditions {
				if n > 0 {
					if _, ok := workEditionCounts[w]; !ok {
						worksWith++
					}
					workEditionCounts[w] += n
					if workEditionCounts[w] > maxEds {
						maxEds = workEditionCounts[w]
					}
				}
			}
		}
		stats["works_with_editions"] = worksWith
		stats["max_editions_per_work"] = int64(maxEds)
	}
	// top fields sorted
	fields := map[string]int64{}
	for k, v := range fieldCounts {
		fields[k] = v
	}
	res := map[string]any{
		"seconds": round3(time.Since(t0).Seconds()),
		"stats":   stats,
		"fields":  fields,
		"duplicate_examples": dupExamples,
	}
	fmt.Fprintf(os.Stderr, "[census] %s unique=%d lines=%d elapsed=%.1fs\n", family, uniqueCount, lines, time.Since(t0).Seconds())
	return res, globalKeys, keyHashes, uniqueCount, nil
}

var authorWorksCounts = map[uint64]int32{}
var workEditionCounts = map[uint64]int32{}
var authorWorksCountsMu sync.Mutex

func isDeletedKey(key string) bool {
	if deleteSet != nil && len(deleteSet) > 0 {
		if deleteSet[key] { return true }
	}
	if deleteHashes != nil {
		_, ok := deleteHashes[keyHash128(key)]
		return ok
	}
	return false
}

func keyHash128(s string) hash128 {
	b := []byte(s)
	return hash128{a: fnv64aBytes(b, 14695981039346656037), b: fnv64aBytes(b, 1099511628211)}
}

func addStat(m map[string]int64, k string, v int64) { m[k] += v }

func hasNonEmptyValue(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		return len(x) > 0
	case map[string]any:
		if valString(x["value"]) != "" {
			return true
		}
		return len(x) > 0
	}
	return true
}

func mapAt(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	if v, ok := m[key].(map[string]any); ok {
		return v
	}
	return nil
}

func round3(f float64) float64 {
	return float64(int64(f*1000+0.5)) / 1000
}

func runCensus(args []string) error {
	fs := flag.NewFlagSet("census", flag.ContinueOnError)
	raw := fs.String("raw", "/data/raw/ol_dump_"+SnapshotDate, "raw dump directory")
	out := fs.String("out", "", "output json path")
	workers := fs.Int("workers", 8, "worker goroutines")
	if err := fs.Parse(args); err != nil {
		return err
	}
	redirOut, delOut, err := loadRedirectsAndDeletes(*raw)
	if err != nil {
		return err
	}
	// clear any previous globals
	authorKeys = map[string]int32{}
	worksKeys = map[string]int32{}
	authorWorksCounts = map[uint64]int32{}
	workEditionCounts = map[uint64]int32{}

	outRes := map[string]any{"snapshot": SnapshotDate, "raw_dir": *raw, "generated": time.Now().UTC().Format(time.RFC3339), "passes": map[string]any{}, "redirects": redirOut, "deletes": delOut, "fields": map[string]map[string]int64{}, "relations": map[string]any{}, "totals": map[string]int64{}}

	// Authors first so works can resolve author references.
	authRes, authKeys, _, _, err := censusFamily(*raw, FamilyAuth, *workers, true)
	if err != nil {
		return err
	}
	authorKeys = authKeys
	outRes["passes"].(map[string]any)["authors"] = authRes
	outRes["fields"].(map[string]map[string]int64)["authors"] = authRes["fields"].(map[string]int64)
	outRes["totals"].(map[string]int64)["authors"] = authRes["stats"].(map[string]int64)["unique_keys"]

	// Works second.
	workRes, works, _, _, err := censusFamily(*raw, FamilyWorks, *workers, true)
	if err != nil {
		return err
	}
	worksKeys = works
	outRes["passes"].(map[string]any)["works"] = workRes
	outRes["fields"].(map[string]map[string]int64)["works"] = workRes["fields"].(map[string]int64)
	outRes["totals"].(map[string]int64)["works"] = workRes["stats"].(map[string]int64)["unique_keys"]

	// Editions last.
	edRes, _, edHashes, edUnique, err := censusFamily(*raw, FamilyEds, *workers, false)
	if err != nil {
		return err
	}
	outRes["passes"].(map[string]any)["editions"] = edRes
	outRes["fields"].(map[string]map[string]int64)["editions"] = edRes["fields"].(map[string]int64)
	outRes["totals"].(map[string]int64)["editions"] = edUnique

	// totals
	var totalUnique, totalActive int64
	for _, fam := range []string{FamilyWorks, FamilyEds, FamilyAuth} {
		st := outRes["passes"].(map[string]any)[fam].(map[string]any)["stats"].(map[string]int64)
		totalUnique += st["unique_keys"]
		totalActive += st["active_unique_keys"]
	}
	outRes["totals"].(map[string]int64)["unique_records"] = totalUnique
	outRes["totals"].(map[string]int64)["active_unique_records"] = totalActive
	outRes["totals"].(map[string]int64)["redirects"] = int64(redirOut["total"].(int))
	outRes["totals"].(map[string]int64)["deletes"] = int64(delOut["total"].(int))

	// redirect/delete targets in main dumps
	mainAll := map[string]int32{}
	for k := range authKeys {
		mainAll[k] = 1
	}
	for k := range worksKeys {
		mainAll[k] = 1
	}
	present := func(k string) bool {
		if _, ok := mainAll[k]; ok {
			return true
		}
		if familyOfKey(k) == FamilyEds {
			_, ok := edHashes[keyHash128(k)]
			return ok
		}
		return false
	}
	redirTargetsPresent := 0
	redirSourcePresent := 0
	for k, v := range redirectMap {
		if present(k) {
			redirSourcePresent++
		}
		if present(v) {
			redirTargetsPresent++
		}
	}
	delPresent := 0
	for k := range deleteSet {
		if present(k) {
			delPresent++
		}
	}
	redirOut["sources_present_in_main_dumps"] = redirSourcePresent
	redirOut["targets_present_in_main_dumps"] = redirTargetsPresent
	delOut["keys_present_in_main_dumps"] = delPresent

	// author distribution stats
	var authorsWithWorks, maxWorks int64
	for _, c := range authorWorksCounts {
		if c > 0 {
			authorsWithWorks++
			if int64(c) > maxWorks {
				maxWorks = int64(c)
			}
		}
	}
	var worksWithEds, maxEds int64
	for _, c := range workEditionCounts {
		if c > 0 {
			worksWithEds++
			if int64(c) > maxEds {
				maxEds = int64(c)
			}
		}
	}
	outRes["relations"].(map[string]any)["authors_with_works"] = authorsWithWorks
	outRes["relations"].(map[string]any)["max_works_per_author"] = maxWorks
	outRes["relations"].(map[string]any)["works_with_editions"] = worksWithEds
	outRes["relations"].(map[string]any)["max_editions_per_work"] = maxEds
	outRes["relations"].(map[string]any)["works_without_editions"] = int64(len(worksKeys)) - worksWithEds
	outRes["relations"].(map[string]any)["authors_without_works"] = int64(len(authorKeys)) - authorsWithWorks

	b, _ := json.MarshalIndent(outRes, "", "  ")
	b = append(b, '\n')
	if *out != "" {
		if err := writeFile(*out, b); err != nil {
			return err
		}
	} else {
		fmt.Print(string(b))
	}
	return nil
}

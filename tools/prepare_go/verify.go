package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type verifyFamily struct {
	fam        string
	project    string
	routeDir   string
	count      int64
	unique     map[hash128]struct{}
	samples    []string
	missingCtx int64
	missingOut int64
	badURLs    int64
	dupes      int64
}

type verifyReport struct {
	OK      bool                     `json:"ok"`
	Mode    string                   `json:"mode"`
	Root    string                   `json:"root"`
	Seconds float64                  `json:"seconds"`
	Checks  map[string]map[string]any `json:"checks"`
	Errors  []string                 `json:"errors"`
}

func (r *verifyReport) check(name string, ok bool, detail map[string]any) {
	if r.Checks == nil { r.Checks = map[string]map[string]any{} }
	if detail == nil { detail = map[string]any{} }
	detail["ok"] = ok
	r.Checks[name] = detail
	if !ok { r.OK = false }
}

func (r *verifyReport) errf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if len(r.Errors) < 200 { r.Errors = append(r.Errors, msg) }
}

func hashOf(s string) hash128 { return keyHash128(s) }

func verifyContextPath(root, mode, fam, id string) string {
	proj := "works-and-authors"
	if fam == "books" { proj = "editions" }
	sh := contextShard(id)
	sub := "records"
	if mode == "agent" { sub = "compact" }
	return filepath.Join(root, proj, "generated", "data", sub, fam, sh, id+".json")
}

func verifyOutputPath(root, fam, id string) string {
	proj := "works-and-authors"
	if fam == "books" { proj = "editions" }
	return filepath.Join(root, proj, "public", fam, contextShard(id), id+".html")
}

func verifyRouteFiles(root, fam string) []string {
	proj := "works-and-authors"
	if fam == "books" { proj = "editions" }
	p := filepath.Join(root, proj, "generated", "routes", fam)
	files, _ := filepath.Glob(filepath.Join(p, "b*.tsv.gz"))
	sort.Strings(files)
	return files
}

// streamTrackedNames streams the tracked JSON array one object at a time.
func streamTrackedNames(path string, fn func(string) error) error {
	f, err := os.Open(path)
	if err != nil { return err }
	defer f.Close()
	dec := json.NewDecoder(bufio.NewReaderSize(f, 4<<20))
	tok, err := dec.Token()
	if err != nil { return err }
	if d, ok := tok.(json.Delim); !ok || d != '{' { return fmt.Errorf("tracked root is not object") }
	for dec.More() {
		tok, err := dec.Token()
		if err != nil { return err }
		key, ok := tok.(string)
		if !ok { return fmt.Errorf("tracked key expected") }
		if key != "tracked" {
			var skip json.RawMessage
			if err := dec.Decode(&skip); err != nil { return err }
			continue
		}
		tok, err = dec.Token()
		if err != nil { return err }
		if d, ok := tok.(json.Delim); !ok || d != '[' { return fmt.Errorf("tracked array expected") }
		for dec.More() {
			var e struct{ Name string `json:"name"` }
			if err := dec.Decode(&e); err != nil { return err }
			if e.Name == "" { continue }
			if err := fn(e.Name); err != nil { return err }
		}
		if _, err := dec.Token(); err != nil { return err } // closing ]
	}
	if _, err := dec.Token(); err != nil { return err } // closing }
	return nil
}

func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	root := fs.String("root", ".", "repository root")
	mode := fs.String("mode", "faithful", "faithful or agent")
	workers := fs.Int("workers", 16, "verification workers")
	sample := fs.Int("sample", 120, "sample records per family for HTML/link checks")
	out := fs.String("out", "", "JSON report path")
	skipSearch := fs.Bool("skip-search", false, "skip sqlite manifest/count checks")
	familiesFlag := fs.String("families", "works,authors,books", "comma-separated families to verify")
	if err := fs.Parse(args); err != nil { return err }
	if *mode != "faithful" && *mode != "agent" { return fmt.Errorf("mode must be faithful or agent") }
	t0 := time.Now()
	rep := &verifyReport{OK: true, Mode: *mode, Root: *root, Checks: map[string]map[string]any{}, Errors: []string{}}
	wN := *workers
	if wN < 1 { wN = 1 }
	if wN > 64 { wN = 64 }
	allowed := map[string]bool{}
	for _, f := range strings.Split(*familiesFlag, ",") { f = strings.TrimSpace(f); if f != "" { allowed[f] = true } }
	fams := []string{}
	for _, f := range []string{"works", "authors", "books"} { if allowed[f] { fams = append(fams, f) } }
	routes := map[string]*verifyFamily{}
	// Stage 1: route inventory + context/output existence, parallel per route shard.
	for _, fam := range fams {
		files := verifyRouteFiles(*root, fam)
		vf := &verifyFamily{fam: fam, unique: map[hash128]struct{}{}}
		var mu sync.Mutex
		var cnt, missCtx, missOut, badURL, dup atomic.Int64
		var seenMu sync.Mutex
		seen := map[hash128]struct{}{}
		type sampleCand struct { h uint64; id string }
		localSamples := make([][]sampleCand, wN)
		if len(files) == 0 {
			rep.check("routes_"+fam, false, map[string]any{"route_files": 0})
			routes[fam] = vf
			continue
		}
		fileCh := make(chan string)
		var wg sync.WaitGroup
		for wi := 0; wi < wN; wi++ {
			wg.Add(1)
			go func(wi int) {
				defer wg.Done()
				var lcnt, lmissCtx, lmissOut, lbad, ldup int64
				var cands []sampleCand
				for fp := range fileCh {
					f, err := os.Open(fp)
					if err != nil { rep.errf("open route %s: %v", fp, err); continue }
					gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
					if err != nil { f.Close(); rep.errf("gzip route %s: %v", fp, err); continue }
					r := bufio.NewReaderSize(gz, 1<<20)
					for {
						line, err := r.ReadBytes('\n')
						if len(line) > 0 {
							line = trimLineEnd(line)
							p := bytes.SplitN(line, []byte("\t"), 3)
							if len(p) >= 2 {
								id := string(p[0]); url := string(p[1])
								lcnt++
								if url != "/"+fam+"/"+id { lbad++ }
								h := hashOf(fam + "/" + id)
								seenMu.Lock()
								if _, dupFound := seen[h]; dupFound { ldup++ } else { seen[h] = struct{}{} }
								seenMu.Unlock()
								if _, e := os.Stat(verifyContextPath(*root, *mode, fam, id)); e != nil { lmissCtx++ }
								if _, e := os.Stat(verifyOutputPath(*root, fam, id)); e != nil { lmissOut++ }
								if len(cands) < *sample*2 {
									cands = append(cands, sampleCand{hashUniform(fam + "/" + id), id})
								} else if len(cands) > 0 {
									// keep smallest-hash sample candidates deterministically
									hv := hashUniform(fam + "/" + id)
									maxI := 0
									for i := 1; i < len(cands); i++ { if cands[i].h > cands[maxI].h { maxI = i } }
									if hv < cands[maxI].h { cands[maxI] = sampleCand{hv, id} }
								}
							}
						}
						if err != nil { break }
					}
					gz.Close(); f.Close()
				}
				localSamples[wi] = cands
				cnt.Add(lcnt); missCtx.Add(lmissCtx); missOut.Add(lmissOut); badURL.Add(lbad); dup.Add(ldup)
			}(wi)
		}
		for _, fp := range files { fileCh <- fp }
		close(fileCh)
		wg.Wait()
		mu.Lock()
		all := []sampleCand{}
		for _, c := range localSamples { all = append(all, c...) }
		mu.Unlock()
		sort.Slice(all, func(i, j int) bool { return all[i].h < all[j].h })
		if len(all) > *sample { all = all[:*sample] }
		for _, c := range all { vf.samples = append(vf.samples, c.id) }
		vf.count = cnt.Load(); vf.unique = seen
		ok := vf.count > 0 && missCtx.Load() == 0 && missOut.Load() == 0 && badURL.Load() == 0 && dup.Load() == 0
		rep.check("routes_and_files_"+fam, ok, map[string]any{"routes": vf.count, "missing_contexts": missCtx.Load(), "missing_outputs": missOut.Load(), "bad_urls": badURL.Load(), "duplicates": dup.Load()})
		if !ok { rep.errf("family %s route/file verification failed", fam) }
		routes[fam] = vf
		fmt.Fprintf(os.Stderr, "[verify] %s routes=%d missing_ctx=%d missing_out=%d dup=%d (%.1fs)\n", fam, vf.count, missCtx.Load(), missOut.Load(), dup.Load(), time.Since(t0).Seconds())
	}
	// Stage 2: tracked registry reconciliation.
	baseAllowed := map[string]bool{"/": true, "works": true, "authors": true, "about": true, "rights": true, "developers": true, "search": true, "books": true}
	trackedCounts := map[string]int64{}
	projFams := map[string][]string{}
	if allowed["works"] || allowed["authors"] { projFams["works-and-authors"] = []string{}; if allowed["works"] { projFams["works-and-authors"] = append(projFams["works-and-authors"], "works") }; if allowed["authors"] { projFams["works-and-authors"] = append(projFams["works-and-authors"], "authors") } }
	if allowed["books"] { projFams["editions"] = []string{"books"} }
	for proj, famList := range projFams {
		path := filepath.Join(*root, proj, ".nift", "tracked.json")
		seenRec := map[string]int64{}
		unknown := int64(0); dupTracked := int64(0); baseCount := int64(0)
		perFam := map[string]map[hash128]struct{}{}
		for _, f := range famList { perFam[f] = map[hash128]struct{}{} }
		need := map[string]bool{}
		for _, f := range famList { need[f] = true }
		err := streamTrackedNames(path, func(name string) error {
			if baseAllowed[name] { baseCount++; return nil }
			parts := strings.Split(name, "/")
			if len(parts) != 3 { unknown++; return nil }
			fam := parts[0]; id := parts[2]
			if !need[fam] { unknown++; return nil }
			h := hashOf(fam + "/" + id)
			if _, ok := perFam[fam][h]; ok { dupTracked++; return nil }
			perFam[fam][h] = struct{}{}
			seenRec[fam]++
			return nil
		})
		ok := err == nil
		detail := map[string]any{"base_entries": baseCount, "unknown": unknown, "duplicate_tracked": dupTracked}
		for _, f := range famList {
			missing := int64(len(routes[f].unique) - len(perFam[f]))
			extra := int64(len(perFam[f]) - len(routes[f].unique))
			detail["tracked_"+f] = seenRec[f]
			detail["missing_in_tracked_"+f] = missing
			detail["extra_in_tracked_"+f] = extra
			if missing > 0 || extra > 0 { ok = false }
			trackedCounts[f] = seenRec[f]
		}
		if err != nil { detail["error"] = err.Error(); ok = false }
		rep.check("tracked_"+proj, ok, detail)
		if !ok { rep.errf("tracked registry mismatch for %s", proj) }
	}
	// Stage 3: sample HTML and cross-link checks.
	ctxChecks := 0; htmlBad := 0; linkBad := 0
	for _, fam := range fams {
		vf := routes[fam]
		for _, id := range vf.samples {
			ctxPath := verifyContextPath(*root, *mode, fam, id)
			cb, err := os.ReadFile(ctxPath)
			if err != nil { linkBad++; continue }
			ctxChecks++
			hb, err := os.ReadFile(verifyOutputPath(*root, fam, id))
			if err != nil { htmlBad++; continue }
			hs := string(hb)
			if !strings.Contains(hs, "<h1") || !strings.Contains(hs, `id="main"`) || !strings.Contains(hs, `class="skip"`) || strings.Contains(hs, "<script>alert(") {
				htmlBad++
			}
			// Cross-reference sample: context JSON URLs to /works|authors|books IDs must have context files.
			var obj map[string]any
			if err := json.Unmarshal(cb, &obj); err == nil {
				urls := extractContextURLs(obj)
				for _, u := range urls {
					parts := strings.Split(strings.TrimPrefix(u, "/"), "/")
					if len(parts) >= 2 && (parts[0] == "works" || parts[0] == "authors" || parts[0] == "books") && allowed[parts[0]] {
						targetFam := parts[0]; targetID := parts[1]
						if _, err := os.Stat(verifyContextPath(*root, *mode, targetFam, targetID)); err != nil { linkBad++ }
					}
				}
			}
		}
	}
	rep.check("sample_html_and_links", htmlBad == 0 && linkBad == 0, map[string]any{"contexts_checked": ctxChecks, "html_bad": htmlBad, "link_bad": linkBad})
	// Stage 4: sitemap per-family exact set equality.
	baseURL := os.Getenv("OPENLIBRARY_PUBLIC_BASE")
	if baseURL == "" { baseURL = "https://openlibrary.lab.nift.dev" }
	basePaths := []string{"/", "/works", "/authors", "/books", "/about", "/rights", "/developers", "/search"}
	// base sitemap
	baseSet := map[hash128]struct{}{}
	for _, p := range basePaths { baseSet[hash(p)] = struct{}{} }
	baseOK := true
	checkSitemapFiles := func(pattern string, expected map[hash128]struct{}, label string) (int64, int64, int64) {
		files, _ := filepath.Glob(filepath.Join(*root, "shared", "generated", "sitemaps", pattern))
		var smCount, missing, extra int64
		for _, fp := range files {
			f, err := os.Open(fp); if err != nil { extra++; continue }
			gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20)); if err != nil { f.Close(); extra++; continue }
			data, _ := readAllLimited(gz)
			gz.Close(); f.Close()
			for _, loc := range extractLocs(data) {
				smCount++
				p := strings.TrimPrefix(loc, baseURL)
				h := hash(p)
				if _, ok := expected[h]; ok { delete(expected, h) } else { extra++ }
			}
		}
		missing = int64(len(expected))
		return smCount, missing, extra
	}
	smCount, bm, be := checkSitemapFiles("sitemap-base-*.xml.gz", baseSet, "base")
	if bm != 0 || be != 0 || smCount == 0 { baseOK = false }
	rep.check("sitemap_base", baseOK, map[string]any{"urls": smCount, "missing": bm, "extra": be})
	for _, fam := range fams {
		// Rebuild expected URL set from route inventory (no filesystem stats).
		expected := map[hash128]struct{}{}
		files := verifyRouteFiles(*root, fam)
		for _, fp := range files {
			f, err := os.Open(fp); if err != nil { continue }
			gz, _ := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
			if gz == nil { f.Close(); continue }
			r := bufio.NewReaderSize(gz, 1<<20)
			for {
				line, err := r.ReadBytes('\n')
				if len(line) > 0 {
					line = trimLineEnd(line)
					if i := bytes.IndexByte(line, '\t'); i > 0 {
						id := string(line[:i])
						expected[hash("/"+fam+"/"+id)] = struct{}{}
					}
				}
				if err != nil { break }
			}
			gz.Close(); f.Close()
		}
		smCount, missing, extra := checkSitemapFiles("sitemap-"+fam+"-*.xml.gz", expected, fam)
		ok := missing == 0 && extra == 0 && smCount > 0
		rep.check("sitemap_"+fam, ok, map[string]any{"urls": smCount, "missing": missing, "extra": extra})
		if !ok { rep.errf("sitemap mismatch %s missing=%d extra=%d", fam, missing, extra) }
	}
	// Stage 5: search manifest/count checks (SQLite count via sqlite3 CLI if available).
	if !*skipSearch {
		mp := filepath.Join(*root, "shared", "generated", "search", "manifest.json")
		if mb, err := os.ReadFile(mp); err == nil {
			var m struct {
				Shards int `json:"shards"`
				Families map[string]int64 `json:"families"`
				Counts map[string]int64 `json:"counts"`
			}
			if json.Unmarshal(mb, &m) == nil {
				ok := true
				for _, fam := range fams {
					if m.Families[fam] != routes[fam].count { ok = false }
				}
				rm := map[string]int64{}
				for _, fam := range fams { rm[fam] = routes[fam].count }
				rep.check("search_manifest_counts", ok, map[string]any{"manifest": m.Families, "routes": rm})
				if _, err := exec.LookPath("sqlite3"); err == nil {
					shardBad := 0; totalDocs := int64(0)
					for _, fam := range fams {
						for s := 0; s < m.Shards; s++ {
							db := filepath.Join(*root, "shared", "generated", "search", fmt.Sprintf("%s-%03d.sqlite", fam, s))
							if _, err := os.Stat(db); err != nil { continue }
							out, err := exec.Command("sqlite3", db, "SELECT count(*) FROM docs; SELECT count(*) FROM records;").Output()
							if err != nil { shardBad++; continue }
							lines := strings.Fields(string(out))
							if len(lines) != 2 { shardBad++; continue }
							a, e1 := strconv.ParseInt(lines[0], 10, 64)
							b, e2 := strconv.ParseInt(lines[1], 10, 64)
							if e1 != nil || e2 != nil || a != b { shardBad++; continue }
							totalDocs += a
						}
					}
					rep.check("search_sqlite_counts", shardBad == 0, map[string]any{"shards_bad": shardBad, "docs_rows": totalDocs})
				}
			} else { rep.check("search_manifest_counts", false, map[string]any{"error": "manifest parse"}) }
		} else { rep.check("search_manifest_counts", false, map[string]any{"error": "missing manifest"}) }
	}
	rep.Seconds = round3(time.Since(t0).Seconds())
	if *out != "" {
		b, _ := json.MarshalIndent(rep, "", "  ")
		_ = writeFile(*out, append(b, '\n'))
	}
	fmt.Fprintf(os.Stderr, "[verify] ok=%v checks=%d errors=%d elapsed=%.1fs\n", rep.OK, len(rep.Checks), len(rep.Errors), rep.Seconds)
	if !rep.OK {
		for _, e := range rep.Errors { fmt.Fprintln(os.Stderr, "ERROR:", e) }
		return fmt.Errorf("verification failed")
	}
	return nil
}

func tBase(base, path string) string { return base + path }
func hash(s string) hash128 { return keyHash128(s) }

func readAllLimited(r *gzip.Reader) ([]byte, error) {
	var buf bytes.Buffer
	_, err := buf.ReadFrom(r)
	return buf.Bytes(), err
}

func extractLocs(data []byte) []string {
	var out []string
	for {
		i := bytes.Index(data, []byte("<loc>"))
		if i < 0 { break }
		j := bytes.Index(data[i+5:], []byte("</loc>"))
		if j < 0 { break }
		out = append(out, string(data[i+5:i+5+j]))
		data = data[i+5+j+6:]
	}
	return out
}

func extractContextURLs(ctx map[string]any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(u string) {
		if strings.HasPrefix(u, "/") && !seen[u] { seen[u] = true; out = append(out, u) }
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, val := range x {
				if (k == "u" || k == "url" || k == "href") {
					if s, ok := val.(string); ok { add(s) }
				}
				if k == "works" || k == "authors" || k == "editions" || k == "sec" || k == "au" || k == "r" {
					walk(val)
				}
			}
		case []any:
			for _, it := range x { walk(it) }
		}
	}
	walk(ctx)
	return out
}

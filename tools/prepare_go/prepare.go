package main

import (
	"bufio"
	"bytes"
	"runtime"
	"compress/gzip"
	"encoding/gob"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const NBuckets = 256

type prepOpts struct {
	Root            string
	Mode            string
	Raw             string
	RedirectsDir    string
	Workers         int
	BucketWorkers   int
	KeepTmp         bool
	ReuseTmp        bool
	TmpDir          string
	ReportPath      string
	Snapshot        string
	SkipContents    bool
	IncludeWA       bool
	IncludeEds      bool
	PartitionN      int
	PartitionK      int
}

type PreparedStats struct {
	WorksRaw           int64            `json:"works_raw"`
	WorksPrepared      int64            `json:"works_prepared"`
	AuthorsRaw         int64            `json:"authors_raw"`
	AuthorsPrepared    int64            `json:"authors_prepared"`
	EditionsRaw        int64            `json:"editions_raw"`
	EditionsPrepared   int64            `json:"editions_prepared"`
	WorksMissingAuthor int64            `json:"works_missing_author_refs"`
	EditionsMissingWork int64           `json:"editions_missing_work_refs"`
	EditionsMissingAuthor int64         `json:"editions_missing_author_refs"`
	RedirectsSkipped   int64            `json:"redirects_skipped"`
	DeletesSkipped     int64            `json:"deletes_skipped"`
	DuplicateKeys      int64            `json:"duplicate_keys_skipped"`
	AuthorWorksLinks   int64            `json:"author_works_links"`
	WorkEditionsLinks  int64            `json:"work_editions_links"`
	EditionAuthorLinks int64            `json:"edition_author_links"`
	Seconds            map[string]float64 `json:"seconds"`
}

func ctxFamilyForDump(family string) string {
	switch family {
	case FamilyWorks:
		return "works"
	case FamilyAuth:
		return "authors"
	case FamilyEds:
		return "books"
	}
	return family
}

func projectForFamily(family string) string {
	if family == FamilyEds {
		return "editions"
	}
	return "works-and-authors"
}

func (o *prepOpts) projectDir(family string) string {
	return filepath.Join(o.Root, projectForFamily(family))
}

func (o *prepOpts) contextRelPath(family, id string) string {
	sh := contextShard(id)
	if o.Mode == "agent" {
		return filepath.Join("generated", "data", "compact", ctxFamilyForDump(family), sh, id+".json")
	}
	return filepath.Join("generated", "data", "records", ctxFamilyForDump(family), sh, id+".json")
}

func (o *prepOpts) templateForFamily(family string) string {
	if o.Mode == "agent" {
		return "templates/record.html"
	}
	switch family {
	case FamilyWorks:
		return "templates/work.html"
	case FamilyAuth:
		return "templates/author.html"
	case FamilyEds:
		return "templates/edition.html"
	}
	return "templates/record.html"
}

func (o *prepOpts) trackedName(family, id string) string {
	return ctxFamilyForDump(family) + "/" + contextShard(id) + "/" + id
}

func (o *prepOpts) publicURL(family, id string) string {
	return "/" + ctxFamilyForDump(family) + "/" + id
}

func rawFamilyPath(rawRoot, family string) string {
	name := family
	if family == FamilyEds {
		name = "editions"
	}
	return filepath.Join(rawRoot, fmt.Sprintf("ol_dump_%s_%s.txt.gz", name, SnapshotDate))
}

func rawFamilyFiles(rawRoot, family string) ([]string, bool) {
	dir := filepath.Join(rawRoot, family)
	if st, err := os.Stat(dir); err == nil && st.IsDir() {
		matches, _ := filepath.Glob(filepath.Join(dir, "part-*.tsv"))
		sort.Strings(matches)
		if len(matches) > 0 {
			return matches, false
		}
	}
	p := rawFamilyPath(rawRoot, family)
	if _, err := os.Stat(p); err == nil {
		return []string{p}, true
	}
	return nil, false
}

// iterRawFamily iterates a family from either a full gzip dump or subset part
// files. The callback receives the record key and raw JSON payload.
func iterRawFamily(rawRoot, family string, fn func(key string, payload []byte, line int64) error) (int64, error) {
	files, isGz := rawFamilyFiles(rawRoot, family)
	if len(files) == 0 {
		return 0, fmt.Errorf("no raw files for family %s under %s", family, rawRoot)
	}
	var lines int64
	if isGz {
		for _, f := range files {
			n, err := iterTSV(f, func(key string, payload []byte, line int64) error {
				return fn(key, payload, line)
			})
			lines += n
			if err != nil {
				return lines, err
			}
		}
		return lines, nil
	}
	for _, fpath := range files {
		f, err := os.Open(fpath)
		if err != nil {
			return lines, err
		}
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				lines++
				line = trimLineEnd(line)
				if len(line) > 0 {
					if i := bytes.IndexByte(line, '\t'); i >= 0 {
						key := string(line[:i])
						payload := line[i+1:]
						if e := fn(key, payload, lines); e != nil {
							f.Close()
							return lines, e
						}
					}
				}
			}
			if err != nil {
				if err.Error() == "EOF" {
					break
				}
				f.Close()
				return lines, err
			}
		}
		f.Close()
	}
	return lines, nil
}

type workerFileSet struct {
	dir    string
	prefix string
	ext    string
	mu     sync.Mutex
	files  map[int]*os.File
	writers map[int]*bufio.Writer
}

func newWorkerFileSet(dir, prefix, ext string) (*workerFileSet, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	return &workerFileSet{dir: dir, prefix: prefix, ext: ext, files: map[int]*os.File{}, writers: map[int]*bufio.Writer{}}, nil
}

func (w *workerFileSet) writer(worker int) (*bufio.Writer, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if bw, ok := w.writers[worker]; ok {
		return bw, nil
	}
	p := filepath.Join(w.dir, fmt.Sprintf("%s-w%02d%s", w.prefix, worker, w.ext))
	f, err := os.Create(p)
	if err != nil {
		return nil, err
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	w.files[worker] = f
	w.writers[worker] = bw
	return bw, nil
}

func (w *workerFileSet) close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	var first error
	for i, bw := range w.writers {
		if err := bw.Flush(); err != nil && first == nil {
			first = err
		}
		if err := w.files[i].Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (w *workerFileSet) paths() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.writers))
	for i := 0; i < len(w.writers); i++ {
		out = append(out, filepath.Join(w.dir, fmt.Sprintf("%s-w%02d%s", w.prefix, i, w.ext)))
	}
	sort.Strings(out)
	return out
}

func writeLine(bw *bufio.Writer, parts ...string) {
	for i, p := range parts {
		if i > 0 {
			bw.WriteByte('\t')
		}
		bw.WriteString(p)
	}
	bw.WriteByte('\n')
}

// partitionByKey reads worker files and writes bucket files based on the first
// tab-separated field used as key.
func partitionByKey(files []string, outDir string, keyField int, workers int) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	// Parallel partition by input line hash independent; use mutex per bucket.
	var mu [NBuckets]sync.Mutex
	var fhs [NBuckets]*os.File
	var bws [NBuckets]*bufio.Writer
	open := func(b int) (*bufio.Writer, error) {
		if bws[b] != nil {
			return bws[b], nil
		}
		p := filepath.Join(outDir, fmt.Sprintf("b%03d.tsv", b))
		f, err := os.Create(p)
		if err != nil {
			return nil, err
		}
		fhs[b] = f
		bws[b] = bufio.NewWriterSize(f, 256<<10)
		return bws[b], nil
	}
	for _, fpath := range files {
		f, err := os.Open(fpath)
		if err != nil {
			continue
		}
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				line = trimLineEnd(line)
				if len(line) > 0 {
					fields := strings.SplitN(string(line), "\t", keyField+2)
					if len(fields) > keyField {
						key := fields[keyField]
						b := hashBucket(key, NBuckets)
						mu[b].Lock()
						bw, e := open(b)
						if e == nil {
							bw.Write(line)
							bw.WriteByte('\n')
						}
						mu[b].Unlock()
					}
				}
			}
			if err != nil {
				if err.Error() == "EOF" {
					break
				}
				f.Close()
				return err
			}
		}
		f.Close()
	}
	var first error
	for b := range bws {
		if bws[b] != nil {
			if err := bws[b].Flush(); err != nil && first == nil {
				first = err
			}
			if err := fhs[b].Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

// partitionEditions routes edition records to the bucket of their primary work
// and optionally to buckets of additional work links.
func partitionEditions(files []string, outDir string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	var mu [NBuckets]sync.Mutex
	var fhs [NBuckets]*os.File
	var bws [NBuckets]*bufio.Writer
	open := func(b int) (*bufio.Writer, error) {
		if bws[b] != nil {
			return bws[b], nil
		}
		p := filepath.Join(outDir, fmt.Sprintf("b%03d.tsv", b))
		f, err := os.Create(p)
		if err != nil {
			return nil, err
		}
		fhs[b] = f
		bws[b] = bufio.NewWriterSize(f, 256<<10)
		return bws[b], nil
	}
	writeRec := func(b int, rest []byte) {
		mu[b].Lock()
		bw, e := open(b)
		if e == nil {
			bw.Write(rest)
			bw.WriteByte('\n')
		}
		mu[b].Unlock()
	}
	for _, fpath := range files {
		f, err := os.Open(fpath)
		if err != nil {
			continue
		}
		r := bufio.NewReaderSize(f, 1<<20)
		for {
			line, err := r.ReadBytes('\n')
			if len(line) > 0 {
				line = trimLineEnd(line)
				if len(line) > 0 {
					first := strings.IndexByte(string(line), '\t')
					if first > 0 {
						rest := line[first+1:]
						second := strings.IndexByte(string(rest), '\t')
						if second >= 0 {
							b1s := string(line[:first])
							b1, e1 := strconv.Atoi(b1s)
							others := string(rest[:second])
							payload := rest[second+1:]
							if e1 == nil && b1 >= 0 && b1 < NBuckets {
								writeRec(b1, payload)
								if others != "" {
									for _, os := range strings.Split(others, ",") {
										if oi, e := strconv.Atoi(os); e == nil && oi >= 0 && oi < NBuckets && oi != b1 {
											writeRec(oi, payload)
										}
									}
								}
							}
						}
					}
				}
			}
			if err != nil {
				if err.Error() == "EOF" {
					break
				}
				f.Close()
				return err
			}
		}
		f.Close()
	}
	var first error
	for b := range bws {
		if bws[b] != nil {
			if err := bws[b].Flush(); err != nil && first == nil {
				first = err
			}
			if err := fhs[b].Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}



func prepLazyLookup(key string) (string, bool) {
	b := hashBucket(key, NBuckets)
	m, ok := prepRedirectShards[b]
	if !ok {
		m = map[string]string{}
		p := filepath.Join(prepRedirectRoot, "redirect-shards", fmt.Sprintf("b%03d.tsv.gz", b))
		if f, err := os.Open(p); err == nil {
			if gz, e := gzip.NewReader(bufio.NewReaderSize(f, 1<<20)); e == nil {
				r := bufio.NewReaderSize(gz, 1<<20)
				for {
					line, err := r.ReadBytes('\n')
					if len(line) > 0 {
						line = trimLineEnd(line)
						parts := strings.SplitN(string(line), "\t", 2)
						if len(parts) == 2 && parts[0] != parts[1] { m[parts[0]] = parts[1] }
					}
					if err != nil { break }
				}
				gz.Close()
			}
			f.Close()
		}
		prepRedirectShards[b] = m
	}
	v, ok := m[key]
	return v, ok
}

func loadPrepareRedirects(root, rawDir string) error {
	p := filepath.Join(root, "shared", "generated", "redirects.tsv.gz")
	if st, err := os.Stat(p); err == nil && st.Size() > 100 {
		shared := filepath.Join(root, "shared", "generated")
		if err := writeRedirectShardsFromCache(shared); err != nil { return err }
		redirectMap = map[string]string{}
		prepRedirectRoot = shared
		prepRedirectShards = map[int]map[string]string{}
		lazyRedirectLookup = prepLazyLookup
		deleteSet = map[string]bool{}
		deleteHashes = nil
		cachePath := filepath.Join(root, "shared", "generated", "deletes-hashes.bin")
		if b, err := os.ReadFile(cachePath); err == nil && len(b)%16 == 0 && len(b) > 0 {
			deleteHashes = make(map[hash128]struct{}, len(b)/16)
			for i := 0; i+16 <= len(b); i += 16 {
				var h hash128
				h.a = uint64(b[i])<<56 | uint64(b[i+1])<<48 | uint64(b[i+2])<<40 | uint64(b[i+3])<<32 |
					uint64(b[i+4])<<24 | uint64(b[i+5])<<16 | uint64(b[i+6])<<8 | uint64(b[i+7])
				h.b = uint64(b[i+8])<<56 | uint64(b[i+9])<<48 | uint64(b[i+10])<<40 | uint64(b[i+11])<<32 |
					uint64(b[i+12])<<24 | uint64(b[i+13])<<16 | uint64(b[i+14])<<8 | uint64(b[i+15])
				deleteHashes[h] = struct{}{}
			}
			return nil
		}
		delPath := filepath.Join(rawDir, fmt.Sprintf("ol_dump_deletes_%s.txt.gz", SnapshotDate))
		if _, err := os.Stat(delPath); err == nil {
			deleteHashes = map[hash128]struct{}{}
			buf := bytes.NewBuffer(make([]byte, 0, 1<<20))
			_, err = iterTSV(delPath, func(key string, payload []byte, line int64) error {
				h := keyHash128(key)
				deleteHashes[h] = struct{}{}
				var raw [16]byte
				raw[0] = byte(h.a >> 56); raw[1] = byte(h.a >> 48); raw[2] = byte(h.a >> 40); raw[3] = byte(h.a >> 32)
				raw[4] = byte(h.a >> 24); raw[5] = byte(h.a >> 16); raw[6] = byte(h.a >> 8); raw[7] = byte(h.a)
				raw[8] = byte(h.b >> 56); raw[9] = byte(h.b >> 48); raw[10] = byte(h.b >> 40); raw[11] = byte(h.b >> 32)
				raw[12] = byte(h.b >> 24); raw[13] = byte(h.b >> 16); raw[14] = byte(h.b >> 8); raw[15] = byte(h.b)
				buf.Write(raw[:])
				return nil
			})
			if err != nil { return err }
			_ = writeFile(cachePath, buf.Bytes())
		}
		return nil
	}
	_, _, err := loadRedirectsAndDeletes(rawDir)
	return err
}


// bucketSink routes complete TSV lines from ingest workers into 256 bucket
// files without an intermediate worker-file partition pass.
type bucketSink struct {
	dir  string
	ch   []chan []byte
	wg   sync.WaitGroup
	mu   sync.Mutex
	first error
}

func newBucketSink(dir string) (*bucketSink, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &bucketSink{dir: dir, ch: make([]chan []byte, NBuckets)}
	for b := 0; b < NBuckets; b++ {
		ch := make(chan []byte, 128)
		s.ch[b] = ch
		s.wg.Add(1)
		go func(b int, ch chan []byte) {
			defer s.wg.Done()
			f, err := os.Create(filepath.Join(s.dir, fmt.Sprintf("b%03d.tsv", b)))
			if err != nil {
				s.mu.Lock()
				if s.first == nil { s.first = err }
				s.mu.Unlock()
				for range ch { }
				return
			}
			bw := bufio.NewWriterSize(f, 256<<10)
			for line := range ch {
				if _, err := bw.Write(line); err != nil {
					s.mu.Lock()
					if s.first == nil { s.first = err }
					s.mu.Unlock()
				}
			}
			if err := bw.Flush(); err != nil {
				s.mu.Lock()
				if s.first == nil { s.first = err }
				s.mu.Unlock()
			}
			if err := f.Close(); err != nil {
				s.mu.Lock()
				if s.first == nil { s.first = err }
				s.mu.Unlock()
			}
		}(b, ch)
	}
	return s, nil
}

func (s *bucketSink) sendRecord(b int, key string, payload []byte) {
	if b < 0 || b >= NBuckets { return }
	line := make([]byte, len(key)+1+len(payload)+1)
	n := copy(line, key)
	line[n] = '\t'; n++
	n += copy(line[n:], payload)
	line[n] = '\n'
	s.ch[b] <- line
}

func (s *bucketSink) sendFields(b int, fields ...string) {
	if b < 0 || b >= NBuckets { return }
	total := 1
	for _, f := range fields { total += len(f) + 1 }
	line := make([]byte, 0, total)
	for i, f := range fields {
		if i > 0 { line = append(line, '\t') }
		line = append(line, f...)
	}
	line = append(line, '\n')
	s.ch[b] <- line
}

func (s *bucketSink) close() error {
	for _, ch := range s.ch { close(ch) }
	s.wg.Wait()
	return s.first
}

func runPrepare(args []string) error {
	fs := flag.NewFlagSet("prepare", flag.ContinueOnError)
	root := fs.String("root", ".", "repository root containing works-and-authors and editions projects")
	mode := fs.String("mode", "faithful", "faithful or agent")
	raw := fs.String("raw", "/data/raw/ol_dump_"+SnapshotDate, "raw snapshot or subset directory")
	redirDir := fs.String("redirects-dir", "/data/raw/ol_dump_"+SnapshotDate, "directory containing redirects and deletes dumps")
	workers := fs.Int("workers", 8, "ingest worker goroutines")
	bucketWorkers := fs.Int("bucket-workers", 4, "parallel bucket processing workers")
	keepTmp := fs.Bool("keep-tmp", false, "keep temporary bucket files")
	reuseTmp := fs.Bool("reuse-tmp", false, "reuse existing complete .tmp-prepare buckets and author-name cache from a previous keep-tmp run")
	report := fs.String("report", "", "write JSON report here")
	projectsFlag := fs.String("projects", "both", "both, works-and-authors or editions")
	partitions := fs.Int("partitions", 1, "split output pages into this many disjoint hash partitions")
	partition := fs.Int("partition", 0, "zero-based partition index to output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	includeWA, includeEds := true, true
	switch *projectsFlag {
	case "both", "":
	case "works-and-authors":
		includeEds = false
	case "editions":
		includeWA = false
	default:
		return fmt.Errorf("projects must be both, works-and-authors or editions")
	}
	if *mode != "faithful" && *mode != "agent" {
		return fmt.Errorf("mode must be faithful or agent")
	}
	o := &prepOpts{Root: *root, Mode: *mode, Raw: *raw, RedirectsDir: *redirDir, Workers: workerCount(*workers), BucketWorkers: *bucketWorkers, KeepTmp: *keepTmp, ReuseTmp: *reuseTmp, Snapshot: SnapshotDate, ReportPath: *report, IncludeWA: includeWA, IncludeEds: includeEds}
	if o.BucketWorkers < 1 {
		o.BucketWorkers = 1
	}
	if o.BucketWorkers > 32 {
		o.BucketWorkers = 32
	}
	if *partitions < 1 { return fmt.Errorf("--partitions must be >= 1") }
	if *partition < 0 || *partition >= *partitions { return fmt.Errorf("--partition must be in [0,partitions)") }
	o.PartitionN = *partitions
	o.PartitionK = *partition
	o.TmpDir = filepath.Join(o.Root, ".tmp-prepare")
	stats := &PreparedStats{Seconds: map[string]float64{}}
	t0 := time.Now()
	fmt.Fprintf(os.Stderr, "[prepare] root=%s mode=%s raw=%s workers=%d bucket-workers=%d\n", o.Root, o.Mode, o.Raw, o.Workers, o.BucketWorkers)

	// Load redirects/deletes from cache when available, else snapshot dumps.
	tLoad := time.Now()
	if err := loadPrepareRedirects(o.Root, o.RedirectsDir); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "[prepare] snapshot redirect/delete maps loaded (%.2fs)\n", time.Since(tLoad).Seconds())
	// Fresh prepare state (unless explicitly reusing a cached raw bucket set).
	if !o.ReuseTmp {
		if err := os.RemoveAll(o.TmpDir); err != nil {
			return err
		}
	}
	for _, proj := range []string{"works-and-authors", "editions"} {
		for _, rel := range []string{"generated/data", "generated/search", "generated/routes"} {
			p := filepath.Join(o.Root, proj, rel)
			if err := os.RemoveAll(p); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Join(o.Root, proj, "content"), 0o755); err != nil {
			return err
		}
	}
	sharedGen := filepath.Join(o.Root, "shared", "generated")
	if err := os.MkdirAll(sharedGen, 0o755); err != nil {
		return err
	}
	// Preserve the snapshot-wide redirects map across preparations of the same
	// snapshot; it is independent of subset/mode and expensive to recompress.
	if entries, err := os.ReadDir(sharedGen); err == nil {
		for _, ent := range entries {
			if ent.Name() == "redirects.tsv.gz" || ent.Name() == "deletes-hashes.bin" || ent.Name() == "redirect-shards" {
				continue
			}
			if err := os.RemoveAll(filepath.Join(sharedGen, ent.Name())); err != nil {
				return err
			}
		}
	}
	for _, d := range []string{"authors-w", "works-w", "editions-w", "rels-w", "authors", "works", "editions", "author_works", "author_editions", "work_editions", "tracked", "routes", "search", "author_raw", "work_raw", "edition_raw"} {
		if err := os.MkdirAll(filepath.Join(o.TmpDir, d), 0o755); err != nil {
			return err
		}
	}

	authorNames := map[string]string{}
	cachePath := filepath.Join(o.TmpDir, "raw-cache.gob")
	st := time.Now()
	if !o.ReuseTmp {
	// ---------- Stage 1: authors pass ----------
	authorPreparedKeys := map[string]bool{}
	var authorNamesMu sync.Mutex
	var authorRaw atomic.Int64
	var authorSkippedRedirect, authorSkippedDelete atomic.Int64
	{
		var authSink *bucketSink
		if o.IncludeWA {
			var err error
			authSink, err = newBucketSink(filepath.Join(o.TmpDir, "authors"))
			if err != nil {
				return err
			}
		}
		chans := make([]chan *lineRecord, o.Workers)
		var wg sync.WaitGroup
		for i := 0; i < o.Workers; i++ {
			chans[i] = make(chan *lineRecord, 256)
			wg.Add(1)
			go func(wi int) {
				defer wg.Done()
				localNames := map[string]string{}
				var locRedirect, locDelete int64
				for lr := range chans[wi] {
					key := lr.key
					if key == "" {
						continue
					}
					if _, isred := redirectMap[key]; isred {
						locRedirect++
						continue
					}
					if isDeletedKey(key) {
						locDelete++
						continue
					}
					r, err := parseRecord(lr.line)
					if err != nil {
						continue
					}
					name := firstString(r, "name", "personal_name", "fuller_name")
					if name == "" {
						name = idOfKey(key)
					}
					localNames[key] = name
					if authSink != nil {
						authSink.sendRecord(hashBucket(key, NBuckets), key, lr.line)
					}
				}
				authorNamesMu.Lock()
				for k, v := range localNames {
					authorNames[k] = v
					authorPreparedKeys[k] = true
				}
				authorNamesMu.Unlock()
				authorSkippedRedirect.Add(locRedirect)
				authorSkippedDelete.Add(locDelete)
			}(i)
		}
		lines, err := iterRawFamily(o.Raw, FamilyAuth, func(key string, payload []byte, line int64) error {
			authorRaw.Add(1)
			cp := make([]byte, len(payload))
			copy(cp, payload)
			chans[hashBucket(key, o.Workers)] <- &lineRecord{key: key, line: cp}
			return nil
		})
		_ = lines
		for i := range chans {
			close(chans[i])
		}
		wg.Wait()
		if err != nil {
			return err
		}
		if authSink != nil {
			if err := authSink.close(); err != nil {
				return err
			}
		}
	}
	stats.AuthorsRaw = authorRaw.Load()
	stats.AuthorsPrepared = int64(len(authorPreparedKeys))
	stats.RedirectsSkipped += authorSkippedRedirect.Load()
	stats.DeletesSkipped += authorSkippedDelete.Load()
	stats.Seconds["authors_ingest"] = round3(time.Since(st).Seconds())
	fmt.Fprintf(os.Stderr, "[prepare] authors raw=%d prepared=%d (%.1fs)\n", stats.AuthorsRaw, stats.AuthorsPrepared, time.Since(st).Seconds())

	// ---------- Stage 2: works pass + author-work relations ----------
	st = time.Now()
	var workRaw atomic.Int64
	var workSkippedRedirect, workSkippedDelete, workMissingAuthor atomic.Int64
	var workRelCount atomic.Int64
	{
		workSink, err := newBucketSink(filepath.Join(o.TmpDir, "works"))
		if err != nil {
			return err
		}
		var awSink *bucketSink
		if o.IncludeWA {
			var err error
			awSink, err = newBucketSink(filepath.Join(o.TmpDir, "author_works"))
			if err != nil {
				workSink.close()
				return err
			}
		}
		chans := make([]chan *lineRecord, o.Workers)
		var wg sync.WaitGroup
		for i := 0; i < o.Workers; i++ {
			chans[i] = make(chan *lineRecord, 256)
			wg.Add(1)
			go func(wi int) {
				defer wg.Done()
				var locRedirect, locDelete, locMissing, locRel int64
				for lr := range chans[wi] {
					key := lr.key
					if key == "" {
						continue
					}
					if _, isred := redirectMap[key]; isred {
						locRedirect++
						continue
					}
					if isDeletedKey(key) {
						locDelete++
						continue
					}
					r, err := parseRecord(lr.line)
					if err != nil {
						continue
					}
					workSink.sendRecord(hashBucket(key, NBuckets), key, lr.line)
					title := firstString(r, "title")
					year := extractYear(firstString(r, "first_publish_date"))
					arefs := extractAuthors(r)
					seen := map[string]bool{}
					for _, aref := range arefs {
						canon, _, ok := resolveRedirect(aref, 64)
						if !ok {
							locMissing++
							continue
						}
						exists := authorPreparedKeys[canon]
						if !exists {
							locMissing++
						}
						if seen[canon] {
							continue
						}
						seen[canon] = true
						titleJSON, _ := json.Marshal(title)
						if awSink != nil {
							awSink.sendFields(hashBucket(canon, NBuckets), canon, key, string(titleJSON), year)
						}
						if exists {
							locRel++
						}
					}
				}
				workSkippedRedirect.Add(locRedirect)
				workSkippedDelete.Add(locDelete)
				workMissingAuthor.Add(locMissing)
				workRelCount.Add(locRel)
			}(i)
		}
		_, err = iterRawFamily(o.Raw, FamilyWorks, func(key string, payload []byte, line int64) error {
			workRaw.Add(1)
			cp := make([]byte, len(payload))
			copy(cp, payload)
			chans[hashBucket(key, o.Workers)] <- &lineRecord{key: key, line: cp}
			return nil
		})
		for i := range chans {
			close(chans[i])
		}
		wg.Wait()
		if err != nil {
			return err
		}
		if err := workSink.close(); err != nil {
			return err
		}
		if awSink != nil {
			if err := awSink.close(); err != nil {
				return err
			}
		}
		stats.AuthorWorksLinks = workRelCount.Load()
	}
	stats.WorksRaw = workRaw.Load()
	stats.WorksMissingAuthor = workMissingAuthor.Load()
	stats.RedirectsSkipped += workSkippedRedirect.Load()
	stats.DeletesSkipped += workSkippedDelete.Load()
	stats.Seconds["works_ingest"] = round3(time.Since(st).Seconds())
	fmt.Fprintf(os.Stderr, "[prepare] works raw=%d links=%d missing-author=%d (%.1fs)\n", stats.WorksRaw, stats.AuthorWorksLinks, stats.WorksMissingAuthor, time.Since(st).Seconds())

	// ---------- Stage 3: editions pass ----------
	st = time.Now()
	var edRaw atomic.Int64
	var edSkippedRedirect, edSkippedDelete, edMissingWork, edMissingAuthor atomic.Int64
	var workEdLinks, edAuthorLinks atomic.Int64
	{
		edSink, err := newBucketSink(filepath.Join(o.TmpDir, "editions"))
		if err != nil {
			return err
		}
		var weSink, aeSink *bucketSink
		if o.IncludeEds {
			var err error
			weSink, err = newBucketSink(filepath.Join(o.TmpDir, "work_editions"))
			if err != nil {
				edSink.close()
				return err
			}
			aeSink, err = newBucketSink(filepath.Join(o.TmpDir, "author_editions"))
			if err != nil {
				edSink.close(); weSink.close()
				return err
			}
		}
		chans := make([]chan *lineRecord, o.Workers)
		var wg sync.WaitGroup
		for i := 0; i < o.Workers; i++ {
			chans[i] = make(chan *lineRecord, 256)
			wg.Add(1)
			go func(wi int) {
				defer wg.Done()
				var locRedirect, locDelete, locMissW, locMissA, locWE, locAE int64
				for lr := range chans[wi] {
					key := lr.key
					if key == "" {
						continue
					}
					if _, isred := redirectMap[key]; isred {
						locRedirect++
						continue
					}
					if isDeletedKey(key) {
						locDelete++
						continue
					}
					r, err := parseRecord(lr.line)
					if err != nil {
						continue
					}
					wrefs := extractWorks(r)
					var canonWorks []string
					seenW := map[string]bool{}
					for _, wref := range wrefs {
						canon, _, ok := resolveRedirect(wref, 64)
						if !ok {
							locMissW++
							continue
						}
						// Keep the canonical reference even if the work is absent
						// from a filtered subset; bucket routing remains deterministic.
						if seenW[canon] {
							continue
						}
						seenW[canon] = true
						canonWorks = append(canonWorks, canon)
						if weSink != nil {
							weSink.sendFields(hashBucket(canon, NBuckets), canon, key)
						}
						locWE++
					}
					primary := ""
					if len(canonWorks) > 0 {
						primary = canonWorks[0]
					}
					b := hashBucket(key, NBuckets)
					if primary != "" {
						b = hashBucket(primary, NBuckets)
					}
					edSink.sendRecord(b, key, lr.line)
					if len(canonWorks) > 1 {
						for _, w := range canonWorks[1:] {
							if ob := hashBucket(w, NBuckets); ob != b {
								edSink.sendRecord(ob, key, lr.line)
							}
						}
					}
					arefs := extractAuthors(r)
					seenA := map[string]bool{}
					for _, aref := range arefs {
						canon, _, ok := resolveRedirect(aref, 64)
						if !ok {
							locMissA++
							continue
						}
						exists := authorPreparedKeys[canon]
						if !exists {
							locMissA++
						}
						if seenA[canon] {
							continue
						}
						seenA[canon] = true
						if aeSink != nil {
							aeSink.sendFields(hashBucket(canon, NBuckets), canon, key)
						}
						if exists {
							locAE++
						}
					}
				}
				edSkippedRedirect.Add(locRedirect)
				edSkippedDelete.Add(locDelete)
				edMissingWork.Add(locMissW)
				edMissingAuthor.Add(locMissA)
				workEdLinks.Add(locWE)
				edAuthorLinks.Add(locAE)
			}(i)
		}
		_, err = iterRawFamily(o.Raw, FamilyEds, func(key string, payload []byte, line int64) error {
			edRaw.Add(1)
			cp := make([]byte, len(payload))
			copy(cp, payload)
			chans[hashBucket(key, o.Workers)] <- &lineRecord{key: key, line: cp}
			return nil
		})
		for i := range chans {
			close(chans[i])
		}
		wg.Wait()
		if err != nil {
			return err
		}
		if err := edSink.close(); err != nil {
			return err
		}
		if weSink != nil {
			if err := weSink.close(); err != nil {
				return err
			}
		}
		if aeSink != nil {
			if err := aeSink.close(); err != nil {
				return err
			}
		}
	}
	stats.EditionsRaw = edRaw.Load()
	stats.EditionsMissingWork = edMissingWork.Load()
	stats.EditionsMissingAuthor = edMissingAuthor.Load()
	stats.WorkEditionsLinks = workEdLinks.Load()
	stats.EditionAuthorLinks = edAuthorLinks.Load()
	stats.RedirectsSkipped += edSkippedRedirect.Load()
	stats.DeletesSkipped += edSkippedDelete.Load()
	stats.Seconds["editions_ingest"] = round3(time.Since(st).Seconds())
	fmt.Fprintf(os.Stderr, "[prepare] editions raw=%d work-links=%d author-links=%d missing-work=%d missing-author=%d (%.1fs)\n", stats.EditionsRaw, stats.WorkEditionsLinks, stats.EditionAuthorLinks, stats.EditionsMissingWork, stats.EditionsMissingAuthor, time.Since(st).Seconds())

	// Cache raw-pass state for later partitions on this host (same source snapshot).
	if o.KeepTmp {
		if f, err := os.Create(cachePath); err == nil {
			enc := gob.NewEncoder(bufio.NewWriterSize(f, 1<<20))
			_ = enc.Encode(authorNames)
			_ = enc.Encode(stats)
			_ = f.Close()
		}
	}
	} else {
		f, err := os.Open(cachePath)
		if err != nil { return fmt.Errorf("reuse-tmp: %w", err) }
		dec := gob.NewDecoder(bufio.NewReaderSize(f, 1<<20))
		if err := dec.Decode(&authorNames); err != nil { f.Close(); return fmt.Errorf("reuse-tmp authors: %w", err) }
		if err := dec.Decode(stats); err != nil { f.Close(); return fmt.Errorf("reuse-tmp stats: %w", err) }
		_ = f.Close()
		stats.Seconds["reuse_tmp"] = 0.0
		fmt.Fprintf(os.Stderr, "[prepare] reused temporary buckets (%d author names)\n", len(authorNames))
	}
	// ---------- Stage 4: bucket processing ----------
	st = time.Now()
	ctx := &bucketContext{opts: o, authorNames: authorNames, stats: stats}
	if err := ctx.processWorkEditionBuckets(); err != nil {
		return err
	}
	stats.Seconds["work_edition_buckets"] = round3(time.Since(st).Seconds())
	fmt.Fprintf(os.Stderr, "[prepare] work/edition buckets done (%.1fs)\n", time.Since(st).Seconds())

	st = time.Now()
	if o.IncludeWA {
		if err := ctx.processAuthorBuckets(); err != nil {
			return err
		}
	}
	stats.Seconds["author_buckets"] = round3(time.Since(st).Seconds())
	fmt.Fprintf(os.Stderr, "[prepare] author buckets done (%.1fs)\n", time.Since(st).Seconds())

	// ---------- Stage 5: finalize ----------
	st = time.Now()
	if err := ctx.finalize(); err != nil {
		return err
	}
	stats.Seconds["finalize"] = round3(time.Since(st).Seconds())
	stats.WorksPrepared = ctx.worksPrepared.Load()
	stats.AuthorsPrepared = ctx.authorsPrepared.Load()
	stats.EditionsPrepared = ctx.editionsPrepared.Load()
	stats.Seconds["total"] = round3(time.Since(t0).Seconds())

	// write indexes as gzipped TSV shards (explicit dependency relationships)
	if o.IncludeWA {
		if err := compressIndexDir(filepath.Join(o.TmpDir, "author_works"), filepath.Join(sharedGen, "index", "author_works")); err != nil {
			return err
		}
	}
	if o.IncludeEds {
		if err := compressIndexDir(filepath.Join(o.TmpDir, "author_editions"), filepath.Join(sharedGen, "index", "author_editions")); err != nil {
			return err
		}
		if err := compressIndexDir(filepath.Join(o.TmpDir, "work_editions"), filepath.Join(sharedGen, "index", "work_editions")); err != nil {
			return err
		}
	}
	// redirects map and sharded lookup index for serving and incremental apply
	rmPath := filepath.Join(sharedGen, "redirects.tsv.gz")
	if st, err := os.Stat(rmPath); err != nil || st.Size() < 100 {
		if err := writeRedirectsMap(sharedGen); err != nil {
			return err
		}
	}
	if err := writeRedirectShardsFromCache(sharedGen); err != nil {
		return err
	}
	reportBytes, _ := json.MarshalIndent(stats, "", "  ")
	reportBytes = append(reportBytes, '\n')
	_ = writeFile(filepath.Join(sharedGen, "prepare-report.json"), reportBytes)
	_ = writeFile(filepath.Join(o.Root, "shared", "generated", "stats.json"), reportBytes)
	if o.ReportPath != "" {
		if err := writeFile(o.ReportPath, reportBytes); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "[prepare] complete: works=%d authors=%d editions=%d total=%.1fs\n", stats.WorksPrepared, stats.AuthorsPrepared, stats.EditionsPrepared, time.Since(t0).Seconds())
	if !o.KeepTmp {
		_ = os.RemoveAll(o.TmpDir)
	}
	return nil
}

func compressIndexDir(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return nil
	}
	jobs := make(chan string)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	nw := runtime.NumCPU()
	if nw > 16 { nw = 16 }
	if nw < 1 { nw = 1 }
	for i := 0; i < nw; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for name := range jobs {
				in, err := os.Open(filepath.Join(srcDir, name))
				if err != nil {
					mu.Lock(); if firstErr == nil { firstErr = err }; mu.Unlock()
					continue
				}
				outp := filepath.Join(dstDir, strings.TrimSuffix(name, ".tsv")+".tsv.gz")
				out, err := os.Create(outp)
				if err != nil {
					in.Close(); mu.Lock(); if firstErr == nil { firstErr = err }; mu.Unlock()
					continue
				}
				gz, _ := gzip.NewWriterLevel(out, gzip.BestSpeed)
				_, cerr := copyBuffered(gz, in)
				gz.Close(); out.Close(); in.Close()
				if cerr != nil {
					mu.Lock(); if firstErr == nil { firstErr = cerr }; mu.Unlock()
				}
			}
		}()
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tsv") { continue }
		jobs <- e.Name()
	}
	close(jobs)
	wg.Wait()
	return firstErr
}

func copyBuffered(dst *gzip.Writer, src *os.File) (int64, error) {
	buf := make([]byte, 1<<20)
	var total int64
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return total, werr
			}
			total += int64(n)
		}
		if err != nil {
			if err.Error() == "EOF" {
				return total, nil
			}
			return total, err
		}
	}
}

func writeRedirectsMap(sharedGen string) error {
	p := filepath.Join(sharedGen, "redirects.tsv.gz")
	f, err := os.Create(p)
	if err != nil {
		return err
	}
	gz, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	keys := make([]string, 0, len(redirectMap))
	for k := range redirectMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		to := redirectMap[k]
		if to == "" || to == k {
			continue
		}
		// strip family key to public route
		fromRoute := strings.TrimPrefix(k, "/")
		toRoute := strings.TrimPrefix(to, "/")
		gz.Write([]byte("/" + fromRoute + "\t/" + toRoute + "\n"))
	}
	gz.Close()
	return f.Close()
}

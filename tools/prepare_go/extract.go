package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type scaleSpec struct {
	Label string
	Size  int64
	Frac  float64
	Thresh uint64
}

func parseScales(s string) ([]scaleSpec, error) {
	var out []scaleSpec
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("bad scale %q", part)
		}
		frac := float64(n) / 117473181.0
		if frac > 1 {
			frac = 1
		}
		out = append(out, scaleSpec{Label: part, Size: n, Frac: frac, Thresh: uint64(frac * float64(^uint64(0)))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size < out[j].Size })
	return out, nil
}

type extractWorker struct {
	idx     int
	scales  []scaleSpec
	family  string
	outRoot string
	writers [][]*bufio.Writer
	files   [][]*os.File
	counts  []int64
}

func newExtractWorker(idx int, family, outRoot string, scales []scaleSpec) (*extractWorker, error) {
	w := &extractWorker{idx: idx, scales: scales, family: family, outRoot: outRoot}
	for _, sc := range scales {
		dir := filepath.Join(outRoot, sc.Label, family)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		p := filepath.Join(dir, fmt.Sprintf("part-%02d.tsv", idx))
		f, err := os.Create(p)
		if err != nil {
			return nil, err
		}
		w.files = append(w.files, []*os.File{f})
		w.writers = append(w.writers, []*bufio.Writer{bufio.NewWriterSize(f, 1<<20)})
		w.counts = append(w.counts, 0)
	}
	return w, nil
}

func (w *extractWorker) close() error {
	var first error
	for i := range w.writers {
		for _, bw := range w.writers[i] {
			if err := bw.Flush(); err != nil && first == nil {
				first = err
			}
			if err := w.files[i][0].Close(); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func (w *extractWorker) write(scaleIdx int, key string, payload []byte) {
	bw := w.writers[scaleIdx][0]
	bw.WriteString(key)
	bw.WriteByte('\t')
	bw.Write(payload)
	bw.WriteByte('\n')
	w.counts[scaleIdx]++
}

type selSets struct {
	work        []map[string]struct{}
	workMu      sync.Mutex
	authorRef   []map[string]struct{}
	authorRefMu sync.Mutex
}

func runExtract(args []string) error {
	fs := flag.NewFlagSet("extract", flag.ContinueOnError)
	raw := fs.String("raw", "/data/raw/ol_dump_"+SnapshotDate, "full raw dump directory")
	out := fs.String("out", "/data/subsets", "subset output root")
	scaleStr := fs.String("scales", "10000,100000,1000000,10000000,25000000", "comma-separated nominal page counts")
	workers := fs.Int("workers", 8, "worker goroutines")
	if err := fs.Parse(args); err != nil {
		return err
	}
	scales, err := parseScales(*scaleStr)
	if err != nil {
		return err
	}
	wN := workerCount(*workers)
	// redirects/deletes maps for canonicalisation and skipping
	_, _, err = loadRedirectsAndDeletes(*raw)
	if err != nil {
		return err
	}
	t0 := time.Now()
	manifest := map[string]any{"snapshot": SnapshotDate, "raw": *raw, "generated": time.Now().UTC().Format(time.RFC3339), "scales": map[string]any{}, "seconds": 0.0}
	sel := &selSets{work: make([]map[string]struct{}, len(scales)), authorRef: make([]map[string]struct{}, len(scales))}
	for i := range scales {
		sel.work[i] = map[string]struct{}{}
		sel.authorRef[i] = map[string]struct{}{}
	}
	scaleStats := make([]map[string]any, len(scales))
	for i, sc := range scales {
		scaleStats[i] = map[string]any{"nominal_pages": sc.Size, "fraction": sc.Frac, "families": map[string]int64{}}
	}

	runFamily := func(family string, selectFn func(r map[string]any, key string, scaleIdx int) (bool, []string)) error {
		path := filepath.Join(*raw, fmt.Sprintf("ol_dump_%s_%s.txt.gz", family, SnapshotDate))
		fmt.Fprintf(os.Stderr, "[extract] %s -> %s (workers=%d)\n", family, *out, wN)
		chans := make([]chan *lineRecord, wN)
		ws := make([]*extractWorker, wN)
		var wg sync.WaitGroup
		for i := 0; i < wN; i++ {
			chans[i] = make(chan *lineRecord, 512)
			w, err := newExtractWorker(i, family, *out, scales)
			if err != nil {
				return err
			}
			ws[i] = w
			wg.Add(1)
			go func(wi int) {
				defer wg.Done()
				w := ws[wi]
				for lr := range chans[wi] {
					key := lr.key
					if key == "" || redirectMap[key] != "" {
						continue
					}
					if deleteSet[key] {
						continue
					}
					r, err := parseRecord(lr.line)
					if err != nil {
						continue
					}
					// Determine each scale's eligibility.
					for si := range scales {
						ok, refs := selectFn(r, key, si)
						if ok {
							w.write(si, key, lr.line)
							if family != FamilyAuth {
								for _, ref := range refs {
									sel.authorRefMu.Lock()
									sel.authorRef[si][ref] = struct{}{}
									sel.authorRefMu.Unlock()
								}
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
			chans[hashBucket(key, wN)] <- &lineRecord{key: key, line: cp}
			return nil
		})
		for i := range chans {
			close(chans[i])
		}
		wg.Wait()
		if err != nil {
			return err
		}
		for i, w := range ws {
			if err := w.close(); err != nil {
				return err
			}
			for si := range scales {
				scaleStats[si]["families"].(map[string]int64)[family] += w.counts[si]
			}
			_ = i
		}
		fmt.Fprintf(os.Stderr, "[extract] %s read %d lines\n", family, lines)
		return nil
	}

	// Works pass: hash-selected works; collect selected work keys for editions
	// and canonical author references.
	err = runFamily(FamilyWorks, func(r map[string]any, key string, si int) (bool, []string) {
		if hashUniform(key) > scales[si].Thresh {
			return false, nil
		}
		sel.workMu.Lock()
		sel.work[si][key] = struct{}{}
		sel.workMu.Unlock()
		refs := extractAuthors(r)
		outRefs := make([]string, 0, len(refs))
		for _, ref := range refs {
			canon, _, ok := resolveRedirect(ref, 64)
			if ok {
				outRefs = append(outRefs, canon)
			}
		}
		return true, outRefs
	})
	if err != nil {
		return err
	}
	// Editions pass: include editions linked to selected works, or orphan
	// editions selected by hash.
	err = runFamily(FamilyEds, func(r map[string]any, key string, si int) (bool, []string) {
		works := extractWorks(r)
		linked := false
		for _, w := range works {
			canon, _, ok := resolveRedirect(w, 64)
			if ok {
				if _, exists := sel.work[si][canon]; exists {
					linked = true
					break
				}
			}
		}
		if len(works) > 0 && !linked {
			return false, nil
		}
		if len(works) == 0 && hashUniform(key) > scales[si].Thresh {
			return false, nil
		}
		refs := extractAuthors(r)
		outRefs := make([]string, 0, len(refs))
		for _, ref := range refs {
			canon, _, ok := resolveRedirect(ref, 64)
			if ok {
				outRefs = append(outRefs, canon)
			}
		}
		return true, outRefs
	})
	if err != nil {
		return err
	}
	// Authors pass: referenced or hash-selected.
	err = runFamily(FamilyAuth, func(r map[string]any, key string, si int) (bool, []string) {
		if _, ref := sel.authorRef[si][key]; ref {
			return true, nil
		}
		if hashUniform(key) <= scales[si].Thresh {
			return true, nil
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	for i, sc := range scales {
		scaleStats[i]["works_selected"] = len(sel.work[i])
		scaleStats[i]["referenced_authors"] = len(sel.authorRef[i])
		manifest["scales"].(map[string]any)[sc.Label] = scaleStats[i]
	}
	manifest["seconds"] = round3(time.Since(t0).Seconds())
	b, _ := json.MarshalIndent(manifest, "", "  ")
	b = append(b, '\n')
	_ = writeFile(filepath.Join(*out, "manifest.json"), b)
	fmt.Fprintf(os.Stderr, "[extract] done in %.1fs\n", time.Since(t0).Seconds())
	return nil
}

// Ensure json is used even when extract is compiled alone during development.
var _ = json.Marshal

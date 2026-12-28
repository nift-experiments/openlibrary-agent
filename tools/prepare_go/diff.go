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
	"time"
)

type hash128 struct{ a, b uint64 }

func fnv64aBytes(data []byte, seed uint64) uint64 {
	h := seed
	for _, c := range data {
		h ^= uint64(c)
		h *= 0x100000001b3
	}
	return h
}

func payloadHash(b []byte) hash128 {
	return hash128{a: fnv64aBytes(b, 14695981039346656037), b: fnv64aBytes(b, 1099511628211)}
}

func readRedirectsFile(dir string) (map[string]string, error) {
	p := filepath.Join(dir, fmt.Sprintf("ol_dump_redirects_%s.txt.gz", SnapshotDate))
	out := map[string]string{}
	if _, err := os.Stat(p); err != nil {
		return out, nil
	}
	_, err := iterTSV(p, func(key string, payload []byte, line int64) error {
		r, err := parseRecord(payload)
		if err != nil {
			return nil
		}
		out[key] = valString(r["location"])
		return nil
	})
	return out, err
}

func readDeletesFile(dir string) (map[string]bool, error) {
	p := filepath.Join(dir, fmt.Sprintf("ol_dump_deletes_%s.txt.gz", SnapshotDate))
	out := map[string]bool{}
	if _, err := os.Stat(p); err != nil {
		return out, nil
	}
	_, err := iterTSV(p, func(key string, payload []byte, line int64) error {
		out[key] = true
		return nil
	})
	return out, err
}

func runDiff(args []string) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	oldDir := fs.String("old", "", "old snapshot directory")
	newDir := fs.String("new", "", "new snapshot directory")
	out := fs.String("out", "events.jsonl", "event JSONL output")
	report := fs.String("report", "", "summary report JSON path")
	oldRedirDir := fs.String("old-redirects", "", "old redirects/deletes directory (defaults to --old)")
	newRedirDir := fs.String("new-redirects", "", "new redirects/deletes directory (defaults to --new)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *oldDir == "" || *newDir == "" {
		return fmt.Errorf("--old and --new are required")
	}
	ord := *oldRedirDir
	if ord == "" {
		ord = *oldDir
	}
	nrd := *newRedirDir
	if nrd == "" {
		nrd = *newDir
	}
	t0 := time.Now()
	oldRedir, err := readRedirectsFile(ord)
	if err != nil {
		return err
	}
	newRedir, err := readRedirectsFile(nrd)
	if err != nil {
		return err
	}
	newDel, err := readDeletesFile(nrd)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(*out)
	if err != nil {
		return err
	}
	w := bufio.NewWriterSize(f, 1<<20)
	counts := map[string]map[string]int64{
		"works":   {"add": 0, "update": 0, "delete": 0},
		"editions": {"add": 0, "update": 0, "delete": 0},
		"authors": {"add": 0, "update": 0, "delete": 0},
		"redirects": {"redirect": 0, "unredirect": 0},
	}
	writeEventHead := func(family, key, op string) {
		id := idOfKey(key)
		w.WriteString(`{"family":`)
		b, _ := json.Marshal(family)
		w.Write(b)
		w.WriteString(`,"key":`)
		b, _ = json.Marshal(key)
		w.Write(b)
		w.WriteString(`,"id":`)
		b, _ = json.Marshal(id)
		w.Write(b)
		w.WriteString(`,"op":`)
		b, _ = json.Marshal(op)
		w.Write(b)
	}
	// Redirect changes first.
	for k, v := range newRedir {
		oldv, ok := oldRedir[k]
		if !ok || oldv != v {
			writeEventHead("redirect", k, "redirect")
			w.WriteString(`,"redirect_to":`)
			b, _ := json.Marshal(v)
			w.Write(b)
			w.WriteString("}\n")
			counts["redirects"]["redirect"]++
		}
	}
	for k := range oldRedir {
		if _, ok := newRedir[k]; !ok {
			writeEventHead("redirect", k, "unredirect")
			w.WriteString("}\n")
			counts["redirects"]["unredirect"]++
		}
	}
	// Record families. Load old hashes, stream new, emit add/update, remainder deletes.
	for _, family := range []string{FamilyAuth, FamilyWorks, FamilyEds} {
		fmt.Fprintf(os.Stderr, "[diff] family %s\n", family)
		oldMap := map[string]hash128{}
		_, err := iterRawFamily(*oldDir, family, func(key string, payload []byte, line int64) error {
			if key == "" {
				return nil
			}
			oldMap[key] = payloadHash(payload)
			return nil
		})
		if err != nil {
			return err
		}
		_, err = iterRawFamily(*newDir, family, func(key string, payload []byte, line int64) error {
			if key == "" {
				return nil
			}
			if _, isr := newRedir[key]; isr {
				return nil
			}
			if newDel[key] {
				return nil
			}
			h := payloadHash(payload)
			if oldh, ok := oldMap[key]; !ok {
				writeEventHead(family, key, "add")
				w.WriteString(`,"payload":`)
				w.Write(payload)
				w.WriteString("}\n")
				counts[family]["add"]++
			} else {
				delete(oldMap, key)
				if oldh != h {
					writeEventHead(family, key, "update")
					w.WriteString(`,"payload":`)
					w.Write(payload)
					w.WriteString("}\n")
					counts[family]["update"]++
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(oldMap))
		for k := range oldMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			writeEventHead(family, k, "delete")
			w.WriteString("}\n")
			counts[family]["delete"]++
		}
	}
	if err := w.Flush(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	summary := map[string]any{"old": *oldDir, "new": *newDir, "events": *out, "counts": counts, "seconds": round3(time.Since(t0).Seconds())}
	b, _ := json.MarshalIndent(summary, "", "  ")
	b = append(b, '\n')
	if *report != "" {
		_ = writeFile(*report, b)
	}
	fmt.Println(string(b))
	return nil
}

var _ = strconv.Itoa

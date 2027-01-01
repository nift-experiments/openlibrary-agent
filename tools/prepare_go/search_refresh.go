package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

func runSearchRefresh(args []string) error {
	fs := flag.NewFlagSet("search-refresh", flag.ContinueOnError)
	root := fs.String("root", ".", "project root")
	mode := fs.String("mode", "agent", "faithful or agent")
	rowsIn := fs.String("rows", "", "input search-rows.jsonl")
	rowsOut := fs.String("out", "", "output search-rows.jsonl")
	workers := fs.Int("workers", 4, "workers")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rowsIn == "" || *rowsOut == "" {
		return fmt.Errorf("--rows and --out are required")
	}
	st := &applyState{o: &prepOpts{Root: *root, Mode: *mode}, monthly: &monthlyState{workTitles: map[string]string{}}, targets: map[string]map[string]bool{}, searchRows: map[string]map[string]any{}, searchDeletes: map[string]bool{}, deleteBuckets: map[string]int{}}
	type item struct {
		line     []byte
		cfam, id string
	}
	var items []item
	f, err := os.Open(*rowsIn)
	if err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 2<<20)
	for {
		line, er := r.ReadBytes('\n')
		if len(line) > 0 {
			line = trimLineEnd(line)
			var row map[string]any
			if e := json.Unmarshal(line, &row); e != nil {
				f.Close()
				return e
			}
			cfam := textOf(row["family"])
			id := textOf(row["id"])
			if cfam != "" && id != "" {
				items = append(items, item{line: append([]byte(nil), line...), cfam: cfam, id: id})
			}
		}
		if er != nil {
			break
		}
	}
	f.Close()
	ch := make(chan item)
	var wg sync.WaitGroup
	var mu sync.Mutex
	out, err := os.Create(filepath.Clean(*rowsOut))
	if err != nil {
		return err
	}
	bw := bufio.NewWriterSize(out, 2<<20)
	firstErr := error(nil)
	for w := 0; w < *workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range ch {
				var base map[string]any
				if e := json.Unmarshal(it.line, &base); e != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = e
					}
					mu.Unlock()
					return
				}
				fam := familyFromCtxFam(it.cfam)
				ctx, ok := st.loadCtx(fam, "/"+it.cfam+"/"+it.id)
				if !ok {
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("missing context %s/%s", it.cfam, it.id)
					}
					mu.Unlock()
					return
				}
				row := st.updateIndirectSearchRow(base, it.cfam, it.id, ctx)
				b, e := json.Marshal(row)
				if e != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = e
					}
					mu.Unlock()
					return
				}
				mu.Lock()
				if firstErr == nil {
					_, e = bw.Write(b)
					if e == nil {
						e = bw.WriteByte('\n')
					}
					if e != nil {
						firstErr = e
					}
				}
				mu.Unlock()
			}
		}()
	}
	for _, it := range items {
		ch <- it
	}
	close(ch)
	wg.Wait()
	if firstErr != nil {
		out.Close()
		return firstErr
	}
	if err := bw.Flush(); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	fmt.Printf("refreshed %d rows\n", len(items))
	return nil
}

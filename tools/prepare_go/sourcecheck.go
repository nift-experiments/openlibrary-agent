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
	"sort"
	"time"
)

func runSourceCheck(args []string) error {
	fs := flag.NewFlagSet("sourcecheck", flag.ContinueOnError)
	raw := fs.String("raw", "", "full raw snapshot directory")
	routesDir := fs.String("routes", "", "root containing p0..pN route trees")
	partN := fs.Int("partitions", 5, "number of partitions")
	partK := fs.Int("partition", -1, "verify only this partition (-1 all partitions)")
	out := fs.String("out", "", "JSON report path")
	if err := fs.Parse(args); err != nil { return err }
	if *raw == "" || *routesDir == "" { return fmt.Errorf("--raw and --routes required") }
	t0 := time.Now()
	redir, err := readRedirectsFile(*raw); if err != nil { return err }
	del, err := readDeletesFile(*raw); if err != nil { return err }
	projFor := map[string]string{"works": "works-and-authors", "authors": "works-and-authors", "books": "editions"}
	famDump := map[string]string{"works": FamilyWorks, "authors": FamilyAuth, "books": FamilyEds}
	type famReport struct {
		SourceUnique int64 `json:"source_unique"`
		RouteLines int64 `json:"route_lines"`
		RouteUnique int64 `json:"route_unique"`
		Missing int64 `json:"missing_from_routes"`
		Extra int64 `json:"extra_in_routes"`
		WrongPartition int64 `json:"wrong_partition"`
		RouteDuplicates int64 `json:"route_duplicates"`
		RedirectSourceRoutes int64 `json:"redirect_source_routes"`
		StaleDeletedRoutes int64 `json:"stale_deleted_routes"`
		SampleMissing []string `json:"sample_missing"`
		SampleExtra []string `json:"sample_extra"`
		OK bool `json:"ok"`
	}
	rep := map[string]any{"raw": *raw, "routes": *routesDir, "partitions": *partN, "partition": *partK}
	allOK := true
	for _, outFam := range []string{"works", "authors", "books"} {
		dumpFam := famDump[outFam]
		src := map[hash128]struct{}{}
		_, err := iterRawFamily(*raw, dumpFam, func(key string, payload []byte, line int64) error {
			if key == "" { return nil }
			id := idOfKey(key)
			if *partK >= 0 && int(partitionHashKey(outFam+"/"+id)%uint64(*partN)) != *partK { return nil }
			src[hashOf(outFam+"/"+id)] = struct{}{}
			return nil
		})
		if err != nil { return err }
		fr := &famReport{SourceUnique: int64(len(src))}
		seen := map[hash128]struct{}{}
		kStart, kEnd := 0, *partN
		if *partK >= 0 { kStart, kEnd = *partK, *partK+1 }
		for k := kStart; k < kEnd; k++ {
			dir := filepath.Join(*routesDir, fmt.Sprintf("p%d", k), projFor[outFam], "generated", "routes", outFam)
			files, _ := filepath.Glob(filepath.Join(dir, "b*.tsv.gz"))
			sort.Strings(files)
			for _, fp := range files {
				f, err := os.Open(fp); if err != nil { return err }
				gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20)); if err != nil { f.Close(); return err }
				r := bufio.NewReaderSize(gz, 1<<20)
				for {
					line, err := r.ReadBytes('\n')
					if len(line) > 0 {
						line = trimLineEnd(line)
						if i := bytes.IndexByte(line, '\t'); i > 0 {
							id := string(line[:i]); key := "/" + outFam + "/" + id
							if outFam == "books" { key = "/books/" + id }
							fr.RouteLines++
							h := hashOf(outFam+"/"+id)
							if _, ok := seen[h]; ok { fr.RouteDuplicates++ } else { seen[h] = struct{}{}; fr.RouteUnique++ }
							if int(partitionHashKey(outFam+"/"+id)%uint64(*partN)) != k { fr.WrongPartition++ }
							if _, ok := src[h]; ok { delete(src, h) } else {
								fr.Extra++
								if len(fr.SampleExtra) < 5 { fr.SampleExtra = append(fr.SampleExtra, key) }
							}
							if _, ok := redir[key]; ok { fr.RedirectSourceRoutes++ }
							if _, ok := del[key]; ok { fr.StaleDeletedRoutes++ }
						}
					}
					if err != nil { break }
				}
				gz.Close(); f.Close()
			}
		}
		fr.Missing = int64(len(src))
		for h := range src {
			if len(fr.SampleMissing) < 5 { fr.SampleMissing = append(fr.SampleMissing, fmt.Sprintf("hash:%x", h)) }
			if len(fr.SampleMissing) >= 5 { break }
		}
		fr.OK = fr.Missing == 0 && fr.Extra == 0 && fr.WrongPartition == 0 && fr.RouteDuplicates == 0 && fr.RedirectSourceRoutes == 0 && fr.StaleDeletedRoutes == 0
		if !fr.OK { allOK = false }
		rep["family_"+outFam] = fr
		fmt.Fprintf(os.Stderr, "[sourcecheck] %s source=%d routes=%d missing=%d extra=%d wrong_part=%d dup=%d redir_routes=%d deleted_routes=%d\n", outFam, fr.SourceUnique, fr.RouteUnique, fr.Missing, fr.Extra, fr.WrongPartition, fr.RouteDuplicates, fr.RedirectSourceRoutes, fr.StaleDeletedRoutes)
	}
	rep["ok"] = allOK
	rep["seconds"] = round3(time.Since(t0).Seconds())
	b, _ := json.MarshalIndent(rep, "", "  ")
	if *out != "" { if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil { return err } }
	fmt.Println(string(b))
	if !allOK { return fmt.Errorf("source identity verification failed") }
	return nil
}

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
	"strings"
	"time"
)

type sampleLinkFile struct {
	PartitionK int `json:"partition_k"`
	Links []struct{ Src string `json:"src"`; URL string `json:"url"` } `json:"links"`
}

func loadRedirectMap(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil { return nil, err }
	defer f.Close()
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil { return nil, err }
	defer gz.Close()
	r := bufio.NewReaderSize(gz, 1<<20)
	for {
		line, err := r.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if line != "" {
			parts := strings.SplitN(line, "\t", 2)
			if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
				out[parts[0]] = parts[1]
			}
		}
		if err != nil { break }
	}
	return out, nil
}

func runLinkCheck(args []string) error {
	fs := flag.NewFlagSet("linkcheck", flag.ContinueOnError)
	routesDir := fs.String("routes", "", "root containing p0..pN route trees")
	linksDir := fs.String("links-dir", "", "directory containing sampled context link JSON files")
	redirectsPath := fs.String("redirects", "", "optional redirects.tsv.gz map for resolving redirect-mediated links")
	partN := fs.Int("partitions", 5, "partitions")
	out := fs.String("out", "", "JSON report path")
	if err := fs.Parse(args); err != nil { return err }
	t0 := time.Now()
	redirects := map[string]string{}
	if *redirectsPath != "" {
		var err error
		redirects, err = loadRedirectMap(*redirectsPath)
		if err != nil { return fmt.Errorf("redirects: %w", err) }
	}
	routeSet := map[hash128]struct{}{}
	projFor := map[string]string{"works": "works-and-authors", "authors": "works-and-authors", "books": "editions"}
	for k := 0; k < *partN; k++ {
		for _, fam := range []string{"works", "authors", "books"} {
			dir := filepath.Join(*routesDir, fmt.Sprintf("p%d", k), projFor[fam], "generated", "routes", fam)
			files, _ := filepath.Glob(filepath.Join(dir, "b*.tsv.gz")); sort.Strings(files)
			for _, fp := range files {
				f, err := os.Open(fp); if err != nil { return err }
				gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20)); if err != nil { f.Close(); return err }
				r := bufio.NewReaderSize(gz, 1<<20)
				for {
					line, err := r.ReadBytes('\n')
					if i := bytes.IndexByte(line, '\t'); i > 0 {
						id := string(trimLineEnd(line)[:i])
						routeSet[hashOf(fam+"/"+id)] = struct{}{}
					}
					if err != nil { break }
				}
				gz.Close(); f.Close()
			}
		}
	}
	resolveRedirect := func(u string) (string, bool) {
		seen := map[string]bool{}
		cur := u
		for steps := 0; steps < 64; steps++ {
			if seen[cur] { return "", false }
			seen[cur] = true
			next, ok := redirects[cur]
			if !ok { return "", false }
			cur = next
			parts := strings.Split(strings.TrimPrefix(cur, "/"), "/")
			if len(parts) >= 2 && (parts[0] == "works" || parts[0] == "authors" || parts[0] == "books") {
				if _, ok := routeSet[hashOf(parts[0]+"/"+parts[1])]; ok {
					return cur, true
				}
			}
		}
		return "", false
	}
	files, _ := filepath.Glob(filepath.Join(*linksDir, "*.json"))
	sort.Strings(files)
	total := 0; unique := map[string]struct{}{}; broken := 0; badFormat := 0; brokenSample := []string{}
	canonicalLinks := 0; redirectResolved := 0; redirectBroken := 0; redirectSample := []string{}
	for _, fp := range files {
		b, err := os.ReadFile(fp); if err != nil { return err }
		var lf sampleLinkFile
		if err := json.Unmarshal(b, &lf); err != nil { return fmt.Errorf("%s: %w", fp, err) }
		for _, l := range lf.Links {
			total++
			u := l.URL
			if _, ok := unique[l.Src+"|"+u]; ok { continue }
			unique[l.Src+"|"+u] = struct{}{}
			parts := strings.Split(strings.TrimPrefix(u, "/"), "/")
			if len(parts) < 2 || (parts[0] != "works" && parts[0] != "authors" && parts[0] != "books") { badFormat++; continue }
			if _, ok := routeSet[hashOf(parts[0]+"/"+parts[1])]; ok {
				canonicalLinks++
				continue
			}
			if target, ok := resolveRedirect(u); ok && len(redirects) > 0 {
				redirectResolved++
				if len(redirectSample) < 20 { redirectSample = append(redirectSample, l.Src+" -> "+u+" -> "+target) }
				continue
			}
			if len(redirects) > 0 && redirects[u] != "" {
				redirectBroken++
			}
			broken++
			if len(brokenSample) < 20 { brokenSample = append(brokenSample, l.Src+" -> "+u) }
		}
	}
	ok := total > 0 && broken == 0 && badFormat == 0
	rep := map[string]any{"ok": ok, "route_ids": len(routeSet), "link_files": len(files), "link_observations": total, "unique_source_target_pairs": len(unique),
		"canonical_links": canonicalLinks, "redirect_links_resolved": redirectResolved, "redirect_links_broken": redirectBroken,
		"redirect_map_entries": len(redirects), "sample_redirect_links": redirectSample,
		"broken": broken, "bad_format": badFormat, "sample_broken": brokenSample, "seconds": round3(time.Since(t0).Seconds())}
	b, _ := json.MarshalIndent(rep, "", "  ")
	if *out != "" { if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil { return err } }
	fmt.Println(string(b))
	if !ok { return fmt.Errorf("linkcheck failed") }
	return nil
}

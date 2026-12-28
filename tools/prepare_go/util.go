package main

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const (
	SnapshotDate = "2026-11-30"
	FamilyWorks  = "works"
	FamilyEds    = "editions"
	FamilyAuth   = "authors"
)

type lineRecord struct {
	key  string
	line []byte
}

func familyOfKey(key string) string {
	switch {
	case strings.HasPrefix(key, "/works/"):
		return FamilyWorks
	case strings.HasPrefix(key, "/books/"):
		return FamilyEds
	case strings.HasPrefix(key, "/authors/"):
		return FamilyAuth
	}
	return "other"
}

func idOfKey(key string) string {
	if i := strings.LastIndex(key, "/"); i >= 0 {
		return key[i+1:]
	}
	return key
}

// contextShard is the 3-character shard used for context directories. It must
// match the expression used in templates: id.substr(id.length() - 4, 3).
func contextShard(id string) string {
	if len(id) >= 4 {
		s := id[len(id)-4 : len(id)-1]
		if s == "" || strings.ContainsAny(s, "/\x00") {
			return "000"
		}
		return s
	}
	for len(id) < 4 {
		id = "0" + id
	}
	return id[len(id)-4 : len(id)-1]
}

func hashBucket(s string, n int) int {
	h := fnv.New64a()
	h.Write([]byte(s))
	return int(h.Sum64() % uint64(n))
}

func hashUniform(s string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(s))
	x := h.Sum64()
	// splitmix64 finalizer for uniform distribution
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

func openGzip(path string) (*os.File, *gzip.Reader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, gz, nil
}

// iterTSV streams a gzipped Open Library dump and calls fn with the key and
// JSON payload of each line. It preserves file order for deterministic output.
func iterTSV(path string, fn func(key string, payload []byte, lineNo int64) error) (int64, error) {
	f, gz, err := openGzip(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	defer gz.Close()
	r := bufio.NewReaderSize(gz, 1<<20)
	var lineNo int64
	var acc []byte
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			lineNo++
			acc = append(acc[:0], line...)
			acc = trimLineEnd(acc)
			if len(acc) > 0 {
				// TSV: type, key, revision, last_modified, JSON
				t1 := strings.IndexByte(string(acc), '\t')
				if t1 > 0 {
					rest := acc[t1+1:]
					t2 := strings.IndexByte(string(rest), '\t')
					if t2 > 0 {
						key := string(rest[:t2])
						rest = rest[t2+1:]
						t3 := strings.IndexByte(string(rest), '\t')
						if t3 > 0 {
							rest = rest[t3+1:]
							t4 := strings.IndexByte(string(rest), '\t')
							if t4 >= 0 {
								payload := rest[t4+1:]
								if e := fn(key, payload, lineNo); e != nil {
									return lineNo, e
								}
							}
						}
					}
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return lineNo, err
		}
	}
	return lineNo, nil
}

func trimLineEnd(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}

func asString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case []any:
		parts := make([]string, 0, len(x))
		for _, it := range x {
			if s := asString(it); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	case map[string]any:
		b, _ := json.Marshal(x)
		return string(b)
	default:
		return fmt.Sprint(x)
	}
}

func cleanText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.TrimSpace(s)
}

func valString(v any) string { return cleanText(asString(v)) }

func emptyToNil(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func marshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

func workerCount(n int) int {
	if n <= 0 {
		n = runtime.NumCPU()
	}
	if n < 1 {
		n = 1
	}
	if n > 64 {
		n = 64
	}
	return n
}

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeRedirectTargetAndChain(t *testing.T) {
	cases := map[string]string{
		" /authors/OL1A ": "/authors/OL1A",
		"\t/authors/OL1A": "/authors/OL1A",
		"authors/OL1A":    "/authors/OL1A",
		"":                "",
	}
	for in, want := range cases {
		if got := normalizeRedirectTarget(in); got != want {
			t.Fatalf("normalizeRedirectTarget(%q)=%q want %q", in, got, want)
		}
	}
	raw := map[string]string{
		"/authors/OL1A": " /authors/OL2A ",
		"/authors/OL2A": "\t/authors/OL3A",
	}
	got, ok := resolveChainMap(raw, "/authors/OL1A")
	if !ok || got != "/authors/OL3A" {
		t.Fatalf("resolveChainMap = %q, %v; want /authors/OL3A true", got, ok)
	}
}

func TestRouteBucketForMissingWorkUsesPrimaryPlaceholderLabel(t *testing.T) {
	st := &applyState{o: &prepOpts{Mode: "agent"}}
	missing := "OL999999999W"
	linked := "OL888888888W"
	ctx := map[string]any{"sec": []any{
		map[string]any{"h": "Works", "r": []any{
			map[string]any{"l": missing, "v": "Work record " + missing},
			map[string]any{"l": linked, "v": "Real Work", "u": "/works/" + linked},
		}},
	}}
	got := st.routeBucketForCtx(FamilyEds, "OL1M", ctx)
	want := hashBucket("/works/"+missing, NBuckets)
	if got != want {
		t.Fatalf("bucket=%d want %d (primary missing work label, not later linked work)", got, want)
	}
}

func TestRewriteWorkRefsBucketPlaceholderAndDedupe(t *testing.T) {
	m := &monthlyState{
		workTitles:    map[string]string{"OL300000W": "New Title", "OL500000W": "", "OL600000W": "Work record OL6W"},
		redirectFinal: map[string]string{},
	}
	oldW, newW := "OL100000W", "OL200000W"
	m.redirectFinal["/works/"+oldW] = "/works/" + newW
	m.workTitles[newW] = "Redirected Title"
	ctx := map[string]any{"sec": []any{
		map[string]any{"h": "Works", "r": []any{
			map[string]any{"l": oldW, "v": "Old Title", "u": "/works/" + oldW},
			map[string]any{"l": newW, "v": "Recorded duplicate", "u": "/works/" + newW},
		}},
	}}
	changed, bucket := rewriteWorkRefsInEditionCtx("agent", ctx, map[string]string{oldW: newW}, m, "OL1M")
	if !changed {
		t.Fatal("expected change")
	}
	if bucket != hashBucket("/works/"+newW, NBuckets) {
		t.Fatalf("bucket=%d want %d", bucket, hashBucket("/works/"+newW, NBuckets))
	}
	rows := mapSlice(sectionByName(ctx, "Works")["r"])
	if len(rows) != 1 || textOf(rows[0]["l"]) != newW || textOf(rows[0]["v"]) != "Redirected Title" || textOf(rows[0]["u"]) != "/works/"+newW {
		t.Fatalf("unexpected rewritten works rows: %#v", rows)
	}
	// A primary work redirected to a missing work keeps its label for routing
	// and loses the href.
	m2 := &monthlyState{workTitles: map[string]string{}, redirectFinal: map[string]string{"/works/OL100000W": "/works/OL900000W"}}
	ctx2 := map[string]any{"sec": []any{map[string]any{"h": "Works", "r": []any{map[string]any{"l": "OL100000W", "v": "Old", "u": "/works/OL100000W"}}}}}
	_, b2 := rewriteWorkRefsInEditionCtx("agent", ctx2, map[string]string{"OL100000W": "OL900000W"}, m2, "OL2M")
	if b2 != hashBucket("/works/OL900000W", NBuckets) {
		t.Fatalf("missing redirected primary bucket=%d", b2)
	}
	r2 := mapSlice(sectionByName(ctx2, "Works")["r"])[0]
	if textOf(r2["l"]) != "OL900000W" || textOf(r2["v"]) != "Work record OL900000W" || textOf(r2["u"]) != "" {
		t.Fatalf("unexpected missing-work row: %#v", r2)
	}
}

func TestRewriteAuthorRefsAndSearchProjectionPlaceholders(t *testing.T) {
	m := &monthlyState{
		authorNames:   map[string]string{"OL2A": "Target Author"},
		workTitles:    map[string]string{"OL300000W": "Actual title", "OL400000W": "Work record OL400000W", "OL500000W": ""},
		redirectFinal: map[string]string{"/authors/OL1A": "/authors/OL2A"},
	}
	m.redirectFinal = map[string]string{"/authors/OL1A": "/authors/OL2A"}
	ctx := map[string]any{
		"au": []any{
			map[string]any{"i": "OL1A", "n": "Old", "u": "/authors/OL1A"},
			map[string]any{"i": "OL2A", "n": "Target Author", "u": "/authors/OL2A"},
		},
		"sec": []any{map[string]any{"h": "Works", "r": []any{
			map[string]any{"l": "OL300000W", "v": "Actual title", "u": "/works/OL300000W"},
			map[string]any{"l": "OL400000W", "v": "Work record OL400000W", "u": "/works/OL400000W"},
			map[string]any{"l": "OL500000W", "v": "Work record OL500000W", "u": "/works/OL500000W"},
			map[string]any{"l": "OL600000W", "v": "Work record OL600000W"},
		}}},
	}
	if !rewriteAuthorRefsInCtx("agent", ctx, map[string]string{"OL1A": "OL2A"}, m) {
		t.Fatal("expected author change")
	}
	au := mapSlice(ctx["au"])
	if len(au) != 1 || textOf(au[0]["i"]) != "OL2A" || textOf(au[0]["n"]) != "Target Author" {
		t.Fatalf("unexpected deduped authors: %#v", au)
	}
	titles := contextWorkTitleMapsForEdition(ctx, "agent", m)
	if len(titles) != 2 {
		t.Fatalf("placeholder filtering titles=%#v", titles)
	}
	if textOf(titles[0]["title"]) != "Actual title" || textOf(titles[1]["title"]) != "Work record OL400000W" {
		t.Fatalf("unexpected titles: %#v", titles)
	}
}

func TestIndirectSearchRowTextMatchesBuildSearchRowFields(t *testing.T) {
	st := &applyState{o: &prepOpts{Mode: "agent"}, monthly: &monthlyState{
		authorNames:        map[string]string{"OL1A": "Alice"},
		workTitles:         map[string]string{},
		editionRouteBucket: map[string]uint8{"OL2M": 7},
	}}
	base := map[string]any{
		"id": "OL2M", "family": "books", "url": "/books/OL2M", "title": "T", "subtitle": "S",
		"description": "D & <x>", "publish_date": "2026", "year": "2026",
		"authors": []any{"Old Author"}, "subjects": []any{"Sub1", "Sub2"},
		"publishers": []any{"Pub, One"}, "identifiers": []any{"isbn_10:123"},
		"work_titles": []any{}, "text": "old",
	}
	ctx := map[string]any{
		"au":  []any{map[string]any{"i": "OL1A", "n": "Alice", "u": "/authors/OL1A"}},
		"sec": []any{map[string]any{"h": "Works", "r": []any{map[string]any{"l": "OL300000W", "v": "Work Title", "u": "/works/OL3W"}}}},
	}
	row := st.updateIndirectSearchRow(base, "books", "OL2M", ctx)
	want := buildSearchText("T", "S", "D & <x>", []string{"Sub1", "Sub2"}, []string{"Alice"}, []string{"Pub, One"}, []string{"Work Title"}, []string{"isbn_10:123"})
	if got := rowString(row, "text"); got != want {
		t.Fatalf("text mismatch\n got=%q\nwant=%q", got, want)
	}
	if got := rowStrings(row["authors"]); len(got) != 1 || got[0] != "Alice" {
		t.Fatalf("authors=%v", got)
	}
	if got := rowStrings(row["work_titles"]); len(got) != 1 || got[0] != "Work Title" {
		t.Fatalf("work_titles=%v", got)
	}
	if row["route_bucket"] == nil {
		t.Fatal("route bucket missing")
	}
	if strings.TrimSpace(row["text"].(string)) == "" {
		t.Fatal("empty text")
	}
}

func TestSyncMonthlyEditionDepsTracksNewAndDeletedEdition(t *testing.T) {
	m := &monthlyState{
		K: 1, N: 2,
		workToEditions: map[string][]string{"W1": {"E1"}},
		editionToWorks: map[string][]string{"E1": {"W1"}},
		workTitles:     map[string]string{"W1": "W"},
	}
	st := &applyState{o: &prepOpts{Mode: "agent"}, monthly: m}
	oldCtx := map[string]any{"sec": []any{map[string]any{"h": "Works", "r": []any{map[string]any{"l": "W1", "v": "W", "u": "/works/W1"}}}}}
	// Stub isPart via partitionHashKey so both editions are in this partition.
	m.K = int(partitionHashKey("books/E1") % 2)
	m.N = 2
	// Force E2 into same partition for this test by using a K/N that accepts it.
	m.N = 1
	m.K = 0
	raw := map[string]any{"works": []any{map[string]any{"key": "/works/W2"}}}
	st.syncMonthlyEditionDeps(event{Family: FamilyEds, ID: "E1", Key: "/books/E1", Op: "update"}, oldCtx, true, raw)
	if contains(m.workToEditions["W1"], "E1") {
		t.Fatal("E1 not removed from W1")
	}
	if !contains(m.workToEditions["W2"], "E1") {
		t.Fatal("E1 not added to W2")
	}
	oldCtx2 := map[string]any{"sec": []any{map[string]any{"h": "Works", "r": []any{map[string]any{"l": "W2", "v": "W2", "u": "/works/W2"}}}}}
	st.syncMonthlyEditionDeps(event{Family: FamilyEds, ID: "E1", Key: "/books/E1", Op: "delete"}, oldCtx2, true, nil)
	if contains(m.workToEditions["W2"], "E1") {
		t.Fatal("deleted E1 still under W2")
	}
}

func TestUpdateWorkTitleRespectsEditionWorkBucket(t *testing.T) {
	var w1, w2 string
	for n := 1000; n < 2000 && (w1 == "" || w2 == ""); n++ {
		w := fmt.Sprintf("OL%dW", n)
		if w1 == "" {
			w1 = w
		} else if w2 == "" && hashBucket("/works/"+w, NBuckets) != hashBucket("/works/"+w1, NBuckets) {
			w2 = w
		}
	}
	root := t.TempDir()
	o := &prepOpts{Root: root, Mode: "agent"}
	st := &applyState{o: o, monthly: &monthlyState{
		workTitles:    map[string]string{w1: "Primary", w2: "Secondary"},
		redirectFinal: map[string]string{},
	}, targets: map[string]map[string]bool{}, searchRows: map[string]map[string]any{}, searchDeletes: map[string]bool{}, deleteBuckets: map[string]int{}}
	eid := "OL1742713M"
	ctx := map[string]any{"sec": []any{map[string]any{"h": "Works", "r": []any{
		map[string]any{"l": w1, "v": "Primary", "u": "/works/" + w1},
		map[string]any{"l": w2, "v": "Secondary", "u": "/works/" + w2},
	}}}}
	p := st.ctxPath(FamilyEds, "/books/"+eid)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(ctx)
	if err := os.WriteFile(p, b, 0644); err != nil {
		t.Fatal(err)
	}
	st.updateWorkTitleInEditionsByIDs("/works/"+w2, "Secondary changed", []string{eid})
	got, ok := st.loadCtx(FamilyEds, "/books/"+eid)
	if !ok {
		t.Fatal("context missing")
	}
	rows := mapSlice(sectionByName(got, "Works")["r"])
	if len(rows) != 2 {
		t.Fatalf("rows=%v", rows)
	}
	if textOf(rows[0]["v"]) != "Primary" || textOf(rows[0]["u"]) != "/works/"+w1 {
		t.Fatalf("primary changed unexpectedly: %v", rows[0])
	}
	if textOf(rows[1]["l"]) != w2 || textOf(rows[1]["v"]) != "Work record "+w2 || textOf(rows[1]["u"]) != "" {
		t.Fatalf("cross-bucket work must remain placeholder: %v", rows[1])
	}
}

func TestIndirectSearchRowPreservesRawWhitespaceAndCapsEditionTitles(t *testing.T) {
	st := &applyState{o: &prepOpts{Mode: "agent"}, monthly: &monthlyState{
		authorNames:        map[string]string{},
		workTitles:         map[string]string{},
		editionRouteBucket: map[string]uint8{},
	}}
	rows := make([]any, 0, 51)
	for i := 0; i < 51; i++ {
		rows = append(rows, map[string]any{"u": fmt.Sprintf("/books/OL%dM", i), "v": fmt.Sprintf("Edition %d", i)})
	}
	ctx := map[string]any{"au": []any{map[string]any{"i": "OL1A", "n": "A", "u": "/authors/OL1A"}}, "sec": []any{map[string]any{"h": "Editions", "r": rows}}}
	base := map[string]any{
		"id": "OL1W", "family": "works", "url": "/works/OL1W", "title": "T", "subtitle": "S",
		"description": "Ends with newline\n\n", "authors": []any{"A"}, "subjects": []any{"Sub"},
		"publishers": []any{"Pub"}, "identifiers": []any{"id:1"}, "work_titles": []any{}, "text": "old",
	}
	out := st.updateIndirectSearchRow(base, "works", "OL1W", ctx)
	wt := rowStrings(out["work_titles"])
	if len(wt) != 50 {
		t.Fatalf("work_titles len=%d want 50", len(wt))
	}
	want := buildSearchText("T", "S", "Ends with newline\n\n", []string{"Sub"}, []string{"A"}, []string{"Pub"}, wt, []string{"id:1"})
	if got := rawRowString(out, "text"); got != want {
		t.Fatalf("text mismatch\n got=%q\nwant=%q", got, want)
	}
	if !strings.Contains(rawRowString(out, "text"), "newline\n\n Sub") {
		t.Fatalf("raw newline whitespace lost: %q", rawRowString(out, "text"))
	}
}

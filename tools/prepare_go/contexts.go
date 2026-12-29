package main

import (
	"encoding/json"
	"sort"
	"strings"
)

type WorkEntry struct {
	Key      string
	ID       string
	Title    string
	Subtitle string
	Year     string
	Authors  []map[string]any
	Raw      map[string]any
}

type EditionEntry struct {
	Key    string
	ID     string
	Title  string
	Works  []string
	Raw    map[string]any
	Primary string
}

func authorRefsNormalized(r map[string]any, authorNames map[string]string) []map[string]any {
	refs := extractAuthors(r)
	out := make([]map[string]any, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		canon, _, ok := resolveRedirect(ref, 64)
		if !ok {
			canon = ref
		}
		if seen[canon] {
			continue
		}
		seen[canon] = true
		id := idOfKey(canon)
		name := authorNames[canon]
		m := map[string]any{"id": id, "key": canon, "name": name, "url": ""}
		if name != "" {
			m["url"] = "/authors/" + id
		} else {
			m["missing"] = true
			m["name"] = "Unknown author (" + id + ")"
		}
		out = append(out, m)
	}
	return out
}

func workRefsNormalized(r map[string]any, workLookup map[string]*WorkEntry) []map[string]any {
	refs := extractWorks(r)
	out := make([]map[string]any, 0, len(refs))
	seen := map[string]bool{}
	for _, ref := range refs {
		canon, _, ok := resolveRedirect(ref, 64)
		if !ok {
			canon = ref
		}
		if seen[canon] {
			continue
		}
		seen[canon] = true
		id := idOfKey(canon)
		title := ""
		url := ""
		if we, ok := workLookup[canon]; ok && we != nil {
			title = we.Title
			url = "/works/" + id
		}
		out = append(out, map[string]any{"id": id, "key": canon, "url": url, "title": title})
	}
	return out
}

func buildEditionSummary(e *EditionEntry) map[string]any {
	r := e.Raw
	return map[string]any{
		"id":               e.ID,
		"key":              e.Key,
		"url":              "/books/" + e.ID,
		"title":            firstString(r, "title"),
		"subtitle":         firstString(r, "subtitle"),
		"publish_date":     firstString(r, "publish_date"),
		"publishers":       stringList(r, "publishers"),
		"publish_places":   stringList(r, "publish_places"),
		"pagination":       firstString(r, "pagination"),
		"number_of_pages":  firstString(r, "number_of_pages"),
		"physical_format":  firstString(r, "physical_format"),
		"isbn_10":          stringList(r, "isbn_10"),
		"isbn_13":          stringList(r, "isbn_13"),
		"languages":        normalizeLanguages(r["languages"]),
	}
}

func identifierRows(ids map[string][]string) []map[string]any {
	ks := make([]string, 0, len(ids))
	for k := range ids {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	rows := make([]map[string]any, 0, len(ks))
	for _, k := range ks {
		rows = append(rows, map[string]any{"label": strings.ReplaceAll(k, "_", " "), "values": ids[k]})
	}
	return rows
}

func extraRows(extra map[string][]string) []map[string]any {
	if len(extra) == 0 {
		return nil
	}
	ks := make([]string, 0, len(extra))
	for k := range extra {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	rows := make([]map[string]any, 0, len(ks))
	for _, k := range ks {
		rows = append(rows, map[string]any{"label": strings.ReplaceAll(k, "_", " "), "values": extra[k]})
	}
	return rows
}

func buildWorkFaithful(w *WorkEntry, eds []map[string]any, authorNames map[string]string) map[string]any {
	r := w.Raw
	desc := firstString(r, "description", "notes")
	ids := normalizeIdentifiers(r["identifiers"])
	lc := stringList(r, "lc_classifications")
	if len(lc) > 0 {
		ids["lc_classifications"] = lc
	}
	dewey := stringList(r, "dewey_number", "dewey_decimal_class")
	if len(dewey) > 0 {
		ids["dewey"] = dewey
	}
	ctx := map[string]any{
		"kind":             "work",
		"id":               w.ID,
		"key":              w.Key,
		"url":              "/works/" + w.ID,
		"title":            firstString(r, "title"),
		"subtitle":         firstString(r, "subtitle"),
		"authors":          authorRefsNormalized(r, authorNames),
		"first_publish_date": firstString(r, "first_publish_date"),
		"description":      desc,
		"subjects":         stringList(r, "subjects"),
		"subject_places":   stringList(r, "subject_places", "subject_place"),
		"subject_people":   stringList(r, "subject_people"),
		"subject_times":    stringList(r, "subject_times", "subject_time"),
		"genres":           stringList(r, "genres"),
		"content_formats":  stringList(r, "content_formats"),
		"literary_forms":   stringList(r, "literary_forms"),
		"covers":           normalizeCovers(r["covers"]),
		"identifiers":      ids,
		"identifier_rows":  identifierRows(ids),
		"links":            normalizeLinks(r["links"]),
		"first_sentence":   firstString(r, "first_sentence"),
		"excerpts":         normalizeExcerpts(r["excerpts"]),
		"table_of_contents": normalizeTOC(r["table_of_contents"]),
		"editions":         eds,
		"edition_count":    len(eds),
		"extra":            normalizeExtra(r, worksKnown),
		"extra_rows":       extraRows(normalizeExtra(r, worksKnown)),
		"revision":         firstString(r, "revision"),
		"latest_revision":  firstString(r, "latest_revision"),
		"last_modified":    normalizeDateValue(r["last_modified"]),
		"created":          normalizeDateValue(r["created"]),
		"upstream":         "https://openlibrary.org" + w.Key,
	}
	return ctx
}

func row(label, value, href, meta string) map[string]any {
	m := map[string]any{"v": value}
	if label != "" {
		m["l"] = label
	}
	if href != "" {
		m["u"] = href
	}
	if meta != "" {
		m["m"] = meta
	}
	return m
}

func buildWorkAgent(w *WorkEntry, eds []map[string]any, authorNames map[string]string) map[string]any {
	r := w.Raw
	authors := authorRefsNormalized(r, authorNames)
	au := make([]map[string]any, 0, len(authors))
	for _, a := range authors {
		m := map[string]any{"i": a["id"], "n": a["name"]}
		if u, _ := a["url"].(string); u != "" {
			m["u"] = u
		}
		au = append(au, m)
	}
	var secs []map[string]any
	addSec := func(h string, rows []map[string]any) {
		if len(rows) > 0 {
			secs = append(secs, map[string]any{"h": h, "r": rows})
		}
	}
	var overview []map[string]any
	if fp := firstString(r, "first_publish_date"); fp != "" {
		overview = append(overview, row("First published", fp, "", ""))
	}
	if d := firstString(r, "description"); d != "" {
		overview = append(overview, row("Description", d, "", ""))
	}
	overview = append(overview, row("Editions", itoa(len(eds)), "", ""))
	addSec("Overview", overview)
	var subj []map[string]any
	for _, s := range stringList(r, "subjects") {
		subj = append(subj, row("Subject", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "subject_places", "subject_place") {
		subj = append(subj, row("Place", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "subject_people") {
		subj = append(subj, row("Person", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "subject_times", "subject_time") {
		subj = append(subj, row("Period", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "genres") {
		subj = append(subj, row("Genre", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "content_formats") {
		subj = append(subj, row("Format", s, "", ""))
	}
	for _, s := range stringList(r, "literary_forms") {
		subj = append(subj, row("Literary form", s, "", ""))
	}
	addSec("Subjects and classifications", subj)
	var edRows []map[string]any
	for _, e := range eds {
		metaParts := []string{}
		if s := textOf(e["publish_date"]); s != "" {
			metaParts = append(metaParts, s)
		}
		if pubs, ok := e["publishers"].([]string); ok && len(pubs) > 0 {
			metaParts = append(metaParts, strings.Join(pubs, ", "))
		}
		if s := textOf(e["pagination"]); s != "" {
			metaParts = append(metaParts, s)
		}
		edRows = append(edRows, row(textOf(e["id"]), textOf(e["title"]), textOf(e["url"]), strings.Join(metaParts, " · ")))
	}
	addSec("Editions", edRows)
	ids := normalizeIdentifiers(r["identifiers"])
	if lc := stringList(r, "lc_classifications"); len(lc) > 0 {
		ids["lc_classifications"] = lc
	}
	if dewey := stringList(r, "dewey_number", "dewey_decimal_class"); len(dewey) > 0 {
		ids["dewey"] = dewey
	}
	if len(ids) > 0 {
		var rows []map[string]any
		for _, ir := range identifierRows(ids) {
			rows = append(rows, row(textOf(ir["label"]), strings.Join(toStrings(ir["values"]), ", "), "", ""))
		}
		addSec("Identifiers", rows)
	}
	if cov := normalizeCovers(r["covers"]); len(cov) > 0 {
		addSec("Covers", []map[string]any{row("Cover identifiers", strings.Join(cov, ", "), "", "Metadata only; cover images are not reproduced")})
	}
	if fs := firstString(r, "first_sentence"); fs != "" {
		addSec("First sentence", []map[string]any{row("", fs, "", "")})
	}
	if en := normalizeExcerpts(r["excerpts"]); len(en) > 0 {
		var rows []map[string]any
		for _, s := range en {
			rows = append(rows, row("", s, "", ""))
		}
		addSec("Excerpts", rows)
	}
	if toc := normalizeTOC(r["table_of_contents"]); len(toc) > 0 {
		var rows []map[string]any
		for _, s := range toc {
			rows = append(rows, row("", s, "", ""))
		}
		addSec("Table of contents", rows)
	}
	if ln := normalizeLinks(r["links"]); len(ln) > 0 {
		var rows []map[string]any
		for _, l := range ln {
			rows = append(rows, row(l["title"], l["url"], l["url"], ""))
		}
		addSec("Links", rows)
	}
	var extra map[string][]string
	extra = normalizeExtra(r, worksKnown)
	if len(extra) > 0 {
		var rows []map[string]any
		for _, er := range extraRows(extra) {
			rows = append(rows, row(textOf(er["label"]), strings.Join(toStrings(er["values"]), "; "), "", ""))
		}
		addSec("Additional metadata", rows)
	}
	var prov []map[string]any
	prov = append(prov, row("Open Library record", w.Key, "https://openlibrary.org"+w.Key, ""))
	if rev := firstString(r, "revision"); rev != "" {
		prov = append(prov, row("Revision", rev, "", ""))
	}
	if lm := normalizeDateValue(r["last_modified"]); lm != "" {
		prov = append(prov, row("Last modified", lm, "", ""))
	}
	addSec("Provenance", prov)
	title := firstString(r, "title")
	return map[string]any{
		"k": "work", "i": w.ID, "u": "/works/" + w.ID, "url": "/works/" + w.ID, "title": title, "crumb": "Works", "crumbURL": "/works",
		"t": title, "st": firstString(r, "subtitle"),
		"au": au, "sec": secs,
	}
}

func toStrings(v any) []string {
	switch x := v.(type) {
	case []string:
		return x
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			out = append(out, textOf(it))
		}
		return out
	case string:
		return []string{x}
	}
	return nil
}

func itoa(n int) string { return strings.TrimSpace(strings.Join([]string{strconvItoa(n)}, "")) }

func strconvItoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func buildEditionFaithful(e *EditionEntry, workLookup map[string]*WorkEntry, authorNames map[string]string) map[string]any {
	r := e.Raw
	works := workRefsNormalized(r, workLookup)
	ids := normalizeIdentifiers(r["identifiers"])
	groups := [][2]any{
		{"isbn_10", stringList(r, "isbn_10")}, {"isbn_13", stringList(r, "isbn_13")},
		{"lccn", stringList(r, "lccn")}, {"oclc_numbers", stringList(r, "oclc_numbers", "oclc_number")},
		{"dewey_decimal_class", stringList(r, "dewey_decimal_class")},
		{"lc_classifications", stringList(r, "lc_classifications")},
	}
	for _, g := range groups {
		if vals, ok := g[1].([]string); ok && len(vals) > 0 {
			ids[textOf(g[0])] = vals
		}
	}
	var workTitles []string
	for _, w := range works {
		if t := textOf(w["title"]); t != "" {
			workTitles = append(workTitles, t)
		}
	}
	ctx := map[string]any{
		"kind":              "edition",
		"id":                e.ID,
		"key":               e.Key,
		"url":               "/books/" + e.ID,
		"title":             firstString(r, "title"),
		"subtitle":          firstString(r, "subtitle"),
		"full_title":        firstString(r, "full_title"),
		"title_prefix":      firstString(r, "title_prefix"),
		"edition_name":      firstString(r, "edition_name"),
		"by_statement":      firstString(r, "by_statement"),
		"authors":           authorRefsNormalized(r, authorNames),
		"works":             works,
		"work_titles":       stringList(r, "work_title", "work_titles"),
		"publishers":        stringList(r, "publishers"),
		"publish_places":    stringList(r, "publish_places"),
		"publish_date":      firstString(r, "publish_date"),
		"publish_year":      firstString(r, "publish_year"),
		"publish_country":   firstString(r, "publish_country"),
		"pagination":        firstString(r, "pagination"),
		"number_of_pages":   firstString(r, "number_of_pages"),
		"physical_format":   firstString(r, "physical_format"),
		"series":            stringList(r, "series"),
		"languages":         normalizeLanguages(r["languages"]),
		"contributions":     normalizeContributionList(r["contributions"]),
		"contributors":      normalizeContributionList(r["contributors"]),
		"subjects":          stringList(r, "subjects"),
		"subject_places":    stringList(r, "subject_places", "subject_place"),
		"subject_people":    stringList(r, "subject_people"),
		"subject_times":     stringList(r, "subject_times", "subject_time"),
		"genres":            stringList(r, "genres"),
		"description":       firstString(r, "description"),
		"notes":             firstString(r, "notes"),
		"table_of_contents": normalizeTOC(r["table_of_contents"]),
		"first_sentence":    firstString(r, "first_sentence"),
		"other_titles":      stringList(r, "other_titles"),
		"identifiers":       ids,
		"identifier_rows":   identifierRows(ids),
		"links":             normalizeLinks(r["links"]),
		"uris":              stringList(r, "uris"),
		"uri_descriptions":  stringList(r, "uri_descriptions"),
		"purchase_url":      stringList(r, "purchase_url"),
		"source_records":    stringList(r, "source_records"),
		"covers":            normalizeCovers(r["covers"]),
		"ocaid":             firstString(r, "ocaid"),
		"ia_box_id":         stringList(r, "ia_box_id"),
		"ia_loaded_id":      stringList(r, "ia_loaded_id"),
		"copyright_date":    firstString(r, "copyright_date"),
		"weight":            firstString(r, "weight"),
		"physical_dimensions": firstString(r, "physical_dimensions"),
		"translation_of":    firstString(r, "translation_of"),
		"translated_from":   stringList(r, "translated_from"),
		"lexile":            firstString(r, "lexile"),
		"word_count":        firstString(r, "word_count"),
		"local_id":          stringList(r, "local_id"),
		"extra":             normalizeExtra(r, editionsKnown),
		"extra_rows":        extraRows(normalizeExtra(r, editionsKnown)),
		"revision":          firstString(r, "revision"),
		"latest_revision":   firstString(r, "latest_revision"),
		"last_modified":     normalizeDateValue(r["last_modified"]),
		"created":           normalizeDateValue(r["created"]),
		"upstream":          "https://openlibrary.org" + e.Key,
	}
	_ = workTitles
	return ctx
}

func buildEditionAgent(e *EditionEntry, workLookup map[string]*WorkEntry, authorNames map[string]string) map[string]any {
	r := e.Raw
	authors := authorRefsNormalized(r, authorNames)
	au := make([]map[string]any, 0, len(authors))
	for _, a := range authors {
		m := map[string]any{"i": a["id"], "n": a["name"]}
		if u, _ := a["url"].(string); u != "" {
			m["u"] = u
		}
		au = append(au, m)
	}
	var secs []map[string]any
	addSec := func(h string, rows []map[string]any) {
		if len(rows) > 0 {
			secs = append(secs, map[string]any{"h": h, "r": rows})
		}
	}
	var overview []map[string]any
	for _, kv := range [][2]string{
		{"Full title", firstString(r, "full_title")},
		{"Title prefix", firstString(r, "title_prefix")},
		{"Edition name", firstString(r, "edition_name")},
		{"By statement", firstString(r, "by_statement")},
		{"Publish date", firstString(r, "publish_date")},
		{"Publish year", firstString(r, "publish_year")},
		{"Publisher", strings.Join(stringList(r, "publishers"), ", ")},
		{"Publish place", strings.Join(stringList(r, "publish_places"), ", ")},
		{"Publish country", firstString(r, "publish_country")},
		{"Pagination", firstString(r, "pagination")},
		{"Pages", firstString(r, "number_of_pages")},
		{"Physical format", firstString(r, "physical_format")},
		{"Series", strings.Join(stringList(r, "series"), "; ")},
		{"Languages", strings.Join(normalizeLanguages(r["languages"]), ", ")},
		{"Edition contributors", strings.Join(normalizeContributionList(r["contributions"]), "; ")},
		{"Copyright date", firstString(r, "copyright_date")},
		{"Weight", firstString(r, "weight")},
		{"Dimensions", firstString(r, "physical_dimensions")},
		{"Translation of", firstString(r, "translation_of")},
		{"Translated from", strings.Join(stringList(r, "translated_from"), ", ")},
		{"Lexile", firstString(r, "lexile")},
		{"Word count", firstString(r, "word_count")},
	} {
		if kv[1] != "" {
			overview = append(overview, row(kv[0], kv[1], "", ""))
		}
	}
	addSec("Overview", overview)
	var works []map[string]any
	for _, w := range workRefsNormalized(r, workLookup) {
		label := textOf(w["id"])
		val := textOf(w["title"])
		if val == "" {
			val = "Work record " + label
		}
		works = append(works, row(label, val, textOf(w["url"]), ""))
	}
	if wt := stringList(r, "work_title", "work_titles"); len(wt) > 0 {
		for _, s := range wt {
			works = append(works, row("Recorded work title", s, "", ""))
		}
	}
	addSec("Works", works)
	var subj []map[string]any
	for _, s := range stringList(r, "subjects") {
		subj = append(subj, row("Subject", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "subject_places", "subject_place") {
		subj = append(subj, row("Place", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "subject_people") {
		subj = append(subj, row("Person", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "subject_times", "subject_time") {
		subj = append(subj, row("Period", s, searchHref(s), ""))
	}
	for _, s := range stringList(r, "genres") {
		subj = append(subj, row("Genre", s, searchHref(s), ""))
	}
	addSec("Subjects", subj)
	ids := normalizeIdentifiers(r["identifiers"])
	for _, g := range [][2]any{
		{"isbn_10", stringList(r, "isbn_10")}, {"isbn_13", stringList(r, "isbn_13")},
		{"lccn", stringList(r, "lccn")}, {"oclc_numbers", stringList(r, "oclc_numbers", "oclc_number")},
		{"dewey_decimal_class", stringList(r, "dewey_decimal_class")},
		{"lc_classifications", stringList(r, "lc_classifications")},
	} {
		if vals, ok := g[1].([]string); ok && len(vals) > 0 {
			ids[textOf(g[0])] = vals
		}
	}
	if len(ids) > 0 {
		var rows []map[string]any
		for _, ir := range identifierRows(ids) {
			rows = append(rows, row(textOf(ir["label"]), strings.Join(toStrings(ir["values"]), ", "), "", ""))
		}
		addSec("Identifiers", rows)
	}
	if d := firstString(r, "description"); d != "" {
		addSec("Description", []map[string]any{row("", d, "", "")})
	}
	if n := firstString(r, "notes"); n != "" {
		addSec("Notes", []map[string]any{row("", n, "", "")})
	}
	if fs := firstString(r, "first_sentence"); fs != "" {
		addSec("First sentence", []map[string]any{row("", fs, "", "")})
	}
	if toc := normalizeTOC(r["table_of_contents"]); len(toc) > 0 {
		var rows []map[string]any
		for _, s := range toc {
			rows = append(rows, row("", s, "", ""))
		}
		addSec("Table of contents", rows)
	}
	if other := stringList(r, "other_titles"); len(other) > 0 {
		var rows []map[string]any
		for _, s := range other {
			rows = append(rows, row("Other title", s, "", ""))
		}
		addSec("Other titles", rows)
	}
	if cov := normalizeCovers(r["covers"]); len(cov) > 0 {
		addSec("Covers", []map[string]any{row("Cover identifiers", strings.Join(cov, ", "), "", "Metadata only; cover images are not reproduced")})
	}
	if links := normalizeLinks(r["links"]); len(links) > 0 {
		var rows []map[string]any
		for _, l := range links {
			rows = append(rows, row(l["title"], l["url"], l["url"], ""))
		}
		addSec("Links", rows)
	}
	var rel []map[string]any
	for _, b := range stringList(r, "purchase_url") {
		rel = append(rel, row("Purchase URL", b, "", ""))
	}
	for _, u := range stringList(r, "uris") {
		if su := safeExternalURL(u); su != "" {
			rel = append(rel, row("URI", su, su, ""))
		}
	}
	for _, s := range stringList(r, "source_records") {
		rel = append(rel, row("Source record", s, "", ""))
	}
	if o := firstString(r, "ocaid"); o != "" {
		rel = append(rel, row("Internet Archive identifier", o, "", "Metadata only"))
	}
	for _, s := range stringList(r, "ia_box_id") {
		rel = append(rel, row("IA box ID", s, "", ""))
	}
	for _, s := range stringList(r, "ia_loaded_id") {
		rel = append(rel, row("IA loaded ID", s, "", ""))
	}
	for _, s := range stringList(r, "local_id") {
		rel = append(rel, row("Local ID", s, "", ""))
	}
	addSec("Related identifiers", rel)
	extra := normalizeExtra(r, editionsKnown)
	if len(extra) > 0 {
		var rows []map[string]any
		for _, er := range extraRows(extra) {
			rows = append(rows, row(textOf(er["label"]), strings.Join(toStrings(er["values"]), "; "), "", ""))
		}
		addSec("Additional metadata", rows)
	}
	var prov []map[string]any
	prov = append(prov, row("Open Library record", e.Key, "https://openlibrary.org"+e.Key, ""))
	if rev := firstString(r, "revision"); rev != "" {
		prov = append(prov, row("Revision", rev, "", ""))
	}
	if lm := normalizeDateValue(r["last_modified"]); lm != "" {
		prov = append(prov, row("Last modified", lm, "", ""))
	}
	addSec("Provenance", prov)
	title := firstString(r, "title")
	return map[string]any{
		"k": "edition", "i": e.ID, "u": "/books/" + e.ID, "url": "/books/" + e.ID, "title": title, "crumb": "Editions", "crumbURL": "/books",
		"t": title, "st": firstString(r, "subtitle"),
		"au": au, "sec": secs,
	}
}

func buildAuthorFaithful(id, key string, r map[string]any, works []map[string]any) map[string]any {
	wikipedia := ""
	if v := firstString(r, "wikipedia"); v != "" {
		wikipedia = v
	}
	wikidata := ""
	if m, ok := r["remote_ids"].(map[string]any); ok {
		if s := valString(m["wikidata"]); s != "" {
			wikidata = s
		}
	}
	ids := normalizeIdentifiers(r["remote_ids"])
	if wikidata != "" {
		ids["wikidata"] = []string{wikidata}
	}
	ctx := map[string]any{
		"kind":            "author",
		"id":              id,
		"key":             key,
		"url":             "/authors/" + id,
		"name":            firstString(r, "name", "personal_name", "fuller_name"),
		"personal_name":   firstString(r, "personal_name"),
		"fuller_name":     firstString(r, "fuller_name"),
		"birth_date":      firstString(r, "birth_date"),
		"death_date":      firstString(r, "death_date"),
		"date":            firstString(r, "date"),
		"alternate_names": stringList(r, "alternate_names"),
		"bio":             firstString(r, "bio"),
		"wikipedia":       safeExternalURL(wikipedia),
		"wikidata":        wikidata,
		"remote_ids":      ids,
		"identifier_rows": identifierRows(ids),
		"links":           normalizeLinks(r["links"]),
		"photos":          normalizeCovers(r["photos"]),
		"source_records":  stringList(r, "source_records"),
		"entity_type":     firstString(r, "entity_type"),
		"title":           firstString(r, "title"),
		"numeration":      firstString(r, "numeration"),
		"role":            firstString(r, "role"),
		"comment":         firstString(r, "comment"),
		"works":           works,
		"work_count":      len(works),
		"extra":           normalizeExtra(r, authorsKnown),
		"extra_rows":      extraRows(normalizeExtra(r, authorsKnown)),
		"revision":        firstString(r, "revision"),
		"latest_revision": firstString(r, "latest_revision"),
		"last_modified":   normalizeDateValue(r["last_modified"]),
		"created":         normalizeDateValue(r["created"]),
		"upstream":        "https://openlibrary.org" + key,
	}
	return ctx
}

func buildAuthorAgent(id, key string, r map[string]any, works []map[string]any) map[string]any {
	var secs []map[string]any
	addSec := func(h string, rows []map[string]any) {
		if len(rows) > 0 {
			secs = append(secs, map[string]any{"h": h, "r": rows})
		}
	}
	var overview []map[string]any
	for _, kv := range [][2]string{
		{"Personal name", firstString(r, "personal_name")},
		{"Fuller name", firstString(r, "fuller_name")},
		{"Birth date", firstString(r, "birth_date")},
		{"Death date", firstString(r, "death_date")},
		{"Date", firstString(r, "date")},
		{"Entity type", firstString(r, "entity_type")},
		{"Title", firstString(r, "title")},
		{"Numeration", firstString(r, "numeration")},
		{"Role", firstString(r, "role")},
		{"Works", itoa(len(works))},
	} {
		if kv[1] != "" {
			overview = append(overview, row(kv[0], kv[1], "", ""))
		}
	}
	addSec("Overview", overview)
	if bio := firstString(r, "bio"); bio != "" {
		addSec("Biography", []map[string]any{row("", bio, "", "")})
	}
	if alt := stringList(r, "alternate_names"); len(alt) > 0 {
		var rows []map[string]any
		for _, s := range alt {
			rows = append(rows, row("Alternate name", s, searchHref(s), ""))
		}
		addSec("Alternate names", rows)
	}
	var worksRows []map[string]any
	for _, w := range works {
		meta := textOf(w["year"])
		worksRows = append(worksRows, row("", textOf(w["title"]), textOf(w["url"]), meta))
	}
	addSec("Works", worksRows)
	var linked []map[string]any
	if wiki := safeExternalURL(firstString(r, "wikipedia")); wiki != "" {
		linked = append(linked, row("Wikipedia", wiki, wiki, ""))
	}
	ids := normalizeIdentifiers(r["remote_ids"])
	if wd := ids["wikidata"]; len(wd) > 0 {
		if wu := "https://www.wikidata.org/wiki/" + wd[0]; safeExternalURL(wu) != "" {
			linked = append(linked, row("Wikidata", wd[0], wu, ""))
		}
	}
	for _, ir := range identifierRows(ids) {
		if textOf(ir["label"]) == "wikidata" {
			continue
		}
		linked = append(linked, row(textOf(ir["label"]), strings.Join(toStrings(ir["values"]), ", "), "", ""))
	}
	for _, l := range normalizeLinks(r["links"]) {
		linked = append(linked, row(l["title"], l["url"], l["url"], ""))
	}
	addSec("Links and identifiers", linked)
	if photos := normalizeCovers(r["photos"]); len(photos) > 0 {
		addSec("Photos", []map[string]any{row("Photo identifiers", strings.Join(photos, ", "), "", "Metadata only; images are not reproduced")})
	}
	if src := stringList(r, "source_records"); len(src) > 0 {
		var rows []map[string]any
		for _, s := range src {
			rows = append(rows, row("Source record", s, "", ""))
		}
		addSec("Source records", rows)
	}
	if c := firstString(r, "comment"); c != "" {
		addSec("Comment", []map[string]any{row("", c, "", "")})
	}
	extra := normalizeExtra(r, authorsKnown)
	if len(extra) > 0 {
		var rows []map[string]any
		for _, er := range extraRows(extra) {
			rows = append(rows, row(textOf(er["label"]), strings.Join(toStrings(er["values"]), "; "), "", ""))
		}
		addSec("Additional metadata", rows)
	}
	var prov []map[string]any
	prov = append(prov, row("Open Library record", key, "https://openlibrary.org"+key, ""))
	if rev := firstString(r, "revision"); rev != "" {
		prov = append(prov, row("Revision", rev, "", ""))
	}
	if lm := normalizeDateValue(r["last_modified"]); lm != "" {
		prov = append(prov, row("Last modified", lm, "", ""))
	}
	addSec("Provenance", prov)
	name := firstString(r, "name", "personal_name", "fuller_name")
	return map[string]any{
		"k": "author", "i": id, "u": "/authors/" + id, "url": "/authors/" + id, "title": name, "crumb": "Authors", "crumbURL": "/authors",
		"t": name,
		"st": strings.Join(stringList(r, "alternate_names"), ", "),
		"au": []any{}, "sec": secs,
	}
}

func flatIdentifiers(v map[string][]string) []string {
	var out []string
	for _, k := range sortedKeys(v) {
		out = append(out, k+":"+strings.Join(v[k], " "))
	}
	return out
}

func buildSearchRow(family, id, url string, r map[string]any, authors []map[string]any, works []map[string]any, editions []map[string]any) map[string]any {
	authorNames := func(list []map[string]any) []string {
		out := make([]string, 0, len(list))
		for _, a := range list {
			if n := textOf(a["name"]); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	subjects := append([]string{}, stringList(r, "subjects")...)
	subjects = append(subjects, stringList(r, "subject_places", "subject_place")...)
	subjects = append(subjects, stringList(r, "subject_people")...)
	subjects = append(subjects, stringList(r, "subject_times", "subject_time")...)
	subjects = append(subjects, stringList(r, "genres")...)
	ids := normalizeIdentifiers(r["identifiers"])
	for _, g := range [][2]any{
		{"isbn_10", stringList(r, "isbn_10")}, {"isbn_13", stringList(r, "isbn_13")},
		{"lccn", stringList(r, "lccn")}, {"oclc_numbers", stringList(r, "oclc_numbers", "oclc_number")},
		{"dewey_decimal_class", stringList(r, "dewey_decimal_class")},
		{"lc_classifications", stringList(r, "lc_classifications")},
	} {
		if vals, ok := g[1].([]string); ok && len(vals) > 0 {
			ids[textOf(g[0])] = vals
		}
	}
	if family == FamilyAuth {
		ids = normalizeIdentifiers(r["remote_ids"])
	}
	title := firstString(r, "title", "name")
	subtitle := firstString(r, "subtitle")
	if family == FamilyAuth {
		title = firstString(r, "name", "personal_name", "fuller_name")
		subtitle = firstString(r, "personal_name")
		subjects = stringList(r, "alternate_names")
	}
	desc := firstString(r, "description", "bio", "notes")
	if len(desc) > 4000 {
		desc = desc[:4000]
	}
	year := extractYear(firstString(r, "first_publish_date", "publish_date", "birth_date"))
	publishers := stringList(r, "publishers")
	rowMap := map[string]any{
		"id": id, "family": ctxFamilyForDump(family), "url": url, "title": title, "subtitle": subtitle,
		"authors": authorNames(authors), "subjects": subjects, "description": desc,
		"publish_date": firstString(r, "publish_date", "first_publish_date", "birth_date"), "year": year,
		"publishers": publishers, "identifiers": flatIdentifiers(ids), "last_modified": normalizeDateValue(r["last_modified"]),
	}
	var workTitles []string
	for _, w := range works {
		if t := textOf(w["title"]); t != "" {
			workTitles = append(workTitles, t)
		}
	}
	for _, e := range editions {
		if t := textOf(e["title"]); t != "" && len(workTitles) < 50 {
			workTitles = append(workTitles, t)
		}
	}
	if len(workTitles) > 0 {
		rowMap["work_titles"] = workTitles
	}
	parts := []string{title, subtitle, desc, strings.Join(subjects, " "), strings.Join(authorNames(authors), " "), strings.Join(publishers, " "), strings.Join(workTitles, " "), strings.Join(flatIdentifiers(ids), " ")}
	text := strings.Join(parts, " ")
	if len(text) > 12000 {
		text = text[:12000]
	}
	rowMap["text"] = text
	return rowMap
}

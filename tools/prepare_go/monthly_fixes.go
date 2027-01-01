package main

import (
	"sort"
	"strings"
)

// syncMonthlyEditionDeps keeps the monthly dependency maps current when a P0
// edition is added, changed or deleted in the editions phase, so later work
// events see editions created or re-linked during this same reconciliation.
func (st *applyState) syncMonthlyEditionDeps(ev event, oldCtx map[string]any, hadOld bool, raw map[string]any) {
	m := st.monthly
	if m == nil || ev.Family != FamilyEds || !m.isPart("books", ev.ID) {
		return
	}
	oldSet := map[string]bool{}
	if hadOld && oldCtx != nil {
		for _, wid := range workIDsFromCtx(st.o.Mode, oldCtx) {
			if wid != "" {
				oldSet[wid] = true
			}
		}
	}
	newSet := map[string]bool{}
	if ev.Op != "delete" && raw != nil {
		for _, ref := range extractWorks(raw) {
			canon, _, ok := resolveRedirect(ref, 64)
			if !ok {
				canon = ref
			}
			if wid := idOfKey(canon); wid != "" {
				newSet[wid] = true
			}
		}
	}
	for wid := range oldSet {
		if newSet[wid] {
			continue
		}
		ids := m.workToEditions[wid]
		out := ids[:0]
		for _, eid := range ids {
			if eid != ev.ID {
				out = append(out, eid)
			}
		}
		if len(out) == 0 {
			delete(m.workToEditions, wid)
		} else {
			m.workToEditions[wid] = out
		}
	}
	for wid := range newSet {
		if !contains(m.workToEditions[wid], ev.ID) {
			m.workToEditions[wid] = append(m.workToEditions[wid], ev.ID)
		}
	}
	var p0 []string
	for wid := range newSet {
		if m.isPart("works", wid) {
			p0 = append(p0, wid)
		}
	}
	if len(p0) == 0 {
		delete(m.editionToWorks, ev.ID)
	} else {
		m.editionToWorks[ev.ID] = p0
	}
}

func workExistsFinal(m *monthlyState, wid string) bool {
	key := "/works/" + wid
	if m == nil {
		return false
	}
	if _, isred := m.redirectFinal[key]; isred {
		return false
	}
	if m.deletedKeys != nil && m.deletedKeys[key] {
		return false
	}
	_, ok := m.workTitles[wid]
	return ok
}

func authorExistsFinal(m *monthlyState, aid string) (string, bool) {
	key := "/authors/" + aid
	if m == nil {
		return "", false
	}
	if _, isred := m.redirectFinal[key]; isred {
		return "", false
	}
	if m.deletedKeys != nil && m.deletedKeys[key] {
		return "", false
	}
	name, ok := m.authorNames[aid]
	return name, ok
}

func newAgentAuthorEntry(m *monthlyState, aid string) map[string]any {
	name, ok := authorExistsFinal(m, aid)
	if !ok || name == "" {
		return map[string]any{"i": aid, "n": "Unknown author (" + aid + ")"}
	}
	return map[string]any{"i": aid, "n": name, "u": "/authors/" + aid}
}

func newFaithfulAuthorEntry(m *monthlyState, aid string) map[string]any {
	name, ok := authorExistsFinal(m, aid)
	if !ok || name == "" {
		return map[string]any{"id": aid, "key": "/authors/" + aid, "name": "Unknown author (" + aid + ")", "url": "", "missing": true}
	}
	return map[string]any{"id": aid, "key": "/authors/" + aid, "name": name, "url": "/authors/" + aid}
}

// rewriteAuthorRefsInCtx applies author redirect changes to a context while
// preserving canonical deduplication and author order.
func rewriteAuthorRefsInCtx(mode string, ctx map[string]any, amap map[string]string, m *monthlyState) bool {
	if ctx == nil || len(amap) == 0 {
		return false
	}
	if mode != "agent" {
		old := mapSlice(ctx["authors"])
		if len(old) == 0 {
			return false
		}
		seen := map[string]bool{}
		out := make([]any, 0, len(old))
		changed := false
		for _, a := range old {
			id := textOf(a["id"])
			if nid, ok := amap[id]; ok {
				changed = true
				id = nid
			}
			if id == "" || seen[id] {
				if !seen[id] && id != "" {
					seen[id] = true
				} else {
					changed = true
				}
				continue
			}
			seen[id] = true
			out = append(out, newFaithfulAuthorEntry(m, id))
		}
		if changed {
			ctx["authors"] = out
		}
		return changed
	}
	old := mapSlice(ctx["au"])
	if len(old) == 0 {
		return false
	}
	seen := map[string]bool{}
	out := make([]map[string]any, 0, len(old))
	changed := false
	for _, a := range old {
		id := textOf(a["i"])
		if nid, ok := amap[id]; ok {
			changed = true
			id = nid
		}
		if id == "" || seen[id] {
			if id != "" || !seen[id] {
				changed = true
			}
			continue
		}
		seen[id] = true
		if id == textOf(a["i"]) {
			// unchanged entry; keep original shape
			out = append(out, a)
		} else {
			out = append(out, newAgentAuthorEntry(m, id))
		}
	}
	if changed {
		ctx["au"] = out
	}
	return changed
}

// rewriteWorkRefsInEditionCtx applies work redirects to an edition context,
// including canonical deduplication, bucket-aware link presence, missing-work
// placeholders, and the resulting edition route bucket.
func rewriteWorkRefsInEditionCtx(mode string, ctx map[string]any, wmap map[string]string, m *monthlyState, editionID string) (bool, int) {
	if ctx == nil {
		return false, hashBucket("/books/"+editionID, NBuckets)
	}
	if mode != "agent" {
		old := mapSlice(ctx["works"])
		if len(old) == 0 {
			return false, hashBucket("/books/"+editionID, NBuckets)
		}
		// Resolve all IDs and find the new primary bucket first.
		type ref struct {
			wid     string
			origIdx int
			mapped  bool
		}
		var resolved []ref
		seen := map[string]bool{}
		changed := false
		for _, w := range old {
			id := textOf(w["id"])
			if nid, ok := wmap[id]; ok {
				id = nid
				changed = true
			}
			if id == "" || seen[id] {
				changed = true
				continue
			}
			seen[id] = true
			resolved = append(resolved, ref{wid: id})
		}
		bucket := hashBucket("/books/"+editionID, NBuckets)
		if len(resolved) > 0 {
			bucket = hashBucket("/works/"+resolved[0].wid, NBuckets)
		}
		out := make([]any, 0, len(resolved))
		for _, r := range resolved {
			w := r.wid
			bucketOK := workExistsFinal(m, w) && hashBucket("/works/"+w, NBuckets) == bucket
			title := ""
			url := ""
			if bucketOK {
				title = m.workTitles[w]
				url = "/works/" + w
			}
			out = append(out, map[string]any{"id": w, "key": "/works/" + w, "url": url, "title": title})
		}
		if changed {
			ctx["works"] = out
		}
		return changed, bucket
	}
	sec := sectionByName(ctx, "Works")
	if sec == nil {
		return false, hashBucket("/books/"+editionID, NBuckets)
	}
	rows := mapSlice(sec["r"])
	if len(rows) == 0 {
		return false, hashBucket("/books/"+editionID, NBuckets)
	}
	// Find primary work ID after canonical mapping (first row with a work label/link).
	primary := ""
	for _, r := range rows {
		id := textOf(r["l"])
		if u := textOf(r["u"]); strings.HasPrefix(u, "/works/") {
			id = strings.TrimPrefix(u, "/works/")
		}
		if !looksLikeWorkID(id) {
			continue
		}
		if nid, ok := wmap[id]; ok {
			id = nid
		}
		primary = id
		break
	}
	bucket := hashBucket("/books/"+editionID, NBuckets)
	if primary != "" {
		bucket = hashBucket("/works/"+primary, NBuckets)
	}
	seen := map[string]bool{}
	out := make([]map[string]any, 0, len(rows))
	changed := false
	for _, r := range rows {
		id := textOf(r["l"])
		u := textOf(r["u"])
		if strings.HasPrefix(u, "/works/") {
			id = strings.TrimPrefix(u, "/works/")
		}
		if !looksLikeWorkID(id) {
			out = append(out, r)
			continue
		}
		if nid, ok := wmap[id]; ok {
			id = nid
			changed = true
		}
		if seen[id] {
			changed = true
			continue
		}
		seen[id] = true
		bucketOK := workExistsFinal(m, id) && hashBucket("/works/"+id, NBuckets) == bucket
		if bucketOK {
			title := m.workTitles[id]
			val := title
			if val == "" {
				val = "Work record " + id
			}
			if textOf(r["l"]) != id || textOf(r["v"]) != val || textOf(r["u"]) != "/works/"+id {
				changed = true
			}
			r["l"] = id
			r["v"] = val
			r["u"] = "/works/" + id
		} else {
			val := "Work record " + id
			if textOf(r["l"]) != id || textOf(r["v"]) != val || textOf(r["u"]) != "" {
				changed = true
			}
			r["l"] = id
			r["v"] = val
			delete(r, "u")
		}
		out = append(out, r)
	}
	if changed {
		sec["r"] = toAnySlice(out)
		ctx["sec"] = toAnySlice(mapSlice(ctx["sec"]))
	}
	return changed, bucket
}

func addWorkToCtxEditions(st *applyState, workID, editionID string) bool {
	ctx, ok := st.loadCtx(FamilyWorks, "/works/"+workID)
	if !ok {
		return false
	}
	if st.o.Mode != "agent" {
		old := oldEditionEntriesFromWorkCtx(st.o.Mode, ctx)
		ids := workEditionIDsFromCtx(st.o.Mode, ctx)
		if !contains(ids, editionID) {
			ids = append(ids, editionID)
		}
		st.setWorkEditionsWithOld(ctx, old, ids)
	} else {
		sec := sectionByName(ctx, "Editions")
		var rows []map[string]any
		if sec != nil {
			rows = mapSlice(sec["r"])
		}
		var summary map[string]any
		if ectx, ok := st.loadCtx(FamilyEds, "/books/"+editionID); ok {
			summary = summaryFromEditionCtx(st.o.Mode, editionID, ectx)
		} else if rs := st.rawEditionSummary(editionID); rs != nil {
			summary = rs
		}
		if summary == nil {
			return false
		}
		newRow := editionRowFromSummary(editionID, summary)
		found := false
		for i, r := range rows {
			if textOf(r["u"]) == "/books/"+editionID || textOf(r["l"]) == editionID {
				rows[i] = newRow
				found = true
			}
		}
		if !found {
			rows = append(rows, newRow)
		}
		sort.Slice(rows, func(i, j int) bool { return textOf(rows[i]["l"]) < textOf(rows[j]["l"]) })
		setSection(ctx, "Editions", rows)
		reorderSections(ctx, "works")
		if sec2 := sectionByName(ctx, "Overview"); sec2 != nil {
			for _, r := range mapSlice(sec2["r"]) {
				if textOf(r["l"]) == "Editions" {
					r["v"] = itoa(len(rows))
				}
			}
		}
	}
	_ = st.saveCtx(FamilyWorks, "/works/"+workID, ctx)
	st.addTarget(FamilyWorks, workID)
	st.queueSearchFromCtx(FamilyWorks, workID, ctx)
	return true
}

func removeWorkFromCtxEditions(st *applyState, workID, editionID string) bool {
	ctx, ok := st.loadCtx(FamilyWorks, "/works/"+workID)
	if !ok {
		return false
	}
	if st.o.Mode != "agent" {
		old := oldEditionEntriesFromWorkCtx(st.o.Mode, ctx)
		ids := workEditionIDsFromCtx(st.o.Mode, ctx)
		out := ids[:0]
		for _, id := range ids {
			if id != editionID {
				out = append(out, id)
			}
		}
		if len(out) == len(ids) {
			return false
		}
		st.setWorkEditionsWithOld(ctx, old, out)
	} else {
		sec := sectionByName(ctx, "Editions")
		if sec == nil {
			return false
		}
		rows := mapSlice(sec["r"])
		out := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			if textOf(r["u"]) == "/books/"+editionID || textOf(r["l"]) == editionID {
				continue
			}
			out = append(out, r)
		}
		if len(out) == len(rows) {
			return false
		}
		if len(out) == 0 {
			removeSection(ctx, "Editions")
			reorderSections(ctx, "works")
		} else {
			setSection(ctx, "Editions", out)
			reorderSections(ctx, "works")
		}
		if sec2 := sectionByName(ctx, "Overview"); sec2 != nil {
			for _, r := range mapSlice(sec2["r"]) {
				if textOf(r["l"]) == "Editions" {
					r["v"] = itoa(len(out))
				}
			}
		}
	}
	_ = st.saveCtx(FamilyWorks, "/works/"+workID, ctx)
	st.addTarget(FamilyWorks, workID)
	st.queueSearchFromCtx(FamilyWorks, workID, ctx)
	return true
}

func workYearFromCtx(ctx map[string]any) string {
	if ctx == nil {
		return ""
	}
	if sec := sectionByName(ctx, "Overview"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			if textOf(r["l"]) == "First published" {
				return extractYear(textOf(r["v"]))
			}
		}
	}
	if v := textOf(ctx["first_publish_date"]); v != "" {
		return extractYear(v)
	}
	return ""
}

func ctxAuthorUsesAnyNew(mode string, ctx map[string]any, amap map[string]string) bool {
	if ctx == nil {
		return false
	}
	want := map[string]bool{}
	for _, n := range amap {
		want[n] = true
	}
	if mode != "agent" {
		for _, a := range mapSlice(ctx["authors"]) {
			if want[textOf(a["id"])] {
				return true
			}
		}
		return false
	}
	for _, a := range mapSlice(ctx["au"]) {
		if want[textOf(a["i"])] {
			return true
		}
	}
	return false
}

func editionCtxHasAnyNewWork(mode string, ctx map[string]any, wmap map[string]string) bool {
	if ctx == nil {
		return false
	}
	want := map[string]bool{}
	for _, n := range wmap {
		want[n] = true
	}
	if mode != "agent" {
		for _, w := range mapSlice(ctx["works"]) {
			if want[textOf(w["id"])] {
				return true
			}
		}
		return false
	}
	if sec := sectionByName(ctx, "Works"); sec != nil {
		for _, r := range mapSlice(sec["r"]) {
			id := textOf(r["l"])
			if u := textOf(r["u"]); strings.HasPrefix(u, "/works/") {
				id = strings.TrimPrefix(u, "/works/")
			}
			if want[id] {
				return true
			}
		}
	}
	return false
}

func redirectResolved(direct, resolved map[string]string, key string) string {
	if v, ok := resolved[key]; ok {
		return normalizeRedirectTarget(v)
	}
	if t, ok := resolveChainMap(direct, key); ok && t != "" {
		return normalizeRedirectTarget(t)
	}
	return normalizeRedirectTarget(key)
}

type redirectProcStats struct {
	ambiguousGroups  int
	ambiguousRecords int
	ambiguousParsed  int
}

// propagateRedirectChanges updates unchanged records whose references resolve
// differently in the new snapshot because of changed redirects or chains.
// Single-target canonical mappings are applied through dependency indexes;
// ambiguous old targets (where some raw references stay and others move) are
// resolved from the actual raw records for only the affected context IDs.
func (st *applyState) propagateRedirectChanges(rawRedir, directRedir, baseResolved, finalResolved map[string]string) error {
	m := st.monthly
	if m == nil {
		return nil
	}
	keys := map[string]bool{}
	for k := range rawRedir {
		keys[k] = true
	}
	for k := range directRedir {
		keys[k] = true
	}
	for k := range baseResolved {
		keys[k] = true
	}
	for k := range finalResolved {
		keys[k] = true
	}
	for _, v := range rawRedir {
		keys[normalizeRedirectTarget(v)] = true
	}
	for _, v := range directRedir {
		keys[normalizeRedirectTarget(v)] = true
	}
	for _, v := range baseResolved {
		keys[normalizeRedirectTarget(v)] = true
	}
	for _, v := range finalResolved {
		keys[normalizeRedirectTarget(v)] = true
	}
	type change struct{ oldKey, newKey string }
	groups := map[string]map[string]bool{}
	keyChanges := map[string]change{}
	oldKeys := map[string]string{}
	newKeys := map[string]string{}
	for k := range keys {
		oe := redirectResolved(rawRedir, baseResolved, k)
		ne := redirectResolved(directRedir, finalResolved, k)
		if oe == "" || ne == "" {
			continue
		}
		oldKeys[k] = oe
		newKeys[k] = ne
		if groups[oe] == nil {
			groups[oe] = map[string]bool{}
		}
		groups[oe][ne] = true
		if oe != ne {
			keyChanges[k] = change{oe, ne}
		}
	}
	mapping := map[string]string{}
	ambiguous := map[string]map[string]bool{}
	for oe, ns := range groups {
		if len(ns) == 1 {
			for ne := range ns {
				if ne != oe {
					mapping[oe] = ne
				}
			}
		} else {
			ambiguous[oe] = ns
		}
	}
	amap := map[string]string{}
	wmap := map[string]string{}
	other := 0
	for oldKey, newKey := range mapping {
		switch {
		case strings.HasPrefix(oldKey, "/authors/") && strings.HasPrefix(newKey, "/authors/"):
			amap[idOfKey(oldKey)] = idOfKey(newKey)
		case strings.HasPrefix(oldKey, "/works/") && strings.HasPrefix(newKey, "/works/"):
			wmap[idOfKey(oldKey)] = idOfKey(newKey)
		default:
			other++
		}
	}
	m.stats["redirect_reprop_pairs"] = int64(len(mapping))
	m.stats["redirect_reprop_conflicts"] = 0
	m.stats["redirect_reprop_non_work_author"] = int64(other)
	m.stats["redirect_reprop_ambiguous_groups"] = int64(len(ambiguous))

	// Safe canonical mappings via dependency indexes.
	if len(amap) > 0 {
		for oldAid, newAid := range amap {
			for _, wid := range append([]string(nil), m.authorToWorks[oldAid]...) {
				if !m.isPart("works", wid) {
					continue
				}
				ctx, ok := st.loadCtx(FamilyWorks, "/works/"+wid)
				if !ok {
					continue
				}
				changed := rewriteAuthorRefsInCtx(st.o.Mode, ctx, amap, m)
				already := ctxAuthorUsesAnyNew(st.o.Mode, ctx, amap)
				if changed {
					_ = st.saveCtx(FamilyWorks, "/works/"+wid, ctx)
				}
				if changed || already {
					st.addTarget(FamilyWorks, wid)
					st.queueSearchFromCtx(FamilyWorks, wid, ctx)
				}
				title := m.workTitles[wid]
				if title == "" {
					title = textOf(ctx["t"])
				}
				year := workYearFromCtx(ctx)
				st.updateWorkInAuthorPage("/authors/"+newAid, wid, title, year, true)
			}
			for _, eid := range append([]string(nil), m.authorToEditions[oldAid]...) {
				if !m.isPart("books", eid) {
					continue
				}
				ctx, ok := st.loadCtx(FamilyEds, "/books/"+eid)
				if !ok {
					continue
				}
				changed := rewriteAuthorRefsInCtx(st.o.Mode, ctx, amap, m)
				already := ctxAuthorUsesAnyNew(st.o.Mode, ctx, amap)
				if changed {
					_ = st.saveCtx(FamilyEds, "/books/"+eid, ctx)
				}
				if changed || already {
					st.addTarget(FamilyEds, eid)
					st.queueSearchFromCtx(FamilyEds, eid, ctx)
				}
			}
			if ids := m.authorToWorks[oldAid]; len(ids) > 0 {
				for _, wid := range ids {
					if m.isPart("works", wid) {
						wa := m.workToAuthors[wid]
						for i, a := range wa {
							if a == oldAid {
								wa[i] = newAid
							}
						}
						m.workToAuthors[wid] = wa
						if !contains(m.authorToWorks[newAid], wid) {
							m.authorToWorks[newAid] = append(m.authorToWorks[newAid], wid)
						}
					}
				}
				delete(m.authorToWorks, oldAid)
			}
			if ids := m.authorToEditions[oldAid]; len(ids) > 0 {
				for _, eid := range ids {
					if !m.isPart("books", eid) {
						continue
					}
					if !contains(m.authorToEditions[newAid], eid) {
						m.authorToEditions[newAid] = append(m.authorToEditions[newAid], eid)
					}
				}
				delete(m.authorToEditions, oldAid)
			}
		}
	}
	if len(wmap) > 0 {
		for oldWid, newWid := range wmap {
			eds := append([]string(nil), m.workToEditions[oldWid]...)
			for _, eid := range eds {
				if !m.isPart("books", eid) {
					continue
				}
				ctx, ok := st.loadCtx(FamilyEds, "/books/"+eid)
				if !ok {
					continue
				}
				wasLinked := false
				if sec := sectionByName(ctx, "Works"); sec != nil {
					for _, r := range mapSlice(sec["r"]) {
						u := textOf(r["u"])
						l := textOf(r["l"])
						if l == oldWid || (strings.HasPrefix(u, "/works/") && strings.TrimPrefix(u, "/works/") == oldWid) {
							wasLinked = true
						}
					}
				} else if st.o.Mode != "agent" {
					for _, w := range mapSlice(ctx["works"]) {
						if textOf(w["id"]) == oldWid {
							wasLinked = true
						}
					}
				}
				if !wasLinked {
					continue
				}
				changed, _ := rewriteWorkRefsInEditionCtx(st.o.Mode, ctx, wmap, m, eid)
				already := editionCtxHasAnyNewWork(st.o.Mode, ctx, wmap)
				if changed {
					_ = st.saveCtx(FamilyEds, "/books/"+eid, ctx)
				}
				if changed || already {
					st.addTarget(FamilyEds, eid)
					st.queueSearchFromCtx(FamilyEds, eid, ctx)
				}
				addWorkToCtxEditions(st, newWid, eid)
				removeWorkFromCtxEditions(st, oldWid, eid)
				if ids := m.workToEditions[oldWid]; len(ids) > 0 {
					out := ids[:0]
					for _, x := range ids {
						if x != eid {
							out = append(out, x)
						}
					}
					if len(out) == 0 {
						delete(m.workToEditions, oldWid)
					} else {
						m.workToEditions[oldWid] = out
					}
				}
				if !contains(m.workToEditions[newWid], eid) {
					m.workToEditions[newWid] = append(m.workToEditions[newWid], eid)
				}
				if m.isPart("works", newWid) {
					ew := m.editionToWorks[eid]
					if !contains(ew, newWid) {
						ew = append(ew, newWid)
					}
					out := ew[:0]
					for _, x := range ew {
						if x != oldWid {
							out = append(out, x)
						}
					}
					m.editionToWorks[eid] = out
				}
			}
		}
	}

	// Ambiguous groups: determine actual raw references for only affected p0
	// context IDs, then apply the exact per-record old→new canonical mapping.
	if len(ambiguous) > 0 {
		neededWorks := map[string]bool{}
		neededEds := map[string]bool{}
		for oe := range ambiguous {
			id := idOfKey(oe)
			switch {
			case strings.HasPrefix(oe, "/authors/"):
				for _, wid := range m.authorToWorks[id] {
					if m.isPart("works", wid) {
						neededWorks[wid] = true
					}
				}
				for _, eid := range m.authorToEditions[id] {
					if m.isPart("books", eid) {
						neededEds[eid] = true
					}
				}
			case strings.HasPrefix(oe, "/works/"):
				for _, eid := range m.workToEditions[id] {
					if m.isPart("books", eid) {
						neededEds[eid] = true
					}
				}
			}
		}
		rawRoot := st.monthly.rawDir
		if st.monthly.newRawDir != "" {
			rawRoot = st.monthly.newRawDir
		}
		rawWorks := map[string]map[string]any{}
		rawEds := map[string]map[string]any{}
		if len(neededWorks) > 0 {
			_, err := iterRawFamily(rawRoot, FamilyWorks, func(key string, payload []byte, line int64) error {
				id := idOfKey(key)
				if !neededWorks[id] {
					return nil
				}
				if r, e := parseRecord(payload); e == nil {
					rawWorks[id] = r
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		if len(neededEds) > 0 {
			_, err := iterRawFamily(rawRoot, FamilyEds, func(key string, payload []byte, line int64) error {
				id := idOfKey(key)
				if !neededEds[id] {
					return nil
				}
				if r, e := parseRecord(payload); e == nil {
					rawEds[id] = r
				}
				return nil
			})
			if err != nil {
				return err
			}
		}
		for wid, raw := range rawWorks {
			am := map[string]string{}
			for _, ref := range extractAuthors(raw) {
				oe := redirectResolved(rawRedir, baseResolved, ref)
				ne := redirectResolved(directRedir, finalResolved, ref)
				if oe != "" && ne != "" && oe != ne && ambiguous[oe] != nil {
					am[idOfKey(oe)] = idOfKey(ne)
				}
			}
			if len(am) == 0 {
				continue
			}
			ctx, ok := st.loadCtx(FamilyWorks, "/works/"+wid)
			if !ok {
				continue
			}
			oldIDs := map[string]bool{}
			for _, a := range authorRefsFromCtx(st.o.Mode, ctx) {
				oldIDs[textOf(a["id"])] = true
			}
			changed := rewriteAuthorRefsInCtx(st.o.Mode, ctx, am, m)
			already := ctxAuthorUsesAnyNew(st.o.Mode, ctx, am)
			if !changed && !already {
				continue
			}
			if changed {
				_ = st.saveCtx(FamilyWorks, "/works/"+wid, ctx)
			}
			st.addTarget(FamilyWorks, wid)
			st.queueSearchFromCtx(FamilyWorks, wid, ctx)
			newIDs := map[string]bool{}
			for _, a := range authorRefsFromCtx(st.o.Mode, ctx) {
				newIDs[textOf(a["id"])] = true
			}
			title := m.workTitles[wid]
			if title == "" {
				title = textOf(ctx["t"])
			}
			year := workYearFromCtx(ctx)
			for aid := range oldIDs {
				if !newIDs[aid] {
					st.updateWorkInAuthorPage("/authors/"+aid, wid, "", "", false)
				}
			}
			for aid := range newIDs {
				st.updateWorkInAuthorPage("/authors/"+aid, wid, title, year, true)
			}
			m.stats["redirect_reprop_ambiguous_records"]++
		}
		for eid, raw := range rawEds {
			am := map[string]string{}
			for _, ref := range extractAuthors(raw) {
				oe := redirectResolved(rawRedir, baseResolved, ref)
				ne := redirectResolved(directRedir, finalResolved, ref)
				if oe != "" && ne != "" && oe != ne && ambiguous[oe] != nil {
					am[idOfKey(oe)] = idOfKey(ne)
				}
			}
			wm := map[string]string{}
			for _, ref := range extractWorks(raw) {
				oe := redirectResolved(rawRedir, baseResolved, ref)
				ne := redirectResolved(directRedir, finalResolved, ref)
				if oe != "" && ne != "" && oe != ne && ambiguous[oe] != nil {
					wm[idOfKey(oe)] = idOfKey(ne)
				}
			}
			if len(am) == 0 && len(wm) == 0 {
				continue
			}
			ctx, ok := st.loadCtx(FamilyEds, "/books/"+eid)
			if !ok {
				continue
			}
			oldWorkIDs := map[string]bool{}
			for _, w := range workRefsFromCtx(st.o.Mode, ctx) {
				oldWorkIDs[textOf(w["id"])] = true
			}
			changed := false
			if len(am) > 0 {
				changed = rewriteAuthorRefsInCtx(st.o.Mode, ctx, am, m) || changed
			}
			if len(wm) > 0 {
				c2, _ := rewriteWorkRefsInEditionCtx(st.o.Mode, ctx, wm, m, eid)
				changed = changed || c2
			}
			already := (len(am) > 0 && ctxAuthorUsesAnyNew(st.o.Mode, ctx, am)) || (len(wm) > 0 && editionCtxHasAnyNewWork(st.o.Mode, ctx, wm))
			if !changed && !already {
				continue
			}
			if changed {
				_ = st.saveCtx(FamilyEds, "/books/"+eid, ctx)
			}
			newWorkIDs := map[string]bool{}
			for _, w := range workRefsFromCtx(st.o.Mode, ctx) {
				newWorkIDs[textOf(w["id"])] = true
				addWorkToCtxEditions(st, textOf(w["id"]), eid)
				if !contains(m.workToEditions[textOf(w["id"])], eid) {
					m.workToEditions[textOf(w["id"])] = append(m.workToEditions[textOf(w["id"])], eid)
				}
			}
			for oldWid := range oldWorkIDs {
				if !newWorkIDs[oldWid] {
					removeWorkFromCtxEditions(st, oldWid, eid)
				}
			}
			st.addTarget(FamilyEds, eid)
			st.queueSearchFromCtx(FamilyEds, eid, ctx)
			m.stats["redirect_reprop_ambiguous_records"]++
		}
	}
	return nil
}

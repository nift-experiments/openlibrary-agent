#!/usr/bin/env python3
"""End-to-end autonomous P0 monthly reconciliation regression fixture.

Builds tiny genuine Oct/Nov raw snapshots covering the Round-5 defect classes,
runs clean Oct/Nov builds, then runs the monthly pipeline *without repair
scripts* and asserts exact equality to the clean November reference. Also
re-applies the full stream and replays a prefix-then-full interrupted run.
Requires `nift` (or NIFT_BIN) and Go.
"""
import gzip, hashlib, json, os, re, shutil, sqlite3, subprocess, sys, tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parents[3]
NIFT = os.environ.get('NIFT_BIN', 'nift')

def part_key(s):
    h = 14695981039346656037
    for b in s.encode():
        h = ((h ^ b) * 1099511628211) & 0xffffffffffffffff
    h ^= h >> 33; h = (h * 0xff51afd7ed558ccd) & 0xffffffffffffffff
    h ^= h >> 33; h = (h * 0xc4ceb9fe1a85ec53) & 0xffffffffffffffff
    h ^= h >> 33
    return h

def bucket(s):
    h = 14695981039346656037
    for b in s.encode():
        h = ((h ^ b) * 1099511628211) & 0xffffffffffffffff
    return h % 256

def pick(fam, desired, start=1, avoid_bucket=None):
    i = start
    while True:
        ident = f'OL{700000000+i}{fam}'
        if part_key({'A': 'authors', 'W': 'works', 'M': 'books'}[fam] + '/' + ident) % 2 == desired:
            if avoid_bucket is None or bucket('/works/' + ident) != avoid_bucket:
                return ident
        i += 1

def make_fixture(base):
    A0 = pick('A', 0); AR = pick('A', 0, 100); AT = pick('A', 0, 200); AX = pick('A', 1, 300)
    ARO = pick('A', 0, 500); ARN = pick('A', 0, 600); ARS = pick('A', 0, 700)
    W0 = pick('W', 0, 10); WUTF = pick('W', 0, 20); WDEL = pick('W', 0, 30)
    WRO = pick('W', 0, 50); WRN = pick('W', 0, 60, avoid_bucket=bucket('/works/' + WRO))
    while bucket('/works/' + WRO) == bucket('/works/' + WRN):
        WRN = pick('W', 0, int(WRN[3:-1]) + 1)
    WMISS = pick('W', 0, 70); WXP = pick('W', 1, 80)
    WAR = pick('W', 0, 190); WAX = pick('W', 0, 290)
    EMISS = pick('M', 0, 100); ENEW = pick('M', 0, 410); EDEL = pick('M', 0, 120)
    ETITLE = pick('M', 0, 130); EAR = pick('M', 0, 140); EWREL = pick('M', 0, 150)
    ECROSS = pick('M', 0, 160); E0 = pick('M', 0, 170)
    oct_records = {'authors': {}, 'works': {}, 'editions': {}}
    def add(recs, fam, ident, **kw):
        typ = {'authors': 'author', 'works': 'work', 'editions': 'edition'}[fam]
        kw.update({'key': '/' + {'authors': 'authors', 'works': 'works', 'editions': 'books'}[fam] + '/' + ident,
                   'type': {'key': '/type/' + typ}, 'revision': 1,
                   'last_modified': '2026-10-01T00:00:00.000000'})
        recs[fam][ident] = kw
    add(oct_records, 'authors', A0, name='Alice One', personal_name='Alice')
    add(oct_records, 'authors', AR, name='Redirect Old', personal_name='RO')
    add(oct_records, 'authors', AT, name='Target Author', personal_name='TA')
    add(oct_records, 'authors', AX, name='Cross Author', personal_name='CA')
    add(oct_records, 'authors', ARO, name='Retarget Old', personal_name='RO')
    add(oct_records, 'authors', ARN, name='Retarget New', personal_name='RN')
    add(oct_records, 'authors', ARS, name='Retarget Source', personal_name='RS')
    add(oct_records, 'works', W0, title='Work Zero', authors=[{'author': {'key': '/authors/' + A0}}], first_publish_date='2001')
    add(oct_records, 'works', WUTF, title='UTF Work', authors=[{'author': {'key': '/authors/' + A0}}], description='short')
    add(oct_records, 'works', WDEL, title='Deleted Work', authors=[{'author': {'key': '/authors/' + A0}}])
    add(oct_records, 'works', WRO, title='Redirect Old Work', authors=[{'author': {'key': '/authors/' + A0}}])
    add(oct_records, 'works', WRN, title='Redirect New Work', authors=[{'author': {'key': '/authors/' + A0}}])
    add(oct_records, 'works', WXP, title='Cross Work Old', authors=[{'author': {'key': '/authors/' + AX}}])
    add(oct_records, 'works', WAR, title='Author Redirect Work', authors=[{'author': {'key': '/authors/' + AR}}])
    add(oct_records, 'works', WAX, title='Cross Author Work', authors=[{'author': {'key': '/authors/' + AX}}])
    add(oct_records, 'editions', EDEL, title='Deleted Edition', works=[{'key': '/works/' + W0}], authors=[{'author': {'key': '/authors/' + A0}}])
    add(oct_records, 'editions', E0, title='Edition Zero', works=[{'key': '/works/' + W0}], authors=[{'author': {'key': '/authors/' + A0}}], publishers=['Old Pub'], isbn_10=['0000000000'])
    add(oct_records, 'editions', ETITLE, title='Title Linked Edition', works=[{'key': '/works/' + W0}], authors=[{'author': {'key': '/authors/' + A0}}])
    add(oct_records, 'editions', EWREL, title='Work Redirect Edition', works=[{'key': '/works/' + WRO}], authors=[{'author': {'key': '/authors/' + A0}}])
    add(oct_records, 'editions', ECROSS, title='Cross Work Edition', works=[{'key': '/works/' + WXP}], authors=[{'author': {'key': '/authors/' + A0}}])
    add(oct_records, 'editions', EAR, title='Author Redirect Edition', works=[{'key': '/works/' + W0}], authors=[{'author': {'key': '/authors/' + AR}}])
    ERET = pick('M', 0, 220); EDIR = pick('M', 0, 230)
    add(oct_records, 'editions', ERET, title='Retarget Ref Edition', works=[{'key': '/works/' + W0}], authors=[{'author': {'key': '/authors/' + ARS}}])
    add(oct_records, 'editions', EDIR, title='Direct Target Edition', works=[{'key': '/works/' + W0}], authors=[{'author': {'key': '/authors/' + ARO}}])
    nov_records = {fam: json.loads(json.dumps(recs)) for fam, recs in oct_records.items()}
    nov_records['authors'][A0]['name'] = 'Alice Updated'
    nov_records['authors'][AX]['name'] = 'Cross Author Updated'
    nov_records['works'][W0]['title'] = 'Work Zero Updated'
    nov_records['works'][WUTF]['description'] = 'दक्षिण भारत में सामाजिक मीडिया ' * 300
    nov_records['works'][WXP]['title'] = 'Cross Work Updated'
    del nov_records['authors'][AR]; del nov_records['works'][WRO]
    del nov_records['works'][WDEL]; del nov_records['editions'][EDEL]
    nov_records['editions'][E0].update({'publishers': ['Alpha, Beta', 'Gamma'], 'isbn_13': ['9780000000001'],
        'description': 'New edition text & <stuff>', 'subjects': ['Subject One', 'Subject Two'], 'publish_date': '2026-11-01'})
    add(nov_records, 'editions', ENEW, title='New Edition Deleted Work', works=[{'key': '/works/' + WDEL}], authors=[{'author': {'key': '/authors/' + A0}}])
    add(nov_records, 'editions', EMISS, title='Missing Work Edition', works=[{'key': '/works/' + WMISS}], authors=[{'author': {'key': '/authors/' + A0}}])
    oct_redirects = {'/authors/' + ARS: '/authors/' + ARO}
    nov_redirects = {'/authors/' + AR: '\t/authors/' + AT, '/works/' + WRO: '/works/' + WRN, '/authors/' + ARS: '/authors/' + ARN}
    oct_deletes = {}
    nov_deletes = {'/works/' + WDEL: 'x', '/books/' + EDEL: 'x'}
    def write_raw(d, recs, redirects, deletes):
        d.mkdir(parents=True, exist_ok=True)
        for fam in ['authors', 'works', 'editions']:
            with gzip.open(d / f'ol_dump_{fam}_2026-11-30.txt.gz', 'wt', encoding='utf-8') as f:
                for ident, r in sorted(recs[fam].items()):
                    typ = {'authors': 'author', 'works': 'work', 'editions': 'edition'}[fam]
                    key = '/' + {'authors': 'authors', 'works': 'works', 'editions': 'books'}[fam] + '/' + ident
                    if key in redirects or key in deletes:
                        continue
                    f.write(f'/type/{typ}\t{key}\t1\t2026-10-01T00:00:00.000000\t{json.dumps(r, ensure_ascii=False, separators=(",", ":"))}\n')
        with gzip.open(d / 'ol_dump_redirects_2026-11-30.txt.gz', 'wt', encoding='utf-8') as f:
            for k, v in sorted(redirects.items()):
                f.write(f'/type/redirect\t{k}\t1\t2026-10-01T00:00:00.000000\t{json.dumps({"key":k,"location":v,"type":{"key":"/type/redirect"},"revision":1,"last_modified":"2026-10-01T00:00:00.000000"}, ensure_ascii=False)}\n')
        with gzip.open(d / 'ol_dump_deletes_2026-11-30.txt.gz', 'wt', encoding='utf-8') as f:
            for k in sorted(deletes):
                f.write(f'/type/delete\t{k}\t1\t2026-10-01T00:00:00.000000\t{json.dumps({"key":k,"type":{"key":"/type/delete"},"revision":1,"last_modified":"2026-10-01T00:00:00.000000"})}\n')
    write_raw(base / 'octraw', oct_records, oct_redirects, oct_deletes)
    write_raw(base / 'novraw', nov_records, nov_redirects, nov_deletes)
    return {'EMISS': EMISS, 'EDEL': EDEL, 'E0': E0, 'ERET': ERET, 'EDIR': EDIR}

def copy_proj(dest):
    dest.mkdir(parents=True)
    shutil.copytree(REPO / 'tools', dest / 'tools')
    for proj in ['works-and-authors', 'editions']:
        dp = dest / proj; dp.mkdir()
        shutil.copytree(REPO / proj / 'templates', dp / 'templates')
        shutil.copytree(REPO / proj / 'public', dp / 'public')
        (dp / '.nift').mkdir(); shutil.copy2(REPO / proj / '.nift/config.json', dp / '.nift/config.json')
    (dest / 'shared').mkdir()

def run(cmd, cwd=None, env=None, quiet=True):
    p = subprocess.run(cmd, cwd=cwd, env=env, capture_output=True, text=True)
    if p.returncode:
        print(p.stdout[-2000:]); print(p.stderr[-2000:]); raise SystemExit(f'failed: {cmd}')
    return p

def prepare(root, raw, base):
    copy_proj(root)
    binp = root / '.build/ol-prepare'
    binp.parent.mkdir(exist_ok=True)
    subprocess.run(['go', 'build', '-buildvcs=false', '-o', str(binp), '.'], cwd=REPO / 'tools/prepare_go', check=True)
    run([sys.executable, str(root / 'tools/prepare.py'), '--mode', 'agent', '--raw', str(raw), '--redirects-dir', str(raw),
         '--projects', 'both', '--workers', '2', '--bucket-workers', '2', '--partitions', '2', '--partition', '0',
         '--report', str(base / f'{root.name}-prepare.json')])
    run([sys.executable, str(root / 'tools/build_search.py'), '--shards', '8'], cwd=root)
    run([sys.executable, str(root / 'tools/build_sitemaps.py')], cwd=root)
    env = os.environ.copy(); env['NIFT_VM_TEMPLATES'] = 'require'
    for proj in ['works-and-authors', 'editions']:
        run([NIFT, 'build', '--all'], cwd=root / proj, env=env)
    return binp

def hash_files(root, rels):
    out = {}
    for sub in rels:
        p = root / sub
        if p.is_dir():
            for f in p.rglob('*'):
                if f.is_file():
                    out[str(f.relative_to(root))] = hashlib.sha256(f.read_bytes()).hexdigest()
    return out

def redir_map(root):
    m = {}
    p = root / 'shared/generated/redirects.tsv.gz'
    if p.exists():
        for l in gzip.open(p, 'rt', encoding='utf-8'):
            q = l.rstrip('\n').split('\t', 1)
            if len(q) == 2: m[q[0]] = q[1]
    ov = root / 'shared/generated/redirects.overlay.tsv'
    if ov.exists():
        for l in ov.open(encoding='utf-8'):
            q = l.rstrip('\n').split('\t', 1)
            if len(q) == 2:
                if q[1] == '!': m.pop(q[0], None)
                else: m[q[0]] = q[1]
    return m

def route_map(root, proj, fam):
    m = {}; base = root / proj / 'generated/routes' / fam; ovd = root / 'shared/generated/routes-overlay' / fam
    buckets = {int(p.name[1:4]) for p in base.glob('b*.tsv.gz')}
    if ovd.exists(): buckets |= {int(p.name[1:4]) for p in ovd.glob('b*.jsonl')}
    for b in sorted(buckets):
        ov = {}
        op = ovd / f'b{b:03d}.jsonl'
        if op.exists():
            for l in op.open(encoding='utf-8'):
                if l.strip(): o = json.loads(l); ov[o['id']] = o
        rp = base / f'b{b:03d}.tsv.gz'
        if rp.exists():
            for l in gzip.open(rp, 'rt', encoding='utf-8'):
                q = l.rstrip('\n').split('\t')
                if len(q) >= 2:
                    rid, url = q[0], q[1]; lm = q[2] if len(q) > 2 else ''
                    if rid in ov:
                        o = ov.pop(rid)
                        if o.get('op') == 'delete': continue
                        url = o.get('url', url); lm = o.get('lastmod', lm)
                    m[rid] = (url, lm)
        for rid, o in ov.items():
            if o.get('op') != 'delete': m[rid] = (o.get('url', ''), o.get('lastmod', ''))
    return m

def search_map(root, fam, shard):
    p = root / 'shared/generated/search' / f'{fam}-{shard:03d}.sqlite'
    if not p.exists(): return {}
    c = sqlite3.connect(p)
    r = {x[0]: x for x in c.execute('SELECT d.id,r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text FROM docs d JOIN records r ON r.rowid=d.rid')}
    c.close(); return r

def sitemap_map(root):
    out = {}
    for p in sorted((root / 'shared/generated/sitemaps').glob('sitemap-*.xml.gz')):
        txt = gzip.open(p, 'rt', encoding='utf-8').read()
        out[p.name] = {m.group(1): (m.group(2) or '') for m in re.finditer(r'<url><loc>([^<]+)</loc>(?:<lastmod>([^<]+)</lastmod>)?</url>', txt)}
    return out

def verify(inc, nov, label):
    ctx_inc = hash_files(inc, ['works-and-authors/generated/data/compact', 'editions/generated/data/compact'])
    ctx_nov = hash_files(nov, ['works-and-authors/generated/data/compact', 'editions/generated/data/compact'])
    assert ctx_inc == ctx_nov, f'{label}: context mismatch'
    pub_inc = hash_files(inc, ['works-and-authors/public', 'editions/public'])
    pub_nov = hash_files(nov, ['works-and-authors/public', 'editions/public'])
    assert pub_inc == pub_nov, f'{label}: public output mismatch'
    assert redir_map(inc) == redir_map(nov), f'{label}: redirect mismatch'
    for proj, fam in [('works-and-authors', 'works'), ('works-and-authors', 'authors'), ('editions', 'books')]:
        assert route_map(inc, proj, fam) == route_map(nov, proj, fam), f'{label}: route {fam} mismatch'
    for fam in ['works', 'authors', 'books']:
        for s in range(8):
            assert search_map(inc, fam, s) == search_map(nov, fam, s), f'{label}: search {fam}-{s} mismatch'
    assert sitemap_map(inc) == sitemap_map(nov), f'{label}: sitemap mismatch'

def incremental(root, events, base, report):
    env = os.environ.copy(); env['NIFT_BIN'] = NIFT
    run([sys.executable, str(root / 'tools/incremental.py'), '--mode', 'agent', '--events', str(events),
         '--raw', str(base / 'octraw'), '--new-raw', str(base / 'novraw'), '--partitions', '2', '--partition', '0',
         '--workers', '2', '--redirects-dir', str(base / 'octraw'), '--report', str(report)], cwd=root, env=env)

def main():
    base = Path(tempfile.mkdtemp(prefix='olr51-autonomous-'))
    try:
        ids = make_fixture(base)
        octroot = base / 'octproj'; novroot = base / 'novproj'; incroot = base / 'incproj'
        binp = prepare(octroot, base / 'octraw', base)
        prepare(novroot, base / 'novraw', base)
        run([str(binp), 'diff', '--old', str(base / 'octraw'), '--new', str(base / 'novraw'),
             '--out', str(base / 'events.jsonl'), '--report', str(base / 'diff.json')])
        shutil.copytree(octroot, incroot, copy_function=shutil.copy2)
        incremental(incroot, base / 'events.jsonl', base, base / 'inc1.json')
        verify(incroot, novroot, 'first run')
        incremental(incroot, base / 'events.jsonl', base, base / 'inc2.json')
        verify(incroot, novroot, 'full reapply')
        partialroot = base / 'partialproj'
        shutil.copytree(octroot, partialroot, copy_function=shutil.copy2)
        lines = (base / 'events.jsonl').read_text(encoding='utf-8').splitlines()
        (base / 'events-prefix.jsonl').write_text('\n'.join(lines[:min(8, len(lines))]) + '\n', encoding='utf-8')
        incremental(partialroot, base / 'events-prefix.jsonl', base, base / 'inc-prefix.json')
        incremental(partialroot, base / 'events.jsonl', base, base / 'inc-full-after-prefix.json')
        verify(partialroot, novroot, 'prefix interrupted then full replay')
        rep = {'ok': True, 'contexts': len(ctx_inc) if (ctx_inc := hash_files(incroot, ['works-and-authors/generated/data/compact', 'editions/generated/data/compact'])) else 0,
               'public': len(hash_files(incroot, ['works-and-authors/public', 'editions/public'])),
               'routes': {f: len(route_map(incroot, p, f)) for p, f in [('works-and-authors', 'works'), ('works-and-authors', 'authors'), ('editions', 'books')]},
               'search_rows': sum(len(search_map(incroot, f, s)) for f in ['works', 'authors', 'books'] for s in range(8)),
               'reapply_exact': True, 'interrupted_replay_exact': True}
        # Negative controls: each mutation of the reconciled state must fail the
        # same independent verifier used above.
        controls = []
        def expect_detect(name, mutate):
            neg = base / ('neg-' + name)
            shutil.copytree(incroot, neg, copy_function=shutil.copy2)
            try:
                mutate(neg)
                try:
                    verify(neg, novroot, 'negative:' + name)
                except AssertionError:
                    controls.append({'name': name, 'detected': True})
                else:
                    controls.append({'name': name, 'detected': False})
            finally:
                shutil.rmtree(neg, ignore_errors=True)
        def first_context(neg):
            return next((neg / 'works-and-authors/generated/data/compact/works').rglob('*.json'))
        def m_context(neg):
            p = first_context(neg); d = json.loads(p.read_text()); d['tampered'] = True; p.write_text(json.dumps(d, ensure_ascii=False, separators=(',', ':')))
        def m_page(neg):
            p = next((neg / 'works-and-authors/public/works').rglob('*.html')); p.chmod(0o644); p.write_bytes(p.read_bytes() + b'<!--tamper-->')
        def m_missing(neg):
            p = next((neg / 'editions/public/books').rglob('*.html')); p.unlink()
        def m_stale(neg):
            p = neg / 'editions/public/books' / ids['EDEL'][-4:-1] / (ids['EDEL'] + '.html')
            p.parent.mkdir(parents=True, exist_ok=True); p.write_text('stale')
        def m_search_title(neg):
            for p in (neg / 'shared/generated/search').glob('works-*.sqlite'):
                c = sqlite3.connect(p); row = c.execute('SELECT rid FROM docs LIMIT 1').fetchone()
                if row:
                    c.execute('UPDATE records SET title=? WHERE rowid=?', ('tampered', row[0])); c.commit(); c.close(); return
                c.close()
            raise RuntimeError('no search rows')
        def m_redirect_ws(neg):
            key = next(iter(redir_map(neg)))
            ov = neg / 'shared/generated/redirects.overlay.tsv'
            ov.parent.mkdir(parents=True, exist_ok=True)
            with ov.open('a', encoding='utf-8') as f: f.write(key + '\t\t/authors/OL2A\n')
        def m_sitemap(neg):
            import gzip as gz
            p = next((neg / 'shared/generated/sitemaps').glob('sitemap-*.xml.gz'))
            txt = gz.open(p, 'rt', encoding='utf-8').read().replace('</urlset>', '<url><loc>https://openlibrary.lab.nift.dev/tampered</loc></url></urlset>')
            with gz.open(p, 'wt', encoding='utf-8') as f: f.write(txt)
        def m_route(neg):
            ov = neg / 'shared/generated/routes-overlay/books'
            ov.mkdir(parents=True, exist_ok=True)
            cur = None
            for p in ov.glob('b*.jsonl'):
                for line in p.read_text(encoding='utf-8').splitlines():
                    if line and json.loads(line).get('id') == ids['EMISS']:
                        cur = p
            if cur is None:
                raise RuntimeError('missing route overlay for control')
            with cur.open('a', encoding='utf-8') as f: f.write(json.dumps({'op':'delete','id':ids['EMISS']}) + '\n')
            wrong = 'b001.jsonl' if cur.name == 'b000.jsonl' else 'b000.jsonl'
            with (ov / wrong).open('a', encoding='utf-8') as f: f.write(json.dumps({'op':'update','id':ids['EMISS'],'url':'/books/' + ids['EMISS'],'lastmod':''}) + '\n')
        def m_placeholder_title(neg):
            for cpath in (neg / 'shared/generated/search').glob('books-*.sqlite'):
                c = sqlite3.connect(cpath); row = c.execute('SELECT rid FROM docs WHERE id=?', (ids['EMISS'],)).fetchone()
                if row:
                    c.execute('UPDATE records SET work_titles=? WHERE rowid=?', (json.dumps(['Work record OL999W']), row[0])); c.commit()
                c.close()
        def m_truncation(neg):
            for cpath in (neg / 'shared/generated/search').glob('authors-*.sqlite'):
                c = sqlite3.connect(cpath); row = c.execute('SELECT rid FROM docs LIMIT 1').fetchone()
                if row:
                    old = c.execute('SELECT text FROM records WHERE rowid=?', (row[0],)).fetchone()[0]
                    c.execute('UPDATE records SET text=? WHERE rowid=?', (old + '\ufffd', row[0])); c.commit(); c.close(); return
                c.close()
        def m_stale_search(neg):
            for cpath in (neg / 'shared/generated/search').glob('works-*.sqlite'):
                c = sqlite3.connect(cpath)
                c.execute("INSERT INTO docs(id,rid) VALUES('OLSTALE',999999)")
                c.execute("INSERT INTO records(rowid,id,family,url,title,subtitle,authors_json,subjects_json,description,publish_date,year,publishers_json,identifiers_json,work_titles,text) VALUES(999999,'OLSTALE','works','/works/OLSTALE','x','',\'[]\',\'[]\',\'\',\'\',\'\',\'[]\',\'[]\',\'\',\'\')"); c.commit(); c.close()
        for name, fn in [('missing_record', m_missing), ('incorrect_context', m_context), ('stale_rendered_page', m_page),
                         ('incorrect_search_field', m_search_title), ('stale_deleted_record', m_stale),
                         ('incorrect_redirect', m_redirect_ws), ('sitemap_tamper', m_sitemap),
                         ('missing_work_route_bucket', m_route), ('placeholder_work_title', m_placeholder_title),
                         ('utf8_truncation', m_truncation), ('stale_search_row', m_stale_search)]:
            expect_detect(name, fn)
        rep['negative_controls'] = controls
        rep['all_negative_controls_detected'] = all(x['detected'] for x in controls)
        if not rep['all_negative_controls_detected']:
            raise SystemExit('negative control not detected: ' + json.dumps(controls, indent=2))
        print(json.dumps(rep, indent=2))
    finally:
        shutil.rmtree(base, ignore_errors=True)

if __name__ == '__main__':
    main()

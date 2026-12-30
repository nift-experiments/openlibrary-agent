#!/usr/bin/env python3
import gzip,json,os,shutil,subprocess,sys,time,hashlib,sqlite3,glob
from pathlib import Path
BASE=Path('/root/r4-genuine'); OUT=Path('/root/out')
if BASE.exists(): shutil.rmtree(BASE)
BASE.mkdir(parents=True)
EVENTS=Path('/root/out/oct-nov-events.jsonl'); OCTA=Path('/data/raw-oct/ol_dump_authors_2026-10-31.txt.gz'); NOVA=Path('/data/raw/ol_dump_2026-11-30/ol_dump_authors_2026-11-30.txt.gz')
# choose author events: 2 add, 2 update, 2 delete
want={'add':2,'update':2,'delete':2}; chosen=[]; keys=set()
with open(EVENTS) as f:
 for l in f:
  op=None
  if '"family":"authors"' in l:
   e=json.loads(l)
   if e.get('family')=='authors' and e.get('op') in want and want[e['op']]>0:
    chosen.append(e); want[e['op']]-=1; keys.add(e['key'])
    if all(v==0 for v in want.values()): break
print('chosen ops',{e['op']:e['key'] for e in chosen},flush=True)
assert all(v==0 for v in want.values()), want
upd_del={e['key'] for e in chosen if e['op'] in ('update','delete')}
# collect oct raw lines for upd/del keys plus first 5 controls found in both Oct and Nov
oct_lines={}; controls=[]; ctrl_payload={}
with gzip.open(OCTA,'rt',encoding='utf-8',errors='replace') as f:
 for i,l in enumerate(f):
  p=l.rstrip('\n').split('\t',4)
  if len(p)<5: continue
  key=p[1]
  if key in upd_del:
   oct_lines[key]=l
  elif len(controls)<5 and p[0]=='/type/author':
   controls.append(key); oct_lines[key]=l; ctrl_payload[key]=p[4]
  if len(controls)>=5 and upd_del<=set(oct_lines): break
print('oct collected',len(oct_lines),'upd_del found',len(upd_del),'controls',controls,flush=True)
assert upd_del<=set(oct_lines), ('missing oct raw',upd_del-set(oct_lines))
# verify controls unchanged by finding same key in Nov raw with same payload
nov_lines={}
need=set(controls)
with gzip.open(NOVA,'rt',encoding='utf-8',errors='replace') as f:
 for l in f:
  p=l.rstrip('\n').split('\t',4)
  if len(p)>=5 and p[1] in need:
   if p[4]==ctrl_payload[p[1]]:
    nov_lines[p[1]]=l
   need.discard(p[1])
   if not need: break
controls=[k for k in controls if k in nov_lines]
print('unchanged controls verified',controls,flush=True)
assert len(controls)>=2
# helper write raw subset
def write_raw(name,author_lines):
 raw=BASE/name; raw.mkdir()
 with gzip.open(raw/'ol_dump_authors_2026-11-30.txt.gz','wt',encoding='utf-8') as f:
  for l in author_lines:
   if not l.endswith('\n'): l+='\n'
   f.write(l)
 for fam in ['works','editions','redirects','deletes']:
  with gzip.open(raw/f'ol_dump_{fam}_2026-11-30.txt.gz','wt') as f: pass
 return raw
oct_author_lines=[oct_lines[k] for k in controls]+[oct_lines[e['key']] for e in chosen if e['op'] in ('update','delete')]
nov_author_lines=[nov_lines[k] for k in controls]
def raw_line_from_event(e):
 p=e['payload']; key=e['key']; rev=str(p.get('revision',1)); lm=p.get('last_modified');
 if isinstance(lm,dict): lm=lm.get('value','')
 return f"/type/author\t{key}\t{rev}\t{lm}\t{json.dumps(p,ensure_ascii=False)}\n"
for e in chosen:
 if e['op'] in ('add','update'): nov_author_lines.append(raw_line_from_event(e))
octraw=write_raw('octraw',oct_author_lines); novraw=write_raw('novraw',nov_author_lines)
# build project helper
def build_project(tag,raw):
 dest=BASE/tag; dest.mkdir()
 subprocess.run(['tar','xzf','/root/in/ol-agent-r4.tgz','-C',str(dest)],check=True)
 root=dest/'openlibrary-agent'; (root/'.build').mkdir(parents=True,exist_ok=True)
 shutil.copy('/root/bin/ol-prepare-genuine',root/'.build/ol-prepare'); os.chmod(root/'.build/ol-prepare',0o755)
 for d in ['shared/generated','benchmarks/out','verification/out']: (root/d).mkdir(parents=True,exist_ok=True)
 env={**os.environ,'NIFT_BIN':'/root/bin/nift-4.24.0','OPENLIBRARY_RAW':str(raw)}
 t=time.perf_counter()
 p=subprocess.run([str(root/'.build/ol-prepare'),'prepare','--root',str(root),'--mode','agent','--raw',str(raw),'--projects','both','--workers','2','--bucket-workers','2'],cwd=root,capture_output=True,text=True,env=env,timeout=300)
 if p.returncode: raise SystemExit('prepare failed '+tag+' '+p.stderr[-1000:])
 for proj in ['works-and-authors','editions']:
  p=subprocess.run(['/root/bin/nift-4.24.0','build','--all'],cwd=root/proj,capture_output=True,text=True,timeout=120)
  if p.returncode: raise SystemExit('nift failed '+tag+' '+proj+' '+p.stderr[-1000:])
 p=subprocess.run(['python3',str(root/'tools/build_search.py'),'--shards','8'],cwd=root,capture_output=True,text=True,timeout=120)
 if p.returncode: raise SystemExit('search failed '+tag+' '+p.stderr[-1000:])
 p=subprocess.run(['python3',str(root/'tools/build_sitemaps.py')],cwd=root,capture_output=True,text=True,timeout=120)
 if p.returncode: raise SystemExit('sitemap failed '+tag+' '+p.stderr[-1000:])
 return root,round(time.perf_counter()-t,3)
t0=time.perf_counter(); oct_root,oct_s=build_project('oct',octraw); nov_root,nov_s=build_project('nov',novraw)
print('built oct/nov',oct_s,nov_s,flush=True)
# apply genuine November events to October baseline
ev_path=BASE/'genuine-nov-events.jsonl'; ev_path.write_text('\n'.join(json.dumps(e,ensure_ascii=False) for e in chosen)+'\n')
env={**os.environ,'NIFT_BIN':'/root/bin/nift-4.24.0'}
t=time.perf_counter()
p=subprocess.run(['python3',str(oct_root/'tools/incremental.py'),'--events',str(ev_path),'--redirects-dir',str(octraw),'--report',str(BASE/'apply-report.json')],cwd=oct_root,capture_output=True,text=True,env=env,timeout=120)
if p.returncode: raise SystemExit('incremental failed '+p.stderr[-1000:])
apply_s=round(time.perf_counter()-t,3)
print('applied',apply_s,flush=True)
# compare author contexts, pages, routes, search docs for selected keys
import json as J
def shard(x): return x[-4:-1] if len(x)>=4 else ('000'+x)[-4:-1]
controls=[x.split('/')[-1] for x in controls]
all_ids=sorted(set(controls)|{e['id'] for e in chosen}); deleted={e['id'] for e in chosen if e['op']=='delete'}
ctx_diff=[]; page_diff=[]; route_diff=[]; search_diff=[]
def ctx_path(root,id): return root/'works-and-authors/generated/data/compact/authors'/shard(id)/(id+'.json')
def page_path(root,id): return root/'works-and-authors/public/authors'/shard(id)/(id+'.html')
for id in all_ids:
 # contexts
 po=ctx_path(oct_root,id); pn=ctx_path(nov_root,id)
 if id in deleted:
  if po.exists() or pn.exists(): ctx_diff.append((id,'deleted context mismatch',po.exists(),pn.exists()))
 else:
  if not po.exists() or not pn.exists(): ctx_diff.append((id,'missing ctx',po.exists(),pn.exists()))
  else:
   a=json.load(open(po)); b=json.load(open(pn))
   if a!=b: ctx_diff.append((id,'ctx differs'))
 # pages
 po=page_path(oct_root,id); pn=page_path(nov_root,id)
 if id in deleted:
  if po.exists() or pn.exists(): page_diff.append((id,'deleted page mismatch',po.exists(),pn.exists()))
 else:
  if not po.exists() or not pn.exists(): page_diff.append((id,'missing page',po.exists(),pn.exists()))
  else:
   ha=hashlib.sha256(po.read_bytes()).hexdigest(); hb=hashlib.sha256(pn.read_bytes()).hexdigest()
   if ha!=hb: page_diff.append((id,'page hash differs',ha[:12],hb[:12]))
 # search docs direct
 def doc(root,id):
  for p in glob.glob(str(root/'shared/generated/search/authors-*.sqlite')):
   c=sqlite3.connect(p)
   row=c.execute('SELECT d.id,r.family,r.url,r.title,r.text FROM docs d JOIN records r ON r.rowid=d.rid WHERE d.id=?',(id,)).fetchone()
   c.close()
   if row: return row
  return None
 a=doc(oct_root,id); b=doc(nov_root,id)
 if a!=b: search_diff.append((id,a,b))
# route sets: compare author route lines across all files
def author_routes(root):
 base={}
 for p in sorted((root/'works-and-authors/generated/routes/authors').glob('b*.tsv.gz')):
  with gzip.open(p,'rt',encoding='utf-8') as f:
   for l in f:
    if not l.strip(): continue
    parts=l.rstrip('\n').split('\t')
    rid=parts[0]
    if rid in set(all_ids): base[rid]=(parts[1] if len(parts)>1 else '',parts[2] if len(parts)>2 else '')
 for p in sorted((root/'shared/generated/routes-overlay/authors').glob('b*.jsonl')):
  with open(p,encoding='utf-8') as f:
   for l in f:
    if not l.strip(): continue
    o=json.loads(l); rid=o.get('id')
    if rid not in set(all_ids): continue
    if o.get('op')=='delete': base.pop(rid,None)
    elif o.get('op')=='update': base[rid]=(o.get('url',''),o.get('lastmod',''))
 out={f'{rid}\t{url}\t{lm}\n' for rid,(url,lm) in base.items()}
 return out
ra=author_routes(oct_root); rb=author_routes(nov_root)
if ra!=rb: route_diff.append(('route-set-diff',sorted(ra-rb),sorted(rb-ra)))
rep={'selected_events':{e['op']:[] for e in chosen},'controls':controls,'deleted':sorted(deleted),'build_seconds':{'october_baseline':oct_s,'november_baseline':nov_s},'apply_seconds':apply_s,
     'contexts_compared':len(all_ids),'pages_compared':len(all_ids),'search_docs_compared':len(all_ids),'context_mismatches':ctx_diff,'page_mismatches':page_diff,'route_mismatches':route_diff,'search_mismatches':search_diff}
for e in chosen: rep['selected_events'][e['op']].append(e['id'])
rep['ok']=not any([ctx_diff,page_diff,route_diff,search_diff])
(OUT/'r4-genuine-reconciliation.json').write_text(json.dumps(rep,indent=2)+'\n')
print(json.dumps(rep,indent=2),flush=True)
sys.exit(0 if rep['ok'] else 1)

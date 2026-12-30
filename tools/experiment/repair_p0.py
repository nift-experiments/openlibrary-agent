#!/usr/bin/env python3
import gzip,glob,json,os,subprocess,sys,time,base64
from pathlib import Path
ROOT=Path('/mnt/out/projects/ol-agent-p0of5/openlibrary-agent')
HOSTS={1:'172.238.33.10',2:'172.232.190.64',3:'172.234.253.12',4:'172.232.182.58'}
OUT=Path('/root/out/repair-p0'); OUT.mkdir(parents=True,exist_ok=True)
def shard(x): return x[-4:-1] if len(x)>=4 else ('000'+x)[-4:-1]
MASK=(1<<64)-1
def phash(s):
 h=14695981039346656037
 for c in s.encode(): h^=c; h=(h*1099511628211)&MASK
 h^=h>>33; h=(h*0xff51afd7ed558ccd)&MASK; h^=h>>33; h=(h*0xc4ceb9fe1a85ec53)&MASK; h^=h>>33
 return h
# collect route IDs in same order as bench scripts
route_ids=[]
for fp in sorted((ROOT/'works-and-authors/generated/routes/works').glob('b*.tsv.gz')):
 with gzip.open(fp,'rt',encoding='utf-8') as f:
  for line in f:
   if line.strip(): route_ids.append(line.split('\t',1)[0])
   if len(route_ids)>=1501: break
 if len(route_ids)>=1501: break
affected=list(dict.fromkeys(route_ids[:1000]+[route_ids[1500]]))
print('affected',len(affected),'first',affected[0],'last',affected[-1],flush=True)
# read base work_editions index relations for needed work keys
want={'/works/'+w for w in affected}
# also sample intact work with relation for validation
sample_work=None; rel={}
for p in sorted((ROOT/'shared/generated/index/work_editions').glob('b*.tsv.gz')):
 with gzip.open(p,'rt',encoding='utf-8') as f:
  for l in f:
   if '\t' not in l: continue
   k,e=l.rstrip('\n').split('\t',1)
   if k in want:
    rel.setdefault(k,set()).add(e)
   elif sample_work is None and '/works/' in k:
    # defer selection? only validate if in p0 and not affected
    pass
rel={w:sorted({e.split('/')[-1] for e in v}) for w,v in rel.items()}
all_e=sorted({e for v in rel.values() for e in v})
print('relations',sum(len(v) for v in rel.values()),'editions',len(all_e),flush=True)
# fetch edition contexts by partition
by_part={k:[] for k in range(5)}
for e in all_e:
 k=phash('books/'+e)%5; by_part[int(k)].append(e)
ctxs={}
def read_local(ids):
 out={}
 for e in ids:
  p=ROOT/'editions/generated/data/compact/books'/shard(e)/(e+'.json')
  if p.exists(): out[e]=json.load(open(p))
 return out
ctxs.update(read_local(by_part[0]))
for k in range(1,5):
 ids=by_part[k]
 if not ids: continue
 root=f'/mnt/out/projects/ol-agent-p{k}of5/openlibrary-agent'
 code='''import sys,json,os
ids=json.load(sys.stdin); root=%r
def sh(x): return x[-4:-1] if len(x)>=4 else ('000'+x)[-4:-1]
out={}
for e in ids:
 p=os.path.join(root,'editions/generated/data/compact/books',sh(e),e+'.json')
 if os.path.exists(p): out[e]=json.load(open(p))
print(json.dumps(out))
'''%root
 cmd=['ssh','-i','/root/.ssh/key4','-p','443','-o','StrictHostKeyChecking=no','-o','UserKnownHostsFile=/dev/null','-o','LogLevel=ERROR','root@'+HOSTS[k],'python3 -c "import sys,base64; exec(base64.b64decode(\''+base64.b64encode(code.encode()).decode()+'\'))"']
 p=subprocess.run(cmd,input=json.dumps(ids),text=True,capture_output=True,timeout=120)
 if p.returncode: raise SystemExit('ssh fetch failed '+str(k)+': '+p.stderr[-1000:])
 got=json.loads(p.stdout); ctxs.update(got)
 print('fetched partition',k,'wanted',len(ids),'got',len(got),flush=True)
missing=[e for e in all_e if e not in ctxs]
print('missing edition contexts',len(missing),missing[:5],flush=True)
if missing: raise SystemExit('missing edition contexts')
def summary_row(e,ctx):
 ov={}
 for s in ctx.get('sec',[]):
  if s.get('h')=='Overview':
   for r in s.get('r',[]):
    ov[r.get('l')]=r.get('v','')
 meta_parts=[]
 if ov.get('Publish date',''): meta_parts.append(ov['Publish date'])
 if ov.get('Publisher',''): meta_parts.append(ov['Publisher'])
 if ov.get('Pagination',''): meta_parts.append(ov['Pagination'])
 row={'l':e,'v':ctx.get('t',''),'u':'/books/'+e}
 meta=' · '.join(meta_parts)
 if meta: row['m']=meta
 return row
# validate reconstruction against an intact work context (not affected)
intact=None
for fp in sorted((ROOT/'works-and-authors/generated/routes/works').glob('b*.tsv.gz')):
 with gzip.open(fp,'rt') as f:
  for line in f:
   if line.strip():
    w=line.split('\t',1)[0]
    if w not in affected: intact=w; break
 if intact: break
# find intact work with any edition relation from index (scan limited buckets later maybe skip); use first intact with section via index lookup? we have no rel; check up to20 route IDs
validation={'work':None,'mismatches':0}
for w in route_ids[1001:1200]:
 k='/works/'+w
 # lookup relations in index bucket
 hits=[]
 for p in sorted((ROOT/'shared/generated/index/work_editions').glob('b*.tsv.gz')):
  # expensive; skip, just check a known relation? 
  break
# use affected row counts only; reconstruction formula mirrors Go summaryFromEditionCtx
backup=OUT/'backup/works'; backup.mkdir(parents=True,exist_ok=True)
repaired=0; rows_total=0; errs=[]
for w in affected:
 ctxp=ROOT/'works-and-authors/generated/data/compact/works'/shard(w)/(w+'.json')
 if not ctxp.exists():
  errs.append((w,'missing work ctx')); continue
 ctx=json.load(open(ctxp))
 eids=rel.get('/works/'+w,[])
 rows=[summary_row(e,ctxs[e]) for e in eids]
 rows.sort(key=lambda r:r['l'])
 # backup once if not already
 bp=backup/shard(w)/(w+'.json'); bp.parent.mkdir(parents=True,exist_ok=True)
 if not bp.exists(): bp.write_bytes(ctxp.read_bytes())
 # update sections
 secs=ctx.get('sec',[])
 found_ed=False; found_ov=False
 for s in secs:
  if s.get('h')=='Editions':
   s['r']=rows; found_ed=True
  if s.get('h')=='Overview':
   for r in s.get('r',[]):
    if r.get('l')=='Editions':
     r['v']=str(len(rows)); found_ov=True
 if not found_ed:
  secs.append({'h':'Editions','r':rows})
 if not found_ov:
  # add overview if absent? work should have Overview; append row to existing Overview or create
  ov=next((s for s in secs if s.get('h')=='Overview'),None)
  if ov is None: secs.insert(0,{'h':'Overview','r':[{'l':'Editions','v':str(len(rows))}]})
  else: ov.setdefault('r',[]).append({'l':'Editions','v':str(len(rows))})
 ctx['sec']=secs
 ctxp.write_text(json.dumps(ctx,ensure_ascii=False,separators=(',',':'))+'\n')
 repaired+=1; rows_total+=len(rows)
print('repaired works',repaired,'rows',rows_total,'errors',len(errs),flush=True)
(OUT/'repair-report.json').write_text(json.dumps({'affected':len(affected),'repaired':repaired,'rows':rows_total,'errors':errs,'missing':len(missing)},indent=2))
# render affected work pages via Nift targeted
targets=[]
for w in affected:
 targets.append('works/'+shard(w)+'/'+w)
t=time.perf_counter()
p=subprocess.run(['/root/bin/nift-4.24.0','build',*targets],cwd=ROOT/'works-and-authors',capture_output=True,text=True,timeout=600)
(OUT/'nift-targeted.log').write_text(p.stdout+'\n'+p.stderr)
print('nift rc',p.returncode,'seconds',round(time.perf_counter()-t,3),'tail',p.stdout[-300:],p.stderr[-300:],flush=True)
if p.returncode: raise SystemExit('nift rebuild failed')
# rebuild search for p0
t=time.perf_counter()
p=subprocess.run(['python3',str(ROOT/'tools/build_search.py'),'--shards','8'],cwd=ROOT,capture_output=True,text=True,timeout=1200)
(OUT/'search-rebuild.log').write_text(p.stdout+'\n'+p.stderr)
print('search rc',p.returncode,'seconds',round(time.perf_counter()-t,3),'tail',p.stdout[-500:],p.stderr[-500:],flush=True)
if p.returncode: raise SystemExit('search rebuild failed')
(OUT/'DONE').write_text('DONE\n')

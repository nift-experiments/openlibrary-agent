#!/usr/bin/env python3
import json,re,sqlite3,glob,os,sys,time,hashlib,gzip
from pathlib import Path
ROOT=Path('/mnt/out/projects/oct-inc/openlibrary-agent')
INCCTX=Path('/mnt/incctx/oct')
CLEAN_SEARCH=Path('/mnt/out/search-nov-work'); INC_SEARCH=Path('/mnt/out/search-oct-work')
sys.path.insert(0,str(ROOT/'tools')); import search_lib as sl
def fnv64a(s):
 h=0xcbf29ce484222325
 for b in s.encode(): h^=b; h=(h*0x100000001b3)&0xFFFFFFFFFFFFFFFF
 return h
def hbucket(k,n=256): return fnv64a(k)%n
def year_of(s):
 m=re.search(r'(\d{4})',s or ''); return m.group(1) if m else ''
def row_from_ctx(id,ctx,fam):
 title=ctx.get('t',''); subtitle=('' if fam=='authors' else ctx.get('st',''))
 authors=[a.get('n','') for a in ctx.get('au',[])]; subjects=[]; pubs=[]; idmap={}; wt=[]; desc_sec=notes=bio=''; pdate=''; lm=''
 for sec in ctx.get('sec',[]):
  h=sec.get('h',''); rows=sec.get('r',[])
  if h=='Overview':
   for r in rows:
    l=r.get('l',''); v=r.get('v','')
    if l in ('Publish date','First published','Birth date'): pdate=v
    elif l=='Publisher' and v: pubs=v.split(', ')
    elif l=='Personal name' and fam=='authors': subtitle=v
  elif h in ('Subjects','Subjects and classifications'):
   for r in rows:
    v=r.get('v','')
    if v and not v.startswith('{"'): subjects.append(v)
  elif h=='Alternate names':
   for r in rows:
    v=r.get('v','')
    if v: subjects.append(v)
  elif h=='Description':
   for r in rows:
    v=r.get('v','')
    if v: desc_sec+=(('\n' if desc_sec else '')+v)
  elif h=='Notes':
   for r in rows:
    v=r.get('v','')
    if v: notes+=(('\n' if notes else '')+v)
  elif h=='Biography':
   for r in rows:
    v=r.get('v','')
    if v: bio+=(('\n' if bio else '')+v)
  elif h in ('Editions','Works'):
   for r in rows:
    u=r.get('u','')
    if not (u.startswith('/books/') or u.startswith('/works/')): continue
    v=r.get('v','')
    if fam=='works' and len(wt)>=50: break
    if v: wt.append(v)
  elif h=='Identifiers':
   for r in rows:
    l=r.get('l',''); v=r.get('v','')
    if l: idmap[l.lower().replace(' ','_')]=v.replace(', ',' ')
  elif h=='Links and identifiers':
   for r in rows:
    l=r.get('l',''); v=r.get('v',''); u=r.get('u','')
    if fam=='authors':
     if l and (u=='' or l=='Wikidata'): idmap[l.lower().replace(' ','_')]=v.replace(', ',' ')
    elif l: idmap[l.lower().replace(' ','_')]=v.replace(', ',' ')
  elif h=='Link and identifiers':
   for r in rows:
    l=r.get('l',''); v=r.get('v','')
    if l: idmap[l.lower().replace(' ','_')]=v.replace(', ',' ')
  elif h=='Provenance':
   for r in rows:
    if r.get('l')=='Last modified': lm=r.get('v','')
 desc=desc_sec or bio or notes
 if len(desc)>4000: desc=desc[:4000]
 ids=[f'{k}:{idmap[k]}' for k in sorted(idmap)]
 text=' '.join([title,subtitle,desc,' '.join(subjects),' '.join(authors),' '.join(pubs),' '.join(wt),' '.join(ids)])
 if len(text)>12000: text=text[:12000]
 return {'id':id,'family':fam,'url':'/'+fam+'/'+id,'title':title,'subtitle':subtitle,'authors':authors,'subjects':subjects,'description':desc,'publish_date':pdate,'year':year_of(pdate),'publishers':pubs,'identifiers':ids,'work_titles':wt,'last_modified':lm,'text':text}
def ctx_for(fam,id):
 if fam=='books': p=INCCTX/'ed/data/compact/books'/id[-4:-1]/(id+'.json')
 else: p=INCCTX/'wa/data/compact'/fam/id[-4:-1]/(id+'.json')
 return json.loads(p.read_bytes())
def bucket_for(fam,id,ctx):
 if fam in ('works','authors'): return hbucket('/'+fam+'/'+id)
 sec=None
 for s in ctx.get('sec',[]):
  if s.get('h')=='Works': sec=s; break
 if sec:
  for r in sec.get('r',[]):
   u=r.get('u','')
   if u.startswith('/works/'): return hbucket('/works/'+u.split('/')[-1])
   l=r.get('l','')
   if re.match(r'^OL\d+W$',l): return hbucket('/works/'+l)
 return hbucket('/books/'+id)
# ---------- A redirects ----------
t0=time.time()
def resolve(direct,key):
 cur=key; seen=set()
 for _ in range(65):
  nxt=direct.get(cur)
  if nxt is None: return cur
  if nxt=='' or cur in seen: return None
  seen.add(cur); cur=nxt
 return None
direct={}
with gzip.open('/mnt/out/raw/oct_named/ol_dump_redirects_2026-11-30.txt.gz','rt') as f:
 for l in f:
  parts=l.rstrip('\n').split('\t',4)
  if len(parts)<5: continue
  r=json.loads(parts[4]); loc=r.get('location','')
  if loc: direct[parts[1]]=loc
with open('/mnt/out/events/oct-nov-events.jsonl') as f:
 evred=0
 for l in f:
  if '"family":"redirect"' not in l: continue
  e=json.loads(l); evred+=1
  if e.get('op')=='redirect': direct[e['key']]=e.get('redirect_to','')
  elif e.get('op')=='unredirect': direct.pop(e['key'],None)
final={}
for k in direct:
 t=resolve(direct,k)
 if t and t!=k: final[k]='/'+(t.lstrip('/'))
base={}
with gzip.open(ROOT/'shared/generated/redirects.tsv.gz','rt') as f:
 for l in f:
  p=l.rstrip('\n').split('\t',2)
  if len(p)>=2 and p[0]!=p[1]: base[p[0]]=p[1]
ops=[]
for k in sorted(set(base)|set(final)):
 if k in final:
  if base.get(k)!=final[k]: ops.append(f'{k}\t{final[k]}\n')
 else: ops.append(f'{k}\t!\n')
(ROOT/'shared/generated/redirects.overlay.tsv').write_text(''.join(ops))
print('redirects',len(base),len(final),'ops',len(ops),'ev',evred,'sec',round(time.time()-t0,2),flush=True)
# ---------- B route overlays ----------
t0=time.time(); ovdir=ROOT/'shared/generated/routes-overlay'
if ovdir.exists():
 for p in ovdir.rglob('*'):
  if p.is_file(): p.unlink()
handles={}
def wline(fam,b,line):
 key=(fam,b)
 h=handles.get(key)
 if h is None:
  p=ovdir/fam/f'b{b:03d}.jsonl'; p.parent.mkdir(parents=True,exist_ok=True)
  h=open(p,'a',encoding='utf-8'); handles[key]=h
 h.write(line+'\n')
tgtdir=ROOT/'.tmp-apply'
seen_extra=set()
with open(tgtdir/'search-rows.jsonl') as f:
 for l in f:
  if not l.strip(): continue
  row=json.loads(l); fam=row['family']; id=row['id']; ctx=ctx_for(fam,id); b=bucket_for(fam,id,ctx)
  if row.get('old_route_bucket') is not None and int(row['old_route_bucket'])!=b:
   wline(fam,int(row['old_route_bucket']),json.dumps({'op':'delete','id':id}))
  wline(fam,b,json.dumps({'op':'update','id':id,'url':row.get('url','/'+fam+'/'+id),'lastmod':row.get('last_modified','')}))
# missed 257 edition records were not in apply search rows; route base existed? author redirect doesn't change route; ensure update present? clean route base already in Oct route? record unchanged; no overlay needed. Work diff same. skip.
with open(tgtdir/'search-deletes.jsonl') as f:
 for l in f:
  if not l.strip(): continue
  row=json.loads(l); fam=row['family']; id=row['id']; b=int(row.get('bucket',0))
  wline(fam,b,json.dumps({'op':'delete','id':id}))
for h in handles.values(): h.close()
print('routes overlay done sec',round(time.time()-t0,2),flush=True)

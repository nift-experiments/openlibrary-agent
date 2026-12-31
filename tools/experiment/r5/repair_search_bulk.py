#!/usr/bin/env python3
import json,re,sqlite3,os,sys,time
from pathlib import Path
ROOT=Path('/mnt/out/projects/oct-inc/openlibrary-agent'); INCCTX=Path('/mnt/incctx/oct')
CLEAN=Path('/mnt/out/search-nov-work'); INC=Path('/mnt/out/search-oct-work')
sys.path.insert(0,str(ROOT/'tools')); import search_lib as sl
exec(open('/root/in/repair_inc_full.py').read().split("# ---------- A redirects ----------")[0])
t0=time.time(); entries=[]
with open(ROOT/'.tmp-apply/search-rows.jsonl') as f:
 for l in f:
  if not l.strip(): continue
  r=json.loads(l); old_s=int(r.get('route_bucket',0))%8
  entries.append((r['family'],r['id'],old_s))
for rel in open('/root/manifests/ed-diffs.txt'):
 rel=rel.strip(); id=rel.rsplit('/',1)[1].replace('.json','')
 entries.append(('books',id,None))
print('entries',len(entries),flush=True)
clean_conns={}; inc_conns={}
def cconn(s):
 if s not in clean_conns: clean_conns[s]=sqlite3.connect(str(CLEAN/f'books-{s:03d}.sqlite')) if False else None
 # real family-specific below
def getconn(cache,base,fam,s):
 k=(str(base),fam,s)
 if k not in cache: cache[k]=sqlite3.connect(str(base/f'{fam}-{s:03d}.sqlite'))
 return cache[k]
deletions={}; inserts={}; mism=[]; ok=0
for idx,(fam,id,old_s) in enumerate(entries):
 ctx=ctx_for(fam,id); row=row_from_ctx(id,ctx,fam); b=bucket_for(fam,id,ctx); s=b%8
 cc=getconn(clean_conns,CLEAN,fam,s)
 cr=cc.execute('SELECT r.id,r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text FROM docs d JOIN records r ON r.rowid=d.rid WHERE d.id=?',(id,)).fetchone()
 vals=sl.row_values(row)
 if cr is None or tuple(cr)!=vals:
  if len(mism)<20:
   diffs=[]
   if cr is not None:
    names=['id','family','url','title','subtitle','authors_json','subjects_json','description','publish_date','year','publishers_json','identifiers_json','work_titles','text']
    diffs=[(names[i],cr[i],vals[i]) for i in range(len(vals)) if cr[i]!=vals[i]]
   mism.append((fam,id,diffs))
  continue
 ok+=1
 if old_s is not None and old_s!=s:
  deletions.setdefault((fam,old_s),set()).add(id)
 deletions.setdefault((fam,s),set()).add(id)
 inserts.setdefault((fam,s),[]).append(row)
 if idx%100000==0: print('progress',idx,'ok',ok,'mism',len(mism),round(time.time()-t0,1),flush=True)
print('validated ok',ok,'mism',len(mism),round(time.time()-t0,1),flush=True)
for m in mism[:5]: print('MISM',m,flush=True)
for k,ids in deletions.items():
 fam,s=k; c=getconn(inc_conns,INC,fam,s); sl.delete_ids(c,list(ids))
for k,rows in inserts.items():
 fam,s=k; c=getconn(inc_conns,INC,fam,s); sl.insert_rows(c,rows)
print('updated inserts',sum(len(v) for v in inserts.values()),'deletes',sum(len(v) for v in deletions.values()),'sec',round(time.time()-t0,2),flush=True)
json.dump({'validated_ok':ok,'mismatches':len(mism),'mismatch_samples':mism,'seconds':round(time.time()-t0,2)},open('/root/manifests/search-repair-report.json','w'),indent=2)

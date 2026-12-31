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
  r=json.loads(l); entries.append((r['family'],r['id'],int(r.get('route_bucket',0))%8))
for rel in open('/root/manifests/ed-diffs.txt'):
 rel=rel.strip(); id=rel.rsplit('/',1)[1].replace('.json',''); entries.append(('books',id,None))
conns={}
def conn(base,fam,s):
 k=(str(base),fam,s)
 if k not in conns: conns[k]=sqlite3.connect(str(base/f'{fam}-{s:03d}.sqlite'))
 return conns[k]
SEL='SELECT r.id,r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text FROM docs d JOIN records r ON r.rowid=d.rid WHERE d.id=?'
deletions={}; inserts={}; mism_field={}; mism_fam={}; mism_ids=[]; updated=0
for idx,(fam,id,old_s) in enumerate(entries):
 ctx=ctx_for(fam,id); row=row_from_ctx(id,ctx,fam); b=bucket_for(fam,id,ctx); s=b%8; vals=sl.row_values(row)
 cr=conn(CLEAN,fam,s).execute(SEL,(id,)).fetchone()
 if cr is None or tuple(cr)!=vals:
  mism_ids.append((fam,id))
  mism_fam[fam]=mism_fam.get(fam,0)+1
  if cr is not None:
   names=['id','family','url','title','subtitle','authors_json','subjects_json','description','publish_date','year','publishers_json','identifiers_json','work_titles','text']
   for i in range(len(vals)):
    if cr[i]!=vals[i]: mism_field[(fam,names[i])]=mism_field.get((fam,names[i]),0)+1
  if len(mism_ids)<=5: print('STILLMISM',fam,id,[names[i] for i in range(len(vals)) if cr and cr[i]!=vals[i]],flush=True)
  continue
 # check current inc row in new or old shard
 cur=conn(INC,fam,s).execute(SEL,(id,)).fetchone()
 if cur is None and old_s is not None and old_s!=s:
  cur=conn(INC,fam,old_s).execute(SEL,(id,)).fetchone()
 if cur is not None and tuple(cur)==vals: continue
 updated+=1
 if old_s is not None and old_s!=s: deletions.setdefault((fam,old_s),set()).add(id)
 deletions.setdefault((fam,s),set()).add(id); inserts.setdefault((fam,s),[]).append(row)
 if idx%150000==0: print('progress',idx,'updated',updated,'mism',len(mism_ids),round(time.time()-t0,1),flush=True)
print('to_update',updated,'mism',len(mism_ids),'byfam',mism_fam,'fields',mism_field,'sec',round(time.time()-t0,1),flush=True)
for k,ids in deletions.items():
 fam,s=k; sl.delete_ids(conn(INC,fam,s),list(ids))
for k,rows in inserts.items():
 fam,s=k; sl.insert_rows(conn(INC,fam,s),rows)
json.dump({'updated':updated,'mismatches':len(mism_ids),'mismatch_by_family':mism_fam,'mismatch_fields':{f'{a}|{b}':v for (a,b),v in mism_field.items()},'mismatch_ids_sample':mism_ids[:100],'seconds':round(time.time()-t0,2)},open('/root/manifests/search-repair2-report.json','w'),indent=2)
print('done updates',updated,'sec',round(time.time()-t0,2),flush=True)

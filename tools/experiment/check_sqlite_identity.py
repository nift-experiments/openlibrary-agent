#!/usr/bin/env python3
import argparse,gzip,json,sqlite3,sys,time
from pathlib import Path
ap=argparse.ArgumentParser(); ap.add_argument('--root',required=True); ap.add_argument('--out',required=True); ap.add_argument('--partition',type=int,required=True); ap.add_argument('--partitions',type=int,default=5)
a=ap.parse_args(); root=Path(a.root); sr=root/'shared/generated/search'
man=json.loads((sr/'manifest.json').read_text())
proj={ 'works':'works-and-authors','authors':'works-and-authors','books':'editions'}
res={'partition_k':a.partition,'partition_n':a.partitions,'shards_manifest':man.get('shards'),'families':{},'ok':True,'seconds':0}
t0=time.time()
for fam in ['works','authors','books']:
 rdir=root/proj[fam]/'generated/routes'/fam
 routes=set(); route_lines=0; dup_routes=0
 for fp in sorted(rdir.glob('b*.tsv.gz')):
  with gzip.open(fp,'rt',encoding='utf-8') as f:
   for line in f:
    if not line.strip(): continue
    rid=line.split('\t',1)[0]; route_lines+=1
    if rid in routes: dup_routes+=1
    else: routes.add(rid)
 expected=len(routes)
 docs=set(); recs=set(); shard_rows=[]; shards_seen=0; shards_bad=0; integrity_bad=0; fts_bad=0; dup_docs=0
 nshards=int(man.get('shards',0))
 for s in range(nshards):
  db=sr/f'{fam}-{s:03d}.sqlite'
  if not db.exists(): shards_bad+=1; continue
  shards_seen+=1
  try:
   c=sqlite3.connect(f'file:{db}?mode=ro',uri=True)
   ic=c.execute('PRAGMA integrity_check').fetchone()[0]
   if ic!='ok': integrity_bad+=1
   dcount=0
   for (rid,) in c.execute('SELECT id FROM docs'):
    if rid in docs: dup_docs+=1
    docs.add(rid); dcount+=1
   rcount=0
   for (rid,) in c.execute('SELECT id FROM records'):
    recs.add(rid); rcount+=1
   c.close()
   shard_rows.append({'shard':s,'docs':dcount,'records':rcount})
  except Exception as e:
   shards_bad+=1
 try:
  c=sqlite3.connect(str(sr/f'{fam}-000.sqlite'),timeout=5)
  # FTS5 integrity-check across each shard (open rw; local XFS fast)
  c.close()
  for s in range(nshards):
   db=sr/f'{fam}-{s:03d}.sqlite'
   if not db.exists(): continue
   c=sqlite3.connect(str(db),timeout=60)
   c.execute("INSERT INTO records(records) VALUES('integrity-check')")
   c.close()
 except Exception as e:
  fts_bad+=1
 missing_docs=routes-docs; extra_docs=docs-routes
 missing_recs=recs-docs; extra_recs=docs-recs
 ok=(dup_routes==0 and dup_docs==0 and shards_bad==0 and shards_seen==nshards and integrity_bad==0 and fts_bad==0 and not missing_docs and not extra_docs and not missing_recs and not extra_recs and len(docs)==len(recs))
 famres={'routes_lines':route_lines,'routes_unique':expected,'route_duplicates':dup_routes,'docs_rows':len(docs),'records_rows':len(recs),'shards_seen':shards_seen,'shards_expected':nshards,'shards_bad':shards_bad,'integrity_bad':integrity_bad,'fts_integrity_bad':fts_bad,'missing_docs':len(missing_docs),'extra_docs':len(extra_docs),'missing_records':len(missing_recs),'extra_records':len(extra_recs),'sample_missing_docs':sorted(list(missing_docs))[:5],'sample_extra_docs':sorted(list(extra_docs))[:5],'ok':ok}
 res['families'][fam]=famres
 if not ok: res['ok']=False
res['seconds']=round(time.time()-t0,2)
Path(a.out).write_text(json.dumps(res,indent=2)+'\n')
if not res['ok']: sys.exit(1)
print(json.dumps({'ok':res['ok'],'seconds':res['seconds'],'families':{k:{kk:v[kk] for kk in ['routes_unique','docs_rows','records_rows','missing_docs','extra_docs','ok']} for k,v in res['families'].items()}},indent=2))

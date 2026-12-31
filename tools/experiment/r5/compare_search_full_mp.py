#!/usr/bin/env python3
import sqlite3,time,json,multiprocessing as mp
from pathlib import Path
INC=Path('/mnt/out/search-oct-work'); CLEAN=Path('/mnt/out/search-nov-work')
COLS='d.id,r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text'
def task(args):
 fam,sh=args
 a=sqlite3.connect(str(INC/f'{fam}-{sh:03d}.sqlite')); b=sqlite3.connect(str(CLEAN/f'{fam}-{sh:03d}.sqlite'))
 qa=a.execute(f'SELECT {COLS} FROM docs d JOIN records r ON r.rowid=d.rid ORDER BY d.id'); qb=b.execute(f'SELECT {COLS} FROM docs d JOIN records r ON r.rowid=d.rid ORDER BY d.id')
 ra=qa.fetchone(); rb=qb.fetchone(); n=0; miss=extra=diff=0; samples=[]
 while ra is not None or rb is not None:
  if ra is not None and (rb is None or ra[0]<rb[0]):
   extra+=1; ra=qa.fetchone(); continue
  if rb is not None and (ra is None or rb[0]<ra[0]):
   miss+=1; rb=qb.fetchone(); continue
  n+=1
  if ra!=rb:
   diff+=1
   if len(samples)<3: samples.append(ra[0])
  ra=qa.fetchone(); rb=qb.fetchone()
 a.close(); b.close()
 return {'family':fam,'shard':sh,'rows':n,'missing':miss,'extra':extra,'different':diff,'samples':samples,'ok':miss==0 and extra==0 and diff==0}
if __name__=='__main__':
 t=time.time(); tasks=[(f,s) for f in ['works','authors','books'] for s in range(8)]
 with mp.Pool(4) as pool: res=pool.map(task,tasks)
 out={'rows':sum(r['rows'] for r in res),'missing':sum(r['missing'] for r in res),'extra':sum(r['extra'] for r in res),'different':sum(r['different'] for r in res),'ok':all(r['ok'] for r in res),'shards':res,'seconds':round(time.time()-t,2)}
 print(json.dumps({k:v for k,v in out.items() if k!='shards'},indent=2)); Path('/mnt/out/logs/verify-search-full.json').write_text(json.dumps(out,indent=2))

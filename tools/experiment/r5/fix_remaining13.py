#!/usr/bin/env python3
import json,sqlite3,sys
from pathlib import Path
ROOT=Path('/mnt/out/projects/oct-inc/openlibrary-agent'); CLEAN=Path('/mnt/out/search-nov-work'); INC=Path('/mnt/out/search-oct-work')
ns={}; exec(open('/root/in/fix_search_raw.py').read().split("mism=json.load")[0],ns)
rawrow=ns['rawrow']; ctx_for=ns['ctx_for']; bucket_for=ns['bucket_for']; load_hits=ns['load_hits']; sl=ns['sl']
rem=json.load(open('/root/manifests/search-repair3-report.json'))['remaining_sample']
maps={'works':load_hits('works','/root/manifests/raw-hits-works.txt','works'),'books':load_hits('books','/root/manifests/raw-hits-books.txt','books'),'authors':load_hits('authors','/root/manifests/raw-hits-authors.txt','authors')}
upd={}; dels={}; ok=0; bad=[]
for fam,id in rem:
 ctx=ctx_for(fam,id); row=rawrow(fam,id,maps[fam][id],ctx); b=bucket_for(fam,id,ctx); s=b%8; vals=sl.row_values(row)
 cc=sqlite3.connect(str(CLEAN/f'{fam}-{s:03d}.sqlite')); cr=cc.execute('SELECT r.id,r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text FROM docs d JOIN records r ON r.rowid=d.rid WHERE d.id=?',(id,)).fetchone(); cc.close()
 if cr is None or tuple(cr)!=vals:
  bad.append((fam,id,[(i,cr[i] if cr else None,vals[i]) for i in range(len(vals)) if not cr or cr[i]!=vals[i]])); continue
 upd.setdefault((fam,s),[]).append(row); dels.setdefault((fam,s),set()).add(id); ok+=1
for (fam,s),ids in dels.items():
 c=sqlite3.connect(str(INC/f'{fam}-{s:03d}.sqlite')); sl.delete_ids(c,list(ids))
for (fam,s),rows in upd.items():
 c=sqlite3.connect(str(INC/f'{fam}-{s:03d}.sqlite')); sl.insert_rows(c,rows)
print('fixed',ok,'bad',len(bad))
for b in bad[:10]: print(b[0],b[1],[(x[0],str(x[1])[:80],str(x[2])[:80]) for x in b[2]])

#!/usr/bin/env python3
import sys,json,re,sqlite3
from pathlib import Path
ROOT=Path('/mnt/out/projects/oct-inc/openlibrary-agent')
sys.path.insert(0,str(ROOT/'tools')); import search_lib as sl
CLEAN=Path('/mnt/out/search-nov-work'); INC=Path('/mnt/out/search-oct-work')
ids=[]
for l in open('/root/manifests/ed-diffs.txt'):
 rel=l.strip(); ids.append(rel.rsplit('/',1)[1].replace('.json',''))
def year_of(s):
 m=re.search(r'(\d{4})',s or ''); return m.group(1) if m else ''
def row_from_ctx(id,ctx):
 title=ctx.get('t',''); subtitle=ctx.get('st',''); authors=[]; subjects=[]; pubs=[]; idsx=[]; wt=[]; desc=''; pdate=''; lm=''
 for a in ctx.get('au',[]): authors.append(a.get('n',''))
 for sec in ctx.get('sec',[]):
  h=sec.get('h',''); rows=sec.get('r',[])
  if h=='Overview':
   for r in rows:
    l=r.get('l',''); v=r.get('v','')
    if l=='Description' and not desc: desc=v
    elif l in ('Publish date','First published','Birth date'): pdate=v
    elif l=='Publisher' and v: pubs=v.split(', ')
  elif h in ('Subjects','Subjects and classifications'):
   for r in rows:
    v=r.get('v','');
    if v: subjects.append(v)
  elif h=='Alternate names':
   for r in rows:
    v=r.get('v','');
    if v: subjects.append(v)
  elif h in ('Description','Biography','Notes'):
   for r in rows:
    v=r.get('v','');
    if v: desc=(desc+'\n'+v) if desc else v
  elif h in ('Editions','Works'):
   for r in rows:
    u=r.get('u','');
    if not (u.startswith('/books/') or u.startswith('/works/')): continue
    v=r.get('v','');
    if v: wt.append(v)
  elif h in ('Identifiers','Links and identifiers'):
   for r in rows:
    l=r.get('l',''); v=r.get('v','')
    if l: idsx.append(l+':'+v)
    elif v: idsx.append(v)
  elif h=='Link and identifiers':
   for r in rows: idsx.append(r.get('l','')+':'+r.get('v',''))
  elif h=='Provenance':
   for r in rows:
    if r.get('l')=='Last modified': lm=r.get('v','')
 if len(desc)>4000: desc=desc[:4000]
 text=' '.join([title,subtitle,desc,' '.join(subjects),' '.join(authors),' '.join(pubs),' '.join(wt),' '.join(idsx)])
 if len(text)>12000: text=text[:12000]
 return {'id':id,'family':'books','url':'/books/'+id,'title':title,'subtitle':subtitle,'authors':authors,'subjects':subjects,'description':desc,'publish_date':pdate,'year':year_of(pdate),'publishers':pubs,'identifiers':idsx,'work_titles':wt,'last_modified':lm,'text':text}
cols=['family','url','title','subtitle','authors_json','subjects_json','description','publish_date','year','publishers_json','identifiers_json','work_titles','text']
def fetch(dbdir,id):
 for s in range(8):
  p=dbdir/f'books-{s:03d}.sqlite'
  c=sqlite3.connect(str(p)); r=c.execute('SELECT r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text FROM docs d JOIN records r ON r.rowid=d.rid WHERE d.id=?',(id,)).fetchone(); c.close()
  if r: return s,r
 return None,None
def rowvals(row):
 return (row['family'],row['url'],row['title'],row['subtitle'],json.dumps(row['authors'],ensure_ascii=False),json.dumps(row['subjects'],ensure_ascii=False),row['description'],row['publish_date'],row['year'],json.dumps(row['publishers'],ensure_ascii=False),json.dumps(row['identifiers'],ensure_ascii=False),' | '.join(row['work_titles']),row['text'])
mism=[]; updated=0
for id in ids:
 ctx=json.load(open(f'/mnt/incctx/oct/ed/data/compact/books/{id[-4:-1]}/{id}.json'))
 row=row_from_ctx(id,ctx); vals=rowvals(row)
 s,cr=fetch(CLEAN,id)
 if cr is None: mism.append((id,'missing clean')); continue
 if tuple(cr)!=vals:
  diffs=[(cols[i],cr[i],vals[i]) for i in range(len(cols)) if cr[i]!=vals[i]]
  mism.append((id,diffs)); continue
 p=INC/f'books-{s:03d}.sqlite'; c=sl.connect(p)
 sl.delete_ids(c,[id]); sl.insert_rows(c,[row]); c.commit(); c.close(); updated+=1
print('updated',updated,'mism',len(mism));
if mism: print(mism[:3])
open('/root/manifests/fix-ed-search.json','w').write(json.dumps({'updated':updated,'mismatches':mism},indent=2))

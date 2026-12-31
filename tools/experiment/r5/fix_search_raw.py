#!/usr/bin/env python3
import json,re,sqlite3,os,sys,time,gzip
from pathlib import Path
ROOT=Path('/mnt/out/projects/oct-inc/openlibrary-agent'); INCCTX=Path('/mnt/incctx/oct')
CLEAN=Path('/mnt/out/search-nov-work'); INC=Path('/mnt/out/search-oct-work')
sys.path.insert(0,str(ROOT/'tools')); import search_lib as sl
exec(open('/root/in/repair_inc_full.py').read().split("# ---------- A redirects ----------")[0])
YEAR=re.compile(r'(?:^|[^0-9])(1[0-9]{3}|20[0-9]{2})(?:[^0-9]|$)')
def clean(s): return s.replace('\r\n','\n').replace('\x00','').strip()
def asstr(v):
 if v is None: return ''
 if isinstance(v,bool): return 'true' if v else 'false'
 if isinstance(v,(int,float)): return str(int(v)) if isinstance(v,int) or v==int(v) else str(v)
 return str(v)
def js(v):
 s=json.dumps(v,ensure_ascii=False,separators=(',',':'),sort_keys=True)
 return s.replace('&','\\u0026').replace('<','\\u003c').replace('>','\\u003e')
def textof(v):
 if v is None: return ''
 if isinstance(v,str): return clean(v)
 if isinstance(v,dict):
  if 'value' in v: return clean(asstr(v['value']))
  if 'name' in v: return clean(asstr(v['name']))
  return clean(js(v))
 if isinstance(v,list): return '\n'.join([textof(x) for x in v if textof(x)!=''])
 return clean(asstr(v))
def listof(v):
 if v is None: return []
 if isinstance(v,str):
  s=clean(v); return [s] if s else []
 if isinstance(v,list):
  out=[]
  for x in v:
   s=textof(x)
   if s: out.append(s)
  return out
 if isinstance(v,dict):
  if 'value' in v: return listof(v['value'])
  return [js(v)]
 s=textof(v); return [s] if s else []
def strlist(r,*keys):
 for k in keys:
  if k in r:
   l=listof(r[k])
   if l: return l
 return []
def firststr(r,*keys):
 for k in keys:
  if k in r:
   s=textof(r[k])
   if s: return s
 return ''
def normids(v):
 out={}
 if isinstance(v,dict):
  for k,val in v.items():
   l=listof(val)
   if l: out[str(k)]=l
 return out
def truncb(s,n):
 b=s.encode('utf-8')
 if len(b)<=n: return s
 s2=b[:n].decode('utf-8','surrogateescape')
 return ''.join('\ufffd' if 0xDC80 <= ord(c) <= 0xDCFF else c for c in s2)
def yearof(s):
 m=YEAR.search(s or '')
 return m.group(1) if m else ''
def rawrow(fam,id,raw,ctx):
 title=firststr(raw,'title','name'); subtitle=firststr(raw,'subtitle')
 authors=[]; subjects=[]; ids={}; wt=[]; lm=''
 if fam=='authors':
  title=firststr(raw,'name','personal_name','fuller_name'); subtitle=firststr(raw,'personal_name')
  subjects=strlist(raw,'alternate_names')
  ids=normids(raw.get('remote_ids'))
 else:
  authors=[a.get('n','') for a in ctx.get('au',[])]
  subjects=[]
  for keys in [('subjects',),('subject_places','subject_place'),('subject_people',),('subject_times','subject_time'),('genres',)]:
   subjects+=strlist(raw,*keys)
  ids=normids(raw.get('identifiers'))
  for k,keys in [('isbn_10',('isbn_10',)),('isbn_13',('isbn_13',)),('lccn',('lccn',)),('oclc_numbers',('oclc_numbers','oclc_number')),('dewey_decimal_class',('dewey_decimal_class',)),('lc_classifications',('lc_classifications',))]:
   vals=strlist(raw,*keys)
   if vals: ids[k]=vals
 desc=truncb(firststr(raw,'description','bio','notes'),4000)
 pdate=firststr(raw,'publish_date','first_publish_date','birth_date')
 year=yearof(firststr(raw,'first_publish_date','publish_date','birth_date'))
 pubs=strlist(raw,'publishers')
 flat=[k+':'+' '.join(ids[k]) for k in sorted(ids)]
 for sec in ctx.get('sec',[]):
  h=sec.get('h',''); rows=sec.get('r',[])
  if h=='Provenance':
   for r in rows:
    if r.get('l')=='Last modified': lm=r.get('v','')
  if fam=='works' and h=='Editions':
   for r in rows:
    if len(wt)>=50: break
    if not r.get('u','').startswith('/books/'): continue
    v=r.get('v','')
    if v and not v.startswith('Work record '): wt.append(v)
  elif fam in ('editions','books') and h=='Works':
   for r in rows:
    if not r.get('u','').startswith('/works/'): continue
    v=r.get('v','')
    if v and not v.startswith('Work record '): wt.append(v)
  elif fam=='authors' and h=='Works':
   for r in rows:
    v=r.get('v','')
    if v: wt.append(v)
 text=' '.join([title,subtitle,desc,' '.join(subjects),' '.join(authors),' '.join(pubs),' '.join(wt),' '.join(flat)])
 text=truncb(text,12000)
 return {'id':id,'family':fam,'url':'/'+fam+'/'+id,'title':title,'subtitle':subtitle,'authors':authors,'subjects':subjects,'description':desc,'publish_date':pdate,'year':year,'publishers':pubs,'identifiers':flat,'work_titles':wt,'last_modified':lm,'text':text}
def load_hits(fam,fn,keyfam):
 out={}
 with open(fn,encoding='utf-8',errors='replace') as f:
  for l in f:
   p=l.rstrip('\n').split('\t',4)
   if len(p)<5: continue
   key=p[1]
   if not key.startswith('/'+keyfam+'/'): continue
   id=key.rsplit('/',1)[-1]
   try: raw=json.loads(p[4])
   except Exception: continue
   out[id]=raw
 return out
mism=json.load(open('/root/manifests/search-mismatch-ids.json'))['mismatches']
maps={'works':load_hits('works','/root/manifests/raw-hits-works.txt','works'),
      'books':load_hits('books','/root/manifests/raw-hits-books.txt','books'),
      'authors':load_hits('authors','/root/manifests/raw-hits-authors.txt','authors')}
print('raw maps',{k:len(v) for k,v in maps.items()},flush=True)
# old shard map from apply search rows
oldmap={}
with open(ROOT/'.tmp-apply/search-rows.jsonl') as f:
 for l in f:
  if l.strip():
   r=json.loads(l); oldmap[r['family']+'|'+r['id']]=int(r.get('route_bucket',0))%8
conns={}
def conn(base,fam,s):
 k=(str(base),fam,s)
 if k not in conns: conns[k]=sqlite3.connect(str(base/f'{fam}-{s:03d}.sqlite'))
 return conns[k]
SEL='SELECT r.id,r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text FROM docs d JOIN records r ON r.rowid=d.rid WHERE d.id=?'
conns={}
def conn(base,fam,s):
 k=(str(base),fam,s)
 if k not in conns: conns[k]=sqlite3.connect(str(base/f'{fam}-{s:03d}.sqlite'))
 return conns[k]
SEL='SELECT r.id,r.family,r.url,r.title,r.subtitle,r.authors_json,r.subjects_json,r.description,r.publish_date,r.year,r.publishers_json,r.identifiers_json,r.work_titles,r.text FROM docs d JOIN records r ON r.rowid=d.rid WHERE d.id=?'
updates={}; dels={}; updated=0; mism2=[]; missraw=[]
for fam,ids in mism.items():
 mp=maps[fam]
 for id in ids:
  if id not in mp: missraw.append((fam,id)); continue
  ctx=ctx_for(fam,id); row=rawrow(fam,id,mp[id],ctx); b=bucket_for(fam,id,ctx); s=b%8; old_s=oldmap.get(fam+'|'+id)
  vals=sl.row_values(row); cr=conn(CLEAN,fam,s).execute(SEL,(id,)).fetchone()
  if cr is None or tuple(cr)!=vals:
   if len(mism2)<20: mism2.append((fam,id))
   continue
  updated+=1
  updates.setdefault((fam,s),[]).append(row)
  dels.setdefault((fam,s),set()).add(id)
  if old_s is not None and old_s!=s: dels.setdefault((fam,old_s),set()).add(id)
for (fam,s),idset in dels.items(): sl.delete_ids(conn(INC,fam,s),list(idset))
for (fam,s),rows in updates.items(): sl.insert_rows(conn(INC,fam,s),rows)
print('updated',updated,'missraw',len(missraw),'mism2',len(mism2),mism2[:10],flush=True)
json.dump({'updated':updated,'missraw':missraw[:50],'remaining':len(mism2),'remaining_sample':mism2},open('/root/manifests/search-repair3-report.json','w'),indent=2)

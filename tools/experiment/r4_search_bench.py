#!/usr/bin/env python3
import json,time,urllib.request,urllib.parse,urllib.error,concurrent.futures,random,sys,gzip
from pathlib import Path
BASE='http://127.0.0.1:8080'
ROOT=Path('/mnt/out/projects/ol-agent-p0of5/openlibrary-agent')
# derive dynamic correct targets from local contexts
def shard(x): return x[-4:-1] if len(x)>=4 else ('000'+x)[-4:-1]
def first_ctx(fam):
 import gzip
 groups={'works':('works-and-authors','works','works'),'authors':('works-and-authors','authors','authors'),'books':('editions','books','books')}
 proj,routef,ctxf=groups[fam]
 ids=[]
 for fp in sorted((ROOT/proj/'generated/routes'/routef).glob('b*.tsv.gz')):
  with gzip.open(fp,'rt') as f:
   for l in f:
    if l.strip(): ids.append(l.split('\t',1)[0])
    if len(ids)>=50: break
  if len(ids)>=50: break
 for rid in ids:
  p=ROOT/proj/'generated/data/compact'/ctxf/shard(rid)/(rid+'.json')
  if p.exists():
   d=json.load(open(p))
   title=d.get('t') or d.get('title') or ''
   if len(title)>=18: return rid,title
 return (ids[0] if ids else 'OL10001124W'),'The History of Science'
wid,title=first_ctx('works')
aid,aname=first_ctx('authors') if False else (None,'')
# author ctx name extraction specifically
for fp in sorted((ROOT/'works-and-authors/generated/routes/authors').glob('b*.tsv.gz')):
 import gzip
 with gzip.open(fp,'rt') as f:
  for l in f:
   if l.strip(): aid=l.split('\t',1)[0]; break
 break
p=ROOT/'works-and-authors/generated/data/compact/authors'/shard(aid)/(aid+'.json')
ad=json.load(open(p)); aname=ad.get('n') or ad.get('name') or ad.get('t') or ''
toks=[t for t in title.replace('/',' ').split() if len(t)>=4]
partial=' '.join(toks[:2]) if len(toks)>=2 else title[:20]
print('targets',wid,repr(title),'| partial',repr(partial),'| author',aid,repr(aname),flush=True)
queries=[
 ('exact_title',title,'',1),('partial_title',partial,'',1),('author',aname,'',1),('rare','zzzznotfoundxyz','',1),
 ('common','history','',1),('broad','the','',1),('family_works','history','works',1),('cross_family','science','',1),('pagination','history','',2),
]
def req(q,fam='',page=1,per=10,timeout=120):
 u=BASE+'/api/search?'+urllib.parse.urlencode({'q':q,'family':fam,'page':page,'per_page':per})
 t=time.perf_counter(); st=0; b=b''; err=None
 try:
  with urllib.request.urlopen(u,timeout=timeout) as r: st=r.status; b=r.read()
 except urllib.error.HTTPError as e: st=e.code; b=e.read(); err='http'+str(e.code)
 except Exception as e: err=str(e)[:120]
 dt=round((time.perf_counter()-t)*1000,2)
 try: j=json.loads(b)
 except Exception: j={}
 return {'q':q,'family':fam,'page':page,'status':st,'ms':dt,'error':err,'total':j.get('total'),'results':len(j.get('results',[])),'ids':[(r.get('family'),r.get('id')) for r in j.get('results',[])]}
out={'router':BASE,'target_work':wid,'target_work_title':title,'target_partial':partial,'target_author':aid,'target_author_name':aname,'cold_warm':{},'concurrent':{},'errors':[]}
# cold and warm per query
for name,q,fam,page in queries:
 c=req(q,fam,page); w=req(q,fam,page)
 out['cold_warm'][name]={'cold':{k:v for k,v in c.items() if k not in ('ids',)},'warm':{k:v for k,v in w.items() if k not in ('ids',)},'cold_count':len(c['ids']),'warm_count':len(w['ids'])}
 if c['status']!=200 or w['status']!=200: out['errors'].append(name+':status')
print(json.dumps({k:{'cold_ms':v['cold']['ms'],'warm_ms':v['warm']['ms'],'total':v['warm']['total'],'results':v['warm_count']} for k,v in out['cold_warm'].items()},indent=1),flush=True)
# correctness checks
def ids(x): return list(x['ids'])
ex=out['cold_warm']['exact_title']['warm']; exids=[]
# re-fetch exact with per100 for assertion
exr=req(title,'',1,100); exids=exr['ids']
out['checks']={'exact_contains_target':('works',wid) in exids,'partial_contains_target':('works',wid) in req(partial,'',1,100)['ids'],
 'author_contains_target':('authors',aid) in req(aname,'',1,100)['ids'],'rare_zero':out['cold_warm']['rare']['warm']['total']==0,
 'common_positive':(out['cold_warm']['common']['warm']['total'] or 0)>0,'broad_positive':(out['cold_warm']['broad']['warm']['total'] or 0)>0}
# family filtered results
famres=req('history','works',1,100); out['checks']['family_filter']=famres['total']>0 and all(f=='works' for f,i in famres['ids']) if famres['ids'] else False
# cross family diversity
cross=req('science','',1,100); fams=set(f for f,i in cross['ids']); out['checks']['cross_family_results_valid']=all(f in ('works','authors','books') for f in fams); out['checks']['cross_family_total_matches_family_sum']=cross['total']==sum((req('science',f,1,10)['total'] or 0) for f in ('works','authors','books'))
# pagination direct comparison
p1=req('history','',1,10); p2=req('history','',2,10); p20=req('history','',1,20)
ids1=ids(p1); ids2=ids(p2); ids20=ids(p20)
out['checks']['pagination_disjoint']=len(ids1)==10 and len(ids2)==10 and not (set(ids1)&set(ids2))
out['checks']['pagination_matches_direct']=(ids1+ids2)==ids20
out['checks']['pagination_total_equal']=p1['total']==p2['total']==p20['total']
# concurrent benchmark
mix=[('history','',1),('science','',1),('Capes histoire','',1),(partial,'',1),('history','works',1),('zzzznotfoundxyz','',1),('history','',2),(exact_title if False else title,'',1)]
def one(i):
 q,fam,page=mix[i%len(mix)]; return req(q,fam,page,10,timeout=120)
lat=[]; errs=0; t0=time.perf_counter()
with concurrent.futures.ThreadPoolExecutor(max_workers=8) as ex:
 futs=[ex.submit(one,i) for i in range(32)]
 for f in concurrent.futures.as_completed(futs):
  r=f.result(); lat.append(r['ms'])
  if r['status']!=200: errs+=1
wall=time.perf_counter()-t0; lat.sort()
out['concurrent']={'requests':len(lat),'errors':errs,'wall_s':round(wall,3),'rps':round(len(lat)/wall,2),'p50_ms':lat[len(lat)//2],'p95_ms':lat[int(len(lat)*.95)],'p99_ms':lat[min(len(lat)-1,int(len(lat)*.99))],'max_ms':max(lat)}
out['ok']=all(out['checks'].values()) and errs==0 and not out['errors']
Path(sys.argv[1]).write_text(json.dumps(out,indent=2)+'\n')
print('OK',out['ok'],out['concurrent'],out['checks'],flush=True)
sys.exit(0 if out['ok'] else 1)

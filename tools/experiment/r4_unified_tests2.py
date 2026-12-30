#!/usr/bin/env python3
import concurrent.futures,gzip,json,re,subprocess,time,http.client,urllib.parse,os,sys,hashlib
from pathlib import Path
ROUTER_HOST='127.0.0.1'; PORT=8080; BASE='http://127.0.0.1:8080'
IPS={0:'172.238.35.233',1:'172.238.33.10',2:'172.232.190.64',3:'172.234.253.12',4:'172.232.182.58'}
ALLR=Path('/mnt/out/allroutes'); ALLL=Path('/mnt/out/alllinks')
ROOT=Path('/mnt/out/projects/ol-agent-p0of5/openlibrary-agent')
MASK=(1<<64)-1
def phash(s):
 h=14695981039346656037
 for c in s.encode(): h^=c; h=(h*1099511628211)&MASK
 h^=h>>33; h=(h*0xff51afd7ed558ccd)&MASK
 h^=h>>33; h=(h*0xc4ceb9fe1a85ec53)&MASK
 h^=h>>33
 return h
def req(path,headers=None,timeout=90,method='GET'):
 h={'Accept-Encoding':'gzip'}
 if headers: h.update(headers)
 t=time.perf_counter(); conn=http.client.HTTPConnection(ROUTER_HOST,PORT,timeout=timeout)
 try:
  conn.request(method,path,headers=h)
  r=conn.getresponse(); raw=r.read(); hs={k.lower():v for k,v in r.getheaders()}; c=r.status; reason=r.reason
 except Exception as e:
  return {'status':0,'headers':{},'body':b'','ms':round((time.perf_counter()-t)*1000,2),'error':str(e)[:150],'raw_len':0}
 finally:
  conn.close()
 body=raw
 if hs.get('content-encoding')=='gzip' and raw:
  try: body=gzip.decompress(raw)
  except Exception: pass
 return {'status':c,'headers':hs,'body':body,'ms':round((time.perf_counter()-t)*1000,2),'raw_len':len(raw),'error':None}
def is_html_ok(r):
 if r['status']!=200: return False
 txt=r['body'].decode('utf-8','replace')
 return '<h1' in txt and 'id="main"' in txt and ('class="skip"' in txt or 'href="#main"' in txt)
checks={}; errors=[]; details={}
def check(name,val,detail=None):
 checks[name]=bool(val)
 if detail is not None: details[name]=detail
 if not val: errors.append(name)
# health
h=req('/health'); check('health',h['status']==200 and json.loads(h['body']).get('ok') is True,h['status'])
# sample ids stratified by partition and family
samples={k:{'works':[],'authors':[],'books':[]} for k in range(5)}
for k in range(5):
 for fam,proj in [('works','works-and-authors'),('authors','works-and-authors'),('books','editions')]:
  files=sorted((ALLR/f'p{k}'/proj/'generated/routes'/fam).glob('b*.tsv.gz'))
  for fp in files[:4]:
   with gzip.open(fp,'rt',encoding='utf-8') as f:
    for line in f:
     if line.strip():
      rid=line.split('\t',1)[0]
      if rid and rid not in samples[k][fam]: samples[k][fam].append(rid)
     if len(samples[k][fam])>=16: break
   if len(samples[k][fam])>=16: break
  # validate partition membership of samples
  bad=[x for x in samples[k][fam] if phash(f'{fam}/{x}')%5!=k]
  if bad: errors.append(f'sample_partition_mismatch:{k}:{fam}:{len(bad)}')
  details[f'samples_p{k}_{fam}']=len(samples[k][fam])
# base pages
base_paths=['/','/works','/authors','/books','/about','/rights','/developers','/search']
base_status={p:req(p)['status'] for p in base_paths}
check('base_pages_200',all(v==200 for v in base_status.values()),base_status)
# assets from home
home=req('/'); home_txt=home['body'].decode('utf-8','replace')
asset_urls=sorted(set('/'+x for x in re.findall(r'(?:href|src)="(?:/)?(assets/[^"]+)"',home_txt)))
asset_ok=all(req(u)['status']==200 for u in asset_urls[:8]) if asset_urls else False
check('static_assets_200',bool(asset_urls) and asset_ok,{'found':len(asset_urls),'tested':asset_urls[:8]})
# sampled crawl per partition with gzip decompressed checks
crawl_counts={}; crawl_bad=[]; discovered=set()
href_re=re.compile(r'href="(/(?:works|authors|books)/OL[0-9A-Za-z]+)"')
for k in range(5):
 for fam in ['works','authors','books']:
  okn=0; tested=0
  for rid in samples[k][fam][:10]:
   r=req('/'+fam+'/'+rid); tested+=1
   if is_html_ok(r) and rid in r['body'].decode('utf-8','replace'):
    okn+=1
    for u in href_re.findall(r['body'].decode('utf-8','replace')): discovered.add(u)
   else: crawl_bad.append((k,fam,rid,r['status']))
  crawl_counts[f'p{k}_{fam}']={'tested':tested,'ok':okn}
check('crawl_all_partitions_families',all(v['ok']==v['tested'] and v['tested']>=10 for v in crawl_counts.values()) and not crawl_bad,{'counts':crawl_counts,'bad':crawl_bad[:10]})
# follow discovered links (ensure all partitions represented)
disc=sorted(discovered); link_bad=[]; followed=0; followed_parts=set()
for u in disc[:300]:
 parts=u.strip('/').split('/'); pk=phash(parts[0]+'/'+parts[1])%5; followed_parts.add(pk)
 r=req(u); followed+=1
 if not (is_html_ok(r) and parts[1] in r['body'].decode('utf-8','replace')): link_bad.append((u,r['status']))
check('discovered_links_resolve',followed>0 and not link_bad and len(followed_parts)==5,{'followed':followed,'partitions':sorted(followed_parts),'bad':link_bad[:10]})
# cross-partition links from sampled context links (stratified by source partition)
cross_tested=0; cross_bad=[]; cross_src_parts=set()
for k in range(5):
 try: lf=json.loads((ALLL/f'p{k}.json').read_text())
 except Exception as e: cross_bad.append((k,'read',str(e))); continue
 n_this=0
 for l in lf.get('links',[]):
  u=l.get('url',''); parts=u.strip('/').split('/')
  if len(parts)!=2 or parts[0] not in ('works','authors','books'): continue
  pk=phash(parts[0]+'/'+parts[1])%5
  if pk==k: continue
  r=req(u); cross_tested+=1; n_this+=1; cross_src_parts.add(k)
  if not (is_html_ok(r) and parts[1] in r['body'].decode('utf-8','replace')): cross_bad.append((k,u,r['status']))
  if n_this>=20: break
check('cross_partition_links_resolve',cross_tested>=10 and not cross_bad and len(cross_src_parts)==5,{'tested':cross_tested,'source_partitions':sorted(cross_src_parts),'bad':cross_bad[:5]})
# 404s
notfound={u:req(u)['status'] for u in ['/works/OL999999999W','/authors/OL999999999A','/books/OL999999999M']}
check('genuine_404s',all(v==404 for v in notfound.values()),notfound)
# redirects without auto-follow
redirects={}
with gzip.open(ROOT/'shared/generated/redirects.tsv.gz','rt',encoding='utf-8',errors='replace') as f:
 for line in f:
  p=line.rstrip('\n').split('\t')
  if len(p)>=2: redirects[p[0]]=p[1]
  if len(redirects)>=5000: break
redir_tested=[]; redir_bad=[]
# include known redirect from linkcheck
known={'/works/OL455515W':'/works/OL455238W'}
rec=re.compile(r'^/(?:works|authors|books)/OL[0-9A-Za-z]+$')
cands=list(known.items())+[(k,v) for k,v in redirects.items() if rec.match(k) and rec.match(v)]
seen=set()
for src,dst in cands:
 if src in seen: continue
 seen.add(src)
 r=req(src); r2=req(dst)
 if r['status']==301 and r['headers'].get('location')==dst and r2['status']==200 and is_html_ok(r2):
  redir_tested.append(src)
 else: redir_bad.append({'from':src,'to':dst,'status':r['status'],'loc':r['headers'].get('location'),'follow':r2['status']})
 if len(redir_tested)+len(redir_bad)>=12: break
check('redirects_301_and_target_200',len(redir_tested)>=8 and not redir_bad,{'tested':len(redir_tested),'bad':redir_bad})
# compression, etag, 304
target='/works/'+samples[0]['works'][0]
g=req(target,{'Accept-Encoding':'gzip'}); i=req(target,{'Accept-Encoding':'identity'})
etag=g['headers'].get('etag'); c304=req(target,{'If-None-Match':etag})['status'] if etag else 0
check('gzip_and_identity_equal',g['status']==200 and g['headers'].get('content-encoding')=='gzip' and i['status']==200 and g['body']==i['body'],{'gzip_header':g['headers'].get('content-encoding'),'raw_len':g['raw_len'],'body_len':len(g['body'])})
check('etag_and_conditional_304',bool(etag) and c304==304,{'etag':etag,'conditional':c304})
# sitemap index + sample parts
sm=req('/sitemaps/sitemap-index.xml'); locs=re.findall(rb'<loc>([^<]+)</loc>',sm['body']); locstr=[x.decode() for x in locs]
parts={i:sum(1 for l in locstr if f'/sitemaps/p{i}/' in l) for i in range(5)}
sm_sample_bad=[]
for i in range(5):
 l=[x for x in locstr if f'/sitemaps/p{i}/' in x]
 if l:
  path='/sitemaps/'+l[0].split('/sitemaps/',1)[1]
  r=req(path); 
  if r['status']!=200 or len(r['body'])==0: sm_sample_bad.append((path,r['status']))
check('unified_sitemap_index',sm['status']==200 and all(parts[i]>0 for i in range(5)) and len(locstr)==len(set(locstr)),{'entries':len(locstr),'by_partition':parts})
check('unified_sitemap_sample_parts',not sm_sample_bad,{'bad':sm_sample_bad})
# search correctness dynamic targets
def shard(x): return x[-4:-1] if len(x)>=4 else ('000'+x)[-4:-1]
wid=samples[0]['works'][0]
# choose title with decent length from first few work contexts
title=None
for cand in samples[0]['works']:
 p=ROOT/'works-and-authors/generated/data/compact/works'/shard(cand)/(cand+'.json')
 if p.exists():
  d=json.load(open(p)); t=d.get('t') or ''
  if len(t)>=18: wid=cand; title=t; break
if not title:
 d=json.load(open(ROOT/'works-and-authors/generated/data/compact/works'/shard(wid)/(wid+'.json'))); title=d.get('t','The History of Science')
toks=[t for t in title.replace('/',' ').split() if len(t)>=4]; partial=' '.join(toks[:2]) if len(toks)>=2 else title[:20]
aid=samples[0]['authors'][0]
ad=json.load(open(ROOT/'works-and-authors/generated/data/compact/authors'/shard(aid)/(aid+'.json'))); aname=ad.get('n') or ad.get('t') or ''
def search(q,fam='',page=1,per=10):
 path='/api/search?'+urllib.parse.urlencode({'q':q,'family':fam,'page':page,'per_page':per})
 r=req(path); j={}
 try: j=json.loads(r['body'])
 except Exception: pass
 return r,j
ex_r,ex=search(title,'',1,100); exids=[(x.get('family'),x.get('id')) for x in ex.get('results',[])]
pa_r,pa=search(partial,'',1,100); paids=[(x.get('family'),x.get('id')) for x in pa.get('results',[])]
au_r,au=search(aname,'',1,100); auids=[(x.get('family'),x.get('id')) for x in au.get('results',[])]
search_checks={
 'exact_title_contains':('works',wid) in exids,
 'partial_title_contains':('works',wid) in paids,
 'author_contains':('authors',aid) in auids,
}
rare_r,rare=search('zzzznotfoundxyz'); search_checks['rare_zero']=rare_r['status']==200 and rare.get('total')==0 and len(rare.get('results',[]))==0
com_r,com=search('history'); search_checks['common_positive']=com_r['status']==200 and (com.get('total') or 0)>0 and len(com.get('results',[]))>0
br_r,br=search('the'); search_checks['broad_positive']=br_r['status']==200 and (br.get('total') or 0)>0 and len(br.get('results',[]))>0
fw_r,fw=search('history','works',1,100); search_checks['family_filter']=fw_r['status']==200 and (fw.get('total') or 0)>0 and all(x.get('family')=='works' for x in fw.get('results',[]))
cr_r,cr=search('science','',1,100)
sumfam=sum((search('science',f,1,10)[1].get('total') or 0) for f in ('works','authors','books'))
search_checks['cross_family_total_matches_sum']=cr_r['status']==200 and cr.get('total')==sumfam
search_checks['cross_family_valid']=all(x.get('family') in ('works','authors','books') for x in cr.get('results',[]))
p1r,p1=search('history','',1,10); p2r,p2=search('history','',2,10); p20r,p20=search('history','',1,20)
ids1=[(x.get('family'),x.get('id')) for x in p1.get('results',[])]; ids2=[(x.get('family'),x.get('id')) for x in p2.get('results',[])]; ids20=[(x.get('family'),x.get('id')) for x in p20.get('results',[])]
search_checks['pagination_disjoint']=p1r['status']==200 and p2r['status']==200 and len(ids1)==10 and len(ids2)==10 and not (set(ids1)&set(ids2))
search_checks['pagination_matches_direct']=ids1+ids2==ids20
search_checks['pagination_total_equal']=p1.get('total')==p2.get('total')==p20.get('total')
# result URL routing sample
url_bad=[]
for res in (ex.get('results',[])+pa.get('results',[])+cr.get('results',[]))[:20]:
 u=res.get('url',''); parts=u.strip('/').split('/')
 if len(parts)!=2: url_bad.append((u,'format')); continue
 r=req(u)
 if not (r['status']==200 and parts[1] in r['body'].decode('utf-8','replace')): url_bad.append((u,r['status']))
search_checks['result_urls_resolve']=not url_bad
for name,v in search_checks.items(): check('search_'+name,v)
details['search_target']={'work':wid,'title':title,'partial':partial,'author':aid,'author_name':aname}
# failure isolation and recovery
k4target='/works/'+samples[4]['works'][0]; k0target='/works/'+samples[0]['works'][0]
fail={}; restored=False
try:
 subprocess.run(['ssh','-i','/root/.ssh/key4','-p','443','-o','StrictHostKeyChecking=no','-o','UserKnownHostsFile=/dev/null','-o','LogLevel=ERROR','root@'+IPS[4],'kill $(cat /root/out/backend-p4.pid) 2>/dev/null || true'],timeout=20)
 time.sleep(1.5)
 r4=req(k4target); r0=req(k0target); hv=req('/health')
 fail={'failed_partition':r4['status'],'healthy_partition':r0['status'],'health':hv['status']}
finally:
 cmd='''cd /root && ROOT=/mnt/out/projects/ol-agent-p4of5/openlibrary-agent; nohup python3 /root/in/r4_backend.py --partition 4 --partitions 5 --wa-public $ROOT/works-and-authors/public --ed-public $ROOT/editions/public --search-root /mnt/xfs/p4/search --redirects $ROOT/shared/generated/redirects.tsv.gz --sitemaps $ROOT/shared/generated/sitemaps --host 0.0.0.0 --port 8090 > /root/out/backend-p4.log 2>&1 & echo $! > /root/out/backend-p4.pid'''
 subprocess.run(['ssh','-i','/root/.ssh/key4','-p','443','-o','StrictHostKeyChecking=no','-o','UserKnownHostsFile=/dev/null','-o','LogLevel=ERROR','root@'+IPS[4],cmd],timeout=20)
 for _ in range(30):
  if req('/health')['status']==200: restored=True; break
  time.sleep(1)
fail['restored_health']=restored
r4b=req(k4target); fail['recovered_partition']=r4b['status']; fail['recovered_html']=is_html_ok(r4b)
check('isolated_failure_503_and_healthy_200',fail.get('failed_partition')==503 and fail.get('healthy_partition')==200 and fail.get('health')==503,fail)
check('failure_recovery',restored and fail.get('recovered_partition')==200 and fail.get('recovered_html'),fail)
out={'ok':all(checks.values()),'checks':checks,'details':details,'failures':errors,'timestamp':time.strftime('%FT%TZ',time.gmtime())}
Path('/root/out/r4-unified-tests.json').write_text(json.dumps(out,indent=2)+'\n')
print(json.dumps(out,indent=2))
sys.exit(0 if out['ok'] else 1)

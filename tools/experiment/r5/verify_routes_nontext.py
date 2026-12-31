#!/usr/bin/env python3
import gzip,json,re,time,concurrent.futures
from pathlib import Path
INC=Path('/mnt/out/projects/oct-inc/openlibrary-agent'); INCCTX=Path('/mnt/incctx/oct')
CLEANMETA=Path('/mnt/out/cleanmeta')
def load_bucket(base,fam,b,overlay=None):
 m={}
 p=base/fam/f'b{b:03d}.tsv.gz'
 if p.exists():
  with gzip.open(p,'rt',encoding='utf-8',errors='replace') as f:
   for l in f:
    if not l.strip(): continue
    q=l.rstrip('\n').split('\t'); m[q[0]]=(q[1] if len(q)>1 else '',q[2] if len(q)>2 else '')
 ovp=(overlay/f'b{b:03d}.jsonl') if overlay else None
 if ovp and ovp.exists():
  ov={}
  for l in ovp.open(encoding='utf-8'):
   if l.strip():
    o=json.loads(l); ov[o.get('id')]=o
  for rid,o in ov.items():
   if o.get('op')=='delete': m.pop(rid,None)
   elif o.get('op')=='update': m[rid]=(o.get('url',''),o.get('lastmod',''))
 return m
def cmp_bucket(args):
 fam,b,ibs,ebs,ova,ovc=args
 a=load_bucket(ibs,fam,b,ova); c=load_bucket(ebs,fam,b,ovc)
 miss=set(c)-set(a); extra=set(a)-set(c); diff=[k for k in set(a)&set(c) if a[k]!=c[k]]
 return fam,b,len(a),len(c),len(miss),len(extra),len(diff),[(x) for x in list(miss)[:3]],[(x) for x in list(extra)[:3]]
def main():
 tasks=[]
 for fam,ibs,ebs in [('works',INCCTX/'wa/routes',CLEANMETA/'wa/routes'),('authors',INCCTX/'wa/routes',CLEANMETA/'wa/routes'),('books',INCCTX/'ed/routes',CLEANMETA/'ed/routes')]:
  ova=INC/'shared/generated/routes-overlay'/fam; ovc=CLEANMETA/'routes-overlay'/fam
  for b in range(256): tasks.append((fam,b,ibs,ebs,ova,ovc))
 t=time.time(); res=[]
 with concurrent.futures.ThreadPoolExecutor(max_workers=8) as ex:
  for r in ex.map(cmp_bucket,tasks): res.append(r)
 out={}
 for fam in ['works','authors','books']:
  rs=[r for r in res if r[0]==fam]
  out[fam]={'inc_bucket_lines':sum(r[2] for r in rs),'clean_bucket_lines':sum(r[3] for r in rs),'missing':sum(r[4] for r in rs),'extra':sum(r[5] for r in rs),'different':sum(r[6] for r in rs),'samples':[(r[1],r[7],r[8]) for r in rs if r[4] or r[5] or r[6]][:5],'ok':all(r[4]==r[5]==r[6]==0 for r in rs)}
 # redirects
 def redir(base,ov):
  m={}
  with gzip.open(base/'redirects.tsv.gz','rt',encoding='utf-8',errors='replace') as f:
   for l in f:
    q=l.rstrip('\n').split('\t')
    if len(q)>=2: m[q[0]]=q[1]
  if ov and ov.exists():
   for l in ov.open(encoding='utf-8'):
    q=l.rstrip('\n').split('\t')
    if len(q)>=2:
     if q[1]=='!': m.pop(q[0],None)
     else: m[q[0]]=q[1]
  return m
 CLEANGEN=Path('/mnt/out/projects/nov-clean/openlibrary-agent/shared/generated'); ma=redir(INC/'shared/generated',INC/'shared/generated/redirects.overlay.tsv'); mb=redir(CLEANGEN,None)
 out['redirects']={'inc':len(ma),'clean':len(mb),'missing':len(set(mb)-set(ma)),'extra':len(set(ma)-set(mb)),'different':sum(1 for k in set(ma)&set(mb) if ma[k]!=mb[k]),'ok':ma==mb}
 # sitemaps
 def sm(base):
  o={}
  for p in sorted(base.glob('sitemap-*.xml.gz')):
   with gzip.open(p,'rt',encoding='utf-8',errors='replace') as f: txt=f.read()
   o[p.name]={m.group(1):(m.group(2) or '') for m in re.finditer(r'<url><loc>([^<]+)</loc>(?:<lastmod>([^<]+)</lastmod>)?</url>',txt)}
  return o
 sa=sm(INC/'shared/generated/sitemaps'); sb=sm(CLEANGEN/'sitemaps')
 missf=set(sb)-set(sa); extraf=set(sa)-set(sb); urls_m=urls_e=urls_d=0
 for n in set(sa)&set(sb):
  ua=sa[n]; ub=sb[n]
  urls_m+=len(set(ub)-set(ua)); urls_e+=len(set(ua)-set(ub)); urls_d+=sum(1 for u in set(ua)&set(ub) if ua[u]!=ub[u])
 out['sitemaps']={'inc_files':len(sa),'clean_files':len(sb),'missing_files':len(missf),'extra_files':len(extraf),'missing_urls':urls_m,'extra_urls':urls_e,'different_urls':urls_d,'ok':not missf and not extraf and urls_m==0 and urls_e==0 and urls_d==0}
 out['ok']=all(v['ok'] for k,v in out.items() if k!='ok'); out['seconds']=round(time.time()-t,1)
 print(json.dumps(out,indent=2)); Path('/mnt/out/logs/verify-nontext2.json').write_text(json.dumps(out,indent=2))
main()

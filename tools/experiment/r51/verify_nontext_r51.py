#!/usr/bin/env python3
import argparse,gzip,json,re,time,concurrent.futures
from pathlib import Path

def load_bucket(base,fam,b,overlay):
 m={}
 p=base/fam/f'b{b:03d}.tsv.gz'
 if p.exists():
  with gzip.open(p,'rt',encoding='utf-8',errors='replace') as f:
   for l in f:
    if not l.strip(): continue
    q=l.rstrip('\n').split('\t'); m[q[0]]=(q[1] if len(q)>1 else '', q[2] if len(q)>2 else '')
 ovp=(overlay/f'b{b:03d}.jsonl') if overlay else None
 if ovp and ovp.exists():
  ov={}
  for l in ovp.open(encoding='utf-8'):
   if l.strip(): o=json.loads(l); ov[o.get('id')]=o
  for rid,o in ov.items():
   if o.get('op')=='delete': m.pop(rid,None)
   elif o.get('op')=='update': m[rid]=(o.get('url',''),o.get('lastmod',''))
 return m

def cmp_bucket(args):
 fam,b,ibs,ebs,ova,ovc=args
 a=load_bucket(ibs,fam,b,ova); c=load_bucket(ebs,fam,b,ovc)
 miss=len(set(c)-set(a)); extra=len(set(a)-set(c)); diff=sum(1 for k in set(a)&set(c) if a[k]!=c[k])
 return fam,b,len(a),len(c),miss,extra,diff

def main():
 ap=argparse.ArgumentParser(); ap.add_argument('--inc',required=True); ap.add_argument('--clean',required=True); ap.add_argument('--workers',type=int,default=8); ap.add_argument('--out',required=True); a=ap.parse_args()
 INC=Path(a.inc); CLEAN=Path(a.clean); t=time.time()
 tasks=[]
 for fam,ibs,ebs,ova,ovc in [
  ('works',INC/'works-and-authors/generated/routes',CLEAN/'works-and-authors/generated/routes',INC/'shared/generated/routes-overlay/works',CLEAN/'shared/generated/routes-overlay/works'),
  ('authors',INC/'works-and-authors/generated/routes',CLEAN/'works-and-authors/generated/routes',INC/'shared/generated/routes-overlay/authors',CLEAN/'shared/generated/routes-overlay/authors'),
  ('books',INC/'editions/generated/routes',CLEAN/'editions/generated/routes',INC/'shared/generated/routes-overlay/books',CLEAN/'shared/generated/routes-overlay/books')]:
  for b in range(256): tasks.append((fam,b,ibs,ebs,ova,ovc))
 out={}
 with concurrent.futures.ThreadPoolExecutor(max_workers=a.workers) as ex:
  rows=list(ex.map(cmp_bucket,tasks))
 for fam in ['works','authors','books']:
  rs=[r for r in rows if r[0]==fam]
  out[fam]={'inc':sum(r[2] for r in rs),'clean':sum(r[3] for r in rs),'missing':sum(r[4] for r in rs),'extra':sum(r[5] for r in rs),'different':sum(r[6] for r in rs)}
  out[fam]['ok']=out[fam]['missing']==out[fam]['extra']==out[fam]['different']==0
 # redirects with overlays
 def redir(root):
  m={}
  p=root/'shared/generated/redirects.tsv.gz'
  if p.exists():
   with gzip.open(p,'rt',encoding='utf-8') as f:
    for l in f:
     q=l.rstrip('\n').split('\t',1)
     if len(q)==2: m[q[0]]=q[1]
  ov=root/'shared/generated/redirects.overlay.tsv'
  if ov.exists():
   for l in ov.open(encoding='utf-8'):
    q=l.rstrip('\n').split('\t',1)
    if len(q)==2:
     if q[1]=='!': m.pop(q[0],None)
     elif q[0]!=q[1]: m[q[0]]=q[1]
  return m
 mi=redir(INC); mc=redir(CLEAN)
 out['redirects']={'inc':len(mi),'clean':len(mc),'missing':len(set(mc)-set(mi)),'extra':len(set(mi)-set(mc)),'different':sum(1 for k in set(mi)&set(mc) if mi[k]!=mc[k])}
 out['redirects']['ok']=out['redirects']['missing']==out['redirects']['extra']==out['redirects']['different']==0
 # sitemaps
 def sm(root):
  o={}
  for p in sorted((root/'shared/generated/sitemaps').glob('sitemap-*.xml.gz')):
   txt=gzip.open(p,'rt',encoding='utf-8').read()
   o[p.name]={m.group(1):(m.group(2) or '') for m in re.finditer(r'<url><loc>([^<]+)</loc>(?:<lastmod>([^<]+)</lastmod>)?</url>',txt)}
  return o
 si=sm(INC); sc=sm(CLEAN)
 mf=set(sc)-set(si); ef=set(si)-set(sc); um=ue=ud=0
 for n in set(si)&set(sc):
  ma=si[n]; mb=sc[n]; um+=len(set(mb)-set(ma)); ue+=len(set(ma)-set(mb)); ud+=sum(1 for u in set(ma)&set(mb) if ma[u]!=mb[u])
 out['sitemaps']={'inc_files':len(si),'clean_files':len(sc),'missing_files':len(mf),'extra_files':len(ef),'missing_urls':um,'extra_urls':ue,'different_urls_lastmod':ud}
 out['sitemaps']['ok']=not mf and not ef and um==ue==ud==0
 out['ok']=all(v['ok'] for v in out.values() if isinstance(v,dict) and 'ok' in v); out['seconds']=round(time.time()-t,2)
 Path(a.out).write_text(json.dumps(out,indent=2)+'\n'); print(json.dumps({k:v for k,v in out.items() if k!='seconds'},indent=2))
 import sys; sys.exit(0 if out['ok'] else 1)
if __name__=='__main__': main()

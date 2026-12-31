#!/usr/bin/env python3
import argparse,json,sys,time
from pathlib import Path
ap=argparse.ArgumentParser(); ap.add_argument('--a',required=True); ap.add_argument('--b',required=True); ap.add_argument('--out',required=True); a=ap.parse_args()
def load(p):
 d={}
 t=time.time()
 with open(p,'rb') as f:
  for line in f:
   if len(line)<66: continue
   h=line[:64]; rest=line[66:].rstrip(b'\n')
   d[rest.decode('utf-8','replace')]=h
 return d,round(time.time()-t,1)
da,ta=load(a.a); db,tb=load(a.b)
miss=sorted(set(db)-set(da)); extra=sorted(set(da)-set(db)); diff=[k for k in set(da)&set(db) if da[k]!=db[k]]
def fam_counts(d):
 out={}
 for k in d:
  parts=k.split('/')
  fam='/'.join(parts[:3]) if len(parts)>=3 else k
  out[fam]=out.get(fam,0)+1
 return out
rep={'a':a.a,'b':a.b,'a_files':len(da),'b_files':len(db),'a_families':fam_counts(da),'b_families':fam_counts(db),'missing':len(miss),'extra':len(extra),'different':len(diff),'samples':[('missing',x) for x in miss[:10]]+[('extra',x) for x in extra[:10]]+[('diff',x) for x in diff[:10]],'seconds':{'load_a':ta,'load_b':tb},'ok':not miss and not extra and not diff}
Path(a.out).write_text(json.dumps(rep,indent=2)+'\n')
print(json.dumps(rep,indent=2)); sys.exit(0 if rep['ok'] else 1)

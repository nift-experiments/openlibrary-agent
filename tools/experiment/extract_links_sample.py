#!/usr/bin/env python3
import argparse,gzip,hashlib,json,os,random,re
from pathlib import Path
ap=argparse.ArgumentParser(); ap.add_argument('--root',required=True); ap.add_argument('--out',required=True); ap.add_argument('--partition',type=int,required=True); ap.add_argument('--partitions',type=int,default=5); ap.add_argument('--per-family',type=int,default=300)
a=ap.parse_args(); root=Path(a.root)
proj={'works':'works-and-authors','authors':'works-and-authors','books':'editions'}
mode='agent' if 'agent' in root.name else 'faithful'; sub='compact' if mode=='agent' else 'records'
def shard(rid): return rid[-4:-1] if len(rid)>=4 else ('000'+rid)[-4:-1]
url_re=re.compile(r'/(?:works|authors|books)/OL[0-9A-Za-z]+')
links=[]; scanned=0
for fam in ['works','authors','books']:
 ids=[]
 for fp in sorted((root/proj[fam]/'generated/routes'/fam).glob('b*.tsv.gz')):
  with gzip.open(fp,'rt',encoding='utf-8') as f:
   for line in f:
    if line.strip():
     ids.append(line.split('\t',1)[0])
     if len(ids)>=20000: break
  if len(ids)>=20000: break
 rng=random.Random(20261130+a.partition*10+len(fam))
 rng.shuffle(ids); chosen=ids[:a.per_family]
 for rid in chosen:
  cp=root/proj[fam]/'generated/data'/sub/fam/shard(rid)/(rid+'.json')
  if not cp.exists(): continue
  try: obj=json.loads(cp.read_text(encoding='utf-8'))
  except Exception: continue
  scanned+=1; seen=set()
  def walk(o):
   if isinstance(o,str):
    for u in url_re.findall(o):
     if u not in seen:
      seen.add(u); links.append({'src':fam+'/'+rid,'url':u})
   elif isinstance(o,dict):
    for v in o.values(): walk(v)
   elif isinstance(o,list):
    for v in o: walk(v)
  walk(obj)
out={'partition_k':a.partition,'partition_n':a.partitions,'contexts_scanned':scanned,'links':links}
Path(a.out).write_text(json.dumps(out,indent=2)+'\n')
print(json.dumps({'contexts_scanned':scanned,'links':len(links)}))

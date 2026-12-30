#!/usr/bin/env python3
import gzip,json,subprocess,time,os
from pathlib import Path
ROOT=Path('/mnt/out/projects/ol-agent-p0of5/openlibrary-agent')
OUT=Path('/root/out/repair-p0'); OUT.mkdir(parents=True,exist_ok=True)
def shard(x): return x[-4:-1] if len(x)>=4 else ('000'+x)[-4:-1]
ids=[]
for fp in sorted((ROOT/'works-and-authors/generated/routes/works').glob('b*.tsv.gz')):
 with gzip.open(fp,'rt',encoding='utf-8') as f:
  for line in f:
   if line.strip(): ids.append(line.split('\t',1)[0])
   if len(ids)>=10000: break
 if len(ids)>=10000: break
print('works',len(ids),flush=True)
backup=OUT/'backup-empty'/''; backup.mkdir(parents=True,exist_ok=True)
changed=[]
for w in ids:
 p=ROOT/'works-and-authors/generated/data/compact/works'/shard(w)/(w+'.json')
 if not p.exists(): continue
 ctx=json.load(open(p))
 secs=ctx.get('sec',[])
 new=[]; removed=False
 for s in secs:
  if s.get('h')=='Editions' and len(s.get('r',[]))==0:
   removed=True; continue
  new.append(s)
 if removed:
  bp=backup/shard(w)/(w+'.json'); bp.parent.mkdir(parents=True,exist_ok=True)
  if not bp.exists(): bp.write_bytes(p.read_bytes())
  ctx['sec']=new
  p.write_text(json.dumps(ctx,ensure_ascii=False,separators=(',',':'))+'\n')
  changed.append(w)
print('removed empty editions from',len(changed),flush=True)
t=time.perf_counter()
for i in range(0,len(changed),1500):
 chunk=changed[i:i+1500]
 targets=['works/'+shard(w)+'/'+w for w in chunk]
 p=subprocess.run(['/root/bin/nift-4.24.0','build',*targets],cwd=ROOT/'works-and-authors',capture_output=True,text=True,timeout=300)
 if p.returncode: raise SystemExit('nift fail '+p.stderr[-1000:])
print('nift seconds',round(time.perf_counter()-t,3),flush=True)
(OUT/'cleanup-empty.json').write_text(json.dumps({'changed':len(changed),'seconds':round(time.perf_counter()-t,3)},indent=2))

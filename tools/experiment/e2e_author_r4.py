#!/usr/bin/env python3
import argparse,glob,gzip,json,os,subprocess,time
from pathlib import Path
ap=argparse.ArgumentParser(); ap.add_argument('--root',required=True); ap.add_argument('--project',default='works-and-authors'); ap.add_argument('--raw',required=True); ap.add_argument('--out',required=True); ap.add_argument('--suffix',default=' [r4-e2e]')
a=ap.parse_args(); root=Path(a.root); raw=Path(a.raw)
def shard(rid): return rid[-4:-1] if len(rid)>=4 else ('000'+rid)[-4:-1]
ids=[]
for fp in sorted((root/a.project/'generated/routes/authors').glob('b*.tsv.gz')):
 with gzip.open(fp,'rt',encoding='utf-8') as f:
  for line in f:
   if line.strip(): ids.append(line.split('\t',1)[0])
   if len(ids)>=20: break
 if len(ids)>=20: break
payload=None; rid=None
want={f'/authors/{i}':i for i in ids}
with gzip.open(raw/'ol_dump_authors_2026-11-30.txt.gz','rt',encoding='utf-8',errors='replace') as f:
 for line in f:
  p=line.rstrip('\n').split('\t',4)
  if len(p)>=5 and p[1] in want:
   rid=want[p[1]]; payload=json.loads(p[4]); break
if not payload: raise SystemExit('no author payload found')
orig=json.loads(json.dumps(payload)); payload=dict(payload); payload['name']=(payload.get('name') or '')+a.suffix
def run(label,pl):
 ev={'family':'authors','key':'/authors/'+rid,'id':rid,'op':'update','payload':pl}
 ep=f'/tmp/r4-e2e-{label}.jsonl'; open(ep,'w').write(json.dumps(ev,ensure_ascii=False)+'\n')
 out=Path(a.out+'.apply.json') if label=='apply' else Path(a.out+'.revert.json')
 env={**os.environ,'NIFT_BIN':'/root/bin/nift-4.24.0'}
 t=time.perf_counter()
 p=subprocess.run(['python3',str(root/'tools/incremental.py'),'--events',ep,'--redirects-dir',str(raw),'--report',str(out)],cwd=root,capture_output=True,text=True,env=env)
 if p.returncode: raise SystemExit(f'{label} failed: {p.stderr[-1000:]}')
 return {'wall_seconds':round(time.perf_counter()-t,5),'report':json.loads(out.read_text())}
res={'author':rid,'apply':run('apply',payload),'revert':run('revert',orig)}
page=root/a.project/'public/authors'/shard(rid)/(rid+'.html'); html=page.read_text(encoding='utf-8',errors='replace')
res['marker_absent_after_revert']=a.suffix not in html; res['checks']={'marker_absent_after_revert':res['marker_absent_after_revert']}
Path(a.out).write_text(json.dumps(res,indent=2)+'\n'); print(json.dumps({'author':rid,'apply':res['apply']['wall_seconds'],'revert':res['revert']['wall_seconds'],'check':res['marker_absent_after_revert']},indent=2))

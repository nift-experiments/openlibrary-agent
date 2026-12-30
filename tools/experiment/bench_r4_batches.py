#!/usr/bin/env python3
import argparse,gzip,hashlib,json,os,subprocess,time
from pathlib import Path
ap=argparse.ArgumentParser(); ap.add_argument('--root',required=True); ap.add_argument('--partition',type=int,default=0); ap.add_argument('--partitions',type=int,default=5); ap.add_argument('--raw',required=True); ap.add_argument('--sizes',default='1,10,100,1000'); ap.add_argument('--out',required=True)
a=ap.parse_args(); root=Path(a.root); raw=Path(a.raw); K=a.partition; N=a.partitions; MASK=(1<<64)-1
def phash(s):
 h=14695981039346656037
 for c in s.encode(): h^=c; h=(h*1099511628211)&MASK
 h^=h>>33; h=(h*0xff51afd7ed558ccd)&MASK; h^=h>>33; h=(h*0xc4ceb9fe1a85ec53)&MASK; h^=h>>33
 return h
def shard(rid): return rid[-4:-1] if len(rid)>=4 else ('000'+rid)[-4:-1]
def pick_works(n):
 ids=[]
 for fp in sorted((root/'works-and-authors/generated/routes/works').glob('b*.tsv.gz')):
  with gzip.open(fp,'rt',encoding='utf-8') as f:
   for line in f:
    if line.strip(): ids.append(line.split('\t',1)[0])
    if len(ids)>=n: return ids
 return ids
def sha(p):
 try: return hashlib.sha256(p.read_bytes()).hexdigest()
 except OSError: return None
sizes=[int(x) for x in a.sizes.split(',') if x.strip()]
works=pick_works(max(sizes)+5); res={'partition':K,'partitions':N,'mode':'agent','workloads':{}}
for n in sizes:
 wsel=works[:n]; baseline={w:sha(root/'works-and-authors/public/works'/shard(w)/(w+'.html')) for w in wsel}
 events=[]; revert=[]; added=[]
 j=0
 while len(added)<n:
  eid=f'OLR4B{K}{j:09d}M'; j+=1
  if phash('books/'+eid)%N!=K: continue
  wid=wsel[len(added)]; payload={'key':f'/books/{eid}','title':f'R4 Batch Edition {n} {len(added)}','works':[{'key':f'/works/{wid}'}],'publish_date':'2026','publishers':['Nift Labs Test Press'],'type':{'key':'/type/edition'}}
  events.append({'family':'editions','key':f'/books/{eid}','id':eid,'op':'add','payload':payload})
  revert.append({'family':'editions','key':f'/books/{eid}','id':eid,'op':'delete'})
  added.append(eid)
 ep=Path(f'/root/out/r4-batch-add-{n}.jsonl'); rp=Path(f'/root/out/r4-batch-del-{n}.jsonl')
 ep.write_text('\n'.join(json.dumps(e,ensure_ascii=False) for e in events)+'\n'); rp.write_text('\n'.join(json.dumps(e,ensure_ascii=False) for e in revert)+'\n')
 env={**os.environ,'NIFT_BIN':'/root/bin/nift-4.24.0'}
 def run(label,path):
  rep=Path(f'/root/out/r4-batch-{label}-{n}.json'); t=time.perf_counter()
  p=subprocess.run(['python3',str(root/'tools/incremental.py'),'--events',str(path),'--redirects-dir',str(raw),'--report',str(rep)],cwd=root,capture_output=True,text=True,env=env)
  if p.returncode: raise SystemExit(f'{label} {n} failed: {p.stderr[-1000:]}')
  return {'wall_seconds':round(time.perf_counter()-t,5),'report':json.loads(rep.read_text())}
 add=run('add',ep)
 sample_ok=all((root/'editions/public/books'/shard(eid)/(eid+'.html')).exists() for eid in added[:5])
 deleted=run('delete',rp)
 gone=all(not (root/'editions/public/books'/shard(eid)/(eid+'.html')).exists() for eid in added[:5])
 restored=all(sha(root/'works-and-authors/public/works'/shard(w)/(w+'.html'))==baseline[w] for w in wsel)
 res['workloads'][f'add_delete_editions_{n}']={'add':add,'delete':deleted,'outputs_exist':sample_ok,'outputs_removed':gone,'works_restored':restored}
 print(f'{n}: add={add["wall_seconds"]}s delete={deleted["wall_seconds"]}s exist={sample_ok} gone={gone} restored={restored}',flush=True)
Path(a.out).write_text(json.dumps(res,indent=2)+'\n')

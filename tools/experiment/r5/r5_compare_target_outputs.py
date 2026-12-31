#!/usr/bin/env python3
import argparse,concurrent.futures,hashlib,json,os,time
from pathlib import Path
ap=argparse.ArgumentParser(); ap.add_argument('--inc',required=True); ap.add_argument('--clean',required=True); ap.add_argument('--targets',required=True); ap.add_argument('--out',required=True); ap.add_argument('--workers',type=int,default=48); a=ap.parse_args()
root=Path(a.inc); tg=json.loads(Path(a.targets).read_text())
wa_out=root/'works-and-authors/public'; ed_out=root/'editions/public'
# derive clean paths from inc root sibling
incp=root; cleanp=Path(a.clean)
wa_i=incp/'works-and-authors/public'; wa_c=cleanp/'works-and-authors/public'
ed_i=incp/'editions/public'; ed_c=cleanp/'editions/public'
# workaround: inc root generated symlinks to /mnt/incctx; public symlinks to oct-out; clean to nov-out; actual paths resolved by OS
pairs=[]
for name in tg.get('works-and-authors',[]):
 rel=('index.html' if name=='/' else name+'.html')
 pairs.append((str(wa_i/rel),str(wa_c/rel),'wa/'+rel))
for name in tg.get('editions',[]):
 rel=name+'.html'
 pairs.append((str(ed_i/rel),str(ed_c/rel),'ed/'+rel))
# base pages/assets all files directly in public root and assets
for base_i,base_c,label in [(wa_i,wa_c,'wa'),(ed_i,ed_c,'ed')]:
 for p in sorted(base_i.iterdir()):
  if p.is_file() and p.name not in ('index.html','works.html','authors.html','about.html','rights.html','developers.html','search.html','books.html'):
   pairs.append((str(p),str(base_c/p.name),label+'/'+p.name))
 assets=[]
 for p in sorted((base_i/'assets').glob('*')):
  if p.is_file(): assets.append((str(p),str(base_c/'assets'/p.name),label+'/assets/'+p.name))
pairs+=assets
# add all base html files explicitly too
for label,bi,bc in [('wa',wa_i,wa_c),('ed',ed_i,ed_c)]:
 for p in sorted(bi.glob('*.html')):
  pairs.append((str(p),str(bc/p.name),label+'/'+p.name))
# dedupe
seen=set(); uniq=[]
for x in pairs:
 if x[2] not in seen: seen.add(x[2]); uniq.append(x)
pairs=uniq
# sample unchanged pages: first 3 files in each shard dir (excluding target rels)
target_set={x[2] for x in pairs}
samples=[]
for label,incbase,cleanbase in [('wa',wa_i,wa_c),('ed',ed_i,ed_c)]:
 fams=['works','authors'] if label=='wa' else ['books']
 for fam in fams:
  d=incbase/fam
  if not d.exists(): continue
  for sh in sorted(x.name for x in d.iterdir() if x.is_dir()):
   files=os.listdir(d/sh)
   cnt=0
   for f in sorted(files)[:6]:
    rel=label+'/'+fam+'/'+sh+'/'+f
    if rel in target_set: continue
    samples.append((str(d/sh/f),str(cleanbase/fam/sh/f),rel)); cnt+=1
    if cnt>=3: break
# limit unchanged sample to 10k deterministic
samples=samples[::max(1,len(samples)//10000)][:10000]
compare_pairs=pairs+samples
print('targets',len(tg.get('works-and-authors',[]))+len(tg.get('editions',[])),'base',len(pairs)-len(samples),'samples',len(samples),'total_pairs',len(compare_pairs),flush=True)
def check_chunk(chunk):
 miss=[]; diff=[]; n=0
 for pi,pc,rel in chunk:
  try:
   with open(pi,'rb') as f: bi=f.read()
  except FileNotFoundError: miss.append(('missing_inc',rel)); continue
  try:
   with open(pc,'rb') as f: bc=f.read()
  except FileNotFoundError: miss.append(('missing_clean',rel)); continue
  n+=1
  if bi!=bc: diff.append(rel)
 return n,miss,diff
chunks=[compare_pairs[i:i+500] for i in range(0,len(compare_pairs),500)]
t=time.time(); total=0; miss=[]; diff=[]
with concurrent.futures.ThreadPoolExecutor(max_workers=a.workers) as ex:
 for res in ex.map(check_chunk,chunks):
  total+=res[0]; miss+=res[1]; diff+=res[2]
dt=round(time.time()-t,2)
rep={'checked_files':total,'target_pairs':len(pairs),'sample_pairs':len(samples),'missing_count':len(miss),'extra_or_missing_files':miss[:20],'different_count':len(diff),'different_samples':diff[:20],'seconds':dt,'ok':not miss and not diff}
Path(a.out).write_text(json.dumps(rep,indent=2)+'\n'); print(json.dumps(rep,indent=2)); raise SystemExit(0 if rep['ok'] else 1)

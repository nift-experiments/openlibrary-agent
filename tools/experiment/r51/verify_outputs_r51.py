#!/usr/bin/env python3
import argparse,concurrent.futures,json,os,time,multiprocessing as mp
from pathlib import Path
WA_BASE=['index.html','works.html','authors.html','about.html','rights.html','developers.html','search.html']
ED_BASE=['books.html']
BASE_MAP={'/':'index.html','works':'works.html','authors':'authors.html','about':'about.html','rights':'rights.html','developers':'developers.html','search':'search.html','books':'books.html'}
WA_BASE_NAMES={'/','works','authors','about','rights','developers','search'}
ED_BASE_NAMES={'books'}

def path_dir(args):
 i,c,label=args; si=set(); sc=set()
 if i.exists(): si={e.name for e in os.scandir(i) if e.is_file()}
 if c.exists(): sc={e.name for e in os.scandir(c) if e.is_file()}
 return label,len(si),len(sc),len(sc-si),len(si-sc),sorted(sc-si)[:3],sorted(si-sc)[:3]

def check_chunk(chunk):
 miss=[]; diff=[]; n=0
 for pi,pc,rel in chunk:
  try: bi=Path(pi).read_bytes()
  except FileNotFoundError: miss.append(['missing_inc',rel]); continue
  try: bc=Path(pc).read_bytes()
  except FileNotFoundError: miss.append(['missing_clean',rel]); continue
  n+=1
  if bi!=bc: diff.append(rel)
 return n,miss,diff

def main():
 ap=argparse.ArgumentParser(); ap.add_argument('--inc',required=True); ap.add_argument('--clean',required=True); ap.add_argument('--targets',required=True); ap.add_argument('--out',required=True); ap.add_argument('--workers',type=int,default=48); ap.add_argument('--samples-per-dir',type=int,default=4); a=ap.parse_args()
 inc=Path(a.inc); clean=Path(a.clean); t0=time.time(); tg=json.loads(Path(a.targets).read_text())
 pairs=[]; record_targets=0; base_targets=set()
 for name in tg.get('works-and-authors',[]):
  if name in WA_BASE_NAMES:
   rel=BASE_MAP[name]; base_targets.add(('wa',rel))
  else:
   rel=name+'.html'; pairs.append((str(inc/'works-and-authors/public'/rel),str(clean/'works-and-authors/public'/rel),'wa/'+rel)); record_targets+=1
 for name in tg.get('editions',[]):
  if name in ED_BASE_NAMES:
   rel=BASE_MAP[name]; base_targets.add(('ed',rel))
  else:
   rel=name+'.html'; pairs.append((str(inc/'editions/public'/rel),str(clean/'editions/public'/rel),'ed/'+rel)); record_targets+=1
 # explicit all base pages and assets
 base_pairs=[]; asset_pairs=[]
 for label,proj,basefiles in [('wa','works-and-authors',WA_BASE),('ed','editions',ED_BASE)]:
  for rel in basefiles:
   base_pairs.append((str(inc/proj/'public'/rel),str(clean/proj/'public'/rel),label+'/'+rel))
  ad=clean/proj/'public/assets'
  if ad.exists():
   for p in sorted(ad.rglob('*')):
    if p.is_file():
     rel='assets/'+str(p.relative_to(ad)); asset_pairs.append((str(inc/proj/'public'/rel),str(p),label+'/'+rel))
 # dedupe
 seen=set(); uniq=[]
 for x in pairs+base_pairs+asset_pairs:
  if x[2] not in seen: seen.add(x[2]); uniq.append(x)
 non_sample=uniq; target_set={x[2] for x in non_sample}
 pairs_breakdown={'record_targets':record_targets,'base_targets_seen':len(base_targets),'base_pairs':len(base_pairs),'asset_pairs':len(asset_pairs),'non_sample_pairs':len(non_sample),'sample_pairs':0}
 # deterministic unchanged samples
 samples=[]; spd=a.samples_per_dir
 for label,proj in [('wa','works-and-authors'),('ed','editions')]:
  pub=clean/proj/'public'
  fams=['works','authors'] if label=='wa' else ['books']
  for fam in fams:
   fd=pub/fam
   if not fd.exists(): continue
   for sh in sorted(x.name for x in os.scandir(fd) if x.is_dir()):
    cnt=0
    for fn in sorted(os.listdir(fd/sh)):
     rel=f'{label}/{fam}/{sh}/{fn}'
     if rel in target_set: continue
     samples.append((str(inc/proj/'public'/fam/sh/fn),str(pub/fam/sh/fn),rel)); cnt+=1
     if cnt>=spd: break
 def run_pairs(ps):
  chunks=[ps[i:i+200] for i in range(0,len(ps),200)]; total=0; miss=[]; diff=[]
  with concurrent.futures.ThreadPoolExecutor(max_workers=a.workers) as ex:
   for n,m,d in ex.map(check_chunk,chunks):
    total+=n; miss+=m; diff+=d
  return total,miss,diff
 nt,miss,diff=run_pairs(non_sample); st,miss2,diff2=run_pairs(samples)
 pairs_breakdown['sample_pairs']=len(samples)
 # full output path inventory comparison per directory
 tasks=[]; dirs_missing=0; dirs_extra=0
 for label,proj in [('wa','works-and-authors'),('ed','editions')]:
  ip=inc/proj/'public'; cp=clean/proj/'public'
  dirs={Path('.')}
  for root,ds,fs in os.walk(cp): dirs.add(Path(root).relative_to(cp))
  for root,ds,fs in os.walk(ip): dirs.add(Path(root).relative_to(ip))
  for d in sorted(dirs): tasks.append((ip/d,cp/d,f'{label}/{d}'))
 inv={'dirs':len(tasks),'inc_files':0,'clean_files':0,'missing':0,'extra':0,'samples':[]}
 with concurrent.futures.ThreadPoolExecutor(max_workers=16) as ex:
  for label,ni,nc,mi,ma,ms,es in ex.map(path_dir,tasks):
   inv['inc_files']+=ni; inv['clean_files']+=nc; inv['missing']+=mi; inv['extra']+=ma
   if (mi or ma) and len(inv['samples'])<20: inv['samples'].append([label,'missing',ms,'extra',es])
 inv['ok']=inv['missing']==inv['extra']==0
 rep={'checked_non_sample':nt,'checked_samples':st,'missing_count':len(miss)+len(miss2),'different_count':len(diff)+len(diff2),'missing_samples':(miss+miss2)[:20],'different_samples':(diff+diff2)[:20],'breakdown':pairs_breakdown,'path_inventory':inv,'seconds':round(time.time()-t0,2),'ok':not miss and not miss2 and not diff and not diff2 and inv['ok']}
 Path(a.out).write_text(json.dumps(rep,indent=2)+'\n'); print(json.dumps({k:v for k,v in rep.items() if k not in ('missing_samples','different_samples')},indent=2)); import sys; sys.exit(0 if rep['ok'] else 1)
if __name__=='__main__': main()

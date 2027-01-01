#!/usr/bin/env python3
import argparse, hashlib, json, multiprocessing as mp, os, sys, time
from pathlib import Path

def cmp_dir(args):
    inc, clean, label = args
    inc=Path(inc); clean=Path(clean)
    if not inc.exists() and not clean.exists():
        return {'label':label,'missing':0,'extra':0,'different':0,'files':0,'samples':[]}
    def files(p):
        try: return sorted(e.name for e in os.scandir(p) if e.is_file())
        except FileNotFoundError: return []
    a=files(inc); b=files(clean); sa=set(a); sb=set(b)
    miss=sorted(sb-sa); extra=sorted(sa-sb); diff=[]; n=0
    for name in sorted(sa & sb):
        try:
            if (inc/name).read_bytes() != (clean/name).read_bytes():
                diff.append(name)
            else: n+=1
        except Exception:
            diff.append(name)
    return {'label':label,'missing':len(miss),'extra':len(extra),'different':len(diff),'files':n,
            'samples':[(label,'missing',x) for x in miss[:3]]+[(label,'extra',x) for x in extra[:3]]+[(label,'diff',x) for x in diff[:3]]}

def main():
    ap=argparse.ArgumentParser(); ap.add_argument('--inc',required=True); ap.add_argument('--clean',required=True); ap.add_argument('--workers',type=int,default=8); ap.add_argument('--out',required=True); a=ap.parse_args()
    inc=Path(a.inc); clean=Path(a.clean); t0=time.time(); tasks=[]
    for proj,fams in [('works-and-authors',['works','authors']),('editions',['books'])]:
        for fam in fams:
            ib=inc/proj/'generated/data/compact'/fam; cb=clean/proj/'generated/data/compact'/fam
            buckets=sorted({p.name for p in ib.iterdir() if p.is_dir()} | {p.name for p in cb.iterdir() if p.is_dir()})
            for s in buckets:
                tasks.append((str(ib/s),str(cb/s),f'{fam}/{s}'))
        # base page context files
        tasks.append((str(inc/proj/'generated/data/pages'),str(clean/proj/'generated/data/pages'),f'{proj}/pages'))
    total={'files':0,'missing':0,'extra':0,'different':0,'samples':[]}
    with mp.Pool(a.workers) as pool:
        for i,r in enumerate(pool.imap_unordered(cmp_dir,tasks,chunksize=4)):
            for k in ('files','missing','extra','different'): total[k]+=r[k]
            if r['samples'] and len(total['samples'])<20: total['samples'].extend(r['samples'][:3])
    total['task_dirs']=len(tasks); total['ok']=total['missing']==total['extra']==total['different']==0; total['seconds']=round(time.time()-t0,2)
    Path(a.out).write_text(json.dumps(total,indent=2)+'\n'); print(json.dumps({k:v for k,v in total.items() if k!='samples'},indent=2))
    sys.exit(0 if total['ok'] else 1)
if __name__=='__main__': main()

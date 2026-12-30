#!/usr/bin/env python3
import argparse,json,os,re,shutil,subprocess,time
from pathlib import Path
ap=argparse.ArgumentParser()
ap.add_argument('--partition',type=int,required=True); ap.add_argument('--partitions',type=int,default=5)
ap.add_argument('--dest',required=True); ap.add_argument('--localbase',required=True); ap.add_argument('--raw',required=True)
ap.add_argument('--workers',type=int,default=4); ap.add_argument('--shards',type=int,default=8); ap.add_argument('--mode',default='agent')
a=ap.parse_args(); dest=Path(a.dest); lb=Path(a.localbase); raw=a.raw; K=a.partition; N=a.partitions
repo='openlibrary-agent' if a.mode=='agent' else 'openlibrary'
if dest.exists(): shutil.rmtree(dest)
if lb.exists(): shutil.rmtree(lb)
dest.mkdir(parents=True); lb.mkdir(parents=True); Path('/root/out').mkdir(exist_ok=True)
subprocess.run(['tar','xzf',f'/root/in/ol-{a.mode}-r4.tgz','-C',str(dest)],check=True)
root=dest/repo
for p,sub in [('works-and-authors','wa'),('editions','ed')]:
 g=lb/sub; g.mkdir(parents=True)
 (root/p/'generated').symlink_to(g)
(root/'.build').mkdir(parents=True,exist_ok=True)
shutil.copy('/root/bin/ol-prepare-r4',root/'.build/ol-prepare'); os.chmod(root/'.build/ol-prepare',0o755); os.utime(root/'.build/ol-prepare',(2000000000,2000000000))
for d in ['shared/generated','benchmarks/out','verification/out']: (root/d).mkdir(parents=True,exist_ok=True)
env=os.environ.copy(); env['NIFT_BIN']='/root/in/nift-mon.sh'; env['NIFT_MON_LOG']=f'/root/out/nift-mon-r4-p{K}.jsonl'; env['NIFT_MON_FS']='/mnt/xfs'; env['OPENLIBRARY_RAW']=raw
report={'mode':a.mode,'partition_k':K,'partition_n':N,'stages':{},'detail':{}}
def parse_time(tf):
 try:
  txt=Path(tf).read_text(errors='replace'); m=re.search(r'Maximum resident set size \(kbytes\):\s*(\d+)',txt)
  if m: return {'max_rss_kib':int(m.group(1)),'max_rss_mib':round(int(m.group(1))/1024,2)}
 except Exception: pass
 return {}
def run(label,cmd,cwd,extra_env=None,timeout=86400):
 tf=f'/root/out/time-r4-p{K}-{label}.txt'; e=env.copy(); e.update(extra_env or {})
 t=time.perf_counter(); p=subprocess.run(['/usr/bin/time','-v','-o',tf]+cmd,cwd=cwd,env=e,capture_output=True,text=True,timeout=timeout)
 wall=round(time.perf_counter()-t,4); rec={'label':label,'command':cmd,'rc':p.returncode,'seconds':wall,'stdout_tail':p.stdout[-1200:],'stderr_tail':p.stderr[-1200:]}; rec.update(parse_time(tf))
 report['stages'][label]=wall; report['detail'][label]=rec
 Path(f'/root/out/r4-p{K}-{label}.log').write_text(p.stdout+'\n'+p.stderr)
 if p.returncode: raise SystemExit(f'{label} failed rc={p.returncode}: {(p.stdout+p.stderr)[-2000:]}')
 return rec
t0=time.perf_counter()
run('prepare',[str(root/'.build/ol-prepare'),'prepare','--root',str(root),'--mode',a.mode,'--raw',raw,'--redirects-dir',raw,'--projects','both','--workers',str(a.workers),'--bucket-workers',str(a.workers),'--partitions',str(N),'--partition',str(K)],root)
# move search sources to block volume, symlink SQLite output to local XFS
for p,sub in [('works-and-authors','wa'),('editions','ed')]:
 src=root/p/'generated/search'; dst=Path(f'/mnt/out/searchsrc-r4-p{K}-{sub}')
 if dst.exists(): shutil.rmtree(dst)
 if src.exists(): shutil.move(str(src),str(dst)); src.symlink_to(dst)
sql=lb/'search'; sql.mkdir(); (root/'shared/generated/search').symlink_to(sql)
run('nift_wa',['/root/in/nift-mon.sh','build','--all'],root/'works-and-authors',{'NIFT_MON_LOG':f'/root/out/nift-mon-r4-p{K}-wa.jsonl'})
run('nift_ed',['/root/in/nift-mon.sh','build','--all'],root/'editions',{'NIFT_MON_LOG':f'/root/out/nift-mon-r4-p{K}-ed.jsonl'})
run('search_build',['python3',str(root/'tools/build_search.py'),'--shards',str(a.shards)],root)
run('sitemaps',['python3',str(root/'tools/build_sitemaps.py')],root)
run('verify',[str(root/'.build/ol-prepare'),'verify','--root','.','--mode',a.mode,'--walk-outputs','--partitions',str(N),'--partition',str(K),'--families','works,authors,books','--workers',str(a.workers),'--sample','120','--out',str(root/f'verification/out/verify-go-p{K}.json')],root)
run('sqlite_identity',['python3','/root/in/check_sqlite_identity.py','--root',str(root),'--out',f'/root/out/sqlite-identity-p{K}.json','--partition',str(K),'--partitions',str(N)],root)
run('link_sample',['python3','/root/in/extract_links_sample.py','--root',str(root),'--out',f'/mnt/out/links-r4-p{K}.json','--partition',str(K),'--partitions',str(N),'--per-family','300'],root)
# copy compact routes for central source->route audit
rdst=Path(f'/mnt/out/routes-r4-p{K}')
if rdst.exists(): shutil.rmtree(rdst); rdst.mkdir(parents=True)
for proj in ['works-and-authors','editions']:
 src=root/proj/'generated/routes'
 dst=rdst/proj/'generated'/'routes'
 if src.exists(): shutil.copytree(src,dst,dirs_exist_ok=True)
report['seconds']=round(time.perf_counter()-t0,4)
(root/f'benchmarks/out/build-p{K}.json').write_text(json.dumps(report,indent=2)+'\n')
print(json.dumps({'partition':K,'seconds':report['seconds'],'stages':report['stages']},indent=2))

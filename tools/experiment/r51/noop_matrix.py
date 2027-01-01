#!/usr/bin/env python3
import argparse,json,os,re,statistics,subprocess,time,shutil
from pathlib import Path
NIFT='/mnt/out/bin/nift-4.25.0'
def parse_time(path):
 out={}
 for l in Path(path).read_text(errors='replace').splitlines():
  m=re.match(r'\s*([A-Za-z ]+?):\s+([0-9.]+)',l)
  if not m: continue
  k=m.group(1).strip().lower().replace(' ','_').replace('(','').replace(')',''); v=m.group(2)
  out[k]=float(v) if '.' in v else int(v)
 return out
def meta_sizes(p):
 n=0; total=0; entries=[]
 for f in p.rglob('*'):
  if f.is_file():
   sz=f.stat().st_size; n+=1; total+=sz
   if f.name in ('tracked.json','tracked-cache.bin','page-cache.bin','page-cache-delta.bin','tracked-overlay.bin','authoritative-fast.bin','authoritative-metadata'):
    entries.append({'name':f.name,'bytes':sz})
 return {'files':n,'bytes':total,'key':entries}
def mount_info(path):
 p=str(Path(path).resolve())
 best=None
 for l in open('/proc/mounts'):
  q=l.split(); mnt=q[1]
  if (p==mnt or p.startswith(mnt.rstrip('/')+'/')) and (best is None or len(mnt)>len(best[0])):
   best=(mnt,l.strip())
 return best
def main():
 ap=argparse.ArgumentParser(); ap.add_argument('--label',required=True); ap.add_argument('--project',required=True); ap.add_argument('--reps',type=int,default=3); ap.add_argument('--out',required=True); ap.add_argument('--drop-caches',action='store_true'); ap.add_argument('--env',action='append',default=[]); ap.add_argument('--cmd',action='append',default=[])
 a=ap.parse_args(); proj=Path(a.project); out=Path(a.out); runs=[]; commanded=a.cmd or ['build']
 for i in range(a.reps):
  if a.drop_caches:
   subprocess.run('sync; echo 3 > /proc/sys/vm/drop_caches',shell=True,check=True)
  tf=Path(f'/tmp/noop-time-{os.getpid()}-{i}.txt')
  env=os.environ.copy(); env['NIFT_AUTH_FAST_STATS']='1'; env['NIFT_TRACKED_STATS']='1'
  for e in a.env:
   k,v=e.split('=',1); env[k]=v
  cmd=['/usr/bin/time','-v','-o',str(tf),NIFT,*commanded]
  t=time.perf_counter(); p=subprocess.run(cmd,cwd=proj,env=env,capture_output=True,text=True,timeout=7200); wall=round(time.perf_counter()-t,3)
  tm=parse_time(tf); tf.unlink(missing_ok=True)
  rec={'rep':i,'wall_s':wall,'rc':p.returncode,'stdout_tail':p.stdout[-600:],'stderr_tail':p.stderr[-1200:],
       'auth_fast':('path=fast' in p.stderr), 'time':{k:tm.get(k) for k in ['elapsed_(wall_clock)_time','user_time_(seconds)','system_time_(seconds)','percent_of_cpu_this_job_got','maximum_resident_set_size_(kbytes)','file_system_inputs','file_system_outputs','major_(requiring_io)_page_faults','minor_(reclaiming_a_frame)_page_faults','swaps']}}
  runs.append(rec); print(a.label,rec['rep'],'wall',wall,'fast',rec['auth_fast'],'rc',p.returncode,flush=True)
 walls=[r['wall_s'] for r in runs]
 rep={'label':a.label,'project':str(proj),'command':commanded,'drop_caches':a.drop_caches,'env':a.env,'resolved_filesystem':mount_info(proj),
      'meta_before':None,'meta_after':meta_sizes(proj/'.nift'),'runs':runs,
      'wall_median':statistics.median(walls) if walls else None,'wall_min':min(walls) if walls else None,'wall_max':max(walls) if walls else None}
 out.parent.mkdir(parents=True,exist_ok=True); out.write_text(json.dumps(rep,indent=2)+'\n'); print(json.dumps({'label':a.label,'median':rep['wall_median'],'min':rep['wall_min'],'max':rep['wall_max']}))
if __name__=='__main__': main()

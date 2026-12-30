#!/usr/bin/env python3
import subprocess,os,json,hashlib,time,sys,shutil
from pathlib import Path
OUT=Path('/root/out'); HOSTS={1:'172.238.33.10',2:'172.232.190.64',3:'172.234.253.12',4:'172.232.182.58'}
def ssh_run(ip,cmd,timeout=1800,input=None):
 return subprocess.run(['ssh','-i','/root/.ssh/key4','-p','443','-o','StrictHostKeyChecking=no','-o','UserKnownHostsFile=/dev/null','-o','LogLevel=ERROR','root@'+ip,cmd],input=input,text=True,capture_output=True,timeout=timeout)
allr=Path('/mnt/out/allroutes'); alll=Path('/mnt/out/alllinks')
if allr.exists(): shutil.rmtree(allr)
if alll.exists(): shutil.rmtree(alll)
allr.mkdir(parents=True); alll.mkdir(parents=True)
manifest={'partitions':{},'started':time.strftime('%FT%TZ',time.gmtime())}
for k in range(5):
 print('copy routes',k,flush=True)
 dst=allr/f'p{k}'; dst.mkdir(parents=True)
 if k==0:
  subprocess.run(['cp','-r','/mnt/out/routes-r4-p0/.',str(dst)],check=True)
  shutil.copy('/mnt/out/links-r4-p0.json',str(alll/f'p0.json'))
 else:
  ip=HOSTS[k]
  r=subprocess.run(['ssh','-i','/root/.ssh/key4','-p','443','-o','StrictHostKeyChecking=no','-o','UserKnownHostsFile=/dev/null','-o','LogLevel=ERROR','root@'+ip,f'tar cf - -C /mnt/out/routes-r4-p{k} . '],capture_output=True,timeout=1800)
  if r.returncode: raise SystemExit(f'tar routes {k} failed {r.stderr[-500:]}')
  p=subprocess.run(['tar','xf','-','-C',str(dst)],input=r.stdout,capture_output=True,timeout=600)
  if p.returncode: raise SystemExit(f'untar routes {k} failed {p.stderr[-500:]}')
  r=ssh_run(ip,f'cat /mnt/out/links-r4-p{k}.json')
  if r.returncode: raise SystemExit(f'links {k} failed')
  (alll/f'p{k}.json').write_text(r.stdout)
 # verify checksums of route trees against source
 def tree_manifest(root):
  files=[]
  for p in sorted(Path(root).rglob('*')):
   if p.is_file(): files.append(f'{p.relative_to(root)}\t{p.stat().st_size}')
  return hashlib.sha256(('\n'.join(files)+'\n').encode()).hexdigest(),len(files)
 local_sha,local_n=tree_manifest(dst)
 if k==0:
  source_sha,source_n=tree_manifest('/mnt/out/routes-r4-p0')
 else:
  ip=HOSTS[k]
  r=ssh_run(ip,f'''python3 - <<'P'
import hashlib,os
root='/mnt/out/routes-r4-p{k}'
files=[]
for dp,dn,fn in os.walk(root):
 for f in fn:
  p=os.path.join(dp,f); files.append(os.path.relpath(p,root)+'\\t'+str(os.path.getsize(p)))
files.sort(); print(hashlib.sha256(('\\n'.join(files)+'\\n').encode()).hexdigest(),len(files))
P''')
  source_sha,source_n=r.stdout.strip().split()
 link=json.loads((alll/f'p{k}.json').read_text())
 ok=(local_sha==source_sha and local_n==int(source_n))
 manifest['partitions'][str(k)]={'route_files':local_n,'route_sha256':local_sha,'source_match':ok, 'links_ok':bool(link.get('links')) and link.get('partition_k')==k and link.get('contexts_scanned',0)>=300,'link_observations':len(link.get('links',[])),'link_sources':link.get('contexts_scanned'),'links_partition':link.get('partition_k')}
 print(k,manifest['partitions'][str(k)],flush=True)
 if not ok: raise SystemExit(f'route transfer mismatch p{k}')
 if not manifest['partitions'][str(k)]['links_ok']: raise SystemExit(f'link sample not ok p{k}')
manifest['ok']=all(v['source_match'] and v['links_ok'] for v in manifest['partitions'].values())
manifest['finished']=time.strftime('%FT%TZ',time.gmtime())
(OUT/'r4-transfer-verify.json').write_text(json.dumps(manifest,indent=2)+'\n')
print('TRANSFER_OK',manifest['ok'],flush=True)
# linkcheck
p=subprocess.run(['/root/bin/ol-prepare-r4','linkcheck','--routes',str(allr),'--links-dir',str(alll),'--partitions','5','--out','/root/out/r4-linkcheck.json'],capture_output=True,text=True,timeout=1800)
(OUT/'r4-linkcheck.log').write_text(p.stdout+'\n'+p.stderr)
print('linkcheck rc',p.returncode,p.stdout[-800:],p.stderr[-500:],flush=True)
# sourcecheck (detached-safe nohup started via shell below? run sync)
t=time.perf_counter()
p=subprocess.run(['/root/bin/ol-prepare-r4','sourcecheck','--raw','/mnt/out/raw/ol_dump_2026-11-30','--routes',str(allr),'--partitions','5','--out','/root/out/r4-sourcecheck.json'],capture_output=True,text=True,timeout=7200)
(OUT/'r4-sourcecheck.log').write_text(p.stdout+'\n'+p.stderr)
print('sourcecheck rc',p.returncode,'seconds',round(time.perf_counter()-t,2),p.stdout[-1200:],p.stderr[-800:],flush=True)
(OUT/'r4-audit.done').write_text('DONE\n')

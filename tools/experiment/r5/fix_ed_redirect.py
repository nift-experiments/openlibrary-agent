#!/usr/bin/env python3
import hashlib,json,subprocess
from pathlib import Path
diffs=[l.strip() for l in open('/root/manifests/ed-diffs.txt') if l.strip()]
# get expected clean hashes via grep
lines=subprocess.run(['grep','-F','-f','/root/manifests/ed-diffs.txt','/root/manifests/clean-ed.txt'],capture_output=True,text=True,check=True).stdout.splitlines()
exp={}
for l in lines:
 parts=l.split(None,1); exp[parts[1].strip()]=parts[0]
print('expected',len(exp),'diffs',len(diffs))
def encode(ctx):
 s=json.dumps(ctx,ensure_ascii=False,separators=(',',':'))
 s=s.replace('&','\\u0026').replace('<','\\u003c').replace('>','\\u003e').replace('\u2028','\\u2028').replace('\u2029','\\u2029')
 return s.encode()
fixed=0; failed=[]
for rel in diffs:
 p=Path('/mnt/incctx/oct/ed')/rel
 ctx=json.loads(p.read_bytes())
 # author redirect fix
 for a in ctx.get('au',[]):
  if a.get('i')=='OL5816217A':
   a.clear(); a.update({'i':'OL408879A','n':'Eleanor Hodgman Porter','u':'/authors/OL408879A'})
 # cross-bucket work placeholder fix
 for sec in ctx.get('sec',[]):
  if sec.get('h')=='Works':
   for r in sec.get('r',[]):
    if r.get('l')=='OL14850262W' and r.get('u')=='/works/OL14850262W':
     r.pop('u',None); r['v']='Work record OL14850262W'
 b=encode(ctx); h=hashlib.sha256(b).hexdigest()
 if h==exp.get(rel):
  p.write_bytes(b); fixed+=1
 else:
  failed.append((rel,h,exp.get(rel)))
print('fixed',fixed,'failed',len(failed),'samples',failed[:3])
open('/root/manifests/fix-ed-result.json','w').write(json.dumps({'fixed':fixed,'failed':failed},indent=2))

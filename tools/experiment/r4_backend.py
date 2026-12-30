#!/usr/bin/env python3
import argparse,gzip,hashlib,json,os,sys,threading,time
from concurrent.futures import ThreadPoolExecutor
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlparse,parse_qs,unquote
sys.path.insert(0,'/root/in')
import search_lib
ap=argparse.ArgumentParser()
ap.add_argument('--partition',type=int,required=True); ap.add_argument('--partitions',type=int,default=5)
ap.add_argument('--wa-public',required=True); ap.add_argument('--ed-public',required=True)
ap.add_argument('--search-root',required=True); ap.add_argument('--redirects',required=True); ap.add_argument('--sitemaps',required=True)
ap.add_argument('--host',default='0.0.0.0'); ap.add_argument('--port',type=int,default=8090)
ap.add_argument('--search-workers',type=int,default=8)
a=ap.parse_args(); WA=Path(a.wa_public); ED=Path(a.ed_public); SR=Path(a.search_root); SM=Path(a.sitemaps)
MAN=json.loads((SR/'manifest.json').read_text()); NSH=int(MAN['shards'])
SEARCH_POOL=ThreadPoolExecutor(max_workers=max(1,a.search_workers),thread_name_prefix='search')
def shard(rid): return rid[-4:-1] if len(rid)>=4 else ('000'+rid)[-4:-1]
redirects={}
with gzip.open(a.redirects,'rt',encoding='utf-8',errors='replace') as f:
 for line in f:
  p=line.rstrip('\n').split('\t')
  if len(p)>=2: redirects[p[0]]=p[1]
BASE={'/':'index.html','/works':'works.html','/authors':'authors.html','/books':'books.html','/about':'about.html','/rights':'rights.html','/developers':'developers.html','/search':'search.html'}
class H(BaseHTTPRequestHandler):
 protocol_version='HTTP/1.1'
 def log_message(self,*args): pass
 def send_bytes(self,code,body,ctype='text/html; charset=utf-8',extra=None,cache=True,etag=None,lastmod=None):
  if isinstance(body,str): body=body.encode()
  etag=etag or '"'+hashlib.sha256(body).hexdigest()[:24]+'"'
  if self.headers.get('If-None-Match')==etag:
   self.send_response(304); self.send_header('ETag',etag); self.send_header('Content-Length','0'); self.end_headers(); return
  ae=self.headers.get('Accept-Encoding','')
  gz='gzip' in ae and len(body)>512
  if gz: body=gzip.compress(body,compresslevel=1,mtime=0)
  self.send_response(code); self.send_header('Content-Type',ctype); self.send_header('Content-Length',str(len(body)))
  self.send_header('ETag',etag); self.send_header('Vary','Accept-Encoding')
  if lastmod: self.send_header('Last-Modified',lastmod)
  if cache: self.send_header('Cache-Control','public, max-age=300')
  if gz: self.send_header('Content-Encoding','gzip')
  for k,v in (extra or {}).items(): self.send_header(k,v)
  self.end_headers()
  if self.command!='HEAD': self.wfile.write(body)
 def do_HEAD(self): self.do_GET()
 def do_GET(self):
  u=urlparse(self.path); path=unquote(u.path)
  try:
   if path=='/health':
    return self.send_bytes(200,json.dumps({'ok':True,'partition':a.partition,'partitions':a.partitions,'search_shards':NSH}),'application/json',cache=False)
   if path=='/sitemaps-index':
    names=sorted(p.name for p in SM.glob('*.xml.gz'))+sorted(p.name for p in SM.glob('*.xml'))
    return self.send_bytes(200,json.dumps({'files':names}),'application/json',cache=False)
   if path.startswith('/sitemaps/'):
    name=path[len('/sitemaps/'):]
    if '/' in name or name.startswith('.'): return self.send_bytes(404,'not found','text/plain',cache=False)
    p=SM/name
    if not p.exists(): return self.send_bytes(404,'not found','text/plain',cache=False)
    return self.send_bytes(200,p.read_bytes(),'application/xml',cache=True)
   if path=='/api/search':
    qs=parse_qs(u.query); q=qs.get('q',[''])[0]; fam=qs.get('family',[''])[0]; page=max(1,int(qs.get('page',['1'])[0])); per=min(500,max(1,int(qs.get('per_page',['20'])[0]))); limit=min(500,max(per,int(qs.get('limit',[str(per)])[0])))
    res=search_lib.query_search(SR,NSH,q,fam,1,limit,executor=SEARCH_POOL)
    return self.send_bytes(200,json.dumps(res),'application/json',cache=False)
   if path in redirects:
    return self.send_bytes(301,'', 'text/html',{'Location':redirects[path]},cache=False)
   if path == '/books':
    p=ED/'books.html'
   elif path in BASE:
    p=WA/BASE[path]
   elif path.startswith('/assets/'):
    p=WA/path.lstrip('/')
   elif path.startswith('/works/') or path.startswith('/authors/'):
    parts=path.strip('/').split('/')
    if len(parts)!=2 or not parts[1].startswith('OL'): return self.send_bytes(404,'not found','text/plain',cache=False)
    p=WA/parts[0]/shard(parts[1])/(parts[1]+'.html')
   elif path.startswith('/books/'):
    parts=path.strip('/').split('/')
    if len(parts)!=2 or not parts[1].startswith('OL'): return self.send_bytes(404,'not found','text/plain',cache=False)
    p=ED/'books'/shard(parts[1])/(parts[1]+'.html')
   else:
    return self.send_bytes(404,'not found','text/plain',cache=False)
   try: rp=p.resolve(); rp.relative_to((WA if str(p).startswith(str(WA)) else ED).resolve())
   except Exception: return self.send_bytes(404,'not found','text/plain',cache=False)
   if not rp.is_file(): return self.send_bytes(404,'not found','text/plain',cache=False)
   ctype='text/html; charset=utf-8'
   if rp.suffix=='.css': ctype='text/css; charset=utf-8'
   elif rp.suffix=='.js': ctype='application/javascript; charset=utf-8'
   elif rp.suffix=='.svg': ctype='image/svg+xml'
   elif rp.suffix in ('.png','.jpg','.jpeg','.webp','.ico'): ctype='image/'+rp.suffix.lstrip('.')
   lm=self.date_time_string(rp.stat().st_mtime)
   self.send_bytes(200,rp.read_bytes(),ctype,cache=True,lastmod=lm)
  except BrokenPipeError: pass
  except Exception as e:
   try: self.send_bytes(500,'internal error: '+str(e)[:200],'text/plain',cache=False)
   except Exception: pass
if __name__=='__main__':
 print(f'backend partition {a.partition} on {a.host}:{a.port} redirects={len(redirects)}',flush=True)
 ThreadingHTTPServer((a.host,a.port),H).serve_forever()

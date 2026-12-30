#!/usr/bin/env python3
import argparse,concurrent.futures,gzip,json,time,urllib.request,urllib.error
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from urllib.parse import urlparse,parse_qs,unquote,urlencode
ap=argparse.ArgumentParser()
ap.add_argument('--backends',required=True,help='comma-separated http://ip:port for p0..')
ap.add_argument('--public-base',default='https://openlibrary.lab.nift.dev')
ap.add_argument('--host',default='0.0.0.0'); ap.add_argument('--port',type=int,default=8080)
ap.add_argument('--partitions',type=int,default=5)
a=ap.parse_args(); BACK=[x.strip().rstrip('/') for x in a.backends.split(',')]
MASK=(1<<64)-1
def phash(s):
 h=14695981039346656037
 for c in s.encode(): h^=c; h=(h*1099511628211)&MASK
 h^=h>>33; h=(h*0xff51afd7ed558ccd)&MASK; h^=h>>33; h=(h*0xc4ceb9fe1a85ec53)&MASK; h^=h>>33
 return h
def part_of(fam,rid): return phash(fam+'/'+rid)%len(BACK)
class NoRedirect(urllib.request.HTTPRedirectHandler):
 def redirect_request(self,*args,**kwargs): return None
OPENER=urllib.request.build_opener(NoRedirect())
def fetch(url,method='GET',headers=None,timeout=30,data=None):
 req=urllib.request.Request(url,method=method,headers=headers or {},data=data)
 try:
  with OPENER.open(req,timeout=timeout) as r: return r.status,dict(r.headers),r.read()
 except urllib.error.HTTPError as e: return e.code,dict(e.headers),e.read()
 except Exception as e: return 503,{},json.dumps({'error':'backend unavailable','detail':str(e)[:200]}).encode()
class H(BaseHTTPRequestHandler):
 protocol_version='HTTP/1.1'
 def log_message(self,*args): pass
 def out(self,code,body,ctype='text/html; charset=utf-8',headers=None,compress=True):
  if isinstance(body,str): body=body.encode()
  hdrs=dict(headers or {})
  if compress and 'gzip' in self.headers.get('Accept-Encoding','') and len(body)>512:
   body=gzip.compress(body,compresslevel=1,mtime=0); hdrs['Content-Encoding']='gzip'; hdrs['Vary']='Accept-Encoding'
  self.send_response(code); self.send_header('Content-Type',ctype); self.send_header('Content-Length',str(len(body)))
  for k,v in hdrs.items(): self.send_header(k,v)
  self.end_headers()
  if self.command!='HEAD': self.wfile.write(body)
 def do_HEAD(self): self.do_GET()
 def do_GET(self):
  u=urlparse(self.path); path=unquote(u.path)
  try:
   if path=='/health':
    st={}
    def one(i):
     c,_,b=fetch(BACK[i]+'/health',timeout=5)
     return i,c,b.decode(errors='replace')[:200]
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(BACK)) as ex:
     for i,c,b in ex.map(one,range(len(BACK))): st[str(i)]={'ok':c==200,'status':c}
    return self.out(200 if all(v['ok'] for v in st.values()) else 503,json.dumps({'ok':all(v['ok'] for v in st.values()),'backends':st}),'application/json',{'Cache-Control':'no-store'})
   if path.startswith('/sitemaps/'):
    rest=path[len('/sitemaps/'):]
    if rest=='sitemap-index.xml':
     # build unified index from each backend list
     entries=[]
     def one(i): return i,fetch(BACK[i]+'/sitemaps-index',timeout=15)
     with concurrent.futures.ThreadPoolExecutor(max_workers=len(BACK)) as ex: results=list(ex.map(one,range(len(BACK))))
     for i,(c,h,b) in results:
      if c!=200: continue
      for n in json.loads(b).get('files',[]):
       if i!=0 and n.startswith('sitemap-base-'): continue
       entries.append(f'{a.public_base}/sitemaps/p{i}/{n}')
     xml='<?xml version="1.0" encoding="UTF-8"?>\n<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">\n'+''.join(f'<sitemap><loc>{e}</loc></sitemap>\n' for e in entries)+'</sitemapindex>\n'
     return self.out(200,xml,'application/xml',{'Cache-Control':'public, max-age=300'})
    if '/' in rest:
     ps,fn=rest.split('/',1); i=int(ps[1:]); c,h,b=fetch(BACK[i]+'/sitemaps/'+fn,timeout=30)
     return self.out(c,b,h.get('Content-Type','application/xml'),{'Cache-Control':h.get('Cache-Control','public, max-age=300')})
    return self.out(404,'not found','text/plain')
   if path=='/api/search':
    qs=parse_qs(u.query); page=max(1,int(qs.get('page',['1'])[0])); per=min(100,max(1,int(qs.get('per_page',['20'])[0])))
    limit=min(500,max(per,page*per))
    q=qs.get('q',[''])[0]; fam=qs.get('family',[''])[0]
    p2=dict(qs); p2['page']=['1']; p2['per_page']=[str(limit)]; p2.pop('limit',None)
    qstr=urlencode({k:v[0] for k,v in p2.items()})
    def one(i):
     c,h,b=fetch(BACK[i]+'/api/search?'+qstr,timeout=60)
     if c!=200: return i,None,None,str(c)
     try: return i,json.loads(b),None,None
     except Exception as e: return i,None,None,str(e)
    errs=[]; results=[]; total=0
    with concurrent.futures.ThreadPoolExecutor(max_workers=len(BACK)) as ex:
     for i,j,_,err in ex.map(one,range(len(BACK))):
      if err: errs.append(i); continue
      total+=j.get('total',0); results.extend(j.get('results',[]))
    results.sort(key=lambda r:r.get('rank',1e30)); off=(page-1)*per
    resp={'query':q,'total':total,'page':page,'per_page':per,'results':results[off:off+per],'backends_ok':len(BACK)-len(errs),'backend_errors':errs}
    return self.out(200 if not errs else 503,json.dumps(resp),'application/json',{'Cache-Control':'no-store'})
   # static routing
   parts=path.strip('/').split('/')
   idx=0
   if len(parts)==2 and parts[0] in ('works','authors','books'):
    idx=part_of(parts[0],parts[1])
   hdrs={k:v for k,v in self.headers.items() if k.lower() in ('accept-encoding','if-none-match','if-modified-since','user-agent')}
   hdrs['Accept-Encoding']='identity'
   c,bh,body=fetch(BACK[idx]+self.path,headers=hdrs,timeout=30)
   if c==503:
    return self.out(503,f'<h1>Partition {idx} unavailable</h1><p>The requested record belongs to partition {idx}, which is temporarily unavailable. Other partitions remain available.</p>','text/html; charset=utf-8',{'Cache-Control':'no-store','Retry-After':'30'})
   outh={}
   for k in ['Location','Last-Modified','ETag','Cache-Control','Content-Disposition']:
    if k in bh: outh[k]=bh[k]
   if c in (301,302): outh.setdefault('Cache-Control','public, max-age=3600')
   self.out(c,body,bh.get('Content-Type','text/html; charset=utf-8'),outh,compress=(c==200 and str(bh.get('Content-Type','')).startswith(('text/html','application/json','text/css','application/javascript','image/svg'))))
  except BrokenPipeError: pass
  except Exception as e:
   try: self.out(500,'internal error: '+str(e)[:200],'text/plain')
   except Exception: pass
if __name__=='__main__':
 print(f'router on {a.host}:{a.port} backends={BACK}',flush=True)
 ThreadingHTTPServer((a.host,a.port),H).serve_forever()

(function(){
  const form=document.querySelector('.search-page-form');
  const results=document.getElementById('search-results');
  const status=document.getElementById('search-status');
  if(!form||!results)return;
  const params=new URLSearchParams(location.search);
  if(params.get('q')!==null){document.getElementById('q').value=params.get('q')||'';}
  if(params.get('family')){document.getElementById('family').value=params.get('family');}
  async function run(page){
    const q=document.getElementById('q').value.trim();
    const family=document.getElementById('family').value;
    if(!q){return;}
    status.textContent='Searching…';
    const u=new URL('/api/search',location.origin);u.searchParams.set('q',q);if(family)u.searchParams.set('family',family);if(page)u.searchParams.set('page',page);
    try{
      const r=await fetch(u);const d=await r.json();
      if(!r.ok)throw new Error(d.error||'Search failed');
      status.textContent=d.total+' result'+(d.total===1?'':'s')+' for “'+q+'”';
      results.innerHTML=d.results.map(x=>{
        const authors=(x.authors||[]).join(', ');
        return '<article class="search-result"><h2><a href="'+x.url.replace(/"/g,'&quot;')+'">'+esc(x.title||'(untitled)')+'</a></h2>'+
          (authors?'<p class="search-meta">'+esc(authors)+'</p>':'')+
          (x.publish_date?'<p class="search-meta">'+esc(x.publish_date)+'</p>':'')+
          (x.description?'<p>'+esc(x.description.slice(0,240))+'</p>':'')+
          '<p class="search-meta">'+esc(x.family)+' · '+esc(x.id)+'</p></article>';
      }).join('');
      if(d.results.length<d.per_page && d.total>d.results.length){/* partial */}
    }catch(e){status.textContent='Search unavailable: '+e.message;}
  }
  function esc(s){return String(s).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));}
  form.addEventListener('submit',e=>{e.preventDefault();run(1);});
  if(params.get('q'))run(1);
})();

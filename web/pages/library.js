'use strict';
function readSeasonLayout(){
 try{return localStorage.getItem('mediaflow.seasons.layout')==='list'?'list':'wall'}
 catch{return 'wall'}
}
const libraryPage = {
 state:()=>({
  health:{},healthKind:'',healthLimit:60,repairMarked:[],libraryChoice:null,librarySeen:'',libraryHidden:'',
 editionData:{items:[]},editionQuery:'',editionFilter:'all',editionLimit:24,
  seasonLayout:readSeasonLayout(),seasonSelection:'',
  tracking:{items:[]},seasonQuery:'',seasonFilter:'all',seasonLimit:24,checking:'',seasonsAt:0,
 downloads:null,downloadQuery:'',rebind:null
 }),
 computed:{
  seasonPlans(){
   const plans=new Map(),now=this.studioMinute*60;
   for(const show of this.tracking.calendar||[]){
    const slots=show.slots.filter(slot=>!slot.collected).map(slot=>{
     const date=slot.at?airBeijing(slot.at).slice(0,10):slot.date;
     const status=airStatus(show,slot,now,date===airBeijing(now).slice(0,10));
     const time=slot.at?(slot.estimated?'约 ':'')+airClock(slot.at):'时间待定';
     const details=airDetail(show,slot,now).hint.split('\n').slice(2).join(' · ');
     return {date,time,episode:slot.episode,status,details,at:slot.at||0}
    }).sort((a,b)=>a.date.localeCompare(b.date)||a.at-b.at||a.episode-b.episode);
    plans.set(this.seasonKey(show),{slots,note:show.note})
   }
   return plans
  },
  calendar(){
   if(!this.tracking.calendar)return this.tracking.items.filter(s=>s.next_date).sort((a,b)=>a.next_date.localeCompare(b.next_date));
   const shows=[];
   for(const s of this.tracking.items){
    const slot=this.seasonPlans.get(this.seasonKey(s))?.slots.find(e=>e.at?e.at>this.studioMinute*60:e.date>=airBeijing(this.studioMinute*60).slice(0,10));
    if(slot)shows.push({...s,next_date:slot.date,next:slot.episode,clock:slot.time})
   }
   return shows.sort((a,b)=>a.next_date.localeCompare(b.next_date)||a.clock.localeCompare(b.clock))
  },
  downloadRows(){return (this.downloads?.items||[]).filter(d=>[d.name,d.title].join(' ').toLowerCase().includes(this.downloadQuery.toLowerCase()))},
  selectedSeason(){return this.seasonSelection&&this.tracking.items.find(s=>this.seasonKey(s)===this.seasonSelection)},
  seasonRows(){
   const q=this.seasonQuery.trim().toLowerCase();
   return this.tracking.items.filter(s=>{
    if(q&&![s.title,s.provider,s.id,...Object.keys(s.folders)].join(' ').toLowerCase().includes(q))return false;
    return this.seasonFilter==='all'||(this.seasonFilter==='serial'&&s.folders.Serial)||
      (this.seasonFilter==='gaps'&&s.missing.length)||(this.seasonFilter==='multiple'&&s.duplicates.length)||s.state===this.seasonFilter
   })
  },
  seasonStats(){
   const items=this.tracking.items;
   return [['all','全部',items.length],['serial','连载目录',items.filter(s=>s.folders.Serial).length],['gaps','有缺集',items.filter(s=>s.missing.length).length],
    ['multiple','多版本',items.filter(s=>s.duplicates.length).length],['issue','需处理',items.filter(s=>s.state==='issue').length]]
  },
  editionRows(){
   const q=this.editionQuery.toLowerCase();
   return this.editionData.items.filter(g=>{
    if(this.editionFilter==='held'&&!g.versions.some(v=>v.held))return false;
    if(this.editionFilter==='live'&&this.liveVersions(g).length<2)return false;
    return !q||[g.title,g.id,g.provider,...g.versions.map(v=>v.file)].join(' ').toLowerCase().includes(q)
   })
  },
  heldVersions(){return this.editionData.items.flatMap(g=>g.versions.filter(v=>v.held))},
  findings(){return (this.health.report?.items||[]).filter(f=>!this.healthKind||f.kind===this.healthKind)},
  artworkRows(){
   const groups=new Map();
   for(const f of this.health.report?.artwork||[]){
    if(!groups.has(f.record_id))groups.set(f.record_id,{id:f.record_id,images:[]});
    groups.get(f.record_id).images.push(f)
   }
   return [...groups.values()]
  },
  repairRows(){
   const groups=new Map();
   for(const f of this.findings){
    if(!f.record_id||f.kind!=='文件缺失')continue;
    if(!groups.has(f.record_id))groups.set(f.record_id,{id:f.record_id,paths:[],video:false});
    const row=groups.get(f.record_id);
    row.paths.push(f.path);
    if(f.video)row.video=true
   }
   return [...groups.values()]
  },
  repairSelection(){return this.repairRows.filter(row=>this.repairMarked.includes(row.id))},
  otherFindings(){return this.findings.filter(f=>!f.record_id||f.kind!=='文件缺失')},
  libraryJob(){return this.data.library_job||{}},
  libraryBusy(){return this.busy||this.libraryJob.running},
 },
 methods:{
  fitPoster({target:img}){
   img.hidden=false;
   img.style.scale='';
   // Older TMDB w500 posters sometimes have black padding baked into
   // a 500×750 JPEG. Never change the file or zoom every dark poster.
   if(img.naturalWidth!==500||img.naturalHeight!==750)return;
   const canvas=document.createElement('canvas');
   canvas.width=40;
   canvas.height=750;
   const ctx=canvas.getContext('2d');
   if(!ctx)return;
   let pixels;
   try{
    ctx.drawImage(img,0,0,canvas.width,canvas.height);
    pixels=ctx.getImageData(0,0,canvas.width,canvas.height).data;
   }catch{return} // Canvas readback can be disabled by browser privacy settings.
   const darkRow=y=>{
    const start=y*canvas.width*4;
    for(let i=start;i<start+canvas.width*4;i+=4){
     if(pixels[i]+pixels[i+1]+pixels[i+2]>48)return false;
    }
    return true;
   };
   let top=0,bottom=0;
   while(top<=125&&darkRow(top))top++;
   while(bottom<=125&&darkRow(749-bottom))bottom++;
   const edge=Math.max(top,bottom);
   if(Math.min(top,bottom)<4||edge>125||Math.abs(top-bottom)>3)return;
   // Account for any rows already clipped by object-fit: cover.
   const cover=Math.max(1,img.clientWidth*1.5/img.clientHeight);
   const scale=750/(750-2*(edge+1))/cover;
   if(scale>1)img.style.scale=String(scale);
  },
  seasonKey(s){return [s.provider,s.id,s.season].join('/')},
  episodeRanges(numbers){
   const ranges=[];
   for(let i=0;i<numbers.length;i++){
    let first=numbers[i];while(i+1<numbers.length&&numbers[i+1]===numbers[i]+1)i++;
    ranges.push(first===numbers[i]?String(first):first+'–'+numbers[i])
   }
   return ranges.join('、')
  },
  recheck(s){
   const active=!this.data.paused&&(this.tracking.archive||this.tracking.upgrade);
   if(active&&!window.confirm('复查「'+s.title+'」第 '+s.season+' 季？将按已开启的选项执行'+[this.tracking.archive?'完结归档':'',this.tracking.upgrade?'蓝光洗版（暂存旧版）':''].filter(Boolean).join('和')+'。下载源保留。'))return;
   this.run(async()=>{
    this.checking=this.seasonKey(s);
    try{
     await api('seasons/recheck','POST',{provider:s.provider,id:s.id,season:s.season});
     this.notify('本季复查完成')
    }finally{this.checking='';this.seasonsAt=0;await this.refresh()}
   })
  },
  refreshEmby(id){
   this.run(async()=>{
    await api('records/'+id+'/emby','POST',{});
    this.notify('已排队补发该视频的 Emby 刷新请求，提交结果见通知中心')
   })
  },
  setSeasonLayout(value){
   this.closeSeason();
   this.seasonLayout=value;
   try{localStorage.setItem('mediaflow.seasons.layout',value)}
   catch{/* Private browsing can disable preference storage. */}
  },
  openSeason(s){
   this.toast=null;
   this.seasonSelection=this.seasonKey(s);
   this.$nextTick(()=>this.$refs.seasonDialog?.showModal())
  },
  closeSeason(){
   this.$refs.seasonDialog?.close();
   this.seasonSelection='';this.rebind=null
  },
  liveVersions(g){return g.versions.filter(v=>!v.held)},
  editionAction(g,v,action){
   const other=this.liveVersions(g).find(x=>x.id!==v.id);
   const message={
    primary:'将「'+v.file+'」设为主版？另一版「'+other?.file+'」将转入暂存。',
    restore:'将此版本恢复到原路径并关闭本集自动洗版？\n'+v.target,
    purge:'永久删除暂存的「'+v.file+'」及其暂存附件？无法撤销，下载源保留。',
    auto:'恢复跟随全局设置？下次维护可能自动暂存本集旧版。'
   }[action];
   if(message&&!window.confirm(message))return;
   this.run(async()=>{
    try{
     await api('editions/'+v.id,'POST',{action,other:action==='primary'?other?.id:undefined,confirm:action==='purge',saved_at:v.held});
     this.notify({keep:'本集将保留双版',auto:'本集已跟随全局设置',primary:'已选定主版，另一版已暂存',restore:'已恢复并保留本集所有版本',purge:'已清理暂存文件'}[action])
    }finally{this.seasonsAt=0;await this.refresh()}
   })
  },
  waitingEpisodes(s){
   const rows=this.downloads?.items||[];
   return rows.filter(d=>d.id&&this.seasonKey(d)===this.seasonKey(s)&&s.missing.includes(d.episode))
  },
  notRequested(s){const found=new Set(this.waitingEpisodes(s).map(d=>d.episode));return s.missing.filter(n=>!found.has(n))},
  downloadState(d){
   const raw=({uploading:'做种中',stalledUP:'等待做种',pausedUP:'暂停做种',stoppedUP:'停止做种',forcedUP:'强制做种',queuedUP:'排队做种',downloading:'下载中',stalledDL:'等待连接',pausedDL:'下载暂停',stoppedDL:'下载停止',queuedDL:'排队下载',checkingUP:'校验中',checkingDL:'校验中',error:'下载错误',missingFiles:'文件丢失'})[d.state]||d.state;
   const task=states[d.status]||(d.ready?'下载完成，待整理':'');
   return [raw,task].filter(Boolean).join(' · ')||'等待下载'
  },
  copyMissing(s){this.run(async()=>{
   const text=s.title+' S'+String(s.season).padStart(2,'0')+'E'+String(this.notRequested(s)[0]).padStart(2,'0');
   try{await navigator.clipboard.writeText(text);this.notify('首个缺集搜索词已复制')}catch{window.prompt('请复制搜索词',text)}
  })},
  getDownloads(){this.run(async()=>{this.downloads=await api('tracking/downloads')})},
  weekday(v){const d=new Date(v.slice(0,10)+'T12:00:00');return isNaN(d)?v:v.slice(0,10)+' 周'+'日一二三四五六'[d.getDay()]},
  prepareRebind(s){this.rebind={action:'rebind',provider:s.provider,id:s.id,season:s.season,next_provider:s.provider,next_id:s.id,next_season:s.season,offset:0}},
  planWork(row,whole=false){
   const id=row.metadata_id||row.id;
   this.planLibrary({action:'undo',provider:row.provider,id,...(whole?{}:{season:row.season})},row)
  },
  planLibrary(request,work=null){
   if(this.libraryBusy)return;
   const view=this.view;
   return this.run(async()=>{
    const plan=await api('library/plan','POST',request);
    if(this.seasonSelection&&this.view===view)this.closeSeason();
    if(this.view===view)this.libraryChoice={request,plan,work,label:{upgrade_art:'升级图片',rebind:'重新绑定本季',repair:'修复缺失文件',clear:'清除失效记录',undo:request.season==null?'整部回滚':'整季回滚'}[request.action]}
   })
  },
  startLibrary(){
   const c=this.libraryChoice;
   if(!c||this.libraryBusy)return;
   return this.run(async()=>{
    const job=await api('library/jobs','POST',{...c.request,version:c.plan.version,confirm:true});
    this.librarySeen=job.id;this.data.library_job=job;this.libraryChoice=null;
    if(c.request.action==='rebind')this.rebind=null;
    await this.refresh()
   })
  },
  cancelLibrary(){return this.run(async()=>{
   const id=this.libraryJob.id;
   if(!id||!this.libraryJob.running)return;
   await api('library/jobs?id='+encodeURIComponent(id),'DELETE');
   this.notify('已请求停止，正在核对文件操作')
  })},
  checkLibrary(){this.run(async()=>{
   this.repairMarked=[];
   this.health=await api('health',this.health.running?'DELETE':'POST',{});
   this.healthKind='';this.healthLimit=60
  })},
 }
};

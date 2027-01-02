'use strict';
const providers={tmdb:'TMDB',bangumi:'Bangumi',anilist:'AniList'};
const states={DETECTED:'等待中',SCRAPING:'刮削中',TRANSFERRING:'传输中',VERIFYING:'校验中',COMPLETED:'已入库',MANUAL_REVIEW:'待确认',FAILED:'失败'};
const fmtBytes=n=>{
 if(!Number.isFinite(n)||n<0)return ['—',''];
 let i=0;while(n>=1024&&i<5){n/=1024;i++}
 return [n===0?'0':n.toFixed(i===0?0:2),['B','KB','MB','GB','TB','PB'][i]];
};

const pages=[overviewPage,schedulePage,tasksPage,scanPage,libraryPage,eventsPage,storagePage,settingsPage,sourcesPage];
const app=Vue.createApp({
 data:()=>Object.assign({
  groups,providers,states,view:'queue',host:location.host,data:{progress:{}},stats:{},offline:false,refreshError:'',
  lan:{},serviceState:'',serial:0,busy:false,toast:null,routeVersion:0,poller:null,nextFilter:'',mountedUI:false
 },...pages.map(page=>page.state())),
 watch:{
  embyDraft(){this.embyReport=null},
  overlay(open,previous){
   if(!previous)this.returnFocus=document.activeElement;
   this.$nextTick(()=>{
    if(open){
     const dialog=this.$refs.overlayPanel;
     if(dialog){dialog.scrollTop=0;dialog.focus({preventScroll:true})}
    }else{
     this.returnFocus?.focus({preventScroll:true});
     this.returnFocus=null
    }
   })
  }
 },
 computed:{
  ...Object.assign({},...pages.map(page=>page.computed)),
  overlay(){
   return ['serviceState','libraryChoice','job','restoreChoice','preview','edit','undo','binding'].find(key=>this[key])
  },
  current(){return sectionFor(this.view)||navigation[0]},
  scanPage(){return ['dashboard','queue','sources'].includes(this.view)}
 },
 methods:{
  ...Object.assign({},...pages.map(page=>page.methods)),
  bytes(n){return fmtBytes(n).join(' ')},
  base(s){return s?.split(/[\\/]/).pop()},
  date(s){
   if(s==null||s===''||String(s).startsWith('0001-01-01'))return '—';
   const d=new Date(s);
   return Number.isNaN(d.getTime())?'—':d.toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false})
  },
  duration(n){let t=Math.floor(n/1e9);return [Math.floor(t/3600),Math.floor(t/60)%60,t%60].map(x=>String(x).padStart(2,'0')).join(':')},
  go(tab){location.hash=tab},
  reloadPage(){location.reload()},
  notify(text,error=false){clearTimeout(this.timer);this.toast={text,error};this.timer=setTimeout(()=>this.toast=null,error?6500:3000)},
  async run(fn){if(this.busy)return;this.busy=true;try{await fn()}catch(e){this.notify(e.message,true)}finally{this.busy=this.scanning=false}},
  closeDialog(){
   if(this.busy)return;
   if(this.libraryChoice){this.libraryChoice=null;return}
   if(this.restoreChoice){this.restoreChoice=null;return}
   this.binding=false;this.undo=this.preview=this.edit=null;this.restoreMarked=[];this.scanRefs=[]
  },
  async route(){
   this.admin=this.updateInfo=this.rebind=this.downloads=null;this.ruleResult='';
   this.resetProbes();this.showProxy=false;
   this.libraryChoice=null;this.repairMarked=[];
   this.restoreChoice=null;this.restoreMarked=[];this.excludedAt=0;this.excludeLimit=60;
   this.proposal=this.storage=this.upload=null;this.allowReplace=false;this.dataError=this.newRoot=this.rootID='';
   this.mapResult=null;this.backupsOpen=false;this.eventsAt=0;this.marked=[];this.health={};this.healthKind='';
   const key=location.hash.slice(1);
   this.view=sectionFor(key)?key:'dashboard';
   clearTimeout(this.typing);
   const version=++this.routeVersion;
   this.sources=null;this.savedDraft='';this.seasonSelection='';this.embyReport=null;
   this.scheduleLoading=false;
   if(this.view==='dashboard'){
    this.scheduleMode='';this.scheduleChoice='';this.schedulePageIndex=0;
    this.loadSchedule()
   }
   if(this.view!=='seasons')this.scheduleTarget='';
   if(this.view!=='settings'){this.cfg=null;this.proxyDraft=proxyDraft({});this.newPassword=this.repeatPassword=''}
   this.seasonsAt=0;this.seasonLimit=24;
   this.edit=null;this.editionLimit=24;this.customMap=false;this.drafts=[];
   this.page=1;this.rows=[];this.total=0;this.keyword=this.command='';
   this.status=this.view==='queue'?this.nextFilter:'';this.nextFilter='';
   this.chosen=[];this.hints={};this.undo=this.preview=null;this.binding=false;
   document.title='RinSort · 凛序 | '+this.current.name;window.scrollTo(0,0);
   this.refresh();
   if(this.view==='data')await this.loadStorage();
   if(this.view==='settings'){
    this.cfg=null;this.seriesOpen=false;this.seriesQuery='';this.newPassword=this.repeatPassword='';
    try{
     const [c,lan]=await Promise.all([api('settings'),api('lan')]);if(version!==this.routeVersion)return;this.lan=lan;
     if(lan.local)c.data_allowlist=(c.data_allowlist||[]).join('\n');
     this.initialRetention=c.version_retention_days;
     this.proxyDraft=proxyDraft(c);
     c.network_retries??=2;
     for(const k of ['resume_transfers','allow_missing_art','global_series','tray'])c[k]??=false;
     for(const k of ['reserve_gb','backup_keep','backup_days'])c[k]??=0;
     c.library_targets??={};c.organize_rules??=[];c.title_provider??='';c.plot_provider??='';c.art_provider??='';c.art_quality||='original';c.extra_art??=true;
     if(this.group===7&&lan.local)this.adminAction();
     this.cfg={...c,aliases:JSON.stringify(c.aliases||[],null,2),qb_mappings:c.qb_mappings||[],source_paths:(c.source_paths||[]).join('\n'),categories:(c.categories||[]).join(', '),regex_replacements:JSON.stringify(c.regex_replacements||{},null,2)}
     this.savedDraft=this.draftKey()
    }catch(e){if(version===this.routeVersion)this.notify(e.message,true)}
   }
  },
  async refresh(show=false){
   const seq=++this.serial;
   if(this.view==='dashboard'||this.view==='seasons')this.studioMinute=Math.floor(Date.now()/60000);
   clearTimeout(this.poller);
   try{
    const params=new URLSearchParams({view:this.view,page:this.page,status:this.status,q:this.keyword});
    const requests=[api('dashboard')];
    const seasons=this.view==='seasons',editions=this.view==='editions';
    if(seasons||editions){if(show||Date.now()-this.seasonsAt>30000)requests.push(api(this.view))}
    else if(this.view==='health'){if(show||this.health.running||!this.health.loaded)requests.push(api('health'))}
    else if(this.view==='notifications'){if(show||Date.now()-this.eventsAt>10000)requests.push(api('notifications'))}
    else if(this.view==='exclusions'){if(show||Date.now()-this.excludedAt>15000)requests.push(api('exclusions'))}
    else if(this.view==='sources'){if(show||!this.sources)requests.push(api('sources'))}
    else if(['queue','review','history'].includes(this.view))requests.push(api('records?'+params));
    const responses=await Promise.allSettled(requests);
    if(seq!==this.serial)return;
    this.offline=responses.every(r=>r.status==='rejected'&&r.reason?.network);
    this.refreshError=this.offline?'':responses.map((r,i)=>r.status==='rejected'?(i?(seasons?'追番列表':editions?'版本列表':this.view==='health'?'体检报告':this.view==='notifications'?'通知列表':this.view==='sources'?'资源目录':'任务列表'):'仪表盘')+'加载失败，'+r.reason.message:'').filter(Boolean).join('。');
    const data=responses[0].value,list=responses[1]?.value;
    let finished=false;
    if(data){
     const job=data.library_job;
     if(job?.running)this.librarySeen=job.id;
     else if(job?.id&&this.librarySeen===job.id){
      this.librarySeen='';this.seasonsAt=0;this.excludedAt=0;this.repairMarked=[];finished=true
     }
     if(this.lastEvent!==null&&data.last_event>this.lastEvent){
      this.eventsAt=0;
      if(this.desktopAlerts&&typeof Notification!=='undefined'&&Notification.permission==='granted'){
       try{new Notification('RinSort · 凛序',{body:'有新的整理通知，当前未读 '+data.unread+' 条',tag:'rinsort'})}
       catch{this.desktopAlerts=false;this.notify('当前浏览器不支持桌面通知',true)}
      }
     }
     const wasTransferring=this.live.length>0;
     if(this.view==='dashboard'&&this.lastEvent!==null&&data.last_event!==this.lastEvent)this.scheduleChanged=true;
     this.lastEvent=data.last_event;this.data=data;this.stats=data.stats
     if(this.view==='dashboard'&&!wasTransferring&&this.live.length)this.scheduleMode=''
    }
    if(list?.hints){
     const keep=Object.fromEntries(this.chosen.filter(id=>this.hints[id]).map(id=>[id,this.hints[id]]));
     this.hints={...keep,...Object.fromEntries(list.items.map(r=>[r.id,{...list.hints[r.id],path:r.source_path}]))}
    }
    if(list&&this.view==='sources')this.sources=list;
    else if(list&&seasons){this.tracking=list;this.seasonsAt=Date.now();this.openScheduleTarget()}
    else if(list&&editions){this.editionData=list;this.seasonsAt=Date.now()}
    else if(list&&this.view==='health'){this.health={...list,loaded:!list.running}}
    else if(list&&this.view==='exclusions'){
     this.exclusions=list.items;this.excludedAt=Date.now();
     if(!this.preview){
      const ids=new Set(list.items.map(i=>i.restore_id));
      this.restoreMarked=this.restoreMarked.filter(id=>ids.has(id))
     }
    }
    else if(list&&this.view==='notifications'){this.events=list.items;this.eventsAt=Date.now();this.marked=this.marked.filter(id=>this.events.some(e=>e.id===id))}
    else if(list){this.rows=list.items;this.total=list.total;if(this.page>1&&!this.rows.length){this.page--;return this.refresh()}}
    if(finished&&this.view==='health'&&!this.health.running){
     const report=await api('health','POST',{});
     if(seq!==this.serial)return;
     this.health=report;
     this.healthKind='';this.healthLimit=60
    }
    if(finished&&this.view==='seasons')this.seasonsAt=0;
    if(show){
     const error=this.offline?'无法连接 RinSort 服务':this.refreshError;
     this.notify(error||'已刷新',!!error)
    }
   }catch(e){if(seq!==this.serial)return;this.refreshError=e.message;if(show)this.notify(e.message,true)}
   finally{if(seq===this.serial&&this.mountedUI)this.planPoll()}
  },
  pollDelay(){
   if(typeof document!=='undefined'&&document.hidden)return this.desktopAlerts?30000:0;
   if(this.offline||this.refreshError)return 5000;
   if(this.desktopAlerts||this.view==='notifications')return 2000;
   if(this.libraryJob.running||this.health.running||this.data.qb_poll?.running)return 2000;
   if(['dashboard','queue'].includes(this.view)){
    if(this.stats.active||this.stats.queued&&!this.data.paused||this.live.length)return 2000;
    return 8000
   }
   return this.view==='settings'||this.view==='data'?30000:10000
  },
  planPoll(){
   clearTimeout(this.poller);
   const delay=this.pollDelay();
   if(!this.serviceState&&delay)this.poller=setTimeout(this.poll,delay)
  },
  async poll(){
   if(this.serviceState)return;
   if(typeof document!=='undefined'&&document.hidden&&!this.desktopAlerts){this.planPoll();return}
   if(this.view==='dashboard'&&typeof document!=='undefined'&&!document.hidden&&Date.now()-this.scheduleAt>=(this.scheduleChanged?15000:60000))this.loadSchedule();
   await this.refresh()
  },
  visibility(){
   if(document.hidden)this.planPoll();
   else this.poll()
  },
  escape(event){if(event.key==='Escape')this.closeDialog()},

 },
 mounted(){
  this.mountedUI=true;
  window.addEventListener('hashchange',this.route);
  window.addEventListener('keydown',this.escape);
  document.addEventListener('visibilitychange',this.visibility);
  this.route()
 },
 beforeUnmount(){
  this.mountedUI=false;clearTimeout(this.poller);clearTimeout(this.timer);clearTimeout(this.typing);
  window.removeEventListener('hashchange',this.route);
  window.removeEventListener('keydown',this.escape);
  document.removeEventListener('visibilitychange',this.visibility)
 }
});
app.component('ico',iconComponent);
app.component('side-menu',sideMenu);
app.component('page-tabs',pageTabs);
app.component('mode-switch',modeSwitch);
app.mount('#app');

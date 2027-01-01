'use strict';
// Preserve provider-only dates. Every device uses the same UTC+8 day boundary.
function airBeijing(at){
 return new Date((at+8*3600)*1000).toISOString()
}
function airClock(at){return airBeijing(at).slice(11,16)}
function airStatus(show,slot,now,today){
 if(slot.collected)return '已入库';
 if(slot.download)return slot.download==='下载中'?'下载中 '+Math.min(100,Math.max(0,Math.round(100*(slot.progress||0))))+'%':slot.download;
 if(show.stale)return '缓存待更新';
 if(!slot.at)return today?'今日放送':'待播出';
 if(slot.estimated)return slot.at<=now?'放送待确认':'预计放送';
 if(slot.at<=now)return show.tracking==='disabled'?'已到放送时间':show.tracking==='offline'?'下载状态未知':'已播 · 等待资源';
 return slot.changed?'已改期':'待播出'
}
function airDetail(show,slot,now){
 const extra=[],info=[show.title+' · 第 '+show.season+' 季'];
 if(slot){
  info.push('第 '+slot.episode+' 集');
  const clock=at=>(airBeijing(at).slice(0,10)===airBeijing(slot.at).slice(0,10)?'':airBeijing(at).slice(5,10).replace('-','/')+' ')+airClock(at);
  if(slot.source)info.push(slot.source+(slot.estimated?' 周期推算':''));
  if(slot.changed)info.push('排期有变动');
  if(slot.predicted&&slot.samples>=3&&!slot.download&&!slot.collected&&!show.stale){
   const arrival=slot.predicted>now?'预计 '+clock(slot.predicted)+' 到达':'已过预计到达时间';
   extra.push(arrival);
   info.push(arrival+' · '+slot.group+' · 近 '+slot.samples+' 集加入 qBittorrent 的时间')
  }
  if(slot.platform_at){
   const platform=slot.platform+' 预计 '+clock(slot.platform_at);
   extra.push(platform);
   info.push(platform+'（Bangumi Data）')
  }
  if(slot.source)extra.push(slot.source)
 }
 if(show.checked)info.push('上次同步 '+airBeijing(show.checked).slice(5,16).replace('T',' '));
 if(show.stale)info.push('缓存待更新');
 return {hint:info.join('\n'),extra:extra[0]||''}
}
const schedulePage={
 state:()=>({
  scheduleShows:[],scheduleLoading:false,scheduleError:'',scheduleAt:0,scheduleChanged:false,
  scheduleMode:'',scheduleChoice:'',schedulePageIndex:0,scheduleTarget:''
 }),
 computed:{
  showingSchedule(){
   return this.view==='dashboard'&&(this.scheduleMode?this.scheduleMode==='calendar':
    !this.live.length&&!this.data.paused&&this.scheduleShows.length>0)
  },
  scheduleDays(){
   const now=this.studioMinute*60;
   const days=Array.from({length:7},(_,i)=>{
    const key=airBeijing(now+i*86400).slice(0,10);
    return {key,label:i===0?'今天':'周'+'日一二三四五六'[new Date(key+'T00:00:00Z').getUTCDay()],date:key.slice(5).replace('-','/'),rows:[]}
   });
   const later={key:'later',label:'更多',rows:[]};
   for(const show of this.scheduleShows){
    let scheduled=false,next=null;
    for(const slot of show.slots){
     const key=slot.at?airBeijing(slot.at).slice(0,10):slot.date;
     if(key<days[0].key&&(slot.download||!slot.collected&&slot.at>=now-86400)){
      scheduled=true;
      later.rows.push({show,slot,time:key.slice(5).replace('-','/'),status:airStatus(show,slot,now,false),...airDetail(show,slot,now)})
     }
     if(key<days[0].key)continue;
     const day=days.find(d=>d.key===key);
     if(!day){if(!next||key<next.key)next={key,slot};continue}
     scheduled=true;
     const time=slot.at?(slot.estimated?'约 ':'')+airClock(slot.at):'时间待定';
     const status=airStatus(show,slot,now,day===days[0]);
     day.rows.push({show,slot,time,status,...airDetail(show,slot,now)})
    }
    if(!scheduled)later.rows.push({show,slot:next?.slot,time:next?next.key.slice(5).replace('-','/'):'日期待定',
     status:show.stale?'缓存待更新':next?'七天后':show.note||'待更新',...airDetail(show,next?.slot,now)})
   }
   for(const day of days){
    day.rows.sort((a,b)=>(a.slot.at||Infinity)-(b.slot.at||Infinity)||a.show.title.localeCompare(b.show.title,'zh-CN')||a.slot.episode-b.slot.episode);
    day.count=new Set(day.rows.map(row=>this.seasonKey(row.show))).size
   }
   if(later.rows.length){later.count=new Set(later.rows.map(r=>this.seasonKey(r.show))).size;days.push(later)}
   return days
  },
  scheduleNext(){
   const now=this.studioMinute*60;
   for(const day of this.scheduleDays){
    if(day.key==='later')break;
    const row=day.rows.find(r=>!r.show.stale&&!r.slot.collected&&!r.slot.download&&r.slot.at>now);
    if(!row)continue;
    const mins=Math.ceil((row.slot.at-now)/60);
    const left=mins>=1440?Math.floor(mins/1440)+' 天 '+Math.floor(mins%1440/60)+' 小时':
      (mins>=60?Math.floor(mins/60)+' 小时 ':'')+(mins%60)+' 分钟';
    return {day,label:row.show.title+' · 第 '+row.slot.episode+' 集',left:(row.slot.estimated?'预计 ':'')+left+'后放送'}
   }
   return null
  },
  scheduleDay(){
   const days=this.scheduleDays;
   return days.find(day=>day.key===this.scheduleChoice)||days.find(day=>day.count)||days[0]
  },
  scheduleTimeline(){
   const day=this.scheduleDay;
   const timed=day.rows.filter(row=>row.slot?.at);
   if(!timed.length||day.key==='later')return null;
   const now=this.studioMinute*60;
   const today=day.key===this.scheduleDays[0].key;
   const start=Date.parse(day.key+'T00:00:00+08:00')/1000;
   const offset=at=>100*(at-start)/86400+'%';
   const points=timed.map(({slot,time,show})=>({
    label:time+' · '+show.title,position:offset(slot.at),aired:slot.at<=now&&!slot.estimated&&!show.stale,
    pending:slot.at<=now&&(slot.estimated||show.stale)
   }));
   return {today,points,position:offset(now),aired:points.filter(p=>p.aired).length,
    pending:points.filter(p=>p.pending).length,clock:airClock(now)}
  },
  schedulePages(){return Math.max(1,Math.ceil(this.scheduleDay.rows.length/3))},
  scheduleIndex(){return Math.min(this.schedulePageIndex,this.schedulePages-1)},
  scheduleRows(){const first=this.scheduleIndex*3;return this.scheduleDay.rows.slice(first,first+3)}
 },
 methods:{
  async loadSchedule(){
   if(this.scheduleLoading)return;
   const version=this.routeVersion;
   this.scheduleLoading=true;this.scheduleChanged=false;
   try{
    const result=await api('seasons?calendar=1');
    if(version!==this.routeVersion)return;
    if(!Array.isArray(result.items)||!result.items.every(s=>Array.isArray(s.slots)))throw Error('放送日历响应无效');
    this.scheduleShows=result.items;this.scheduleError=''
   }catch(e){
    if(version===this.routeVersion){this.scheduleError=e.message;this.scheduleChanged=true}
   }finally{
    if(version===this.routeVersion){this.scheduleAt=Date.now();this.scheduleLoading=false}
   }
  },
  pickScheduleDay(day){this.scheduleChoice=day.key;this.schedulePageIndex=0},
  goNextAiring(){
   const {day}=this.scheduleNext;
   this.pickScheduleDay(day);
   this.schedulePageIndex=Math.floor(day.rows.findIndex(r=>!r.show.stale&&!r.slot.collected&&!r.slot.download&&r.slot.at>this.studioMinute*60)/3)
  },
  visitSeason(show){
   this.scheduleTarget=this.seasonKey(show);
   this.seasonQuery=show.title;this.seasonFilter='all';this.go('seasons')
  },
  openScheduleTarget(){
   if(!this.scheduleTarget)return;
   const key=this.scheduleTarget;this.scheduleTarget='';
   const index=this.seasonRows.findIndex(s=>this.seasonKey(s)===key);
   if(index<0){this.seasonQuery='';this.notify('该季的追番记录已更新，请在媒体库中重新选择');return}
   this.seasonLimit=Math.max(this.seasonLimit,index+1);
   if(this.seasonLayout==='wall')this.openSeason(this.seasonRows[index]);
   else this.$nextTick(()=>document.querySelectorAll('.seasonGrid .seasonCard')[index]?.scrollIntoView({block:'center'}))
  }
 }
};

'use strict';
const tasksPage = {
 state:()=>({
  page:1,keyword:'',status:'',rows:[],total:0,chosen:[],
 binding:false,kind:'movie',byID:false,term:'',matches:null,match:null,season:1,start:1,offset:0,undo:null,
 customMap:false,drafts:[],provider:'tmdb',hints:{}
 }),
 computed:{
  bindRows(){
   if(this.customMap&&this.kind==='tv')return this.drafts;
   const rows=this.chosen.map(id=>{
    const h=this.hints[id]||{};
    return {id,path:h.path,season:h.season,number:h.type==='tv'?h.episode:0}
   });
   const numbered=rows.every(r=>r.number>0);
   if(numbered)rows.sort((a,b)=>a.season-b.season||a.number-b.number);
   const start=Number(this.start)+Number(this.offset);
   return rows.map((r,i)=>({...r,target:start+(numbered?r.number-rows[0].number:i)}))
  },
  bindingProblem(){
   if(this.kind!=='tv')return '';
   const rows=this.bindRows;
   if(this.customMap){
    if(!rows.length||rows.length!==this.chosen.length||rows.some(r=>!this.chosen.includes(r.id)))return '所选文件已变化，请重新打开校对';
    if(rows.some(r=>!Number.isInteger(r.toSeason)||r.toSeason<0||r.toSeason>999||!Number.isInteger(r.target)||r.target<1||r.target>9999))return '目标季号范围为 0 至 999，集号为 1 至 9999';
    if(rows.some(r=>r.mid!==''&&(!Number.isInteger(r.mid)||r.mid<1||r.mid>2147483647)))return '请检查逐集条目 ID';
    if(this.repeatedTargets.size)return '同一条目下有重复的目标季集，请检查标红的行';
    return ''
   }
   if(![this.season,this.start,this.offset].every(Number.isInteger)||this.season<0||this.season>999||this.start<1||this.start>9999||Math.abs(this.offset)>9999||rows.some(r=>r.target<1||r.target>9999))return '请检查季号、起始集号和偏移量';
   if(rows.some(r=>r.number)){
    if(rows.some(r=>!r.number))return '部分文件没有明确集号，请逐集校对';
    if(new Set(rows.map(r=>r.season)).size>1)return '选中了不同季，请逐集校对';
    if(new Set(rows.map(r=>r.number)).size<rows.length)return '有重复集号，请逐集校对或分开绑定不同版本'
   }
   return ''
  },
  bindGuide(){
   if(this.customMap)return '第 0 季用于 SP。条目 ID 留空时采用上方选择。同批可跨季，校对结果不会改写系列记忆。';
   const rows=this.bindRows;
   if(!rows[0]?.number)return '无法提取明确集号，将按勾选顺序连续编号，请逐项核对。';
   return rows.some((r,i)=>i&&r.number!==rows[i-1].number+1)?'检测到缺集，已保留集号间隔，请核对下方映射。':'按原集号排序，起始集号和偏移量统一应用到所有文件。'
  },
  repeatedTargets(){
   const seen=new Map(),dupes=new Set();
   for(const r of this.drafts){
    const key=[r.mid===''?this.match?.id:r.mid,r.toSeason,r.target].join('/');
    if(seen.has(key)){dupes.add(seen.get(key));dupes.add(r.id)}
    seen.set(key,r.id)
   }
   return dupes
  },
  tableTitle(){return {queue:'任务队列',review:'待确认文件',history:'整理记录'}[this.view]},
  filters(){return this.view==='queue'?[['','全部'],['DETECTED','等待中'],['ACTIVE','处理中'],['FAILED','失败']]:[['','全部'],['COMPLETED','已入库'],['MANUAL_REVIEW','待确认'],['FAILED','失败']]},
  all(){return this.rows.length&&this.rows.every(r=>this.chosen.includes(r.id))}
 },
 methods:{
  retryAt(r){const t=this.data.progress?.[r.id]?.RetryAt;return t&&!t.startsWith('0001')?this.date(t):''},
  label(r){return this.data.progress?.[r.id]?.Phase||(this.retryAt(r)?'等待重试':states[r.status])},
  debounce(){this.page=1;clearTimeout(this.typing);this.typing=setTimeout(()=>this.refresh(),260)},
  filter(f){this.status=f;this.page=1;this.refresh()},
  changePage(n){this.page+=n;this.refresh()},
  recognize(){
   const ids=[...this.chosen];
   if(!window.confirm('重新识别 '+ids.length+' 个未绑定任务？匹配成功后将按当前设置自动整理。'))return;
   this.run(async()=>{
    const d=await api('review/recognize','POST',{ids});
    this.chosen=[];this.notify(d.queued+' 个任务已重新入队');await this.refresh()
   })
  },
  dismiss(ids){
   const selected=[...ids];
   if(!window.confirm('删除 '+selected.length+' 个待确认任务？\n下载源文件和 qBittorrent 任务会保留。相同路径、相同大小的文件将不再自动入队。'))return;
   this.run(async()=>{
    const d=await api('review/dismiss','POST',{ids:selected});
    this.chosen=this.chosen.filter(id=>!selected.includes(id));
    this.notify('已删除 '+d.dismissed+' 个任务，源文件已保留');await this.refresh()
   })
  },
  retry(r){this.run(async()=>{
   await api('records/'+r.id+'/retry','POST');
   this.chosen=this.chosen.filter(id=>id!==r.id);
   this.notify('已重新入队');await this.refresh()
  })},
  selectPage(){const ids=new Set(this.rows.map(r=>r.id));this.chosen=this.all?this.chosen.filter(i=>!ids.has(i)):[...new Set([...this.chosen,...ids])]},
  resetMatch(){this.matches=this.match=null},
  openBind(){
   this.customMap=false;this.drafts=[];
   const hint=this.hints[this.bindRows[0]?.id];
   this.provider=this.data.metadata_order?.[0]||this.data.provider||'tmdb';
   this.kind=this.chosen.length>1?'tv':(hint?.type||(this.provider==='tmdb'?'movie':'tv'));
   this.byID=false;this.term=hint?.title||'';this.resetMatch();
   this.season=hint?.type==='tv'?hint.season:1;this.start=hint?.episode||1;
   this.offset=0;this.binding=true
  },
  search(){this.run(async()=>{this.resetMatch();this.matches=await api('metadata/search?'+new URLSearchParams({provider:this.provider,q:this.term,type:this.kind,by_id:this.byID}))})},
  toggleMapping(){
   if(!this.customMap&&!this.drafts.length)this.drafts=this.bindRows.map(r=>({...r,name:this.base(r.path)||'',mid:'',toSeason:r.number?r.season:this.season,target:r.number||''}));
   this.customMap=!this.customMap
  },
  parseDraft(r){this.run(async()=>{
   const name=r.name;
   const f=await api('review/parse','POST',{name});
   if(name!==r.name)throw Error('识别用文件名已变化，请重新解析');
   r.season=r.toSeason=f.season;r.number=r.target=f.episode;
   if(!this.match&&!this.byID)this.term=f.title;
   this.notify('已按「'+f.title+'」更新本行季集')
  })},
  fillEpisodes(mode){
   if(![this.season,this.start,this.offset].every(Number.isInteger))return this.notify('请先填写季、起始集和偏移',true);
   this.drafts.forEach((r,i)=>{
    r.toSeason=mode==='parsed'&&r.number?r.season:this.season;
    r.target=mode==='continuous'?this.start+i+this.offset:r.number?r.number+(mode==='absolute'?this.offset:0):''
   })
  },
  bind(){this.run(async()=>{
   if(this.bindingProblem)throw Error(this.bindingProblem);
   if(this.kind!==this.match.media_type||this.provider!==this.match.provider)throw Error('请重新选择搜索结果');
   const rows=this.bindRows;
   const numbers=this.kind==='tv'&&this.customMap?{mapping:rows.map(r=>({id:r.id,season:r.toSeason,episode:r.target,metadata_id:r.mid===''?undefined:r.mid}))}:
    {episodes:this.kind==='tv'?rows.map(r=>r.target):undefined,season:this.season,start_episode:this.start,episode_offset:this.offset};
   const result=await api('review/bind','POST',{ids:rows.map(r=>r.id),media_type:this.kind,provider:this.provider,metadata_id:this.match.id,...numbers});
   this.chosen=[];this.binding=false;this.notify(result.bound+' 个任务已绑定并入队');await this.refresh()
  })},
  confirmUndo(){this.run(async()=>{await api('records/'+this.undo.id+'/undo','POST');this.undo=null;this.notify('回滚完成，已保留源文件');await this.refresh()})},
 }
};

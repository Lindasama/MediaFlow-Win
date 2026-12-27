'use strict';
const icons = {
 grid:'M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h7v7h-7z',
 review:'M11 20H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v5 M7 9h10 M7 13h4 M19 17a3 3 0 1 1-6 0 3 3 0 1 1 6 0 M19 19l3 3',
 history:'M3 11a9 9 0 1 1 2 7 M3 5v6h6 M12 7v5l4 2',
 settings:'M9 4l1-2h4l1 2 2 1 2-.3 2 3.4-1.4 1.8v4.2l1.4 1.8-2 3.4-2-.3-2 1-1 2h-4l-1-2-2-1-2 .3-2-3.4 1.4-1.8V9.9L3 8.1l2-3.4L7 5z M16 12a4 4 0 1 1-8 0 4 4 0 1 1 8 0',
 desktop:'M3 4h18v13H3zM12 17v4M8 21h8',
 nas:'M3 4h18v7H3zM3 14h18v7H3zM6 7.5h1M6 17.5h1M12 7.5h6M12 17.5h6',
 film:'M3 4h18v16H3zM7 4v16M17 4v16M3 9h4M3 15h4M17 9h4M17 15h4M7 12h10',
 play:'M6 4l13 8-13 8z',pause:'M7 5h3v14H7zM14 5h3v14h-3z',
 scan:'M3 8V4a1 1 0 0 1 1-1h4M16 3h4a1 1 0 0 1 1 1v4M21 16v4a1 1 0 0 1-1 1h-4M8 21H4a1 1 0 0 1-1-1v-4M3 12h18',
 pulse:'M2 12h5l3-9 4 18 3-9h5',speed:'M3 18a10 10 0 1 1 18 0M12 15l5-6M13 15a1 1 0 1 1-2 0 1 1 0 0 1 2 0',
 search:'M18 10.5a7.5 7.5 0 1 1-15 0 7.5 7.5 0 1 1 15 0 M16 16l5 5',
 inbox:'M3 12l4-8h10l4 8v8H3z M3 12h5l2 3h4l2-3h5',
 clock:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0 M12 7v5l3 2',
 arrow:'M4 12h16M14 6l6 6-6 6',check:'M4 12l5 5L20 6',x:'M6 6l12 12M18 6L6 18',
 refresh:'M4 11a8 8 0 0 1 14-5l2 3M20 4v5h-5M20 13a8 8 0 0 1-14 5l-2-3M4 20v-5h5',
 terminal:'M3 4h18v16H3zM6 9l3 3-3 3M12 15h5',
 copy:'M9 9h12v12H9zM5 15H3V3h12v2',save:'M4 3h13l4 4v14H3V3h1M8 3v6h8V3M8 21v-8h8v8',
 undo:'M4 4v6h6M4 10l4-4a8 8 0 1 1-1 12',
 link:'M9 15l6-6M8 10l-3 3a4.2 4.2 0 0 0 6 6l3-3M16 14l3-3a4.2 4.2 0 0 0-6-6l-3 3'
};
const nav=[
 {key:'queue',name:'传输监控',icon:'grid'},{key:'review',name:'人工确认',icon:'review'},
 {key:'history',name:'整理历史',icon:'history'},{key:'settings',name:'系统设置',icon:'settings'}
];
const providers={tmdb:'TMDB',bangumi:'Bangumi',anilist:'AniList'};
const groups=[
 {name:'目录与扫描',icon:'nas',fields:[
 ['source_paths','下载源目录','area',true,'D:\\Downloads','填写 MediaFlow 能读取的目录，每行一个。WebUI 仅接收这些目录内的文件，跨电脑可填写 NAS 共享路径。'],
 ['target_type','整理目标','target',true,'','每次只写入所选目标，已入库的文件不会随设置迁移。'],
 ['library_layout','媒体库分类','layout',true,'','动画剧集优先进入 BDrip（蓝光）或 Serial（连载）。放送状态在刮削后确定，不改动下载目录。'],
 ['auto_archive','完结自动归档','switch',true,'','开启后，非蓝光正片先放 Serial。确认本季完结且正片逐集齐全后，将已管理的 Serial 文件移至 WEBrip。含既有入库记录，特典不参与。'],
 ['auto_upgrade_bd','蓝光自动洗版','switch',true,'','开启后会检查已有和新增入库记录。验证 BDrip 后，删除同来源、同作品、同季同集的 Serial 或 WEBrip 旧版及其独占配套文件。回滚蓝光不会恢复旧版。'],
 ['local_root','本地媒体库目录','text',true,'D:\\Media','填写本地绝对路径，与下载源目录分开。'],
 ['nas_unc_root','NAS 根目录','text',true,'\\\\192.168.1.100\\Media','请填写 UNC 共享路径，不支持映射盘符。'],
 ['scan_interval_minutes','扫描间隔（分钟）','number'],['port','Web 服务端口','number'],
 ['lan_enabled','局域网访问','switch',true,'','在部署电脑上切换。开启后本机和局域网都需使用 admin 登录。仅在可信内网使用 HTTP。']]},
 {name:'qBittorrent',icon:'terminal',fields:[
 ['qb_mode','获取下载任务','discovery',true,'','自动模式保存后立即检查全部已完成任务，此后按「目录与扫描」中的间隔轮询。建议先用预览模式核对分类。'],
 ['anime_downloads','接收 ani-rss 和无分类下载','switch',true,'','适用于 WebUI 轮询和本机下载完成通知。'],
 ['categories','分类白名单','text',true,'movies, tv, 电影, 剧集','多个分类用逗号分隔。'],
 ['webhook_token','Webhook Token','password',true],
 ['qb_url','WebUI 地址','url',true,'http://192.168.1.100:8080','程序只查询下载信息，不会暂停、删除或重分类种子。'],
 ['qb_username','用户名'],['qb_password','密码','password'],
 ['qb_remote_root','远端下载目录映射（可选）','text',true,'D:\\Downloads 或 /downloads','两端使用相同的 UNC 路径时留空。路径不同时，填写下载器看到的根目录，将替换为第一行下载源目录。']]},
 {name:'元数据与解析',icon:'film',fields:[
 ['metadata_provider','默认刮削来源','provider',true,'','Bangumi 和 AniList 适用于动画，无需 TMDB 密钥。人工确认时可以单独切换来源。'],
 ['metadata_fallbacks','备用来源顺序','fallback',true,'','未匹配或请求失败时按顺序尝试，未配置密钥的 TMDB 会跳过。已绑定的条目固定使用原来源。'],
 ['bangumi_aliases','使用 Bangumi 别名辅助 TMDB 搜索','switch',true,'','TMDB 标题匹配度不足时，用 Bangumi 核对别名，再以原名和中文名查询 TMDB。即使关闭备用来源也可使用。'],
 ['series_memory','系列指纹记忆','memory',true,'','识别成功后，同目录、同片名、同年份和同季的后续分集会沿用来源、条目和集号偏移。'],
 ['tmdb_api_key','TMDB API Key','password',true],['proxy','HTTP / SOCKS5 代理','text',true,'socks5://127.0.0.1:1080'],
 ['regex_replacements','文件名正则替换','area',true,'{}','使用 JSON 对象，键是正则表达式，值是替换文本。']]},
 {name:'Emby',icon:'play',fields:[
 ['emby_url','Emby 服务地址','url',true,'http://127.0.0.1:8096'],
 ['emby_api_key','Emby API Key','password',true],
 ['emby_path_prefix','Emby 映射根目录','text',true,'\\\\server\\Media','与整理目标路径相同时留空。切换目标后请核对映射。']]}
];
const states={DETECTED:'等待中',SCRAPING:'刮削中',TRANSFERRING:'传输中',VERIFYING:'校验中',COMPLETED:'已入库',MANUAL_REVIEW:'待确认',FAILED:'失败'};
const fmtBytes=n=>{
 let i=0;while(n>=1024&&i<5){n/=1024;i++}
 return [n===0?'0':n.toFixed(i===0?0:2),['B','KB','MB','GB','TB','PB'][i]];
};
async function api(path,method='GET',body){
 const res=await fetch('/api/'+path,{method,cache:'no-store',headers:{'X-MediaFlow':'console','Content-Type':'application/json'},body:body?JSON.stringify(body):undefined});
 if(res.status===401){location.replace('/login.html'+location.hash);throw Error('请重新登录')}
 const result=await res.json();
 if(!res.ok)throw Error(result.error||'请求失败');
 return result;
}
const app=Vue.createApp({
 data:()=>({nav,groups,providers,provider:'tmdb',view:'queue',host:location.host,data:{progress:{}},stats:{},offline:false,
 page:1,keyword:'',status:'',rows:[],total:0,chosen:[],serial:0,busy:false,scanning:false,toast:null,
 binding:false,kind:'movie',byID:false,term:'',matches:null,match:null,season:1,start:1,offset:0,undo:null,
 group:0,cfg:null,command:'',series:[],seriesQuery:'',seriesOpen:false,
 lan:{},newPassword:'',repeatPassword:'',serviceState:'',preview:null,previewQuery:'',previewLimit:60,hints:{}}),
 computed:{
  current(){return nav.find(n=>n.key===this.view)},
  previewRows(){
   const q=this.previewQuery.toLowerCase();
   return (this.preview?.items||[]).filter(i=>!q||[i.path,i.match,i.reason,i.folder].join(' ').toLowerCase().includes(q))
  },
  fields(){return groups[this.group].fields.filter(([key])=>{
   if(key==='auto_archive'||key==='auto_upgrade_bd')return this.cfg?.library_layout!=='legacy';
   if(key==='webhook_token')return !this.cfg?.qb_mode?.startsWith('webui');
   if(key==='qb_remote_root')return this.cfg?.qb_mode?.startsWith('webui');
   return key!==(this.cfg?.target_type==='local'?'nas_unc_root':'local_root')
  })},
  fallbackOptions(){
   const [a,b]=Object.keys(providers).filter(p=>p!==this.cfg.metadata_provider);
   return [[a,b],[b,a],[a],[b],[]].map(order=>({value:order.join(','),text:order.map(p=>providers[p]).join(' → ')||'关闭自动回退'}))
  },
  fallbackChoice:{
   get(){return (this.cfg.metadata_fallbacks||[]).filter(p=>p!==this.cfg.metadata_provider).join(',')},
   set(v){this.cfg.metadata_fallbacks=v?v.split(','):[]}
  },
  visibleSeries(){const s=this.seriesQuery.trim().toLowerCase();return this.series.filter(m=>[m.title,m.name,m.directory,m.metadata_id,m.provider].join(' ').toLowerCase().includes(s))},
  services(){const local=this.data.target_type==='local';return [{name:local?'本地磁盘':'NAS 存储',icon:local?'desktop':'nas',on:this.data.destination},{name:providers[this.data.metadata_order?.[0]||this.data.provider]||'TMDB',icon:'film',on:this.data.metadata_ready},{name:'Emby',icon:'play',on:this.data.emby}]},
  cards(){
   const [value,unit]=fmtBytes(this.stats.bytes||0);
   return [{label:'今日入库',icon:'inbox',value:this.stats.today??'—',unit:'部',theme:'mint',tab:'history'},
   {label:'待人工确认',icon:'clock',value:this.stats.review??'—',unit:'项',theme:'gold',tab:'review'},
   {label:'累计整理体积',icon:'nas',value,unit,theme:'violet',tab:'history'}]
  },
  live(){return Object.values(this.data.progress||{}).filter(p=>['TRANSFERRING','VERIFYING'].includes(p.Status))},
  speed(){return this.live.reduce((a,b)=>a+b.MBps,0).toFixed(2)},
  tableTitle(){return {queue:'任务队列',review:'待确认文件',history:'整理记录'}[this.view]},
  filters(){return this.view==='queue'?[['','全部'],['DETECTED','等待中'],['ACTIVE','处理中'],['FAILED','失败']]:[['','全部'],['COMPLETED','已入库'],['MANUAL_REVIEW','待确认'],['FAILED','失败']]},
  all(){return this.rows.length&&this.rows.every(r=>this.chosen.includes(r.id))}
 },
 methods:{
  bytes(n){return fmtBytes(n).join(' ')},
  base(s){return s?.split(/[\\/]/).pop()},
  date(s){return new Date(s).toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false})},
  duration(n){let t=Math.floor(n/1e9);return [Math.floor(t/3600),Math.floor(t/60)%60,t%60].map(x=>String(x).padStart(2,'0')).join(':')},
  retryAt(r){const t=this.data.progress?.[r.id]?.RetryAt;return t&&!t.startsWith('0001')?this.date(t):''},
  label(r){return this.retryAt(r)?'等待重试':states[r.status]},
  go(tab){location.hash=tab},
  reloadPage(){location.reload()},
  chooseProvider(next){
   const prev=this.cfg.metadata_provider;
   const order=(this.cfg.metadata_fallbacks||[]).filter(p=>p!==prev);
   this.cfg.metadata_fallbacks=order.filter(p=>p!==next);
   if(order.includes(next))this.cfg.metadata_fallbacks.push(prev);
   this.cfg.metadata_provider=next
  },
  loadSeries(){this.run(async()=>{this.series=await api('series');this.seriesOpen=true})},
  forgetSeries(m){if(window.confirm('忘记「'+m.name+'」第 '+m.source_season+' 季的识别记忆？已入库文件和已有任务将保留。'))this.run(async()=>{
    await api('series/'+m.key,'DELETE');this.series=this.series.filter(x=>x.key!==m.key);this.notify('已忘记该系列，下次将重新匹配')
  })},
  notify(text,error=false){clearTimeout(this.timer);this.toast={text,error};this.timer=setTimeout(()=>this.toast=null,error?6500:3000)},
  async run(fn){if(this.busy)return;this.busy=true;try{await fn()}catch(e){this.notify(e.message,true)}finally{this.busy=this.scanning=false}},
  async route(){
   this.view=nav.find(n=>n.key===location.hash.slice(1))?.key||'queue';
   this.page=1;this.rows=[];this.total=0;this.keyword=this.status=this.command='';this.chosen=[];this.hints={};this.undo=this.preview=null;this.binding=false;
   document.title=this.current.name+' · MediaFlow';window.scrollTo(0,0);
   this.refresh();
   if(this.view==='settings'){
    this.cfg=null;this.seriesOpen=false;this.seriesQuery='';this.newPassword=this.repeatPassword='';
    try{
     const [c,lan]=await Promise.all([api('settings'),api('lan')]);this.lan=lan;
     this.cfg={...c,source_paths:(c.source_paths||[]).join('\n'),categories:(c.categories||[]).join(', '),regex_replacements:JSON.stringify(c.regex_replacements||{},null,2)}
    }catch(e){this.notify(e.message,true)}
   }
  },
  async refresh(show=false){
   const seq=++this.serial;
   try{
    const params=new URLSearchParams({view:this.view,page:this.page,status:this.status,q:this.keyword});
    const [data,list]=await Promise.all([api('dashboard'),this.view==='settings'?null:api('records?'+params)]);
    if(seq!==this.serial)return;
    this.offline=false;this.data=data;this.stats=data.stats;
    if(list?.hints){
     const keep=Object.fromEntries(this.chosen.filter(id=>this.hints[id]).map(id=>[id,this.hints[id]]));
     this.hints={...keep,...list.hints}
    }
    if(list){this.rows=list.items;this.total=list.total;if(this.page>1&&!this.rows.length){this.page--;return this.refresh()}}
    if(show)this.notify('已刷新')
   }catch(e){if(seq===this.serial)this.offline=true;if(show)this.notify(e.message,true)}
  },
  async poll(){if(this.serviceState)return;await this.refresh();if(!this.serviceState)this.poller=setTimeout(this.poll,2000)},
  logout(){this.run(async()=>{await api('logout','POST');location.replace('/login.html')})},
  service(action){
   const restart=action==='restart';
   const note=restart?'确认重启 MediaFlow 服务？重启后会重新连接。':'确认关闭 MediaFlow？关闭后需要在部署电脑上重新运行 MediaFlow.exe。';
   if(!window.confirm(note+'\n正在传输的任务可能需要重新复制，未保存的设置会丢失。'))return;
   this.run(async()=>{
    await api('service','POST',{action,confirm:true});
    this.serviceState=action;clearTimeout(this.poller);
    if(!restart)return;
    for(let i=0;i<30;i++){
     await new Promise(resolve=>setTimeout(resolve,1000));
     try{
      const res=await fetch('/api/dashboard',{cache:'no-store',headers:{'X-MediaFlow':'console'}});
      if(res.status===401||res.ok){location.reload();return}
     }catch{continue}
    }
    this.serviceState='timeout'
   })
  },
  debounce(){this.page=1;clearTimeout(this.typing);this.typing=setTimeout(()=>this.refresh(),260)},
  filter(f){this.status=f;this.page=1;this.refresh()},
  changePage(n){this.page+=n;this.refresh()},
  toggle(){this.run(async()=>{const {paused}=await api('queue','POST',{paused:!this.data.paused});this.notify(paused?'已暂停调度，进行中的任务会继续完成':'已恢复队列');await this.refresh()})},
  scan(){this.run(async()=>{
   this.scanning=true;this.previewQuery='';this.previewLimit=60;
   const p=await api('scan/preview');
   p.items.sort((a,b)=>Number(!!a.reason)-Number(!!b.reason));
   if(this.view==='queue')this.preview=p
  })},
  confirmScan(){this.run(async()=>{
   const d=await api('scan?version='+this.preview.version,'POST');this.preview=null;
   this.notify('扫描完成，新增 '+d.detected+' 个任务');await this.refresh()
  })},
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
  retry(r){this.run(async()=>{await api('records/'+r.id+'/retry','POST');this.notify('已重新入队');await this.refresh()})},
  selectPage(){const ids=new Set(this.rows.map(r=>r.id));this.chosen=this.all?this.chosen.filter(i=>!ids.has(i)):[...new Set([...this.chosen,...ids])]},
  resetMatch(){this.matches=this.match=null},
  openBind(){
   const hint=this.hints[this.chosen[0]];
   this.provider=this.data.metadata_order?.[0]||this.data.provider||'tmdb';
   this.kind=this.chosen.length>1?'tv':(hint?.type||(this.provider==='tmdb'?'movie':'tv'));
   this.byID=false;this.term=hint?.title||'';this.resetMatch();
   this.season=hint?.type==='tv'?hint.season:1;this.start=hint?.episode||1;
   this.offset=0;this.binding=true
  },
  search(){this.run(async()=>{this.resetMatch();this.matches=await api('metadata/search?'+new URLSearchParams({provider:this.provider,q:this.term,type:this.kind,by_id:this.byID}))})},
  closeDialog(){if(!this.busy){this.binding=false;this.undo=this.preview=null}},
  bind(){this.run(async()=>{
   if(this.kind!==this.match.media_type||this.provider!==this.match.provider)throw Error('请重新选择搜索结果');
   const result=await api('review/bind','POST',{ids:this.chosen,media_type:this.kind,provider:this.provider,metadata_id:this.match.id,season:this.season,start_episode:this.start,episode_offset:this.offset});
   this.chosen=[];this.binding=false;this.notify(result.bound+' 个任务已绑定并入队');await this.refresh()
  })},
  confirmUndo(){this.run(async()=>{await api('records/'+this.undo.id+'/undo','POST');this.undo=null;this.notify('回滚完成，已保留源文件');await this.refresh()})},
  save(){this.run(async()=>{
   const c={...this.cfg};
   c.metadata_fallbacks=this.fallbackChoice?this.fallbackChoice.split(','):[];
   c.source_paths=c.source_paths.split('\n').map(s=>s.trim()).filter(Boolean);
   c.categories=c.categories.split(/[,，\n]/).map(s=>s.trim()).filter(Boolean);
   try{c.regex_replacements=JSON.parse(c.regex_replacements||'{}')}catch{throw Error('正则替换必须是正确的 JSON 对象')}
   if(!c.regex_replacements||Array.isArray(c.regex_replacements)||typeof c.regex_replacements!=='object')throw Error('请填写正则替换对象');
   if(!Number.isInteger(c.port)||c.port<1||c.port>65535)throw Error('端口范围为 1 至 65535');
   if(!c.webhook_token.trim())throw Error('Webhook Token 不能为空');
   if(c.lan_enabled){
    if(!this.lan.enabled&&!this.newPassword)throw Error('请先在目录与扫描中设置管理员密码');
    if(this.newPassword!==this.repeatPassword)throw Error('两次输入的管理员密码不一致');
    if(this.newPassword)c.lan_password=this.newPassword
   }
   const res=await api('settings','PUT',c);
   this.newPassword=this.repeatPassword='';
   this.command='';this.notify('设置已保存，正在应用新配置');
   if(res.port!==Number(location.port||80)){setTimeout(()=>location.assign('http://'+location.hostname+':'+res.port+'/#settings'),1500)}
   else {
    for(let i=0;i<10;i++){
     await new Promise(resolve=>setTimeout(resolve,800));
     try{this.lan=await api('lan');if(this.lan.enabled===c.lan_enabled)return}catch{continue}
    }
    throw Error('配置已保存，服务仍在重载，请稍后刷新页面')
   }
  })},
  generate(){this.run(async()=>{this.command=(await api('qb/command')).command})},
  copy(){this.run(async()=>{try{await navigator.clipboard.writeText(this.command)}catch{this.$refs.cmd.select();if(!document.execCommand('copy'))throw Error('请按 Ctrl+C 复制已选中的命令')}this.notify('命令已复制')})}
 },
 mounted(){window.addEventListener('hashchange',this.route);window.addEventListener('keydown',e=>{if(e.key==='Escape')this.closeDialog()});this.route();this.poller=setTimeout(this.poll,2000)}
});
app.component('ico',{props:['name'],setup(props){return ()=>Vue.h('svg',{class:'ico',viewBox:'0 0 24 24',fill:'none',stroke:'currentColor','stroke-width':1.8,'stroke-linecap':'round','stroke-linejoin':'round','aria-hidden':true},[Vue.h('path',{d:icons[props.name]})])}});
app.mount('#app');

'use strict';
function proxyDraft(c){
 return Object.fromEntries(Object.keys(providers).map(p=>{
  const value=c.provider_proxies?.[p]||'';
  return [p,{mode:!value?'default':value==='direct'?'direct':'custom',url:value==='direct'?'':value}]
 }))
}
const groups=[
 {name:'目录与扫描',icon:'nas',fields:[
 ['source_paths','下载源目录','area',true,'D:\\Downloads','填写 RinSort 能读取的目录，每行一个。WebUI 仅接收这些目录内的文件，跨电脑可填写 NAS 共享路径。'],
 ['target_type','整理目标','target',true,'','其余分类使用此默认目标。可在「分类与规则」单独指定路径。修改目标不会迁移历史文件。'],
 ['library_layout','媒体库分类','layout',true,'','动画剧集优先进入 BDrip（蓝光）或 Serial（连载）。放送状态在刮削后确定，不改动下载目录。'],
 ['auto_archive','完结自动归档','switch',true,'','开启后，非蓝光正片先放 Serial。确认本季完结且正片逐集齐全后，将已管理的 Serial 文件移至 WEBrip。含既有入库记录，特典不参与。'],
 ['auto_upgrade_bd','蓝光自动洗版','switch',true,'','核实蓝光、旧版和外挂字幕后，将同作品同季集的唯一旧版转入暂存。可在版本管理中恢复或保留双版。'],
 ['auto_repair','自动修复缺失文件','switch',true,'','默认关闭。相同媒体库连续两次定时核验确认缺失后，从原下载补齐清单中的文件。也会补回手动删除的作品。暂停队列可暂停自动修复。'],
 ['version_retention_days','旧版保留天数','number',true,'0','0 表示永久保留。设置 1 至 3650 天后，含已暂存的旧版，到期且替代版核实有效时将永久清理。关闭自动洗版不影响此项。'],
 ['local_root','本地媒体库目录','text',true,'D:\\Media','填写本地绝对路径，与下载源目录分开。'],
 ['nas_unc_root','NAS 根目录','text',true,'\\\\192.168.1.100\\Media','请填写 UNC 共享路径，不支持映射盘符。'],
 ['resume_transfers','视频断点续传','switch',false,'','中断后保留本任务的 .part 文件。重试时逐字节核对前缀，再继续复制。'],
 ['reserve_gb','目标磁盘预留空间（GiB）','number',false,'0','空间不足时等待重试，0 表示不额外预留。'],
 ['scan_interval_minutes','扫描间隔（分钟）','number'],['port','Web 服务端口','number'],
 ['lan_enabled','局域网访问','switch',true,'','在部署电脑上切换。开启后本机和局域网都需使用 admin 登录。仅在可信内网使用 HTTP。']]},
 {name:'qBittorrent',icon:'terminal',fields:[
 ['qb_mode','获取下载任务','discovery',true,'','目录扫描看不到种子的勾选和完成状态。如需只整理已完成且已勾选的视频，请选择 WebUI。自动模式保存后立即查询，建议先用预览模式核对分类。'],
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
 ['global_series','跨目录识别同一系列','switch',true,'','复用人工核对过的系列和别名。已确认的映射发生冲突时转入人工确认。'],
 ['allow_missing_art','允许先入库再补图','switch',true,'','图片下载或校验失败时先保存视频与 NFO，后台重试补图。关闭时仍要求图片校验通过。'],
 ['title_provider','标题优先来源','supplement',true,'','可用于生成中文目录名。切换后建议先做详细预演，确认已有系列不会拆分目录。'],
 ['plot_provider','简介优先来源','supplement',false,'','在系列记忆中关联不同来源的 ID 后生效。'],
 ['art_quality','元数据图片质量','quality',true,'','TMDB 海报 / 背景图宽度。原画优先使用来源原始分辨率，超限时尝试较小尺寸。Bangumi、AniList 使用各自可用的图片。已有入库图片可在媒体库体检中检查。'],
 ['extra_art','补充徽标、季度海报和分集剧照','switch',true,'','TMDB 有可用图片时下载。缺少这些附加图片不影响视频入库。'],
 ['art_provider','图片优先来源','supplement',false,'','没有关联条目时沿用主来源。'],
 ['tmdb_api_key','TMDB API Key','password',true],
 ['regex_replacements','文件名正则替换','area',true,'{}','使用 JSON 对象，键是正则表达式，值是替换文本。'],
 ['aliases','全局别名','area',true,'[]','填写 JSON 数组，例如 [{"canonical":"学生会也有洞！","names":["學生會也有洞！"],"enabled":true}]。仅用于尚未绑定的标题搜索。']]},
 {name:'Emby',icon:'play',fields:[
 ['emby_url','Emby 服务地址','url',true,'http://127.0.0.1:8096'],
 ['emby_api_key','Emby API Key','password',true],
 ['emby_path_prefix','Emby 映射根目录','text',true,'\\\\server\\Media','两端路径相同时留空。仅替换默认媒体库根目录，独立分类目标按原路径发送。']]},
 {name:'数据与共享',icon:'nas',fields:[
 ['cache_mb','磁盘缓存上限（MiB）','number',false,'0','默认 512 MiB。每 5 分钟清理到期和超额缓存。'],
 ['backup_hours','自动备份间隔（小时）','number',false,'0','0 表示关闭。首次空闲时备份。'],
 ['backup_keep','定时备份保留份数','number',false,'0','0 表示不限份数。只清理自动备份，始终保留最新一份。'],
 ['backup_days','定时备份保留天数','number',false,'0','0 表示不限天数。每次自动备份成功后，按份数和天数清理。'],
 ['protect_credentials','Windows 当前用户保护','switch',true,'','保护新配置和新快照中的凭据。更换账户前切回便携模式。旧配置、旧库和迁移备份仍可能含有明文。'],
 ['share_mode','识别库共享','share',true,'','在数据管理中手动发布或预览订阅。仅同步目录编号、相对路径和识别信息。'],
 ['share_path','共享文件夹','text',true,'\\\\NAS\\RinSort','使用已存在且独立于下载目录、程序和媒体库的文件夹。请只指定一个发布端。']]},
 {name:'刮削网络',icon:'pulse',fields:[]},
 {name:'分类与规则',icon:'nas',fields:[]},
 {name:'部署维护',icon:'terminal',fields:[]}
];
const portableKeys=['auto_archive','auto_upgrade_bd','auto_repair','metadata_provider','metadata_fallbacks','bangumi_aliases','series_memory','regex_replacements','aliases','global_series','title_provider','art_provider','art_quality','extra_art','plot_provider','resume_transfers','reserve_gb','allow_missing_art','organize_rules','network_retries','scan_interval_minutes','anime_downloads','library_layout'];
function saveJSON(name,value){
 const link=document.createElement('a');
 link.href=URL.createObjectURL(new Blob([JSON.stringify(value,null,2)],{type:'application/json'}));
 link.download='RinSort-'+name+'.json';link.click();setTimeout(()=>URL.revokeObjectURL(link.href),5000)
}
const basicKeys=new Set(["source_paths","target_type","local_root","nas_unc_root","qb_mode","qb_url","qb_username","qb_password","qb_remote_root","anime_downloads","categories","metadata_provider","tmdb_api_key","art_quality","extra_art","emby_url","emby_api_key"]);
function readMode(){
 try{return localStorage.getItem('mediaflow.settings.mode')==='advanced'}
 catch{return false}
}

const settingsPage = {
 state:()=>({
  collections:['Serial','WEBrip','BDrip','AMovies','Movies','Episodes'],
 actions:{normal:'默认整理',ignore:'跳过',review:'人工确认',window:'指定时段',Serial:'动画 → Serial',BDrip:'动画 → BDrip',WEBrip:'动画 → WEBrip'},
 ruleTest:{name:'',category:'',size:0},ruleResult:'',admin:null,updateInfo:null,
  group:0,cfg:null,command:'',series:[],seriesQuery:'',seriesOpen:false,embyReport:null,embyChecking:false,
 proxyDraft:proxyDraft({}),probes:{},probePending:{},showProxy:false,
 advanced:readMode(),savedDraft:'',edit:null,newPassword:'',repeatPassword:'',mapExample:'',mapResult:null
 }),
 computed:{
  probing(){return Object.keys(this.probePending).length>0},
  fields(){return groups[this.group].fields.filter(([key])=>{
   if(!this.advanced){
    if(!basicKeys.has(key)&&key!=='emby_path_prefix')return false;
    if(['qb_url','qb_username','qb_password'].includes(key)&&!this.cfg.qb_mode?.startsWith('webui'))return false;
    if(key==='tmdb_api_key'&&this.cfg.metadata_provider!=='tmdb')return false
   }
   if(key==='share_path')return !!this.cfg.share_mode;
   if(['auto_archive','auto_upgrade_bd','version_retention_days'].includes(key))return this.cfg?.library_layout!=='legacy';
   if(key==='webhook_token')return !this.cfg?.qb_mode?.startsWith('webui');
   if(key==='qb_remote_root')return this.cfg?.qb_mode?.startsWith('webui')&&!this.cfg.qb_mappings?.length;
   return key!==(this.cfg?.target_type==='local'?'nas_unc_root':'local_root')
  })},
  embyDraft(){
   if(!this.cfg)return null;
   const {emby_url,emby_api_key,emby_path_prefix,local_root,nas_unc_root,target_type,library_layout,library_targets}=this.cfg;
   return {emby_url,emby_api_key,emby_path_prefix,local_root,nas_unc_root,target_type,library_layout,
    library_targets:Object.fromEntries(Object.entries(library_targets||{}).filter(([,v])=>v.trim()))}
  },
  fallbackOptions(){
   const [a,b]=Object.keys(providers).filter(p=>p!==this.cfg.metadata_provider);
   return [[a,b],[b,a],[a],[b],[]].map(order=>({value:order.join(','),text:order.map(p=>providers[p]).join(' → ')||'关闭自动回退'}))
  },
  fallbackChoice:{
   get(){return (this.cfg.metadata_fallbacks||[]).filter(p=>p!==this.cfg.metadata_provider).join(',')},
   set(v){this.cfg.metadata_fallbacks=v?v.split(','):[]}
  },
  visibleSeries(){const s=this.seriesQuery.trim().toLowerCase();return this.series.filter(m=>[m.title,m.name,m.aliases,m.directory,m.metadata_id,m.provider].join(' ').toLowerCase().includes(s))},
 },
 methods:{
  checkEmby(){
   const draft=this.embyDraft,version=this.routeVersion;
   this.run(async()=>{
    this.embyReport=null;this.embyChecking=true;
    try{
     const report=await api('emby/check','POST',draft);
     if(version===this.routeVersion&&this.embyDraft===draft)this.embyReport=report
    }catch(e){
     if(version===this.routeVersion&&this.embyDraft===draft)this.embyReport={error:e.message}
    }finally{this.embyChecking=false}
   })
  },
  selectGroup(i){
   if(i>=4&&!this.advanced)this.changeMode(true);
   this.group=i;
   if(i===7&&this.lan.local&&this.view==='settings')this.adminAction()
  },
  changeMode(advanced){
   this.advanced=advanced;
   if(!advanced&&this.group>=4)this.group=0;
   try{localStorage.setItem('mediaflow.settings.mode',advanced?'advanced':'basic')}
   catch{/* The selected mode is still available for this tab. */}
  },
  networkOverrides(only){
   const overrides={};
   for(const [key,d] of Object.entries(this.proxyDraft)){
    if(only&&only!==key)continue;
    if(d.mode==='direct')overrides[key]='direct';
    if(d.mode==='custom'){
     const url=d.url.trim();
     if(!url||url==='direct')throw Error('请填写 '+providers[key]+' 的独立代理地址');
     overrides[key]=url
    }
   }
   return overrides
  },
  usingProxy(key){
   const d=this.proxyDraft[key];
   return d.mode==='custom'||(d.mode==='default'&&!!this.cfg.proxy?.trim())
  },
  resetProbes(key){
   for(const id of key?[key]:Object.keys(providers)){
    this.probePending[id]?.abort();
    delete this.probePending[id];
    delete this.probes[id]
   }
  },
  async diagnose(key,direct=false){
   if(this.probePending[key]||!this.cfg)return;
   const kind=direct?'compare':'configured';
   const controller=new AbortController();
   this.probePending[key]=controller;
   const state=this.probes[key]||(this.probes[key]={});
   state[kind]={pending:true};
   const timer=setTimeout(()=>controller.abort(),21000);
   try{
    const payload={provider:key,direct,proxy:direct?'':this.cfg.proxy?.trim()||'',
     provider_proxies:direct?{}:this.networkOverrides(key),tmdb_api_key:key==='tmdb'?this.cfg.tmdb_api_key||'':''};
    const result=await api('metadata/diagnose','POST',payload,controller.signal);
    if(this.probePending[key]===controller)this.probes[key][kind]=result
   }catch(e){
    if(this.probePending[key]===controller)this.probes[key][kind]={error:controller.signal.aborted?'诊断超时，请检查服务连接':e.message}
   }finally{
    clearTimeout(timer);
    if(this.probePending[key]===controller)delete this.probePending[key]
   }
  },
  diagnoseAll(){return Promise.all(Object.keys(providers).map(p=>this.diagnose(p)))},
  cancelProbes(){
   for(const key of Object.keys(this.probePending)){
    this.probePending[key].abort();
    delete this.probePending[key];
    for(const [kind,d] of Object.entries(this.probes[key]||{}))if(d.pending)this.probes[key][kind]={error:'已取消'}
   }
  },
  chooseProvider(next){
   const prev=this.cfg.metadata_provider;
   const order=(this.cfg.metadata_fallbacks||[]).filter(p=>p!==prev);
   this.cfg.metadata_fallbacks=order.filter(p=>p!==next);
   if(order.includes(next))this.cfg.metadata_fallbacks.push(prev);
   this.cfg.metadata_provider=next
  },
  loadSeries(){this.run(async()=>{this.series=await api('series');this.seriesOpen=true})},
  editSeries(m){this.edit={before:{...m},ids:{tmdb:0,bangumi:0,anilist:0,...m.ids,[m.provider]:m.metadata_id},provider:m.provider,metadata_id:m.metadata_id,title:m.title,season:m.season,offset:m.offset,aliases:m.aliases||'',locked:!!m.locked}},
  changeSeriesProvider(key){const d=this.edit;d.ids[d.provider]=Number(d.metadata_id)||0;d.provider=key;d.metadata_id=d.ids[key]||''},
  saveSeries(){this.run(async()=>{
   const d=this.edit;
   if(!d.title.trim()||![d.metadata_id,d.season,d.offset].every(Number.isInteger)||d.metadata_id<1||d.metadata_id>2147483647||d.season<0||d.season>999||Math.abs(d.offset)>9999)throw Error('请检查条目 ID、名称、季号和集号偏移');
   for(const key of Object.keys(providers))d.ids[key]=Number(d.ids[key])||0;
   d.ids[d.provider]=d.metadata_id;
   const m=await api('series/'+d.before.key,'PUT',d);
   this.series=this.series.map(item=>item.key===m.key?m:item);this.edit=null;this.notify('系列记忆已更新，后续识别时生效')
  })},
  forgetSeries(m){if(window.confirm('忘记「'+m.name+'」第 '+m.source_season+' 季的识别记忆？已入库文件和已有任务将保留。'))this.run(async()=>{
    await api('series/'+m.key,'DELETE');this.series=this.series.filter(x=>x.key!==m.key);this.notify('已忘记该系列，下次将重新匹配')
  })},
  addRule(){
   this.cfg.organize_rules.push({enabled:true,name:'规则 '+(this.cfg.organize_rules.length+1),pattern:'',category:'',min_mb:0,action:'review',start:0,end:8})
  },
  testRule(){this.run(async()=>{
   this.ruleResult='';
   const r=await api('rules/test','POST',{...this.ruleTest,size:this.ruleTest.size*1048576,rules:this.cfg.organize_rules});
   this.ruleResult=r.rule.name?r.rule.name+' · '+this.actions[r.rule.action]+(r.rule.action==='window'&&!r.wait.startsWith('0001')?' · 等待至 '+this.date(r.wait):''):'未命中，按默认方式整理'
  })},
  installUpdate(){if(window.confirm('确认备份并升级到 v'+this.updateInfo.version+'？服务将短暂中断。'))this.adminAction('install',{version:this.updateInfo.version,confirm:true})},
  adminAction(action='',body){this.run(async()=>{
   const res=await api('admin/'+(action||'status'),body?'POST':'GET',body);
   if(action==='diagnostics')saveJSON('diagnostics',res);
   else if(action==='update')this.updateInfo=res;
   else if(action==='install'){this.notify('已创建升级备份，即将重新启动');this.updateInfo=null}
   else this.admin=res
  })},
  exportConfig(){saveJSON('preferences',{version:1,settings:Object.fromEntries(portableKeys.map(k=>[k,this.cfg[k]]))})},
  importConfig(event){
   const f=event.target.files[0];event.target.value='';if(!f)return;
   this.run(async()=>{
    if(f.size>1048576)throw Error('配置文件过大');
    const x=JSON.parse(await f.text());
    if(x?.version!==1||!x.settings||Array.isArray(x.settings)||typeof x.settings!=='object')throw Error('配置格式不受支持');
    const draft={};
    for(const key of Object.keys(x.settings)){
     const val=x.settings[key];
     if(!portableKeys.includes(key)||val==null||Array.isArray(this.cfg[key])!==Array.isArray(val)||typeof this.cfg[key]!==typeof val)throw Error('无法导入字段 '+key);
     if(key==='organize_rules'&&(!Array.isArray(val)||val.length>100||val.some(v=>!v||typeof v!=='object'||Array.isArray(v))))throw Error('规则列表无效');
     draft[key]=val
    }
    if(window.confirm('将载入 '+Object.keys(draft).length+' 项偏好，可能包含自动修复、洗版和整理规则。请核对后再保存。')){
     Object.assign(this.cfg,draft);this.notify('偏好已载入，尚未保存')
    }
   })
  },
  logout(){this.run(async()=>{await api('logout','POST');location.replace('/login.html')})},
  testMapping(){this.run(async()=>{
   this.mapResult=null;
   const sources=this.cfg.source_paths.split('\n').map(s=>s.trim()).filter(Boolean);
   this.mapResult=await api('qb/map','POST',{path:this.mapExample,sources,mappings:this.cfg.qb_mappings,remote:this.cfg.qb_remote_root})
  })},
  service(action){
   const restart=action==='restart';
   const note=restart?'确认重启 RinSort 服务？重启后会重新连接。':'确认关闭 RinSort？关闭后需要在部署电脑上重新运行 RinSort.exe。';
   if(!window.confirm(note+'\n正在传输的任务可能需要重新复制，未保存的设置会丢失。'))return;
   this.run(async()=>{
    await api('service','POST',{action,confirm:true});
    if(!restart){this.serviceState=action;clearTimeout(this.poller);return}
    await this.waitRestart()
   })
  },
  async waitRestart(){
    this.serviceState='restart';clearTimeout(this.poller);
    for(let i=0;i<30;i++){
     await new Promise(resolve=>setTimeout(resolve,1000));
     try{
      const res=await fetch('/api/dashboard',{cache:'no-store',headers:{'X-MediaFlow':'console'}});
      if(res.status===401||res.ok){location.reload();return}
     }catch{continue}
    }
    this.serviceState='timeout'
  },
  draftKey(){return JSON.stringify([this.cfg,this.proxyDraft])},
  save(){this.run(async()=>{
   const draft=this.draftKey(),version=this.routeVersion;
   if(this.savedDraft===draft&&!this.newPassword&&!this.repeatPassword){
    this.notify('设置没有变更，服务将继续运行');
    return
   }
   const c={...this.cfg};
   c.library_targets=Object.fromEntries(Object.entries(c.library_targets||{}).filter(([,v])=>v.trim()));
   if(this.probing)throw Error('请等待诊断结束或先取消诊断');
   c.proxy=c.proxy?.trim()||'';
   c.provider_proxies=this.networkOverrides();
   try{c.aliases=JSON.parse(c.aliases||'[]')}catch{throw Error('全局别名必须是有效的 JSON 数组')}
   if(!Array.isArray(c.aliases))throw Error('全局别名必须是数组');
   if(c.qb_mappings?.length)c.qb_remote_root='';
   if(c.version_retention_days>0&&(!this.initialRetention||c.version_retention_days<this.initialRetention)&&!window.confirm('保存后将按 '+c.version_retention_days+' 天保留期检查所有暂存版，到期且替代版验证通过后将永久清理。确认继续？'))return;
   c.metadata_fallbacks=this.fallbackChoice?this.fallbackChoice.split(','):[];
   c.source_paths=c.source_paths.split('\n').map(s=>s.trim()).filter(Boolean);
   c.categories=c.categories.split(/[,，\n]/).map(s=>s.trim()).filter(Boolean);
   if(this.lan.local)c.data_allowlist=(c.data_allowlist||'').split(/[,，\n]/).map(s=>s.trim()).filter(Boolean);
   else delete c.data_allowlist;
   try{c.regex_replacements=JSON.parse(c.regex_replacements||'{}')}catch{throw Error('正则替换必须是正确的 JSON 对象')}
   if(!c.regex_replacements||Array.isArray(c.regex_replacements)||typeof c.regex_replacements!=='object')throw Error('请填写正则替换对象');
   if(!Number.isInteger(c.port)||c.port<1||c.port>65535)throw Error('端口范围为 1 至 65535');
   if(!Number.isInteger(c.version_retention_days)||c.version_retention_days<0||c.version_retention_days>3650)throw Error('旧版保留天数范围为 0 至 3650');
   if(!c.webhook_token.trim())throw Error('Webhook Token 不能为空');
   if(c.lan_enabled){
    if(!this.lan.enabled&&!this.newPassword){this.changeMode(true);this.group=0;throw Error('请先在目录与扫描中设置管理员密码')}
    if(this.newPassword!==this.repeatPassword)throw Error('两次输入的管理员密码不一致');
    if(this.newPassword)c.lan_password=this.newPassword
   }
   const res=await api('settings','PUT',c);
   if(version!==this.routeVersion)return;
   this.initialRetention=c.version_retention_days;
   if(this.draftKey()===draft){
    this.cfg.qb_remote_root=c.qb_remote_root;
    this.savedDraft=this.draftKey()
   }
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
 }
};

'use strict';
const icons = {
 exclusions:'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0 M5.6 5.6l12.8 12.8',
 health:'M3 12h5l3-8 4 16 3-8h3 M4 7V4h3 M17 20h3v-3',
 bell:'M5 10a7 7 0 1 1 14 0v4l2 3H3l2-3z M10 20a2 2 0 0 0 4 0',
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
 {key:'exclusions',name:'排除管理',icon:'exclusions'},
 {key:'seasons',name:'追番管理',icon:'play'},{key:'editions',name:'版本管理',icon:'film'},
 {key:'history',name:'整理历史',icon:'history'},{key:'health',name:'媒体库体检',icon:'health'},
 {key:'notifications',name:'通知中心',icon:'bell'},{key:'data',name:'数据管理',icon:'nas'},{key:'settings',name:'系统设置',icon:'settings'}
];
const providers={tmdb:'TMDB',bangumi:'Bangumi',anilist:'AniList'};
function proxyDraft(c){
 return Object.fromEntries(Object.keys(providers).map(p=>{
  const value=c.provider_proxies?.[p]||'';
  return [p,{mode:!value?'default':value==='direct'?'direct':'custom',url:value==='direct'?'':value}]
 }))
}
const groups=[
 {name:'目录与扫描',icon:'nas',fields:[
 ['source_paths','下载源目录','area',true,'D:\\Downloads','填写 MediaFlow 能读取的目录，每行一个。WebUI 仅接收这些目录内的文件，跨电脑可填写 NAS 共享路径。'],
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
 ['art_provider','图片优先来源','supplement',false,'','没有关联条目时沿用主来源。'],
 ['tmdb_api_key','TMDB API Key','password',true],
 ['regex_replacements','文件名正则替换','area',true,'{}','使用 JSON 对象，键是正则表达式，值是替换文本。'],
 ['aliases','全局别名','area',true,'[]','填写 JSON 数组，例如 [{"canonical":"学生会也有洞！","names":["學生會也有洞！"],"enabled":true}]。仅用于尚未绑定的标题搜索。']]},
 {name:'Emby',icon:'play',fields:[
 ['emby_url','Emby 服务地址','url',true,'http://127.0.0.1:8096'],
 ['emby_api_key','Emby API Key','password',true],
 ['emby_path_prefix','Emby 映射根目录','text',true,'\\\\server\\Media','与整理目标路径相同时留空。切换目标后请核对映射。']]},
 {name:'数据与共享',icon:'nas',fields:[
 ['cache_mb','磁盘缓存上限（MiB）','number',false,'0','默认 512 MiB。每 5 分钟清理到期和超额缓存。'],
 ['backup_hours','自动备份间隔（小时）','number',false,'0','0 表示关闭。首次空闲时备份。'],
 ['backup_keep','定时备份保留份数','number',false,'0','0 表示不限份数。只清理自动备份，始终保留最新一份。'],
 ['backup_days','定时备份保留天数','number',false,'0','0 表示不限天数。每次自动备份成功后，按份数和天数清理。'],
 ['protect_credentials','Windows 当前用户保护','switch',true,'','保护新配置和新快照中的凭据。更换账户前切回便携模式。旧配置、旧库和迁移备份仍可能含有明文。'],
 ['share_mode','识别库共享','share',true,'','在数据管理中手动发布或预览订阅。仅同步目录编号、相对路径和识别信息。'],
 ['share_path','共享文件夹','text',true,'\\\\NAS\\MediaFlow','使用已存在且独立于下载目录、程序和媒体库的文件夹。请只指定一个发布端。']]},
 {name:'刮削网络',icon:'pulse',fields:[]},
 {name:'分类与规则',icon:'nas',fields:[]},
 {name:'部署维护',icon:'terminal',fields:[]}
];
const states={DETECTED:'等待中',SCRAPING:'刮削中',TRANSFERRING:'传输中',VERIFYING:'校验中',COMPLETED:'已入库',MANUAL_REVIEW:'待确认',FAILED:'失败'};
const fmtBytes=n=>{
 let i=0;while(n>=1024&&i<5){n/=1024;i++}
 return [n===0?'0':n.toFixed(i===0?0:2),['B','KB','MB','GB','TB','PB'][i]];
};
async function api(path,method='GET',body,signal){
 const options={method,cache:'no-store',headers:{'X-MediaFlow':'console','Content-Type':'application/json'},body:body?JSON.stringify(body):undefined};
 if(signal)options.signal=signal;
 if(method==='GET'&&path.startsWith('scan/jobs/')&&typeof AbortSignal!=='undefined'&&AbortSignal.timeout)options.signal=AbortSignal.timeout(30000);
 let res;
 try{res=await fetch('/api/'+path,options)}
 catch{throw Object.assign(Error('无法连接 MediaFlow 服务'),{network:true})}
 if(res.status===401){location.replace('/login.html'+location.hash);throw Error('请重新登录')}
 let result;
 try{result=await res.json()}catch{
  if(options.signal?.aborted)throw Object.assign(Error('查询进度超时，请检查服务连接'),{network:true});
  throw Error('服务响应格式异常（HTTP '+res.status+'）')
 }
 if(!res.ok)throw Error(result?.error||'请求失败（HTTP '+res.status+'）');
 return result;
}
const portableKeys=['auto_archive','auto_upgrade_bd','auto_repair','metadata_provider','metadata_fallbacks','bangumi_aliases','series_memory','regex_replacements','aliases','global_series','title_provider','art_provider','plot_provider','resume_transfers','reserve_gb','allow_missing_art','organize_rules','network_retries','scan_interval_minutes','anime_downloads','library_layout'];
function saveJSON(name,value){
 const link=document.createElement('a');
 link.href=URL.createObjectURL(new Blob([JSON.stringify(value,null,2)],{type:'application/json'}));
 link.download='MediaFlow-'+name+'.json';link.click();setTimeout(()=>URL.revokeObjectURL(link.href),5000)
}
const app=Vue.createApp({
 data:()=>({nav,groups,providers,states,
 collections:['Serial','WEBrip','BDrip','AMovies','Movies','Episodes'],
 actions:{normal:'默认整理',ignore:'跳过',review:'人工确认',window:'指定时段',Serial:'动画 → Serial',BDrip:'动画 → BDrip',WEBrip:'动画 → WEBrip'},
 ruleTest:{name:'',category:'',size:0},ruleResult:'',admin:null,updateInfo:null,downloads:null,downloadQuery:'',rebind:null,provider:'tmdb',view:'queue',host:location.host,data:{progress:{}},stats:{},offline:false,refreshError:'',
 page:1,keyword:'',status:'',rows:[],total:0,chosen:[],serial:0,busy:false,scanning:false,toast:null,
 binding:false,kind:'movie',byID:false,term:'',matches:null,match:null,season:1,start:1,offset:0,undo:null,
 group:0,cfg:null,command:'',series:[],seriesQuery:'',seriesOpen:false,
 proxyDraft:proxyDraft({}),probes:{},probePending:{},showProxy:false,
 health:{},healthKind:'',healthLimit:60,repairMarked:[],libraryChoice:null,librarySeen:'',libraryHidden:'',events:[],eventFilter:'all',eventQuery:'',eventLimit:60,marked:[],desktopAlerts:false,lastEvent:null,
 backups:[],backupsOpen:false,mapExample:'',mapResult:null,eventsAt:0,
 storage:null,dataError:'',proposal:null,allowReplace:false,upload:null,rootID:'',newRoot:'',
 edit:null,customMap:false,drafts:[],editionData:{items:[]},editionQuery:'',editionFilter:'all',editionLimit:24,
 job:null,scanRefs:[],previewFilter:'all',canceling:false,
 exclusions:[],excludedAt:0,excludeQuery:'',excludeKind:'all',excludeLimit:60,restoreMarked:[],restoreChoice:null,
 tracking:{items:[]},seasonQuery:'',seasonFilter:'all',seasonLimit:24,checking:'',seasonsAt:0,
 lan:{},newPassword:'',repeatPassword:'',serviceState:'',preview:null,previewQuery:'',previewLimit:60,hints:{}}),
 computed:{
  calendar(){return this.tracking.items.filter(s=>s.next_date).sort((a,b)=>a.next_date.localeCompare(b.next_date))},
  downloadRows(){return (this.downloads?.items||[]).filter(d=>[d.name,d.title].join(' ').toLowerCase().includes(this.downloadQuery.toLowerCase()))},
  probing(){return Object.keys(this.probePending).length>0},
  current(){return nav.find(n=>n.key===this.view)},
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
  exclusionRows(){
   const q=this.excludeQuery.trim().toLowerCase();
   return this.exclusions.filter(x=>(this.excludeKind==='all'||x.kind===this.excludeKind)&&(!q||[x.path,x.reason].join(' ').toLowerCase().includes(q)))
  },
  visibleExclusions(){return this.preview?this.previewRows.filter(i=>i.restore_id):this.exclusionRows},
  restorableCount(){return this.preview?.items.filter(i=>i.restore_id).length||0},
  selectedExclusions(){
   const ids=new Set(this.restoreMarked);
   return (this.preview?.items||this.exclusions).filter(i=>ids.has(i.restore_id))
  },
  allExcludedSelected(){
   const ids=new Set(this.restoreMarked);
   return !!this.visibleExclusions.length&&this.visibleExclusions.every(i=>ids.has(i.restore_id))
  },
  previewRows(){
   const q=this.previewQuery.toLowerCase();
   const selected=new Set(this.scanRefs);
   return (this.preview?.items||[]).filter(i=>{
    if(this.previewFilter==='selected'&&!selected.has(i.ref))return false;
    if(this.previewFilter==='candidate'&&!this.canSelect(i))return false;
    if(this.previewFilter==='skipped'&&!i.reason)return false;
    if(this.previewFilter==='excluded'&&!i.restore_id)return false;
    if(this.previewFilter==='problems'&&!['conflict','error','review'].includes(i.detail?.action)&&!this.scanSummary.collisions.has(i.ref))return false;
    return !q||[i.path,i.match,i.reason,i.folder,i.detail?.title,i.detail?.target,i.detail?.message].join(' ').toLowerCase().includes(q)
   })
  },
  scanSummary(){
   const selected=new Set(this.scanRefs),seen=new Map(),collisions=new Set(),checks={},roots={};
   let bytes=0,unchecked=0,replace=0,blocked=0;
   for(const i of this.preview?.items||[]){
    if(i.ref&&!this.canSelect(i))blocked++;
    if(!selected.has(i.ref))continue;
    const d=i.detail;
    bytes+=d?.bytes||i.size;
    if(d?.root)roots[d.root]=(roots[d.root]||0)+(d.bytes||i.size);
    if(!d?.check){unchecked++;continue}
    if(d.action==='replace')replace++;
    checks[i.ref]=d.check;
    for(const id of [d.target.toLowerCase(),d.edition].filter(Boolean)){
     if(seen.has(id)){collisions.add(i.ref);collisions.add(seen.get(id))}
     seen.set(id,i.ref)
    }
   }
   const spaces=Object.entries(roots).map(([root,size])=>({root,size,free:this.preview.spaces?.[root]}));
   return {bytes,unchecked,replace,blocked,collisions,checks,spaces}
  },
  visibleRefs(){return this.previewRows.filter(i=>this.canSelect(i)).map(i=>i.ref)},
  retryPreviewRefs(){return this.previewRows.filter(i=>i.ref&&!i.reason&&i.detail?.action==='error').map(i=>i.ref)},
  selectedVisible(){const selected=new Set(this.scanRefs);return !!this.visibleRefs.length&&this.visibleRefs.every(ref=>selected.has(ref))},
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
  fields(){return groups[this.group].fields.filter(([key])=>{
   if(key==='share_path')return !!this.cfg.share_mode;
   if(['auto_archive','auto_upgrade_bd','version_retention_days'].includes(key))return this.cfg?.library_layout!=='legacy';
   if(key==='webhook_token')return !this.cfg?.qb_mode?.startsWith('webui');
   if(key==='qb_remote_root')return this.cfg?.qb_mode?.startsWith('webui')&&!this.cfg.qb_mappings?.length;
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
  repeatedTargets(){
   const seen=new Map(),dupes=new Set();
   for(const r of this.drafts){
    const key=[r.mid===''?this.match?.id:r.mid,r.toSeason,r.target].join('/');
    if(seen.has(key)){dupes.add(seen.get(key));dupes.add(r.id)}
    seen.set(key,r.id)
   }
   return dupes
  },
  visibleSeries(){const s=this.seriesQuery.trim().toLowerCase();return this.series.filter(m=>[m.title,m.name,m.aliases,m.directory,m.metadata_id,m.provider].join(' ').toLowerCase().includes(s))},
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
  eventRows(){
   const q=this.eventQuery.trim().toLowerCase();
   return this.events.filter(e=>(this.eventFilter==='all'||this.eventFilter==='unread'&&!e.read||this.eventFilter==='retry'&&e.retry||this.eventFilter==='alerts'&&e.level!=='info')&&(!q||[e.kind,e.message,e.record_id].join(' ').toLowerCase().includes(q)))
  },
  selectedEvents(){return this.events.filter(e=>this.marked.includes(e.id))},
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
  bytes(n){return fmtBytes(n).join(' ')},
  canSelect(i){return !!i.ref&&!i.reason&&!['conflict','error'].includes(i.detail?.action)},
  scanLabel(i){return i.reason?'跳过':({new:'新增',replace:'替换视频',conflict:'目标冲突',review:'需确认',error:'预演失败'})[i.detail?.action]||'待预演'},
  selectVisible(){
   const refs=new Set(this.scanRefs),remove=this.selectedVisible;
   for(const ref of this.visibleRefs)if(remove)refs.delete(ref);else refs.add(ref);
   this.scanRefs=[...refs]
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
  base(s){return s?.split(/[\\/]/).pop()},
  date(s){return new Date(s).toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false})},
  duration(n){let t=Math.floor(n/1e9);return [Math.floor(t/3600),Math.floor(t/60)%60,t%60].map(x=>String(x).padStart(2,'0')).join(':')},
  retryAt(r){const t=this.data.progress?.[r.id]?.RetryAt;return t&&!t.startsWith('0001')?this.date(t):''},
  label(r){return this.data.progress?.[r.id]?.Phase||(this.retryAt(r)?'等待重试':states[r.status])},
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
  forgetSeries(m){if(window.confirm('忘记「'+m.name+'」第 '+m.source_season+' 季的识别记忆？已入库文件和已有任务将保留。'))this.run(async()=>{
    await api('series/'+m.key,'DELETE');this.series=this.series.filter(x=>x.key!==m.key);this.notify('已忘记该系列，下次将重新匹配')
  })},
  notify(text,error=false){clearTimeout(this.timer);this.toast={text,error};this.timer=setTimeout(()=>this.toast=null,error?6500:3000)},
  async run(fn){if(this.busy)return;this.busy=true;try{await fn()}catch(e){this.notify(e.message,true)}finally{this.busy=this.scanning=false}},
  addRule(){
   this.cfg.organize_rules.push({enabled:true,name:'规则 '+(this.cfg.organize_rules.length+1),pattern:'',category:'',min_mb:0,action:'review',start:0,end:8})
  },
  testRule(){this.run(async()=>{
   this.ruleResult='';
   const r=await api('rules/test','POST',{...this.ruleTest,size:this.ruleTest.size*1048576,rules:this.cfg.organize_rules});
   this.ruleResult=r.rule.name?r.rule.name+' · '+this.actions[r.rule.action]+(r.rule.action==='window'&&!r.wait.startsWith('0001')?' · 等待至 '+this.date(r.wait):''):'未命中，按默认方式整理'
  })},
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
  async route(){
   this.admin=this.updateInfo=this.rebind=this.downloads=null;this.ruleResult='';
   this.resetProbes();this.showProxy=false;
   this.libraryChoice=null;this.repairMarked=[];
   this.restoreChoice=null;this.restoreMarked=[];this.excludedAt=0;this.excludeLimit=60;
   this.proposal=this.storage=this.upload=null;this.allowReplace=false;this.dataError=this.newRoot=this.rootID='';
   this.mapResult=null;this.backupsOpen=false;this.eventsAt=0;this.marked=[];this.health={};this.healthKind='';
   this.view=nav.find(n=>n.key===location.hash.slice(1))?.key||'queue';
   this.seasonsAt=0;this.seasonLimit=24;
   this.edit=null;this.editionLimit=24;this.customMap=false;this.drafts=[];
   this.page=1;this.rows=[];this.total=0;this.keyword=this.status=this.command='';this.chosen=[];this.hints={};this.undo=this.preview=null;this.binding=false;
   document.title=this.current.name+' · MediaFlow';window.scrollTo(0,0);
   this.refresh();
   if(this.view==='data')await this.loadStorage();
   if(this.view==='settings'){
    this.cfg=null;this.seriesOpen=false;this.seriesQuery='';this.newPassword=this.repeatPassword='';
    try{
     const [c,lan]=await Promise.all([api('settings'),api('lan')]);this.lan=lan;
     if(lan.local)c.data_allowlist=(c.data_allowlist||[]).join('\n');
     this.initialRetention=c.version_retention_days;
     this.proxyDraft=proxyDraft(c);
     c.network_retries??=2;
     for(const k of ['resume_transfers','allow_missing_art','global_series','tray'])c[k]??=false;
     for(const k of ['reserve_gb','backup_keep','backup_days'])c[k]??=0;
     c.library_targets??={};c.organize_rules??=[];c.title_provider??='';c.plot_provider??='';c.art_provider??='';
     if(this.group===7&&lan.local)this.adminAction();
     this.cfg={...c,aliases:JSON.stringify(c.aliases||[],null,2),qb_mappings:c.qb_mappings||[],source_paths:(c.source_paths||[]).join('\n'),categories:(c.categories||[]).join(', '),regex_replacements:JSON.stringify(c.regex_replacements||{},null,2)}
    }catch(e){this.notify(e.message,true)}
   }
  },
  async refresh(show=false){
   const seq=++this.serial;
   try{
    const params=new URLSearchParams({view:this.view,page:this.page,status:this.status,q:this.keyword});
   const requests=[api('dashboard')];
    const seasons=this.view==='seasons',editions=this.view==='editions';
    if(seasons||editions){if(show||Date.now()-this.seasonsAt>30000)requests.push(api(this.view))}
    else if(this.view==='health'){if(show||this.health.running||!this.health.loaded)requests.push(api('health'))}
    else if(this.view==='notifications'){if(show||Date.now()-this.eventsAt>10000)requests.push(api('notifications'))}
    else if(this.view==='exclusions'){if(show||Date.now()-this.excludedAt>15000)requests.push(api('exclusions'))}
    else if(!['settings','data'].includes(this.view))requests.push(api('records?'+params));
    const responses=await Promise.allSettled(requests);
    if(seq!==this.serial)return;
    this.offline=responses.every(r=>r.status==='rejected'&&r.reason?.network);
    this.refreshError=this.offline?'':responses.map((r,i)=>r.status==='rejected'?(i?(seasons?'追番列表':editions?'版本列表':this.view==='health'?'体检报告':this.view==='notifications'?'通知列表':'任务列表'):'仪表盘')+'加载失败，'+r.reason.message:'').filter(Boolean).join('。');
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
       try{new Notification('MediaFlow',{body:'有新的整理通知，当前未读 '+data.unread+' 条',tag:'mediaflow'})}
       catch{this.desktopAlerts=false;this.notify('当前浏览器不支持桌面通知',true)}
      }
     }
     this.lastEvent=data.last_event;this.data=data;this.stats=data.stats
    }
    if(list?.hints){
     const keep=Object.fromEntries(this.chosen.filter(id=>this.hints[id]).map(id=>[id,this.hints[id]]));
     this.hints={...keep,...Object.fromEntries(list.items.map(r=>[r.id,{...list.hints[r.id],path:r.source_path}]))}
    }
    if(list&&seasons){this.tracking=list;this.seasonsAt=Date.now()}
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
     this.health=await api('health','POST',{});
     this.healthKind='';this.healthLimit=60
    }
    if(finished&&this.view==='seasons')this.seasonsAt=0;
    if(show){
     const error=this.offline?'无法连接 MediaFlow 服务':this.refreshError;
     this.notify(error||'已刷新',!!error)
    }
   }catch(e){if(seq!==this.serial)return;this.refreshError=e.message;if(show)this.notify(e.message,true)}
  },
  async poll(){if(this.serviceState)return;await this.refresh();if(!this.serviceState)this.poller=setTimeout(this.poll,2000)},
  logout(){this.run(async()=>{await api('logout','POST');location.replace('/login.html')})},
  testMapping(){this.run(async()=>{
   this.mapResult=null;
   const sources=this.cfg.source_paths.split('\n').map(s=>s.trim()).filter(Boolean);
   this.mapResult=await api('qb/map','POST',{path:this.mapExample,sources,mappings:this.cfg.qb_mappings,remote:this.cfg.qb_remote_root})
  })},
  planWork(row,whole=false){
   const id=row.metadata_id||row.id;
   this.planLibrary({action:'undo',provider:row.provider,id,...(whole?{}:{season:row.season})},row)
  },
  planLibrary(request,work=null){
   if(this.libraryBusy)return;
   const view=this.view;
   return this.run(async()=>{
    const plan=await api('library/plan','POST',request);
    if(this.view===view)this.libraryChoice={request,plan,work,label:{rebind:'重新绑定本季',repair:'修复缺失文件',clear:'清除失效记录',undo:request.season==null?'整部回滚':'整季回滚'}[request.action]}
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
  handleEvents(action,all=false){
   const rows=all?this.events.filter(e=>!e.read):this.selectedEvents.filter(e=>action==='read'||e.retry);
   if(!rows.length)return;
   if(action==='retry'&&!window.confirm('重新排队 '+rows.length+' 个失败任务？'))return;
   this.run(async()=>{
    await api('notifications/'+action,'POST',{ids:rows.map(e=>e.id)});
    this.marked=[];this.eventsAt=0;await this.refresh();this.notify(action==='retry'?'已重新入队':'已标为已读')
   })
  },
  enableAlerts(){this.run(async()=>{
   if(this.desktopAlerts){this.desktopAlerts=false;return}
   if(typeof Notification==='undefined')throw Error('此浏览器或访问地址不支持桌面通知，请使用本机 localhost 或受信任的安全连接');
   if(await Notification.requestPermission()!=='granted')throw Error('未获得通知权限');
   this.desktopAlerts=true;this.notify('已为当前页面开启桌面提醒')
  })},
  async loadStorage(){
   this.dataError='';this.proposal=null;
   try{
    const lan=await api('lan');
    this.lan=lan;
    if(!lan.local&&!lan.data_allowed){
     this.storage=null;this.backupsOpen=false;this.backups=[];return
    }
    this.storage=await api('data/status');this.rootID=this.storage.ids?.[0]||''
   }
   catch(e){this.storage=null;this.dataError=e.message}
  },
  manage(action){this.run(async()=>{
   if(action==='cache'&&!window.confirm('清除可重建的磁盘缓存并重载服务？运行中的任务可能重新排队。'))return;
   const res=await api('data/'+action,'POST',{confirm:true});
   if(res.reload)return this.waitRestart();
   this.notify('配置与数据库完整性检查通过');await this.loadStorage()
  })},
  exportData(kind){this.run(async()=>{
   const res=await fetch('/api/data/export?kind='+kind,{cache:'no-store',headers:{'X-MediaFlow':'console'}});
   if(!res.ok)throw Error((await res.json()).error||'导出失败');
   const a=document.createElement('a');a.href=URL.createObjectURL(await res.blob());
   a.download='MediaFlow-'+kind+(kind==='csv'?'.csv':'.json');a.click();setTimeout(()=>URL.revokeObjectURL(a.href),30000)
  })},
  planData(action,source=''){this.run(async()=>{
   this.proposal=null;
   const body={source};
   if(action==='import'){
    body.replace=source!=='share'&&this.allowReplace;
    if(source==='upload'){
     if(!this.upload||this.upload.size>16*1024*1024)throw Error('请选择不超过 16 MiB 的 JSON 文件');
     body.data=await this.upload.text()
    }
   }
   if(action==='relocate'){body.root=this.rootID;body.to=this.newRoot}
   const result=await api('data/'+action,'POST',body);
   this.proposal={action,body,result};
   this.$nextTick(()=>document.querySelector('.vault.proposal')?.scrollIntoView({block:'nearest'}))
  })},
  applyData(){this.run(async()=>{
   const {action,body,result}=this.proposal;
   if(!window.confirm(action==='share'?'确认将共享文件更新为本机识别库？':'确认应用预演结果？服务将先保存本地快照。'))return;
   const res=await api('data/'+action,'POST',{...body,version:result.version,confirm:true});
   this.proposal=null;
   if(res.reload){if(action==='relocate')location.hash='notifications';return this.waitRestart()}
   await this.loadStorage();this.notify(action==='share'?'共享识别库已发布':'导入完成，已跳过 '+res.skipped+' 条')
  })},
  loadBackups(create=false){
   if(create&&!window.confirm('将在部署机的 MediaFlow.Backups 目录保存配置和数据库，包含账号及密钥。请限制该目录访问权限。确认创建？'))return;
   this.run(async()=>{
    if(create)await api('backups','POST',{confirm:true});
    this.backups=(await api('backups')).items;this.backupsOpen=true;
    if(create)this.notify('备份已保存到部署机')
   })
  },
  restoreBackup(item){
   if(!window.confirm('恢复 '+item.id+'？当前配置和记录会被替换，服务将在自动备份后重新加载。不会还原媒体文件。请在恢复后运行体检，再恢复队列。'))return;
   this.run(async()=>{
    await api('backups/'+item.id+'/restore','POST',{confirm:true});
    location.hash='notifications';await this.waitRestart()
   })
  },
  service(action){
   const restart=action==='restart';
   const note=restart?'确认重启 MediaFlow 服务？重启后会重新连接。':'确认关闭 MediaFlow？关闭后需要在部署电脑上重新运行 MediaFlow.exe。';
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
  debounce(){this.page=1;clearTimeout(this.typing);this.typing=setTimeout(()=>this.refresh(),260)},
  filter(f){this.status=f;this.page=1;this.refresh()},
  changePage(n){this.page+=n;this.refresh()},
  toggle(){this.run(async()=>{const {paused}=await api('queue','POST',{paused:!this.data.paused});this.notify(paused?'已暂停调度，进行中的任务会继续完成':'已恢复队列');await this.refresh()})},
  toggleExclusions(){
   const ids=new Set(this.restoreMarked),remove=this.allExcludedSelected;
   for(const row of this.visibleExclusions)if(remove)ids.delete(row.restore_id);else ids.add(row.restore_id);
   this.restoreMarked=[...ids]
  },
  chooseRestore(items){
   if(this.busy||!items.length)return;
   if(items.length>500){this.notify('每次最多处理 500 个文件，请缩小筛选范围',true);return}
   this.restoreChoice={items:[...items],rules:items.filter(i=>i.kind==='rule').length}
  },
  async applyRestore(action){
   if(this.busy||!this.restoreChoice)return;
   const ids=this.restoreChoice.items.map(i=>i.restore_id);
   if(action!=='only'){
    this.restoreChoice=null;
    this.scanAction(action,true,false,ids);
    return
   }
   if(this.restoreChoice.rules)return;
   const fromScan=this.preview&&this.view==='queue';
   let cleared=false;
   await this.run(async()=>{
    const result=await api('exclusions/restore','POST',{ids});
    cleared=true;
    this.restoreChoice=null;this.restoreMarked=[];this.excludedAt=0;
    this.preview=null;this.scanRefs=[];
    const removed=new Set(ids);
    this.exclusions=this.exclusions.filter(i=>!removed.has(i.restore_id));
    this.notify('已取消 '+result.restored+' 个文件的排除，未主动入队');
    await this.refresh()
   });
   if(cleared&&fromScan&&this.view==='queue')this.scan()
  },
  scan(){this.scanAction('scan')},
  async cancelScan(){
   if(!this.job?.id||this.canceling)return;
   this.canceling=true;
   try{await api('scan/jobs/'+this.job.id,'DELETE')}
   catch(e){this.canceling=false;this.notify(e.message,true)}
  },
  scanAction(action,full=false,retry=false,restore=null){
   // Candidate numbers only identify files within the current scan.
   const selected=action==='scan'||restore?[]:[...this.scanRefs];
   const refs=retry?this.retryPreviewRefs:selected;
   if(!restore&&action!=='scan'&&(!this.preview||!refs.length))return;
   if(!restore&&action==='submit'){
    const summary=this.scanSummary;
    if(summary.collisions.size){this.notify('选中了重复目标，请只保留一份',true);return}
    const notes=[];
    if(summary.spaces?.some(r=>r.free!=null&&r.free<r.size))notes.push('部分分类的预计写入量超过剩余空间');
    if(this.preview.available!=null&&summary.bytes>this.preview.available)notes.push('预计写入量超过目标可用空间，请确认已有足够空间');
    if(summary.unchecked)notes.push(summary.unchecked+' 个文件未经完整预演，将按常规流程识别');
    if(summary.replace)notes.push(summary.replace+' 个视频将替换已有版本');
    if(notes.length&&!window.confirm('确认提交所选 '+refs.length+' 个文件？\n'+notes.join('\n')))return
   }
   this.run(async()=>{
    const payload={action,full};
    const origin=this.view;
    if(action==='scan'){
     this.preview=null;this.scanRefs=[];this.restoreMarked=[];this.previewQuery='';this.previewFilter='all';this.previewLimit=60
    }else if(restore){
     payload.restore=restore
    }else{
     payload.version=this.preview.version;payload.selected=refs;
     if(this.preview.restore?.length)payload.restore=this.preview.restore;
     if(action==='submit')payload.checks=this.scanSummary.checks
    }
    this.scanning=true;this.canceling=false;
    this.job={stage:'scan',total:restore?.length||refs.length};
    try{
     let job=await api('scan/jobs','POST',payload);
     this.job=job;
     let retries=0;
     while(!job.done){
      await new Promise(resolve=>setTimeout(resolve,450));
      try{job=await api('scan/jobs/'+job.id);retries=0}
      catch(e){if(!e.network||++retries>4)throw e;continue}
      this.job=job
     }
     if(job.error&&!(action==='inspect'&&job.plan))throw Error(job.error);
     if(action==='submit'){
      this.preview=null;this.scanRefs=[];this.restoreMarked=[];this.excludedAt=0;
      this.notify('已提交 '+job.detected+' 个文件');await this.refresh();return
     }
     if(this.view!==origin||!['queue','exclusions'].includes(this.view))return;
     const requested=new Set(refs);
     const old=new Map((restore?[]:this.preview?.items||[]).filter(i=>i.detail&&(!requested.has(i.ref)||i.detail.action==='error')).map(i=>[i.ref,i.detail]));
     const p=job.plan;
     for(const item of p.items)if(!item.detail&&old.has(item.ref))item.detail=old.get(item.ref);
     p.items.sort((a,b)=>Number(!!a.reason)-Number(!!b.reason));
     this.preview=p;this.restoreMarked=[];
     if(action==='scan'&&origin==='exclusions')this.previewFilter='excluded';
     const allowed=new Set(p.items.filter(i=>this.canSelect(i)).map(i=>i.ref));
     this.scanRefs=restore?p.items.filter(i=>allowed.has(i.ref)&&i.detail?.check).map(i=>i.ref):selected.filter(ref=>allowed.has(ref));
     if(action==='inspect'){
      this.previewFilter='all';this.previewQuery='';this.previewLimit=60;
      if(job.error)this.notify(job.error+'，已保留 '+job.current+' 个完成结果，未入队',true);
      else if(retry)this.notify('已重试 '+refs.length+' 个文件，请核对结果后勾选');
      else if(this.scanRefs.length<selected.length)this.notify('已取消勾选冲突或预演失败的文件，请核对原因',true)
     }
    }finally{this.job=null;this.canceling=false}
   })
  },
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
  closeDialog(){
   if(this.busy)return;
   if(this.libraryChoice){this.libraryChoice=null;return}
   if(this.restoreChoice){this.restoreChoice=null;return}
   this.binding=false;this.undo=this.preview=this.edit=null;this.restoreMarked=[];this.scanRefs=[]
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
  save(){this.run(async()=>{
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
    if(!this.lan.enabled&&!this.newPassword)throw Error('请先在目录与扫描中设置管理员密码');
    if(this.newPassword!==this.repeatPassword)throw Error('两次输入的管理员密码不一致');
    if(this.newPassword)c.lan_password=this.newPassword
   }
   const res=await api('settings','PUT',c);
   this.initialRetention=c.version_retention_days;this.cfg.qb_remote_root=c.qb_remote_root;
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

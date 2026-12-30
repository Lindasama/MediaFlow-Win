'use strict';
const scanPage = {
 state:()=>({
  job:null,scanRefs:[],previewFilter:'all',canceling:false,
 exclusions:[],excludedAt:0,excludeQuery:'',excludeKind:'all',excludeLimit:60,restoreMarked:[],restoreChoice:null,
 scanning:false,preview:null,previewQuery:'',previewLimit:60
 }),
 computed:{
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
 },
 methods:{
  canSelect(i){return !!i.ref&&!i.reason&&!['conflict','error'].includes(i.detail?.action)},
  scanLabel(i){return i.reason?'跳过':({new:'新增',replace:'替换视频',conflict:'目标冲突',review:'需确认',error:'预演失败'})[i.detail?.action]||'待预演'},
  selectVisible(){
   const refs=new Set(this.scanRefs),remove=this.selectedVisible;
   for(const ref of this.visibleRefs)if(remove)refs.delete(ref);else refs.add(ref);
   this.scanRefs=[...refs]
  },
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
   const fromScan=this.preview&&this.scanPage;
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
   if(cleared&&fromScan&&this.scanPage)this.scan()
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
     if(this.view!==origin||!this.scanPage&&this.view!=='exclusions')return;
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
 }
};

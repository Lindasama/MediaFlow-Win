'use strict';
const storagePage = {
 state:()=>({
  storage:null,dataError:'',proposal:null,allowReplace:false,upload:null,rootID:'',newRoot:'',
 backups:[],backupsOpen:false
 }),
 computed:{

 },
 methods:{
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
 }
};

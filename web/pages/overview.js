'use strict';
const overviewPage = {
 state:()=>({studioMinute:Math.floor(Date.now()/60000)}),
 computed:{
  studioDate(){
   const now=new Date(this.studioMinute*60000),hour=now.getHours();
   const greeting=hour<5||hour>=18?'晚上好':hour<9?'早上好':hour<11?'上午好':hour<14?'中午好':'下午好';
   return {greeting,date:now.toLocaleDateString('zh-CN',{month:'long',day:'numeric'}),weekday:now.toLocaleDateString('zh-CN',{weekday:'long'})}
  },
  services(){const local=this.data.target_type==='local';return [{name:local?'本地磁盘':'NAS 存储',icon:local?'desktop':'nas',on:this.data.destination},{name:providers[this.data.metadata_order?.[0]||this.data.provider]||'TMDB',icon:'film',on:this.data.metadata_ready},{name:'Emby',icon:'play',on:this.data.emby}]},
  cards(){
   const [value,unit]=fmtBytes(this.stats.bytes||0);
   return [{label:'今日入库',icon:'inbox',value:this.stats.today??'—',unit:'部',theme:'mint',tab:'history'},
   {label:'待人工确认',icon:'clock',value:this.stats.review??'—',unit:'项',theme:'gold',tab:'review'},
   {label:'累计整理体积',icon:'nas',value,unit,theme:'violet',tab:'history'}]
  },
  live(){return Object.values(this.data.progress||{}).filter(p=>['TRANSFERRING','VERIFYING'].includes(p.Status))},
  speed(){return this.live.reduce((a,b)=>a+b.MBps,0).toFixed(2)},
 },
 methods:{
  toggle(){this.run(async()=>{const {paused}=await api('queue','POST',{paused:!this.data.paused});this.notify(paused?'已暂停调度，进行中的任务会继续完成':'已恢复队列');await this.refresh()})},
 }
};

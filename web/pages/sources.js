'use strict';
const sourcesPage = {
 state:()=>({
  sources:null
 }),
 computed:{
  sourceMode(){
   return {directory:'目录扫描与本机通知',webui_auto:'qBittorrent 自动获取',webui_preview:'qBittorrent 手动预览'}[this.sources?.mode]||'目录扫描与本机通知'
  },
  targetRows(){
   const src=this.sources;
   if(!src||src.layout==='legacy')return [];
   return this.collections.filter(k=>!(k==='AMovies'&&src.layout==='merged')).map(key=>({
    key,label:['Serial','BDrip','WEBrip'].includes(key)?'Anime / '+key:key,
    path:src.targets?.[key]||src.destination,custom:!!src.targets?.[key]
   }))
  },
 },
 methods:{
  openConfig(group){
   this.selectGroup(group);
   this.go('settings')
  },
 }
};

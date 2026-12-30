'use strict';
const eventsPage = {
 state:()=>({
  events:[],eventFilter:'all',eventQuery:'',eventLimit:60,marked:[],desktopAlerts:false,lastEvent:null,
 eventsAt:0
 }),
 computed:{
  eventRows(){
   const q=this.eventQuery.trim().toLowerCase();
   return this.events.filter(e=>(this.eventFilter==='all'||this.eventFilter==='unread'&&!e.read||this.eventFilter==='retry'&&e.retry||this.eventFilter==='alerts'&&e.level!=='info')&&(!q||[e.kind,e.message,e.record_id].join(' ').toLowerCase().includes(q)))
  },
  selectedEvents(){return this.events.filter(e=>this.marked.includes(e.id))},
 },
 methods:{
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
 }
};

'use strict';
const navigation=[
 {key:'dashboard',name:'仪表盘',short:'首页',icon:'grid'},
 {key:'queue',name:'整理任务',short:'任务',icon:'inbox',children:[
  {key:'queue',name:'任务队列'},{key:'review',name:'人工确认'},{key:'exclusions',name:'排除管理'}]},
 {key:'seasons',name:'媒体库',icon:'film',children:[
  {key:'seasons',name:'追番管理'},{key:'editions',name:'版本管理'},{key:'health',name:'媒体库体检'}]},
 {key:'history',name:'整理历史',short:'历史',icon:'history'},
 {key:'sources',name:'资源中心',short:'资源',icon:'nas'},
 {key:'notifications',name:'通知中心',short:'通知',icon:'bell'},
 {key:'settings',name:'系统设置',short:'设置',icon:'settings',children:[
  {key:'settings',name:'整理设置'},{key:'data',name:'数据管理'}]}
];
function sectionFor(view){
 return navigation.find(s=>s.key===view||s.children?.some(c=>c.key===view))
}
const sideMenu={
 props:['current','review','unread'],
 data:()=>({navigation}),
 template:`<nav aria-label="主导航">
  <a v-for="n in navigation" :key="n.key" :href="'#'+n.key" :class="{selected:current===n.key}" :aria-current="current===n.key?'page':null">
   <ico :name="n.icon"></ico>
   <span class="navFull">{{n.name}}</span><span class="navShort" aria-hidden="true">{{n.short||n.name}}</span>
   <small v-if="n.key==='queue'&&review" :aria-label="review+' 项待确认'">{{review}}</small>
   <small v-if="n.key==='notifications'&&unread" :aria-label="unread+' 条未读'">{{unread}}</small>
  </a>
 </nav>`
};
const pageTabs={
 props:['section','view','review'],
 template:`<div v-if="section.children" class="pageTabs" role="navigation" :aria-label="section.name">
  <a v-for="t in section.children" :key="t.key" :href="'#'+t.key" :aria-current="view===t.key?'page':null">
   {{t.name}}<span v-if="t.key==='review'&&review">{{review}}</span>
  </a>
 </div>`
};
const modeSwitch={
 props:['advanced'],emits:['change'],
 template:`<div class="modeSwitch" role="group" aria-label="设置模式">
  <button :aria-pressed="!advanced" @click="$emit('change',false)">基础设置</button>
  <button :aria-pressed="advanced" @click="$emit('change',true)">高级设置</button>
 </div>`
};

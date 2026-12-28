'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');

const asset = name => fs.readFileSync(path.join(__dirname, '..', name), 'utf8');
function consoleState(fetchOverride) {
  let component;
  const vue = { createApp(options) {
    component = options;
    return { component() {}, mount() {} };
  }};
  const requests = [];
  vm.runInNewContext(asset('app.js'), {
    Vue: vue, location: { host: 'localhost' }, URLSearchParams,
    fetch: fetchOverride || (async (url, opts) => {
      requests.push({url, body: JSON.parse(opts.body)});
      return {status: 200, ok: true, json: async () => ({bound: 3})};
    })
  });
  const state = Object.assign(component.data(), component.methods, {
    notify() {}, run(fn) { this.done = fn(); }, requests
  });
  if (!fetchOverride) state.refresh = () => {};
  for (const [key, fn] of Object.entries(component.computed)) {
    if (typeof fn === 'function') Object.defineProperty(state, key, {get: fn.bind(state)});
  }
  return state;
}

test('records errors keep dashboard live and recover separately from connection loss', async () => {
  let mode = 'invalid';
  const s = consoleState(async url => {
    if (mode === 'offline') throw Error('unreachable');
    if (url === '/api/dashboard') return {status:200, ok:true, json:async()=>({stats:{count:11}})};
    if (mode === 'invalid') return {status:422, ok:false, json:async()=>({error:'路径不合法'})};
    if (mode === 'html') return {status:502, ok:false, json:async()=>{throw Error('html')}};
    return {status:200, ok:true, json:async()=>({items:[{id:18}],total:1})};
  });
  await s.refresh();
  assert.equal(s.offline, false);
  assert.equal(s.stats.count, 11);
  assert.match(s.refreshError,/任务列表.*路径不合法/);
  mode = 'html';
  await s.refresh();
  assert.equal(s.offline, false);
  assert.match(s.refreshError,/HTTP 502/);
  mode = 'offline';
  await s.refresh();
  assert.equal(s.offline, true);
  mode = 'ok';
  await s.refresh();
  assert.equal(s.offline, false);
  assert.equal(s.refreshError,'');
  assert.equal(s.rows[0].id,18);
});

test('batch preview and POST preserve gaps across pages and offset all files equally', async () => {
  const s = consoleState();
  s.hints = {
    1: {type:'tv', season:1, episode:1}, 2: {type:'tv', season:1, episode:10},
    3: {type:'tv', season:1, episode:2}
  };
  s.rows = [{id:2}, {id:1}];
  s.selectPage();
  s.rows = [{id:3}];
  s.selectPage();
  s.openBind();
  assert.equal(s.start, 1);
  s.start = 4;
  s.offset = -1;
  assert.match(s.bindGuide, /缺集/);
  assert.deepEqual(Array.from(s.bindRows, row => row.target), [3,4,12]);
  s.match = {id:18, media_type:'tv', provider:'tmdb'};
  s.bind();
  await s.done;
  assert.equal(s.requests[0].url, '/api/review/bind');
  assert.deepEqual(s.requests[0].body.ids, [1,3,2]);
  assert.deepEqual(s.requests[0].body.episodes, [3,4,12]);
});

test('preview selects filtered files and excludes skipped or blocked rows', () => {
  const s = consoleState();
  s.preview = {items:[
    {ref:1,path:'B/E1.mkv',size:12,detail:{action:'new',target:'X/E1.mkv',bytes:14,check:'first'}},
    {ref:2,path:'B/E2.mkv',size:10,detail:{action:'conflict'}},
    {ref:3,path:'A/E1.mkv',size:9,detail:{action:'replace',target:'x/e1.MKV',bytes:10,check:'second'}},
    {ref:4,path:'A/E3.mkv',size:9},
    {path:'A/E4.mkv',reason:'已删除'}
  ]};
  s.previewQuery='B/';
  s.selectVisible();
  assert.deepEqual(Array.from(s.scanRefs),[1]);
  assert.equal(s.scanSummary.bytes,14);
  s.previewQuery='A/';
  s.selectVisible();
  assert.deepEqual(Array.from(s.scanRefs),[1,3,4]);
  assert.equal(s.scanSummary.collisions.size,2);
  assert.equal(s.scanSummary.unchecked,1);
  assert.equal(s.scanSummary.replace,1);
  assert.equal(s.scanSummary.blocked,1);
  s.selectVisible();
  assert.equal(s.scanSummary.collisions.size,0);
  assert.deepEqual(Object.keys(s.scanSummary.checks),['1']);
});

test('season filtering keeps duplicates separate from missing episodes', () => {
  const s=consoleState();
  s.tracking.items=[
    {title:'星旅',provider:'tmdb',id:17,folders:{Serial:3},missing:[2,3,4,6],duplicates:[]},
    {title:'另一部',provider:'bangumi',id:28,folders:{WEBrip:1,BDrip:1},missing:[],duplicates:[1]}
  ];
  s.seasonFilter='gaps';
  assert.equal(s.seasonRows.length,1);
  assert.equal(s.episodeRanges(s.seasonRows[0].missing),'2–4、6');
  s.seasonFilter='multiple';
  assert.equal(s.seasonRows[0].id,28);
  s.seasonQuery='星旅';
  assert.equal(s.seasonRows.length,0);
});

test('reject duplicates, mixed seasons, partial matches and out of bounds mappings', () => {
  const s = consoleState();
  s.chosen = [1,2];
  s.hints[1] = {type:'tv', season:1, episode:1};
  s.openBind();
  assert.match(s.bindingProblem, /部分/);
  s.hints[2] = {type:'tv', season:2, episode:1};
  assert.match(s.bindingProblem, /不同季/);
  s.hints[2].season = 1;
  assert.match(s.bindingProblem, /重复/);
  s.hints[2].episode = 2;
  s.start = 9999;
  assert.match(s.bindingProblem, /检查/);
  s.hints = {};
  s.openBind();
  assert.equal(s.bindingProblem, '');
  assert.match(s.bindGuide, /勾选顺序/);
});

test('per-file targets preserve specials, optional entry IDs and cross-season numbering',async()=>{
  const s=consoleState();
  s.chosen=[1,2,3];
  s.hints={
    1:{type:'tv',season:1,episode:13,path:'E13.mkv'},
    2:{type:'tv',season:2,episode:1,path:'S02E01.mkv'},
    3:{type:'tv',season:0,episode:1,path:'SP.mkv'}
  };
  s.openBind();
  s.match={id:91,media_type:'tv',provider:'tmdb'};
  assert.match(s.bindingProblem,/不同季/);
  s.toggleMapping();
  assert.equal(s.bindingProblem,'');
  const row=s.drafts.find(r=>r.id===1);
  row.toSeason=2;row.target=1;
  assert.match(s.bindingProblem,/重复/);
  assert.equal(s.repeatedTargets.size,2);
  row.mid=91;
  assert.match(s.bindingProblem,/重复/);
  row.mid=101;
  assert.equal(s.bindingProblem,'');
  s.bind();await s.done;
  const body=s.requests[0].body;
  assert.deepEqual(body.ids,[3,1,2]);
  assert.equal('start_episode' in body,false);
  assert.deepEqual(body.mapping,[{id:3,season:0,episode:1},{id:1,season:2,episode:1,metadata_id:101},{id:2,season:2,episode:1}]);
});

test('absolute episode conversion keeps gaps and requires a number for unidentified files',()=>{
  const s=consoleState();
  s.chosen=[1,2,3];s.hints={1:{type:'tv',season:1,episode:13},2:{type:'tv',season:1,episode:15}};
  s.openBind();s.toggleMapping();s.season=2;s.offset=-12;
  s.fillEpisodes('absolute');
  assert.deepEqual(Array.from(s.drafts,r=>r.target),[1,3,'']);
  assert.match(s.bindingProblem,/目标季/);
  s.start=13;s.fillEpisodes('continuous');
  assert.deepEqual(Array.from(s.drafts,r=>r.target),[1,2,3]);
  assert.equal(s.bindingProblem,'');
});

test('edition list distinguishes live pairs and restorable versions',()=>{
  const s=consoleState();
  s.editionData.items=[
    {title:'已洗版',id:1,versions:[{id:4,held:'2026-01-01',file:'WEB.mkv'},{id:5,file:'BD.mkv'}]},
    {title:'两版',id:2,versions:[{id:6},{id:7}]}
  ];
  s.editionFilter='live';assert.equal(s.editionRows[0].id,2);
  s.editionFilter='held';assert.equal(s.editionRows[0].id,1);
  assert.equal(s.heldVersions.length,1);
  s.editionQuery='web';assert.equal(s.editionRows.length,1);
});

test('embedded Vue template renders the console, edition and mapping controls',()=>{
  const env=vm.createContext({console,URLSearchParams});
  vm.runInContext(asset('vue.js'),env);
  const html=asset('index.html');
  const compiled=env.Vue.compile(html.slice(html.indexOf('<div id="app"'),html.indexOf('</body>')),{
    decodeEntities:text=>text.replaceAll('&amp;','&').replaceAll('&lt;','<').replaceAll('&gt;','>').replaceAll('&quot;','"')
  });
  const s=consoleState();
  for(const [key,fn] of Object.entries(s))if(typeof fn==='function')s[key]=fn.bind(s);
  function render(){
    const parts=[];
    function walk(n){
      if(typeof n==='string')parts.push(n);
      else if(Array.isArray(n))n.forEach(walk);
      else if(n?.children)walk(n.children);
    }
    walk(compiled.call(s,s,[]));
    return parts.join(' ');
  }
  s.view='editions';
  s.editionData.items=[{id:22,provider:'tmdb',title:'测试多版',season:1,episode:2,versions:[
    {id:1,file:'1.mkv',group:'Serial',size:42,held:'2026-10-10T00:00:00Z'},
    {id:2,file:'2.mkv',size:24,group:'BDrip'}
  ]}];
  assert.match(render(),/测试多版/);
  assert.match(render(),/永久清理/);
  s.view='review';s.chosen=[1,2];
  s.hints={1:{type:'tv',season:1,episode:9,path:'1.mkv'},2:{type:'tv',season:0,episode:1,path:'sp.mkv'}};
  s.openBind();s.toggleMapping();
  assert.match(render(),/目标季/);
  assert.match(render(),/修正识别信息/);
  s.closeDialog();
  s.editSeries({name:'编辑测试',title:'原名',key:'abc',season:1,provider:'tmdb'});
  assert.match(render(),/编辑测试/);s.closeDialog();
  s.view='seasons';
  s.tracking.items=[{id:20,title:'星旅',provider:'tmdb',season:1,expected:12,collected:10,missing:[5,6],duplicates:[],episodes:[{number:1,path:'Y:/Anime/Serial/Show/E1.mkv',folder:'Serial'}],folders:{Serial:10},state:'missing',broadcast:'已完结',reason:'等待补齐'}];
  assert.match(render(),/5–6/);assert.match(render(),/复查本季/);
  s.view='queue';s.preview={count:1,available:60000,items:[{ref:1,size:150,path:'test.mkv',detail:{provider:'bangumi',metadata_id:9,title:'预演作品',action:'new',check:'a',bytes:300,target:'D:/Anime/Serial/target.mkv'}}]};s.scanRefs=[1];
  assert.match(render(),/预演作品/);assert.match(render(),/目标可用/);
  s.job={stage:'inspect',total:2,current:1,name:'test.mkv'};
  assert.match(render(),/正在预演入库/);
  s.job=s.preview=null;
  s.view='notifications';
  s.events=[{id:4,kind:'入库',level:'info',message:'示例入库',read:true},{id:6,kind:'失败',level:'error',message:'整理失败',retry:true}];
  s.marked=[6];
  assert.match(render(),/示例入库/);
  s.eventFilter='retry';
  assert.doesNotMatch(render(),/示例入库/);
  assert.match(render(),/重试失败任务/);
  s.view='health';
  s.health={report:{issues:1,available:1000,counts:{'文件缺失':1},items:[{kind:'文件缺失',path:'missing.mkv',advice:'恢复文件'}]}};
  assert.match(render(),/missing.mkv/);
  s.view='data';
  s.storage={mode:'subscriber',revision:'1234567800',counts:{records:32},cache:{files:2,bytes:1024,limit:65536},migration:{at:'2026-01-01T00:00:00Z',counts:{}},external:true,ids:['download_01'],roots:['D:/downloads']};
  assert.match(render(),/预览订阅更新/);assert.match(render(),/外部修改/);
  s.proposal={action:'import',result:{added:4,skipped:1,issues:['锁定测试']}};
  assert.match(render(),/锁定测试/);assert.match(render(),/确认应用/);
  s.view='settings';s.data.local=true;
  s.cfg={qb_mode:'webui_auto',source_paths:'',qb_mappings:[{remote:'/tv',local:'D:/tv'}]};
  s.group=1;
  assert.match(render(),/多路径映射/);
  assert.match(render(),/试算映射/);
  s.group=0;
  assert.match(render(),/创建备份/);
});

'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const vm = require('node:vm');

const {asset}=require('./assets.cjs');
function consoleState(fetchOverride, environment={}) {
  let component;
  const vue = { createApp(options) {
    component = options;
    return { component() {}, mount() {} };
  }};
  const requests = [];
  vm.runInNewContext(asset('app.js'), {
    ...environment, Vue: vue, location: { host: 'localhost' }, URLSearchParams, setTimeout, clearTimeout, AbortController,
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

test('unset and malformed dates have a consistent placeholder in the console', () => {
  const state=consoleState();
  for(const value of [null,undefined,'','invalid','0001-01-01T00:00:00Z'])assert.equal(state.date(value),'—');
  assert.match(state.date('2027-01-02T12:03:00'),/12:03/);
});

test('only local settings send data access rules and clearing sends an empty list', async () => {
  const sent=[];
  const s=consoleState(async(url,opts)=>{
    assert.equal(url,'/api/settings');
    assert.equal(opts.method,'PUT');
    sent.push(JSON.parse(opts.body));
    return {status:400,ok:false,json:async()=>({error:'test before reload'})};
  });
  s.cfg={port:8080,webhook_token:'fixture',source_paths:'',categories:'',version_retention_days:0,
    data_allowlist:'192.168.50.9， 10.0.0.0/24\n\n172.16.2.3 '};
  s.lan={local:true};
  s.save();
  await assert.rejects(s.done,/test before reload/);
  assert.deepEqual(sent[0].data_allowlist,['192.168.50.9','10.0.0.0/24','172.16.2.3']);
  s.cfg.data_allowlist='';
  s.save();
  await assert.rejects(s.done,/test before reload/);
  assert.deepEqual(sent[1].data_allowlist,[]);
  s.lan={local:false,data_allowed:true};
  s.cfg.data_allowlist='192.168.1.0/24';
  s.save();
  await assert.rejects(s.done,/test before reload/);
  assert.equal(Object.hasOwn(sent[2],'data_allowlist'),false);
});

test('network diagnosis respects draft routes, cancellation and direct comparison', async () => {
  const sent=[];
  const s=consoleState(async(url,opts)=>{
    assert.equal(url,'/api/metadata/diagnose');
    const req=JSON.parse(opts.body);
    sent.push(req);
    if(req.provider==='bangumi')await new Promise((_,reject)=>opts.signal.addEventListener('abort',()=>reject(Error('cancel'))));
    return {status:200,ok:true,json:async()=>({route:req.direct?'direct':'custom'})};
  });
  s.cfg={tmdb_api_key:'sample-key',proxy:'http://localhost:8899'};
  s.proxyDraft.anilist={mode:'custom',url:'socks5://localhost:1080'};
  s.proxyDraft.bangumi.mode='direct';
  assert.equal(s.usingProxy('bangumi'),false);
  assert.deepEqual({...s.networkOverrides()},{anilist:'socks5://localhost:1080',bangumi:'direct'});
  await s.diagnose('anilist');
  await s.diagnose('anilist',true);
  assert.equal(s.probes.anilist.configured.route,'custom');
  assert.equal(s.probes.anilist.compare.route,'direct');
  assert.equal(sent[0].tmdb_api_key,'');
  assert.deepEqual(sent[1].provider_proxies,{});
  assert.equal(sent[1].proxy,'');
  const pending=s.diagnose('bangumi');
  assert.equal(s.probing,true);
  s.cancelProbes();
  await pending;
  assert.equal(s.probing,false);
  assert.equal(s.probes.bangumi.configured.error,'已取消');
  s.proxyDraft.tmdb.mode='custom';
  assert.throws(()=>s.networkOverrides(),/独立代理/);
});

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

test('new scan never reuses a previously selected number for a different file',async()=>{
  const s=consoleState(async()=>({ok:true,status:202,json:async()=>({
    done:true,plan:{version:'next',items:[{ref:1,path:'New.mkv',size:200}]}
  })}));
  s.preview={version:'old',items:[{ref:1,path:'Old.mkv',size:100}]};
  s.scanRefs=[1];
  s.closeDialog();
  s.scan();
  await s.done;
  assert.equal(s.preview.items[0].path,'New.mkv');
  assert.equal(s.scanRefs.length,0);
  assert.equal(s.scanSummary.bytes,0);
});

test('cancelling a retry keeps unfinished failures blocked and retryable',async()=>{
  const s=consoleState(async()=>({ok:true,status:202,json:async()=>({
    done:true,current:1,error:'扫描已取消',plan:{version:'v',items:[
      {ref:1,path:'1.mkv',detail:{action:'new',target:'a.mkv',check:'fresh'}},
      {ref:2,path:'2.mkv'}
    ]}
  })}));
  s.preview={version:'v',items:[1,2].map(ref=>({ref,path:ref+'.mkv',detail:{action:'error',message:'请求超时'}}))};
  s.scanAction('inspect',false,true);
  await s.done;
  assert.deepEqual(Array.from(s.retryPreviewRefs),[2]);
  assert.equal(s.preview.items[1].detail.message,'请求超时');
  s.selectVisible();
  assert.deepEqual(Array.from(s.scanRefs),[1]);
});

test('temporary polling error resumes the same job without a second submission',async()=>{
  let posts=0,polls=0;
  const s=consoleState(async(url,opts)=>{
    if(opts.method==='POST'){
      posts++;
      assert.equal(url,'/api/scan/jobs');
      return {ok:true,status:202,json:async()=>({id:'job1',done:false})};
    }
    assert.equal(url,'/api/scan/jobs/job1');
    if(++polls===1)throw Error('disconnected');
    return {ok:true,status:200,json:async()=>({done:true,detected:1})};
  });
  s.refresh=async()=>{};
  s.scanRefs=[1];
  s.preview={version:'v',items:[{ref:1,path:'1.mkv',size:12,detail:{action:'new',target:'X/1.mkv',check:'valid'}}]};
  s.scanAction('submit');
  await s.done;
  assert.equal(posts,1);
  assert.equal(polls,2);
  assert.equal(s.preview,null);
  assert.equal(s.job,null);
  assert.equal(s.scanRefs.length,0);
});

test('retry only filtered preview failures and retain verified choices',async()=>{
  let posted;
  const s=consoleState(async(url,options)=>{
    assert.equal(url,'/api/scan/jobs');
    posted=JSON.parse(options.body);
    return {status:202,ok:true,json:async()=>({done:true,plan:{version:'v',items:[
      {ref:1,path:'a/ok.mkv'},
      {ref:2,path:'a/retry.mkv',detail:{action:'new',check:'fresh',target:'dest/retry.mkv'}},
      {ref:3,path:'a/conflict.mkv'},
      {ref:4,path:'b/retry.mkv'}
    ]}})};
  });
  s.preview={version:'v',items:[
    {ref:1,path:'a/ok.mkv',detail:{action:'new',check:'ok',target:'dest/ok.mkv'}},
    {ref:2,path:'a/retry.mkv',detail:{action:'error'}},
    {ref:3,path:'a/conflict.mkv',detail:{action:'conflict'}},
    {ref:4,path:'b/retry.mkv',detail:{action:'error'}}
  ]};
  s.previewQuery='a/';
  s.scanRefs=[1];
  s.scanAction('inspect',false,true);
  await s.done;
  assert.deepEqual(posted.selected,[2]);
  assert.deepEqual(Array.from(s.scanRefs),[1]);
  assert.equal(s.preview.items[0].detail.check,'ok');
  assert.equal(s.preview.items[1].detail.check,'fresh');
  assert.equal(s.preview.items[2].detail.action,'conflict');
  assert.deepEqual(Array.from(s.retryPreviewRefs),[4]);
});

test('canceled preview shows completed results and drops stale checks for unfinished items',async()=>{
  const s=consoleState(async()=>({ok:true,status:202,json:async()=>({
    done:true,current:1,error:'扫描已取消',plan:{version:'v',items:[
      {ref:1,path:'1.mkv',size:10,detail:{action:'new',check:'updated',target:'dest/1.mkv'}},
      {ref:2,path:'2.mkv',size:12}
    ]}
  })}));
  s.scanRefs=[1,2];
  s.preview={version:'v',items:[{ref:1,path:'1.mkv'},{ref:2,path:'2.mkv',detail:{action:'new',check:'old',target:'dest/2.mkv'}}]};
  s.scanAction('inspect');
  await s.done;
  assert.equal(s.job,null);
  assert.equal(s.scanSummary.checks[1],'updated');
  assert.equal(s.scanSummary.checks[2],undefined);
  assert.equal(s.scanSummary.unchecked,1);
});

test('exclusion manager filters by reason and path and clears only selected markers',async()=>{
  const s=consoleState(async(url,opts)=>{
    assert.equal(url,'/api/exclusions/restore');
    assert.equal(opts.method,'POST');
    assert.deepEqual(JSON.parse(opts.body),{ids:['d1','d2']});
    return {status:200,ok:true,json:async()=>({restored:2})}
  });
  s.refresh=async()=>{};
  s.view='exclusions';
  s.exclusions=[
    {restore_id:'d1',kind:'dismissed',path:'Show/01.mkv'},
    {restore_id:'d2',kind:'dismissed',path:'Show/02.mkv'},
    {restore_id:'u',kind:'undone',path:'Show/03.mkv'}
  ];
  s.excludeQuery='show/';
  s.excludeKind='dismissed';
  s.toggleExclusions();
  assert.equal(s.allExcludedSelected,true);
  s.chooseRestore(s.selectedExclusions);
  assert.equal(s.restoreChoice.rules,0);
  s.applyRestore('only');
  await s.done;
  assert.equal(s.restoreChoice,null);
  assert.equal(s.restoreMarked.length,0);
  assert.deepEqual(s.exclusions.map(i=>i.restore_id),['u']);
});

test('restored preview has a separate selection and submits only verified choices',async()=>{
  const calls=[];
  const s=consoleState(async(url,opts)=>{
    assert.equal(url,'/api/scan/jobs');
    calls.push(JSON.parse(opts.body));
    return {status:202,ok:true,json:async()=>calls.length===1?{done:true,plan:{
      version:'restored',restore:['undo','extra'],count:2,items:[
        {ref:1,path:'A.mkv',size:10,detail:{action:'new',target:'out/a',check:'checked'}},
        {ref:2,path:'Extras/B.mkv',size:12,detail:{action:'error',message:'failed'}}
      ]
    }}:{done:true,detected:1}}
  });
  s.refresh=async()=>{};
  s.preview={version:'old',count:1,items:[
    {ref:1,path:'other.mkv',detail:{action:'new',target:'wrong',check:'old'}},
    {restore_id:'undo',path:'A.mkv',kind:'undone',reason:'已回滚'},
    {restore_id:'extra',path:'Extras/B.mkv',kind:'rule',reason:'附加内容目录'},
    {path:'done.mkv',reason:'已有任务或入库记录'}
  ]};
  s.scanRefs=[1];s.previewFilter='excluded';
  s.toggleExclusions();
  assert.equal(s.selectedExclusions.length,2);
  s.chooseRestore(s.selectedExclusions);
  s.applyRestore('only');
  assert.equal(calls.length,0);
  s.closeDialog();
  assert.equal(s.preview.version,'old');
  s.chooseRestore(s.selectedExclusions);
  s.applyRestore('inspect');await s.done;
  assert.deepEqual(calls[0],{action:'inspect',full:true,restore:['undo','extra']});
  assert.deepEqual(Array.from(s.scanRefs),[1]);
  s.scanAction('submit');await s.done;
  assert.deepEqual(calls[1],{action:'submit',full:false,version:'restored',selected:[1],checks:{1:'checked'},restore:['undo','extra']});
  assert.equal(s.preview,null);
});

test('direct restore from exclusions sends one ID without a previous scan or file paths',async()=>{
  const requests=[];
  const s=consoleState(async(url,opts)=>{
    requests.push({url,body:JSON.parse(opts.body)});
    return {status:202,ok:true,json:async()=>({done:true,detected:1})}
  });
  s.refresh=async()=>{};
  s.view='exclusions';
  s.exclusions=[{restore_id:'r',path:'A.mkv',kind:'undone'}];
  s.scanRefs=[88];
  s.chooseRestore(s.exclusions);
  s.applyRestore('submit');
  await s.done;
  assert.deepEqual(requests,[{url:'/api/scan/jobs',body:{action:'submit',full:true,restore:['r']}}]);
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
  s.view='exclusions';
  s.exclusions=[{path:'D:/Show/S01E09.mkv',size:1600,kind:'undone',reason:'已回滚',restore_id:'undo'}];
  assert.match(render(),/已排除文件/);assert.match(render(),/S01E09/);
  s.chooseRestore(s.exclusions);
  assert.match(render(),/仅取消排除/);assert.match(render(),/重新预演/);assert.match(render(),/直接入队/);
  s.closeDialog();
  s.view='queue';s.preview={count:0,items:[{path:'test.mkv',kind:'rule',size:20,reason:'附加内容',restore_id:'extra'}]};
  s.previewFilter='excluded';
  assert.match(render(),/单次放行/);assert.match(render(),/全选可恢复项/);
  s.chooseRestore(s.preview.items);
  assert.doesNotMatch(render(),/仅取消排除/);
  s.closeDialog();s.closeDialog();s.previewFilter='all';
  s.view='seasons';
  s.tracking.items=[{id:20,title:'星旅',provider:'tmdb',season:1,expected:12,collected:10,missing:[5,6],duplicates:[],episodes:[{number:1,path:'Y:/Anime/Serial/Show/E1.mkv',folder:'Serial'}],folders:{Serial:10},state:'missing',broadcast:'已完结',reason:'等待补齐'}];
  assert.equal(s.seasonLayout,'wall');
  assert.match(render(),/海报墙/);
  s.seasonLayout='list';
  assert.match(render(),/5–6/);assert.match(render(),/复查本季/);
  s.view='queue';s.preview={count:1,available:60000,items:[{ref:1,size:150,path:'test.mkv',detail:{provider:'bangumi',metadata_id:9,title:'预演作品',action:'new',check:'a',bytes:300,target:'D:/Anime/Serial/target.mkv'}}]};s.scanRefs=[1];
  assert.match(render(),/预演作品/);assert.match(render(),/目标可用/);
  s.job={stage:'inspect',total:2,current:1,name:'test.mkv'};
  assert.match(render(),/正在预演入库/);
  s.job={stage:'inspect',current:1,total:3,elapsed:17,active:[{name:'Show.S01E02.mkv',ref:2,phase:'TMDB · 获取海报',elapsed:5}]};
  assert.match(render(),/获取海报/);
  assert.match(render(),/已核对 1 \/ 3/);
  assert.match(render(),/Show\.S01E02/);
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
  s.view='data';s.lan={local:true,data_allowed:true};
  s.storage={mode:'subscriber',revision:'1234567800',counts:{records:32},cache:{files:2,bytes:1024,limit:65536},migration:{at:'2026-01-01T00:00:00Z',counts:{}},external:true,ids:['download_01'],roots:['D:/downloads']};
  assert.match(render(),/预览订阅更新/);assert.match(render(),/外部修改/);
  s.proposal={action:'import',result:{added:4,skipped:1,issues:['锁定测试']}};
  assert.match(render(),/锁定测试/);assert.match(render(),/确认应用/);
  assert.match(render(),/下载目录重绑/);
  s.view='settings';s.advanced=true;
  s.cfg={qb_mode:'webui_auto',source_paths:'',qb_mappings:[{remote:'/tv',local:'D:/tv'}]};
  s.group=1;
  assert.match(render(),/多路径映射/);
  assert.match(render(),/试算映射/);
  s.group=0;
  assert.match(render(),/创建备份/);
  s.lan={local:false,data_allowed:false};
  assert.doesNotMatch(render(),/创建备份/);
  s.lan.data_allowed=true;s.backupsOpen=true;s.backups=[{id:'demo.mfb',size:10}];
  assert.match(render(),/创建备份/);
  assert.doesNotMatch(render(),/恢复此备份/);
});


test('adaptive polling backs off while idle and preserves active work',()=>{
 const s=consoleState();
 s.view='dashboard';
 assert.equal(s.pollDelay(),8000);
 s.stats.active=1;
 assert.equal(s.pollDelay(),2000);
 s.view='settings';
 assert.equal(s.pollDelay(),30000);
 s.data.library_job={running:true};
 assert.equal(s.pollDelay(),2000);
 s.offline=true;
 assert.equal(s.pollDelay(),5000);
});

test('overview avoids list queries and source configuration loads only on entry or demand',async()=>{
 const paths=[];
 const s=consoleState(async url=>{
  paths.push(url);
  return {status:200,ok:true,json:async()=>url==='/api/dashboard'?{stats:{},progress:{}}:{mode:'directory',destination:'D:/Media',layout:'merged',targets:{Serial:'D:/Serial'}}};
 });
 s.view='dashboard';await s.refresh();
 assert.deepEqual(paths,['/api/dashboard']);
 s.view='sources';await s.refresh();await s.refresh();
 assert.equal(paths.filter(x=>x==='/api/sources').length,1);
 assert.equal(s.targetRows.length,5);
 assert.equal(s.targetRows[0].path,'D:/Serial');
 assert(!s.targetRows.some(x=>x.key==='AMovies'));
 await s.refresh(true);
 assert.equal(paths.filter(x=>x==='/api/sources').length,2);
});

test('calendar respects Beijing days, counts seasons once, and never invents a broadcast time',()=>{
 const s=consoleState();
 const now=new Date('2026-12-31T18:30:00+08:00');
 const at=(h)=>Date.parse('2026-12-31T00:00:00+08:00')/1000+h*3600;
 s.studioMinute=Math.floor(+now/60000);
 const show={provider:'anilist',id:42,title:'星旅',season:1};
 s.scheduleShows=[
  {...show,slots:[{episode:3,at:at(21)},{episode:2,at:at(17)},{episode:4,at:at(25)}]},
  {...show,season:2,slots:[{episode:1,date:'2026-12-31'}]},
  {...show,id:45,slots:[{episode:1,date:'2026-12-30'}]},
  {...show,id:48,slots:[{episode:1,date:'2027-01-07'}]}
 ];
 const days=s.scheduleDays;
 assert.equal(days[0].count,2);
 assert.equal(days[0].rows.length,3);
 assert.equal(days[0].rows[0].status,'已播 · 等待资源');
 assert.equal(s.scheduleNext.left,'2 小时 30 分钟后放送');
 assert.equal(days[0].rows[1].status,'待播出');
 assert.equal(days[0].rows[2].time,'时间待定');
 assert.equal(s.scheduleTimeline.points.length,2);
 assert.equal(s.scheduleTimeline.aired,1);
 assert.equal(s.scheduleTimeline.clock,'18:30');
 assert.equal(days[1].key,'2027-01-01');
 assert.equal(days[1].rows[0].slot.episode,4);
 assert.equal(days[7].count,2);
 assert.equal(days[7].rows[0].time,'日期待定');
 assert.equal(days[7].rows[1].time,'01/07');
 s.pickScheduleDay(days[7]);
 assert.equal(s.scheduleTimeline,null);
 s.pickScheduleDay(days[0]);
 s.studioMinute=at(24)/60;
 assert.equal(s.scheduleDay.key,'2027-01-01');
});

test('calendar separates estimates, cached times, downloads and collected episodes',()=>{
 const s=consoleState();
 const now=Date.parse('2026-12-31T18:30:00+08:00')/1000;
 s.studioMinute=now/60;
 const show={provider:'anilist',id:42,title:'星旅',season:1};
 s.scheduleShows=[
  {...show,slots:[
   {episode:1,at:now-300,estimated:true},
   {episode:2,at:now-200,download:'下载中',progress:0.642},
   {episode:3,at:now-120,collected:true,download:'下载中'},
   {episode:4,at:now+60,changed:true,group:'Aster',predicted:now+7200,samples:4}
  ]},
  {...show,id:43,stale:true,slots:[{episode:3,at:now+15}]},
  {...show,id:44,note:'休播中',slots:[]}
 ];
 const rows=s.scheduleDay.rows;
 assert.equal(rows[0].status,'放送待确认');
 assert.equal(rows[1].status,'下载中 64%');
 assert.equal(rows[2].status,'已入库');
 assert.equal(rows[3].status,'缓存待更新');
 assert.equal(rows[4].extra,'预计 20:30 到达');
 assert.match(rows[4].hint,/Aster · 近 4 集/);
 assert.equal(rows[4].status,'已改期');
 assert.equal(s.scheduleTimeline.pending,1);
 assert.equal(s.scheduleDays[7].rows[0].status,'休播中');
 assert.equal(s.scheduleNext.label,'星旅 · 第 4 集');
 s.goNextAiring();
 assert.equal(s.schedulePageIndex,1);
});

test('basic settings retain advanced draft and unchanged saves bypass service reload',async()=>{
 const s=consoleState();
 s.cfg={target_type:'local',organize_rules:[{name:'OVA'}],reserve_gb:5};
 s.savedDraft=s.draftKey();
 s.changeMode(true);s.selectGroup(6);
 s.changeMode(false);assert.equal(s.group,0);
 assert(!s.fields.some(f=>f[0]==='reserve_gb'));
 s.changeMode(true);
 assert(s.fields.some(f=>f[0]==='reserve_gb'));
 assert.equal(s.cfg.organize_rules[0].name,'OVA');
 s.save();await s.done;
 assert.equal(s.requests.length,0);
});

test('a background tab suspends polling unless it is watching for desktop alerts', () => {
 const document={hidden:true};
 const s=consoleState(undefined,{document});
 s.view='dashboard';
 s.stats.active=1;
 assert.equal(s.pollDelay(),0);
 s.desktopAlerts=true;
 assert.equal(s.pollDelay(),30000);
 s.desktopAlerts=false;
 let count=0;
 s.poll=()=>count++;
 s.visibility();
 assert.equal(count,0);
 document.hidden=false;
 s.visibility();
 assert.equal(count,1);
 assert.equal(s.pollDelay(),2000);
});

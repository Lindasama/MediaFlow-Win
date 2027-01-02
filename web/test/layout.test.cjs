'use strict';
// Optional browser regression test. Playwright is only needed on the test machine.
const test = require('node:test');
const assert = require('node:assert/strict');
const {serveAsset} = require('./assets.cjs');

let playwright;
try {
  playwright = require.resolve('playwright');
} catch (err) {
  if (err.code !== 'MODULE_NOT_FOUND') throw err;
}

test('library calendar keeps dates, episodes and download rows inside their cards', {
  skip: !playwright && 'Install Playwright to run the layout checks'
}, async t => {
  const {chromium} = require(playwright);
  const browser=await chromium.launch({channel:process.env.MEDIAFLOW_TEST_BROWSER || 'chrome'});
  t.after(()=>browser.close());
  const page=await browser.newPage({viewport:{width:414,height:896},isMobile:true,hasTouch:true});
  page.setDefaultTimeout(5000);
  const items=['很长的番剧片名'.repeat(12),'Release'.repeat(16),'星旅'].map((title,i)=>({
    provider:'tmdb',id:100+i,season:1,title,folders:{Serial:3},missing:[],duplicates:[],episodes:[],
    collected:3,expected:12,broadcast:'连载中'
  }));
  const calendar=items.map((item,i)=>({...item,slots:[{
    date:'2099-01-08',episode:101+i,at:i===2?0:Date.parse('2099-01-08T20:25:00+08:00')/1000,estimated:i===1
  }]}));
  const data={
    '/api/dashboard':{stats:{},progress:{},qb_mode:'webui_auto'},
    '/api/seasons':{items,calendar},
    '/api/tracking/downloads':{at:'2027-01-02T12:02:00+08:00',url:'http://localhost:8080/',absent:[],
      items:items.map(x=>({name:x.title+' - S01E03 [1080p]',progress:1,state:'queuedUP',status:'COMPLETED'}))}
  };
  await page.route('**/*',route=>{
    const pathname=new URL(route.request().url()).pathname;
    if(Object.hasOwn(data,pathname))return route.fulfill({json:data[pathname]});
    return serveAsset(route,pathname.slice(1)||'index.html');
  });
  await page.goto('http://localhost/#seasons');
  await page.getByRole('button',{name:'对照 qBittorrent'}).click();
  await page.locator('.downloadList .mfLine').first().waitFor();
  const cards=page.locator('.mfCalendar button');
  assert.equal(await cards.count(),3);
  assert.match(await cards.filter({hasText:'E102'}).innerText(),/约 20:25/);
  assert.match(await cards.filter({hasText:'E103'}).innerText(),/时间待定/);
  for(const width of [320,375,390,414,430,500,550,600,601,768,1024,1440]){
    await page.setViewportSize({width,height:896});
    const result=await page.evaluate(()=>{
      const panel=document.querySelector('.trackingCalendar');
      const boxes=[...panel.querySelectorAll('.mfCalendar button')].map(el=>el.getBoundingClientRect());
      const overflows=[panel,...panel.querySelectorAll('.mfCalendar,button,.calendarWhen,.calendarWhen>*,.calendarEpisode,.calendarTitle,.downloadTools,.downloadList,.downloadList .mfLine')]
        .filter(el=>el.scrollWidth>el.clientWidth+1).map(el=>el.className||el.tagName);
      const row=panel.querySelector('.downloadList .mfLine');
      const tabs=[...document.querySelectorAll('.trackingTools .seasonTabs button')];
      return {overflows,columns:boxes.filter(b=>b.top===boxes[0].top).length,
        filtersFit:tabs.length===5&&tabs.every(b=>b.offsetTop===tabs[0].offsetTop&&b.scrollWidth<=b.clientWidth+1),
        stacked:row.lastElementChild.getBoundingClientRect().top>=row.firstElementChild.getBoundingClientRect().bottom};
    });
    assert.deepEqual(result.overflows,[],'calendar overflow at '+width);
    if(width<=500){
      assert.equal(result.columns,1);
      assert.ok(result.filtersFit,'filters at '+width);
    }
    if(width>=768)assert.ok(result.columns>=2);
    if(width<=600)assert.ok(result.stacked);
  }
  await page.setViewportSize({width:414,height:896});
  await cards.filter({hasText:'E103'}).click();
  assert.equal(await page.getByLabel('搜索追番').inputValue(),'星旅');
  await page.getByLabel('筛选下载').fill('星旅');
  assert.equal(await page.locator('.downloadList .mfLine').count(),1);
});

test('console aligns actions, checkboxes and form controls across breakpoints', {
  skip: !playwright && 'Install Playwright to run the layout checks'
}, async t => {
  const {chromium} = require(playwright);
  const browser = await chromium.launch({channel:process.env.MEDIAFLOW_TEST_BROWSER || 'chrome'});
  t.after(() => browser.close());
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));

  const file = 'D:\\Anime\\[字幕组] 示例作品 S01E02 [BDrip][1080p][HEVC][简繁日双语字幕].mkv';
  const items = [
    {path:file, size:12345, kind:'dismissed', reason:'已删除的待确认任务', restore_id:'1'},
    {path:'D:\\Anime\\E03.mkv', size:1234, kind:'undone', reason:'已回滚', restore_id:'2'}
  ];
  page.on('console',m=>{if(m.type()==='error'&&/TypeError|ReferenceError|SyntaxError/.test(m.text()))errors.push(m.text())});
  const data = {
    '/api/dashboard':{stats:{review:120,today:218,bytes:1023.97*1024**4},tray_status:{state:'ready'}, unread:35, destination:'D:\\Media', progress:{}},
    '/api/sources':{mode:'webui_auto',layout:'categorized',paths:['D:/Anime',file],targets:{Serial:'D:/AnimeLibrary'},categories:['anime'],mappings:[{remote:'/remote',local:'D:/Anime'}]},
    '/api/seasons':{items:[
      {id:12,poster_id:31,season:1,title:'星旅',provider:'tmdb',broadcast:'连载中',collected:8,expected:12,missing:[2,3],duplicates:[],folders:{Serial:8},episodes:[],reason:'等待补齐'},
      {id:13,poster_id:32,season:2,title:'很长的标题'.repeat(10),provider:'bangumi',broadcast:'已完结',collected:12,expected:12,missing:[],duplicates:[],folders:{BDrip:12},episodes:[],reason:'正片已收齐'}
    ]},
    '/api/emby/check':{locations:[{category:'Serial',path:'D:/Media/Anime/Serial',root:'D:/Media',problem:'目录暂不可读'}]},
    '/api/exclusions':{items},
    '/api/health':{report:{art_count:1,artwork:[
      {record_id:3,path:file+'.poster.jpg',current:{width:500,height:750},target_width:1000}
    ],items:[
      {kind:'文件缺失',path:file,record_id:1,video:true},
      {kind:'文件缺失',path:'D:\\Media\\poster.jpg',record_id:1},
      {kind:'文件缺失',path:'D:\\Media\\e03.zh.srt',record_id:2},
      {kind:'文件缺失',path:'D:\\Media\\held.mkv'},
      {kind:'文件改动',path:'D:\\Media\\e04.mkv',record_id:4}
    ],counts:{文件缺失:4,文件改动:1},issues:5,managed:10,scanned:6}},
    '/api/scan/jobs':{done:true, plan:{items, count:0}},
    '/api/records':{items:[{id:1, source_path:file, file_size:12345, title:'示例作品', metadata_id:4, provider:'tmdb',
      status:'MANUAL_REVIEW', updated_at:'2026-01-01T00:00:00Z'}], total:1},
    '/api/settings':{source_paths:['D:\\Anime'], qb_mode:'webui_auto', qb_mappings:[{remote:'/tv',local:'D:\\Anime'}],
      proxy:'http://localhost:7890',tmdb_api_key:'fixture',provider_proxies:{bangumi:'direct',anilist:'socks5://localhost:1080'}},
    '/api/admin/status':{desktop:true,mode:'Windows 桌面',version:'1.8.5',sessions:[]},
    '/api/rules/test':{rule:{action:'review',name:'示例命中'}},
    '/api/lan':{local:true,enabled:true,data_allowed:true,client_ip:'127.0.0.1'},
    '/api/data/status':{revision:'abcd1234',counts:{},migration:{counts:{}},cache:{bytes:0,limit:256}},
    '/api/backups':{items:[{id:'example.mfb',size:2048}]}
  };
  let schedule=[];
  const paddedPoster=await page.evaluate(()=>{
    const canvas=document.createElement('canvas');
    canvas.width=500;
    canvas.height=750;
    const ctx=canvas.getContext('2d');
    ctx.fillRect(0,0,500,750);
    ctx.fillStyle='#d1f8eb';
    ctx.fillRect(0,21,500,708);
    return canvas.toDataURL('image/jpeg',0.92).split(',')[1];
  });
  const checkLegacyPoster=async selector=>{
    await page.waitForFunction(s=>Number(document.querySelector(s)?.style.scale)>1,selector);
    const result=await page.locator(selector).first().evaluate(img=>[
      getComputedStyle(img).objectFit,getComputedStyle(img.parentElement).overflow,Number(img.style.scale)
    ]);
    assert.deepEqual(result.slice(0,2),['cover','hidden']);
    assert.ok(result[2]>=1.05&&result[2]<1.08,'hide only the padded rows');
  };
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    const name = url.pathname.slice(1) || 'index.html';
    if(url.pathname==='/api/seasons'&&url.searchParams.has('calendar'))return route.fulfill({json:{items:schedule}});
    if (url.pathname==='/api/records/31/poster'){
      return route.fulfill({contentType:'image/jpeg',body:Buffer.from(paddedPoster,'base64')});
    }
    if (url.pathname==='/api/records/32/poster')return route.fulfill({status:404});
    if (url.pathname==='/api/metadata/diagnose') {
      const {provider,direct,proxy,provider_proxies}=route.request().postDataJSON();
      if(!direct&&provider==='anilist')assert.equal(provider_proxies.anilist,'socks5://localhost:1080');
      if(!direct&&provider==='bangumi')assert.equal(provider_proxies.bangumi,'direct');
      if(direct)assert.equal(proxy,'');
      return route.fulfill({json:{provider,route:direct?'direct':'default',api:{state:'ok',ms:122},
        artwork:direct?{state:'ok',ms:56}:{state:'failed',ms:8000,message:'TLS 握手超时，请检查网络或代理'}}});
    }
    if (url.pathname==='/api/library/jobs'&&route.request().method()==='POST'){
      assert.deepEqual(route.request().postDataJSON(),{action:'upgrade_art',ids:[3],version:'b'.repeat(64),confirm:true});
      return route.fulfill({json:{id:'art-1',action:'upgrade_art',running:false}});
    }
    if (url.pathname==='/api/library/plan') {
      const {action,ids}=route.request().postDataJSON();
      if(action==='upgrade_art'){
        assert.deepEqual(ids,[3]);
        return route.fulfill({json:{version:'b'.repeat(64),file_count:1,
          items:[{record:{...data['/api/records'].items[0],id:3},paths:[file+'.poster.jpg'],
            images:[{path:file+'.poster.jpg',before:{width:500,height:750},after:{width:1800,height:2700},size:1024}]}]}});
      }
      assert.deepEqual(ids, action==='clear'?[1]:[1,2]);
      return route.fulfill({json:{version:'a'.repeat(64),file_count:action==='clear'?0:3,
        items:ids.map(id=>({record:{...data['/api/records'].items[0],id,target_path:file},
          paths:action==='clear'?[]:[file],missing_video:id===1}))}});
    }
    if (Object.hasOwn(data, url.pathname)) return route.fulfill({json:data[url.pathname]});
    return serveAsset(route,name);
  });

  async function check(width, pairs) {
    await page.setViewportSize({width, height:800});
    const positions = await page.evaluate(pairs => {
      function pos(selector) {
        const el = document.querySelector(selector);
        const r = el.getBoundingClientRect();
        if (!r.width || !r.height) throw new Error('Missing control: '+selector);
        return {left:r.left, right:r.right, top:r.top, height:r.height, center:r.top+r.height/2};
      }
      const overflow = [...document.querySelectorAll('html,aside,nav,nav a,.panel,.stat,.scanTools,.tablewrap,.reviewTools,.reviewActions')]
        .filter(el => el.scrollWidth > el.clientWidth+1).map(el => el.className || el.tagName);
      return {overflow, offsets:pairs.map(([a,b,axis]) => pos(a)[axis]-pos(b)[axis])};
    }, pairs);
    assert.deepEqual(positions.overflow, [], 'Horizontal overflow at '+width);
    positions.offsets.forEach((offset,i) => assert.ok(Math.abs(offset)<=1, width+'px '+pairs[i]+' offset '+offset));
  }

  const widths = [320,390,768,1024,1440];
  await page.goto('http://localhost/');
  await page.locator('.queueStrip').waitFor();
  assert.equal(await page.locator('nav a').count(),7);
  assert.deepEqual(await page.locator('.stat').evaluateAll(links=>links.map(a=>a.hash)),['#history','#review','#history']);
  await page.locator('.studio').evaluate(async el=>{
    const background=getComputedStyle(el,'::before').backgroundImage;
    const img=new Image();
    img.src=JSON.parse(background.slice(4,-1));
    await img.decode();
  });
  for(const width of [...widths,500,501,660,661,961,1920]){
    await check(width,[]);
    assert.equal(await page.getByRole('link',{name:/整理任务/}).count(),1);
  }
  // Test fixed viewport heights, not a screenshot stretched to fit the page.
  async function checkDashboardHeight(width,height){
    await page.setViewportSize({width,height});
    const fits=await page.evaluate(()=>{
      const doc=document.scrollingElement;
      return doc.scrollHeight===doc.clientHeight &&
        [...document.querySelectorAll('.studio,.transfer,.overviewCard')].every(el=>
          el.scrollHeight<=el.clientHeight+1 && el.getBoundingClientRect().bottom<=doc.clientHeight);
    });
    assert.ok(fits,'Dashboard overflow at '+width+'x'+height);
  }
  await page.locator('.idle').waitFor();
  for(const [w,h] of [[1918,944],[1920,900],[1536,768],[1366,720],[1280,680]])await checkDashboardHeight(w,h);
  await page.getByRole('button',{name:/放送日历/}).click();
  await page.getByText('暂无在追番剧').waitFor();
  const at=await page.evaluate(()=>Math.floor(Date.now()/1000));
  const show={provider:'tmdb',id:12,season:1,title:'星旅',poster_id:31,slots:[{episode:9,date:'2027-03-15',at,source:'AniList',predicted:at+7200,samples:4,group:'Aster'}]};
  data['/api/seasons'].calendar=[show];
  schedule=[show,...[21,22,23].map(id=>({...show,id,title:'长标题'.repeat(20)})),{...show,id:24,slots:[]}];
  await page.reload();
  await page.locator('.airCards').waitFor();
  await checkLegacyPoster('.airPoster img');
  assert.equal(await page.locator('.airDays button').count(),8);
  for(const width of [...widths,961,1121,1451])await check(width,[]);
  for(const [w,h] of [[1918,944],[1366,720],[1280,680]])await checkDashboardHeight(w,h);
  await page.getByRole('button',{name:'下一组放送'}).click();
  assert.equal(await page.locator('.airCards button').count(),1);
  await page.locator('.airDays button').last().click();
  await page.getByText('日期待定',{exact:false}).waitFor();
  await page.locator('.airDays button').nth(1).click();
  await page.getByText(/没有在追番剧放送/).waitFor();
  await page.locator('.airDays button').first().click();
  await page.locator('.airCards button',{hasText:'星旅'}).click();
  await page.getByRole('dialog',{name:'星旅 追番详情'}).waitFor();
  await page.getByText('分集排期与下载状态 · 北京时间').click();
  await page.getByText(/Aster · 近 4 集/).waitFor();
  await page.keyboard.press('Escape');
  await page.getByLabel('搜索追番').fill('');
  await page.click('nav a[href="#dashboard"]');
  const task={Target:file,Status:'TRANSFERRING',Percent:50,Phase:'正在传输',MBps:12,Total:10000,Bytes:5000,Elapsed:1e9,Remaining:1e9};
  data['/api/dashboard'].progress={1:task,2:task};
  await page.reload();
  await page.locator('.running').nth(1).waitFor();
  await checkDashboardHeight(1918,944);
  await checkDashboardHeight(1366,720);
  await checkDashboardHeight(1280,680);
  await page.setViewportSize({width:1280,height:480});
  await page.evaluate(()=>window.scrollTo(0,document.scrollingElement.scrollHeight));
  assert.ok(await page.evaluate(()=>scrollY>0 && document.querySelector('.overviewGrid').getBoundingClientRect().bottom<=innerHeight+1));
  data['/api/dashboard'].progress={};
  await page.setViewportSize({width:1440,height:800});
  await page.locator('.stat.gold').press('Enter');
  await page.waitForURL('**/#review');
  await page.click('nav a[href="#dashboard"]');
  await page.locator('.queueStrip a').last().click();
  await page.locator('.filters .picked',{hasText:'失败'}).waitFor();
  await page.click('nav a[href="#sources"]');
  await page.waitForSelector('.targetSummary');
  assert.equal(await page.locator('.sourceTargets .sourceItem').count(),6);
  for(const width of widths)await check(width,[]);
  await page.click('nav a[href="#queue"]');
  await page.click('.pageTabs a[href="#exclusions"]');
  await page.waitForSelector('.exclusionRow');
  for (const width of widths) await check(width, [
    ['.scanTools input','.scanTools select','height'],
    ['.scanSelection input','.exclusionRow input','left'],
    ['.exclusionRow .stateChip','.exclusionRow button','center'],
    ['.exclusionRow .link','.exclusionRow + .exclusionRow .link','right']
  ]);
  await page.getByRole('button',{name:'查看自动过滤项'}).click();
  await page.waitForSelector('.previewItem');
  for (const width of widths) await check(width, [
    ['.dialog .scanSelection input','.previewItem input','left'],
    ['.dialog .scanTools input','.dialog .scanTools select','top']
  ]);
  await page.keyboard.press('Escape');
  await page.click('a[href="#review"]');
  await page.waitForSelector('.reviewActions .removeTask');
  for (const width of widths) {
    const pairs = [
      ['.reviewTools button','.reviewTools .primary','center'],
      ['.reviewTools .primary','td .removeTask','right']
    ];
    if (width>=768) pairs.push(['th.check input','td.check input','left'],
      ['th .reviewActions span','td .reviewActions span','left']);
    await check(width,pairs);
  }
  await page.check('td.check input');
  await page.click('.reviewTools .primary');
  await page.waitForSelector('.dialog .query');
  for (const width of widths) await check(width, [
    ['.dialog .query','.dialog form button','top'],
    ['.dialog .query','.dialog form button','height']
  ]);
  await page.keyboard.press('Escape');
  await page.click('nav a[href="#seasons"]');
  await page.locator('.wallTile').first().waitFor();
  await checkLegacyPoster('.wallArt img');
  for(const [height,top,bottom] of [[708,0,0],[750,0,0],[750,20,0],[750,150,150]]){
    const scale=await page.locator('.wallArt img').first().evaluate(async(img,{height,top,bottom})=>{
      const canvas=document.createElement('canvas');
      canvas.width=500;
      canvas.height=height;
      const ctx=canvas.getContext('2d');
      ctx.fillRect(0,0,500,height);
      ctx.fillStyle='#eee';
      ctx.fillRect(0,top,500,height-top-bottom);
      await new Promise((resolve,reject)=>{
        img.addEventListener('load',resolve,{once:true});
        img.addEventListener('error',reject,{once:true});
        img.src=canvas.toDataURL('image/jpeg');
      });
      return img.style.scale;
    },{height,top,bottom});
    assert.equal(scale,'','keep non-legacy posters at their natural cover scale');
  }
  await page.waitForFunction(()=>document.querySelectorAll('.wallArt img')[1]?.hidden);
  for(const width of widths)await check(width,[['.wallTile:first-child','.wallTile:nth-child(2)','top']]);
  await page.locator('.wallTile').first().click();
  await page.locator('dialog[open]').getByText('复查本季').waitFor();
  for(const width of widths)await check(width,[]);
  await page.keyboard.press('Escape');
  await page.locator('.wallModes button').last().click();
  await page.locator('.seasonGrid .seasonCard').first().waitFor();
  await page.reload();
  await page.locator('.seasonGrid .seasonCard').first().waitFor();
  await page.locator('.wallModes button').first().click();
  await page.getByRole('button',{name:/有缺集/}).click();
  assert.equal(await page.locator('.wallTile').count(),1);
  await page.click('nav a[href="#settings"]');
  await page.getByRole('button',{name:'Emby',exact:true}).click();
  await page.getByRole('button',{name:'检查连接与路径'}).click();
  await page.getByText('目录暂不可读').waitFor();
  await page.getByLabel('Emby 服务地址').fill('http://localhost:8096');
  await page.getByText('目录暂不可读').waitFor({state:'hidden'});
  await page.getByRole('button',{name:'目录与扫描',exact:true}).click();
  await page.click('nav a[href="#seasons"]');
  await page.click('a[href="#health"]');
  await page.waitForSelector('.repairRow');
  assert.equal(await page.locator('.repairRow').count(),2);
  assert.equal(await page.locator('.repairRow .removeTask').count(),1);
  assert.equal(await page.locator('.repairRow').first().locator('.path').count(),2);
  for (const width of widths) await check(width, [
    ['.repairRow input','.repairRow + .repairRow input','left']
  ]);
  await page.getByRole('button',{name:'预览图片升级'}).click();
  await page.getByText('1800 × 2700').waitFor();
  for(const width of widths)await check(width,[]);
  await page.getByRole('button',{name:'确认升级图片'}).click();
  await page.locator('#libraryTitle').waitFor({state:'hidden'});
  await page.getByRole('button',{name:/一键修复全部/}).click();
  await page.waitForSelector('#libraryTitle');
  assert.match(await page.innerText('#libraryTitle'),/修复缺失文件\s*2 条记录/);
  for (const width of widths) await check(width,[]);
  await page.keyboard.press('Escape');
  await page.getByRole('button',{name:'全选缺失项'}).click();
  await page.getByRole('button',{name:/清除失效记录 \(1\)/}).click();
  await page.waitForSelector('#libraryTitle');
  assert.match(await page.innerText('#libraryTitle'),/清除失效记录\s*1 条记录/);
  await page.keyboard.press('Escape');
  await page.click('nav a[href="#settings"]');
  await page.locator('.modeSwitch').waitFor();
  assert.equal(await page.locator('.settingTabs button').count(),4);
  const draft=page.getByLabel(/下载源目录/).first();
  await draft.fill('D:/NewDownloads');
  await page.locator('.brand img').evaluate(img=>img.decode());
  assert.equal(await page.locator('.brand img').getAttribute('src'),await page.locator('link[rel="icon"]').getAttribute('href'));
  assert.equal(await page.locator('.themeChoices,.appearanceOpen').count(),0);
  for (const width of widths)await check(width,[]);
  const advanced=page.getByRole('button',{name:'高级设置',exact:true});
  await advanced.click();
  assert.equal(await page.locator('.settingTabs button').count(),8);
  await page.getByLabel(/目标磁盘预留空间/).fill('9');
  await page.getByRole('button',{name:'基础设置',exact:true}).click();
  assert.equal(await draft.inputValue(),'D:/NewDownloads');
  await advanced.click();
  assert.equal(await page.getByLabel(/目标磁盘预留空间/).inputValue(),'9');
  await page.getByRole('button',{name:'元数据与解析',exact:true}).click();
  const quality=page.getByLabel(/元数据图片质量/);
  assert.equal(await quality.inputValue(),'original');
  assert.equal(await page.getByLabel(/补充徽标、季度海报和分集剧照/).inputValue(),'true');
  await quality.selectOption('hd');
  assert.equal(await quality.inputValue(),'hd');
  for(const width of widths)await check(width,[]);
  await page.getByRole('button',{name:'qBittorrent', exact:true}).click();
  await page.waitForSelector('.mapRow');
  for (const width of widths) await check(width, [
    ['.mapRow input','.mapRow button','height'],
    ['.mapRow input','.mapRow button',width>=768?'top':'left']
  ]);
  await page.getByRole('button',{name:'分类与规则',exact:true}).click();
  await page.getByRole('button',{name:/添加规则/}).click();
  await page.getByLabel('文件名正则',{exact:true}).fill('OVA');
  await page.getByLabel('示例文件名').fill('OVA.mkv');
  await page.getByRole('button',{name:/试算，不入队/}).click();
  await page.getByText('示例命中 · 人工确认').waitFor();
  for(const width of widths)await check(width,[]);
  await page.getByRole('button',{name:'部署维护',exact:true}).click();
  await page.getByRole('button',{name:'导出脱敏诊断'}).waitFor();
  await page.getByText('托盘状态 · 已注册').waitFor();
  assert.equal(await page.getByText(/白发人物与文件夹图标/).count(),1);
  await page.getByLabel(/Windows 托盘图标/).selectOption('true');
  assert.equal(await page.getByText('已更改开关，请保存设置。').count(),0);
  for(const width of widths)await check(width,[]);
  await page.getByRole('button',{name:'刮削网络',exact:true}).click();
  await page.waitForSelector('.networkControls');
  assert.equal(await page.locator('.networkRow').count(),3);
  assert.equal(await page.getByLabel('Bangumi 连接方式').inputValue(),'direct');
  assert.equal(await page.getByLabel('AniList 连接方式').inputValue(),'custom');
  assert.equal(await page.getByLabel('AniList 独立代理地址').getAttribute('type'),'password');
  await page.getByRole('button',{name:'诊断全部'}).click();
  await page.locator('.probeLine .errorText').nth(2).waitFor();
  await page.getByRole('button',{name:'对比直连'}).first().click();
  await page.getByText('海报 · 正常 56 ms').waitFor();
  for (const width of widths) await check(width,[
    ['.networkRow select','.networkRow + .networkRow select','left'],
    ['.networkRow select','.networkRow + .networkRow select','height'],
    ['.networkRow .networkActions button','.networkRow .networkActions button + button','center']
  ]);
  await page.getByLabel('AniList 连接方式').selectOption('direct');
  assert.equal(await page.locator('.probeLine').count(),3);
  await page.getByLabel('默认代理',{exact:false}).first().fill('');
  assert.equal(await page.locator('.probeLine').count(),0);
  await page.click('a[href="#data"]');
  await page.getByRole('link',{name:/数据管理白名单与存储设置/}).click();
  const rules=page.getByLabel('数据管理白名单',{exact:true});
  await rules.fill('192.168.50.11\n10.0.0.0/24');
  for (const width of widths) await check(width,[
    ['.fields textarea','.fields input','left']
  ]);
  data['/api/lan']={local:false,enabled:true,client_ip:'192.168.50.12',data_allowed:false};
  await page.click('a[href="#data"]');
  await page.getByText('当前设备未获数据管理权限').waitFor();
  await page.getByText('192.168.50.12',{exact:true}).waitFor();
  assert.equal(await page.getByRole('button',{name:'创建备份'}).count(),0);
  data['/api/lan'].data_allowed=true;
  await page.getByRole('button',{name:'刷新',exact:true}).click();
  await page.getByRole('button',{name:'查看备份'}).click();
  await page.locator('.backupRow').waitFor();
  assert.equal(await page.getByRole('button',{name:'恢复',exact:true}).count(),0);
  assert.equal(await page.getByText('下载目录重绑',{exact:true}).count(),0);
  for (const width of widths) await check(width,[]);
  await page.getByRole('link',{name:/修改存储设置/}).click();
  await page.getByText(/已获数据管理权限，可调整/).waitFor();
  assert.equal(await rules.count(),0);
  assert.deepEqual(errors,[]);
});

test('login, long titles, record actions and modal focus work on narrow screens', {
  skip: !playwright && 'Install Playwright to run the layout checks'
}, async t => {
  const {chromium}=require(playwright);
  const browser=await chromium.launch({channel:process.env.MEDIAFLOW_TEST_BROWSER || 'chrome'});
  t.after(()=>browser.close());
  const page=await browser.newPage({viewport:{width:320,height:568}});
  page.setDefaultTimeout(5000);
  const errors=[];
  page.on('pageerror',e=>errors.push(e.message));
  const title='LongAnimeTitle'.repeat(9), file='D:\\Anime\\'+title+' S01E102.mkv';
  const row={id:1,source_path:file,title,metadata_id:32,media_type:'tv',provider:'tmdb',
    updated_at:'2027-01-01T12:00:00Z',file_size:4096};
  const data={
    '/api/dashboard':{stats:{review:123},progress:{},unread:321,emby:true},
    '/api/seasons':{items:[]},
    '/api/metadata/search':[{id:32,title,original:title,overview:title,provider:'tmdb',date:'2027'}],
    '/api/editions':{items:[{...row,season:1,episode:102,versions:[{id:1,file,target:file,size:4096}]}]},
    '/api/notifications':{items:[{id:1,kind:'等待人工确认',level:'warning',message:file,at:row.updated_at}]},
    '/api/lan':{local:true,data_allowed:true},
    '/api/data/status':{ids:['first','second'],roots:['D:/Anime','D:/'+title],revision:'test',counts:{},cache:{},migration:{counts:{}}}
  };
  await page.route('**/*',route=>{
    const {pathname,searchParams}=new URL(route.request().url());
    if(pathname==='/api/login')return route.fulfill({status:401,json:{error:'用户名或密码错误'}});
    if(pathname==='/api/records'){
      const state={history:{status:'COMPLETED',can_undo:true,target_path:file},
        queue:{status:'FAILED',error_msg:file},review:{status:'MANUAL_REVIEW'}}[searchParams.get('view')];
      return route.fulfill({json:{items:[{...row,...state}],total:1,hints:{1:{type:'tv',season:1,episode:102}}}});
    }
    if(Object.hasOwn(data,pathname))return route.fulfill({json:data[pathname]});
    return serveAsset(route,pathname.slice(1)||'index.html');
  });
  async function fits(extra){
    await page.locator(extra).first().waitFor();
    for(const [width,height] of [[320,568],[414,896],[820,390],[1024,768],[1440,900]]){
      await page.setViewportSize({width,height});
      const issues=await page.evaluate(extra=>{
        const selectors='html,body,main,nav,.panel,.tablewrap,.matches,.matches button,.episodeMap,.eventRow,'+extra;
        return [...document.querySelectorAll(selectors)].filter(el=>{
          const r=el.getBoundingClientRect();
          return el.clientWidth&&(el.scrollWidth>el.clientWidth+1||r.left< -1||r.right>innerWidth+1||
            (el.matches('.dialog')&&(r.top<0||r.bottom>innerHeight))||
            (el.matches('.episodeCode,.eventRow strong')&&r.height>parseFloat(getComputedStyle(el).lineHeight)+1));
        }).map(el=>el.className||el.tagName);
      },extra);
      assert.deepEqual(issues,[],extra+' at '+width);
    }
  }
  await page.goto('http://localhost/login.html');
  await page.fill('#password','sample');
  await page.click('#show');
  assert.equal(await page.getAttribute('#password','type'),'text');
  await page.click('#submit');
  await page.getByText('用户名或密码错误').waitFor();
  await fits('#submit');
  await page.goto('http://localhost/#queue');
  await fits('td.fileCol');
  await page.click('nav a[href="#history"]');
  await fits('.historyUndo');
  await page.getByRole('button',{name:'回滚',exact:true}).click();
  await fits('.dialog');
  await page.keyboard.press('Escape');
  await page.click('nav a[href="#queue"]');
  await page.click('.pageTabs a[href="#review"]');
  await page.check('td.check input');
  await page.click('.reviewTools .primary');
  await page.getByRole('dialog',{name:/匹配元数据/}).waitFor();
  assert.ok(await page.evaluate(()=>document.activeElement.matches('.dialog')&&document.querySelector('main').inert));
  await page.keyboard.press('Tab');
  assert.ok(await page.evaluate(()=>!!document.activeElement.closest('.dialog')));
  await page.fill('.dialog .query','星旅');
  await page.click('.dialog form button');
  await fits('.matches button>span');
  await page.click('.matches button');
  await page.getByRole('button',{name:'逐集校对'}).click();
  await fits('.mappingFields');
  await page.keyboard.press('Escape');
  await page.waitForSelector('.reviewTools .primary:focus');
  await page.click('nav a[href="#seasons"]');
  await page.click('a[href="#editions"]');
  await fits('.episodeCode');
  await page.click('nav a[href="#notifications"]');
  await fits('.eventRow strong');
  await page.goto('http://localhost/#data');
  await page.selectOption('.vault .mapRow select','second');
  assert.ok((await page.innerText('#selectedRoot')).includes('D:/'+title));
  await fits('#selectedRoot');
  assert.deepEqual(errors,[]);
});

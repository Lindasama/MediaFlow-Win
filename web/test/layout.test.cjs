'use strict';
// Optional browser regression test. Playwright is only needed on the test machine.
const test = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');

let playwright;
try {
  playwright = require.resolve('playwright');
} catch (err) {
  if (err.code !== 'MODULE_NOT_FOUND') throw err;
}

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
  const data = {
    '/api/dashboard':{stats:{review:120}, unread:35, destination:'D:\\Media', progress:{}},
    '/api/exclusions':{items},
    '/api/health':{report:{items:[
      {kind:'文件缺失',path:file,record_id:1,video:true},
      {kind:'文件缺失',path:'D:\\Media\\poster.jpg',record_id:1},
      {kind:'文件缺失',path:'D:\\Media\\e03.zh.srt',record_id:2},
      {kind:'文件缺失',path:'D:\\Media\\held.mkv'},
      {kind:'文件改动',path:'D:\\Media\\e04.mkv',record_id:4}
    ],counts:{文件缺失:4,文件改动:1},issues:5,managed:10,scanned:6}},
    '/api/scan/jobs':{done:true, plan:{items, count:0}},
    '/api/records':{items:[{id:1, source_path:file, title:'示例作品', metadata_id:4, provider:'tmdb',
      status:'MANUAL_REVIEW', updated_at:'2026-01-01T00:00:00Z'}], total:1},
    '/api/settings':{source_paths:['D:\\Anime'], qb_mode:'webui_auto', qb_mappings:[{remote:'/tv',local:'D:\\Anime'}]},
    '/api/lan':{local:true}
  };
  await page.route('**/*', route => {
    const url = new URL(route.request().url());
    const name = url.pathname.slice(1) || 'index.html';
    if (url.pathname==='/api/library/plan') {
      const {action,ids}=route.request().postDataJSON();
      assert.deepEqual(ids, action==='clear'?[1]:[1,2]);
      return route.fulfill({json:{version:'a'.repeat(64),file_count:action==='clear'?0:3,
        items:ids.map(id=>({record:{...data['/api/records'].items[0],id,target_path:file},
          paths:action==='clear'?[]:[file],missing_video:id===1}))}});
    }
    if (Object.hasOwn(data, url.pathname)) return route.fulfill({json:data[url.pathname]});
    if (!['index.html','vue.js','app.js','tailwind.css','style.css'].includes(name)) return route.abort();
    return route.fulfill({path:path.join(__dirname,'..',name)});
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
      const overflow = [...document.querySelectorAll('html,aside,nav,.panel,.scanTools,.tablewrap,.reviewTools,.reviewActions')]
        .filter(el => el.scrollWidth > el.clientWidth+1).map(el => el.className || el.tagName);
      return {overflow, offsets:pairs.map(([a,b,axis]) => pos(a)[axis]-pos(b)[axis])};
    }, pairs);
    assert.deepEqual(positions.overflow, [], 'Horizontal overflow at '+width);
    positions.offsets.forEach((offset,i) => assert.ok(Math.abs(offset)<=1, width+'px '+pairs[i]+' offset '+offset));
  }

  const widths = [320,390,768,1024,1440];
  await page.goto('http://localhost/#exclusions');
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
  await page.click('a[href="#health"]');
  await page.waitForSelector('.repairRow');
  assert.equal(await page.locator('.repairRow').count(),2);
  assert.equal(await page.locator('.repairRow .removeTask').count(),1);
  assert.equal(await page.locator('.repairRow').first().locator('.path').count(),2);
  for (const width of widths) await check(width, [
    ['.repairRow input','.repairRow + .repairRow input','left']
  ]);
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
  await page.click('a[href="#settings"]');
  await page.getByRole('button',{name:'qBittorrent', exact:true}).click();
  await page.waitForSelector('.mapRow');
  for (const width of widths) await check(width, [
    ['.mapRow input','.mapRow button','height'],
    ['.mapRow input','.mapRow button',width>=768?'top':'left']
  ]);
  assert.deepEqual(errors,[]);
});

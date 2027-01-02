'use strict';
const fs=require('node:fs');
const path=require('node:path');
const root=path.join(__dirname,'..');
const load=name=>fs.readFileSync(path.join(root,name),'utf8');
function assemble(name) {
 return load(name).replace(/<!--\{template "([\w-]+\.html)" \.\}-->/g,(_,page)=>assemble('pages/'+page));
}
const index=assemble('index.html');
const scripts=[...index.matchAll(/<script defer src="\/([^"]+)"/g)].map(m=>m[1]);
const styles=[...index.matchAll(/<link rel="stylesheet" href="\/([^"]+)"/g)].map(m=>m[1]);
const bundle=scripts.filter(x=>x!=='vue.js').map(load).join('\n');
function asset(name){
 if(name==='index.html')return index;
 if(name==='app.js')return bundle;
 return load(name);
}
function serveAsset(route,name){
 if(name==='index.html')return route.fulfill({contentType:'text/html; charset=utf-8',body:index});
 if(name==='login-background')return route.fulfill({path:path.join(root,'themes/studio-cel.png')});
 if(name==='favicon.png')return route.fulfill({path:path.join(root,'../internal/deploy/mediaflow.png')});
 if(![...scripts,...styles,'themes/archive-night.png','login.html','login.css','login.js'].includes(name))return route.abort();
 return route.fulfill({path:path.join(root,name)});
}
module.exports={asset,serveAsset,scripts};

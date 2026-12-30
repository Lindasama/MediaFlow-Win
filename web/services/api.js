'use strict';
async function api(path,method='GET',body,signal){
 const options={method,cache:'no-store',headers:{'X-MediaFlow':'console','Content-Type':'application/json'},body:body?JSON.stringify(body):undefined};
 if(signal)options.signal=signal;
 if(!signal&&method==='GET'&&typeof AbortSignal!=='undefined'&&AbortSignal.timeout)options.signal=AbortSignal.timeout(30000);
 let res;
 try{res=await fetch('/api/'+path,options)}
 catch{throw Object.assign(Error('无法连接 MediaFlow 服务'),{network:true})}
 if(res.status===401){location.replace('/login.html'+location.hash);throw Error('请重新登录')}
 let result;
 try{result=await res.json()}catch{
  if(options.signal?.aborted)throw Object.assign(Error('查询进度超时，请检查服务连接'),{network:true});
  throw Error('服务响应格式异常（HTTP '+res.status+'）')
 }
 if(!res.ok)throw Error(result?.error||'请求失败（HTTP '+res.status+'）');
 return result;
}

const field=id=>document.getElementById(id);
field('host').textContent=location.host;
const secret=field('password');
field('show').onclick=()=>{
 const visible=secret.type==='password';
 secret.type=visible?'text':'password';
 field('show').textContent=visible?'隐藏':'显示';
 field('show').setAttribute('aria-label',field('show').textContent+'密码');
};
document.querySelector('form').onsubmit=async e=>{
 e.preventDefault();
 if(field('submit').disabled)return;
 field('submit').disabled=true;
 field('error').textContent='';
 try{
  const res=await fetch('/api/login',{method:'POST',headers:{'Content-Type':'application/json','X-MediaFlow':'console'},body:JSON.stringify({username:field('user').value.trim(),password:secret.value})});
  if(res.ok||res.status===409){location.replace('/'+location.hash);return}
  field('error').textContent=(await res.json()).error||'登录失败';
  secret.select()
 }catch{field('error').textContent='无法连接服务，请稍后重试'}
 finally{field('submit').disabled=false}
};

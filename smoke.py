import os
import urllib.request as u, urllib.error as er, json, hashlib, secrets, subprocess, time, shutil, tempfile, pathlib
from pathlib import Path
with tempfile.TemporaryDirectory(dir='.') as wd:
 root=Path(wd)
 shutil.copytree('testdata/site',root/'site')
 (root/'tools').symlink_to(Path('tools').resolve())
 (root/'data').mkdir()
 with subprocess.Popen([Path('wish').resolve()],cwd=wd,env=dict(os.environ,WISH_SMOKE="1")) as proc:
  try:
   op=u.build_opener(u.HTTPCookieProcessor())
   token=''
   def req(route,data={},code=200):
    rev=hashlib.sha256(data.get('Text','').encode()).hexdigest()
    h={'Origin':'http://127.0.0.1:55531','Host':'127.0.0.1:55531','Content-Type':'application/json','X-CSRF':token,'X-Revision':rev}
    try:r=op.open(u.Request('http://127.0.0.1:55532/api/'+route,json.dumps(data).encode(),h),timeout=30)
    except er.HTTPError as ex:r=ex
    result=json.load(r)
    assert r.code==code,(route,r.code,str(result)[:250])
    return result
   for i in range(100):
    if proc.poll()!=None:raise Exception('start failed')
    try:
     if req('status')['setup']:break
     raise Exception('test requires isolated empty db')
    except er.URLError:time.sleep(.15)
   req('list',code=401)
   token=req('login',{'Password':secrets.token_hex(16)})['token']
   ps=req('list')
   assert len(ps)==5 and all(p['URL'] for p in ps),ps
   for p in ps:
    assert p['Title'] in req('preview',p)
    assert req('save',p)['Text']==p['Text']
   print('5 previews / 2 formats OK')
   p=req('new')
   assert p['URL']=='/p/6/',p
   assert req('new')['URL']=='/p/7/'
   req('save',p)
   assert not (root/'public').exists()
   req('publish',p)
   out=root/'public/p/6/index.html'
   saved=out.read_bytes()
   assert p['Title'].encode() in saved
   req('save',p,409)
   (root/'site/hugo.toml').write_text('foo = [')
   req('publish',ps[0],422)
   assert out.read_bytes()==saved
   print('auth / reservations / save / publish / stale write / failure rollback OK')
  finally:
   proc.terminate()
   proc.wait()

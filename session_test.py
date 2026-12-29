import os, json, secrets, sqlite3, tempfile, time, subprocess, shutil
from pathlib import Path
import urllib.request as u
from urllib.error import HTTPError, URLError
from http.cookies import SimpleCookie

with tempfile.TemporaryDirectory(dir='.') as folder:
 root=Path(folder)
 (root/'data').mkdir()
 shutil.copytree('testdata/site',root/'site')
 def call(path,session='',csrf='',body=None,status=200):
  h={'Content-Type':'application/json','Host':'127.0.0.1:55531','Origin':'http://127.0.0.1:55531','X-CSRF':csrf,'Cookie':'wish='+session}
  try:r=u.urlopen(u.Request('http://127.0.0.1:55532/api/'+path,json.dumps(body or {}).encode(),h),timeout=10)
  except HTTPError as e:r=e
  assert r.status==status,(path,r.status)
  return json.load(r),SimpleCookie(r.headers.get('Set-Cookie',''))
 def start():
  p=subprocess.Popen([Path('wish').resolve()],cwd=root,env=dict(os.environ,WISH_SMOKE='1'))
  for _ in range(100):
   assert p.poll() is None
   try:call('status');return p
   except URLError:time.sleep(.1)
  p.terminate();raise RuntimeError('no start')
 pw=secrets.token_urlsafe(24)
 def login():
  v,c=call('login',body={'Password':pw})
  assert int(c['wish']['max-age'])==2592000 and c['wish']['httponly']
  return c['wish'].value,v['token']
 proc=start()
 try:
  assert call('status')[0]['setup']
  cookie,csrf=login()
  proc.terminate();proc.wait();proc=start()
  assert call('status',cookie)[0]['token']==csrf
  call('list',cookie,csrf)
  call('list',cookie,'bad',status=401)
  print('30d cookie, restart persistence and CSRF OK')
  _,c=call('logout',cookie,csrf)
  assert c['wish']['max-age']=='0'
  call('list',cookie,csrf,status=401)
  db=sqlite3.connect(root/'data/wish.db')
  cookie,csrf=login()
  with db:db.execute('UPDATE wish_sessions SET expires_at=1')
  call('list',cookie,csrf,status=401)
  cookie,csrf=login()
  assert db.execute('select count(*) from wish_sessions').fetchone()[0]==1
  with db:db.execute('UPDATE admin SET hash=randomblob(32)')
  call('list',cookie,csrf,status=401)
  db.close()
  print('logout, expiry, cleanup and password change revocation OK')
 finally:
  proc.terminate();proc.wait()

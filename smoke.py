import os, stat, re, gzip
import urllib.request as u, urllib.error as er, json, hashlib, secrets, subprocess, time, shutil, tempfile
from pathlib import Path

with tempfile.TemporaryDirectory(dir='.') as wd:
    root = Path(wd).resolve()
    shutil.copytree('testdata/site', root / 'site')
    (root / 'data').mkdir(mode=0o700)
    (root / 'releases').mkdir(mode=0o755)
    hugo_bin = str(Path('tools/hugo').resolve())
    env = dict(
        os.environ,
        WISH_SMOKE='1',
        BASE_DIR=str(root),
        SITE_DIR=str(root / 'site'),
        DATA_DIR=str(root / 'data'),
        PUBLIC_DIR=str(root / 'public'),
        RELEASES_DIR=str(root / 'releases'),
        HUGO_BINARY=hugo_bin,
        ALLOWED_HOSTS='127.0.0.1:55531,panel.example.com',
        TRUST_PROXY='true',
        COOKIE_SECURE='false',
    )
    with subprocess.Popen([Path('wish').resolve()], cwd=wd, env=env) as proc:
        try:
            op = u.build_opener(u.HTTPCookieProcessor())
            token = ''

            def req(route, data={}, code=200, host='127.0.0.1:55531', origin='http://127.0.0.1:55531', xfh=None, xfp=None, rev=None):
                if rev is None:
                    rev = hashlib.sha256(data.get('Text', '').encode()).hexdigest()
                h = {'Origin': origin, 'Host': host, 'Content-Type': 'application/json', 'X-CSRF': token, 'X-Revision': rev}
                if xfh:
                    h['X-Forwarded-Host'] = xfh
                if xfp:
                    h['X-Forwarded-Proto'] = xfp
                try:
                    r = op.open(u.Request('http://127.0.0.1:55532/api/' + route, json.dumps(data).encode(), h), timeout=30)
                except er.HTTPError as ex:
                    r = ex
                result = json.load(r)
                assert r.code == code, (route, r.code, str(result)[:250])
                return result

            for i in range(100):
                if proc.poll() is not None:
                    raise Exception('start failed')
                try:
                    if req('status')['setup']:
                        break
                    raise Exception('test requires isolated empty db')
                except er.URLError:
                    time.sleep(.15)

            req('list', code=401)
            token = req('login', {'Password': secrets.token_hex(16)})['token']
            ps = req('list')
            assert len(ps) == 5 and all(p['URL'] for p in ps), ps
            for p in ps:
                assert p['Title'] in req('preview', p)
                assert req('save', p)['Text'] == p['Text']
            print('5 previews / 2 formats OK')

            p = req('new')
            assert p['URL'] == '/p/6/', p
            assert req('new')['URL'] == '/p/7/'
            req('save', p)
            assert not (root / 'releases/current').exists()
            published = req('publish', p)

            current = root / 'releases/current'
            assert current.is_symlink()
            out = current / 'p/6/index.html'
            saved = out.read_bytes()
            assert p['Title'].encode() in saved
            assert (root / 'public').is_symlink()
            assert stat.S_IMODE(out.stat().st_mode) == 0o644
            assert stat.S_IMODE(current.resolve().stat().st_mode) == 0o755
            assert stat.S_IMODE((root / 'data/wish.db').stat().st_mode) == 0o600

            req('save', p, 409)
            old_target = os.readlink(current)
            orig_toml = (root / 'site/hugo.toml').read_text()
            (root / 'site/hugo.toml').write_text('foo = [')
            req('publish', ps[0], 422)
            assert os.readlink(current) == old_target
            assert out.read_bytes() == saved
            (root / 'site/hugo.toml').write_text(orig_toml)

            # 3 more consecutive publishes (4 total) -> retain latest 3 releases
            cur = published
            for idx in range(3):
                prev_rev = hashlib.sha256(cur['Text'].encode()).hexdigest()
                cur = dict(cur, Text=cur['Text'] + f'\nupdate {idx}\n')
                cur = req('publish', cur, rev=prev_rev)
            releases = sorted(x.name for x in (root / 'releases').iterdir() if x.is_dir() and x.name.startswith('release-'))
            assert len(releases) == 3, releases
            assert os.readlink(current) == releases[-1]
            assert b'update 2' in (current / 'p/6/index.html').read_bytes()
            print('auth / reservations / save / publish / stale write / failure rollback / 3-release retention OK')

            # Global tag add / list / delete end-to-end
            res_add = req('tags/add', {'Tag': 'SmokeTag'})
            assert res_add['tag'] == 'SmokeTag' and 'SmokeTag' in req('tags')
            res_del = req('tags/delete', {'Tag': 'SmokeTag'})
            assert res_del['updated'] == 0 and 'SmokeTag' not in req('tags')

            tagged = dict(cur, Text=cur['Text'].replace('tags = []', 'tags = ["RemoveMe", "KeepMe"]', 1))
            tagged = req('publish', tagged, rev=hashlib.sha256(cur['Text'].encode()).hexdigest())
            assert 'RemoveMe' in req('tags')
            del_used = req('tags/delete', {'Tag': 'RemoveMe'})
            assert del_used['updated'] == 1
            disk_md = (root / 'site/content/blog' / tagged['File']).read_text()
            assert 'RemoveMe' not in disk_md and 'KeepMe' in disk_md
            assert b'RemoveMe' not in (root / 'releases/current/p/6/index.html').read_bytes()
            print('global tag add / list / cascade delete / rebuild OK')

            # Verify hashed assets and all code-split ESM chunks return 200 immutable
            def get_asset(path):
                req_obj = u.Request('http://127.0.0.1:55532' + path, headers={'Accept-Encoding': 'gzip'}, method='GET')
                resp = u.urlopen(req_obj, timeout=10)
                assert resp.status == 200, (path, resp.status)
                raw = resp.read()
                if resp.headers.get('Content-Encoding') == 'gzip':
                    raw = gzip.decompress(raw)
                return raw.decode('utf-8'), resp.headers

            html, _ = get_asset('/')
            css_m = re.search(r'/[0-9a-f]{16}/style\.css', html)
            app_m = re.search(r'/[0-9a-f]{16}/app\.js', html)
            assert css_m and app_m, 'missing hashed asset links in index.html'
            _, css_hdr = get_asset(css_m.group(0))
            assert 'immutable' in css_hdr.get('Cache-Control', ''), css_hdr
            app_prefix = app_m.group(0).rsplit('/', 1)[0]
            app_js, app_hdr = get_asset(app_m.group(0))
            assert 'immutable' in app_hdr.get('Cache-Control', ''), app_hdr
            seen = set()
            queue = list(re.findall(r'\./(chunk-[A-Za-z0-9_-]+\.js)', app_js))
            assert queue, 'expected code-split chunk imports in app.js'
            while queue:
                chunk = queue.pop(0)
                if chunk in seen:
                    continue
                seen.add(chunk)
                chunk_js, ch_hdr = get_asset(f'{app_prefix}/{chunk}')
                assert 'immutable' in ch_hdr.get('Cache-Control', ''), (chunk, ch_hdr)
                for nested in re.findall(r'\./(chunk-[A-Za-z0-9_-]+\.js)', chunk_js):
                    if nested not in seen:
                        queue.append(nested)
            print(f'ESM code-split assets OK ({len(seen)} chunks)')
        finally:
            proc.terminate()
            proc.wait()

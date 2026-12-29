import os, json, secrets, sqlite3, tempfile, time, subprocess, shutil, stat
from pathlib import Path
import urllib.request as u
from urllib.error import HTTPError, URLError
from http.cookies import SimpleCookie


def ensure_hugo(root):
    for candidate in (Path('tools/hugo').resolve(),):
        if candidate.is_file() and os.access(candidate, os.X_OK):
            return str(candidate)
    found = shutil.which('hugo')
    if found:
        return found
    stub = root / 'hugo-stub'
    stub.write_text('#!/bin/sh\necho "hugo v0.169.0-stub"\n')
    stub.chmod(0o755)
    return str(stub)


with tempfile.TemporaryDirectory(dir='.') as folder:
    root = Path(folder).resolve()
    (root / 'data').mkdir(mode=0o700)
    (root / 'releases').mkdir(mode=0o755)
    shutil.copytree('testdata/site', root / 'site')
    hugo_bin = ensure_hugo(root)

    def call(path, session='', csrf='', body=None, status=200, host='panel.example.com', origin='https://panel.example.com', xfh=None, xfp='https'):
        h = {'Content-Type': 'application/json', 'Host': host, 'X-CSRF': csrf, 'Cookie': 'wish=' + session}
        if origin is not None:
            h['Origin'] = origin
        if xfh is not None:
            h['X-Forwarded-Host'] = xfh
        if xfp is not None:
            h['X-Forwarded-Proto'] = xfp
        try:
            r = u.urlopen(u.Request('http://127.0.0.1:55532/api/' + path, json.dumps(body or {}).encode(), h), timeout=10)
        except HTTPError as e:
            r = e
        assert r.status == status, (path, r.status, host, origin)
        return json.load(r), SimpleCookie(r.headers.get('Set-Cookie', ''))

    def start(cookie_secure='false', public_url='', allowed='panel.example.com,127.0.0.1:55531', trust_proxy='true'):
        env = dict(
            os.environ,
            WISH_SMOKE='1',
            BASE_DIR=str(root),
            SITE_DIR=str(root / 'site'),
            DATA_DIR=str(root / 'data'),
            PUBLIC_DIR=str(root / 'public'),
            RELEASES_DIR=str(root / 'releases'),
            HUGO_BINARY=hugo_bin,
            COOKIE_SECURE=cookie_secure,
            TRUST_PROXY=trust_proxy,
            ALLOWED_HOSTS=allowed,
        )
        if public_url:
            env['PUBLIC_URL'] = public_url
        else:
            env.pop('PUBLIC_URL', None)
        p = subprocess.Popen([Path('wish').resolve()], cwd=root, env=env)
        for _ in range(100):
            assert p.poll() is None
            try:
                call('status', host='127.0.0.1:55531', origin='http://127.0.0.1:55531', xfp='http', status=200)
                return p
            except URLError:
                time.sleep(.1)
        p.terminate()
        raise RuntimeError('no start')

    pw = secrets.token_urlsafe(24)

    def login(expect_secure=False):
        v, c = call('login', body={'Password': pw}, host='127.0.0.1:55532', xfh='panel.example.com', xfp='https', origin='https://panel.example.com')
        morsel = c['wish']
        assert int(morsel['max-age']) == 2592000 and morsel['httponly']
        assert morsel['samesite'].lower() == 'strict'
        assert bool(morsel['secure']) is expect_secure, morsel.OutputString()
        return morsel.value, v['token']

    proc = start(cookie_secure='false')
    try:
        assert call('status')[0]['setup']
        # Unallowed host and mismatched origin rejected
        call('status', host='evil.example.com', origin='https://evil.example.com', status=403)
        call('status', host='panel.example.com', origin='http://panel.example.com', xfp='https', status=403)
        cookie, csrf = login(expect_secure=False)
        proc.terminate()
        proc.wait()

        # Restart with COOKIE_SECURE=true and PUBLIC_URL=https://panel.example.com
        proc = start(cookie_secure='true', public_url='https://panel.example.com')
        assert call('status', cookie, host='127.0.0.1:55532', xfh='panel.example.com', xfp='https', origin='https://panel.example.com')[0]['token'] == csrf
        call('list', cookie, csrf, host='127.0.0.1:55532', xfh='panel.example.com', xfp='https', origin='https://panel.example.com')
        call('list', cookie, 'bad', status=401)
        print('30d cookie, restart persistence and CSRF OK')
        _, c = call('logout', cookie, csrf)
        assert c['wish']['max-age'] == '0' and bool(c['wish']['secure']) is True
        call('list', cookie, csrf, status=401)
        db = sqlite3.connect(root / 'data/wish.db')
        cookie, csrf = login(expect_secure=True)
        with db:
            db.execute('UPDATE wish_sessions SET expires_at=1')
        call('list', cookie, csrf, status=401)
        cookie, csrf = login(expect_secure=True)
        assert db.execute('select count(*) from wish_sessions').fetchone()[0] == 1
        with db:
            db.execute('UPDATE admin SET hash=randomblob(32)')
        call('list', cookie, csrf, status=401)
        db.close()
        db_mode = stat.S_IMODE((root / 'data/wish.db').stat().st_mode)
        assert db_mode == 0o600, oct(db_mode)
        print('logout, expiry, cleanup and password change revocation OK')
    finally:
        proc.terminate()
        proc.wait()

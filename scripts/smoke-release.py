#!/usr/bin/env python3
"""Exercise the installed binary, exclusive controller lock and offline restore."""
import http.client
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile

root = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("backend", root / "scripts/smoke-backend.py")
backend = importlib.util.module_from_spec(spec)
spec.loader.exec_module(backend)


def command(*args, expected=True, **kwargs):
    result = subprocess.run(args, capture_output=True, timeout=45, **kwargs)
    if (result.returncode == 0) != expected:
        raise AssertionError(f"{args[1:]}: {result.stderr.decode(errors='replace')}")
    return result


def main():
    with tempfile.TemporaryDirectory(prefix="zet-release-") as temp:
        base = Path(temp)
        configdir, prefix = base / "config", base / "prefix"
        install = ("bash", str(root / "scripts/install.sh"), "--prefix", str(prefix), "--config-dir", str(configdir))
        command(*install)
        binary = str(prefix / "bin/zet")
        assert command(binary, "version").stdout.strip() == b"0.1.0"
        cfg = configdir / "zet.json"
        port = backend.unused_port()
        origin = f"http://127.0.0.1:{port}"
        data = json.loads(cfg.read_text())
        data.update(listen=f"127.0.0.1:{port}", public_origin=origin)
        cfg.write_text(json.dumps(data))
        original = cfg.read_bytes()
        command(*install, expected=False)
        command(*install, "--upgrade")
        assert cfg.read_bytes() == original
        command(binary, "doctor", "--config", str(cfg))
        password = b"release-fixture-password\n"
        command(binary, "init-user", "--config", str(cfg), "--username", "admin", "--password-stdin", input=password)
        archive = base / "backup.tar.gz"
        backup = (binary, "backup", "--config", str(cfg), "--output", str(archive))
        with (base / "server.log").open("wb") as log:
            proc = backend.start(binary, cfg, port, log)
            try:
                command(binary, "migrate", "--config", str(cfg), expected=False)
                command(*backup, expected=False)
                conn = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
                conn.request("GET", "/healthz", headers={"Host": "untrusted.example"})
                assert conn.getresponse().status == 403
                conn.close()
                body, cookies = backend.expect(backend.call(port, "GET", "/api/v1/auth/csrf"), 200)
                nonce = backend.cookie_header(cookies, "zet_login_csrf")
                _, cookies = backend.expect(backend.call(port, "POST", "/api/v1/auth/login", body={"username":"admin","password":password.decode().strip()}, cookie=nonce, csrf=body["data"]["csrf_token"], origin=origin), 200)
                session = backend.cookie_header(cookies, "zet_session")
            finally:
                backend.stop(proc)
        print("PASS: local install, explicit upgrade, configuration preserved, controller lock and Host guard")
        command(*backup)
        assert archive.stat().st_mode & 0o777 == 0o600
        command(*backup, expected=False)
        restored = base / "restored"
        restore = (binary, "restore", "--archive", str(archive), "--data-dir", str(restored))
        command(*restore)
        command(*restore, expected=False)
        data["data_dir"] = str(restored)
        cfg.write_text(json.dumps(data))
        with (base / "server.log").open("ab") as log:
            proc = backend.start(binary, cfg, port, log)
            try:
                backend.expect(backend.call(port, "GET", "/api/v1/auth/session", cookie=session), 401)
                body, cookies = backend.expect(backend.call(port, "GET", "/api/v1/auth/csrf"), 200)
                nonce = backend.cookie_header(cookies, "zet_login_csrf")
                backend.expect(backend.call(port, "POST", "/api/v1/auth/login", body={"username":"admin","password":password.decode().strip()}, cookie=nonce, csrf=body["data"]["csrf_token"], origin=origin), 200)
            finally:
                backend.stop(proc)
        print("PASS: private offline backup, fresh-directory restore, restored account, old session revoked")


if __name__ == "__main__":
    main()

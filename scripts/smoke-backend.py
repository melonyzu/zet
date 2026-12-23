#!/usr/bin/env python3
"""Exercise the built controller over real loopback HTTP and a process restart."""
import http.client
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
from http.cookies import SimpleCookie


def unused_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def call(port, method, path, *, body=None, cookie=None, csrf=None, origin=None):
    headers = {}
    if body is not None:
        body = json.dumps(body).encode()
        headers["Content-Type"] = "application/json"
    if cookie:
        headers["Cookie"] = cookie
    if csrf:
        headers["X-CSRF-Token"] = csrf
    if origin:
        headers["Origin"] = origin
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=5)
    try:
        conn.request(method, path, body=body, headers=headers)
        response = conn.getresponse()
        payload = json.loads(response.read())
        cookies = SimpleCookie()
        for key, value in response.getheaders():
            if key.lower() == "set-cookie":
                cookies.load(value)
        return response.status, payload, cookies
    finally:
        conn.close()


def expect(result, status):
    actual, body, cookies = result
    if actual != status:
        raise AssertionError(f"expected HTTP {status}, got {actual}: {body}")
    return body, cookies


def cookie_header(cookies, name):
    return f"{name}={cookies[name].value}"


def start(binary, config, port, log):
    proc = subprocess.Popen(
        [str(binary), "serve", "--config", str(config)],
        stdout=log,
        stderr=log,
    )
    try:
        for _ in range(100):
            if proc.poll() is not None:
                raise RuntimeError(f"controller exited with {proc.returncode}")
            try:
                expect(call(port, "GET", "/readyz"), 200)
                return proc
            except OSError:
                time.sleep(0.05)
        raise RuntimeError("controller never became ready")
    except BaseException:
        stop(proc)
        raise


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
            raise
    if proc.returncode != 0:
        raise RuntimeError(f"controller exit code {proc.returncode}")


def main():
    binary = (Path(__file__).resolve().parents[1] / "bin" / "zet").resolve()
    if not binary.is_file():
        raise RuntimeError("run make build first")
    with tempfile.TemporaryDirectory(prefix="zet-smoke-") as tmp:
        root = Path(tmp)
        config = root / "zet.json"
        port = unused_port()
        origin = f"http://127.0.0.1:{port}"
        config.write_text(json.dumps({
            "listen": f"127.0.0.1:{port}",
            "public_origin": origin,
            "data_dir": str(root / "data"),
            "session_ttl": "1h",
            "development_http": True,
        }))
        os.chmod(config, 0o600)
        password = "smoke-only-password"
        setup = [str(binary), "init-user", "--config", str(config),
                 "--username", "admin", "--password-stdin"]
        failed_start = subprocess.run([str(binary), "serve", "--config", str(config)],
                                      capture_output=True, timeout=10)
        if failed_start.returncode == 0:
            raise AssertionError("server started before setup")
        subprocess.run(setup, input=(password + "\n").encode(), check=True,
                       capture_output=True, timeout=15)
        refused = subprocess.run(setup, input=(password + "\n").encode(),
                                 capture_output=True, timeout=15)
        if refused.returncode == 0:
            raise AssertionError("server allowed a second initial account")
        print("PASS: setup required; local account creation; duplicate setup refused")

        with (root / "server.log").open("wb") as log:
            proc = start(binary, config, port, log)
            try:
                expect(call(port, "GET", "/api/v1/auth/session"), 401)
                body, cookies = expect(call(port, "GET", "/api/v1/auth/csrf"), 200)
                nonce = cookie_header(cookies, "zet_login_csrf")
                creds = {"username": "admin", "password": password}
                expect(call(port, "POST", "/api/v1/auth/login",
                            body=creds, cookie=nonce, origin=origin), 403)
                body, cookies = expect(call(
                    port, "POST", "/api/v1/auth/login", body=creds,
                    cookie=nonce, csrf=body["data"]["csrf_token"], origin=origin,
                ), 200)
                session = cookie_header(cookies, "zet_session")
                csrf = body["data"]["csrf_token"]
                expect(call(port, "GET", "/api/v1/auth/session", cookie=session), 200)
                print("PASS: real HTTP login, CSRF rejection and authenticated session")
            finally:
                stop(proc)

            proc = start(binary, config, port, log)
            try:
                expect(call(port, "GET", "/api/v1/auth/session", cookie=session), 200)
                expect(call(port, "POST", "/api/v1/auth/logout", cookie=session,
                            origin=origin, csrf=csrf), 200)
                expect(call(port, "GET", "/api/v1/auth/session", cookie=session), 401)
                print("PASS: persisted session after restart; logout revocation")
            finally:
                stop(proc)


if __name__ == "__main__":
    main()

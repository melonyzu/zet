#!/usr/bin/env python3
"""Exercise the compiled diagnostic CLI and then review its real result over HTTP."""
import json
import importlib.util
from pathlib import Path
import subprocess
import tempfile
spec = importlib.util.spec_from_file_location("smoke_backend", Path(__file__).with_name("smoke-backend.py"))
backend = importlib.util.module_from_spec(spec)
spec.loader.exec_module(backend)
call, expect, cookie_header, start, stop, unused_port = (
    backend.call, backend.expect, backend.cookie_header, backend.start, backend.stop, backend.unused_port
)


def main():
    binary = (Path(__file__).resolve().parents[1] / "bin" / "zet").resolve()
    with tempfile.TemporaryDirectory(prefix="zet-run-smoke-") as tmp:
        root = Path(tmp)
        fixture = root / "fixture"
        fixture.write_text("#!/bin/sh\nset -eu\ncat > answer.txt\nprintf 'fixture complete\\n'\n")
        fixture.chmod(0o700)
        port = unused_port()
        origin = f"http://127.0.0.1:{port}"
        config = root / "zet.json"
        config.write_text(json.dumps({
            "listen": f"127.0.0.1:{port}",
            "public_origin": origin,
            "data_dir": str(root / "data"),
            "development_http": True,
            "agents": {
                "allow_trusted_local": True,
                "profiles": [{
                    "id": "fixture", "name": "Test fixture", "provider": "custom",
                    "execution": "local", "executable": str(fixture),
                    "prompt_mode": "stdin", "timeout": "5s",
                }],
            },
        }))
        config.chmod(0o600)
        password = "smoke-test-password"
        subprocess.run([str(binary), "init-user", "--config", str(config),
                        "--username", "admin", "--password-stdin"],
                       input=password + "\n", text=True, check=True, capture_output=True, timeout=20)
        command = [str(binary), "run-once", "--config", str(config), "--profile", "fixture"]
        refused = subprocess.run(command, input="hello\n", text=True, capture_output=True, timeout=10)
        assert refused.returncode != 0 and "--confirm-local" in refused.stderr
        run = subprocess.run(command + ["--confirm-local"], input="real process output\n",
                             text=True, check=True, capture_output=True, timeout=20)
        assert "fixture complete" in run.stdout
        lines = run.stderr.splitlines()
        workspace = next(line.split(": ", 1)[1] for line in lines if line.startswith("Workspace: "))
        result = json.loads(lines[-1])
        assert result["reason"] == "succeeded" and result["exit_code"] == 0 and result["stopped"]
        with (root / "controller.log").open("w+b") as log:
            proc = start(binary, config, port, log)
            try:
                locked = subprocess.run(command + ["--confirm-local"], input="test", text=True,
                                        capture_output=True, timeout=10)
                assert locked.returncode != 0 and "another Zet controller" in locked.stderr
                expect(call(port, "GET", "/api/v1/providers"), 401)
                body, cookies = expect(call(port, "GET", "/api/v1/auth/csrf"), 200)
                login_cookie = cookie_header(cookies, "zet_login_csrf")
                token = body["data"]["csrf_token"]
                body, cookies = expect(call(port, "POST", "/api/v1/auth/login",
                                             body={"username": "admin", "password": password},
                                             cookie=login_cookie, csrf=token, origin=origin), 200)
                cookie = cookie_header(cookies, "zet_session")
                providers, _ = expect(call(port, "GET", "/api/v1/providers", cookie=cookie), 200)
                assert len(providers["data"]) == 15
                profiles, _ = expect(call(port, "GET", "/api/v1/agents", cookie=cookie), 200)
                assert profiles["data"][0]["id"] == "fixture" and "executable" not in profiles["data"][0]
                base = "/api/v1/workspaces/" + workspace
                changes, _ = expect(call(port, "GET", base + "/changes", cookie=cookie), 200)
                assert any(f["path"] == "answer.txt" for f in changes["data"])
                diff, _ = expect(call(port, "GET", base + "/diff?path=answer.txt", cookie=cookie), 200)
                assert "+real process output" in diff["data"]["patch"]
                print("PASS: actual custom CLI, local opt-in, exclusive controller lock, authenticated catalog and persisted workspace diff")
            finally:
                stop(proc)


if __name__ == "__main__":
    main()

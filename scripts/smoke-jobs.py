#!/usr/bin/env python3
"""Exercise scheduled execution and durable replay through the compiled server."""
import importlib.util
import json
from pathlib import Path
import subprocess
import tempfile
import time

spec = importlib.util.spec_from_file_location("smoke_backend", Path(__file__).with_name("smoke-backend.py"))
backend = importlib.util.module_from_spec(spec)
spec.loader.exec_module(backend)


def main():
    binary = Path(__file__).resolve().parents[1] / "bin" / "zet"
    with tempfile.TemporaryDirectory(prefix="zet-jobs-smoke-") as tmp:
        root = Path(tmp)
        fixture = root / "fixture"
        fixture.write_text("#!/bin/sh\nset -eu\necho started\necho diagnostic >&2\ncat > result.txt\nprintf '%s\\n' \"$1\" >> result.txt\n")
        fixture.chmod(0o700)
        port = backend.unused_port()
        origin = f"http://127.0.0.1:{port}"
        config = root / "zet.json"
        config.write_text(json.dumps({
            "listen": f"127.0.0.1:{port}", "public_origin": origin,
            "data_dir": str(root / "data"), "development_http": True,
            "agents": {"allow_trusted_local": True, "max_concurrent": 2,
                       "profiles": [
                           {"id": name, "name": name, "provider": "custom",
                            "execution": "local", "executable": str(fixture),
                            "args": [name], "prompt_mode": "stdin", "timeout": "5s"}
                           for name in ("a", "b")
                       ]},
        }))
        config.chmod(0o600)
        password = "smoke-only-password"
        subprocess.run([str(binary), "init-user", "--config", str(config),
                        "--username", "admin", "--password-stdin"],
                       input=password + "\n", text=True, check=True, capture_output=True, timeout=20)
        with (root / "controller.log").open("w+b") as log:
            proc = backend.start(binary, config, port, log)
            try:
                body, cookies = backend.expect(backend.call(port, "GET", "/api/v1/auth/csrf"), 200)
                nonce = backend.cookie_header(cookies, "zet_login_csrf")
                body, cookies = backend.expect(backend.call(
                    port, "POST", "/api/v1/auth/login", origin=origin, cookie=nonce,
                    csrf=body["data"]["csrf_token"],
                    body={"username": "admin", "password": password}), 200)
                cookie = backend.cookie_header(cookies, "zet_session")
                csrf = body["data"]["csrf_token"]

                def api(method, path, status=200, body=None):
                    result, _ = backend.expect(backend.call(
                        port, method, path, cookie=cookie, origin=origin, csrf=csrf,
                        body=body), status)
                    return result["data"]

                source = api("POST", "/api/v1/sources", 201, {"kind": "blank", "name": "Scratch"})
                task = api("POST", "/api/v1/tasks", 201, {
                    "source_id": source["id"], "title": "Write file", "prompt": "real input\n",
                    "profile_ids": ["a", "b"], "confirm_local": True,
                })
                task_path = "/api/v1/tasks/" + task["task"]["id"]
                for _ in range(100):
                    runs = api("GET", task_path)["runs"]
                    if all(r["status"] == "succeeded" for r in runs):
                        break
                    if any(r["status"] in ("failed", "cancelled", "interrupted") for r in runs):
                        raise AssertionError(runs)
                    time.sleep(0.05)
                else:
                    raise AssertionError("runs did not finish")
                for r in runs:
                    assert r["exit_code"] == 0 and r["stopped"]
                    diff = api("GET", f"/api/v1/workspaces/{r['workspace_id']}/diff?path=result.txt")
                    assert "+real input" in diff["patch"] and "+" + r["profile_id"] in diff["patch"]
                print("PASS: compiled controller ran two real CLI variants and returned distinct diffs")
            finally:
                backend.stop(proc)
            proc = backend.start(binary, config, port, log)
            try:
                persisted = api("GET", task_path)["runs"]
                assert persisted == runs
                for r in persisted:
                    page = api("GET", f"/api/v1/runs/{r['id']}/events?after=0")
                    assert page["next_after"] == r["last_seq"]
                    assert [e["seq"] for e in page["items"]] == list(range(1, r["last_seq"] + 1))
                    assert any("started" in e.get("text", "") for e in page["items"])
                    assert any("diagnostic" in e.get("text", "") for e in page["items"])
                print("PASS: persisted run state and sequential stdout/stderr replay after process restart")
            finally:
                backend.stop(proc)


if __name__ == "__main__":
    main()

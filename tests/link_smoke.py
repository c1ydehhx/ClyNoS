#!/usr/bin/env python3
"""Build and validate an isolated three-device topology; always clean it up."""
import json
import os
import pathlib
import subprocess
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[1]
COMPOSE = ["docker", "compose", "-f", "compose.yaml",
           "-f", "tests/compose.links.yaml", "-p", "clynos-link-validation"]
ENV = dict(os.environ, CLYNOS_PASSWORD="1qaz@WSX")


def run(args, timeout=40, **kwargs):
    return subprocess.run(args, cwd=ROOT, env=ENV, text=True,
                          capture_output=True, timeout=timeout, **kwargs)


def compose(*args, **kwargs):
    result = run(COMPOSE + list(args), **kwargs)
    assert result.returncode == 0, result.stderr
    return result.stdout


def eventually(description, predicate, seconds=15):
    deadline = time.monotonic() + seconds
    while True:
        if predicate():
            return
        if time.monotonic() >= deadline:
            raise AssertionError(f"did not converge: {description}")
        time.sleep(0.1)


with tempfile.TemporaryDirectory(prefix="clynos-link-") as directory:
    topology = pathlib.Path(directory) / "link.json"
    original = json.loads((ROOT / "config/link.example.json").read_text())
    topology.write_text(json.dumps(original))
    askpass = pathlib.Path(directory) / "askpass"
    askpass.write_text('#!/bin/sh\nprintf "%s\\n" "$CLYNOS_PASSWORD"\n')
    askpass.chmod(0o700)
    ENV.update(CLYNOS_TEST_LINK_FILE=str(topology), SSH_ASKPASS=str(askpass),
               SSH_ASKPASS_REQUIRE="force", DISPLAY=":0")

    def ssh(port, command=None, commands=""):
        args = ["ssh", "-T", "-p", str(port), "-o", "ConnectTimeout=2",
                "-o", "NumberOfPasswordPrompts=1", "-o", "PreferredAuthentications=password",
                "-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null",
                "admin@127.0.0.1"]
        if command:
            args.append(command)
        result = run(args, input=commands)
        assert result.returncode == 0, result.stderr
        assert "% " not in result.stdout, result.stdout
        return result.stdout

    def status(port, name):
        try:
            brief = ssh(port, "show int brief")
        except AssertionError:
            return None
        for line in brief.splitlines()[1:]:
            values = line.split()
            if values and values[0] == name:
                return "administratively down" if values[1] == "administratively" else values[1]
        return None

    def links():
        return json.loads(compose("exec", "-T", "vlc", "vlcctl", "links"))["links"]

    def both_up():
        return all(status(port, name) == "up" for port, name in
                   ((3222, "GE01"), (3222, "GE03"), (3223, "eth1"), (3225, "eth1")))

    try:
        compose("up", "--build", "-d", timeout=240)
        eventually("two host cables up", both_up)
        assert status(3222, "GE02") == "down"
        states = links()
        assert len(states) == 2 and all(s["up"] and s["speed_kbps"] == "1000000" for s in states), states
        assert "sw1/GE03" in ssh(3224, "show links")
        snapshot = json.loads(compose("exec", "-T", "vlc", "vlcctl", "get", "sw1"))
        assert next(p for p in snapshot["interfaces"] if p["interface_id"] == "HGE01")["speed_kbps"] == "100000000"
        print("PASS topology: GE01-host1, GE03-host2, unwired ports down, kbps telemetry, SSH and RPC queries", flush=True)

        ssh(3223, commands="conf t\nint eth1\nshutdown\nend\nquit\n")
        eventually("shutdown propagated", lambda: status(3222, "GE01") == "down" and status(3223, "eth1") == "administratively down")
        assert status(3222, "GE03") == "up"
        ssh(3223, commands="conf t\nint eth1\nno shutdown\nend\nquit\n")
        eventually("admin recovery", both_up)
        compose("stop", "host")
        eventually("offline peer down", lambda: status(3222, "GE01") == "down")
        compose("start", "host")
        eventually("peer restart recovered", both_up)
        compose("stop", "vlc")
        eventually("controller lease expired", lambda: status(3222, "GE01") == "down" and status(3225, "eth1") == "down")
        compose("start", "vlc")
        eventually("controller restart recovered", both_up)
        print("PASS lifecycle: shutdown isolation, device outage/restart, controller loss and leased carrier expiry", flush=True)

        mismatch = json.loads(json.dumps(original))
        mismatch["links"][1]["a"]["interface_id"] = "HGE01"
        topology.write_text(json.dumps(mismatch))
        compose("restart", "vlc")
        eventually("speed mismatch", lambda: status(3222, "HGE01") == "down" and status(3225, "eth1") == "down")
        eventually("mismatch reported", lambda: any(s["reason"] == "speed mismatch" for s in links()))
        assert status(3222, "GE01") == "up"
        topology.write_text(json.dumps(original))
        compose("restart", "vlc")
        eventually("rewired topology recovered", both_up)
        cycle = json.loads(json.dumps(original))
        cycle["links"].append({"a": {"device_id": "host1", "interface_id": "eth2"},
                               "b": {"device_id": "host2", "interface_id": "eth2"}})
        topology.write_text(json.dumps(cycle))
        result = run(COMPOSE + ["run", "--rm", "--no-deps", "-T", "vlc"])
        assert result.returncode != 0 and "cycle detected" in result.stderr, result
        topology.write_text(json.dumps(original))
        print("PASS validation: 100G/1G mismatch stays down; cyclic link file rejected before service startup", flush=True)
    finally:
        compose("down", "-v")

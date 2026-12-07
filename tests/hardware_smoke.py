#!/usr/bin/env python3
"""Validate clynos-hardware-validation using the persistent 52-port test fixture."""
import contextlib
import json
import os
import pathlib
import subprocess
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[1]
ENV = dict(os.environ, CLYNOS_PASSWORD="1qaz@WSX",
           CLYNOS_TEST_HARDWARE_PROFILE=json.dumps({"port_groups": [{"speed_gbps":100,"count":48},{"speed_gbps":1,"count":4}]}),
           CLYNOS_TEST_SWITCH_SSH_PORT="3222", CLYNOS_TEST_HOST_SSH_PORT="3223",
           CLYNOS_TEST_VLC_SSH_PORT="3224", CLYNOS_TEST_VLC_GRPC_PORT="51052")
COMPOSE = ["docker", "compose", "-f", "compose.yaml", "-f", "tests/compose.smoke.yaml",
           "-p", "clynos-hardware-validation"]
NAMES = [f"HGE{n:02d}" for n in range(1, 49)] + [f"GE{n:02d}" for n in range(1, 5)]
DEFAULTS = "hostname sw1\n" + "".join(f"\ninterface {name}\n  no shutdown\n" for name in NAMES)


def run(args, timeout=40, **kwargs):
    return subprocess.run(args, cwd=ROOT, env=ENV, text=True,
                          capture_output=True, timeout=timeout, **kwargs)


def compose(*args, **kwargs):
    result = run(COMPOSE + list(args), **kwargs)
    assert result.returncode == 0, result
    return result.stdout


@contextlib.contextmanager
def hardware_lab():
    try:
        result = run(COMPOSE + ["up", "--build", "-d"], timeout=240)
        assert result.returncode == 0, result.stderr
        yield
    finally:
        compose("down", "-v")


with tempfile.TemporaryDirectory(prefix="clynos-hardware-ssh-") as directory, hardware_lab():
    askpass = pathlib.Path(directory) / "askpass"
    askpass.write_text('#!/bin/sh\nprintf "%s\\n" "$CLYNOS_TEST_PASSWORD"\n')
    askpass.chmod(0o700)
    ENV.update(SSH_ASKPASS=str(askpass), SSH_ASKPASS_REQUIRE="force", DISPLAY=":0",
               CLYNOS_TEST_PASSWORD=ENV["CLYNOS_PASSWORD"])

    def ssh(command=None, commands=None, port=3222):
        args = ["ssh", "-p", str(port), "-o", "ConnectTimeout=2",
                "-o", "NumberOfPasswordPrompts=1", "-o", "PreferredAuthentications=password",
                "-o", "StrictHostKeyChecking=accept-new", "-o",
                f"UserKnownHostsFile={directory}/known_hosts", "admin@127.0.0.1"]
        if command:
            args.append(command)
        # Without a PTY the complete 52-port output is returned without paging.
        result = run(args, input="" if commands is None else commands)
        assert result.returncode == 0, result
        assert "% " not in result.stdout and "Unknown command" not in result.stdout, result.stdout
        return result.stdout

    def wait_switch():
        deadline = time.monotonic() + 12
        while True:
            try:
                return ssh("show run")
            except AssertionError:
                if time.monotonic() >= deadline:
                    raise
                time.sleep(0.2)

    def snapshot():
        return json.loads(compose("exec", "-T", "vlc", "vlcctl", "-address", "switch:50051", "snapshot"))

    def wait_cache(expected):
        deadline = time.monotonic() + 12
        while True:
            result = run(COMPOSE + ["exec", "-T", "vlc", "vlcctl", "get", "sw1"])
            if result.returncode == 0 and json.loads(result.stdout) == expected:
                return
            if time.monotonic() >= deadline:
                raise AssertionError(f"VLC did not converge: {result}")
            time.sleep(0.2)

    def verify_hardware():
        assert "Ports: 52" in ssh("show version")
        brief = ssh("show int brief")
        rows = [line.split() for line in brief.splitlines()[1:]]
        assert [row[0] for row in rows] == NAMES, brief
        for row in rows:
            speed = "100 Gbps" if row[0].startswith("HGE") else "1 Gbps"
            assert speed in " ".join(row), row
        assert "Ports: 2" in ssh("show version", port=3223)
        assert "eth2" in ssh("show int brief", port=3223)
        state = snapshot()
        assert [p["interface_id"] for p in state["interfaces"]] == NAMES, state
        wait_cache(state)
        return state

    assert wait_switch() == DEFAULTS, "test project must start with a fresh configuration volume"
    assert ssh("show start") == DEFAULTS
    assert ssh("cat startup-config.cfg") == DEFAULTS
    assert "startup-config.cfg" in ssh("dir")
    assert compose("exec", "-T", "switch", "stat", "-c", "%a", "/data/startup-config.cfg").strip() == "600"
    initial = verify_hardware()
    assert all(p["admin_state"] == "ADMIN_STATE_UP" and p["revision"] == "1" for p in initial["interfaces"])
    assert "GE04" in ssh("show int brief", port=3224)
    print("PASS hardware: 48 x 100 Gbps + 4 x 1 Gbps, 52 default interface blocks, startup file, CLI and VLC", flush=True)

    ssh(commands="conf t\nhostname Saved-Hardware\nint hge48\ndescription High speed uplink\nshutdown\nint ge04\ndescription Low speed uplink\nshutdown\nend\nquit\n")
    for name, description in (("HGE48", "High speed uplink"), ("GE04", "Low speed uplink")):
        expected = f"interface {name}\n  description {description}\n  shutdown\n"
        assert ssh(f"show run int {name.lower()}") == expected
    assert ssh("show start") == DEFAULTS, "unsaved changes altered startup config"
    changed = verify_hardware()
    for index in (47, 51):
        assert changed["interfaces"][index]["admin_state"] == "ADMIN_STATE_DOWN"
        assert changed["interfaces"][index]["revision"] == "3"
    assert "Copy complete" in ssh("copy run start")
    saved = ssh("show run")
    assert ssh("show start") == saved
    known_hosts = (pathlib.Path(directory) / "known_hosts").read_text()
    for action in (("restart", "switch"), ("up", "-d", "--force-recreate", "switch")):
        before = snapshot()
        ssh(commands="conf t\nhostname Unsaved\nint GE04\nno description\nno shutdown\nend\nquit\n")
        compose(*action)
        assert wait_switch() == saved
        assert ssh("show start") == saved
        restored = verify_hardware()
        assert restored["device_id"] == "sw1" and restored["hostname"] == "Saved-Hardware"
        assert restored["boot_id"] != before["boot_id"]
        assert all(p["revision"] == "1" for p in restored["interfaces"])
        assert all(restored["interfaces"][i]["admin_state"] == "ADMIN_STATE_DOWN" for i in (47, 51))
    assert (pathlib.Path(directory) / "known_hosts").read_text() == known_hosts
    print("PASS persistence: mixed-speed configuration restored after restart/recreation; revisions reset and SSH key retained", flush=True)

    # Invalid startup parameters must fail before binding a network listener.
    valid = json.dumps({"port_groups": [{"speed_gbps":100,"count":48},{"speed_gbps":1,"count":4}]})
    invalid_cases = [
        (["-hardware-profile", '{"port_groups":[{"speed_gbps":25,"count":1}]}'], "unsupported speed"),
        (["-hardware-profile", '{"port_groups":[{"speed_gbps":100,"count":257}]}'], "must not exceed"),
        (["-hardware-profile", valid, "-ports", "8"], "cannot be specified together"),
        (["-hardware-profile", valid, "-type", "host"], "supported for switches"),
        (["-hardware-profile", '{"port_groups":[{"speed_gbps":10,"count":8}]}'], "unknown interface"),
    ]
    for flags, message in invalid_cases:
        result = run(COMPOSE + ["run", "--rm", "--no-deps", "-T", "switch"] + flags)
        assert result.returncode != 0 and message in result.stderr, result
        assert ssh("show start") == saved, "invalid hardware overwrote saved configuration"
    # A CLI flag overrides even invalid environment JSON. An invalid listen address
    # then stops this one-off instance after successfully loading the existing config.
    result = run(COMPOSE + ["run", "--rm", "--no-deps", "-T", "-e", "CLYNOS_HARDWARE_PROFILE=invalid",
                            "switch", "-hardware-profile", valid, "-listen", "invalid"])
    assert result.returncode != 0 and "missing port" in result.stderr, result
    assert ssh("show start") == saved
    print("PASS validation: unsupported/oversized profiles, ports conflict, host rejection, incompatible startup protection and flag precedence", flush=True)

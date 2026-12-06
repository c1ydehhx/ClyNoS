#!/usr/bin/env python3
"""Run against the clynos-validation Compose project using the default credentials."""
import os
import pathlib
import subprocess
import tempfile

ROOT = pathlib.Path(__file__).resolve().parents[1]
ENV = dict(os.environ, CLYNOS_PASSWORD="1qaz@WSX")
COMPOSE = ["docker", "compose", "-f", "compose.yaml", "-f", "tests/compose.smoke.yaml",
           "-p", "clynos-validation"]


def run(args, **kwargs):
    return subprocess.run(args, cwd=ROOT, env=ENV, text=True,
                          capture_output=True, timeout=30, **kwargs)


with tempfile.TemporaryDirectory(prefix="clynos-ssh-") as directory:
    askpass = pathlib.Path(directory) / "askpass"
    askpass.write_text('#!/bin/sh\nprintf "%s\\n" "$CLYNOS_TEST_PASSWORD"\n')
    askpass.chmod(0o700)
    ENV.update(SSH_ASKPASS=str(askpass), SSH_ASKPASS_REQUIRE="force",
               DISPLAY=":0", CLYNOS_TEST_PASSWORD=ENV["CLYNOS_PASSWORD"])

    def ssh(port, command=None, interactive=False, input_text=None):
        args = ["ssh", "-p", str(port), "-o", "ConnectTimeout=5",
                "-o", "NumberOfPasswordPrompts=1", "-o", "PreferredAuthentications=password",
                "-o", "StrictHostKeyChecking=accept-new", "-o",
                f"UserKnownHostsFile={directory}/known_hosts"]
        if interactive:
            args += ["-tt"]
        args += ["admin@127.0.0.1"]
        if command:
            args += [command]
        if input_text is None:
            input_text = "?help\rsh int ?bri\rsh ver\rexit\r" if interactive else ""
        return run(args, input=input_text)

    def verify(port, hostname, count):
        result = ssh(port, "show version")
        assert result.returncode == 0, result.stderr
        for expected in ("Version: 0.1.0", f"Hostname: {hostname}", f"Ports: {count}"):
            assert expected in result.stdout, result.stdout
        banner = ' ▗▄▄▖▗▖ ▗▖  ▗▖▗▖  ▗▖ ▗▄▖  ▗▄▄▖\n▐▌   ▐▌  ▝▚▞▘ ▐▛▚▖▐▌▐▌ ▐▌▐▌   \n▐▌   ▐▌   ▐▌  ▐▌ ▝▜▌▐▌ ▐▌ ▝▀▚▖\n▝▚▄▄▖▐▙▄▄▖▐▌  ▐▌  ▐▌▝▚▄▞▘▗▄▄▞▘'
        assert banner in result.stdout, result.stdout
        result = ssh(port, "sh ver")
        assert result.returncode == 0 and "Version: 0.1.0" in result.stdout, result
        result = ssh(port, "show int brief")
        assert result.returncode == 0, result.stderr
        interfaces = [line for line in result.stdout.splitlines() if line.startswith("eth")]
        assert len(interfaces) == count, result.stdout
        assert all("down" in line and "1 Gbps" in line for line in interfaces)
        result = ssh(port, "show int bri")
        assert result.returncode == 0 and f"eth{count}" in result.stdout, result
        result = ssh(port, "?")
        assert result.returncode == 0 and "show interfaces brief" in result.stdout, result
        assert "hostname" not in result.stdout, result.stdout
        result = ssh(port, "hostname Forbidden")
        assert result.returncode == 1 and "Unknown command" in result.stdout, result
        result = ssh(port, interactive=True)
        assert result.returncode == 0, result.stderr
        assert f"{hostname}> " in result.stdout and "Version: 0.1.0" in result.stdout
        assert f"{hostname}> sh int bri\nInterface" in result.stdout, result.stdout
        assert f"eth{count}" in result.stdout and "Unknown command" not in result.stdout, result.stdout
        # The prompt following help must start a new line at column zero.
        assert f"End this session\n{hostname}> help" in result.stdout, result.stdout
        result = ssh(port, "uname -a")
        assert result.returncode == 1 and "Unknown command" in result.stdout, result
        ENV["CLYNOS_TEST_PASSWORD"] = "wrong-password"
        result = ssh(port, "show version")
        assert result.returncode == 255 and "Permission denied" in result.stderr, result
        ENV["CLYNOS_TEST_PASSWORD"] = ENV["CLYNOS_PASSWORD"]
        print(f"PASS {hostname}: SSH exec, {count} ports, banner, help/prompt, inline ?, abbreviations, authentication")

    def verify_configuration(port, hostname):
        renamed = f"Edge-{hostname}"
        transcript = ("hostname Forbidden\rconf t\r?hostname ?" + renamed +
                      "\rsh ver\rexit\rhostname Forbidden\rconf t\rend\rquit\r")
        result = ssh(port, interactive=True, input_text=transcript)
        assert result.returncode == 0, result.stderr
        for expected in (f"{hostname}(config)# ", "hostname <hostname>",
                         f"{hostname}(config)# hostname {renamed}",
                         f"{renamed}(config)# ", f"Hostname: {renamed}", f"{renamed}> "):
            assert expected in result.stdout, result.stdout
        assert result.stdout.count("% Unknown command: hostname Forbidden") == 2, result.stdout
        # Renaming is device-wide; configuration mode is local to the old session.
        result = ssh(port, "show version")
        assert result.returncode == 0 and f"Hostname: {renamed}" in result.stdout, result
        result = ssh(port, "help")
        assert result.returncode == 0 and "hostname" not in result.stdout, result
        result = ssh(port, "hostname Forbidden")
        assert result.returncode == 1 and "Unknown command" in result.stdout, result
        result = ssh(port, interactive=True,
                     input_text=f"conf t\rhostname {hostname}\rend\rquit\r")
        assert result.returncode == 0 and f"{hostname}> " in result.stdout, result
        print(f"PASS {hostname}: configure mode, hostname restriction, mode-aware help, shared running hostname, exit/end")

    def verify_editor_and_long_hostname(port, hostname, count):
        sample = "FAB63_R3_X01-D4815-28-32-LTOR-NS"
        longest = "H" * 128
        transcript = (f"conf t\rhostname {sample}\rsh ver\rhostname {longest}\r"
                      "show versin\x1b[Do\x1b[C\r\x1b[A\r"
                      "show int bri\x1b[A\x1b[B\r"
                      f"hostname {longest}X\rsh ver\rhostname {hostname}\rend\rquit\r")
        result = ssh(port, interactive=True, input_text=transcript)
        assert result.returncode == 0, result.stderr
        assert f"Hostname: {sample}\n" in result.stdout, result.stdout
        assert result.stdout.count(f"Hostname: {longest}\n") == 3, result.stdout
        assert f"eth{count}" in result.stdout, result.stdout
        assert "invalid hostname" in result.stdout and "Unknown command" not in result.stdout, result.stdout
        assert f"{hostname}> quit" in result.stdout, result.stdout
        print(f"PASS {hostname}: underscores, 128/129-character limit, cursor insertion, up/down history and draft restoration")

    for service, port, hostname, count in (("switch", 12222, "sw1", 8), ("host", 12223, "host1", 2)):
        verify(port, hostname, count)
        verify_configuration(port, hostname)
        verify_editor_and_long_hostname(port, hostname, count)
        result = run(COMPOSE + ["exec", "-T", service, "id", "-u"])
        assert result.returncode == 0 and result.stdout.strip() == "10001", result
        result = run(COMPOSE + ["exec", "-T", service, "stat", "-c", "%a", "/data/ssh_host_ed25519_key"])
        assert result.returncode == 0 and result.stdout.strip() == "600", result
    known_before = (pathlib.Path(directory) / "known_hosts").read_text()
    result = run(COMPOSE + ["up", "-d", "--force-recreate"])
    assert result.returncode == 0, result.stderr
    for port in (12222, 12223):
        result = ssh(port, "show version")
        assert result.returncode == 0, result.stderr
    assert (pathlib.Path(directory) / "known_hosts").read_text() == known_before
    print("PASS container recreation: both SSH host keys persisted; UID 10001 and key permissions 600")

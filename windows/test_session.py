"""Verify native Windows sessions with real console programs."""

import os
from pathlib import Path
import queue
import subprocess
import sys
import tempfile
import threading
import time


class Client:
    def __init__(self, executable, name, env, *arguments):
        self.process = subprocess.Popen(
            [executable, "a", name, *arguments],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            env=env,
        )
        self.output = bytearray()
        self.chunks = queue.Queue()

        def read():
            try:
                while chunk := os.read(self.process.stdout.fileno(), 4096):
                    self.chunks.put(chunk)
            except (OSError, ValueError):
                pass
            finally:
                self.chunks.put(None)

        threading.Thread(target=read, daemon=True).start()

    def wait_for(self, marker):
        deadline = time.monotonic() + 15
        while marker not in self.output and time.monotonic() < deadline:
            try:
                chunk = self.chunks.get(timeout=0.2)
            except queue.Empty:
                continue
            if chunk is None:
                break
            self.output.extend(chunk)
        assert marker in self.output, bytes(self.output)

    def send(self, text):
        self.process.stdin.write(text)
        self.process.stdin.flush()

    def close(self):
        if self.process.poll() is None:
            self.process.terminate()
        self.process.wait(timeout=8)
        self.process.stdin.close()
        self.process.stdout.close()


def check(executable, shell, env):
    name = "ci-" + shell

    def command(*args, check=True):
        result = subprocess.run(
            [executable, *args], env=env, capture_output=True, timeout=15
        )
        if check and result.returncode:
            raise AssertionError(f"{args!r} returned {result.returncode}: {result.stderr!r}")
        return result.stdout

    clients = []
    try:
        selected_shell = () if shell == "default" else ("--shell", shell)
        first = Client(executable, name, env, *selected_shell)
        clients.append(first)
        first.wait_for(f"[{name}]".encode())
        if shell == "cmd":
            first.send(b"set ZMX_TEST=kept\r")
            first.send(b"echo before_%ZMX_TEST%\r")
            reconnect = b"echo after_%ZMX_TEST%\r"
        else:
            first.send(b"$zmxTest = 'kept'\r")
            first.send(b'Write-Output ("before_" + $zmxTest)\r')
            reconnect = b'Write-Output ("after_" + $zmxTest)\r'
        first.wait_for(b"before_kept")
        original_pid = command("list").splitlines()[1].split(b"\t")[-1]
        # Simulate closing the client without asking the session to exit.
        first.close()
        clients.remove(first)
        assert name.encode() in command("l", "--short")
        second = Client(executable, name, env)
        clients.append(second)
        second.wait_for(b"before_kept")
        second.send(reconnect)
        second.wait_for(b"after_kept")
        assert command("list").splitlines()[1].split(b"\t")[-1] == original_pid
        assert b"after_kept" in command("hi", name)
        assert b"\x1b" not in command("history", name)
        assert b"\x1b" in command("history", name, "--vt")
        command("d", name)
        assert second.process.wait(timeout=10) == 0
        command("k", name, name)
        assert name.encode() not in command("list", "--short")
        third = Client(executable, name, env, *selected_shell)
        clients.append(third)
        third.wait_for(f"[{name}]".encode())
        assert command("list").splitlines()[1].split(b"\t")[-1] != original_pid
        third.send(bytes([0x1C]))
        assert third.process.wait(timeout=10) == 0
        print(f"{shell}: prompt, disconnect, reconnect, history, kill, and recreate passed")
    finally:
        command("kill", name, check=False)
        for client in clients:
            client.close()


def check_command(executable, env):
    env = dict(env, ZMX_CI_TOKEN="command")
    custom = Client(executable, "ci-command", env, "cmd.exe", "/k", "echo", "explicit-launch-ok")
    try:
        custom.wait_for(b"explicit-launch-ok")
        run = subprocess.run(
            [executable, "r", "ci-command", "-d", "echo", "queued-%ZMX_CI_TOKEN%-ok"],
            env=env, capture_output=True, check=True, timeout=15,
        )
        assert run.stdout == b"", run.stdout
        custom.wait_for(b"queued-command-ok")
    finally:
        subprocess.run([executable, "k", "ci-command*"], env=env, check=True, timeout=15)
        custom.close()


if __name__ == "__main__":
    executable = Path(sys.argv[1]).resolve()
    with tempfile.TemporaryDirectory(prefix="zmx-win-test-") as path:
        env = {key: value for key, value in os.environ.items() if not key.startswith("ZMX_")}
        env["ZMX_DIR"] = path
        log = Path(path) / "debug.txt"
        env["ZMX_DEBUG_LOG"] = str(log)
        try:
            check(executable, "default", env)
            check(executable, "cmd", env)
            check(executable, "powershell", env)
            check_command(executable, env)
        except Exception:
            if log.exists():
                print(log.read_text(errors="replace"))
            raise

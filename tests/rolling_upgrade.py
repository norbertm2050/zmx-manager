"""Exercise two real zmx releases through a terminal."""

import errno
import os
from pathlib import Path
import pty
import select
import shutil
import signal
import subprocess
import sys
import tempfile
import time


def command(args, env, check=True):
    result = subprocess.run(args, env=env, capture_output=True, text=True, timeout=120)
    if check and result.returncode:
        raise AssertionError(
            f"{args!r} exited with {result.returncode}\n{result.stdout}{result.stderr}"
        )
    return result.stdout


def check_bash_prompt(env):
    script = Path(__file__).resolve().parents[1] / "shell" / "prompt.bash"
    result = subprocess.run(
        ["bash", "--noprofile", "--norc", "-i"],
        input=r"""PS1='prompt-probe$ '
PROMPT_COMMAND='existing_hook=kept'
source "$ZMX_PROMPT_SCRIPT"
source "$ZMX_PROMPT_SCRIPT"
PS1="(base) $PS1"
printf 'existing-hook=%s\n' "$existing_hook"
PS1=${PS1/"(base) "/}
unset ZMX_SESSION
exit
""",
        env=dict(env, TERM="dumb", ZMX_SESSION="master", ZMX_PROMPT_SCRIPT=str(script)),
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
        check=True,
        timeout=10,
    )
    output = result.stdout
    before = output.find("[master] prompt-probe$ ")
    during = output.find("[master] (base) prompt-probe$ ")
    after = output.find("[master] prompt-probe$ ", during)
    assert 0 <= before < during < after, output
    assert "[master] [master]" not in output and "existing-hook=kept" in output, output


def attach(binary, name, env, pidfile=None):
    args = [str(binary), "attach", name]
    if pidfile:
        script = (
            'echo "$$" >"$1"; '
            'while IFS= read -r line; do '
            'if [ "$line" = exit ]; then exit; fi; '
            'printf "reply:%s\\n" "$line"; done'
        )
        args += ["/bin/sh", "-c", script, "sh", str(pidfile)]
    pid, tty = pty.fork()
    if pid == 0:
        os.execve(binary, args, env)
    os.set_inheritable(tty, False)
    return pid, tty


def await_output(tty, expected, abort_compinit=False):
    output = b""
    compinit_aborted = False
    deadline = time.monotonic() + 10
    while time.monotonic() < deadline:
        if expected.startswith(b"reply:"):
            os.write(tty, expected.removeprefix(b"reply:") + b"\r")
        if select.select([tty], [], [], 0.2)[0]:
            try:
                part = os.read(tty, 4096)
            except OSError as error:
                if error.errno != errno.EIO:
                    raise
                break
            if not part:
                break
            output += part
            if expected in output:
                return
            if abort_compinit and not compinit_aborted and b"abort compinit [n]?" in output:
                os.write(tty, b"n\r")
                compinit_aborted = True
    raise AssertionError(f"expected {expected!r} in terminal output {output!r}")


def exit_session(tty, zmx, name, env):
    deadline = time.monotonic() + 10
    next_send = 0
    while time.monotonic() < deadline:
        if name not in command([zmx, "list", "--short"], env).splitlines():
            return
        if time.monotonic() >= next_send:
            try:
                os.write(tty, b"exit\r")
            except OSError as error:
                if error.errno != errno.EIO:
                    raise
            next_send = time.monotonic() + 1
        time.sleep(0.1)
    raise AssertionError(f"session {name!r} did not exit")


def close_clients(clients):
    for _, tty in clients:
        os.close(tty)
    for pid, _ in clients:
        try:
            os.kill(pid, signal.SIGHUP)
        except ProcessLookupError:
            pass
        os.waitpid(pid, 0)


def check_default_prompts(zmx, env, shells):
    with tempfile.TemporaryDirectory(prefix="zmx-shell-") as home:
        Path(home, ".bash_profile").write_text("PS1='user-bash> '\n")
        Path(home, ".zshrc").write_text("PROMPT='user-zsh> '\n")
        for shell in shells:
            executable = shutil.which(shell)
            if not executable:
                continue
            session = f"prompt-{shell}-{os.getpid()}"
            shell_env = dict(
                env, HOME=home, ZDOTDIR=home, XDG_CONFIG_HOME=home,
                SHELL=executable, ZMX_SESSION_PREFIX="",
            )
            pid, tty = attach(zmx, session, shell_env)
            try:
                expected = f"[{session}] "
                if shell in ("bash", "zsh"):
                    expected += f"user-{shell}> "
                await_output(tty, expected.encode(), abort_compinit=shell == "zsh")
                exit_session(tty, zmx, session, shell_env)
            finally:
                command([zmx, "kill", session], shell_env, check=False)
                close_clients([(pid, tty)])


def main(manager):
    env = {key: value for key, value in os.environ.items() if not key.startswith("ZMX_")}
    env.update(TERM="xterm-256color", SHELL="/bin/sh", ZMX_SESSION_PREFIX="ci.")
    check_bash_prompt(env)
    with tempfile.TemporaryDirectory(prefix="zmx-test-", dir="/tmp") as temp:
        root = Path(temp)
        install = root / "install"
        zmx = install / "bin/zmx"
        ctl = install / "bin/zmx-manager"
        legacy_bin = install / "versions/0.4.2/zmx"
        legacy_dir = root / "legacy"
        legacy_env = dict(env, ZMX_DIR=str(legacy_dir))
        env["PATH"] = f"{install / 'bin'}:{env['PATH']}"
        assert "zmx-manager setup" in command([manager, "--help"], env)
        command([manager, "setup", "--prefix", install, "0.4.2"], env)

        # A standalone zmx can win even if ~/.local/bin is somewhere in PATH.
        home = root / "home"
        share = home / ".local/share"
        share.mkdir(parents=True)
        (share / "zmx-manager").symlink_to(install, target_is_directory=True)
        standalone = root / "standalone"
        standalone.mkdir()
        (standalone / "zmx").write_text("#!/bin/sh\nexit 0\n")
        (standalone / "zmx").chmod(0o755)
        shadowed_env = dict(env, HOME=str(home), PATH=f"{standalone}:{home / '.local/bin'}:{env['PATH']}")
        setup_output = command([manager, "setup"], shadowed_env)
        assert "Add to PATH:" in setup_output and "hash -r" in setup_output

        clients = []
        try:
            old_client = attach(zmx, "work", env, root / "old.pid")
            clients.append(old_client)
            await_output(old_client[1], b"reply:started")
            worker = int((root / "old.pid").read_text())
            assert "ci.work\t0.4.2" in command([ctl, "sessions"], env)

            legacy_client = attach(legacy_bin, "legacy", legacy_env, root / "legacy.pid")
            clients.append(legacy_client)
            await_output(legacy_client[1], b"reply:legacy-started")
            command([ctl, "adopt", "0.4.2", legacy_dir], env)

            command([ctl, "install", "1.0.2"], env)
            check_default_prompts(zmx, env, ["bash", "zsh", "fish"])
            command([ctl, "gc"], env)
            assert "0.4.2" in command([ctl, "versions"], env)
            await_output(old_client[1], b"reply:still-connected-after-update")
            os.kill(worker, 0)
            assert int((root / "old.pid").read_text()) == worker
            command([zmx, "detach"], dict(env, ZMX_SESSION="ci.work"))
            reattached = attach(zmx, "work", env)
            clients.append(reattached)
            await_output(reattached[1], b"reply:reattached")
            assert "reply:reattached" in command([zmx, "history", "work"], env)
            assert "reply:legacy-started" in command([zmx, "history", "legacy"], env)

            new_client = attach(zmx, "new", env, root / "new.pid")
            clients.append(new_client)
            await_output(new_client[1], b"reply:new")
            sessions = command([zmx, "list"], env)
            assert "ci.work\t0.4.2" in sessions
            assert "ci.legacy\t0.4.2" in sessions
            assert "ci.new\t1.0.2" in sessions
            assert command([zmx, "list", "--short"], env).splitlines() == [
                "legacy", "new", "work"
            ]
            assert command(
                ["bash", "-c", """
                    eval "$(zmx-manager completions bash)"
                    COMP_WORDS=(zmx attach w)
                    COMP_CWORD=2
                    _zmx_completions
                    printf '%s\n' "${COMPREPLY[@]}"
                    COMP_WORDS=(zmx-manager g)
                    COMP_CWORD=1
                    _zmx_manager
                    printf '%s\n' "${COMPREPLY[@]}"
                """], env
            ).splitlines() == ["work", "gc"]

            # Upstream 0.4.2 can hang in waitpid after kill on macOS (#113).
            if sys.platform == "darwin":
                exit_session(reattached[1], zmx, "work", env)
                exit_session(legacy_client[1], zmx, "legacy", env)
            else:
                command([zmx, "kill", "work"], env)
                assert "0.4.2" in command([ctl, "versions"], env)
                command([zmx, "kill", "legacy"], env)
            old_clients = [old_client, legacy_client, reattached]
            close_clients(old_clients)
            for client in old_clients:
                clients.remove(client)
            for _ in range(30):
                command([ctl, "gc"], env)
                if not legacy_bin.exists():
                    break
                time.sleep(0.1)
            assert not legacy_bin.exists(), "the last unused binary should be cleaned"
            replacement = attach(zmx, "work", env, root / "replacement.pid")
            clients.append(replacement)
            await_output(replacement[1], b"reply:replacement")
            assert "ci.work\t1.0.2" in command([zmx, "list"], env)
            assert int((root / "replacement.pid").read_text()) != worker

            command([ctl, "rollback"], env)
            assert "Default:  0.4.2" in command([ctl, "status"], env)
            assert "ci.work\t1.0.2" in command([zmx, "list"], env)
            command([zmx, "kill", "*"], env)
            assert command([zmx, "list", "--short"], env) == ""
        except Exception:
            version = command([ctl, "exec", "0.4.2", "version"], env, check=False)
            for line in version.splitlines():
                if line.startswith("log_dir\t"):
                    logs = Path(line.split("\t")[-1])
                    for log in sorted(logs.glob("*.log")):
                        print(log.name, *log.read_text(errors="replace").splitlines()[-30:], sep="\n")
            raise
        finally:
            command([zmx, "kill", "*"], env, check=False)
            if legacy_bin.exists():
                command([legacy_bin, "kill", "legacy"], legacy_env, check=False)
            close_clients(clients)
    print("Rolling upgrade, legacy adoption, restart, and rollback passed.")


if __name__ == "__main__":
    if len(sys.argv) > 2 and sys.argv[1] == "--shared-prompt":
        check_default_prompts(
            Path(sys.argv[2]), dict(os.environ, TERM="xterm-256color"), ["bash"]
        )
    else:
        main(Path(sys.argv[1]).resolve())

#!/usr/bin/env python3
"""control-sweet: drive the real Sweet binary for verification.

Subcommands: doctor | launch | drive <feature> | evidence | cleanup
State lives in /tmp/sweet-verify/<run-id>/; evidence survives cleanup.
"""
import json, os, pty, re, select, shutil, signal, subprocess, sys, time

REPO = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
ROOT = os.environ.get("SWEET_VERIFY_ROOT", "/tmp/sweet-verify")
RUN_ID = os.environ.get("RUN_ID") or time.strftime("%Y%m%d-%H%M%S") + "-" + str(os.getpid())
RUN = os.path.join(ROOT, "runs", RUN_ID)
EVIDENCE = os.path.join(ROOT, "evidence", RUN_ID)
STATE = os.path.join(RUN, "state.json")


def load_state():
    try:
        return json.load(open(STATE))
    except Exception:
        return {}


def save_state(st):
    os.makedirs(RUN, exist_ok=True)
    json.dump(st, open(STATE, "w"))


def source_version():
    txt = open(os.path.join(REPO, "sweet", "rpc.go"), encoding="utf-8").read()
    m = re.search(r'Version\s*=\s*"([^"]+)"', txt)
    return m.group(1) if m else ""


FAKE_PI = r"""#!/usr/bin/env python3
import os, sys, json
log = os.environ.get("FAKE_PI_LOG", "")
for line in sys.stdin:
    try:
        cmd = json.loads(line)
    except Exception:
        continue
    if log:
        with open(log, "a", encoding="utf-8") as f:
            f.write(json.dumps(cmd) + "\n")
    kind = cmd.get("type")
    def respond(data=None, success=True):
        print(json.dumps({"type": "response", "id": cmd.get("id"), "command": kind, "success": success, "data": data or {}}), flush=True)
    if kind == "get_state":
        respond({"model": {"id": "verify-model", "name": "VERIFY-MODEL", "provider": "verify", "contextWindow": 128000}, "thinkingLevel": "high", "sessionFile": os.environ.get("FAKE_SESSION_FILE", ""), "sessionId": "sess-verify"})
    elif kind == "get_messages":
        respond({"messages": []})
    elif kind == "get_commands":
        respond({"commands": []})
    elif kind == "get_available_models":
        respond({"models": []})
    elif kind == "prompt":
        respond({})
        text = "VERIFY-ECHO: " + str(cmd.get("message", ""))
        print(json.dumps({"type": "message_update", "assistantMessageEvent": {"type": "text_delta", "delta": text}}), flush=True)
        print(json.dumps({"type": "message_end", "message": {"role": "assistant", "stopReason": "stop"}}), flush=True)
        print(json.dumps({"type": "agent_settled"}), flush=True)
    else:
        respond({})
"""


def cmd_doctor():
    problems = []
    go = shutil.which("go")
    if not go:
        problems.append("go not on PATH")
    sv = source_version()
    if not sv:
        problems.append("cannot read Version from sweet/rpc.go")
    st = load_state()
    binary = st.get("binary")
    if binary and not os.path.exists(binary):
        problems.append("built binary missing: " + binary)
    out = subprocess.run([go or "go", "version"], capture_output=True, text=True).stdout.strip() if go else ""
    print("repo:", REPO)
    print("source version:", sv)
    print("go:", out)
    print("run dir:", RUN, "(launched)" if binary else "(not launched yet)")
    print("evidence dir:", EVIDENCE)
    if problems:
        print("NOT READY:")
        for p in problems:
            print("  -", p)
        return 1
    print("READY")
    return 0


def cmd_launch():
    os.makedirs(os.path.join(RUN, "bin"), exist_ok=True)
    os.makedirs(EVIDENCE, exist_ok=True)
    binary = os.path.join(RUN, "bin", "sweet")
    r = subprocess.run(["go", "build", "-o", binary, "./cmd/sweet"], cwd=REPO, capture_output=True, text=True)
    if r.returncode != 0:
        print(r.stdout)
        print(r.stderr, file=sys.stderr)
        return 1
    fake = os.path.join(RUN, "fake-pi")
    with open(fake, "w", encoding="utf-8") as f:
        f.write(FAKE_PI)
    os.chmod(fake, 0o755)
    st = {"run_id": RUN_ID, "binary": binary, "fake_pi": fake, "evidence": EVIDENCE}
    save_state(st)
    ver = subprocess.run([binary, "--version"], capture_output=True, text=True)
    print("binary:", binary)
    print("fake pi:", fake)
    print("--version:", ver.stdout.strip() or ver.stderr.strip())
    print("evidence:", EVIDENCE)
    return 0 if ver.returncode == 0 else 1


def run_and_capture(args, env_extra=None, stdin_text=None):
    env = os.environ.copy()
    if env_extra:
        env.update(env_extra)
    r = subprocess.run(args, input=stdin_text, capture_output=True, text=True, env=env, timeout=60)
    return r


def save_evidence(name, content):
    os.makedirs(EVIDENCE, exist_ok=True)
    path = os.path.join(EVIDENCE, name)
    with open(path, "w", encoding="utf-8") as f:
        f.write(content)
    print("evidence:", path)
    return path


def cmd_drive(feature):
    st = load_state()
    binary = st.get("binary")
    fake = st.get("fake_pi")
    if not binary or not os.path.exists(binary):
        print("not launched; run: control-sweet launch")
        return 2
    log = os.path.join(RUN, "fake-pi-" + feature + ".log")
    if feature == "version":
        r = run_and_capture([binary, "--version"])
        body = "CMD: sweet --version\nEXIT: %d\nSTDOUT:\n%s\nSTDERR:\n%s\n" % (r.returncode, r.stdout, r.stderr)
        save_evidence("version.txt", body)
        ok = r.returncode == 0 and r.stdout.strip().startswith("sweet ")
        print("PASS" if ok else "FAIL", "version:", r.stdout.strip())
        return 0 if ok else 1
    if feature == "one-shot":
        args = [binary, "--pi", fake, "--no-harness", "--no-session", "--cwd", RUN, "hello verify"]
        r = run_and_capture(args, {"FAKE_PI_LOG": log})
        body = "CMD: sweet --pi fake-pi --no-harness --no-session \"hello verify\"\nEXIT: %d\nSTDOUT:\n%s\nSTDERR:\n%s\n" % (r.returncode, r.stdout, r.stderr)
        save_evidence("one-shot.txt", body)
        ok = r.returncode == 0 and "VERIFY-ECHO: hello verify" in r.stdout
        print("PASS" if ok else "FAIL", "one-shot:", r.stdout.strip().splitlines()[-1] if r.stdout.strip() else r.stderr.strip())
        return 0 if ok else 1
    if feature == "piped-repl":
        args = [binary, "--pi", fake, "--no-harness", "--no-session", "--cwd", RUN]
        r = run_and_capture(args, {"FAKE_PI_LOG": log}, stdin_text="second line\n")
        body = "CMD: printf 'second line\\n' | sweet --pi fake-pi --no-harness --no-session\nEXIT: %d\nSTDOUT:\n%s\nSTDERR:\n%s\n" % (r.returncode, r.stdout, r.stderr)
        save_evidence("piped-repl.txt", body)
        ok = r.returncode == 0 and "VERIFY-ECHO: second line" in r.stdout and "sweet " in r.stdout
        print("PASS" if ok else "FAIL", "piped-repl")
        return 0 if ok else 1
    if feature == "tui":
        return drive_tui(binary, fake, log)
    print("unknown feature:", feature)
    return 2


def drive_tui(binary, fake, log):
    import fcntl, termios, struct
    args = [binary, "--pi", fake, "--no-harness", "--no-session", "--cwd", RUN]
    pid, fd = pty.fork()
    if pid == 0:
        os.environ["TERM"] = "xterm-256color"
        os.environ["FAKE_PI_LOG"] = log
        os.execvp(args[0], args)
    fcntl.ioctl(fd, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 100, 0, 0))
    buf = b""
    def read_for(sec):
        nonlocal buf
        end = time.time() + sec
        while time.time() < end:
            r, _, _ = select.select([fd], [], [], 0.2)
            if r:
                try:
                    data = os.read(fd, 65536)
                except OSError:
                    return
                if not data:
                    return
                buf += data
    def send(data):
        try:
            os.write(fd, data)
        except OSError:
            pass
    read_for(1.5)
    send(b"hello tui\r")
    read_for(2.0)
    send(b"\x03")
    read_for(0.5)
    send(b"\x03")
    read_for(1.0)
    try:
        os.kill(pid, signal.SIGTERM)
    except ProcessLookupError:
        pass
    try:
        os.waitpid(pid, 0)
    except ChildProcessError:
        pass
    try:
        os.close(fd)
    except OSError:
        pass
    text = buf.decode("utf-8", "replace")
    plain = re.sub(r"\x1b\[[0-9;?]*[a-zA-Z]", " ", text)
    plain = re.sub(r"\s+", " ", plain)
    save_evidence("tui.txt", "CMD: sweet (PTY 100x30) --pi fake-pi --no-harness --no-session\nRAW BYTES: %d\nPLAIN:\n%s\n" % (len(buf), plain))
    ok = "VERIFY-MODEL" in plain and "VERIFY-ECHO: hello tui" in plain
    print("PASS" if ok else "FAIL", "tui")
    return 0 if ok else 1


def cmd_evidence():
    if not os.path.isdir(EVIDENCE):
        print("no evidence dir yet:", EVIDENCE)
        return 1
    for name in sorted(os.listdir(EVIDENCE)):
        p = os.path.join(EVIDENCE, name)
        print(p, os.path.getsize(p), "bytes")
    return 0


def cmd_cleanup():
    st = load_state()
    if os.path.isdir(RUN):
        shutil.rmtree(RUN, ignore_errors=True)
    print("removed run scratch:", RUN)
    print("kept evidence:", EVIDENCE)
    return 0


def main():
    if len(sys.argv) < 2:
        print(__doc__)
        return 2
    cmd = sys.argv[1]
    if cmd == "doctor":
        return cmd_doctor()
    if cmd == "launch":
        return cmd_launch()
    if cmd == "drive":
        if len(sys.argv) < 3:
            print("usage: control-sweet drive <version|one-shot|piped-repl|tui>")
            return 2
        return cmd_drive(sys.argv[2])
    if cmd == "evidence":
        return cmd_evidence()
    if cmd == "cleanup":
        return cmd_cleanup()
    print("unknown subcommand:", cmd)
    return 2


if __name__ == "__main__":
    sys.exit(main())
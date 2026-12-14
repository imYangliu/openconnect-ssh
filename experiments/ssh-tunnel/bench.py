"""Compare two tunnel backends with the same OCH CLI and in-memory SSH peer."""
import argparse
import base64
import contextlib
import json
import os
import random
import signal
import subprocess as sp
import tempfile
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
BIN = HERE / "target" / "release"
MI = 1 << 20


def build():
    sp.run(["cargo", "build", "--locked", "--release", "--target-dir", HERE / "target"],
           cwd=HERE, check=True)
    for name, path in [("och", ROOT / "cmd/och"), ("gateway", HERE / "gateway"),
                       ("ssh-probe", HERE / "ssh-probe")]:
        sp.run(["go", "build", "-trimpath", "-o", BIN / name, path], cwd=ROOT, check=True)


def stop(proc):
    if proc.poll() is None:
        proc.terminate()
        try:
            proc.wait(3)
        except sp.TimeoutExpired:
            proc.kill()
            proc.wait()


def startup(proc, path):
    end = time.monotonic() + 8
    while not path.exists():
        if proc.poll() is not None or time.monotonic() > end:
            raise RuntimeError(f"{proc.args[0]} not ready")
        time.sleep(0.005)


@contextlib.contextmanager
def timeout(seconds=60):
    def expired(*args):
        raise TimeoutError("lab operation timed out")

    sig = signal.signal(signal.SIGALRM, expired)
    signal.alarm(seconds)
    try:
        yield
    finally:
        signal.alarm(0)
        signal.signal(signal.SIGALRM, sig)


@contextlib.contextmanager
def lab(link, drop):
    with tempfile.TemporaryDirectory(prefix="och-ab-", dir="/tmp") as home:
        root = Path(home)
        env = {"HOME": home, "TMPDIR": home, "PATH": os.environ["PATH"], "USER": "fixture", "LANG": "C"}
        params = {
            "local": [],
            "shaped": ["-rtt", "20ms", "-mbps", "100"],
            "fast": ["-rtt", "10ms", "-mbps", "500"],
        }[link]
        if drop:
            params.append("-drop-one")
        gw = sp.Popen([BIN / "gateway", *params], stdin=sp.PIPE, stdout=sp.PIPE, env=env)
        try:
            with timeout(5):
                info = json.loads(gw.stdout.readline())
            (root / "fixture.der").write_bytes(base64.b64decode(info.pop("der")))
            info.update(root=root, env=env, gw=gw, link=link)
            yield info
            if (root / ".ssh").exists():
                raise RuntimeError("unexpected SSH configuration")
        finally:
            gw.stdin.close()
            try:
                gw.wait(2)
            finally:
                stop(gw)


@contextlib.contextmanager
def daemon(info, name):
    root = info["root"]
    sock = root / name
    cfg = root / (name + ".yaml")
    cfg.write_text(f"""socket: "{sock}"
profiles:
  test:
    protocol: anyconnect
    server: "{info["url"]}"
    cookie_env: OCH_LAB_FIXTURE
    insecure: true
""")
    env = dict(info["env"], OCH_LAB_FIXTURE="fixture-only")
    if name == "rust":
        cmd = [BIN / "fixture-tunnel", sock, info["url"].removeprefix("https://"), root / "fixture.der"]
    else:
        cmd = [BIN / "och", "serve", "--config", cfg]
    proc = sp.Popen(cmd, env=env, stdin=sp.DEVNULL, stdout=sp.DEVNULL)
    try:
        startup(proc, sock)
        yield dict(info, cfg=cfg, name=name)
        if proc.poll() is not None:
            raise RuntimeError(f"{name} unexpectedly exited")
    finally:
        stop(proc)
        # UnixListener paths persist after SIGTERM. All test sockets are created
        # under this run's private temporary directory.
        if sock.is_socket():
            sock.unlink()


def sample(d, i, mib, drop):
    cmd = [BIN / "ssh-probe", d["ssh"], BIN / "och", "proxy-command",
           "--config", d["cfg"], "--via", "test", "10.20.0.1", "2222"]
    env = dict(d["env"], OCH_LAB_BULK=str(mib), OCH_LAB_ORDER="UD" if i % 2 == 0 else "DU")
    result = sp.run(cmd, env=env, stdout=sp.PIPE, timeout=32, check=True)
    with timeout(5):
        stats = json.loads(d["gw"].stdout.readline())
    if (stats["payload"] - stats["overlap"] < (mib + 2) * MI
            or stats["omitted"] != int(drop)):
        raise ValueError(stats)
    return dict(json.loads(result.stdout), backend=d["name"], link=d["link"],
                trial=i, mib=mib, wire=stats)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--smoke", action="store_true", help="one short trial per link/backend")
    parser.add_argument("--drop-one", action="store_true", help="omit one TCP segment during each measured upload")
    options = parser.parse_args()
    build()
    rng = random.Random(25116)
    for link, reps, size in [("local", 9, 32), ("shaped", 6, 8), ("fast", 7, 12)]:
        with lab(link, options.drop_one) as meta, contextlib.ExitStack() as stack:
            variants = [stack.enter_context(daemon(meta, k)) for k in ["go", "rust"]]
            for variant in variants:
                sample(variant, 0, 1, options.drop_one)
            for i in range(1 if options.smoke else reps):
                ciphers = set()
                rng.shuffle(variants)
                for variant in variants:
                    data = sample(variant, i, 1 if options.smoke else size, options.drop_one)
                    ciphers.add(data["wire"]["cipher"])
                    if len(ciphers) != 1:
                        raise ValueError(f"TLS cipher mismatch: {ciphers}")
                    print(json.dumps(data), flush=True)


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
# Drives the E2E build of Ressu (go build -tags e2e, see e2e_automation.go)
# over the automation plugin's protocol: newline-delimited JSON on a Unix
# domain socket named by MYGO_AUTOMATION. The smoke scenario:
#
#   1. the app comes up and the automation socket answers;
#   2. the main window exists and the native UI settles;
#   3. the aggregate view renders: the post-list header shows "聚合源";
#   4. with a subscription seeded by e2e/seed, pressing the first post in
#      the list renders it: the reader header shows the post title and the
#      reader page mounts as a web view.
#
# An empty database takes the fallback path and passes on 1-3, which is the
# path CI exercises (the CI runner has no feed to seed).
#
# Usage (repository root, after `bun run build:web` — the app loads the
# webview from webview/dist on disk):
#   go build -tags e2e -ldflags "-X github.com/egoist/mygo.production=1" -o /tmp/ressu-e2e .
#   python3 scripts/e2e-smoke.py --app /tmp/ressu-e2e [--dump]
#
# The script starts the app, polls until the socket answers, runs the
# assertions, and terminates the app. It exits non-zero on the first failed
# assertion and prints the app's log tail to help debugging. (stdlib only)
import argparse
import json
import os
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time

# Title of the aggregate view every build must render. The sidebar's
# all-posts row only exists in the tag pane and only with a tag present, so
# the post-list header is the stable anchor.
AGGREGATE_TITLE = "聚合源"


def is_post_row(node):
    """A post row is a pressable button that can scroll into view. The
    sidebar rows are treeItem, and the header buttons do not scroll;
    confirmed against a tree dump of the running app."""
    return (node.get("role") == "button"
            and "scrollIntoView" in node.get("actions", []))


class AutomationError(Exception):
    pass


class Automation:
    """A client of the automation protocol: one request per line, each
    answered by a line with the same id."""

    def __init__(self, path, timeout):
        self.next_id = 1
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(timeout)
        self.sock.connect(path)
        self.reader = self.sock.makefile("r", encoding="utf-8")

    def call(self, method, params=None):
        request = {"id": self.next_id, "method": method}
        self.next_id += 1
        if params is not None:
            request["params"] = params
        self.sock.sendall((json.dumps(request) + "\n").encode("utf-8"))
        while True:
            line = self.reader.readline()
            if not line:
                raise AutomationError("the automation socket closed")
            response = json.loads(line)
            if response.get("id") != request["id"]:
                continue
            if "error" in response:
                raise AutomationError(
                    "%s failed: %s" % (method, response["error"]))
            return response.get("result")


def connect(path, deadline):
    """Polls until the app listens and answers its first request."""
    last = None
    while time.monotonic() < deadline:
        try:
            client = Automation(path, timeout=10)
            client.call("windows")
            return client
        except (OSError, AutomationError) as err:
            last = err
            time.sleep(0.5)
    raise AutomationError("the automation socket never answered: %s" % last)


def wait_idle(client, window, deadline):
    """Waits for the window to settle, polling until its deadline."""
    while True:
        remaining = int(max(0, (deadline - time.monotonic()) * 1000))
        try:
            client.call("idle", {"window": window, "timeout": min(2000, remaining)})
            return
        except AutomationError as err:
            # "timeout: the window still draws ..." means not settled yet;
            # anything else is a real failure.
            if not str(err).startswith("timeout:") or remaining <= 0:
                raise


def tree(client, window):
    result = client.call("tree", {"window": window})
    return result["nodes"]


def find_label(nodes, text):
    return next((n for n in nodes if n.get("label") == text), None)


def main():
    parser = argparse.ArgumentParser(
        description="Run the Ressu E2E smoke scenario over the automation plugin.")
    parser.add_argument("--app", required=True, help="path of the e2e binary")
    parser.add_argument("--data", default=None,
                        help="user data directory (RESSU_E2E_DATA; default: the app's)")
    parser.add_argument("--socket", default=None,
                        help="automation socket path (default: a fresh temporary one)")
    parser.add_argument("--budget", type=int, default=90,
                        help="seconds the whole scenario may take")
    parser.add_argument("--dump", action="store_true",
                        help="print the window list and UI tree, run no assertions")
    args = parser.parse_args()

    workdir = tempfile.mkdtemp(prefix="ressu-e2e-")
    sock_path = args.socket or os.path.join(workdir, "automation.sock")
    env = dict(os.environ, MYGO_AUTOMATION=sock_path)
    if args.data:
        env["RESSU_E2E_DATA"] = args.data

    app = subprocess.Popen(
        [args.app], env=env, cwd=os.getcwd(),
        stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    print("[smoke] started %s (socket %s, pid %d)" % (args.app, sock_path, app.pid))
    budget = time.monotonic() + args.budget

    exit_code = 1
    client = None
    try:
        client = connect(sock_path, budget)
        print("[smoke] automation protocol answered")

        windows = client.call("windows")["windows"]
        if args.dump:
            print(json.dumps(windows, ensure_ascii=False, indent=2))
        main_windows = [w for w in windows
                        if w.get("kind") == "content" and "Ressu" in w.get("title", "")]
        if not main_windows:
            raise AutomationError("no Ressu content window among %r" % windows)
        window = main_windows[0]["id"]

        wait_idle(client, window, budget)
        nodes = tree(client, window)
        if args.dump:
            print(json.dumps(nodes, ensure_ascii=False, indent=2))
            print("[smoke] dumped; no assertions run")
            exit_code = 0
            return

        # 3. The aggregate view is rendered.
        if find_label(nodes, AGGREGATE_TITLE) is None:
            labels = [n.get("label") for n in nodes if n.get("label")]
            raise AutomationError(
                "the post list shows no %r header; labels: %r"
                % (AGGREGATE_TITLE, labels))
        print("[smoke] aggregate view renders (%r header)" % AGGREGATE_TITLE)

        # 4. With a subscription, selecting the first post renders it.
        posts = [n for n in nodes if is_post_row(n)]
        if not posts:
            print("[smoke] empty database: fallback path passes (no posts to select)")
            exit_code = 0
            return
        first = posts[0]
        client.call("act", {"window": window, "id": str(first["id"]), "action": "press"})
        wait_idle(client, window, budget)
        nodes = tree(client, window)
        if find_label(nodes, first["label"]) is None:
            raise AutomationError("the selected post %r left the header" % first["label"])
        if not any(n.get("webView") for n in nodes):
            raise AutomationError("the reader page did not mount as a web view")
        print("[smoke] post %r selected: header shows it, reader page mounted"
              % first["label"])
        exit_code = 0
        return
    except (AutomationError, OSError) as err:
        print("[smoke] FAILED: %s" % err, file=sys.stderr)
    finally:
        if app.poll() is None:
            app.send_signal(signal.SIGTERM)
            try:
                app.wait(timeout=10)
            except subprocess.TimeoutExpired:
                app.kill()
                app.wait(timeout=5)
        output = app.stdout.read() if app.stdout else ""
        tail = "\n".join(output.splitlines()[-15:])
        if tail.strip():
            print("[smoke] app log tail:\n%s" % tail)
        if client is not None:
            client.sock.close()
        shutil.rmtree(workdir, ignore_errors=True)
        if exit_code != 0:
            print("[smoke] scenario failed", file=sys.stderr)
        else:
            print("[smoke] scenario passed")
    sys.exit(exit_code)


if __name__ == "__main__":
    main()

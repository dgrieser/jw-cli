#!/usr/bin/env python3
"""Download every picture jw-cli reaches, in one language, with its metadata.

Walks the trees with the jw command alone: every listing names, on each row,
the command that opens it ("command" in its JSON), so the script follows the
rows that lead further down and adds the picture flags to the rest:

  bible/      jw bible books   -> jw bible gallery <n>
  library/    jw library       -> jw library <path> ... -> jw article <docid>
  media/      jw media browse  -> jw media browse <key> ... -> jw media info <LANK>
  site/       jw site          -> jw site <path> ... -> jw article <url>
              (not by default: jw.org's bot protection turns most of it away)

Each item with pictures gets a folder with them and the metadata.json jw
writes (caption, description, credit, size, verses, the text they
illustrate). With JW_SERVER (and JW_SERVER_KEY) set, jw runs everything on
that jw serve, drawing on its cache; the pictures are downloaded here.

Stop it at any time (Ctrl-C, or kill): it stops at once, and the next run
with the same --out carries on. What is finished is noted in .done in the
output folder: each item, and each listing whose items are all finished, so
the next run neither downloads nor lists them again. An item that was
stopped halfway is done again; jw resumes a picture it was downloading.
--refresh lists everything again, for what was added since (finished items
are still skipped).

  ./jw-pictures.py --lang de --out bilder [--only bible,library,media] [--limit N]
"""
import argparse
import json
import os
import re
import shlex
import signal
import subprocess
import sys
import threading
from concurrent.futures import ThreadPoolExecutor, wait

WORKERS = 4  # be gentle: wol.jw.org is read for anything not yet cached

# commands that list further rows, and what each part starts from
BRANCHES = ("jw library", "jw media browse", "jw site", "jw bible books")
ROOTS = {
    "bible": "jw bible books",
    "library": "jw library",
    "media": "jw media browse",
    "site": "jw site",
}


class Stopped(Exception):
    pass


class Runner:
    """Runs jw, and stops every jw it runs at once when asked to."""

    def __init__(self, lang):
        self.lang = lang
        self.stop = threading.Event()
        self.lock = threading.Lock()
        self.running = set()

    def jw(self, command, *extra):
        """Runs a jw command line as a listing names it: (exit code, stdout,
        stderr)."""
        args = shlex.split(command)
        if args[:1] != ["jw"]:
            raise ValueError(f"not a jw command: {command}")
        if self.stop.is_set():
            raise Stopped()
        # a process group of its own: Ctrl-C reaches the script, which stops it
        p = subprocess.Popen(args + ["-l", self.lang, *extra], stdout=subprocess.PIPE,
                             stderr=subprocess.PIPE, text=True, start_new_session=True)
        with self.lock:
            self.running.add(p)
        try:
            out, err = p.communicate()
        finally:
            with self.lock:
                self.running.discard(p)
        if self.stop.is_set():
            raise Stopped()
        return p.returncode, out, err

    def halt(self, *_):
        if self.stop.is_set():
            return
        self.stop.set()
        print("\nstopping; run it again to carry on", file=sys.stderr, flush=True)
        with self.lock:
            for p in self.running:
                try:
                    os.killpg(p.pid, signal.SIGTERM)
                except ProcessLookupError:
                    pass


class Done:
    """What is finished, kept in a file for the next run: one command a line,
    written as soon as it is finished."""

    def __init__(self, out):
        self.path = os.path.join(out, ".done")
        self.lock = threading.Lock()
        try:
            with open(self.path, encoding="utf-8") as f:
                self.cmds = set(f.read().splitlines())
        except FileNotFoundError:
            self.cmds = set()
        self.file = open(self.path, "a", encoding="utf-8")

    def __contains__(self, cmd):
        return cmd in self.cmds

    def add(self, cmd):
        with self.lock:
            self.cmds.add(cmd)
            self.file.write(cmd + "\n")
            self.file.flush()


def safe(name):
    """A path part out of a title or key: no slashes, no oddities."""
    return re.sub(r"[^\w.\- ]+", "_", name or "").strip()[:80] or "_"


def last_line(text):
    lines = (text or "").strip().splitlines()
    return lines[-1] if lines else "failed"


class Walk:
    def __init__(self, out, run, done, pool, limit, refresh):
        self.out, self.run, self.done, self.pool = out, run, done, pool
        self.limit, self.refresh = limit, refresh
        self.started = 0
        self.seen = set()

    def branch(self, cmd, trail):
        """Walks one listing: its items in parallel, the listings below it one
        after the other. True when everything below it is finished, which is
        then noted, so the next run skips it whole."""
        if cmd in self.done and not self.refresh:
            return True
        code, out, err = self.run.jw(cmd, "-o", "json")
        if code:
            print(f"{cmd}: {last_line(err)}", file=sys.stderr)
            return False
        rows = json.loads(out)
        rows = rows if isinstance(rows, list) else rows.get("items") or []
        complete, futures = True, []
        for row in rows:
            sub = row.get("command")
            if not sub or sub in self.seen:
                continue
            self.seen.add(sub)
            title = row.get("title") or row.get("name") or ""
            if sub.startswith(BRANCHES):
                complete &= self.branch(sub, trail + (safe(title),))
                continue
            if sub in self.done:
                continue
            if self.limit and self.started >= self.limit:
                complete = False
                break
            self.started += 1
            futures.append(self.pool.submit(self.item, sub, title, trail))
        wait(futures)
        for f in futures:
            if f.exception() is not None:
                raise f.exception()
            complete &= f.result()
        if complete and rows:
            self.done.add(cmd)
        return complete

    def item(self, cmd, title, trail):
        """Downloads the pictures of one row's command, with their metadata.
        True when finished, pictures or none."""
        # the folder is named after what the command opens: docid, LANK, book
        stem = shlex.split(cmd)[-1]
        if stem.startswith("http"):
            stem = stem.rstrip("/").rsplit("/", 1)[-1]
        if cmd.startswith("jw bible gallery"):
            stem = f"{int(stem):02d} {title}"
        folder = os.path.join(self.out, *trail, safe(stem))
        os.makedirs(folder, exist_ok=True)
        try:
            code, _, err = self.run.jw(cmd, "--download-images", "--image-meta", "-o", "json",
                                       "-d", folder, "-f", os.path.join(folder, "metadata.json"))
        except Stopped:
            return False
        finally:
            if os.path.isdir(folder) and not os.listdir(folder):
                os.rmdir(folder)  # nothing to keep: no pictures, or it failed
        if code:
            err = last_line(err)
            # an item without pictures is finished; any other failure is tried again
            if not any(s in err for s in ("no pictures", "keine Bilder", "no gallery")):
                print(f"{cmd}: {err}", file=sys.stderr)
                return False
        else:
            print(f"      {folder}", flush=True)
        self.done.add(cmd)
        return True


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--lang", default="de")
    ap.add_argument("--out", default="pictures")
    ap.add_argument("--only", default="bible,library,media",
                    help="the parts to walk: " + ",".join(ROOTS))
    ap.add_argument("--limit", type=int, default=0,
                    help="at most this many items this run (to try it out)")
    ap.add_argument("--refresh", action="store_true",
                    help="list finished listings again, for what was added since")
    a = ap.parse_args()
    parts = a.only.split(",")
    for part in parts:
        if part not in ROOTS:
            sys.exit(f"unknown part {part!r}; one of " + ",".join(ROOTS))
    os.makedirs(a.out, exist_ok=True)
    run = Runner(a.lang)
    signal.signal(signal.SIGINT, run.halt)
    signal.signal(signal.SIGTERM, run.halt)
    with ThreadPoolExecutor(WORKERS) as pool:
        walk = Walk(a.out, run, Done(a.out), pool, a.limit, a.refresh)
        try:
            for part in parts:
                walk.branch(ROOTS[part], (part,))
        except Stopped:
            pass
    if run.stop.is_set():
        sys.exit(130)


if __name__ == "__main__":
    main()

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
illustrate). Every item done is noted in .done in the output folder, so an
interrupted run picks up where it stopped. With JW_SERVER (and
JW_SERVER_KEY) set, jw runs everything on that jw serve, drawing on its
cache; the pictures are downloaded here.

  ./jw-pictures.py --lang de --out bilder [--only bible,library,media] [--limit N]
"""
import argparse
import itertools
import json
import os
import re
import shlex
import subprocess
import sys
import threading
from concurrent.futures import ThreadPoolExecutor

WORKERS = 4  # be gentle: wol.jw.org is read for anything not yet cached

# commands that list further rows, and what each part starts from
BRANCHES = ("jw library", "jw media browse", "jw site")
ROOTS = {
    "bible": "jw bible books",
    "library": "jw library",
    "media": "jw media browse",
    "site": "jw site",
}


def safe(name):
    """A path part out of a title or key: no slashes, no oddities."""
    return re.sub(r"[^\w.\- ]+", "_", name or "").strip()[:80] or "_"


def jw(command, lang, *extra):
    """Runs a jw command line as a listing names it, in lang."""
    args = shlex.split(command)
    if args[:1] != ["jw"]:
        raise ValueError(f"not a jw command: {command}")
    return subprocess.run(args + ["-l", lang, *extra],
                          capture_output=True, text=True)


def listing(command, lang):
    """The rows of a listing; bible books come as a bare list."""
    r = jw(command, lang, "-o", "json")
    if r.returncode:
        raise RuntimeError(last_line(r.stderr))
    out = json.loads(r.stdout)
    return out if isinstance(out, list) else out.get("items") or []


def last_line(text):
    lines = (text or "").strip().splitlines()
    return lines[-1] if lines else "failed"


def walk(command, lang, trail, seen):
    """Yields (folder trail, command) for every row below command that opens
    something with pictures."""
    try:
        rows = listing(command, lang)
    except Exception as e:
        print(f"{command}: {e}", file=sys.stderr)
        return
    for row in rows:
        cmd = row.get("command")
        if not cmd or cmd in seen:
            continue
        seen.add(cmd)
        title = row.get("title") or row.get("name") or ""
        if cmd.startswith(BRANCHES):
            yield from walk(cmd, lang, trail + (safe(title),), seen)
        else:
            yield trail, cmd, title


class Done:
    """The commands already done, kept in a file for the next run."""

    def __init__(self, out):
        self.path = os.path.join(out, ".done")
        self.lock = threading.Lock()
        try:
            with open(self.path, encoding="utf-8") as f:
                self.cmds = set(f.read().splitlines())
        except FileNotFoundError:
            self.cmds = set()

    def __contains__(self, cmd):
        return cmd in self.cmds

    def add(self, cmd):
        with self.lock:
            self.cmds.add(cmd)
            with open(self.path, "a", encoding="utf-8") as f:
                f.write(cmd + "\n")


def pictures(out, lang, done, item):
    """Downloads the pictures of one row's command, with their metadata."""
    trail, cmd, title = item
    if cmd in done:
        return
    # the folder is named after what the command opens: docid, LANK, book
    stem = shlex.split(cmd)[-1]
    if stem.startswith("http"):
        stem = stem.rstrip("/").rsplit("/", 1)[-1]
    if cmd.startswith("jw bible gallery"):
        stem = f"{int(stem):02d} {title}"
    folder = os.path.join(out, *trail, safe(stem))
    os.makedirs(folder, exist_ok=True)
    r = jw(cmd, lang, "--download-images", "--image-meta", "-o", "json",
           "-d", folder, "-f", os.path.join(folder, "metadata.json"))
    if not os.listdir(folder):
        os.rmdir(folder)  # nothing to keep: no pictures, or it failed
    if r.returncode:
        err = last_line(r.stderr)
        # an item without pictures is done; any other failure is tried again
        if not any(s in err for s in ("no pictures", "keine Bilder", "no gallery")):
            print(f"{cmd}: {err}", file=sys.stderr)
            return
    else:
        print(f"      {folder}", flush=True)
    done.add(cmd)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--lang", default="de")
    ap.add_argument("--out", default="pictures")
    ap.add_argument("--only", default="bible,library,media",
                    help="the parts to walk: " + ",".join(ROOTS))
    ap.add_argument("--limit", type=int, default=0,
                    help="at most this many items a part (to try it out)")
    a = ap.parse_args()
    os.makedirs(a.out, exist_ok=True)
    done, seen = Done(a.out), set()
    for part in a.only.split(","):
        if part not in ROOTS:
            sys.exit(f"unknown part {part!r}; one of " + ",".join(ROOTS))
        items = walk(ROOTS[part], a.lang, (part,), seen)
        if a.limit:
            items = itertools.islice(items, a.limit)
        with ThreadPoolExecutor(WORKERS) as pool:
            list(pool.map(lambda item: pictures(a.out, a.lang, done, item), items))


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Download every picture jw-cli reaches, in one language, with its metadata.

Walks three trees through a jw serve's JSON API (and its jw command, which
JW_SERVER sends to the same server):
  bible/      the study bible's media gallery, book by book
  library/    every document of the wol library (the publications)
  media/      the pictures of every video and recording

Each folder gets the pictures and a metadata.json listing them with
caption, description, credit, size, verses and the text they illustrate.
A folder that already has its metadata.json is skipped, so an interrupted
run picks up where it stopped.

  export JW_SERVER=https://jw.example.org JW_SERVER_KEY=jw_...
  ./jw-pictures.py --lang de --out bilder [--only bible,library,media] [--limit N]
"""
import argparse
import itertools
import json
import mimetypes
import os
import re
import subprocess
import sys
import urllib.parse
import urllib.request
from concurrent.futures import ThreadPoolExecutor

SERVER = os.environ["JW_SERVER"].rstrip("/")
KEY = os.environ["JW_SERVER_KEY"]
WORKERS = 4  # be gentle: the server reads wol.jw.org for what it has not cached


def api(path, **params):
    url = f"{SERVER}/api/v1/{path}?" + urllib.parse.urlencode(params)
    req = urllib.request.Request(url, headers={"Authorization": f"Bearer {KEY}"})
    with urllib.request.urlopen(req, timeout=600) as r:
        return json.load(r)


def safe(name):
    """A path part out of a title or path: no slashes, no oddities."""
    return re.sub(r"[^\w.\- ]+", "_", name).strip()[:80] or "_"


def download(url, folder, stem):
    """Saves url into folder as stem.<extension the server names>."""
    req = urllib.request.Request(url, headers={"User-Agent": "jw-pictures"})
    with urllib.request.urlopen(req, timeout=300) as r:
        ext = mimetypes.guess_extension(r.headers.get_content_type()) or ".jpg"
        path = os.path.join(folder, stem + ext)
        with open(path, "wb") as f:
            f.write(r.read())
    return os.path.basename(path)


def save(folder, pictures):
    """Downloads pictures ({"url": ..., the rest metadata}) into folder,
    then writes metadata.json. Nothing at all for no pictures."""
    if not pictures or os.path.exists(os.path.join(folder, "metadata.json")):
        return
    os.makedirs(folder, exist_ok=True)
    for i, p in enumerate(pictures, 1):
        try:
            p["file"] = download(p["url"], folder, f"{i:03d}")
        except Exception as e:  # one picture failing keeps the rest
            p["error"] = str(e)
    with open(os.path.join(folder, "metadata.json"), "w", encoding="utf-8") as f:
        json.dump(pictures, f, ensure_ascii=False, indent=2)
    print(f"{len(pictures):4d}  {folder}", flush=True)


def bible(lang, out):
    """The galleries through the CLI, which reads every picture's page for
    its explanation, credit and verses; not every book has one."""
    for book in range(1, 67):
        folder = os.path.join(out, "bible", f"{book:02d}")
        meta = os.path.join(folder, "metadata.json")
        if os.path.exists(meta):
            continue
        os.makedirs(folder, exist_ok=True)
        r = subprocess.run(["jw", "bible", "gallery", str(book), "-l", lang,
                            "--download-images", "--image-meta", "-o", "json",
                            "-d", folder, "-f", meta],
                           stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
        if r.returncode:
            if not os.listdir(folder):
                os.rmdir(folder)
            print(f"book {book}: {r.stderr.strip().splitlines()[-1]}", file=sys.stderr)
            continue
        print(f"      {folder}", flush=True)


def library_docs(lang, kind="library", path="", trail=(), seen=None):
    """Yields (folder trail, docid) for every document below a library page."""
    seen = seen if seen is not None else set()
    if (kind, path) in seen:
        return
    seen.add((kind, path))
    try:
        page = api(f"pub/{kind}/{path}".rstrip("/"), lang=lang)
    except Exception as e:
        print(f"{kind}/{path}: {e}", file=sys.stderr)
        return
    for tab in page.get("tabs") or []:
        if not tab.get("selected"):
            yield from library_docs(lang, "library", tab["path"], trail, seen)
    for g in page.get("groups") or []:
        for c in g.get("cards") or []:
            here = trail + (safe(c.get("title", "")),)
            if c["kind"] in ("library", "publication") and c.get("path"):
                yield from library_docs(lang, c["kind"], c["path"], here, seen)
            elif c["kind"] == "document" and c.get("docid"):
                yield trail, c["docid"]


def library(lang, out, limit):
    def one(item):
        trail, docid = item
        folder = os.path.join(out, "library", *trail, str(docid))
        if os.path.exists(os.path.join(folder, "metadata.json")):
            return
        try:
            art = api("article", target=docid, lang=lang)
        except Exception as e:
            print(f"{docid}: {e}", file=sys.stderr)
            return
        pictures = [dict(img, document=art.get("title"), docid=docid) for img in art.get("images") or []]
        save(folder, pictures)

    docs = library_docs(lang)
    if limit:
        docs = itertools.islice(docs, limit)
    with ThreadPoolExecutor(WORKERS) as pool:
        list(pool.map(one, docs))


def media(lang, out, limit):
    seen, queue, done = set(), [c["key"] for c in api("media/categories", lang=lang)], 0
    while queue:
        key = queue.pop(0)
        if key in seen:
            continue
        seen.add(key)
        try:
            cat = api(f"media/categories/{key}", lang=lang)
        except Exception as e:
            print(f"{key}: {e}", file=sys.stderr)
            continue
        cat = cat.get("category", cat)
        for sub in cat.get("subcategories") or []:
            queue.append(sub["key"])
        for m in cat.get("media") or []:
            if m["lank"] in seen:
                continue
            seen.add(m["lank"])
            # the largest of each shape, as jw media info --images lists them
            pictures = []
            for shape, sizes in sorted((m.get("images") or {}).items()):
                for size in ("xl", "lg", "md", "sm", "xs"):
                    if sizes.get(size):
                        pictures.append({"url": sizes[size], "shape": shape, "size": size,
                                         "title": m.get("title"), "description": m.get("description"),
                                         "lank": m["lank"]})
                        break
            save(os.path.join(out, "media", safe(key), safe(m["lank"])), pictures)
            done += 1
            if limit and done >= limit:
                return


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--lang", default="de")
    ap.add_argument("--out", default="pictures")
    ap.add_argument("--only", default="bible,library,media")
    ap.add_argument("--limit", type=int, default=0, help="at most this many documents and media items (to try it out)")
    a = ap.parse_args()
    parts = a.only.split(",")
    if "bible" in parts:
        bible(a.lang, a.out)
    if "library" in parts:
        library(a.lang, a.out, a.limit)
    if "media" in parts:
        media(a.lang, a.out, a.limit)


if __name__ == "__main__":
    main()

# jw-cli

`jw` is a command-line client for the **public** (no-login) content of
[jw.org](https://www.jw.org) and the
[Watchtower Online Library](https://wol.jw.org) (wol.jw.org):

- **Search** everything — articles, publications, videos, audio, bible hits —
  via the jw.org unified search *and* the wol library search with its special
  syntax (scripture-citation search `(Matthew 24:14)`, wildcards, `&`/`|`).
- **Read** articles and bible text as **Markdown** (default), **HTML**, plain
  **text**, or **JSON**.
- **Bible study material**: study notes, cross references (with full verse
  text), verse media (full-size images with caption, explanation and credit,
  clips), and Research Guide references with excerpts and article links.
- **Download** videos (quality selection), audio, publications (PDF, EPUB,
  JWPUB, MP3, ...), subtitles, and article/verse images.
- **Interactive TUI** for navigating search results and the media library.
- **Web server** (`jw serve`): the same features as a browsable web site and a
  JSON API under `/api/v1`.
- **Remote mode** (`jw --server URL`): run any command on a `jw serve`, drawing
  on its cache, with the output exactly as a local run prints it.
- **Proxies** (`jw proxy`): machines in other networks fetch for a `jw serve`
  that jw.org turns away (a bot protection's challenge), set up with one
  command and managed on the server's admin page; see
  [Proxies](#proxies-jw-proxy).

## Build

```sh
make build          # ./jw, reports dev+<commit>[-dirty]; VERSION=v1.2.3 to override
make install        # into $GOBIN
```

Requires Go 1.25+. Tests use recorded fixtures, so no network access is needed.

Development targets (`make help` lists them all):

```sh
make test           # go test ./...
make test-race      # with the race detector
make cover          # coverage.out + coverage.html
make fmt            # gofmt + goimports
make lint           # golangci-lint, includes the modernize suite
make modernize-fix  # apply modern-Go rewrites in place
make check          # fmt-check + vet + lint + test-race (what CI runs)
make snapshot       # local goreleaser build of all release artifacts
```

golangci-lint and goreleaser are used from `$PATH` when present, otherwise
fetched at pinned versions via `go run`; `make tools` installs them.

## Global flags

| Flag | Meaning |
|---|---|
| `-l, --lang` | Content language: JW symbol (`X`), ISO code (`de`), or BCP-47 (`de-AT`). Defaults to `$JW_LANG`, else the system locale (`LC_ALL`/`LC_MESSAGES`/`LANG`), mapped to the closest available content language. Also selects the language of jw-cli's own labels and dates — see below. |
| `-o, --output` | Output format: `markdown` (default), `raw`, `html`, `text`, or `json`. `json` emits the underlying data model of any command. |
| `-f, --file` | Write output to a file instead of stdout. |
| `--no-color` | Render markdown without ANSI colors (also honors `NO_COLOR`). |
| `--no-urls` | Leave links and URLs out of the output. Link text stays in the sentence, an image becomes `[image: alt]`, and result listings drop their link line. `-o json` is unaffected. |
| `-v, --verbose` | Log HTTP requests to stderr. |
| `--server` | Run the command on a `jw serve` at this address instead of here (`$JW_SERVER`); see [Remote mode](#remote-mode-jw---server). |
| `--version` | Print the version, commit, build date, Go version, and platform. Released binaries report their tag (`v1.2.3`); local builds report `dev+<commit>` plus `-dirty` for an uncommitted tree. |

### Output language

The headings, labels, hints and dates jw-cli prints follow `-l|--lang`, so an
article is not framed in English. `export JW_LANG=de` sets the language for
every command without touching the system locale; `-l` still wins for one run. German and English are translated; every other
language keeps its own content inside an English frame.

```sh
jw dailytext -l de     # "# Tagestext, Montag, 3. August 2026"
jw dailytext -l E      # "# Daily text, Monday, August 3, 2026"
jw dailytext -l F      # French content, English frame
```

Translations live in `internal/i18n`: one `Messages` struct, one catalog file per
language. Adding a message is a compile error until every language carries it,
and a test rejects an empty translation or one whose format verbs drifted from
English. `GLAMOUR_STYLE` and the command help (`--help`) stay English.

### Markdown on the terminal

With the default `-o markdown`, article, Bible, and media output is styled for
the terminal — headings, lists, emphasis, and quotes get colors, and paragraphs
are wrapped to the terminal width.

Links are rendered as OSC 8 hyperlinks on their own text, so a Bible text reads
as prose instead of being broken up by URLs: the verse numbers and footnote
markers in `jw bible read` are clickable, the target stays out of the way. A URL
that is its own text (`jw media info` file lists) still shows in full. In a
terminal without hyperlink support the text simply is not clickable — use
`-o raw` there if you need the targets.

On a terminal, a command's output is framed by one blank line above and below so
it stands off from the shell prompt. The frame is opened once per run, not per
line, and a pipe, a redirect, `-f|--file` and `-o raw` get the bytes unchanged.

Result listings are plain reports, not markdown, so glamour never touches them
— but the search APIs return titles, snippets and passages as HTML fragments,
and those are rendered: the tags and entities are resolved, and on a terminal
the parts of a row are told apart with ANSI. The index, the publication line and
the link are dim, the title is bold, the passage under a result sits behind a
quote bar, and what the search matched is highlighted inside it — wol marks its
hits in the document, and that mark is what is painted. The title carries the
result's target as an OSC 8 hyperlink, the same way a document's links are
rendered, so a listing spends no line on spelling URLs out. Long lines are
wrapped to the listing's indent. A result's kind (`article`, `video`,
`category`, ...) is in `-o json` but is not printed: it repeats itself down a
whole listing, and a duration or a file size already says what a row is.

The styling is terminal-only. Redirect, pipe, `-f|--file`, `-o raw` or
`--no-color` and a listing is byte for byte the plain report it always was, each
result on its own line and ready to grep — the quote bar included, and the link
back on a line of its own, since there is nothing to click. In a terminal
without OSC 8 support the title simply is not clickable; `jw open <n>` prints
the target of any result, and `--no-color` puts the URLs back in the listing.

The markdown is written verbatim whenever styling would get in the way:

```sh
jw article 1102025912 -o raw                 # never styled, even on a terminal
jw article 1102025912 -f out.md              # -f|--file always writes raw markdown
jw article 1102025912 | pandoc -f markdown   # a pipe is not a terminal: raw
jw article 1102025912 --no-color             # styled layout, no colors
jw bible cited "Jer 31:15" --no-color        # a listing: plain, URLs spelled out
```

The color scheme follows the terminal background. Override it with
`GLAMOUR_STYLE` (`dark`, `light`, `ascii`, `notty`, `dracula`, `tokyo-night`,
`pink`), which also skips the background-color query:

```sh
GLAMOUR_STYLE=light jw dailytext
```

### Output without URLs

`--no-urls` strips every target from the rendered output while keeping the words
that carried it. It applies to `markdown`, `raw`, `html`, and `text`:

- a link becomes its own text, so a Bible citation still reads as a citation;
- an image becomes `[image: alt]`, or is dropped when it has no alt text;
- an image listing keeps its metadata — caption, alt text, credit, size — and
  falls back to `Image <n>` where a picture says nothing about itself, so a URL
  is never printed as a title;
- result listings print title and snippet with no target at all, neither on the
  title nor on a line of its own — the result index still drives
  `jw show|open|download <n>`;
- `jw media info` lists the renditions without their file URLs.

`-o json` is deliberately untouched: it is the data model the other commands
read back, so `jw show`, `jw open` and `jw download` keep working off it. `jw
open` also still prints the link it was asked for.

```sh
jw bible read "John 3:16" --no-urls          # prose, no footnote targets
jw article 1102025912 --no-urls -o raw       # markdown without links or images
jw search --no-urls Schöpfung                # listing without link lines
```

## Commands

### Search

```sh
jw search kingdom of god                      # jw.org unified search
jw search -t videos -s newest creation        # facet + sort
jw search -n 25 -p 2 jehovah                  # pagination
jw search -e wol '(Matthew 24:14)'            # all articles citing that verse
jw search -e wol 'faith & works' --scope sen  # wol AND-search, sentence scope
jw search -e wol '(Mt 24:14)' --exclude bi,dx # without bibles and indexes
jw search -i bible study                      # interactive TUI
```

`-n` is the jw.org page size, 1 to 36: jw.org answers a larger one with
HTTP 400, so it is refused up front. wol serves pages of 40 and takes no page
size, so `-n` does not apply to `-e wol`; page with `-p`. An all-types search
(`-t all`, the default) comes back grouped by type on its first page, which
jw.org sizes itself — the header then names the page only — and its later
pages are flat and start over from the first results; the interactive browser
lists a result once, on the page it first came on.

The wol engine covers every publication category by default. Which categories a
search covers is controlled by three mutually exclusive flags, also available on
`jw bible cited`:

| Flag | Meaning |
| --- | --- |
| `--all` | every category, bibles and indexes included |
| `--include w,g` | only these categories |
| `--exclude bi,dx` | every category except these |

`jw bible cited` reads every result page and prints one listing; `jw search`
pages with `-p`.

A citation search matches wherever a verse is *named*, and much of the library
names verses without saying anything about them: reading schedules, scripture
indexes, school programmes, the headline over a workbook section. `jw bible
cited` leaves those out, passage by passage — a workbook that heads its section
with the reference and then asks a question about it keeps the question — and
drops a result left with nothing to say, so its count is what it prints. The
test is what remains once the reference itself is taken out of a passage:
under eight words, it was naming the verse rather than discussing it. It needs
the real passage to judge, so `--no-excerpts` shows everything unfiltered, and
`jw search` is never filtered — a search is asked for matches and should report
the matches it found.

wol has no videos, so `jw bible cited` also asks the jw.org search for the
videos quoting the verse — talks, morning worship, demonstrations — which it
finds through their transcripts. Each comes with the transcript passage quoting
the verse and is sorted in among the publications by the day it was first
published, which its line shows. A publication line names its year only, so a
video counts as newer than a publication of the same year from July on; one
whose date cannot be read, and every video of an `-s occ` listing, closes the
listing. A video that shows no transcript passage and names no verse in its
title (a song matched by its theme text) is left out.

The search's passage is a few lines of the subtitles that stop where the verse
is named, before anything is said about it. With excerpts on, each video's
subtitles are read (through the cache, like every page) and the passage is
found in them word for word. It is widened to the paragraphs it belongs to and
then to whole paragraphs before and after, until at least 150 words of context
stand on each side: the reading of the verse and what the speaker makes of it.
The reference is marked where it is said. A video found only by the verse in
its title has no passage; its excerpt is where its subtitles first say the
verse — or, for a talk whose theme the verse is and whose subtitles never say
it, how the talk opens: whole paragraphs from the start, as many words as a
passage gets with its context. A video without subtitles, or whose subtitles
do not hold the passage, keeps the search's passage. The same talk published
again the same day under its title and a parenthetical — "(mit
Audiodeskription)", with no subtitles and so nothing to show of its own — is
listed once.

`--no-videos` leaves the videos out altogether, and so does `--include`, which
names the publications to cover.

A listing says what it could not include: a video search that failed, and the
results whose documents could not be read this time — those keep wol's teaser
and are left unjudged — are noted under it (`notes` in `-o json`), so a listing
missing something never reads as complete.

For the wol engine both commands then read each result's document and print the
passage the hit sits in — the paragraph, list item or table, whole — instead of
wol's teaser, which is cut mid-sentence. That is one request per result, run
eight at a time and cached, so a repeated search costs nothing.
`--no-excerpts` skips it and keeps the teasers.

The codes are wol's own, from its "refine search" sidebar: `bi` bibles, `dx`
indexes, `w` Watchtower, `g` Awake!, `it` Insight, `bk` books, `bklt`/`brch`
brochures, `mwb` workbooks, `es` daily texts, `yb` yearbooks, `web` jw.org
pages. Which of them a language offers differs; an unknown code is rejected with
the list the language actually has.

Every listing is numbered and cached, so follow-up commands take an index:

```sh
jw show 3        # render result 3 (article text, media details, ...)
jw open 3        # print its link (-b opens the browser)
jw download 3    # download it (video/audio/file, a publication's files)
```

`jw download <n>` on a publication or an article a jw.org search found
downloads the files pub-media has for it — the key of the row (`pub-lmd`,
`pi-wp_202005`, `pa-2016330`) says which; `-F` narrows them down to a format.
After `jw show <n>` on a video, the numbers are its files.

### Bible

```sh
jw bible read Matthew 24:14
jw bible read "mt 24:3-14" -o text           # abbreviations, ranges
jw bible read "Pr 8:8, 9"                    # single verses
jw bible read "Pr 8-9"                       # whole chapters
jw bible read "Pr 8:30-9:6"                  # across a chapter boundary
jw bible read "Jude 3-5"                     # one-chapter books: verses alone; "Jude" is all of it
jw bible read "Joh 3:16; Ro 5:8"             # multiple references
jw bible read "Psalm 83" --bible nwt         # other editions: nwt, Rbi8, int, ...
jw bible read "Joh 3:16" --bible-all         # every edition of the language, compared
jw bible read John 3:16 --unfold 1           # verse + study notes + its references
jw bible read -l de "Matthäus 24:14"         # localized book names
jw bible read "Ge 1" --no-outlines           # without the book outline's headings
jw bible notes John 3:16                     # study notes (nwtsty)
jw bible xrefs John 3:16 -r                  # cross references + full text, each headed
jw bible media John 3:16                     # verse images/clips w/ captions, credits
jw bible media John 3:16 --download-images -q 240p  # a clip saves its whole video: in this quality
jw bible research John 3:16 -x               # research guide + excerpts (a failed one says why)
jw bible intro Genesis                       # facts, noteworthy facts or transcript, video
jw bible intro Mt --download -q 480p         # the introduction's video
jw bible outline Genesis                     # outline of contents (overview for Mt-Acts)
jw bible gallery Matthew                     # media gallery by chapter; --download-images
jw bible content Genesis 3                   # what si, the highlights, the handbook, Insight say on it
jw bible cited "Jer 31:15"                   # publications citing that verse
jw bible cited "Mt 24:14" --include w,g      # only Watchtower and Awake!
jw bible cited "Jer 31:15; Mt 2:18"          # either verse, every page
jw bible cited "Jer 31:15" --no-excerpts     # teasers only, no document reads
jw bible cited "Jas 5:19" --no-videos        # publications only, no videos
jw bible books                               # book numbers/names
```

### Articles

```sh
jw article 1102025912                        # by MEPS document id (via wol)
jw article https://wol.jw.org/en/wol/d/r1/lp-e/1102025912
jw article <url> --refs                      # bible verses cited in the article
jw article <url> --images                    # list its pictures (then: jw download 2)
jw article <url> --image-meta                # ... with verses and the text they illustrate
jw article <url> --download-images -d pics/
```

### Pictures

Every command that shows something with pictures takes the same flags for
them, in place of its usual output:

| Flag | Meaning |
|---|---|
| `--images` | List the pictures, numbered: `jw show <n>` spells one out, `jw download <n>` saves it. |
| `--image-meta` | List them with everything known about them (below). |
| `--download-images` | Download all of them, with `-d, --dir` for the target; with `--image-meta`, their listing follows. |

| Command | Pictures |
|---|---|
| `jw article`, `jw dailytext`, `jw meetings` (and its parts) | the document's illustrations |
| `jw bible read <ref>`, `jw bible media <ref>` | the study bible's pictures and clips on the verses |
| `jw bible gallery <book>` | the book's media gallery (it lists them without a flag) |
| `jw media info <LANK>` | a video's or recording's pictures: the largest of each shape |
| `jw show <n>` | those of an article, video or recording of the last listing |

Both sites serve their pictures with EXIF/IPTC stripped, so nothing about one
is readable from the file itself. Everything that is known about one is
written down in the pages around it, and that is what jw-cli collects:

- **caption** and **alt text** from the figure (jw.org keeps them in the
  `data-img-att-alt`/`figcaption` markup of a responsive image, wol on the
  `<img>` tag);
- the **credit line** the sites print beside a picture (`.imgCredit`), e.g.
  `© www.BibleLandPictures.com/Alamy`;
- the **pixel size**, where the markup states it;
- the **verses** it goes with: a verse picture's own verse and those its
  gallery page relates it to or its explanation cites; a document picture's,
  those cited in its caption and in the text it illustrates;
- the **text it illustrates**: the paragraph its caption points to ("See
  paragraph 3", in any language, where the document numbers its paragraphs),
  else the paragraphs before and after it; a verse picture's verse. A picture
  that says nothing about itself is named by the start of it.

`--images` prints the caption, description, alt text, credit and size;
`--image-meta` adds the caption where the title is something else, the verses
and the start of the text it illustrates; `jw show <n>` prints all of it.

A study-bible verse picture keeps its explanation, its credit and its related
verses on the gallery page its thumbnail links to, so verse pictures and
`jw bible gallery --image-meta` read that page as well (cached) and use the
full-size rendition instead of the thumbnail. Failing to reach it costs the
extra words, not the entry; `jw bible gallery` says so, and fails after
downloading, so that it can be run again. A verse's clip is listed as the video it plays a
stretch of: its poster is the picture, the video is what `--download-images`
(in the quality `-q` names) and `jw download` save.

The metadata is printed with `--no-urls` too: the flag hides where a picture is,
not what it shows. `-o json` carries it as the `image` object of a result
(`verses`, `context` among its fields) and on `images[]` of an article.
With `--download-images`, each row names the file it was saved as (`file`,
next to the listing that `-f` writes into the same folder, as `jw pictures`
does), so a picture's metadata is found by its file and the other way round:

```sh
jq -r '.items[] | select(.file) | "\(.file)\t\(.image.caption // .title)"' metadata.json
```

```sh
jw article 1102025912 --images               # caption, alt text, credit, size
jw meetings weekend --image-meta             # + the verses and the paragraph each illustrates
jw bible read "Luke 2" --image-meta          # the chapter's pictures, with their verses
jw media info pub-jwb-144_1_VIDEO --images   # a program's thumbnails and covers
jw show 1                                    # all of it for one listed picture
```

### Media (JW Broadcasting library)

```sh
jw media browse                              # top-level categories
jw media browse VideoOnDemand                # drill into a category
jw media browse LatestVideos -n 25 -i        # interactive
jw media info pub-jwbcov_201505_1_VIDEO      # renditions of one item
jw media text pub-sjjm_1_VIDEO               # a song's lyrics
jw media text pub-osg_118_AUDIO -l de        # an original song, in German
jw media text pub-mwbv_202705_1_VIDEO        # a video's transcript
jw media text pub-sjjc_1_AUDIO --timestamps  # each line's time in the recording
```

The tree is the whole media library, not only what jw.org's video page
lists. The mediator is asked as the JW Library app asks it, which lists more
at the top (the monthly programs by year, the Governing Body updates, the
dramas and dramatic Bible readings, the convention releases, the teaching
toolbox). And some categories it lists under no parent at all — the
conventions of past years and their audio, the dramatic Bible readings, the
audio dramas, the soundtracks, the audio of the monthly programs, the
whiteboard animations — though it answers for them by key. The JW Library
media catalog (`app.jw-cdn.org/catalogs/media/{lang}.json.gz`) names every
category with its parent, so a category's subcategories are the ones the
mediator lists followed by the ones only the catalog names under it; a
category the mediator does not have at all (`LatestAudioVideo`) is made of the
catalog's list of its media (the catalog names them by their keys in its
language, `pub-jwb-144_E_1_VIDEO`, which its media items turn into LANKs). It
names that category "Latest" in every language; jw-cli names it in the
languages it speaks ("Neueste Medien"). Walking the tree from the top reaches every
medium of the catalog (5,262 in English when this was written, 4,779 before).
A catalog that cannot be read leaves the tree as the mediator lists it.

The top of the tree leaves out the app's groupings that hold nothing found
elsewhere ("All Videos", "Midweek Meeting Videos", and two more lists named
"Featured": the one video the media start page shows large, and the featured
videos of languages without a library of their own), in `jw media browse` and
on the web server alike. The featured videos of the set-top boxes are listed
as Featured's own, after its videos (one of them is in no other category).
Sections numbered alike that the source lists out of order ("Day 2", "Day 1",
"Day 3" of the convention releases, "2. Tag" in German) are put in order; ones counting down
("Monthly Programs 2026" first) stay so.
What is new (`jw new`, `/latest`) walks every top category, so a medium only
one of them holds ("Other", "Satellite", the monthly programs by year) is
found too, and so are the audio tracks pub-media has of a publication and
the mediator does not list. Such a track is dated by when its file last
changed: where the mediator lists the same key, its date counts instead, and
a track is not out before its publication's first medium (files are made
ready before a release).

A recording released in several forms comes once: the video and the audio of
a talk or a song, a song in each album it is on, a copy with audio
descriptions and its original. Forms released within four days of each other
count as released together; one that came out on its own later — the audio
of an older video, an older video described lately — is listed as a release
of its own. The latest videos on the media page leave all copies with audio
descriptions out.

Every video and audio row of a listing shows its LANK, which `jw media info`,
`jw media text` and `jw download` take. `jw open <n>` prints a row's page on
jw.org — a category's too. `jw show <n>` prints an item's details like `jw media
info`, and leaves its files numbered for `jw download <n>`; a video of a bible
book's gallery, which has no LANK, is read through its gallery page.

`jw media text` prints the words of a video or audio item, from the first of
these that has them:

- **The document the recording sings or reads.** pub-media lists, with the MP3
  of a publication's track, the jw.org document it belongs to and *markers*: the
  time each paragraph of that document starts in the recording. The document is
  read through the jw.org finder (`/finder?docid=…&wtlocale=…`), so it comes in
  the content language. For a song that is its lyrics — stanzas, choruses and
  bridge, the theme scripture, "See also", the printed edition and the lead
  sheet PDF when the page offers one. The songs of the songbook — for the
  meetings (`sjjm`), the vocals (`sjjc`), instrumental (`sjji`), sung by
  children (`pksjj`) — are the songbook's song of that number, whatever page
  the recording names. The original songs (`osg`), the children's songs
  (`pkon`) and the older songbook's recordings (`snv`) have their own pages.
- **The subtitles.** A video's WebVTT subtitles (linked by the mediator) are
  its transcript, joined into paragraphs at the pauses between sentences.
- **The machine-made subtitles.** For an item without subtitles of its own,
  pub-media may list an `AIVTT` file (only when the query names no file
  format). It is often listed before it is written, as an empty WebVTT file,
  and its link is signed for a few minutes only. So it is always tried when
  listed, and kept by its checksum rather than its link: an empty file is not
  downloaded again until pub-media lists a file with a new checksum (when its
  cached answer is renewed, or on a reload past the cache), and a link whose
  signature ran out is asked of pub-media anew. The transcript is labelled
  *automatic*.

Where the recording that times a document's lines is the one played (or a
rendition of the same length), each line carries its time: `--timestamps`
prints it. `--transcript` adds the subtitles' transcript under a song's lyrics.
`-o json` is the whole model: the document's blocks and lines (paragraph id,
start, end) and the transcript's cues.

### Publications & downloads

```sh
jw pub nwt -F PDF,EPUB                       # files of a publication
jw pub w --issue 202405                      # a Watchtower issue
jw pub nwt --booknum 40 -F MP3               # Matthew audio
jw pub w --issue 202405 --download -d out/   # download instead of listing
jw download pub-jwbcov_201505_1_VIDEO -q 720p --subtitles
jw download w --issue 202405 -F PDF
```

### The Online Library's publications

```sh
jw library                                   # the categories: Bibles, Books, Watchtower, ...
jw library all-publications/books            # the books
jw library lff                               # a publication: its parts and articles
jw library 3                                 # entry 3 of the last listing
jw show 5                                    # read article 5
jw show 5 --images                           # its pictures
```

`jw library` browses the publication tree of wol.jw.org, the same one the
web server shows under `/pub`: categories lead to publications and issues,
publications to their articles. A category or publication is opened by its
path (the same in every language), its wol.jw.org address, or its number in
the last listing; a publication whose contents wol splits over several pages
lists those parts first.

### Walking the trees from a script

Every listing — `jw library`, `jw site`, `jw media browse`, `jw search`,
`jw new`, ... — names on each row, in JSON output, the command that opens it
(`command`): `jw library <path>` and `jw site <path>` for a row that leads
further down, `jw media browse <key>` for a category, `jw media info <LANK>`
for a video or recording, `jw article <docid|url>` for a document. `jw bible
books` names `jw bible gallery <n>` for each book. A picture or file has none:
`jw download <n>` saves it. The picture flags (`--images`, `--image-meta`,
`--download-images`) can be added to any command that opens an article, a
video or a gallery, and to `jw show <n>`:

```sh
# every picture of "Enjoy Life Forever!", with its metadata
jw library lff -o json | jq -r '.items[] | select(.kind == "article") | .command' |
  while read -r cmd; do eval "$cmd --download-images --image-meta -d pics/"; done
```

Use the `command` rather than `jw show <n>` in a script: listing a row's
pictures is a listing of its own, which takes the place of the last one.

### Every picture: `jw pictures`

```sh
jw pictures -l de -d bilder                  # bible, library and media, in German
jw pictures media -n 20                      # try it: the first 20 items
jw pictures -d bilder --for 3600             # carry on for an hour (or 90m, 1h30m)
jw pictures -d bilder --until 06:00          # ... or until six in the morning
```

`jw pictures [bible|library|media|site ...]` walks the trees the way the
loop above does, following each row's `command`, and downloads the pictures
of every article, video and gallery into a folder of its own, named after
the tree (`media/Videokategorien/JW Broadcasting/Monatliche
Sendungen/pub-jwb-143_1_VIDEO`), with the `metadata.json` that
`--image-meta` lists. Without a part, `bible`, `library` and `media` are
walked; `site` is left out, jw.org's bot protection turning most of it away.
Only pictures are downloaded: of a video its thumbnails and covers, not the
video (`jw download <LANK>` saves that).

| Part | From | To |
|---|---|---|
| `bible` | `jw bible books` | `jw bible gallery <n>` |
| `library` | `jw library` | `jw article <docid>` |
| `media` | `jw media browse` | `jw media info <LANK>` |
| `site` | `jw site` | `jw article <url>` |

**It remembers.** Run it into the same folder (`-d`, default `pictures`) again
and again: the folder's journal, `.jw-pictures.jsonl`, keeps for good every
item that is done, every picture by its address, and what every listing
listed. Each line is written as soon as it is so, so a run can be stopped
(Ctrl-C) or killed at any time.

- An article or a video that is done is never asked for again, not even when
  its files were moved away. The page its pictures are from is kept next to
  them (`pages/`, gzipped; not with `--server`, which reads the pages there).
- A walk goes from the first listing to the last, over as many runs as it
  takes, and no part is walked again before every one has been to its end. The
  run after that starts the next walk, which checks every
  listing for what was added and downloads that. (What was added to a listing
  the walk has passed is found by the next walk. `--refresh` starts over at
  once; with short runs, not every time, or they never get to the end.)
- A bible book's gallery is checked in every walk too, and only its new
  pictures, and their pages, are downloaded. One the site has taken off keeps
  its file and its metadata, marked with `removedSince`: when that was noticed.
- One picture that fails does not keep the others of its item back, and only
  it is asked for again.
- The folder holds one language, and remembers which: later runs need no `-l`.
- A `.done` file of an earlier version is taken over.

**It sorts them.** Every row of a `metadata.json` says what its file is, as
`picture`, measured from the file (`width`, `height`, `bytes`):

| | |
|---|---|
| `role` | `illustration` (an article's own), `teaser` (another article's, on a page of jw.org: "You May Also Like"), `gallery` (the study bible's), `cover` (a video's or recording's) |
| `size` | by the longer side: `thumbnail` (below 300 pixels), `small` (below 800), `medium` (below 1600), `large` |
| `shape` | `square`, `landscape`, `portrait`, `panorama` (more than 2.2 times as wide as high) |

`--skip` leaves out pictures of any of them, with commas or given again:

```sh
jw pictures -d bilder --skip thumbnail,small --skip panorama
jw pictures -d bilder --skip cover           # nothing of the media library
```

A picture is left out if any of the words fits it, and only as much of it is
fetched as its pixel size takes; its row stays, with `skipped`. The choice is
the run's, not the folder's: give `--skip` every time, for a later run without
it downloads what was left out. What is downloaded already stays. Folders of an
earlier version are measured once, from the files.

Teasers are left out as if by `--skip teaser`, unless `--teasers` is given.

Square covers are saved in the largest size there is: 600 pixels, though the
library names only the one of 224. One that an earlier version saved small is
replaced, once.

**It takes its time.** Each host is asked `--rate` (5) times a second at most.
One that says it is busy (429, 503, a bot protection's page) or fails three
times in a row is left alone — for 30 seconds, then longer, up to half an
hour, or for as long as its `Retry-After` says — then tried with a single
request, and asked more slowly until it has answered well for a while. A
request is asked up to 5 times, up to 10 while the host is busy; what fails
all the same is tried once more at the end of the run and by the next runs,
less and less often. A page sent in place of a picture is never saved as one.

**It can be scheduled.** `--for` and `--until` end a run, wherever it is, as a
success; the next one carries on. A second run into the same folder ends at
once. `--quiet` writes only what failed and the summary:

```crontab
0 1 * * *  jw pictures -d /srv/bilder --until 06:00 --quiet 2>> /var/log/jw-pictures.log
```

| Exit status | Meaning |
|---|---|
| 0 | done, or `--for`, `--until` or `-n` reached |
| 1 | something failed; the next run tries it again |
| 75 | another run is at work in the folder |
| 130 | stopped (Ctrl-C, SIGTERM) |

On a terminal a status line at the bottom shows the progress: the time,
the items finished with and without pictures, the pictures saved, the
items an earlier run finished, the speed, a host left alone and where in the
trees the walk is, the folders it saves scrolling above it. Off a terminal (a
log, a service), the same line is written once a minute.
`-n` ends the run after that many items, `--workers` (4) is how many are
downloaded at once.

Each step runs as the command would on its own: with `--server` (or
`$JW_SERVER`) on that jw serve, the pictures downloaded here. The steps'
listings do not replace your last one.

### jw.org's own pages

```sh
jw site                                      # the top of jw.org, by section
jw site news/region                          # the news, by country
jw site https://www.jw.org/en/medical-library/
jw site 3                                    # section 3 of the last listing
jw show 5                                    # read page 5
```

Much of jw.org is in no publication of the Online Library and in no category
of the media library: the news, the articles of "Bible Teachings" and "About
Us" that no article series collects, the medical library, the pages of each
country, the help for the site and the apps. `jw site` browses them — and the
rest of the site with them — as jw.org's sitemap of the language lists them
(`/{locale}/sitemap.xml`): a page whose address others are below is a
section. Sections come first, each with the number of pages below it, then
the pages, newest first where they changed on different days. The sitemap
names a page by its address alone, so a page is titled after it ("Major
Earthquake Strikes Albania") until `jw show` reads it: an address without
capitals gets one on each word ("Medizinische Datenbank"), and "jw" is
written JW.

Together the three trees reach the content of both sites: the publication
tree (`jw library`, and `/pub` on the web server: wol's library, every
publication of the JW Library catalog), the media tree (`jw media browse`: every medium of the
JW Library media catalog), and the site tree (`jw site`: every page of
jw.org's sitemap). The Bible is read from wol's bibles (`jw bible`).

### Other

```sh
jw dailytext                                 # today's text (or a date)
jw meetings                                  # this week's meeting material
jw meetings midweek                          # the Life and Ministry workbook part
jw meetings weekend --date 2026-07-20        # that week's Watchtower study article
jw new                                       # what is new: media, publications, news
jw new --kind pub -n 10                      # the ten latest publications (media|pub|news)
jw languages -s german                       # language codes
jw completion bash|zsh|fish
```

`jw new` (`latest`, `whatsnew`) lists what the site published lately, newest
first, each row led by its day: jw.org's page of what is new together with the
media library's latest media (jw.org's pick of the latest videos and everything
else published in the last `--days`, default 30). Finding the media walks the
whole media category tree, a few dozen requests the first time; `--kind pub`
and `--kind news` read jw.org's page alone. The rows are numbered for `jw show`,
`jw open` and `jw download`.

`jw meetings` lists what each meeting covers and which publications it uses;
`midweek` (`mid`, `mw`) and `weekend` (`we`, `wt`) read the material itself. The
two meetings are recognized by the publication symbol wol tags them with
(`pub-mwb`, `pub-w`), not by the section headings, so it works in any language.

Every command that ends in a document — `article`, `dailytext`, `meetings` and
the two meeting parts — takes the same flags for what to do with it:

| Flag | Meaning |
|---|---|
| `--refs` | List the bible verses the document cites, each linked to the verse. |
| `--images`, `--image-meta`, `--download-images` | List, describe or download its pictures (see [Pictures](#pictures)). |
| `--unfold N` | Print the text behind every citation, following references `N` levels deep. Verses also bring their study material. |

```sh
jw meetings midweek --refs           # the verses that week's part cites
jw meetings weekend --images         # the study article's illustrations
jw dailytext --refs                  # today's cited verses
```

### Unfolding citations

wol writes a bible verse or a passage of another publication as a link. `--unfold`
follows those links and brings the text itself into the output, so a document can
be read without leaving it:

```sh
jw dailytext --unfold 1               # today's text plus every verse it cites
jw meetings midweek --unfold 1        # the workbook part with its passages
jw dailytext --unfold 2 --yes         # and the cross references inside those verses
```

The text lands where it is cited: under the paragraph, list item or heading that
carries the citation, headed `References` and closed by a rule, rather than
gathered into an appendix at the end. Each reference becomes a heading of its
own, and at depth two and beyond what *those* passages cite nests one level
deeper under it. Every reference is expanded at most once across the whole
document — a citation repeated further down is read where it first appears —
which removes repeats and stops two passages that cite each other from looping.

An unfolded verse brings the study bible's material on it as well, so a verse
reads the way it does in the study pane. `jw bible read` prints it in that
order, and leaves out whatever the verse does not have:

1. **Study notes**, under `Study notes`.
2. **The study bible's indexes**, under one heading, `Index`: the Research
   Guide's entries, then the Publications Index's, with no heading of their
   own. Every entry an index lists is read, whether it has a passage to unfold
   or only names an article; an entry the first index already listed is left
   out of the second.
3. **The marginal references**, under one heading naming the verse they belong
   to, each headed by the reference it points at and the verse it came from —
   which is what tells them from the references of a reference one level
   deeper. What belongs to one of them is nested under it. A `+` naming
   several verses brings every one of them, each a reference of its own with
   its own material one level deeper; so does a citation of a publication
   that names several passages.
4. **Quotations of …** — every publication a citation search finds quoting the
   verse, each with the passage it quotes it in, and every video quoting it,
   with the passage of its transcript: `jw bible cited` for that verse, printed
   where the verse stands. The heading names the reference it
   answers for. A quotation is where an expansion ends: what it cites is never
   unfolded in turn, and the document being unfolded is never listed as
   quoting a verse it cites itself. When the search fails — wol answers 503
   now and then — the heading stays and says the quotations could not be
   listed, so an outage never reads as nobody quoting the verse.

Each unfolded reference is a verse in its own right, so at `--unfold 2` it
brings its own notes, indexes and margin in turn, one level deeper. The
quotations stop at the first tier: the references a source names are worth
looking up, the ones reached through them multiply the traffic without being
what was asked about. So `jw bible read` looks up the verses it prints and not
their marginal references, and a document looks up the references it writes and
not what those point at — at any `--unfold` depth.

```
## Jeremia 34:3
### Index der Publikationen
#### w80 1. 3. 24 → Befreiung! Das Ende der Christenheit überleben
### Querverweise Jeremia 34:3
#### Querverweis Jeremia 37:17 von Jeremia 34:3
#### Querverweis 2. Könige 25:6, 7 von Jeremia 34:3
### Zitate von Jeremia 34:3
```

The two directions are deduplicated against each other. The research guide cites
a passage (`it-2 528`), the search cites the document holding it (`it-2 „Rama“`);
neither line contains the other, so the research passage is resolved to the
document it sits in and a search result naming that document is left out. The
count in the heading is what is left.

A citation is looked up **as it is written**: a reference reading `Jeremia
33:1-5` is one question, not five. `jw bible read` is the exception — it asks per
verse, because the verses are what it is printing:

```sh
jw article 2014927 --unfold 1         # one lookup for each reference the article writes
jw bible read "Jer 33:1-5" --unfold 1 # five lookups, one under each verse
```

The study bible lists a verse's publications twice — the study guide spells each
one out ("Insight, Volume 1, page 1044"), the publications index cites it by
symbol ("it-1 1044") — and `jw bible research` prints both, as the study pane
does. An expansion instead shows such a passage once, under the study guide's
citation: the two point at the same article, each cutting it where it likes, so
unfolding both would print the same text twice. The publications index then
holds only what it alone lists.

The study pane lives on the chapter page, so the first verse of a chapter pays
for it and every other verse of that chapter comes free. `jw bible read` takes
`--unfold` on the same terms, on the verses it is reading:

```sh
jw bible read John 3:16 --unfold 1    # notes, research guide, margin, who quotes it
jw bible read John 3:16 --unfold 2    # and the same four for every verse those point at
```

Depth costs requests: one per reference, one per chapter page, and — for a bible
reference in the first tier — a citation search plus one read per publication it
finds, all paced at 50 a second. That last part dominates: a verse quoted 66
times costs 68 requests of its own, so a study article with 39 references runs
into the thousands. It does not grow with depth, since only the first tier is
looked up. References are followed breadth first, so the count for the next level
is known before it is spent — above 2000 it is quoted and confirmed:

```
Unfolding level 3 needs up to 4820 more requests to wol.jw.org. Continue? [y/N]
```

The count is an upper bound: verses of one chapter share its page, and a verse's
citation lookup is priced at two full pages of results before anyone knows how
many there are. How many verses a `+` names is only known once it is read, so
the material of the verses past its first is asked about on its own, before it
is spent. Documents are cached, so a second run of the same
material spends almost nothing. The references of a level are read eight at a
time, since wol takes a second or more per answer; what comes out, what is
counted and the order it comes in are the same as one at a time.

`-y, --yes` answers in advance, and is required when stdin is not a terminal,
since a script has nobody to ask. Declining stops there and the output says how
many references were left unfolded, so a partial expansion never reads as the
whole picture.

## Web server (`jw serve`)

```sh
jw serve                          # http://127.0.0.1:8080
jw serve --port 8100              # another port
jw serve -l de -v                 # German by default, log upstream requests
jw serve --addr 0.0.0.0           # expose on the network (see below)
```

`jw serve` runs the binary as a web server carrying every feature twice: a
server-rendered **web site** (no JavaScript required) and a **JSON API** under
`/api/v1`. Both are driven by the same code the commands use, so output and
behavior match the CLI.

A media item's page plays the item and shows its words under the player: a
song's lyrics, the document a recording reads, or the transcript of a video's
subtitles (behind a fold when lyrics are shown too). The line being sung or
said is highlighted as the item plays, and pressing a line or a caption's time
plays from there. The page also names the recording's publication, links the
printed edition and the lead sheet, and lists each rendition's picture size and
frame rate; the item's page on jw.org is opened from the settings. Opened
from a verse's clip — a stretch of a longer video, which jw.org links with
`ts=00:05:02.26-00:07:52.31` — the page takes the same `ts=`: the player starts
at the clip and pauses at its end, and **From the start** plays the whole video.

The server binds to `127.0.0.1` unless `--addr` says otherwise.

### Accounts

Every route — web site, API and downloads — is behind a sign-in. The email
address is the user name; passwords are stored as argon2id hashes. Browsers
sign in with the password; programs, `jw --server` among them, use the JSON
API with an [API key](#api-keys).

**First start.** While there is no admin, the server prints a one-time setup
link and every page leads there:

```
listening on http://localhost:8080
no admin yet: open the setup link to configure the server and create one
  http://localhost:8080/setup?token=…
```

The setup page asks for:

1. **Access**: the public address readers open (the links in emails lead
   there), who may register — *closed* (only admins add accounts), *open with
   approval* (anybody registers, an admin lets them in) or *open* (anybody
   with a confirmed address) — and whether people may read without an
   account.
2. **Email**: the SMTP server (host, port, STARTTLS/TLS/none, user, password,
   sender), with a button that sends a test email. It is needed for
   registration, invitations and forgotten passwords; without it, admins set
   passwords themselves and registration stays closed.
3. **Admin**: the first admin's email address and password.

Saving signs the admin in.

**Registration** sends a confirmation link to the address; the account exists
only once the link is opened and a password chosen. With approval, the admins
get an email and the account waits under **Users** until one approves it; the
user gets an email then. Registering an address that has an account tells its
owner by email instead, so the form never reveals who has one.

**Forgotten passwords**: *Forgot your password?* on the sign-in page sends a
link (valid for one hour) that sets a new password and signs out the
account's other sessions.

**Admins** find **Users** and **Server settings** in the bar's settings
menu. Under `/admin/users` they approve, disable, enable, promote, demote and
delete accounts, send password links, and add accounts: with a password, or
without one, which sends an invitation to choose it. The last admin cannot
be removed, disabled or demoted. `/admin/settings` holds the setup's
settings. Everybody changes their own password under `/account`.

Accounts and settings live in `--data-dir` (`$JW_DATA_DIR`, default
`<config dir>/jw/server`): `accounts.json` and `settings.json`, both readable
by their owner only (the settings hold the SMTP password). `jw serve user`
manages the accounts from the command line, also while the server runs —
the way back in when the only admin forgot the password:

```sh
jw serve user list
jw serve user add anne@example.org admin   # asks for the password
jw serve user passwd anne@example.org
jw serve user approve|disable|enable|delete anne@example.org
jw serve user role anne@example.org user
echo 'new-password' | jw serve user passwd anne@example.org   # without a terminal
```

#### API keys

The JSON API under `/api/` takes an account's API key, or the session of a
signed-in browser (the pages' own scripts use the API that way). It never
answers anonymously, even when the settings let people read the pages without
an account (the pages' scripts then use a few endpoints of their own under
`/ui/`, which follow the pages). Send the key with every request:

```sh
curl -H "Authorization: Bearer jw_…" https://jw.example.org/api/v1/dailytext
curl -H "X-API-Key: jw_…" https://jw.example.org/api/v1/search?q=kingdom
```

Every user manages their keys under **API keys** in the bar's settings menu
(`/account/keys`):

- **Create** a key with a name (*laptop*, *backup script*) and an expiry: in
  7, 30 or 90 days, in a year, on a date, or never. The secret is shown once,
  with how to use it; only its hash is kept.
- **Change** a key's name or expiry.
- **Rotate** a key: it gets a new secret, keeping its name. The old secret
  stops at once, or keeps working for one more hour, day or week, to replace
  it where it is used. An expired key comes back with a rotation and a new
  expiry.
- **Delete** a key: whatever uses it is refused at once.

An account has at most 50 keys. A key reads like its account, but does not
open the account's pages (`/account`, `/admin`): with a key nobody can make
more keys, change the password or manage the server. A disabled account's
keys stop working, and deleting an account deletes its keys. Admins see each
account's number of keys under **Users** and can delete them all. Failed keys
count against the client like failed sign-ins. HTTP basic authentication is
not accepted.

From the command line, also while the server runs:

```sh
jw serve user key add anne@example.org laptop --expires 90d   # prints the secret
jw serve user key list anne@example.org
jw serve user key update anne@example.org laptop --name desktop --expires never
jw serve user key rotate anne@example.org desktop --grace 24h
jw serve user key delete anne@example.org desktop
jw serve user key delete anne@example.org             # all keys of the account
```

Expiries are `never`, a number of days, weeks or years (`30d`, `12w`, `1y`), a
duration (`36h`) or a date (`2027-01-31`, until the end of that day).

#### Limits and proxies

Failed sign-ins are limited per client (8 per address and 32 overall within
15 minutes), and so are the emails one client or address can trigger. Put TLS
in front (a reverse proxy) for anything beyond a trusted network; with an
`https://` public address the session cookie is HTTPS only. Behind a proxy the
client is the address the proxy names in `X-Forwarded-For`, from proxies on
the same machine only; name others with `--trusted-proxies`
(`$JW_TRUSTED_PROXIES`, addresses or CIDR ranges such as `172.16.0.0/12`).

### Docker

```sh
make docker                                    # build jw:dev locally
docker run --rm -p 8080:8080 jw:dev            # http://127.0.0.1:8080
docker run --rm -p 8080:8080 -v jw-cache:/data jw:dev   # keep the cache
docker run --rm jw:dev languages -s german     # any CLI command works too

# the setup link is in the log; accounts and settings go to /data/server
docker run -d --name jw -p 8080:8080 -v jw-data:/data jw:dev
docker logs jw
# manage the accounts in the running container
docker exec -it jw /jw serve user list
```

Published images land on GHCR on every release tag (`latest`, `1.2`, `1.2.3`)
and on every push to `main` (`edge`):

```sh
docker run --rm -p 8080:8080 ghcr.io/dgrieser/jw-cli:latest
```

The image is distroless, runs as a non-root user, and defaults to
`serve --addr 0.0.0.0 --port 8080` — inside the container network the port
mapping is the boundary. `/data` holds the on-disk cache and, under
`/data/server`, the accounts and settings; mount a volume to keep them across
restarts (without one, every new container starts with the setup again).

What jw.org and wol.jw.org answer is kept on disk (in the user cache
directory, `/data` in the image) with no expiry, and reused — by the next
command, and by `jw serve` across restarts. For 24 hours an answer is used as
is; after that, a `HEAD` request asks upstream whether it changed (by ETag or
Last-Modified, whichever the site sends). Where that cannot tell — a length
alone, or a new ETag for every render — a `GET` does, by comparing the page
itself, leaving out the nonce wol.jw.org puts into every render. If it did not
change, it is good for another 24 hours; if it did, only that page is read
again, and only the results derived from it (a parsed book grid, a library
listing) are rebuilt. A page one server says is gone is asked for once more
past the CDN before what is kept of it is dropped, as some of wol's servers
lack what was published lately. When upstream cannot be reached, what is kept
is used: a server is given 10 seconds to start answering, and once one did
not, or said it is unavailable, what is kept of its pages is used for 10
minutes without asking it — by the next command too. A read with nothing kept
to fall back on asks twice more, after 1 and 3 seconds, when the server says
it is busy (429, 502, 503, 504). `--cache-ttl 1h` changes the window,
`--cache-ttl 0` checks on every use.

`jw serve` does not keep a reader waiting on any of that: what it keeps past
the window (up to 30 days) is used at once and asked about upstream in the
background, so a page that changed shows its new version the next time it is
read. The server also reads ahead: the start page, publications, media,
bible, daily text and meetings when it starts and every hour after, in its
default language and the last three its readers read; the chapter after the
one on screen; and, in the browser, the page behind a link the pointer rests
on or a finger touches. Background work gives way to the readers: before each
request upstream it waits, up to 2 seconds, while a reader's request is under
way. What the pages are built from is kept in memory too (up to 256 MB), as
long as the files it was read from have not changed on disk.

The cache is bounded at 4 GB by default; past that, what was used least
recently is dropped. `--cache-max 500MB` or `JW_CACHE_MAX=2GB` changes the
bound, `0` turns the cache off. Commands run one after another keep to it
together: each adds what it wrote to the cache's `.swept` marker for the next
one to go by, and the cache is measured anew at least once an hour. Downloads
and signed-in search requests are never kept.

`--lang` sets the default content language; every page and endpoint takes a
`?lang=` override (symbol, ISO code, or BCP-47, exactly like `-l`). A page
remembers a `?lang=` that resolves in a `lang` cookie, so the next link without
one comes back in it; the API, the downloads and the streams read that cookie
but never set it, and a remembered language that no longer resolves is passed
over for the default. Content endpoints render bodies as sanitized HTML by
default; `?format=markdown` and `?format=text` select the other formats, headed
by the document's title as the CLI prints them, and with each section left to
load (see below) followed by its `/unfold/…` address. `?urls=0` leaves every
link target and image source out of a body, keeping the words, as `--no-urls`
does. Any route takes `?refresh=1`, which reads what it needs anew from jw.org
past every cache (the bar's reload button). Errors come back as
`{"error": {"code": "...", "message": "..."}}` with `400` (bad parameters, or a
reference that names nothing), `404` (nothing there upstream), `422` (an unfold
that would need more upstream requests than an unattended server spends),
`502` (upstream failure), or `504` (`timeout`: upstream did not answer in time,
or the request was not done within ten minutes — the deadline every API request
has; the streams below have none). Web pages say what an upstream failure means
in their own language instead of quoting it. Pages and API answers are sent
`Cache-Control: private` with `Vary: Cookie`; the files under `/static/` carry
an ETag and are revalidated.

`jw bible read` prints the headings of the book's outline of contents between
the verses — for the Gospels and Acts, the headings of their overview — where
the part of the book they name begins, small and indented by depth: a nested
list in markdown, indented lines in text, and `outline` on each verse in JSON.
A passage opened in the middle of a heading is headed by it too, and only the
headings covering the verses read are shown. `--no-outlines` leaves them out
(`outlines=0` on `/api/v1/bible/read`); in the web reader the **Outline**
switch in the settings hides and shows them, remembered per browser. An edition
without an outline (Rbi8, int, ...) simply prints none.

The bible page's chapter grid lists, as the library does, the book's
**introduction**, its **outline of contents** (the **overview** for the Gospels
and Acts) and its **media gallery** where the edition has them, each opened on
the page itself. The book picker the header opens lists them too: under a
book's chapters, and as small links under the chapter row of the book being
read. The introduction plays the book's video and lists the facts
of its writing — writer, place, when completed, time covered — taking those the
text under the video leaves out from the study edition's table of the books of
the Bible, so a book introduced by the video alone still has them. Below them
come the noteworthy facts written under the video or, where nothing is
written, the video's transcript, following along as it plays. The outline
links every heading into the reader at its verses; the gallery shows the
pictures and videos chapter by chapter, each with its caption and description.
`jw bible intro`, `jw bible outline` and `jw bible gallery` print the same on
the command line (`-o json` for the data). In the reader, the chapter's number in its
heading unfolds the same for that chapter, as a verse's number unfolds
what the verse references: the outline's headings that
cover it, the chapter's **content**, the book's introduction (its video as a
link to the introduction's page) and the chapter's part of the gallery.

The **content** of a chapter is what the publications that go through every
bible book part by part say about it, laid out as a word's glossary entries
are: a section for each publication, headed by its short name and the chapter
with the same dash ("Höhepunkte – Klagelieder 1") as a link to its document,
the first opened, holding the publication's own paragraphs on the chapter,
the verses they cite unfolding like any other:

- **Handbuch** (Handbook): the paragraphs of the Bible handbook's (*God's
  Word Is Truth*, gwt) summary that cover the chapter, for the books it has
  come out with so far;
- **Höhepunkte** (Highlights): the section of the Watchtower's *Jehovah's
  Word Is Alive* highlights (2004–2009) that covers the chapter: its heading
  and its overview of what it goes through, then the questions it answers on
  the chapter's verses with their answers, and the lessons it draws on them,
  under their subheadings;
- **Einsichten** (Insight): the lines of *Insight on the Scriptures'* box of
  the book's highlights that are about the chapter;
- **Inspiriert** (Inspired): the paragraphs of the "Inspired" book's (*All
  Scripture Is Inspired of God and Beneficial*, si) summary of the book that
  cover the chapter — for a book whose summary names no verses but has a
  paragraph for each chapter, as Lamentations', that paragraph.

It comes with the rest of what the chapter's heading unfolds, as the outline
does, and is read ahead at night for the week's Bible reading (below). The
publications are read by their documents' ids, which are the same in every
language, so a language that has them gets them; a book the handbook has not
come out with yet in a language is simply left out, and appears once it has.
`jw bible content <book> [chapter]` prints the same (`-o json` for the data,
the whole book without a chapter).

In the web UI, every reading page — an article or publication document, the
bible reader, the daily text, and the meeting overview, midweek and weekend
parts — shows the text first and unfolds afterwards. A verse's number (and a
chapter's, in its heading) unfolds it: what it references streams in right
under it as collapsible sections, each a heading that loads once opened, and a
second click folds it away. Holding a link of a verse or of a paragraph that
cites something offers a depth (1–3) instead, and × to fold it away: everything
the verse or paragraph references then streams in to that depth, one section
at a time, with the progress of the slow parts shown in place (nothing is
added when there is nothing to unfold). The diamond in the bar (or **Unfold
all 0 1 2 3** above the text, without scripts) does the same for every item
in turn, with a Stop button; its menu also opens or closes every section on
the page at once. A page never unfolds itself by being visited: only the reader asks
for references, and what they brought is kept with the page (see below), not
in its address. Sections start collapsed and sit side by
side as chips; an opened one takes the whole row, and each reference inside it
opens on its own. Every paragraph of an unfolded passage that cites something
unfolds on its own, so an expansion can be followed as deep as wanted.

Links open in place instead of leaving the page: a marginal reference (`+`), a
footnote (`*`), a bible reference or a link to an article — a table-of-contents
link like "App. C" included — opens its section under the verse or paragraph it
is in and scrolls to it — or, when it is not there yet, to where it loads,
loading just that one reference; once loaded it is opened and marked, but the
page does not move again.
Ctrl/Cmd-click still follows the link itself. A marginal reference of a verse
opens under the verse's cross references, all of them unfolded at the verse's
depth, while the verse's other sections — study notes, footnotes, indexes,
translations, quotations — appear as headings that load once opened. A verse the
study bible shows pictures or videos with has a **Media gallery** among them —
only such a verse: it is never a heading that opens on nothing.

A section headed by a publication — a passage of the Research Guide or an
index, a publication quoting a verse — opens and closes on its whole title; the
small ↗ at its end loads the complete article in place, as a reference (a
video's ↗ opens its player page). A section showing verses has a ↗ that opens
them in the bible reader in a new tab. Every link to something the site can
show — a reference, a footnote, a verse number, an article, a search result, a
publication in the library — can be held (a long press, or a right click) for
the rest of the choices: how deep to unfold the verse or paragraph it is in
(else open it as a reference, where that is how it opens), open its page here or in a new tab, or **open it in** the section it belongs to
— the bible, the publications, media — without leaving the page: the section's
menu entry then leads there, and the section's history lists it. A verse's
number inside something unfolded unfolds that verse in place, as the reader's
own verse numbers do, and holding it offers the same choices.
Where a link is read on jw.org or wol.jw.org is offered there too, as **open on
the website**, and the page's own document is opened on the website from the
settings in the bar; no page links out to the sites otherwise.

Words a glossary explains — the study bible's glossary, *Insight on the
Scriptures* and the *Research Guide* — are included in CLI output with
`--unfold 1` and deeper, both for bible readings and verses reached through
references. Each word brings its glossary entries; their own references stay
as links. `jw serve` keeps these entries lazy, loading them when opened.

In `jw serve`, those words carry a dotted line in the bible's
text: the verses of the bible page, and the verses a reference shows wherever
it is unfolded (another translation's included), wherever each comes up; for
now, not in articles, the daily text or
the meeting parts themselves. A verse
that unfolds — by its number, or a reference showing one verse with its
sections — has a section for each word marked in it, after its other
sections and like them a heading that loads once opened; pressing a marked
word unfolds its verse that way when it is not yet, and opens the word's
section. The section holds the word's entry in each glossary
that explains it — the study bible's glossary, Insight, the Research Guide,
in that order, each headed by its glossary and the entry (*Worterklärungen –
Pharao*, *Einsichten – Juda (Wildnis)*) — the first opened, the others as headings, none of them
bringing the references of its paragraphs before they are asked for. An entry
that only says where to look instead (*Lamm: Siehe SCHAF.*) shows that entry
right under the line. A marked word held offers the usual choices (its first
entry's page, here or in a new tab). The server reads the glossaries' tables of
contents into an index once a week, like the week's bible reading, and marks
the words in the HTML it sends — the page, and every section it streams — so
the browser keeps nothing of it (a page asked for before the index is read
comes unmarked). A word is found as the language writes it: German nouns in
their own case and with their endings (*Gottes*), English ones in any case and
in the plural. At the start of a sentence, where a capital says nothing, a word
matched by its case — any German one, a short English one (*Will*, *Lot*) — is
marked only as written, with no ending guessed (*Wundere* is no *Wunder*), and
only when it was never seen in small letters, on that page or on any page the
server marked before (*immer* makes *Immer* no priest's name); the server keeps
those words per language. The shortest words (two letters) are left out, and
so are some 360
words of every day the glossaries explain too — *night*, *water*, *mother*,
*hand*, *city*, *gold* —, while words they give a meaning of their own
(*spirit*, *faith*, *world*, *heaven*) stay. That list is kept in English
(`glossaryCommon` in `internal/service/glossary.go`) and holds for every
language: an entry is the same document everywhere (wol's sync of Insight's
*Night* is *Nacht*, docid 1200003253), so the English index names the entries
to leave out, and `common` in the index lists them. **Glossary words** in
the settings takes the lines off. `--glossary-langs` (`$JW_GLOSSARY_LANGS`)
names the languages indexed: `E,X` (English and German) by default, `none`
for none.

Once a week, at night, the server studies the week's Bible reading ahead for
the cache: every chapter of it is unfolded a level deep, as `jw bible read
--unfold 1` does — the study notes, footnotes, indexes and marginal references
of each verse with the verses they cite, who quotes the verse, the other
translations and the glossary entries of its words — and the content its
heading unfolds, read first, being a few documents only. That reads thousands of
pages, so it asks upstream one page every 3 seconds, gives way to readers, and
runs only between 1 and 6 o'clock, the server's local time (`TZ`), starting at
a random point in the first 15 minutes; a night that
does not see it through has the next one go on, what was read already coming
from the cache. A week once studied is not studied again; a week without a
reading has nothing to study. `--study-langs` (`$JW_STUDY_LANGS`) names the
languages: `E,X` (English and German) by default, `none` for none.

The **latest videos** on the media page are jw.org's pick, followed by every
other video and audio recording the media library published in the last 30
days, found by walking all its categories (the copies with audio descriptions
left out), each once and newest first. That walk reads a few megabytes per
language, so its result is kept and found anew every three hours during the
day — starting at 6, 9, 12, 15, 18 and 21 o'clock, Berlin time, with languages
spread over the following 15 minutes — and not at night, in the languages read
since the update before; another language's is found
anew when it is next read. An update runs on the server: it reads jw.org's
own rows of the page anew too, past the cache, and keeps what it found in the
cache and the list. It reads only what the media library says of its media —
titles, dates, where the files are — and downloads none of the media.

Every page is kept as it was left, for the language it was read in. What was
unfolded, what was open and how far down the page was scrolled are kept in the
browser (IndexedDB) — written before a link of the page is followed, so a
section opened a moment before is kept too — and put back on
return without asking the server again — an item that found nothing, or
failed, stays that way until it is asked for again — and the menu leads back to
the last page of each section: the bible, the meetings, media, publications
(an article opened anywhere is read there) and search. Each of those sections
keeps a history of what was read in it, newest first, shown above its pages: ‹
and › step back and forth through it, and the list in between jumps to any
page of it, or drops one (a meeting is named by which meeting and which week).
The clock in the bar holds the overall history: every page read anywhere on
the site, newest first with the section it belongs to, and a step back and
forward through it. Over HTTPS (or on localhost) the browser also keeps
the pages themselves, so a page read once comes back at once, and even without
a connection: a page that reads the same whatever the day for a month, one that
shows what is current (today's text, this week's meetings, the newest videos
and issues) for the day. Behind a login, every page is asked of the server
first, so a revoked or switched login is never bypassed; the kept copy then
only stands in while the server cannot be reached at all. `--page-cache`
(`$JW_PAGE_CACHE`) sets that: `auto` (the default) does so behind this
server's own sign-in (unless reading without an account is allowed), or a proxy's that its requests show (an `Authorization`
header, or a header naming the user such as `X-Forwarded-User` or
`Remote-User`), and serves the copy first otherwise; `first` and `fallback`
choose one way whatever the login, and `off` keeps no pages. Behind an
authenticating proxy that passes nothing on (one that only checks a cookie),
set `--page-cache fallback`.
The reload button in the bar reads the page, and everything unfolded on it,
anew from jw.org past every cache; a reference followed from a paragraph
without a button of its own is then left to be followed again.

The server counts the depth in **bible references**, the same way on every page
and in the API. A verse at depth N brings at once its study notes, its
footnotes, the passages its Research Guide and Publications Index point at,
and its marginal references — and every bible verse any of them cites, as a
verse at depth N−1. A verse at depth 0 is its text, with all of its sections as
headings that load once opened; one that turns out to have nothing says so
for a moment ("Nothing here") and then fades away; one that could not be
loaded says why and offers to try again. A closed section is headed by what
it holds alone ("Marginal references", "Quotations"); the verse it is of
shows in its heading once it is open. Other translations and quotations load once opened at every
depth. A passage of another publication is no step of its own: it brings the
verses it cites one reference further down than the verse or document citing
it, and nothing else it cites is followed. Depth 1 on a verse:

```
Verse
├── Study notes ───────── at once, with every bible verse they cite
├── Index ─────────────── at once, Research Guide and Publications Index,
│                         with every bible verse their passages cite
├── Marginal references ─ at once
├── Translations ──────── once opened
└── Quotations ────────── once opened
        └── each bible verse reached: its text, and the same five sections
            (and footnotes, where it has any), every one loaded once opened
```

At depth 2 those verses unfold as the verse does at depth 1, and theirs wait to
be opened. In a document, a bible verse it cites is the verse unfolded at the
page's depth; a passage of another publication it cites, or an article a link
leads to, brings the verses it quotes one deeper — at depth 1 their text with
their sections to be opened. A section opened later unfolds as at depth 1.
What a link opens unfolds to the level of the verse or paragraph it is in, else
to the page's level, else to depth 1. Quotations are always the end: what they
cite unfolds only from its own button, and the documents the reader reached a
verse through — the article on the page, the passage a section shows — are left
out of who quotes it.

A verse is shown once: an expansion that reaches it again — a second study note
citing it, a marginal reference the notes already brought, a paragraph further
down an article — leaves it out, and the verse being unfolded is never repeated
under itself. **Unfold all** shares that across every item of its run, the
items streaming at once included. A reference covering verses not shown yet (a
range around one that is) is still shown.

What an expansion reads is kept in memory for the life of the server, by what
it is rather than by the link it was reached through: a verse by the verses it
holds, a chapter of the study bible with its study pane and its verses. A
citation is told by its text ("Joh 1:1") before anything is asked, so a verse
read once — through any document's link, or as part of its chapter — is not
read again at a later level, in a later stream or for the next reader, and is
neither counted nor asked about as a request.
Every loader has an abort button that stops it and keeps what already came. Every picture on a page — in an article, a verse's
notes, anything unfolded — opens full size in a new tab, from the wol.jw.org or
jw.org address it was read from.

Every page keeps a header in view: the page's title, a link up to the page
above it (the last breadcrumb, the section's start, or the page a document was
opened from — a reading leads up to its book's chapters, a book to all books,
a search to the search page), and buttons for a smaller, the default or a larger text size —
kept in this browser. On the bible reader the header names the book, chapter
and verses in view and opens a book picker: the chapters of the current book in
one row that scrolls sideways, the book grid under it, and a book picked there
shows its chapters in that row; the arrows beside the book's name step to the
book before or after it. Below a reading, links lead to the chapters before
and after it, and a passage showing part of a chapter leads, above and below
its verses, to the whole chapter. While a reference is typed into the bible's
field, suggestions complete it without sending it: the books whose name (or
abbreviation, or name without its number — "Tim" offers both letters to
Timothy) starts so, then the book's chapters, after ":" the chapter's verses,
and after "-" the chapters or verses that can end the range. The chapters
and verses are those of the edition being read, asked of it once and kept in
the browser. Typing words instead of a reference into the
bible's field searches the text of the bible being read and of the other
bibles its translations section shows, and lists every hit, grouped by bible,
each passage a link into the reader.
An unfolded verse also brings its **footnotes** (only when it has any) and the
same verse in the **other translations** of the language — the New World
Translation once, as the study edition where it exists — which the web UI
loads only when that section is opened.

The **Publications** page browses the library the way wol lays it out: the
categories (Bibles, Watchtower, Awake!, Books, Meeting Workbooks, ...), then a
category's years, a year's editions and months, down to an issue or a
publication. The start page leads with the categories, a row of the latest
publications (the publications on jw.org's page of what is new), and rows of
covers: for a periodical its latest issues gathered across years until the row holds 24,
newest first and one row per edition (the Watchtower's public and study
editions); for books, brochures, tracts and the like the publications
themselves, newest release first (the year a publication's page records, else
the year in its first article's id). An issue or a publication shows its cover,
its table of contents (each article opens in the reader, sections of a long
publication as tabs) and its files in every format the publication media API
has, the audio tracks folded under their format; a bible opens in the bible
reader. Addresses are the same in every language: a page of the library is
named by its English path (`/pub/library/all-publications/watchtower/...`),
whichever language it is shown in, so switching the language keeps the page.
wol names its pages in each language's own words and orders them by their
titles, so the counterpart is found by what the languages share — the
publication and issue a cover shows, a symbol in the title, the kind of
publication and its year, and, among editions alike in that, their order.  Only
English paths are addresses. A page the English library does not carry — an
older book kept in German and French only — is named below its nearest English
page by its symbol (`/pub/library/all-publications/books/fm`), or by its kind
and year where it has none (`.../publications-index/dx-1945`). An address with
no counterpart in the language asked for leads back to the start page. A publication is named by its symbol
(`/pub/publication/lff`). Looking a
publication up by symbol, document id, issue, book or track
stays with `jw pub` and `GET /api/v1/pub`.

After wol's categories the start page leads to **jw.org** (`/pub/site`): the
site's own pages as its sitemap lays them out — the news by country, the
medical library, the pages of each country, the help — which are in no
publication of the library and no category of the media. A section lists its
sections, each with the number of pages below it, then its pages, newest first
where they changed on different days; a page opens in the reader. These
addresses are jw.org's own, in the words of the language
(`/pub/site/news/region/albania`); one the language's site does not have leads
back to the top of the tree. See `jw site`.

The **What's new** page (`/latest`) puts together what the site published
lately, by day and newest first: jw.org's page of what is new ("Neu auf
jw.org": articles, publications, news) and the media library's latest media,
as the media start page's row of the latest videos holds them. Tabs filter it
to media, publications or news; `jw new` lists the same on the command line.
jw.org's page is read anew with the latest
media, every three hours during the day.

jw.org's bot protection turns some networks away — those of data centers
especially — with a page of its own in place of the one asked for, while the
library (wol.jw.org) and the media and search APIs still answer. The page of
what is new then shows the media alone and says that jw.org's list could not be
read; such a page is never cached, so the list is back as soon as jw.org lets
the server through. So that the connection matches the Chrome headers the
requests carry, www.jw.org — and only it — is spoken to with Chrome's TLS
handshake and over HTTP/2 (`JW_JWORG_TLS=go` goes back to Go's own, to tell
whether it makes the difference). A server in such a network can have
[proxies](#proxies-jw-proxy) on other networks fetch for it, or reach jw.org
through an HTTP proxy: `jw serve` honors `HTTPS_PROXY` (with `NO_PROXY` for the
hosts that need none).

What a page remembers (see above) is kept in this browser only —
`localStorage`, IndexedDB and, over HTTPS, the page cache of the service worker
at `/sw.js`, which a new build of the server starts anew — and pages not
revisited for two months are forgotten. A citation held and opened on a page
of its own goes through `GET /open?path=/wol/bc/…`, which reads it and goes on
to the bible reader with the verses it quotes, or to the article a citation of
a publication or a footnote is part of; `GET /api/v1/open?path=…` names that
page as `{"url": …}` without going there. The bible reader also takes verses by
id: `/bible?vid=43003016&to=43003017`, and its **All translations** box reads
the passage in every bible of the language (`all=1`). Without JavaScript the
switcher reloads the page unfolded server-side, and a level that needs more
requests than the server spends unasked is offered on a confirmation page first
(with JavaScript, a prompt). A section left to load holds, for a page read
without JavaScript, a link to a page showing what it would load: the verse
unfolded (`/bible?vid=…&unfold=1`) for a verse's sections, the verse in every
bible (`/bible?vid=…&all=1`) for its other translations, and who quotes it
(`/cited?vid=…`) for its quotations.

`GET /cited?ref=Jer+31:15` lists who quotes a verse as `jw bible cited` does —
every publication of the library citing it, and the videos quoting it — with
the command's options (sort, scope, all/include/exclude, videos, excerpts) in a
form; bibles and indexes stay out unless asked for. The search page's options
cover what `jw search` takes: the engine, jw.org's content type and page size
(at most 36), the order, and the Online Library's scope, publications
(all/include/exclude) and full excerpts; a jw.org listing's header says which
page it shows ("page 2, 10 per page"), except on the first page of everything,
which jw.org groups by kind past the page size. The daily text and the meeting
pages list their images below the document as an article's page does, each
picture with its alt text and size; the verses a document cites are links in
its text, and not listed again below it. A meeting is
also found by the CLI's aliases (`/meetings/mw`, `/meetings/we`, …), which lead
to its own address.

The page loads those expansions from seven streaming endpoints, answered as
newline-delimited JSON events (`stage`, `progress`, `section`, `expensive`,
`error`, `done`) flushed as they happen:
`GET /unfold/verse?vid=43003016&depth=1&bible=nwtsty` (one verse, or a range
with `to=`: study notes, indexes, marginal references, quotations; `part=notes|
footnotes|indexes|marginal` — one index with `kind=guide|pubindex` — loads one
of them alone, and with `lazy=1` loads it while the others come as headings),
`GET /unfold/refs?path=…&text=…&depth=1` (the citations of one paragraph; only
wol citation paths are followed), `GET /unfold/chapter?bible=…&book=…&chapter=…`
(what the library has on a chapter: the outline's headings covering it, the
book's introduction, the chapter's part of the gallery),
`GET /unfold/footnote?path=…`, `GET /unfold/glossary?doc=…&doc=…` (a marked word's entries, one section per glossary), `GET /unfold/translations?vid=…&bible=…`,
`GET /unfold/cited?vid=…&self=…` (who quotes a passage, leaving the documents
named by `self` out) and `GET /unfold/article?url=…&depth=…` (a library
document or a jw.org page, as it is — nothing it cites comes with it, and its
paragraphs unfold on their own once asked; a depth reads a jw.org page in its
library copy; only the link's path is kept and read from that site; an entry
that only says where to look instead, such as Insight's "LAMM: See SHEEP.",
comes with the entry it names).
Everything one request unfolds shares one
request budget and one set of passages already shown; the first level is
priced and, if needed, asked about before anything is spent. `done` reports
what the request spent, and **Unfold all** passes the running total of its run
as `spent=`, so the confirmation threshold covers the whole run rather than
each verse or paragraph on its own. It also names its run (`run=`, a random
token): the server keeps the verses each run has shown for an hour, so the
verse, paragraph and article streams of one run show a verse once between
them; a stream that fails gives its verses back.

Every endpoint below needs an [API key](#api-keys) (`Authorization: Bearer
<key>`) or a signed-in browser session; without one it answers `401`.

| Endpoint | Parameters | CLI equivalent |
|---|---|---|
| `GET /api/v1/languages` | `q` | `jw languages -s` |
| `GET /api/v1/latest` | `kind=media\|pub\|news`, `days` | `jw new` |
| `GET /api/v1/open` | `path`* (a wol citation or footnote) | — (the page of this server it is read on, as `{"url": …}`) |
| `GET /api/v1/search` | `q`*, `engine=jworg\|wol`, `type`, `sort`, `limit` (≤36, jw.org only: wol's pages are 40 results), `page`, `scope`, `all`/`include`/`exclude` (checked with either engine), `excerpts=0` | `jw search` |
| `GET /api/v1/article` | `target`* (docid or URL), `format`, `unfold` (≤3), `force=1`, `urls=0` | `jw article` (images and scripture refs are fields of the response) |
| `GET /api/v1/bible/read` | `ref`*, `bible` or `all=true` (not both), `unfold`, `force=1`, `outlines=0`, `format`, `urls=0` | `jw bible read` |
| `GET /api/v1/bible/notes` | `ref`* | `jw bible notes` |
| `GET /api/v1/bible/xrefs` | `ref`*, `resolve=true` | `jw bible xrefs` |
| `GET /api/v1/bible/research` | `ref`*, `excerpts=true` | `jw bible research` |
| `GET /api/v1/bible/media` | `ref`* | `jw bible media` |
| `GET /api/v1/bible/cited` | `ref`*, `sort`, `scope`, category flags, `excerpts=0`, `videos=0` | `jw bible cited` |
| `GET /api/v1/bible/books` | — | `jw bible books` |
| `GET /api/v1/bible/intro` | `book`* (name or number), `bible` | `jw bible intro -o json` |
| `GET /api/v1/bible/outline` | `book`*, `bible` | `jw bible outline -o json` |
| `GET /api/v1/bible/gallery` | `book`*, `bible` | `jw bible gallery -o json` |
| `GET /api/v1/bible/content` | `book`*, `chapter` | `jw bible content -o json` |
| `GET /api/v1/bible/nav` | `bible`, `book` | — (wol `/binav/`: the book grid, with `book` its chapter grid) |
| `GET /api/v1/bible/verses` | `bible`, `book`, `chapter` | — (the chapter's page: how many verses it has) |
| `GET /api/v1/bible/reading` | `date`, `weeks` (1-26, default 1) | — (the midweek meeting's bible reading, week by week from the one containing `date`: the chapters the workbook heads each week with; a week whose material is not out yet is left out. The pages bookmark this week's books and chapters with it, and the server reads 13 weeks ahead, once a week, keeping each week's reading for a week) |
| `GET /api/v1/media/categories[/{key}]` | `limit`, `offset` | `jw media browse` |
| `GET /api/v1/media/items/{lank}` | — | `jw media info` |
| `GET /api/v1/media/items/{lank}/text` | — | `jw media text` (`404` for an item without words) |
| `GET /api/v1/pub` | `pub` or `docid`*, `issue`, `booknum`, `track`, `fileformat`, `allLangs=true` | `jw pub` |
| `GET /api/v1/pub/library[/{path}]` | — | `jw library` (wol `/library/`: the categories, or the category, year or issue at the English `path`) |
| `GET /api/v1/pub/publication/{path}` | — | `jw library <path>` (wol `/publication/`: a publication's table of contents; `404` for one wol does not have) |
| `GET /api/v1/pub/site[/{path}]` | — | `jw site` (jw.org's sitemap as a tree: a page with its sections and pages; `404` for a path the site has not) |
| `GET /api/v1/glossary` | — | — (the words the glossaries of the language explain: `books` (the study bible's glossary, Insight, the Research Guide, as the library titles them), `terms` (`t` the word, `b` its book, `d` the document explaining it, `n` the entry's title when it is more than the word), `docURL` (a document's address without its docid), how words are matched (`caseSensitive`, `suffixes`), and `common`, the docids of the entries left out as words of every day. Read off the tables of contents once a week, like `/bible/reading`; `partial` when some of them could not be read. A language not in `--glossary-langs` has no terms) |
| `GET /api/v1/dailytext` | `date`, `format`, `unfold`, `force=1`, `urls=0` | `jw dailytext` |
| `GET /api/v1/meetings[/{midweek\|weekend}]` | `date`, `format`, `unfold`, `force=1`, `urls=0` | `jw meetings ...` (also `mid`/`mw`, `we`/`wt`) |
| `POST /api/v1/cli` | JSON body: `args`* (a command line), `listing`, `answers` | any command, as `jw --server` sends it (see [Remote mode](#remote-mode-jw---server)) |
| `GET /download/media/{lank}` | `quality`, `subtitles=true` | `jw download LANK -q` (with `subtitles=true` the redirect goes to the `.vtt` alone, `404` when there is none, where `jw download --subtitles` saves the video and its subtitles) |
| `GET /download/pub` | pub parameters | `jw pub --download` (one file: `302` to it; several: `300 Multiple Choices` with the listing to pick a `fileUrl` from; none: `404`) |

```sh
curl 'http://127.0.0.1:8080/api/v1/search?q=kingdom&limit=5'
curl 'http://127.0.0.1:8080/api/v1/bible/read?ref=John+3:16&lang=de&format=markdown'
curl -L -o video.mp4 'http://127.0.0.1:8080/download/media/pub-jwbcov_201505_1_VIDEO?quality=720p'
```

A few CLI affordances have no server counterpart by design: the TUI and
`open --browser` are terminal affairs; the index-based `show`/`open`/
`download <n>` follow-ups are replaced by explicit parameters (every listing
item carries its `wolLink`/`jwLink`/`lank`/`fileUrl`); and nothing is ever
written to the server's filesystem — the `/download/...` endpoints do the
quality/format selection, then answer `302 Found` with the file's public CDN
URL instead of proxying the bytes. One shared HTTP client paces all upstream
traffic, so concurrent requests queue against the same polite rate limit the
CLI keeps.

The server runs the same expansions and listings the CLI does, defaults
included: excerpts are read for wol searches and citation listings
(`excerpts=0` turns them off). Expansions are the exception: `unfold` counts in
bible references as the web pages do (above), with who quotes a verse and its
other translations left as headings whose body loads from the `/unfold/…`
address they carry. That costs upstream requests, and the CLI asks before spending a lot
of them, so the server asks too: past 2000 requests for one level the API
answers `422 too_expensive` naming the count, and the web pages offer the count
with a link that repeats the request. `force=1` is the answer given in advance
— what `-y` is on the command line — and `unfold` stays capped at depth 3. A
study article with dozens of references costs thousands of requests, so forcing
one takes minutes: the command line is the better place for it.

A bible reading folds what it brings. Each verse's study notes, indexes,
marginal references and quotations become a disclosure of its own, closed until
it is opened, so the verses stay readable however much hangs off them.

## Proxies (`jw proxy`)

A `jw serve` that jw.org turns away — a bot protection's JavaScript challenge, a
refusal, a network that fails — can have **proxies** fetch for it: copies of the
same `jw` binary on machines in networks jw.org lets through, a home server or a
Raspberry Pi. Each proxy belongs to one server.

- **Only when needed, on every site.** The server always asks jw.org itself
  first — www.jw.org, wol.jw.org and the CDN's APIs alike. Only what it could
  not get — HTTP 202/403/405/429/502/503/504, a connection that fails, a 200
  that is a bot protection's challenge page (AWS WAF's, Akamai's, or any small
  page that only asks for JavaScript), a web page in place of the JSON asked
  for, or a page its reader rejects — goes to a proxy. A host that turned the server away is then asked through the
  proxies first for 10 minutes, then directly again.
- **Out only.** A proxy connects out to its server (a long poll over HTTPS) and
  takes no connections, so it works behind a home router. A job goes to
  whichever free proxy asks first; with several proxies the work spreads over
  them.
- **jw.org only.** Server and proxy both hold to the same rule: GET or HEAD,
  over https, to jw.org's and jw-cdn.org's sites — a redirect off them is
  refused too. Cookies and credentials never travel with a job — jw.org's
  search wants an anonymous token, which the proxy gets for itself — and
  answers are capped at 32 MB. An answer comes back as a direct one would:
  where its redirects led, its length, its validators, so the cache
  revalidates through a proxy as it does directly. A proxy follows no
  redirect of its server.
- **Revoked at once.** Disabling or deleting a proxy ends its open polls and
  fails the requests it holds, which then go to another proxy or upstream.
- **Health per proxy and site.** A proxy that a site turns away (a refusal, a
  challenge page, a connection that fails, no answer) is not counted on for
  that site for 10 minutes;
  its jobs for it go to the others, and the request it failed is tried once
  more on another. Only when every proxy fails at a site does the server hold
  off asking through them. A proxy that comes online, or is enabled again,
  starts with a clean record.

### Setting one up

An admin opens **Account → Proxies** on the server, names the new proxy and
gets a one-time token (valid for an hour, stored hashed) with the command to
run on the proxy's machine:

```sh
jw proxy setup https://jw.example.org jwpe_…
```

That is all the machine needs besides the binary. It installs a locked-down
service for the whole machine — run by another user, it first says what it
will do and runs itself again with `sudo` (which asks for the password; the
token goes to it on standard input, never on a command line), and without
`sudo` it stops before the token is used, to be run as root. The service: the
binary at `/usr/local/bin/jw`,
the credential at `/etc/jw/proxy.json` (root only), and
`/etc/systemd/system/jw-proxy.service`, which runs as a user systemd makes up for
it (`DynamicUser`) and gets the credential from systemd (`LoadCredential`), with
the file system read-only and no privileges. With `--user` it installs a
service of the user's own instead (`~/.config/systemd/user/jw-proxy.service`);
`sudo loginctl enable-linger $USER` keeps that running after logging out. Without systemd, or
with `--no-service`, it registers and writes the credential only; then run
`jw proxy run` under anything that keeps it running.

```sh
systemctl status jw-proxy          # is it running (--user for a user service)
journalctl -u jw-proxy -f          # what it does
jw proxy status                    # how the server sees it
jw proxy uninstall                 # stop and remove service and credential
```

### Watching and managing them

The Proxies page lists each proxy with its state (online, offline, never
connected, disabled), when it was last seen, from which address, its version,
how many requests it served and how many failed, the average time, and the
last failure; and which hosts the server asks through the proxies right now,
and why. From there an admin **disables** a proxy (it gets no work and asks
again every minute until enabled), **enables** it again, or **deletes** it:
its credential stops working, and `jw proxy run` exits with status 3, which
the service does not restart. The proxies live in `proxies.json` in the
server's data folder.

### The protocol

Under `/proxy/v1/`, outside the server's sign-in: a proxy's credential
(`Authorization: JW-Proxy jwp_…`) opens these routes and nothing else, and an
API key opens none of them. Only the hash of a credential is kept.

| Route | What |
|---|---|
| `POST /proxy/v1/register` | `{"token", "name", "version"}` → `201 {"id", "name", "credential"}`; the enrollment is used up. Ten failures in 15 minutes from one address and it waits. |
| `GET /proxy/v1/poll` | held up to 25 s: `200` a job `{"id", "method", "url", "header"}`, `204` none, `403` disabled, `401` deleted |
| `POST /proxy/v1/jobs/{id}` | the answer's body as is; status, headers (Content-Type, ETag, Last-Modified, …) or the failure in the `X-JW-Result` header |
| `GET /proxy/v1/self` | `{"id", "name", "enabled"}` |

## Remote mode (`jw --server`)

```sh
jw --server http://jw.example:8080 bible read "Joh 3:16" --unfold 1
export JW_SERVER=https://jw.example.org JW_SERVER_KEY=jw_…   # every command from now on
jw search kingdom && jw show 1 && jw download 2
```

With `--server` (or `$JW_SERVER`) a command runs on a running `jw serve`
instead of on this machine. The server runs the very same command, with the
same code, against its own service, and so draws on everything it keeps: the
pages on its disk, what it read ahead (start page, daily text, meetings, this
week's bible reading, unfolded overnight), the models built from them in its
memory, and the verses its expansions have already read. `jw bible read "Joh
3:16" --unfold 1` takes about two minutes on a cold cache and under a second
once the server has read it before — for anyone asking it.

What a command writes comes back in the order it was written, and the client
carries out what belongs to the reader's machine:

- **Output** is styled for this terminal (`-o markdown`), written raw, or
  written to `-f` here. The output is the local output, byte for byte.
- **Listings** are laid out here and kept as this machine's last listing, so
  `jw show|open|download <n>` work as usual; `jw show` and `jw download` send
  that listing along with the index.
- **Downloads** go from the public CDN straight to this machine, into `-d`
  here; the server only says which files.
- **Questions**: an unfold level that needs many requests is asked about here,
  as a local run asks (or refused without a terminal unless `-y`); the answer
  goes to the server with the command again, which finds the levels already
  read in its cache.
- **`-i`**, the interactive browser, runs here; every page, item and category
  it opens is asked of the server.
- **`jw open`** never asks the server: it only reads the last listing.

The language goes along with every command: `-l`, else `$JW_LANG`, else the
one this machine's locale names, never the server's. What only concerns this machine stays here:
`-f`, `--no-color`, `-v`, the cache flags. `-v` logs only the downloads, the
one thing this machine still asks of the sites, and the progress lines of
unfolds and excerpts are not shown.

The client uses the server with an [API key](#api-keys) of your account in
`$JW_SERVER_KEY`, sent as `Authorization: Bearer` with every command; make
one on the server's **API keys** page or with `jw serve user key add`. Without
a key, or with one the server refuses, the command fails and says so. Use
`https://` behind a TLS proxy for anything beyond a trusted network. A command on the server is bound by the API's ten-minute
deadline, and the client warns when the server is a different release than
itself — the output is then the server's version of it.

The endpoint is `POST /api/v1/cli` with `{"args": [...], "listing": {...},
"answers": {"2": true}}`; it answers with the events the command recorded
(`write`, `writef`, `markdown`, `stderr`, `listing`, `save`, `download`), the
language it resolved, the server's version, and its error, if any (`confirm`
for an unfold waiting for an answer). It runs every command except `jw serve`
and `jw open`, never with `-i`, and keeps neither a listing nor a download on
the server.

### Keeping remote mode in sync

Remote mode needs no per-command code, and must stay that way: every command
is sent to the server unless it is marked to run here (`runHere` in
`internal/cli/remote.go`), and the server runs exactly the commands that are
sent. A command works both ways as long as it

- writes through the app: `a.Write`, `a.Writef`, `a.WriteMarkdown`,
  `a.WriteJSON`, warnings to `a.Stderr`;
- prints a listing with `writeListing`, keeps one with `saveListing`, and
  resolves an index with `listingItem` / `resolveIndexArg` — never
  `results.Save`/`Resolve` on `a.Cache().Dir()` directly; a command taking an
  index is marked `takesListing`;
- downloads with `downloadFile`, never `downloadURL` (the interactive browser
  excepted, which runs on the client);
- asks with `unfoldConfirmer`, never `os.Stdin` directly;
- reads a document or a media item for the interactive browser through
  `fetchArticle` and `mediaOf`, and pages it through `searchFetcher` /
  `categoryFetcher`, which go to the server in remote mode.

The test suite holds every command to it: each test of `internal/cli` that
runs a command through `runCmd` or `runCmdWithCache` runs it a second time
through a `jw serve` on the same mock and fails when the two runs write or fail
differently. A test that counts upstream requests runs its command once, with
`runCmdHere`.

## How it talks to the sites

| Backend | Used for |
|---|---|
| `b.jw-cdn.org/apis/mediator/v1` | media categories, items, language list |
| `www.jw.org/{locale}/sitemap.xml` | the site tree of `jw site` and `/pub/site` |
| `app.jw-cdn.org/catalogs/media` | the JW Library media catalog: the categories the mediator lists nowhere |
| `b.jw-cdn.org/apis/pub-media/GETPUBMEDIALINKS` | publication download links |
| `b.jw-cdn.org/apis/search` + `/tokens/jworg.jwt` | unified search (anonymous JWT, auto-refreshed on 401) |
| `wol.jw.org` | articles, bible chapters + study pane, wol search, citations and marginal references (`/bc/`, `/pc/`, `/marginalreference/` JSON, requested without the locale segment), daily text, meetings, media gallery pages (image metadata), the publication tree (`/library/`, `/publication/`) |
| `www.jw.org` | article pages reached by URL |

Those three endpoints answer with the passage itself only when asked **without**
the locale segment — `/wol/bc/…` rather than `/de/wol/bc/…`, which redirects to
the whole page — and they answer in kind, with locale-less links. The locale the
caller asked with is put back into what comes out, or every link in an unfolded
passage would lead nowhere.

The client sends a browser-like User-Agent, keeps a cookie jar, and paces
wol.jw.org requests at 50 a second (`requestsPerSecond` in
`internal/httpx/client.go`, burst the same). Response bodies are kept under the
user cache directory (`~/.cache/jw` on Linux, `http/`) with their validators,
and revalidated by `HEAD` once older than the freshness window
(`internal/httpx/revalidate.go`); a server that cannot answer a `HEAD` usefully
— the CDN's mediator API answers it with 404, its other APIs with a length
alone, jw.org renders some pages per request — is remembered and asked with a
`GET` instead, and an equal body (its nonce attributes left out) is still no
change. Results derived from bodies (language list, localized bible book names,
book grids, library pages) are memos (`memo/`, `httpx.Memo`) that record the
bodies they were built from and are rebuilt only when one of those changed.
Requests that a kept body or memo can stand in for give the server 10 seconds
to answer and are not retried; a host that fails one is backed off for 10
minutes, and the back-off is kept in the cache along with that of each body and
each failed rebuild (`internal/httpx/outage.go`). Other `GET` and `HEAD`
requests are retried twice when upstream is busy. Concurrent reads of one page
share one request, and the least recently used entries are evicted beyond
`--cache-max`.

## Live smoke-test checklist

The full test suite runs against recorded fixtures because this project was
developed in an environment that cannot reach the live sites. The response
shapes were verified against real captures, but the following should be
smoke-tested once on a normal network:

1. `jw languages` — mediator language list and JWT-less endpoints reachable.
2. `jw search kingdom` — token fetch from `/tokens/jworg.jwt`, real TTL, and
   the 401-refresh path.
3. `jw search -e wol '(Matthew 24:14)'` and `jw bible cited "Jer 31:15"` — the
   parenthetical citation syntax, the result markup against the selectors in
   `internal/api/wol/search.go`, and the `fc[]` category filter. The category
   list is language-dependent (German has `mwbr`, English `vern`), so check a
   second language: a code the sent whitelist did not know must trigger one
   corrected retry, not silently missing results. Verified live once against
   `de` (66 hits filtered, 94 unfiltered) and `en` (74) — a large drift in
   those numbers means the filter or the selectors moved. Check the excerpts
   too: the passage under each row must be the document's, not wol's cut
   teaser. 64 of the 66 rows resolved when this was written; the rest keep the
   teaser, which is the intended fallback.
4. `jw bible read -l de "Matthäus 1:1"` — non-English `rsconf`/`lp`
   discovery and localized book-name extraction
   (`internal/api/wol/client.go`, `LocalizedBookNames`).
5. `jw bible notes/xrefs/media/research John 3:16` — study-pane selectors in
   `internal/api/wol/bible.go` (grouped in one `sel*` constant block).
6. `jw bible read --bible-all "Joh 3:16"` — the per-language bible list at
   `/{locale}/wol/bibles/{rsconf}/{lp}` and its card selectors (`Bibles` in
   `internal/api/wol/bible.go`). Which editions a language carries differs, so
   check a second language too (`-l de` has three, English eight).
7. `jw bible media "Luke 2:7"` — a verse picture: the gallery-page selectors in
   `internal/api/wol/gallery.go` (caption, credit, full-size rendition), and
   `jw article 1102025912 --images` for the figure metadata wol states inline.
8. `jw dailytext` — the `.todayItem` markup.
9. `jw dailytext --unfold 1` — an unfolded verse finds its study pane through
   the title wol answers the `/bc/` citation with ("John 3:16"), parsed as a
   reference. A live title in another shape leaves the notes out silently.
10. A video download — confirm the pub-media/mediator `checksum` fields are
    MD5 (that is what the downloader verifies).
11. wol requests from data-center IPs may hit Akamai bot protection; if you
    see 403s, try from a residential connection.

Selectors and URL patterns most likely to drift are deliberately grouped in
constants near the top of each parser file.

## Notes

- Only publicly reachable pages are supported; nothing requires a login.
- Please be considerate with download volume; this tool deliberately rate
  limits and caches.

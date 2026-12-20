package i18n

import (
	"fmt"
	"time"
)

// Messages is every piece of text jw-cli prints itself. Fields holding a "%"
// are fmt format strings; the argument order is fixed by the field comment, so a
// translation may reorder them only with explicit indexes ("%[2]s").
//
// A struct rather than a keyed map on purpose: adding a message is a compile
// error until every language carries it, and a call site cannot mistype a key.
type Messages struct {
	// --- listings ---------------------------------------------------------
	NoResults string // "No results."
	// ResultsOne and ResultsMany take the count and the query.
	ResultsOne  string
	ResultsMany string
	// WolResultsOne and WolResultsMany take the count, the query and the page.
	WolResultsOne  string
	WolResultsMany string
	// WolResultsUnknown takes the query and the page, for a page with no total.
	WolResultsUnknown string
	// CitedResultsOne and CitedResultsMany take the count and the bible
	// reference. A citation search reads every page, so there is no page to
	// name.
	CitedResultsOne  string
	CitedResultsMany string
	// CitedResultsUnknown takes the reference, for a listing with no total.
	CitedResultsUnknown string
	// CitedInHeading heads the passages quoting an unfolded verse; it takes the
	// reference they quote, which is what tells it from the same heading under
	// a reference of that verse.
	CitedInHeading string
	// CitedShort is CitedInHeading without the passage, as a closed section
	// is headed: the passage shows once it is open.
	CitedShort string
	// ExcerptProgress takes the number of documents read and their total.
	ExcerptProgress string
	// PageSuffix takes the page number and the results per page.
	PageSuffix string
	// PageSuffixShort takes the page number.
	PageSuffixShort string
	// SearchHeader takes the query.
	SearchHeader string
	// ImagesIn takes the article title.
	ImagesIn string
	// MediaOn takes the bible reference.
	MediaOn         string
	MediaCategories string
	// MediaDescribed names the category of a category's tracks with audio
	// descriptions, from the category's name.
	MediaDescribed string
	// MediaLatest names the media catalog's latest videos and audio
	// (LatestAudioVideo), which the catalog names in English everywhere.
	MediaLatest string
	// SitePages counts the pages below a section of jw.org's site tree;
	// SiteSection heads the publications' start page tile that leads into the
	// tree, SiteSectionNote says what is there.
	SitePages       string
	SiteSection     string
	SiteSectionNote string

	// --- bible ------------------------------------------------------------
	// BibleRefsIn and NoBibleRefs take the article title.
	BibleRefsIn  string
	NoBibleRefs  string
	ReadOneHint  string
	NoStudyNotes string
	NoCrossRefs  string
	NoResearch   string
	// NotInEditions takes a bible reference and the bible editions that do not
	// carry it, which --bible-all passes over instead of failing on.
	NotInEditions string
	// ContentOf heads what the publications that go through every bible book
	// say about a chapter, part by part; it takes the chapter ("Genesis 3"),
	// or the book for all of it. Study* name those publications in short, as
	// a glossary's is named heading its entry ("Einsichten – Zion"), and
	// NoContent says none of them has anything on it.
	ContentOf       string
	StudyInspired   string
	StudyHighlights string
	StudyHandbook   string
	StudyInsight    string
	NoContent       string

	// --- image metadata ---------------------------------------------------
	// The words an image carries in the page that references it. Printed with
	// every image row and by `jw show <n>` on one, --no-urls or not: the flag
	// hides where the picture is, not what it shows.
	LabelAltText     string
	LabelCredit      string
	LabelImageSize   string
	LabelDescription string
	// LabelCaption, LabelVerses and LabelContext label what --image-meta
	// adds: the caption where the title is something else, the verses a
	// picture goes with, and the text it illustrates.
	LabelCaption string
	LabelVerses  string
	LabelContext string
	// NoImages says a document has no pictures.
	NoImages string
	// ImageFallbackTitle names an image that says nothing about itself and
	// takes the result index, which is what jw show|download takes.
	ImageFallbackTitle string

	// --- media details ----------------------------------------------------
	FilesHeading   string
	LabelLANK      string
	LabelType      string
	LabelDuration  string
	LabelPublished string
	LabelCategory  string
	// LabelLanguages takes the count and a sample of the language symbols.
	LabelLanguages string
	Subtitles      string
	// DownloadHint takes the media item's LANK.
	DownloadHint string
	// DownloadHintIndex takes the result index.
	DownloadHintIndex string
	// PressToDownload is the TUI hint for a directly downloadable item.
	PressToDownload string
	// TranscriptHeading heads the words of a video as its subtitles carry
	// them; LabelSource names the page a text is from, LabelPublication the
	// publication a recording belongs to, PrintedEdition the picture of the
	// printed page.
	TranscriptHeading string
	// TranscriptAIHeading heads the transcript of machine-made subtitles.
	TranscriptAIHeading string
	LabelSource         string
	// LabelVideo names the video of a bible book's introduction.
	LabelVideo       string
	LabelPublication string
	PrintedEdition   string
	// NoMediaText takes the media item's LANK.
	NoMediaText string
	// MediaTextHint takes the media item's LANK.
	MediaTextHint string

	// DownloadHintFiles stands for DownloadHint under a video that has no
	// LANK to download it by — one of a bible book's gallery — so only the
	// numbers of its files are offered.
	DownloadHintFiles string

	// --- languages table --------------------------------------------------
	ColSymbol     string
	ColLocale     string
	ColName       string
	ColVernacular string
	SignLanguage  string // appended to a sign language's name

	// --- downloads --------------------------------------------------------
	// Downloaded takes the saved path.
	Downloaded string
	// Downloading takes the item title (TUI status).
	Downloading string
	// DownloadingLabel is the progress bar's own caption.
	DownloadingLabel string
	// DownloadFailed takes the reason (TUI status).
	DownloadFailed string

	// --- wol pages --------------------------------------------------------
	// DailyTextTitle takes the formatted date.
	DailyTextTitle string
	// MeetingsTitle takes the ISO week and year.
	MeetingsTitle string

	// --- interactive browser ----------------------------------------------
	Loading string
	// ErrorStatus takes the reason.
	ErrorStatus   string
	NoMoreItems   string
	NoMoreResults string
	KeyView       string
	KeyDownload   string
	KeyOpenLink   string
	KeyNextPage   string
	KeyPrevPage   string
	KeyBack       string
	KeyQuit       string
	DetailHelp    string

	// MarginalReference labels a cross reference inside a verse, which the
	// document writes as a bare "+". wol's own name for the feature.
	MarginalReference string
	// MarginalReferencesOf heads the cross references of a verse as a group; it
	// takes the verse they belong to.
	MarginalReferencesOf string
	// MarginalShort is MarginalReferencesOf without the passage, as a closed
	// section is headed: the passage shows once it is open.
	MarginalShort string
	// MarginalReferenceWithSource labels the same thing when the verse it
	// belongs to is known: it takes the reference it points at, then that
	// verse, so a reference reads as itself before it reads as somebody's.
	MarginalReferenceWithSource string

	// --- unfolding citations ------------------------------------------------
	UnfoldHeading string
	// UnfoldConfirm takes the level and the number of requests it needs. That
	// number is an upper bound: verses of the same chapter share the chapter
	// page their study pane comes from, and it is fetched once.
	UnfoldConfirm string
	// StudyNotesHeading labels the study notes printed with an unfolded verse.
	StudyNotesHeading string
	// FootnotesHeading labels the footnotes of an unfolded verse.
	FootnotesHeading string
	// MediaHeading labels the pictures and videos the study bible shows with
	// a verse.
	MediaHeading string
	// TranslationsHeading labels the same verse as the other bibles of the
	// language render it.
	TranslationsHeading string
	// ResearchHeading labels the research-guide entries of an unfolded verse
	// that point at a whole article, which has no passage to unfold.
	ResearchHeading string
	// ResearchGuideHeading and PublicationsIndexHeading head the two indexes of
	// the study bible on a verse whose sections load once opened, before the
	// page has said what it calls them.
	ResearchGuideHeading     string
	PublicationsIndexHeading string
	// IndexHeading heads both indexes of a verse together, each under its
	// own name inside.
	IndexHeading string
	// StudyFailed takes the reason the study pane of a verse could not be read.
	// The verse itself is still printed.
	StudyFailed string
	// UnfoldProgress takes the level, the requests done and the total.
	UnfoldProgress string
	// UnfoldStopped takes the number of references left unexpanded after the
	// expansion was cut short. Reaching the requested depth is not that: it is
	// the normal end of an expansion and goes unremarked.
	UnfoldStopped string
	// UnfoldFailed takes the reason a reference could not be resolved.
	UnfoldFailed string

	// CitedFailed takes the reason the publications quoting a verse could not
	// be listed. It stands where they would have, so a search that failed
	// never reads as nobody quoting the verse.
	CitedFailed string

	// CitedVideosFailed takes the reason the videos quoting a verse could
	// not be searched for; CitedUnread the number of results shown with the
	// search's teaser because their documents could not be read, and so not
	// judged on what they say. Both are notes under a listing, so what it
	// lacks never reads as there being nothing more. ResearchExcerptFailed
	// takes the reason a Research Guide passage could not be read.
	CitedVideosFailed     string
	CitedUnread           string
	ResearchExcerptFailed string

	// --- dates ------------------------------------------------------------
	// Weekdays is indexed by time.Weekday, Months by time.Month minus one.
	Weekdays [7]string
	Months   [12]string
	// FullDate assembles a weekday, day, month name and year.
	FullDate func(weekday string, day int, month string, year int) string

	// --- the web UI (jw serve) ----------------------------------------------
	// The chrome of the server's own pages. It follows the content language the
	// same way the command line's does: German for a German reading, English
	// for everything else.
	UINavHome         string
	UINavSearch       string
	UINavLatest       string
	UINavBible        string
	UINavDailyText    string
	UINavMeetings     string
	UINavMedia        string
	UINavPublications string
	UINavLanguages    string
	UIMenu            string
	UILoading         string
	UILanguage        string
	UILangQuick       string
	UILangAll         string
	UILanguageHint    string
	UIGo              string
	UIChapters        string
	UIChapter         string
	UIAllBooks        string
	UIShow            string
	UIRead            string
	UIFilter          string
	UIOpenOnSite      string
	UIDownload        string
	UISubtitles       string
	UIUnfold          string
	UIUnfoldHint      string
	UIUnfoldHintArt   string
	UIEdition         string
	UIBibleEditions   string
	UIFindRef         string
	UIEngine          string
	UIType            string
	UISort            string
	UIFullExcerpts    string
	// UISearch* name the search's options and what each can be set to:
	// where it searches, which content (jw.org only), the order, and that
	// excerpts are read in full (the online library only).
	UISearchOptions   string
	UISearchContent   string
	UISearchWOL       string
	UISearchAll       string
	UISearchPubs      string
	UISearchVideos    string
	UISearchAudio     string
	UISearchBible     string
	UISearchIndexes   string
	UISortRelevance   string
	UISortNewest      string
	UISortOldest      string
	UISearchJWOrgOnly string
	UISearchWOLOnly   string
	UIPrevPage        string
	UINextPage        string
	UIImages          string
	UIUntitled        string
	UIBackToStart     string
	UISearchHint      string
	UIRefHint         string
	UIArticleHint     string
	UIDateHint        string
	UISymbol          string
	UIIssue           string
	UIYear            string
	UIFormat          string
	// UIFileCount takes the number of files a format comes in.
	UIFileCount     string
	UIBook          string
	UIDuration      string
	UIPublished     string
	UICategory      string
	UIFiles         string
	UIDetails       string
	UIRendition     string
	UISize          string
	UIScrollBack    string
	UIScrollForward string
	UIShowAll       string
	UIOverview      string
	UIMidweek       string
	UIWeekend       string
	// UICard* describe the sections on the start page.
	UICardSearch       string
	UICardLatest       string
	UICardBible        string
	UICardDailyText    string
	UICardMeetings     string
	UICardMedia        string
	UICardPublications string
	// UIExpensive* are the web's form of the confirmation the terminal asks
	// for. UIExpensiveBody takes the level and the number of requests.
	UIExpensiveTitle   string
	UIExpensiveBody    string
	UIUnfoldAnyway     string
	UIWithoutUnfolding string
	// UIUnfold* and the rest are what the page says while it unfolds a verse
	// or a paragraph after it was shown: the buttons, and how far it got.
	// UIUnfoldDepthN takes the depth, UIUnfoldError the error,
	// UIProgressLevel the level and the requests done and planned,
	// UIProgressItems the items done and planned.
	UIUnfoldItem      string
	UIUnfoldAll       string
	UIUnfoldDepth     string
	UIUnfoldDepthN    string
	UIFoldAway        string
	UIOpenAll         string
	UICloseAll        string
	UIStop            string
	UINothingToUnfold string
	// UIEmptySection briefly stands in a section that was opened and turned
	// out to hold nothing, before the section goes.
	UIEmptySection    string
	UIUnfoldError     string
	UIRetry           string
	UIStageStudy      string
	UIStageReferences string
	UIStageCited      string
	UIProgressLevel   string
	UIProgressItems   string
	UIUnfolding       string

	// UIErr* are what a page of the server says in place of an answer of
	// jw.org or wol.jw.org that was not the page asked for — a request line
	// and a status code mean nothing to a reader: that there is no such page,
	// that the site failed (UIErrUpstream takes the status code), could not
	// be reached, or did not answer in time.
	UIErrNotFound    string
	UIErrUpstream    string
	UIErrUnreachable string
	UIErrTimeout     string

	// UIPageArticle and UIPageError name the article page before it shows a
	// document, and a page that failed, in the tab and the bar.
	UIPageArticle string
	UIPageError   string

	// UICited* are the page listing who quotes a verse (jw bible cited): its
	// heading, the hint in its field, and the switch for the videos quoting
	// the verse.
	UICitedTitle  string
	UICitedHint   string
	UICitedVideos string
	// UIScope* choose what the words looked for in the Online Library are
	// found together in: a paragraph or a sentence.
	UIScope    string
	UIScopePar string
	UIScopeSen string
	// UICats* choose the publications a search of the Online Library covers:
	// every one, bibles and indexes included, only some, or all but some;
	// UICatsHint names the codes the last two take.
	UICatsAll     string
	UICatsInclude string
	UICatsExclude string
	UICatsHint    string
	// UIPageSize sets how many results a page of the jw.org search shows.
	UIPageSize string

	// UILazyFallback leads a page read without scripts from a section that
	// loads once opened to a page showing what it would load.
	UILazyFallback string

	// UIAbort stops a loader, UIAborted says what it left.
	UIAbort   string
	UIAborted string
	// UIFollow is the button by a quoting publication's title that loads it.
	UIFollow string
	// UIFollowHere and UIFollowTab are the choices a long press on that
	// button offers: unfold it in place, or read it on a page of its own.
	UIFollowHere string
	UIFollowTab  string
	// UIFollowPage goes to a link's own page; UIFollowSection (%s: the
	// section, as the menu names it) makes it that section's page without
	// leaving this one, which UIOpenedIn then says (UIShow goes there).
	UIFollowPage    string
	UIFollowSection string
	UIOpenedIn      string
	// UIHistory* are what a section's history says: its list of the pages
	// opened in it, a step back and forward through them, taking one off and
	// emptying it.
	UIHistory string
	// UIHistoryShort is UIHistory beside a page's title.
	UIHistoryShort  string
	UIHistoryBack   string
	UIHistoryNext   string
	UIHistoryRemove string
	UIHistoryClear  string
	// UIBibleSearch* head a text search of the bible: the hits and the query,
	// the bibles searched, and the pages read when not all of them were.
	UIBibleSearchHeader    string
	UIBibleSearchEditions  string
	UIBibleSearchTruncated string
	// UIPickBook opens the book picker of the bible's header, UIBooks heads
	// its book grid.
	UIPickBook string
	UIBooks    string
	// UIWeekReading names the mark on the books and chapters of this week's
	// bible reading, the midweek meeting's.
	UIWeekReading string
	// UIPrevBook and UINextBook step the book picker to the book before or
	// after the one it shows.
	UIPrevBook string
	UINextBook string
	// UIWholeChapter reads the whole chapter of a passage that shows part of
	// it; UIWatchVideo leads from what a chapter's heading unfolds to the
	// book introduction's video.
	UIWholeChapter string
	UIWatchVideo   string
	// UIContent heads, with the chapter's number after it, what the
	// publications that go through every bible book say about a chapter, as
	// its heading unfolds it next to the outline.
	UIContent string
	// UIFont* are the text size controls of every page.
	UIFontSmaller string
	UIFontLarger  string
	UIFontReset   string
	// UISettings opens the bar's settings: the text size, the content
	// language and UIRefresh, which reloads the page past the cache;
	// UITextSize heads the text size controls in it.
	UISettings string
	UITextSize string
	UIRefresh  string
	// UITheme heads the theme's choice in the settings: UIThemeLight,
	// UIThemeDark, or UIThemeSystem, which follows the system's.
	UITheme       string
	UIThemeLight  string
	UIThemeDark   string
	UIThemeSystem string
	// UIOutlines switches the headings of a book's outline between the verses
	// of the bible reader on and off, in the settings.
	UIOutlines string
	// UIGlossary switches the marks on the words a glossary explains on and
	// off, in the settings.
	UIGlossary string
	// GlossaryShort names the study bible's glossary in the heading of an
	// entry of it, shorter than the library's title ("Worterklärungen zur
	// Bibel").
	GlossaryShort string
	// UIBackToOverview leads from a page's header to the page above it.
	UIBackToOverview string
	// UILyrics, UIText and UITranscript head the words of a media item: a
	// song's lyrics, the document a recording reads, the transcript its
	// subtitles carry. UIPlayFrom is what a line's time does when pressed.
	UILyrics     string
	UIText       string
	UITranscript string
	// UITranscriptAI heads the transcript of machine-made subtitles.
	UITranscriptAI string
	UIPlayFrom     string
	// UIPublication, UIResolution and UIPrintedEdition label what the page
	// knows of a media item: the publication it belongs to, the picture size
	// of a rendition, the printed page of a song. UIBurnedIn marks a rendition
	// with its subtitles in the picture.
	UIPublication    string
	UIResolution     string
	UIPrintedEdition string
	UIBurnedIn       string

	// UIClip names the stretch of a recording a link asked for (a verse's
	// clip), from and to as a player shows them; UIClipFrom one that runs to
	// the end. UIFromStart plays the whole recording instead.
	UIClip      string
	UIClipFrom  string
	UIFromStart string
	// The page of what is new: its filters, the row of the latest
	// publications on the publications' start page, and what an entry is.
	UILatestAll          string
	UILatestNews         string
	UILatestPublications string
	// UILatestUnreadable says jw.org's list of what is new could not be
	// read, so what is new shows the media alone.
	UILatestUnreadable string
	UIKindVideo        string
	UIKindAudio        string
	UIKindPublication  string
	UIKindIssue        string
	UIKindNews         string
	UIKindArticle      string
}

// Date renders t as a full date in the language's own word order.
func (m *Messages) Date(t time.Time) string {
	return m.FullDate(m.Weekdays[t.Weekday()], t.Day(), m.Months[t.Month()-1], t.Year())
}

// Results renders the result-count header for a search.
func (m *Messages) Results(total int, query string) string {
	return fmt.Sprintf(m.plural(total, m.ResultsOne, m.ResultsMany), total, query)
}

// WolResults renders the result-count header for a wol search. A total of zero
// means the page did not report one.
func (m *Messages) WolResults(total int, query string, page int) string {
	if total <= 0 {
		return fmt.Sprintf(m.WolResultsUnknown, query, page)
	}
	return fmt.Sprintf(m.plural(total, m.WolResultsOne, m.WolResultsMany), total, query, page)
}

// CitedResults renders the result-count header for a citation search: the
// publications quoting a bible reference. A total of zero means the pages did
// not report one.
func (m *Messages) CitedResults(total int, ref string) string {
	if total <= 0 {
		return fmt.Sprintf(m.CitedResultsUnknown, ref)
	}
	return fmt.Sprintf(m.plural(total, m.CitedResultsOne, m.CitedResultsMany), total, ref)
}

func (m *Messages) plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// StudyName names one of the publications that go through every bible book,
// by the key a study carries for it (model.BookStudy.Pub); empty for any
// other.
func (m *Messages) StudyName(pub string) string {
	switch pub {
	case "si":
		return m.StudyInspired
	case "w":
		return m.StudyHighlights
	case "gwt":
		return m.StudyHandbook
	case "it":
		return m.StudyInsight
	}
	return ""
}

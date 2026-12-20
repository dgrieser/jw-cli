package cli

import (
	"strconv"
	"strings"

	"github.com/dgrieser/jw-cli/internal/api/wol"
	"github.com/dgrieser/jw-cli/internal/model"
	"github.com/dgrieser/jw-cli/internal/results"
)

// withCommands names, on every row of a listing that does not name one
// already, the jw command line that opens it: for a script walking the
// listings down to the articles, media and pictures below them.
func withCommands(rs *results.ResultSet) {
	for i := range rs.Items {
		if rs.Items[i].Command == "" {
			rs.Items[i].Command = rowCommand(rs.Kind, rs.Items[i])
		}
	}
}

// rowCommand is the command that opens r, a row of a listing of kind
// listing; empty for a row no command opens (a file, a picture: jw download
// fetches those).
func rowCommand(listing string, r model.Result) string {
	switch {
	case listing == "library" && (r.Kind == wol.LibraryKind || r.Kind == wol.PublicationKind):
		return jwCommand("library", r.Context)
	case listing == "site" && r.Kind == "section":
		return jwCommand("site", r.Context)
	case categoryKeyOf(r) != "":
		return jwCommand("media", "browse", categoryKeyOf(r))
	case isMediaLANK(r.LANK):
		return jwCommand("media", "info", r.LANK)
	case r.Kind == "file" || r.Kind == "image":
		return ""
	case r.DocID != 0:
		return jwCommand("article", strconv.Itoa(r.DocID))
	case r.Kind == "article" && r.WOLLink != "":
		return jwCommand("article", r.WOLLink)
	case r.Kind == "article" && r.JWLink != "":
		return jwCommand("article", r.JWLink)
	}
	return ""
}

// jwCommand is a jw command line, each argument quoted for the shell where it
// needs to be.
func jwCommand(args ...string) string {
	parts := []string{"jw"}
	for _, arg := range args {
		parts = append(parts, shellQuote(arg))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:=,+@%", r)
	}
	if s != "" && strings.IndexFunc(s, func(r rune) bool { return !plain(r) }) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

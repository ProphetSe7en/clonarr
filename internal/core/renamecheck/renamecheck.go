// Package renamecheck decides what a rename would change and whether it is
// safe to do without asking: a folder name that would lose its year or id,
// a file whose new name means another quality or release group than the
// old one, an episode title that was TBA. Pure functions: the caller reads
// the names and the parser results from the Arr and passes them in.
//
// The rules follow riyu963's arr_rename.py (github.com/riyu963/Scripts),
// ported with the author's permission.
package renamecheck

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"clonarr/internal/arr"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

var folder = cases.Fold()

// Fold is s in lower case with its accents stored one way. An accented
// letter like "é" can be one character or a letter plus an accent mark (as
// Macs often store file names); both look the same. Also matches different
// spellings such as "ß" and "ss": right for spotting clashes, not for
// telling a capitals-only change.
func Fold(s string) string { return folder.String(norm.NFC.String(s)) }

// Lowered is like Fold but only lowers capitals.
func Lowered(s string) string { return strings.ToLower(norm.NFC.String(s)) }

// unaccented strips the accents from a Latin, Greek or Cyrillic letter
// ("û" -> "u"). Other scripts keep theirs: a Japanese mark like the one
// making "ト" into "ド" changes the sound.
func unaccented(r rune) string {
	d := []rune(norm.NFD.String(string(r)))
	if len(d) < 2 || d[0] >= 0x530 {
		return string(r)
	}
	for _, m := range d[1:] {
		if norm.NFD.PropertiesString(string(m)).CCC() == 0 {
			return string(r)
		}
	}
	return string(d[0])
}

// Letters is s with only its letters and digits, in lower case and without
// accents, for loose comparisons: a naming format may write "Marnûkh" as
// "Marnukh".
func Letters(s string) string {
	var b strings.Builder
	for _, r := range norm.NFC.String(s) {
		b.WriteString(unaccented(r))
	}
	var out strings.Builder
	for _, r := range b.String() {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			out.WriteRune(r)
		}
	}
	return folder.String(out.String())
}

// idTag is an id in a folder name: {tvdb-81189}, [tmdbid-603], {imdb-tt0133093}.
var idTag = regexp.MustCompile(`(?i)[\[{](tvdb|tmdb|tvmaze|imdb)(?:id)?[-=](tt\d+|\d*)[\]}]`)

// year is a year in brackets: (1999).
var year = regexp.MustCompile(`\((\d{4})\)`)

// special matches an id tag or year (group 1, kept) or one character that is
// not a letter, digit or space.
var special = regexp.MustCompile(`(?i)(` + idTag.String()[4:] + `|` + year.String() + `)|[^\p{L}\p{N}\s]|_`)

// Unpunctuated is name with its special characters removed, except in its
// year and id tags, and runs of spaces made single: "What's Up! (2020)"
// becomes "Whats Up (2020)". An accent mark stored apart from its letter
// stays: "がっこう" must not become "かっこう".
func Unpunctuated(name string) string {
	var b strings.Builder
	last := 0
	for _, m := range special.FindAllStringSubmatchIndex(name, -1) {
		b.WriteString(name[last:m[0]])
		match := name[m[0]:m[1]]
		if m[2] >= 0 {
			b.WriteString(match)
		} else if r := []rune(match); len(r) == 1 && unicode.Is(unicode.M, r[0]) {
			b.WriteString(match)
		}
		last = m[1]
	}
	b.WriteString(name[last:])
	return strings.Join(strings.Fields(b.String()), " ")
}

// idValue makes an id comparable: a number without leading zeros, or other
// ids (IMDb's "tt...") in lower case.
func idValue(v string) string {
	if n, err := strconv.Atoi(v); err == nil {
		return strconv.Itoa(n)
	}
	return strings.ToLower(v)
}

// ParseFolder splits a folder name into its title (lower case, for
// comparing), year (0 for none) and id tags ({"tvdb": "81189"}).
func ParseFolder(name string) (title string, yr int, ids map[string]string) {
	ids = map[string]string{}
	for _, m := range idTag.FindAllStringSubmatch(name, -1) {
		ids[strings.ToLower(m[1])] = idValue(m[2])
	}
	rest := idTag.ReplaceAllString(name, "")
	if ms := year.FindAllStringSubmatchIndex(rest, -1); len(ms) > 0 {
		last := ms[len(ms)-1]
		yr, _ = strconv.Atoi(rest[last[2]:last[3]])
		rest = rest[:last[0]] + rest[last[1]:]
	}
	return strings.Join(strings.Fields(Lowered(rest)), " "), yr, ids
}

// FolderResult is what comparing a folder name with the one the Arr expects
// found. Problems says what is wrong with the current name (empty: it
// matches, or only differs in a way the options let through). Irregular
// says what the new name would lose: such a rename is only done when the
// user picks it. PassedOver says why a name that is not exactly the
// expected one was let through ("capitals", "punctuation").
type FolderResult struct {
	Problems   []string `json:"problems,omitempty"`
	Irregular  []string `json:"irregular,omitempty"`
	PassedOver []string `json:"passedOver,omitempty"`
}

// FolderOptions let small differences through.
type FolderOptions struct {
	IgnoreCase        bool
	IgnorePunctuation bool
}

// PassedOver says how two names that compare equal under the options still
// differ: ["capitals"], ["punctuation"] or both. Empty when identical.
func PassedOver(a, b string) []string {
	switch {
	case a == b:
		return nil
	case Lowered(a) == Lowered(b):
		return []string{"capitals"}
	case Unpunctuated(a) == Unpunctuated(b):
		return []string{"punctuation"}
	}
	return []string{"punctuation", "capitals"}
}

// CheckFolder compares the current folder name with the one the Arr
// expects. itemIDs are the ids the Arr has for the item ("tvdb", "tmdb",
// "tvmaze", "imdb"; empty or missing when it has none).
func CheckFolder(current, expected string, itemIDs map[string]string, opt FolderOptions) FolderResult {
	a, b := current, expected
	if opt.IgnorePunctuation {
		a, b = Unpunctuated(current), Unpunctuated(expected)
	}
	if a == b {
		return FolderResult{PassedOver: PassedOver(current, expected)}
	}
	if Lowered(a) == Lowered(b) {
		var out []string
		if strings.ToLower(a) != strings.ToLower(b) {
			out = append(out, "accents stored differently")
		}
		if !opt.IgnoreCase && norm.NFC.String(a) != norm.NFC.String(b) {
			out = append(out, "capitals differ")
		}
		if len(out) == 0 {
			return FolderResult{PassedOver: PassedOver(current, expected)}
		}
		return FolderResult{Problems: out}
	}

	title, yr, ids := ParseFolder(current)
	wantTitle, wantYear, wantIDs := ParseFolder(expected)
	var out, irregular []string
	if title != wantTitle {
		out = append(out, fmt.Sprintf("title %q should be %q", title, wantTitle))
	}
	switch {
	case yr != 0 && wantYear != 0 && yr != wantYear:
		out = append(out, fmt.Sprintf("year %d should be %d", yr, wantYear))
	case yr == 0 && wantYear != 0:
		out = append(out, "no year")
	}
	for _, k := range sortedKeys(ids) {
		have := idValue(itemIDs[k])
		if itemIDs[k] == "" || have == "0" {
			continue
		}
		if v := ids[k]; v != have {
			if v == "" || v == "0" {
				out = append(out, fmt.Sprintf("empty %s id", k))
			} else {
				out = append(out, fmt.Sprintf("%s id %s should be %s", k, v, have))
			}
		}
	}
	for _, k := range sortedKeys(wantIDs) {
		if _, ok := ids[k]; !ok {
			out = append(out, fmt.Sprintf("no %s id", k))
		}
	}
	if title != "" && wantTitle == "" {
		irregular = append(irregular, "the new name has no title")
	}
	if yr != 0 && wantYear == 0 {
		irregular = append(irregular, fmt.Sprintf("the new name drops the year %d", yr))
	}
	// Only all ids going counts: a scheme that swaps one id for another
	// (tmdb for imdb) is a deliberate choice, not a lost id.
	if len(ids) > 0 && len(wantIDs) == 0 {
		for _, k := range sortedKeys(ids) {
			irregular = append(irregular, fmt.Sprintf("the new name drops the %s id %s", k, ids[k]))
		}
	}
	for _, k := range sortedKeys(wantIDs) {
		if wantIDs[k] == "" || wantIDs[k] == "0" {
			irregular = append(irregular, fmt.Sprintf("the new name has an empty %s id", k))
		}
	}
	if len(out) == 0 {
		out = []string{"formatted differently"}
	}
	return FolderResult{Problems: out, Irregular: irregular}
}

// How folders are named outside the Arr varies more than what the Arr would
// write, so OtherItem reads ids and years in more forms than ParseFolder.
var (
	editionTag = regexp.MustCompile(`(?i)\{edition-[^}]*\}`)
	anyID      = regexp.MustCompile(`(?i)[\[{(]\s*(tvdb|tmdb|tvmaze|imdb)(?:id)?\s*[-=: ]\s*(?:tt)?(\d+)\s*[\]})]`)
	imdbID     = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])tt(\d{5,})`)
	roundYear  = regexp.MustCompile(`\(((?:19|20)\d{2})\)`)
	numberRun  = regexp.MustCompile(`[\p{L}\p{N}]+`)
	yearOnly   = regexp.MustCompile(`^(?:19|20)\d{2}$`)
)

// yearsIn lists the years that stand alone in a name, in order.
func yearsIn(name string) []int {
	var out []int
	for _, w := range numberRun.FindAllString(name, -1) {
		if yearOnly.MatchString(w) {
			n, _ := strconv.Atoi(w)
			out = append(out, n)
		}
	}
	return out
}

func sameID(a, b string) bool {
	trim := func(v string) string { return strings.TrimLeft(strings.TrimPrefix(strings.ToLower(v), "tt"), "0") }
	return trim(a) == trim(b)
}

// OtherItem says why a folder may belong to another movie or series than the
// one the Arr has in it: its name has an id or a year of another. The files
// in it can then be another item's, and the Arr would name them after this
// one. A year the Arr itself puts in the name (some titles have one) is not
// another year.
func OtherItem(current, expected string, itemIDs map[string]string, itemYear int) []string {
	name := editionTag.ReplaceAllString(current, " ")
	ids := map[string]string{}
	add := func(kind, v string) {
		// Of several ids of one kind, one that is the item's is enough.
		if old, ok := ids[kind]; !ok || !sameID(old, itemIDs[kind]) {
			ids[kind] = v
		}
	}
	for _, m := range anyID.FindAllStringSubmatch(name, -1) {
		add(strings.ToLower(m[1]), m[2])
	}
	name = anyID.ReplaceAllString(name, " ")
	for _, m := range imdbID.FindAllStringSubmatch(name, -1) {
		add("imdb", "tt"+m[1])
	}
	var out []string
	for _, k := range sortedKeys(ids) {
		have, v := itemIDs[k], ids[k]
		if have != "" && have != "0" && !sameID(v, "0") && !sameID(v, have) {
			out = append(out, fmt.Sprintf("the folder has %s id %s, not %s", k, v, have))
		}
	}

	// A year in round brackets is the item's year. Without one, any year
	// that stands alone may be it, or a part of the title.
	years := []int{}
	if ms := roundYear.FindAllStringSubmatch(name, -1); len(ms) > 0 {
		y, _ := strconv.Atoi(ms[len(ms)-1][1])
		years = append(years, y)
	} else {
		years = yearsIn(name)
	}
	if itemYear == 0 || len(years) == 0 {
		return out
	}
	known := append(yearsIn(expected), itemYear)
	other := 0
	for _, y := range years {
		if y == itemYear {
			return out
		}
		if !containsYear(known, y) {
			other = y
		}
	}
	if other != 0 {
		out = append(out, fmt.Sprintf("the folder has the year %d, not %d", other, itemYear))
	}
	return out
}

func containsYear(list []int, y int) bool {
	for _, v := range list {
		if v == y {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Slashed turns Windows separators into "/", so Arr paths from a Windows
// host split the same way as Linux ones.
func Slashed(p string) string { return strings.ReplaceAll(p, "\\", "/") }

// File change kinds, for filtering a long list: most renames on a real
// library only change accents or spacing.
const (
	ChangeCapitals    = "capitals"    // only capitals differ
	ChangePunctuation = "punctuation" // only spaces, punctuation and capitals differ
	ChangeAccents     = "accents"     // the letters only lose or gain accents
	ChangeOther       = "other"
)

// alnum is s with only its letters and digits, lower case, accents kept.
func alnum(s string) string {
	var out strings.Builder
	for _, r := range norm.NFC.String(s) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.M, r) {
			out.WriteRune(r)
		}
	}
	return Lowered(out.String())
}

// ChangeKind says what kind of change renaming old to new is, looking at
// the file names (moved reports a change of folder, such as a season folder).
func ChangeKind(old, new string) (kind string, moved bool) {
	old, new = Slashed(old), Slashed(new)
	moved = path.Dir(old) != path.Dir(new)
	a, b := path.Base(old), path.Base(new)
	switch {
	case Lowered(a) == Lowered(b):
		kind = ChangeCapitals
	case alnum(a) == alnum(b):
		kind = ChangePunctuation
	case Letters(a) == Letters(b):
		kind = ChangeAccents
	default:
		kind = ChangeOther
	}
	return kind, moved
}

// OnlyChange returns the part of old that was replaced to make new, and what
// replaced it, both widened to whole words: "S01E01 - TBA.mkv" ->
// "S01E01 - Pilot.mkv" gives ("TBA", "Pilot").
func OnlyChange(old, new string) (string, string) {
	o, n := []rune(old), []rune(new)
	isAlnum := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }
	p := 0
	for p < min(len(o), len(n)) && o[p] == n[p] {
		p++
	}
	for p > 0 && isAlnum(o[p-1]) {
		p--
	}
	s := 0
	for s < min(len(o), len(n))-p && o[len(o)-1-s] == n[len(n)-1-s] {
		s++
	}
	for s > 0 && isAlnum(o[len(o)-s]) {
		s--
	}
	return string(o[p : len(o)-s]), string(n[p : len(n)-s])
}

// tbaAt reports the positions of "TBA" as a word of its own: a space
// before it, and a space, the file extension or the end after it.
// "FOOTBALL" and "TBAx" have none.
func tbaAt(s string) []int {
	var out []int
	for i := 0; ; {
		j := strings.Index(s[i:], "TBA")
		if j < 0 {
			return out
		}
		at := i + j
		after := s[at+3:]
		if at > 0 && s[at-1] == ' ' && (after == "" || after[0] == ' ' || isExtension(after)) {
			out = append(out, at)
		}
		i = at + 3
	}
}

var extension = regexp.MustCompile(`^\.\w+$`)

func isExtension(s string) bool { return extension.MatchString(s) }

func hasTBA(s string) bool { return len(tbaAt(s)) > 0 }

var tbaWord = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])TBA`)

// tbaWords counts "TBA" as a word of its own, whatever separates the words.
func tbaWords(s string) int {
	n := 0
	for _, m := range tbaWord.FindAllStringIndex(s, -1) {
		rest := []rune(s[m[1]:])
		if len(rest) == 0 || !unicode.IsLetter(rest[0]) && !unicode.IsNumber(rest[0]) {
			n++
		}
	}
	return n
}

// BecomesTBA reports whether the new file name says TBA where the old one
// did not: the Arr has no title for the episode (any more). In a file of
// several episodes one title can go while another comes, so there any TBA in
// the new name counts.
func BecomesTBA(old, new string, episodes int) bool {
	if episodes > 1 {
		return tbaWords(path.Base(Slashed(new))) > 0
	}
	return tbaWords(path.Base(Slashed(new))) > tbaWords(path.Base(Slashed(old)))
}

// multiPart is a "(1)" or "Part 1" ending, which Sonarr leaves out when it
// puts several episode titles in one file name.
var multiPart = regexp.MustCompile(`(?i):?\s?(?:\(\d+\)|(?:Part|Pt\.?)\s?\d+)$`)

// JustTitles reports whether text is nothing but the episode titles (in
// episode order), the way Sonarr writes them in a file name: one title, or
// all of them for a file holding several episodes, joined or merged without
// the "(1)" / "Part 1" endings. Text ending in "..." may be any of these cut
// short.
func JustTitles(text string, titles []string) bool {
	var kept []string
	for _, t := range titles {
		if t != "" && t != "TBA" {
			kept = append(kept, t)
		}
	}
	var merged []string
	seen := map[string]bool{}
	for _, t := range kept {
		m := strings.TrimSpace(multiPart.ReplaceAllString(t, ""))
		if !seen[m] {
			seen[m] = true
			merged = append(merged, m)
		}
	}
	forms := map[string]bool{Letters(strings.Join(kept, "")): true, Letters(strings.Join(merged, "")): true}
	for _, t := range kept {
		forms[Letters(t)] = true
	}
	got := Letters(text)
	if got == "" {
		return false
	}
	trimmed := strings.TrimRightFunc(text, unicode.IsSpace)
	if strings.HasSuffix(trimmed, "...") || strings.HasSuffix(trimmed, "…") {
		for f := range forms {
			if f != "" && strings.HasPrefix(f, got) {
				return true
			}
		}
		return false
	}
	return forms[got]
}

// TBA kinds.
const (
	TBAFilled = "tba"    // it only fills in an episode title that used to be TBA
	TBAUnsure = "unsure" // TBA-related but not clear-cut; held for the user
)

// CheckTBA says whether renaming old to new only fills in an episode title
// that was "TBA" (TBAFilled), looks TBA-related but is not clear-cut
// (TBAUnsure, with why), or has nothing to do with TBA (""). titles are the
// file's episode titles in episode order.
func CheckTBA(old, new string, titles []string) (kind, why string) {
	old, new = Slashed(old), Slashed(new)
	moved := path.Dir(old) != path.Dir(new)
	old, new = path.Base(old), path.Base(new)
	if Letters(old) == Letters(new) || !hasTBA(old) {
		return "", ""
	}
	if moved {
		return TBAUnsure, "also changes the season folder"
	}
	for _, t := range titles {
		if hasTBA(" "+t) && !strings.Contains(old, t) {
			return TBAUnsure, "the new title has TBA in it"
		}
	}
	var known []string
	for _, t := range titles {
		if t != "" && t != "TBA" {
			known = append(known, t)
		}
	}
	sort.SliceStable(known, func(i, j int) bool { return len(known[i]) > len(known[j]) })
	known = dedupe(known)
	back := new
	if len(known) > 0 {
		parts := make([]string, len(known))
		for i, k := range known {
			parts[i] = regexp.QuoteMeta(k)
		}
		back = regexp.MustCompile(strings.Join(parts, "|")).ReplaceAllString(new, "TBA")
	}
	if back == old && back != new {
		return TBAFilled, ""
	}
	was, now := OnlyChange(old, new)
	if was == "TBA" && !hasTBA(" "+now+" ") && JustTitles(now, titles) {
		return TBAFilled, ""
	}
	if len(tbaAt(old)) <= len(tbaAt(new)) {
		return "", ""
	}
	if len(known) == 0 {
		return TBAUnsure, "no episode titles to check against"
	}
	if was == "TBA" {
		return TBAUnsure, "the new name is not just the episode title"
	}
	return TBAUnsure, "more than the title changes"
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	out := s[:0]
	for _, v := range s {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// sourceWords are the words a file name uses for where a release came from.
// The Arr's parser always gives a source and resolution, guessing from the
// extension when the name has none, so only the ones the name really has
// are compared.
var sourceWords = map[string]bool{
	"hdtv": true, "sdtv": true, "pdtv": true, "dsr": true, "tvrip": true, "web": true, "webdl": true,
	"webrip": true, "bluray": true, "bdrip": true, "brrip": true, "remux": true, "dvd": true, "dvdrip": true,
	"rawhd": true, "cam": true, "telesync": true, "telecine": true, "workprint": true, "dvdscr": true, "screener": true,
}

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// NameFacts is what a file name really says, read by the Arr's parser:
// empty fields are things the name does not have.
type NameFacts struct {
	Quality    string
	Resolution int
	Source     string
	Group      string
	Languages  string
	Episodes   string
	// Absolute and AirDate are how anime and daily shows are numbered.
	Absolute string
	AirDate  string
	Edition  string
}

// Facts keeps from a parser result only what the name itself has.
func Facts(name string, p *arr.ArrParseResult) *NameFacts {
	if p == nil || p.Info() == nil {
		return nil
	}
	info := p.Info()
	low := strings.ToLower(name)
	words := map[string]bool{}
	for _, w := range nonAlnum.Split(low, -1) {
		words[w] = true
	}
	for _, w := range []string{"web-dl", "blu-ray", "raw-hd"} {
		if strings.Contains(low, w) {
			words[strings.ReplaceAll(w, "-", "")] = true
		}
	}
	hasSource := false
	for w := range words {
		if sourceWords[w] {
			hasSource = true
			break
		}
	}
	f := &NameFacts{Edition: info.Edition}
	if info.Quality != nil {
		q := info.Quality.Quality
		f.Quality = q.Name
		res := q.Resolution
		if res != 0 && (words[strconv.Itoa(res)+"p"] || res == 2160 && (words["4k"] || words["uhd"])) {
			f.Resolution = res
		}
		if hasSource {
			var parts []string
			for _, x := range []string{q.Source, q.Modifier} {
				if x != "" && x != "none" {
					parts = append(parts, x)
				}
			}
			f.Source = strings.Join(parts, "/")
		}
	}
	if g := info.ReleaseGroup; g != "" {
		stem := strings.TrimSuffix(name, path.Ext(name))
		q := regexp.QuoteMeta(g)
		if regexp.MustCompile(`(?i)(?:^\[` + q + `\]|-` + q + `$|\[` + q + `\]$)`).MatchString(stem) {
			f.Group = g
		}
	}
	var langs []string
	for _, l := range info.Languages {
		if l.Name != "" && l.Name != "Unknown" {
			langs = append(langs, l.Name)
		}
	}
	sort.Strings(langs)
	f.Languages = strings.Join(langs, ", ")
	if len(info.EpisodeNumbers) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "S%02d", info.SeasonNumber)
		for _, e := range info.EpisodeNumbers {
			fmt.Fprintf(&b, "E%02d", e)
		}
		f.Episodes = b.String()
	}
	if len(info.AbsoluteEpisodeNumbers) > 0 {
		f.Absolute = strings.Trim(fmt.Sprint(info.AbsoluteEpisodeNumbers), "[]")
	}
	if len(info.AirDate) >= 10 {
		f.AirDate = info.AirDate[:10]
	}
	return f
}

// FileChanges lists what renaming changes besides the title, as the parser
// reads the two names: "quality HDTV-1080p -> HDTV-720p", "group A -> B",
// "language ...", "episode ...", "edition ...". Only what both names have
// counts: something only one name has is the naming format changing, not
// the file. A change here means the Arr's record of the file changed since
// it was named (another release, a re-import), and renaming would hide it.
func FileChanges(a, b *NameFacts) []string {
	if a == nil || b == nil {
		return nil
	}
	var out []string
	if a.Resolution != 0 && b.Resolution != 0 && a.Resolution != b.Resolution ||
		a.Source != "" && b.Source != "" && a.Source != b.Source {
		out = append(out, fmt.Sprintf("quality %s -> %s", a.Quality, b.Quality))
	}
	for _, f := range []struct{ label, x, y string }{
		{"group", a.Group, b.Group}, {"edition", a.Edition, b.Edition},
	} {
		if f.x != "" && f.y != "" && Fold(f.x) != Fold(f.y) {
			out = append(out, fmt.Sprintf("%s %s -> %s", f.label, f.x, f.y))
		}
	}
	if ch := EpisodeChange(a, b); ch != "" {
		out = append(out, ch)
	}
	if a.Languages != "" && b.Languages != "" && a.Languages != b.Languages {
		out = append(out, fmt.Sprintf("language %s -> %s", a.Languages, b.Languages))
	}
	return out
}

// EpisodeChange is the part of FileChanges about which episode it is: by
// season and episode, absolute number or air date, whichever both names
// have. Empty when they agree.
func EpisodeChange(a, b *NameFacts) string {
	if a == nil || b == nil {
		return ""
	}
	for _, f := range []struct{ label, x, y string }{
		{"episode", a.Episodes, b.Episodes}, {"absolute episode", a.Absolute, b.Absolute}, {"air date", a.AirDate, b.AirDate},
	} {
		if f.x != "" && f.y != "" && f.x != f.y {
			return fmt.Sprintf("%s %s -> %s", f.label, f.x, f.y)
		}
	}
	return ""
}

// CustomFormatChange says how the custom formats and score the Arr gives a
// name would change with the rename: formats gained and lost, and the score
// before and after. Empty when nothing changes. Happens when a naming format
// drops something a custom format matches on, such as the release group or
// a streaming service.
func CustomFormatChange(old, new *arr.ArrParseResult) string {
	if old == nil || new == nil {
		return ""
	}
	had, has := map[string]bool{}, map[string]bool{}
	for _, c := range old.CustomFormats {
		had[c.Name] = true
	}
	for _, c := range new.CustomFormats {
		has[c.Name] = true
	}
	var gained, lost []string
	for n := range has {
		if !had[n] {
			gained = append(gained, n)
		}
	}
	for n := range had {
		if !has[n] {
			lost = append(lost, n)
		}
	}
	sort.Strings(gained)
	sort.Strings(lost)
	var parts []string
	if len(lost) > 0 {
		parts = append(parts, "loses "+strings.Join(lost, ", "))
	}
	if len(gained) > 0 {
		parts = append(parts, "gains "+strings.Join(gained, ", "))
	}
	if old.CustomFormatScore != new.CustomFormatScore {
		parts = append(parts, fmt.Sprintf("score %d -> %d", old.CustomFormatScore, new.CustomFormatScore))
	}
	return strings.Join(parts, "; ")
}

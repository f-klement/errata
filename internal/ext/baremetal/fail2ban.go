package baremetal

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/f-klement/errata/internal/plugin/wire"
)

// fail2ban: {jail: <name>} runs fail2ban-client status <name> (#373), whose
// text the plugin reads here into a JSON document that json reads. status
// joins the files a jail watches, and what it holds banned, with a space,
// which a path and a ban's id may hold, so where either list holds a space
// the plugin runs a second command that writes one per line: get <name>
// logpath for the files, get <name> banip --with-time for the bans. For a
// jail that runs it also reads the filter's regular expressions and the
// jail's actions, which status does not name: get <name> failregex, get
// <name> ignoreregex and get <name> actions (#377). It is measured against
// fail2ban 1.1.0 (Debian 13): the tree its Beautifier writes for each
// command read in its source, and its answers captured in a lab for a jail
// on files and one on the journal, a jail that is not there and a server
// that is not running, and in a lab server of its own for the regular
// expressions and the actions of jails with none, one and two actions.

// f2bJail is what fail2ban names: one jail, and for a read of one of its
// actions (f2baction.go), the action and the properties of it to read.
// Action is a pointer so an empty name written is refused, not read as
// none (checkF2bAction).
type f2bJail struct {
	Jail       string   `json:"jail"`
	Action     *string  `json:"action,omitempty"`
	Properties []string `json:"properties,omitempty"`
}

// jailName is a jail's name the plugin hands fail2ban-client: a letter, a
// digit or _, then letters, digits and ._@+-. fail2ban takes any section
// name of its config as a jail's, and the server looks the name up as
// given, so this is narrower than fail2ban: it keeps the words
// errata.lock and a sudoers line take (ADR 0039), and a leading -, as
// fail2ban-client reads --all after status as every jail rather than one.
// No / either, since the name is a name of the reply's path.
var jailName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+-]*$`)

// maxJail is the longest jail name the plugin takes. fail2ban sets none;
// this keeps a name, and the path it names, well inside what a reply's
// path and a lock line hold.
const maxJail = 255

// fail2banModule is fail2ban: a jail, {jail}, read strictly (parseJail)
// into jail, whose status the read replies as a JSON document.
var fail2banModule = module{
	key: "fail2ban", takes: "a jail as {jail: sshd}, or properties of its action as {jail: sshd, action: nftables, properties: [actionban]}",
	set:       func(s Spec) bool { return s.Fail2ban != nil },
	modifiers: noModifiers,
	parse: func(s *Spec) error {
		j, err := parseJail(s.Fail2ban)
		s.jail, s.f2bAction, s.f2bProps = j.Jail, j.action(), j.Properties
		return err
	},
	path:     f2bPath,
	kind:     always(kindTool),
	tool:     fail2banTool,
	sudo:     sudoTool,
	document: f2bDocumentOf,
	exists:   f2bExists,
}

// f2bExists is exists' refusal of s, naming the field of its document
// that says whether the thing it names is there: running for a jail, and
// present for an action.
func f2bExists(s Spec) error {
	reader := "json, such as json: {path: running}, which is false for a jail the server does not run"
	if s.f2bAction != "" {
		reader = "json, such as json: {path: present}, which is false for an action the jail does not have"
	}
	return alwaysReplies(fail2banTool, reader)(s)
}

// fail2banTool is the tool read of s's jail, or of its action where s
// names one (f2bActionTool).
func fail2banTool(s Spec) tool {
	if s.f2bAction != "" {
		return f2bActionTool(s)
	}
	return tool{key: "fail2ban", argv: []string{"fail2ban-client", "status", s.jail}, more: f2bMore(s.jail), check: run.fail2banReply, absent: run.f2bAbsent}
}

// f2bPath is the reply's path of s's jail, or of its action.
func f2bPath(s Spec) (string, error) {
	if s.f2bAction != "" {
		return "/fail2ban/" + s.jail + "/" + s.f2bAction + ".json", nil
	}
	return "/fail2ban/" + s.jail + ".json", nil
}

// f2bDocumentOf is the document s's read replies: its jail's, or its
// action's.
func f2bDocumentOf(s Spec) document {
	if s.f2bAction != "" {
		return document{"fail2ban jail " + s.jail + " action " + s.f2bAction, "present"}
	}
	return document{"fail2ban jail " + s.jail, "running"}
}

// parseJail reads raw, the object's fail2ban, strictly, as the object
// itself is read: a jail's name, required, and an action with the
// properties of it to read, which go together (checkF2bAction). No
// fail2ban is no jail.
func parseJail(raw json.RawMessage) (f2bJail, error) {
	if raw == nil {
		return f2bJail{}, nil
	}
	var j f2bJail
	if err := wire.DecodeSpec(raw, &j); err != nil {
		return f2bJail{}, fmt.Errorf("fail2ban names a jail as {jail: sshd}, or properties of its action as {jail: sshd, action: nftables, properties: [actionban]}: %w", err)
	}
	if len(j.Jail) > maxJail || !jailName.MatchString(j.Jail) {
		return f2bJail{}, fmt.Errorf("fail2ban jail %q is no jail name the plugin hands fail2ban-client: a letter, a digit or _, then letters, digits and ._@+-, at most %d", j.Jail, maxJail)
	}
	return j, checkF2bAction(j)
}

// f2bDoc is the document of a jail: its name, whether the server runs it,
// and for one it runs, its filter's and its actions' status.
type f2bDoc struct {
	Jail    string      `json:"jail"`
	Running string      `json:"running"`
	Filter  *f2bFilter  `json:"filter,omitempty"`
	Actions *f2bActions `json:"actions,omitempty"`
}

// f2bFilter is a jail's filter as status writes it: the failures it
// holds now and has counted, and what it watches: the files of a jail on
// files, or the journal's matches, each a list of terms that all match,
// of a jail on the journal. Each of those two is a pointer so a list of
// none is still written, as [], and the other left out. FailRegex and
// IgnoreRegex are the filter's regular expressions as the server holds
// them, by get failregex and get ignoreregex, with <HOST> and fail2ban's
// other tags replaced. Journal matches nothing splits for sure, and a list
// of regular expressions whose numbering breaks, are named under Unknown,
// as stat's document names the fields it cannot give (bareStat), and left
// out in protocol 4, or in 7 written whole and marked not literal
// (unsure): a rule over them finds no value or an unknown one, never a
// list it could pass on, and the rest of the document still reads.
type f2bFilter struct {
	CurrentlyFailed string      `json:"currently_failed"`
	TotalFailed     string      `json:"total_failed"`
	FileList        *[]string   `json:"file_list,omitempty"`
	JournalMatches  *[][]string `json:"journal_matches,omitempty"`
	FailRegex       *[]string   `json:"failregex,omitempty"`
	IgnoreRegex     *[]string   `json:"ignoreregex,omitempty"`
	Unknown         []string    `json:"unknown,omitempty"`

	// wholeFail and wholeIgnore are the regular expressions of a list
	// whose numbering breaks, as one text, which unsure writes.
	wholeFail, wholeIgnore *[]string
}

// f2bActions is a jail's actions as status writes them: the bans it holds
// now and has counted, and what it holds banned; and the names of its
// actions, by get actions, which are named under Unknown where nothing
// splits them for sure (f2bActionNames), and left out in protocol 4, or in
// 7 written whole and marked not literal (unsure).
type f2bActions struct {
	CurrentlyBanned string    `json:"currently_banned"`
	TotalBanned     string    `json:"total_banned"`
	BannedIPList    []string  `json:"banned_ip_list"`
	Names           *[]string `json:"names,omitempty"`
	Unknown         []string  `json:"unknown,omitempty"`

	// whole is the list get actions wrote, as one name, where nothing
	// splits it for sure, which unsure writes.
	whole *[]string
}

// f2bLines are the prefixes of the lines status <jail> writes after the
// first: two headings, Filter and Actions, with nothing after them, and
// the values under each. The fourth is File list for a jail on files and
// Journal matches for one on the journal (FileFilter.status,
// FilterSystemd.status).
var f2bLines = []string{
	"|- Filter",
	"|  |- Currently failed:\t",
	"|  |- Total failed:\t",
	"|  `- ",
	"`- Actions",
	"   |- Currently banned:\t",
	"   |- Total banned:\t",
	"   `- Banned IP list:\t",
}

// f2bMore are the commands a fail2ban read of jail may run after status:
// get <jail> logpath, at 0, and get <jail> banip --with-time, at 1, where
// a list status writes holds a space; and for a jail that runs, get <jail>
// failregex, ignoreregex and actions, at f2bFailregex, f2bIgnoreregex
// and f2bActionsAt.
func f2bMore(jail string) [][]string {
	return [][]string{
		{"fail2ban-client", "get", jail, "logpath"},
		{"fail2ban-client", "get", jail, "banip", "--with-time"},
		{"fail2ban-client", "get", jail, "failregex"},
		{"fail2ban-client", "get", jail, "ignoreregex"},
		{"fail2ban-client", "get", jail, "actions"},
	}
}

// The indexes in f2bMore of the commands a read of a running jail always
// runs.
const (
	f2bFailregex   = 2
	f2bIgnoreregex = 3
	f2bActionsAt   = 4
)

// f2bCount is a count status writes, a whole number in decimal.
var f2bCount = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)

// f2bField is what opens a term of the journal's matches: a field of the
// journal and =.
var f2bField = regexp.MustCompile(`^[A-Z0-9_]+=`)

// fail2banReply is the reply of fail2ban-client status <jail>: its JSON
// document, once every line is one status writes for the jail asked for,
// and every value one the document can hold unchanged. more answers the
// commands of f2bMore, for a list status writes that holds a space.
func (r run) fail2banReply(data []byte, more toolMore) ([]byte, error) {
	if text := string(data); strings.ToValidUTF8(text, "") != text {
		return nil, errors.New("text that is not UTF-8, which a record cannot hold unchanged")
	}
	if len(data) == 0 {
		return nil, errors.New("nothing, where it writes the jail's status")
	}
	lines, err := tableLines(data, "the answer")
	if err != nil {
		return nil, err
	}
	values, err := f2bValues(lines, r.spec.jail)
	if err != nil {
		return nil, err
	}
	doc, err := f2bDocument(r.spec.jail, values, more)
	if err != nil {
		return nil, err
	}
	if r.spec.marks {
		doc.Filter.unsure(values[3])
		doc.Actions.unsure()
	}
	return json.Marshal(doc)
}

// f2bValues is what follows each prefix of f2bLines in lines, the status
// of jail, once the first line names jail and every other line is the
// one status writes there; the two headings hold nothing after theirs.
func f2bValues(lines []string, jail string) ([]string, error) {
	if want := "Status for the jail: " + jail; lines[0] != want {
		return nil, fmt.Errorf("%q, where it writes %q", lines[0], want)
	}
	if len(lines) != len(f2bLines)+1 {
		return nil, fmt.Errorf("%d lines after the first, where it writes %d", len(lines)-1, len(f2bLines))
	}
	values := make([]string, len(f2bLines))
	for i, prefix := range f2bLines {
		v, ok := strings.CutPrefix(lines[i+1], prefix)
		if heading := i == 0 || i == 4; !ok || heading && v != "" {
			return nil, fmt.Errorf("%q, where it writes %q", lines[i+1], prefix+"...")
		}
		values[i] = v
	}
	return values, nil
}

// f2bDocument is the document of a running jail from the values of its
// status lines, by f2bLines, more's answers where a list holds a space,
// and its answers for the filter's regular expressions and the actions'
// names. It asks more in the order of f2bMore, so the commands run in the
// order the sudoers lines name them.
func f2bDocument(jail string, values []string, more toolMore) (f2bDoc, error) {
	for _, i := range []int{1, 2, 5, 6} {
		if !f2bCount.MatchString(values[i]) {
			return f2bDoc{}, fmt.Errorf("the count %q, which is no whole number", values[i])
		}
	}
	filter := &f2bFilter{CurrentlyFailed: values[1], TotalFailed: values[2]}
	if err := filter.watch(values[3], more); err != nil {
		return f2bDoc{}, err
	}
	banned, err := f2bBans(values[7], values[5], more)
	if err != nil {
		return f2bDoc{}, err
	}
	if err := filter.regexes(more); err != nil {
		return f2bDoc{}, err
	}
	actions := &f2bActions{CurrentlyBanned: values[5], TotalBanned: values[6], BannedIPList: banned}
	if err := actions.name(jail, more); err != nil {
		return f2bDoc{}, err
	}
	return f2bDoc{Jail: jail, Running: "true", Filter: filter, Actions: actions}, nil
}

// regexes sets f's failregex and ignoreregex from what get failregex and
// get ignoreregex, more's f2bFailregex and f2bIgnoreregex, wrote, or names
// a list unknown, and keeps it whole, where its numbering breaks
// (f2bRegexes).
func (f *f2bFilter) regexes(more toolMore) error {
	var err error
	if f.FailRegex, f.wholeFail, err = f.regexOf(more, f2bFailregex, "failregex"); err != nil {
		return err
	}
	f.IgnoreRegex, f.wholeIgnore, err = f.regexOf(more, f2bIgnoreregex, "ignoreregex")
	return err
}

// regexOf is the list of regular expressions the command of more at i,
// get <jail> <what>, wrote (f2bRegexes): the list where it is sure, else
// what is named under f's Unknown and the list is the second, whole.
func (f *f2bFilter) regexOf(more toolMore, i int, what string) (sure, whole *[]string, err error) {
	data, err := more(i)
	if err != nil {
		return nil, nil, err
	}
	list, ok, err := f2bRegexes(data, "get "+what)
	switch {
	case err != nil:
		return nil, nil, fmt.Errorf("a running jail, and get %s wrote %w", what, err)
	case !ok:
		f.Unknown = append(f.Unknown, what)
		return nil, &list, nil
	}
	return &list, nil, nil
}

// f2bRegexes reads what get <jail> failregex or ignoreregex wrote, where:
// No regular expression is defined, for none, or The following regular
// expression are defined:, then a line for each, |- [i]: before each but
// the last and `- [i]: before it, i counting from 0. A regular expression
// may hold a line break (set <jail> addignoreregex takes one, measured),
// whose text then prints as lines of its own, but no such text passes:
// a line it writes before the last one's must carry the next number, which
// the next real line carries too, and one it writes after the last one's
// leaves that line, which opens on `-, short of the end. So every list
// that passes is the server's, one expression a line, and is sure. A list
// under the heading whose numbering breaks is not sure, and is the lines
// after the heading as one text: fail2ban writes it for a regular
// expression holding a line break. Another heading, or none, is an error.
func f2bRegexes(data []byte, where string) ([]string, bool, error) {
	if text := string(data); strings.ToValidUTF8(text, "") != text {
		return nil, false, errors.New("text that is not UTF-8, which a record cannot hold unchanged")
	}
	lines, err := tableLines(data, where)
	if err != nil {
		return nil, false, err
	}
	if len(lines) == 1 && lines[0] == "No regular expression is defined" {
		return []string{}, true, nil
	}
	if len(lines) < 2 || lines[0] != "The following regular expression are defined:" {
		return nil, false, fmt.Errorf("%q, where it writes The following regular expression are defined: and one a line, or No regular expression is defined", data)
	}
	if list, ok := f2bNumbered(lines[1:]); ok {
		return list, true, nil
	}
	return []string{strings.Join(lines[1:], "\n")}, false, nil
}

// f2bNumbered are the regular expressions of lines, the lines get
// failregex writes after its heading: each after |- and its number in
// brackets, counting from 0, and the last after `- and its number; false
// where a line is not so.
func f2bNumbered(lines []string) ([]string, bool) {
	var list []string
	for i, line := range lines {
		branch := "|- "
		if i == len(lines)-1 {
			branch = "`- "
		}
		regex, ok := strings.CutPrefix(line, branch+"["+strconv.Itoa(i)+"]: ")
		if !ok {
			return nil, false
		}
		list = append(list, regex)
	}
	return list, true
}

// name sets a's names from what get <jail> actions, more's f2bActionsAt,
// wrote, or names them unknown where nothing splits them for sure
// (f2bActionNames).
func (a *f2bActions) name(jail string, more toolMore) error {
	data, err := more(f2bActionsAt)
	if err != nil {
		return err
	}
	names, sure, err := f2bActionNames(data, jail)
	if err != nil {
		return fmt.Errorf("a running jail, and get actions wrote %w", err)
	}
	if sure {
		a.Names = &names
	} else {
		a.Unknown, a.whole = []string{"names"}, &names
	}
	return nil
}

// unsure writes, for a reply of protocol 7, the names a left out as
// unknown: the list get actions wrote, as one name, which the reply marks
// not literal (marks.go), so a rule over them is unknown rather than
// empty.
func (a *f2bActions) unsure() {
	if a.Names == nil {
		a.Names = a.whole
	}
}

// f2bActionNames reads what get <jail> actions wrote: No actions for jail
// <jail>, for none, or The jail <jail> has the following actions:, a line
// break and the names joined by ", " (beautifier.py, 1.1.0). A name may
// hold ", ", and a line break too: the server takes any name for set
// <jail> addaction (measured, "a, b"), and the config any actname. No
// other command lists them, and status counts none, so a list that holds
// ", " may be two names or one, and is not sure; nor is one that holds a
// line break, and is the list as one name. Any other list is one name.
func f2bActionNames(data []byte, jail string) ([]string, bool, error) {
	text := string(data)
	if strings.ToValidUTF8(text, "") != text {
		return nil, false, errors.New("text that is not UTF-8, which a record cannot hold unchanged")
	}
	text, ok := strings.CutSuffix(text, "\n")
	switch {
	case !ok:
		return nil, false, fmt.Errorf("%q, which has no line break at its end", data)
	case text == "No actions for jail "+jail:
		return []string{}, true, nil
	}
	list, ok := strings.CutPrefix(text, "The jail "+jail+" has the following actions:\n")
	switch {
	case !ok:
		return nil, false, fmt.Errorf("%q, where it writes %q and the actions, or %q", data, "The jail "+jail+" has the following actions:", "No actions for jail "+jail)
	case strings.Contains(list, ", ") || strings.Contains(list, "\n"):
		return []string{list}, false, nil
	}
	return []string{list}, true, nil
}

// watch sets what f watches from watched, status's line for it: File
// list, or Journal matches, which are left out and named unknown where
// nothing splits them for sure (f2bMatches).
func (f *f2bFilter) watch(watched string, more toolMore) error {
	if list, ok := strings.CutPrefix(watched, "File list:\t"); ok {
		files, err := f2bFiles(list, more)
		f.FileList = &files
		return err
	}
	list, ok := strings.CutPrefix(watched, "Journal matches:\t")
	if !ok {
		return fmt.Errorf("%q, where it writes File list or Journal matches", watched)
	}
	matches, sure, err := f2bMatches(list)
	if sure {
		f.JournalMatches = &matches
	} else {
		f.Unknown = []string{"journal_matches"}
	}
	return err
}

// unsure writes, for a reply of protocol 7, the Journal matches f left
// out as unknown: the list status wrote, as one term of one group, and a
// list of regular expressions left out, as one expression (regexes);
// the reply marks them not literal (marks.go), so a rule over them is
// unknown rather than empty. watched is status's line for what f watches.
func (f *f2bFilter) unsure(watched string) {
	if f.JournalMatches == nil && slices.Contains(f.Unknown, "journal_matches") {
		list := strings.TrimPrefix(watched, "Journal matches:\t")
		f.JournalMatches = &[][]string{{list}}
	}
	if f.FailRegex == nil {
		f.FailRegex = f.wholeFail
	}
	if f.IgnoreRegex == nil {
		f.IgnoreRegex = f.wholeIgnore
	}
}

// f2bFiles reads the files of File list, which status joins with a
// space. A list with no space is one path, or none. A path may hold a
// space, so a list with one is read from get <jail> logpath, more's 0,
// which writes one path a line (f2bLogpath). Each file must be an absolute
// path, as fail2ban holds them.
func f2bFiles(list string, more toolMore) ([]string, error) {
	files := []string{}
	switch {
	case strings.Contains(list, " "):
		data, err := more(0)
		if err != nil {
			return nil, err
		}
		if files, err = f2bLogpath(data, list); err != nil {
			return nil, fmt.Errorf("the File list %q, and get logpath wrote %w", list, err)
		}
	case list != "":
		files = []string{list}
	}
	for _, f := range files {
		if !strings.HasPrefix(f, "/") {
			return nil, fmt.Errorf("the File list %q, whose file %q is no absolute path", list, f)
		}
	}
	return files, nil
}

// f2bLogpath reads what get <jail> logpath wrote, for a File list that
// holds a space: Current monitored log file(s):, then a line for each
// path, |- before each but the last and `- before it. Joined by a space,
// the paths must be list, what status wrote: status writes its nine lines
// alone, so none of its paths holds a line break, and a path that would
// write a line of its own here is not among them. A file added or dropped
// between the two commands makes them differ, and the rule unknown.
func f2bLogpath(data []byte, list string) ([]string, error) {
	lines, err := tableLines(data, "get logpath")
	if err != nil {
		return nil, err
	}
	if len(lines) < 2 || lines[0] != "Current monitored log file(s):" {
		return nil, fmt.Errorf("%q, where it writes Current monitored log file(s): and a path a line", data)
	}
	var paths []string
	for i, line := range lines[1:] {
		prefix := "|- "
		if i == len(lines)-2 {
			prefix = "`- "
		}
		path, ok := strings.CutPrefix(line, prefix)
		if !ok {
			return nil, fmt.Errorf("%q, where it writes %q and a path", line, prefix)
		}
		paths = append(paths, path)
	}
	if strings.Join(paths, " ") != list {
		return nil, fmt.Errorf("the paths %q, which joined by a space are not the File list", paths)
	}
	return paths, nil
}

// f2bMatches reads Journal matches, its groups joined by " + " and each
// group's terms by a space (FilterSystemd.status); get <jail> journalmatch
// joins them the same way, so no command writes them apart. A term is a
// field of the journal, = and a value, and its value may hold a space,
// " + " among them, as a term quoted in the filter's journalmatch does.
// So a space followed by a field and = may start another term or another
// group, or go on with a value, and nothing tells which: the list is not
// sure, and the jail's document leaves it out (f2bFilter). Any other space
// is a value's, which no term can start, so the list is one term, as
// status writes it. None is empty. A list that does not open on a field
// and = is none fail2ban writes, since journald takes no such term, and
// is an error.
func f2bMatches(list string) ([][]string, bool, error) {
	if list == "" {
		return [][]string{}, true, nil
	}
	if !f2bField.MatchString(list) {
		return nil, false, fmt.Errorf("the Journal matches %q, which do not start with a field of the journal and =", list)
	}
	for _, word := range strings.Split(list, " ")[1:] {
		if f2bField.MatchString(word) {
			return nil, false, nil
		}
	}
	return [][]string{{list}}, true, nil
}

// f2bBans reads the Banned IP list, which status joins with a space, and
// count, its Currently banned. A list with no space is one ban, or none.
// A ban's id may hold a space, fail2ban's own banip command takes any, so
// a list with one is read from get <jail> banip --with-time, more's 1,
// which writes one ban a line (f2bBanLines).
func f2bBans(list, count string, more toolMore) ([]string, error) {
	switch {
	case strings.Contains(list, " "):
		data, err := more(1)
		if err != nil {
			return nil, err
		}
		bans, err := f2bBanLines(data, count)
		if err != nil {
			return nil, fmt.Errorf("the Banned IP list %q, and get banip --with-time wrote %w", list, err)
		}
		return bans, nil
	case list != "":
		return []string{list}, nil
	}
	return []string{}, nil
}

// f2bBanLine is a line get <jail> banip --with-time writes: the ban's id,
// a blank and a tab, when it began, + its length in seconds, = when it
// ends (BanManager.getBanList), the times as time2str writes them.
var f2bBanLine = regexp.MustCompile(`^(.+) \t[0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2} \+ -?[0-9]+ = [0-9]{4}-[0-9]{2}-[0-9]{2} [0-9]{2}:[0-9]{2}:[0-9]{2}$`)

// f2bBanLines reads what get <jail> banip --with-time wrote: a line for
// each ban, by when it ends, which must number count, status's Currently
// banned. status writes its nine lines alone, so no id it counted holds a
// line break; a ban added or lifted between the two commands makes the
// count differ, and the rule unknown.
func f2bBanLines(data []byte, count string) ([]string, error) {
	if text := string(data); strings.ToValidUTF8(text, "") != text {
		return nil, errors.New("text that is not UTF-8, which a record cannot hold unchanged")
	}
	lines, err := tableLines(data, "get banip")
	if err != nil {
		return nil, err
	}
	var bans []string
	for _, line := range lines {
		m := f2bBanLine.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("%q, where it writes a ban and its times", line)
		}
		bans = append(bans, m[1])
	}
	if strconv.Itoa(len(bans)) != count {
		return nil, fmt.Errorf("%d bans, where status counted %s", len(bans), count)
	}
	return bans, nil
}

// f2bAbsent is the reply where fail2ban-client status <jail> says the
// server holds no such jail: it exits 255 and writes on stdout Sorry but
// the jail '<jail>' does not exist, as it does for a jail the config
// leaves disabled. That is a value, the jail not running, never unknown;
// a server that is not running fails with another message, which is
// unknown (toolFailed).
func (r run) f2bAbsent(code int, data []byte) ([]byte, bool) {
	if code != 255 || string(data) != "Sorry but the jail '"+r.spec.jail+"' does not exist\n" {
		return nil, false
	}
	reply, err := json.Marshal(f2bDoc{Jail: r.spec.jail, Running: "false"})
	return reply, err == nil
}

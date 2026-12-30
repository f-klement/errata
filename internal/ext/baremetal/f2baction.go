package baremetal

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// fail2ban: {jail: <name>, action: <name>, properties: [<name>...]} reads
// properties of one action of a jail (#414). fail2ban-client get <jail>
// action <action> <property> writes one property, the whole of its output
// and a line break, so each command answers one value and no list is
// split. The action's name is in that command's arguments, and a
// sudoers line is written ahead of the read, so the object names it
// rather than the plugin taking it from get <jail> actions, whose list
// no rule could vet. The read first runs get <jail> actionproperties
// <action>, which lists the properties the action has, and runs get
// action for each named property it lists; a property it does not list
// is left out of the document, so a rule over it finds no value.
// Measured against fail2ban 1.1.0 (Debian 13): transmitter.py and
// beautifier.py, read in its source, and its answers captured in a lab
// server for the actions dummy, iptables-multiport and a Python action
// with no properties, an action and a jail that are not there, and a
// property that is not there.

// f2bActionName is an action's name the plugin hands fail2ban-client: a
// letter, a digit or _, then letters, digits and ._@+-. A jail's config
// names an action by the word before its [, which holds no white space
// and no [ (OPTION_SPLIT_CRE, helpers.py), and actname or set <jail>
// addaction may name it anything, ", " included. So this is narrower than
// fail2ban: it keeps the words errata.lock and a sudoers line take (ADR
// 0039), with no , or :, which sudoers reads as syntax, and no leading -.
var f2bActionName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@+-]*$`)

// f2bPropertyName is a property's name the plugin hands fail2ban-client:
// a letter or a digit, then letters, digits and _.-, as a config's option
// names it ([\w\-_\.]+, OPTION_EXTRACT_CRE). get action returns any
// attribute of the action's object, so a leading _ is refused, as
// actionproperties lists no such name; a leading - is refused too, and
// so is a conditional property such as blocktype?family=inet6, whose ?
// and = no lock word holds.
var f2bPropertyName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// maxF2bName is the longest action or property name the plugin takes, as
// maxJail is the longest jail; maxF2bProperties is the most properties one
// object names, each a command of its own.
const (
	maxF2bName       = 255
	maxF2bProperties = 64
)

// checkF2bAction refuses j's action and properties unless both are
// named or neither is, the action is an f2bActionName, empty not among
// them, and the properties pass checkF2bProperties.
func checkF2bAction(j f2bJail) error {
	switch {
	case j.Action == nil && j.Properties == nil:
		return nil
	case j.Action == nil:
		return errors.New("fail2ban properties are an action's, and go with action, as {jail: sshd, action: nftables, properties: [actionban]}")
	case *j.Action == "":
		return errors.New("fail2ban action names an action of the jail, such as nftables; leave action out to read the jail")
	case len(*j.Action) > maxF2bName || !f2bActionName.MatchString(*j.Action):
		return fmt.Errorf("fail2ban action %q is no action name the plugin hands fail2ban-client: a letter, a digit or _, then letters, digits and ._@+-, at most %d", *j.Action, maxF2bName)
	}
	return checkF2bProperties(j.Properties)
}

// checkF2bProperties refuses an action's properties unless they are 1 to
// maxF2bProperties f2bPropertyNames, none twice, as each is a get action
// command of its own.
func checkF2bProperties(props []string) error {
	if len(props) == 0 || len(props) > maxF2bProperties {
		return fmt.Errorf("fail2ban properties names from 1 to %d properties of the action to read, such as [actionban, actionunban]", maxF2bProperties)
	}
	for i, p := range props {
		switch {
		case len(p) > maxF2bName || !f2bPropertyName.MatchString(p):
			return fmt.Errorf("fail2ban property %q is no property name the plugin hands fail2ban-client: a letter or a digit, then letters, digits and _.-, at most %d", p, maxF2bName)
		case slices.Contains(props[:i], p):
			return fmt.Errorf("fail2ban properties names %s twice", p)
		}
	}
	return nil
}

// action is j's action, or none.
func (j f2bJail) action() string {
	if j.Action == nil {
		return ""
	}
	return *j.Action
}

// f2bActionTool is the tool read of s's action: get <jail>
// actionproperties <action>, then get <jail> action <action> <property>
// for each property s names, at its index.
func f2bActionTool(s Spec) tool {
	more := make([][]string, len(s.f2bProps))
	for i, p := range s.f2bProps {
		more[i] = []string{"fail2ban-client", "get", s.jail, "action", s.f2bAction, p}
	}
	return tool{key: "fail2ban", argv: []string{"fail2ban-client", "get", s.jail, "actionproperties", s.f2bAction}, more: more, check: run.f2bActionReply, absent: run.f2bActionAbsent}
}

// f2bActionDoc is the document of an action: its jail and whether the
// server runs it, the action and whether the jail has it, and for one it
// has, the properties read, by name. Properties is a pointer so an action
// that lists none of them still writes {}.
type f2bActionDoc struct {
	Jail       string             `json:"jail"`
	Running    string             `json:"running"`
	Action     string             `json:"action"`
	Present    string             `json:"present,omitempty"`
	Properties *map[string]string `json:"properties,omitempty"`
}

// f2bActionReply is the reply of get <jail> actionproperties <action>:
// the action's document, with each property s names that the list holds,
// read from more's command for it. get action writes the value as print
// does, with one line break after it; the value may hold line breaks of
// its own and is the whole answer, so it is read as it is (f2bText).
func (r run) f2bActionReply(data []byte, more toolMore) ([]byte, error) {
	listed, err := f2bPropertyList(data, r.spec.jail, r.spec.f2bAction)
	if err != nil {
		return nil, err
	}
	props := map[string]string{}
	for i, p := range r.spec.f2bProps {
		if !slices.Contains(listed, p) {
			continue
		}
		answer, err := more(i)
		if err != nil {
			return nil, err
		}
		if props[p], err = f2bText(answer); err != nil {
			return nil, fmt.Errorf("the property %s, and get action wrote %w", p, err)
		}
	}
	return json.Marshal(f2bActionDoc{Jail: r.spec.jail, Running: "true", Action: r.spec.f2bAction, Present: "true", Properties: &props})
}

// f2bPropertyList reads what get <jail> actionproperties <action> wrote:
// No properties for jail <jail> action <action>, for none, or The jail
// <jail> action <action> has the following properties:, a line break and
// the names joined by ", " (beautifier.py, 1.1.0), split at each ", ". A
// name may hold ", " (set <jail> action <action> "x, actionprolong" 1,
// measured), so a piece may be no property. That errs one way only: a
// property the plugin asks for holds no ", " or line break, so where the
// action has it, it is a piece; where a piece is no property, get action
// fails for it, and the rule is unknown.
func f2bPropertyList(data []byte, jail, action string) ([]string, error) {
	text, err := f2bText(data)
	if err != nil {
		return nil, err
	}
	if text == "No properties for jail "+jail+" action "+action {
		return []string{}, nil
	}
	head := "The jail " + jail + " action " + action + " has the following properties:\n"
	list, ok := strings.CutPrefix(text, head)
	if !ok {
		return nil, fmt.Errorf("%q, where it writes %q and the properties, or %q", data, head, "No properties for jail "+jail+" action "+action)
	}
	return strings.Split(list, ", "), nil
}

// f2bText is data, a fail2ban-client answer, without the line break print
// ends it with, once data is UTF-8 and has that break.
func f2bText(data []byte) (string, error) {
	text := string(data)
	if strings.ToValidUTF8(text, "") != text {
		return "", errors.New("text that is not UTF-8, which a record cannot hold unchanged")
	}
	text, ok := strings.CutSuffix(text, "\n")
	if !ok {
		return "", fmt.Errorf("%q, which has no line break at its end", data)
	}
	return text, nil
}

// f2bActionAbsent is the reply where get <jail> actionproperties
// <action> says the server holds no such jail, as status does (f2bAbsent),
// which holds none of its actions either, or the jail holds no such
// action: it exits 255 and writes on stdout
// 'Invalid Action name: <action>', a KeyError's text with its quotes
// (actions.py). Either is a value, never unknown; any other failure is
// (toolFailed).
func (r run) f2bActionAbsent(code int, data []byte) ([]byte, bool) {
	doc := f2bActionDoc{Jail: r.spec.jail, Action: r.spec.f2bAction}
	switch {
	case code != 255:
		return nil, false
	case string(data) == "Sorry but the jail '"+r.spec.jail+"' does not exist\n":
		doc.Running, doc.Present = "false", "false"
	case string(data) == "'Invalid Action name: "+r.spec.f2bAction+"'\n":
		doc.Running, doc.Present = "true", "false"
	default:
		return nil, false
	}
	reply, err := json.Marshal(doc)
	return reply, err == nil
}

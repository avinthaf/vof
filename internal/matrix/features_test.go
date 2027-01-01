//go:build matrix

package matrix

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
)

// A feature is one thing a project can vary.
type feature struct {
	name    string
	choices []string
}

// features lists what the .vf files can say.
var features = []feature{
	{"signin", []string{"email", "username"}},
	{"group", []string{"none", "may"}},
	{"text", []string{"required", "optional", "limits", "optional-limits", "unique"}},
	{"mail", []string{"required", "optional", "unique"}},
	{"number", []string{"required", "optional", "unique"}},
	{"price", []string{"required", "optional", "unique"}},
	{"flag", []string{"required", "optional"}},
	{"day", []string{"required", "optional", "unique"}},
	{"moment", []string{"required", "optional", "now"}},
	{"span", []string{"required", "optional"}},
	{"level", []string{"required", "optional", "default"}},
	{"helper", []string{"none", "optional", "required"}},
	{"note", []string{"none", "block", "remove", "clear"}},
	{"rule", []string{"off", "on"}},
	{"inputs", []string{"all", "listed"}},
	{"update", []string{"none", "all", "listed", "two"}},
	{"delete", []string{"owner", "group", "anyone", "none"}},
	{"list", []string{"owner", "group"}},
	{"order", []string{"none", "title-asc", "number-desc", "day-asc", "moment-desc", "level-asc", "span-desc", "price-asc"}},
	{"limit", []string{"none", "small", "tiny", "most"}},
	{"cursor", []string{"off", "on"}},
	{"log", []string{"none", "all", "updates", "deletion"}},
	{"when", []string{"none", "link", "field"}},
	{"compare", []string{"none", "is", "is-not"}},
	{"plural", []string{"guessed", "stated"}},
}

type choice map[string]string

// fix removes combinations the language does not allow.
func fix(c choice) {
	if c["group"] == "none" {
		c["rule"], c["list"] = "off", "owner"
		if c["delete"] == "group" {
			c["delete"] = "owner"
		}
	}
	if c["helper"] == "none" {
		c["rule"] = "off"
		if c["update"] == "two" {
			c["update"] = "all"
		}
		if c["when"] == "link" {
			c["when"] = "field"
		}
	}
	if c["rule"] == "on" && c["group"] == "may" && c["update"] == "none" {
		c["update"] = "all"
	}
	if c["when"] == "none" {
		c["compare"] = "none"
	}
	if c["when"] == "link" && c["helper"] == "required" && c["update"] == "none" {
		c["update"] = "all"
	}
	// Ordering by an optional field is refused.
	needs := map[string]string{"title-asc": "", "number-desc": "number", "day-asc": "day",
		"moment-desc": "moment", "level-asc": "level", "span-desc": "span", "price-asc": "price"}
	if field := needs[c["order"]]; field != "" && c[field] == "optional" {
		c["order"] = "title-asc"
	}
	if c["update"] == "none" && (c["log"] == "all" || c["log"] == "updates") {
		c["log"] = "deletion"
	}
	if c["delete"] == "none" && c["log"] == "deletion" {
		c["log"] = "none"
	}
	// A delete must not change logged records unseen.
	if c["log"] != "none" && (c["note"] == "remove" || c["note"] == "clear") {
		c["note"] = "block"
	}
}

// pairwise picks projects until every pair of choices appears in one.
func pairwise(seed uint64) []choice {
	r := rand.New(rand.NewPCG(seed, seed))
	random := func() choice {
		c := choice{}
		for _, f := range features {
			c[f.name] = f.choices[r.IntN(len(f.choices))]
		}
		fix(c)
		return c
	}
	pairs := func(c choice) []string {
		var out []string
		for i, a := range features {
			for _, b := range features[i+1:] {
				out = append(out, a.name+"="+c[a.name]+" "+b.name+"="+c[b.name])
			}
		}
		return out
	}
	// Only pairs that survive fix can be asked for.
	possible := map[string]bool{}
	for range 20000 {
		for _, p := range pairs(random()) {
			possible[p] = true
		}
	}
	var out []choice
	for len(possible) > 0 {
		var best choice
		most := 0
		for range 400 {
			c := random()
			n := 0
			for _, p := range pairs(c) {
				if possible[p] {
					n++
				}
			}
			if n > most {
				best, most = c, n
			}
		}
		if most == 0 {
			break
		}
		for _, p := range pairs(best) {
			delete(possible, p)
		}
		out = append(out, best)
	}
	return out
}

func describe(c choice) string {
	var out []string
	for _, f := range features {
		out = append(out, f.name+"="+c[f.name])
	}
	return strings.Join(out, " ")
}

// project writes the .vf files for one set of choices.
func project(c choice) map[string]string {
	files := map[string]string{}
	group := c["group"] == "may"

	login := "email"
	loginLine := "unique email as email"
	if c["signin"] == "username" {
		login, loginLine = "username", "unique username with at most 40 characters"
	}
	account := "one entity.account has name with at most 60 characters, " + loginLine + "\n" +
		"one entity.account authenticates with " + login + " and password\n"
	if group {
		account += "one entity.account may have one entity.group\n"
		files["group.entity.vf"] = "one entity.group has name with at most 50 characters\n"
		files["create-group.scenario.vf"] = "check current entity.account has no entity.group\n" +
			"then create one entity.group with name\nthen link current entity.account to entity.group\n" +
			"otherwise fail with \"You already have a group.\"\n"
	}
	files["account.entity.vf"] = account
	files["create-account.scenario.vf"] = "create one entity.account with " + login + ", name, password\n"

	// The item carries one field of every type.
	required, optional := []string{"title with at most 80 characters"}, []string{}
	add := func(kind, line string) {
		if kind == "optional" || kind == "optional-limits" {
			optional = append(optional, line)
		} else {
			required = append(required, line)
		}
	}
	unique := func(kind string) string {
		if kind == "unique" {
			return "unique "
		}
		return ""
	}
	limits := ""
	if strings.Contains(c["text"], "limits") {
		limits = " with at least 3 and at most 30 characters"
	} else if c["text"] == "unique" {
		limits = " with at most 30 characters"
	}
	add(c["text"], unique(c["text"])+"code"+limits)
	add(c["mail"], unique(c["mail"])+"contact as email")
	add(c["number"], unique(c["number"])+"amount as number")
	add(c["price"], unique(c["price"])+"price as decimal")
	add(c["flag"], "urgent as yes-no")
	add(c["day"], unique(c["day"])+"due-date as date")
	now := ""
	if c["moment"] == "now" {
		now = " with default now"
	}
	add(c["moment"], "seen-at as datetime"+now)
	add(c["span"], "effort as time-dd:hh:mm")
	level := ` as enums "c-mid", "a-low", "b-high"`
	if c["level"] == "default" {
		level += ` with default "a-low"`
	}
	add(c["level"], "level"+level)

	required = append(required, "one entity.account with fieldname owner")
	if group {
		required = append(required, "one entity.group")
	}
	switch c["helper"] {
	case "optional":
		optional = append(optional, "one entity.account with fieldname helper")
	case "required":
		required = append(required, "one entity.account with fieldname helper")
	}
	item := "one entity.item has\n    " + strings.Join(required, ",\n    ") + "\n"
	if len(optional) > 0 {
		item += "one entity.item may have\n    " + strings.Join(optional, ",\n    ") + "\n"
	}
	if c["rule"] == "on" {
		item += "check helper belongs to the entity.group\notherwise fail with \"Helper is from another group.\"\n"
	}
	switch c["log"] {
	case "all":
		item += "log entity.item creation\nlog entity.item updates in title, code, amount, price, due-date, level\nlog entity.item deletion\n"
	case "updates":
		item += "log entity.item updates in title, code, level\n"
	case "deletion":
		item += "log entity.item deletion\n"
	}
	if c["plural"] == "stated" {
		item = "--plural=things\n" + item
	}
	files["item.entity.vf"] = item

	if c["note"] != "none" {
		has := "has"
		if c["note"] == "clear" {
			has = "may have"
		}
		files["note.entity.vf"] = "one entity.note has body\none entity.note " + has + " one entity.item on delete " + c["note"] + "\n"
	}

	// create-item
	create := ""
	if group {
		create += "check current entity.account has one entity.group\n"
	}
	with := ""
	if c["inputs"] == "listed" {
		var names []string
		for _, line := range append(slices.Clone(required), optional...) {
			words := strings.Fields(line)
			name := words[0]
			if name == "unique" {
				name = words[1]
			}
			switch {
			case name == "one":
				if strings.HasSuffix(line, "helper") {
					names = append(names, "helper")
				}
			case name == "title":
				names = append(names, "title = heading")
			case slices.Contains(optional, line) || strings.Contains(line, "default"):
				names = append(names, name+"?")
			default:
				names = append(names, name)
			}
		}
		if c["helper"] == "optional" {
			names[slices.Index(names, "helper")] = "helper?"
		}
		with = " with " + strings.Join(names, ", ")
	}
	create += "create one entity.item" + with + "\nthen link entity.item to current entity.account via entity.item.owner\n"
	if group {
		create += "then link entity.item to current entity.group\notherwise fail with \"Join a group first.\"\n"
	}
	files["create-item.scenario.vf"] = create

	own := "check entity.item belongs to current entity.account via entity.item.owner\n"
	blockA := own + "update entity.item\notherwise fail with \"Not yours to change.\"\n"
	switch c["update"] {
	case "all":
		files["update-item.scenario.vf"] = blockA
	case "listed":
		names := []string{"title", "code", "level", "due-date"}
		if c["helper"] != "none" {
			names = append(names, "helper")
		}
		files["update-item.scenario.vf"] = own + "update entity.item with " + strings.Join(names, ", ") +
			"\notherwise fail with \"Not yours to change.\"\n"
	case "two":
		files["update-item.scenario.vf"] = "(FIRST)\n" + blockA + "\n(SECOND)\n" +
			"check entity.item belongs to current entity.account via entity.item.helper\n" +
			"update entity.item with title, level\notherwise fail with \"Helpers change less.\"\n"
	}

	switch c["delete"] {
	case "owner":
		files["delete-item.scenario.vf"] = own + "delete entity.item\notherwise fail with \"Not yours to delete.\"\n"
	case "group":
		files["delete-item.scenario.vf"] = "check entity.item belongs to current entity.group\ndelete entity.item\n" +
			"otherwise fail with \"Another group owns this.\"\n"
	case "anyone":
		files["delete-item.scenario.vf"] = "delete entity.item\n"
	}

	items := "items"
	if c["plural"] == "stated" {
		items = "things"
	}
	list := "get entity." + items + " for current entity.account via entity.item.owner\n"
	if c["list"] == "group" {
		list = "get entity." + items + " for current entity.group\n"
	}
	switch c["limit"] {
	case "small":
		list += "limit to page-size with default 4 and at most 6\n"
	case "tiny":
		list += "limit to page-size with default 2 and at most 5\n"
	case "most":
		list += "limit to page-size with at most 50\n"
	}
	if c["cursor"] == "on" {
		list += "starting after cursor\n"
	}
	if field, direction, ok := strings.Cut(c["order"], "-"); ok {
		field = map[string]string{"title": "title", "number": "amount", "day": "due-date",
			"moment": "seen-at", "level": "level", "span": "effort", "price": "price"}[field]
		way := map[string]string{"asc": "ascending", "desc": "descending"}[direction]
		list += fmt.Sprintf("order by entity.item.%s %s\n", field, way)
	}
	files["view-items.scenario.vf"] = list

	if c["when"] != "none" {
		files["alert.entity.vf"] = "one entity.alert has message\n" +
			"one entity.alert may have one entity.account with fieldname target on delete remove\n"
		watch, check, to := "helper", "", "entity.item.helper"
		if c["when"] == "field" {
			watch, to = "title", "entity.item.owner"
		}
		if c["compare"] != "none" {
			is := map[string]string{"is": "is", "is-not": "is not"}[c["compare"]]
			left, right := "entity.item.owner", "entity.item.helper"
			if c["when"] == "field" || c["helper"] == "none" {
				left, right = "entity.item.title", "entity.item.owner.name"
			}
			check = fmt.Sprintf("check %s %s %s\n", left, is, right)
		}
		text := `"Look at {entity.item.title} from {entity.item.owner.name}."`
		when := "when entity.item." + watch + " is set\n" + check +
			"then create entity.alert with message = " + text + ", target = " + to + "\n"
		if check != "" {
			when += "otherwise do nothing\n"
		}
		files["alert-on-item.scenario.vf"] = when
	}
	return files
}

// extras are shapes the choices above cannot make.
var extras = map[string]map[string]string{
	"messages that name things": {
		"user.entity.vf":          "one entity.user has name with at most 40 characters, unique email as email\none entity.user authenticates with email and password\none entity.user may have one entity.team\n",
		"team.entity.vf":          "one entity.team has name with at most 40 characters\n",
		"create-team.scenario.vf": "check current entity.user has no entity.team\ncreate one entity.team\nthen link current entity.user to entity.team\notherwise fail with \"{current entity.user.name} is already in {current entity.team.name}.\"\n",
	},
	"changing accounts": {
		"user.entity.vf":          "one entity.user has name with at most 40 characters, unique email as email\none entity.user authenticates with email and password\none entity.user may have one entity.team\n",
		"team.entity.vf":          "one entity.team has name\n",
		"update-user.scenario.vf": "update entity.user\n",
		"delete-user.scenario.vf": "delete entity.user\n",
		"view-users.scenario.vf":  "get entity.users for current entity.team\n",
	},
	"two of each": {
		"user.entity.vf":           "one entity.user has name with at most 40 characters, unique email as email\none entity.user authenticates with email and password\none entity.user may have one entity.team\n",
		"team.entity.vf":           "one entity.team has name\n",
		"job.entity.vf":            "one entity.job has title with at most 40 characters\none entity.job has one entity.team\none entity.job may have one entity.user with fieldname doer, one entity.user with fieldname checker\ncheck doer belongs to the entity.team\notherwise fail with \"Doer is elsewhere.\"\ncheck checker belongs to the entity.team\notherwise fail with \"Checker is elsewhere.\"\n",
		"note.entity.vf":           "one entity.note has body\none entity.note may have one entity.user on delete remove\n",
		"create-job.scenario.vf":   "check current entity.user has one entity.team\ncreate one entity.job with title, doer?, checker?\nthen link entity.job to current entity.team\notherwise fail with \"No team.\"\n",
		"update-job.scenario.vf":   "check entity.job belongs to current entity.team\nupdate entity.job with title, doer, checker\notherwise fail with \"Not your team.\"\n",
		"tell-doer.scenario.vf":    "when entity.job.doer is set\nthen create entity.note with body = \"Do it\", user = entity.job.doer\n",
		"tell-checker.scenario.vf": "when entity.job.checker is set\nthen create entity.note with body = \"Check it\", user = entity.job.checker\n",
	},
	"membership": {
		"user.entity.vf": "one entity.user has unique email as email, name\none entity.user may have one entity.org\none entity.user authenticates with email and password\n" +
			"one entity.user may have many entity.clubs\n",
		"club.entity.vf": "one entity.club has name, one entity.org\none entity.club may have many entity.users\n" +
			"    with role as enums \"admin\", \"member\" with default \"member\"\n" +
			"(CHECK-CLUB-MEMBER)\ncheck current entity.user has role in entity.club\n" +
			"(CHECK-CLUB-ADMIN)\ncheck current entity.user has role \"admin\" in entity.club or no entity.user has role \"admin\" in entity.club\n",
		"job.entity.vf": "one entity.job has title, one entity.club\none entity.job may have one entity.user with fieldname doer\n" +
			"check doer has role in the entity.club\notherwise fail with \"Not in this club.\"\n",
		"org.entity.vf":           "one entity.org has name\n",
		"create-club.scenario.vf": "check current entity.user has one entity.org\ncreate one entity.club with name\nthen link entity.club to current entity.org\nthen link entity.club to current entity.user with role \"admin\"\notherwise fail with \"Join an org.\"\n",
		"add-club-member.scenario.vf": "check current entity.user has role in entity.club\n" +
			"check current entity.user has role \"admin\" in entity.club or no entity.user has role \"admin\" in entity.club\n" +
			"check entity.user belongs to entity.club.org\ncheck entity.user has no role of new-role in entity.club\n" +
			"then link entity.club to entity.user with role new-role\notherwise fail with \"Members only.\"\n" +
			"otherwise fail with \"Admins only.\"\notherwise fail with \"Other org.\"\notherwise fail with \"Already {new-role}.\"\n",
		"create-job.scenario.vf": "check(CHECK-CLUB-MEMBER)\ncheck(CHECK-CLUB-ADMIN)\ncreate one entity.job with title, club, doer?\n" +
			"otherwise(CHECK-CLUB-MEMBER) fail with \"Members only.\"\notherwise(CHECK-CLUB-ADMIN) fail with \"Admins only.\"\n",
		"update-job.scenario.vf": "update entity.job with title, doer\n",
		"view-clubs.scenario.vf": "(LIST)\ncheck each(CHECK-CLUB-MEMBER)\nget entity.clubs for current entity.org\notherwise skip it\n" +
			"(ONE)\ncheck(CHECK-CLUB-MEMBER)\nget entity.club by id\notherwise fail with \"Members only.\"\n" +
			"(JOB)\ncheck(CHECK-CLUB-MEMBER)\nget entity.job by id\notherwise fail with \"Members only.\"\n" +
			"(PEOPLE)\ncheck(CHECK-CLUB-MEMBER)\nget entity.users with role in entity.club\notherwise fail with \"Members only.\"\n",
		"view-jobs.scenario.vf": "check current entity.user has role in entity.club\nget entity.jobs for entity.club\n" +
			"limit to page-size with default 2 and at most 5\nstarting after cursor\notherwise fail with \"Members only.\"\n",
	},
	"team ranks": {
		"user.entity.vf": "one entity.user has unique email as email, rank as enums \"admin\", \"member\" with default \"member\"\n" +
			"one entity.user authenticates with email and password\none entity.user may have one entity.team\nlog entity.user updates in rank\n",
		"team.entity.vf": "one entity.team has name\n(RULE-001)\ncheck entity.team keeps at least one entity.user with rank \"admin\"\n" +
			"otherwise fail with \"Keep an admin.\"\n",
		"hall.entity.vf": "one entity.hall has name, one entity.team\n",
		"create-team.scenario.vf": "check current entity.user has no entity.team\ncreate one entity.team\nthen link current entity.user to entity.team\n" +
			"then update current entity.user.rank to \"admin\"\notherwise fail with \"Already in a team.\"\n",
		"create-hall.scenario.vf": "check current entity.user has one entity.team\ncheck current entity.user has rank \"admin\"\n" +
			"    or no entity.user has rank \"admin\" in current entity.team\ncreate one entity.hall with name\n" +
			"then link entity.hall to current entity.team\notherwise fail with \"Join a team.\"\notherwise fail with \"Admins only.\"\n",
		"add-team-member.scenario.vf": "check current entity.user has one entity.team\ncheck current entity.user has rank \"admin\" in entity.team\n" +
			"    or no entity.user has rank \"admin\" in entity.team\ncheck entity.user has no entity.team\n    or belongs to current entity.team\n" +
			"check entity.user has no rank new-rank in entity.team\nthen link entity.user to current entity.team\n" +
			"then update entity.user.rank to new-rank\notherwise fail with \"No team.\"\notherwise fail with \"Admins only.\"\n" +
			"otherwise fail with \"Other team.\"\notherwise fail with \"Already {new-rank}.\"\n",
	},
	"linked cards": {
		"user.entity.vf": "one entity.user has unique email as email\none entity.user authenticates with email and password\n",
		"box.entity.vf":  "one entity.box has name\n",
		"card.entity.vf": "one entity.card has title with at most 60 characters, one entity.box\n" +
			"one entity.card may have one entity.card with fieldname parent on delete clear\n" +
			"one entity.card may have many entity.cards\n" +
			"    with relation as enums \"blocks\", \"follows\", \"pairs\"(both ways)\n" +
			"(RULE-001)\ncheck parent never loops\notherwise fail with \"That makes a circle.\"\n" +
			"(RULE-002)\ncheck relation \"blocks\" never loops\notherwise fail with \"They block each other.\"\n" +
			"(RULE-003)\ncheck linked entity.card has the same entity.box\notherwise fail with \"Another box.\"\n" +
			"log entity.card creation\nlog entity.card updates in title, parent, relation\nlog entity.card deletion\n",
		"create-card.scenario.vf": "create one entity.card with title, box, parent?\n" +
			"then link entity.card to other entity.card with relation new-relation?\n",
		"update-card.scenario.vf": "update entity.card with title, box, parent\n" +
			"then link entity.card to other entity.card with relation new-relation?\n",
		"delete-card.scenario.vf": "delete entity.card\n",
	},
	"blocked notes": {
		"user.entity.vf": "one entity.user has unique email as email\none entity.user authenticates with email and password\n",
		"note.entity.vf": "one entity.note has name, one entity.user with fieldname author\n" +
			"one entity.note may have one entity.user with fieldname editor, body\n" +
			"one entity.note may have many entity.notes\n    with kind as enums \"blocks\", \"cites\" with default \"cites\",\n" +
			"    with reason as text\n",
		"create-note.scenario.vf": "create one entity.note with name, body?\n" +
			"then link current entity.user to entity.note via entity.note.author\n" +
			"then link other entity.note to entity.note with kind new-kind, reason new-reason\n",
		"update-note.scenario.vf": "(AUTHOR)\ncheck entity.note belongs to current entity.user via entity.note.author\n" +
			"update entity.note with name, body, editor\n" +
			"then link other entity.note to entity.note with kind new-kind?, reason new-reason?\n" +
			"otherwise fail with \"Not yours.\"\n" +
			"(EDITOR)\ncheck entity.note belongs to current entity.user via entity.note.editor\n" +
			"update entity.note with body\notherwise fail with \"Not your draft.\"\n",
	},
	"people who follow": {
		"user.entity.vf": "one entity.user has unique email as email\none entity.user authenticates with email and password\n" +
			"one entity.user may have one entity.user with fieldname manager\n" +
			"one entity.user may have many entity.users\n" +
			"(RULE-001)\ncheck manager never loops\notherwise fail with \"Nobody manages their own boss.\"\n" +
			"log entity.user updates in manager\n",
		"update-user.scenario.vf": "check entity.user belongs to current entity.user via entity.user.manager\n" +
			"update entity.user with manager\notherwise fail with \"Not your report.\"\n",
	},
	"invites": {
		"user.entity.vf": "one entity.user has unique email as email\none entity.user authenticates with email and password\n",
		"invite.entity.vf": "one entity.invite has\n    email as email,\n    one entity.user with fieldname sent-by,\n" +
			"    unique token as secret,\n    expires-at as datetime with default 7 days from now\n" +
			"one entity.invite may have\n    remind-at as datetime with default 12 hours from now,\n" +
			"    closes-at as datetime with default 2 weeks from now,\n    accepted-at as datetime\n",
		"receipt.entity.vf": "one entity.receipt has code as secret, due-at as datetime with default 30 minutes from now, sent-to\n",
		"create-invite.scenario.vf": "create one entity.invite with email, remind-at?\n" +
			"then link current entity.user to entity.invite via entity.invite.sent-by\n",
		"update-invite.scenario.vf": "check entity.invite belongs to current entity.user via entity.invite.sent-by\n" +
			"update entity.invite with email, accepted-at\notherwise fail with \"Not yours.\"\n",
		"view-invites.scenario.vf": "get entity.invites for current entity.user via entity.invite.sent-by\n",
		"create-invite-receipt.scenario.vf": "when entity.invite.accepted-at is set\nthen create entity.receipt with\n" +
			"    sent-to = entity.invite.email\n",
	},
	"chains": {
		"user.entity.vf": "one entity.user has unique email as email\none entity.user authenticates with email and password\n",
		"step.entity.vf": "one entity.step has name\n" +
			"one entity.step may have one entity.step with fieldname after on delete remove\n" +
			"one entity.step may have one entity.step with fieldname twin\n" +
			"one entity.step may have many entity.steps\n    with note as text\n",
		"create-step.scenario.vf": "create one entity.step\n",
		"delete-step.scenario.vf": "delete entity.step\n",
	},
	"nobody signs in": {
		"thing.entity.vf":          "one entity.thing has name with at most 40 characters, size as number\none entity.thing may have note\n",
		"create-thing.scenario.vf": "create one entity.thing\n",
		"update-thing.scenario.vf": "update entity.thing\n",
		"delete-thing.scenario.vf": "delete entity.thing\n",
	},
	"has many": {
		"user.entity.vf":          "one entity.user has unique email as email\none entity.user authenticates with email and password\none entity.user may have one entity.team\n",
		"team.entity.vf":          "one entity.team has name\none entity.team has many entity.users\n",
		"create-user.scenario.vf": "create one entity.user\n",
		"create-team.scenario.vf": "check current entity.user has no entity.team\ncreate one entity.team\nthen link current entity.user to entity.team\notherwise fail with \"Already in a team.\"\n",
		"view-users.scenario.vf":  "get entity.users for current entity.team\n",
	},
	"cascade": {
		"user.entity.vf":          "one entity.user has unique email as email\none entity.user authenticates with email and password\n",
		"list.entity.vf":          "one entity.list has name\none entity.list has one entity.user\n",
		"card.entity.vf":          "one entity.card has name\none entity.card has one entity.list on delete remove\n",
		"tag.entity.vf":           "one entity.tag has name\none entity.tag may have one entity.card on delete clear\n",
		"pin.entity.vf":           "one entity.pin has name\none entity.pin has one entity.card on delete block\n",
		"delete-list.scenario.vf": "check entity.list belongs to current entity.user\ndelete entity.list\notherwise fail with \"Not yours.\"\n",
	},
}

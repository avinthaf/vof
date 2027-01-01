// Package parser reads VOF entity files.
package parser

import "time"

// File is one parsed entity file.
type File struct {
	Path      string
	Entity    string // taken from the file name
	Plural    string // from --plural, or empty
	SignIn    *SignIn
	Fields    []Field
	Relations []Relation
	Rules     []Rule
	Checks    []Check // shared checks, which scenarios use by name
	Log       *Log    // nil when changes are not logged
}

// Log asks for a history of an entity. Each action is stated on its own line:
//
//	log entity.<name> creation
//	log entity.<name> updates in <field>, <field>
//	log entity.<name> deletion
type Log struct {
	Creation, Deletion                      bool
	Updates                                 []string // the fields and links to keep
	Line                                    int      // of the first "log" line
	CreationLine, UpdatesLine, DeletionLine int
}

// Rule is a fact that must stay true about every record.
// It reads one of:
//
//	check <link> belongs to the entity.<other>
//	check <link> has <field> ["value"] in the entity.<other>
type Rule struct {
	Name  string // from "(NAME)", or numbered by position
	Link  string
	Other string
	Field string // the membership form only
	Value string // empty when any value will do
	// Group and Member are set for "entity.a keeps at least one entity.b".
	Group, Member string
	// Loops is set for "<link> never loops". Value then names a pair value.
	Loops bool
	// Linked is set for "linked entity.a has the same entity.b".
	// Member holds a, and Other holds b.
	Linked  bool
	Message string
	Line    int
}

// Field is one value an entity holds.
type Field struct {
	Name     string
	Type     string // "text" when no type is given
	Optional bool
	Unique   bool
	AtLeast  *int
	AtMost   *int
	Values   []string // the choices of an enum
	BothWays []string // choices that read the same from either end
	Default  *string
	Ahead    time.Duration // added to a "now" default
	Line     int
}

// Relation links this entity to another one.
type Relation struct {
	Target   string // plural when Many is true, as written
	Name     string // from "with fieldname", or empty
	OnDelete string // "block", "remove", "clear", or empty when not stated
	Many     bool
	Optional bool
	With     []Field // kept with each pair of a many-to-many link
	Line     int
}

// SignIn lets records of this entity log in.
type SignIn struct {
	Field string // the field typed next to the password
	Line  int
}

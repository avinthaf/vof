// Package parser reads Kahn entity files.
package parser

// File is one parsed entity file.
type File struct {
	Path      string
	Entity    string // taken from the file name
	Plural    string // from --plural, or empty
	SignIn    *SignIn
	Fields    []Field
	Relations []Relation
	Deletes   []DeleteRule
	Rules     []Rule
}

// Rule is a fact that must stay true about every record.
// It reads: check <link> belongs to the entity.<other>
type Rule struct {
	Name    string // from "(NAME)", or numbered by position
	Link    string
	Other   string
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
	Default  *string
	Line     int
}

// Relation links this entity to another one.
type Relation struct {
	Target   string // plural when Many is true, as written
	Name     string // from "with fieldname", or empty
	Many     bool
	Optional bool
	Line     int
}

// SignIn lets records of this entity log in.
type SignIn struct {
	Field string // the field typed next to the password
	Line  int
}

// DeleteRule says what happens to related records on delete.
type DeleteRule struct {
	Action string // "block", "unlink" or "delete"
	Target string // plural, as written
	Line   int
}

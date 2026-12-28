# Kahn specification

Version 0.1, draft.

Kahn turns near-English spec files into code. The first target is Go with PostgreSQL.

Items marked **(proposed)** are not agreed yet.

## 1. Principles

- The language reads like English but uses fixed sentence patterns.
- The same input always produces the same output. No AI runs during a build.
- The compiler is opinionated. Config files will later override its choices.
- An unknown sentence is an error. The compiler never guesses its meaning.

## 2. Files

| File | Holds |
|---|---|
| `<name>.entity.kh` | one entity |
| `<name>.scenario.kh` | one scenario **(proposed)** |

An entity file defines only the entity in its name. `user.entity.kh` defines `entity.user`.

Names use lowercase words joined by hyphens, such as `join-organization`.

A line starting with `#` is a comment **(proposed)**.

## 3. Keywords

| Keyword | Meaning |
|---|---|
| `entity.` | marks the name of an entity |
| `one` | introduces something |
| `the` | refers back to something already introduced |
| `has` | required |
| `may have` | optional |
| `many` | a collection |
| `unique` | no two records share this value |
| `no` | none exists |
| `check` | reads data and tests it |
| `when` | the action that starts the scenario |
| `then` | what changes |
| `otherwise` | what happens when a check fails |

Write an entity name as singular after `one` and `the`. Write it as plural after `many`.

## 4. Entity files

### Sentence patterns

```
one entity.<name> [has | may have] <field> [, <field>]
one entity.<name> [has | may have] one entity.<other>
one entity.<name> has many entity.<others>
deleting one entity.<name> [is blocked by | unlinks | deletes] its entity.<others>
```

### Fields

Every entity gets an `id` automatically.

Each field follows one fixed order:

```
[unique] <name> [as <type>] [with <limit> [and <limit>]]
```

| Position | Use it for | Example |
|---|---|---|
| before the name | a yes-or-no quality | `unique email` |
| `as` | the type | `as email` |
| `with` | a modifier that needs a value | `with at most 100 characters` |

### Chaining

Fields that share `has` or `may have` can be joined with commas.

```
one entity.user has name with at most 100 characters, unique email as email
```

A comma only separates fields. Two limits on one field join with `and`.

A long line can wrap after a comma **(proposed)**.

A change between `has` and `may have` needs a new sentence.

Relationships each get their own sentence **(proposed)**.

A field is text unless you give a type **(proposed)**.

| Type | Go | PostgreSQL |
|---|---|---|
| `text` | `string` | `text`, or `varchar(n)` with a limit |
| `number` | `int64` | `bigint` |
| `decimal` | `decimal.Decimal` from `shopspring/decimal` | `numeric` |
| `date` | `time.Time` | `date` |
| `yes-no` | `bool` | `boolean` |
| `email` | `string`, format checked | `varchar(254)` |

An optional field is a pointer in Go and allows `NULL`.

### Limits

Limits live in the entity file, so every scenario shares them.

```
one entity.user has name with at least 2 and at most 100 characters
```

`at least` sets a minimum **(proposed)**.

### Unique fields

An `email` field allows at most 254 characters, unless you state a limit.

Any other unique `text` field must state an `at most` limit. Without one, the build fails.

The reason is that PostgreSQL cannot index very long values. Such inserts fail.

Email uniqueness ignores letter case **(proposed)**. The index uses `lower(email)`.

The compiler adds the check to every service method that creates the entity.

It does the same for methods that change the field. The scenario doesn't need a `check` line.

The database also gets a unique index. It catches two requests arriving at the same time.

Both cases return the same error. An HTTP endpoint responds with `409 Conflict` **(proposed)**.

### Relationships

Either entity can state the relationship. The compiler merges both sides.

| Stated | Result |
|---|---|
| A `has one` B | required foreign key on A |
| A `may have one` B | optional foreign key on A |
| B `has many` A, plus either line above | one-to-many |
| B `has many` A only | optional foreign key on A, with a warning **(proposed)** |
| A `has many` B and B `has many` A | many-to-many |

Version 0.1 rejects one-to-one and self-referencing relationships **(proposed)**.

### Delete behaviour

Write it in the file of the entity being deleted. Every delete scenario follows it.

```
deleting one entity.organization unlinks its entity.users
```

| Wording | Result |
|---|---|
| `is blocked by its entity.users` | delete fails while users exist |
| `unlinks its entity.users` | users stay, with no organization |
| `deletes its entity.users` | users are deleted too |

Blocking is the default for one-to-many relationships.

Using `unlinks` on a required relationship is a build error.

In many-to-many, deleting either side removes only the links.

## 5. Scenario files

### Sentence patterns

```
when one entity.<a> <verb> one entity.<b>
when one entity.<a> is [created | updated]
  [with <fields>]
when one entity.<a> is deleted
check the entity.<a> has [no | one] entity.<b>
then [add | remove] the entity.<a> [to | from] the entity.<b>
otherwise fail with "<message>"
```

Lines appear in this order: `when`, `check`, `then`, `otherwise`.

`check` and `otherwise` are optional. They must appear together **(proposed)**.

The file name becomes the method name. The first entity in the `when` line owns the method.

### `one` and `the`

The first mention of an entity in a scenario uses `one`. Later mentions use `the`.

The `when` line comes first, so it introduces entities with `one`.

Using `the` before `one` is an error.

### Scenarios cannot create things

A scenario can only use entities and relationships from entity files.

A missing one is an error. The error suggests the line or file to add.

### Creating an entity

```
when one entity.user is created
  with name, email and entity.organization
```

`with` lists the fields the caller sends. Without it, every field is accepted.

Leaving a required field out of `with` is a build error. Callers never send `Id`.

The compiler generates a request record, such as `CreateUserRequest`, and saves the entity.

### Updating an entity

`change-email.scenario.kh`

```
when one entity.user is updated
  with email
```

`with` lists the fields the caller can change. Without it, every field is accepted.

Fields left out of `with` keep their values. The caller says which record by its `Id`.

The compiler checks that the record exists. It also applies the entity file's rules.

A record never counts as a duplicate of itself. A missing record returns `404 Not Found` **(proposed)**.

### Deleting an entity

```
when one entity.organization is deleted
```

The caller says which record by its `Id`. The compiler checks that it exists.

The entity file decides what happens to related records. A blocked delete returns `409 Conflict` **(proposed)**.

### Where checks run

| Check | Layer |
|---|---|
| missing data, wrong type, format or limit | Presentation |
| value already used, related record missing | Service |
| final guard against duplicates | Database |

## 6. Example

`user.entity.kh`

```
one entity.user has name with at most 100 characters, unique email as email
one entity.user may have one entity.organization
```

`organization.entity.kh`

```
one entity.organization has name with at most 100 characters
one entity.organization has many entity.users
```

`join-organization.scenario.kh`

```
when one entity.user joins one entity.organization
check the entity.user has no entity.organization
then add the entity.user to the entity.organization
otherwise fail with "User already has an organization"
```

## 7. Generated layers

```
Presentation → Service → DAC ← DAL → Database
```

| Layer | Folder | For the example |
|---|---|---|
| Presentation | `internal/handler` | `POST /users/{userID}/join-organization` |
| Service | `internal/service` | `UserService.JoinOrganization` |
| DAC (Data Access Contract) | `internal/dac` | `dac.UserStore`, `dac.OrganizationStore` |
| DAL (Data Access Layer) | `internal/dal` | `dal.UserStore`, `dal.OrganizationStore` |
| Database | `db/migrations` | `users`, `organizations` |

Entities live in `internal/domain`. The program starts in `cmd/app`.

The service depends on the DAC, never on the DAL.

Packages are split by layer. Splitting by entity would cause circular imports, which Go forbids.

The folder names and endpoint shape are **(proposed)**.

### Entity files alone

Entity files generate only domain types and migrations **(proposed)**.

A scenario adds the DAC, DAL, service and handler code it needs.

## 8. Go conventions

- Generate constructor functions, such as `NewUserService`, for dependencies.
- Write generated code to `*_gen.go` files. Never edit these by hand.
- Start each generated Go file with `// Code generated by kahn. DO NOT EDIT.`
- Put hand-written code in separate files of the same package.
- Pass a `context.Context` as the first argument of data and service methods.
- Return an `error` for a failed check.
- Use `net/http` for endpoints **(proposed)**.
- Use `pgx` and `sqlc` for data access **(proposed)**.
- Use `goose` for migrations, embedded in the binary **(proposed)**.

## 9. Build

`kahn build` does this:

1. Reads every `.kh` file in the project.
2. Parses each file. Reports every error with its file and line.
3. Merges all files into one model.
4. Checks for contradictions and unknown names.
5. Generates the Go code.
6. Compares the model with `kahn.snapshot.json` from the last build **(proposed)**.
7. Writes a new migration if the model changed, then updates the snapshot **(proposed)**.

Commit the snapshot with your code.

Any error stops the build before files are written.

The build never changes a database. You review and apply migrations yourself **(proposed)**.

## 10. Errors and warnings

| Problem | Level |
|---|---|
| Sentence matches no pattern | error |
| Unknown entity or relationship | error |
| Entity file defines a different entity | error |
| Two lines contradict each other | error |
| `the` used for an entity not yet introduced | error |
| `unlinks` used on a required relationship | error |
| Unique `text` field with no `at most` limit | error |
| Relationship stated from the `many` side only | warning |

## 11. Editor support (later)

The parser is a separate library. The compiler and editor extension both use it.

The editor will suggest entities after `entity.`. It will offer to create missing entity files.

## 12. Open questions

- How does a scenario name two entities of the same kind?
- How do checks compare field values, such as a date or status?
- How do you rename a field without losing its data?
- Should a scenario say whether it has an HTTP endpoint?
- What does `kahn.snapshot.json` contain?

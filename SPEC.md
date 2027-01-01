# VOF specification

Version 0.1, draft.

VOF, the Very Opinionated Framework, turns near-English spec files into code.

Its compiler is `voc`, the Very Opinionated Compiler. The first target is Go with PostgreSQL.

Items marked **(proposed)** are not agreed yet.

## 1. Principles

- The language reads like English but uses fixed sentence patterns.
- The same input always produces the same output. No AI runs during a build.
- The compiler is opinionated. Config files will later override its choices.
- An unknown sentence is an error. The compiler never guesses its meaning.
- Say what must be true, not which steps to take. Declarations don't nest.

## 2. Files

| File | Holds |
|---|---|
| `<name>.entity.vf` | one entity |
| `<name>.scenario.vf` | one scenario **(proposed)** |

An entity file defines only the entity in its name. `user.entity.vf` defines `entity.user`.

Names use lowercase words joined by hyphens, such as `create-team`.

A line starting with `#` is a comment **(proposed)**.

For several lines, open with `/*` and close with `*/`:

```
/*
create one entity.task with title
*/
```

`/*` must start its line, and `*/` must end its line. Blocks don't nest.

## 3. Keywords

| Keyword | Meaning |
|---|---|
| `entity.` | marks the name of an entity |
| `one` | introduces something |
| `the` | refers back to something already introduced |
| `has` | required; with `many`, at least one |
| `may have` | optional; with `many`, zero or more |
| `many` | a collection |
| `unique` | no two records share this value |
| `no` | none exists |
| `check` | reads data and tests it |
| `create`, `update`, `delete` | changes one record |
| `link`, `unlink` | links or unlinks two records |
| `then` | an action that follows an earlier line |
| `otherwise` | what happens when a check fails |
| `via` | picks which named link to use |
| `belongs to` | the left record links to the right one |
| `current` | the signed-in record that sent the request |
| `authenticates` | records of this entity can sign in |
| `when` | reacts to another event (not designed yet) |

Write an entity name as singular after `one` and `the`. Write it as plural after `many`.

## 4. Entity files

### Sentence patterns

```
one entity.<name> [has | may have] <field> [, <field>]
one entity.<name> [has | may have] one entity.<other> [with fieldname <link>] [on delete <block | remove | clear>]
one entity.<name> [has | may have] many entity.<others>
--plural=<word>
one entity.<name> authenticates with <field> and password
[(<rule>)]
check <link> belongs to the entity.<other>
otherwise fail with "<message>"
```

### Plurals

The compiler works out each plural, such as `users` from `user`.

It keeps a list of irregular plurals in a file, built into `voc`.

```
criterion  criteria
cactus     cacti
person     people
```

Simple rules handle every other word. When the guess is wrong, state the plural:

```
--plural=criteria

one entity.criterion has name with at most 100 characters
```

`--plural` goes at the top of the entity file **(proposed)**. It beats the list and the rules.

There is no `--single`. The singular name comes from the filename.

A project keeps the plurals it was first built with **(proposed)**. A longer list never renames a table.

### Fields

Every entity gets an `id` automatically.

Each field follows one fixed order:

```
[unique] <name> [as <type>] [with <limit> [and <limit>]] [with default <value>]
```

| Position | Use it for | Example |
|---|---|---|
| before the name | a yes-or-no quality | `unique email` |
| `as` | the type | `as email` |
| `with` | a modifier that needs a value | `with default "todo"` |

### Chaining

Fields that share `has` or `may have` can be joined with commas.

```
one entity.user has name with at most 100 characters, unique email as email
```

A comma only separates fields. Two limits on one field join with `and`.

A long line can wrap after a comma, `has` or `may have` **(proposed)**.

A change between `has` and `may have` needs a new sentence.

A single link can join a field list:

```
one entity.task may have
    description,
    one entity.user with fieldname assignee,
    due-date as date
```

A field is text unless you give a type **(proposed)**.

| Type | Go | PostgreSQL |
|---|---|---|
| `text` | `string` | `text`, or `varchar(n)` with a limit |
| `number` | `int64` | `bigint` |
| `decimal` | `string` | `numeric` |
| `date` | `time.Time` | `date` |
| `datetime` | `time.Time` | `timestamptz` |
| `yes-no` | `bool` | `boolean` |
| `email` | `string`, format checked | `varchar(254)` |
| `enums` | `string` **(proposed)** | `text` with a `CHECK` **(proposed)** |
| `time-dd:hh:mm` | `time.Duration` **(proposed)** | `interval` **(proposed)** |
| `secret` | `string`, the hash | `text` |

A `decimal` is sent as text, like `"12.50"`, so no precision is lost. A JSON number is refused.

It allows 20 digits before the point and 10 after. Replies keep the digits after the point.

`1.5` and `1.50` are the same value. Changing one to the other is not logged.

`voc` cannot calculate with decimals yet.

A `datetime` is sent like `2026-01-31T14:30:00+10:00`. Replies give it in UTC.

An optional field is a pointer in Go and allows `NULL`.

### Enums

```
status as enums "todo", "in-progress", "complete"
```

The field accepts only the listed values.

### Time

```
estimate as time-dd:hh:mm
```

It holds an amount of time: days, hours and minutes **(proposed)**.

### Defaults

```
priority as enums "high", "medium", "low" with default "medium"
```

The default is used when the caller sends nothing.

A default that is not in the enum list is a build error.

A `datetime` can default to the moment the record is saved:

```
created-at as datetime with default now
```

The app's clock sets it. A caller who may send the field can override it.

To stop that, leave it out of `with` on `create` and `update`.

A `datetime` can also default to a time after the record is saved:

```
expires-at as datetime with default 7 days from now
```

Use `minutes`, `hours`, `days` or `weeks`. A day is always 24 hours.

A required field with a default may be left out of `with`.

If `with` lists it without `?`, the caller must send it.

### Limits

Limits live in the entity file, so every scenario shares them.

```
one entity.user has name with at least 2 and at most 100 characters
```

`at least` sets a minimum **(proposed)**.

### Secrets

```
unique token as secret
```

The app makes a random value when it creates the record. It stores only a SHA-256 hash.

A secret is never in a reply. Naming one in `with`, a log or a copied value is a build error.

A secret must be stated with `has`. It takes no default or limits.

The random value itself is not kept. Sending it in a link is not built yet.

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
| B has or may have many A, plus either line above | one-to-many |
| B has or may have many A, with nothing on A | optional foreign key on A, with a warning **(proposed)** |
| A and B each have or may have many of the other | many-to-many |

Version 0.1 rejects one-to-one relationships **(proposed)**.

### Links to the same kind

An entity may link to itself, once or many times.

```
one entity.task may have one entity.task with fieldname parent on delete clear
one entity.task may have many entity.tasks
    with relationship as enums "blocks", "relates-to"(both ways)
```

A link to itself must say `may have`. The first record has nothing to link to.

`many` is stated once. It builds a `tasks_tasks` table with `task_id` and `other_task_id`.

"A blocks B" stores A as `task_id` and B as `other_task_id`.

`(both ways)` follows a value that reads the same from either end. Two records then hold it once.

It also stops a one-way value pointing back along that pair.

A record can never link to itself. The database refuses it with `409`.

A one-valued link can go after `with` in a scenario, such as `parent?`.

#### Linking two of one kind

```
create one entity.task with title, board, parent?
then link entity.task to other entity.task with relationship new-relationship?
```

`other` is the record the caller names. The request sends `otherTaskId` and `newRelationship`.

Swap the sides for the reverse: `link other entity.task to entity.task`.

`?` lets the caller leave the link out. The two keys then go together, or the request is `400`.

The line works after `create` and after `update`. An update line always needs the `?`.

Only the update blocks that write the line can link. Every block must write the same line.

Linking the same pair again changes its value. A `(both ways)` pair is found from either end.

The caller may name any record. Add a rule, such as "same board", to limit which ones.

A file with only this line is not supported yet. Neither is `unlink`.

### Many-to-many links

```
one entity.board may have many entity.users
    with role as enums "admin", "member" with default "member"
one entity.user may have many entity.boards
```

Both sides say `many`. That builds a `boards_users` table, so you write no extra entity.

`with` adds a value kept for each pair. State it on one side only.

Put a comma before each further `with`. `unique` is not supported there yet.

`many` is its own sentence. It can't go in a comma list of fields.

#### Joining

```
create one entity.board with title
then link entity.board to current entity.user with role "admin"
```

This adds the pair. A required value with no default must be stated.

After `create`, only the new record and `current` entity.user can be paired.

#### Checking membership

```
check current entity.user has role "admin" in entity.board
check current entity.user has role in entity.board
```

The first lets admins through. The second lets any member through.

`entity.board` is the one the caller names. A create must list `board` in `with`.

A refusal returns `403 Forbidden`. It works for `create` and `get`, not yet `update` or `delete`.

#### Either of two

```
check current entity.user has role "admin" in entity.board
    or no entity.user has role "admin" in entity.board
```

`or` passes when either side does. Indent it, or keep it on one line.

`no entity.user has role "admin"` passes while the board has no admin.

It says nothing about the caller. Add a membership check, or anyone signed in passes.

`or` only joins membership checks about the same record, for now.

#### Shared checks

A check about the caller can be written once, in an entity file.

```
(CHECK-BOARD-MEMBER)
check current entity.user has role in entity.board

(CHECK-BOARD-ADMIN)
check current entity.user has role "admin" in entity.board
    or no entity.user has role "admin" in entity.board
```

A scenario uses it by name, and writes its own message.

```
check(CHECK-BOARD-MEMBER)
...
otherwise(CHECK-BOARD-MEMBER) fail with "You are not a member of this board."
```

| | Rule | Shared check |
|---|---|---|
| Asks | is this record valid? | may you do this? |
| Starts with | a link name | `current` or `no` |
| `otherwise` | in the entity file | in each scenario |
| Name | optional | required, starting `CHECK-` |

Each name is unique across all entity files.

Its `otherwise` pairs like any other: by name, or else in order.

A shared check that nothing uses gets a warning.

#### Filtering a list

`check each` asks the check of every record. `skip it` leaves out those that fail.

```
check each(CHECK-BOARD-MEMBER)
get entity.boards for current entity.team
otherwise skip it
```

This lists only the boards you're on. If none pass, the list is empty.

The database filters in the same query. So pages are never left short.

It can only ask about the listed entity yet. There is no `skip all`.

#### Reading one record

```
(SCENARIO-002)
check(CHECK-BOARD-MEMBER)
get entity.board by id
otherwise fail with "You are not a member of this board."
```

This builds `GET /boards/{id}`. A refusal returns `403`.

A check may ask about an entity the record links to.

```
check(CHECK-BOARD-MEMBER)
get entity.task by id
otherwise fail with "You are not a member of this board."
```

Here `entity.board` means this task's board. The task needs exactly one link to it.

The checks run first. So a missing record also returns `403`, which hides what exists.

With no check, a missing record returns `404`.

#### Values of your own

```
check current entity.user has team-role "admin"
    or no entity.user has team-role "admin" in entity.team
```

The first line reads a field on whoever is signed in.

The second passes while nobody in your team has that value.

It needs `has one entity.team` checked first, if the link may be empty.

```
then update current entity.user.team-role to "admin"
```

This sets a field of the caller after the new record is saved.

Both save together or not at all. They only work with `create` so far.

#### Adding a person to your group

```
check(CHECK-TEAM-MEMBER)
check(CHECK-TEAM-ADMIN)
check entity.user has no entity.team
    or belongs to current entity.team
check entity.user has no team-role new-role in entity.team
then link entity.user to current entity.team
then update entity.user.team-role to new-role
```

This builds `POST /team/users` with `userId` and `newRole`, and replies `204`.

The name after `new-` is yours to choose. Use the same one throughout.

The person joins your team, or a teammate's value changes.

A check that they have no team is required, so nobody is moved.

#### Listing members

```
check(CHECK-BOARD-MEMBER)
get entity.users with role in entity.board
otherwise fail with "You are not a member of this board."
```

This lists the people paired with a board, each with their `role`.

It builds `GET /boards/{id}/users`, matching the path that adds a member.

```
{"items": [{"id": 1, "name": "Ann", "email": "ann@example.com", "teamId": 1, "role": "admin"}]}
```

The newest records come first. `limit to page-size` and cursors work as on other lists.

It can sit beside another list of the same entity, such as your team's users.

#### Several requests in one file

A `get` file may hold several blocks. Each starts with a `(NAME)` line.

Each block is a separate request. In an `update` file, blocks are permissions for one request.

The name only marks the block, and appears as a comment in the handler.

#### Adding someone else

A scenario with only a `link` line adds a pair the caller names.

```
check current entity.user has role "admin" in entity.board
check entity.user belongs to entity.board.team
check entity.user has no role of new-role in entity.board
then link entity.board to entity.user with role new-role
otherwise ...
```

It builds `POST /boards/{id}/users` with `{"userId": 3, "newRole": "admin"}`.

If the pair exists, `link` changes its value. A success returns `204`.

| Wording | Meaning |
|---|---|
| `entity.user` (no `current`) | the user the caller names |
| `new-role` | a value for `role` that the caller sends |
| `with role "member"` | a fixed value instead |
| `{new-role}` in a message | the value sent |

A check about the caller returns `403`. A check about the named user returns `409`.

An unknown user returns `422`, but only after the caller's checks pass.

The board stays locked while the checks run. So two requests can't both pass them.

Only one such scenario per pair yet. It can't remove a pair.

#### Rules on membership

```
check assignee has role in the entity.board
otherwise fail with "Assignee does not belong to this task's board."
```

The assignee must be a member of the task's board. A refusal returns `409 Conflict`.

With no value, the database enforces it too, using a foreign key to the pair table.

With a value, such as `has role "admin"`, only the service checks it.

### Named links

```
one entity.task has one entity.user with fieldname reporter
one entity.task may have one entity.user with fieldname assignee
```

The name lets one entity link to another twice.

A link's name is used in `.vf` files. Generated code adds an ID suffix.

| Where | Name |
|---|---|
| `.vf` files | `assignee` |
| Database | `assignee_id` |
| Go | `AssigneeID` |
| JSON | `assigneeId` |

### `has many` and `may have many`

| Wording | Meaning |
|---|---|
| `one entity.team has many entity.users` | at least one user, enforced |
| `one entity.team may have many entity.users` | zero or more users |

`has many` is checked when the whole request finishes, not after each line.

So a new team can be empty between `create` and `link`. Nothing else sees it.

A scenario that creates a team must also link a user. Otherwise the build fails.

A request that would leave a team with no users fails **(proposed)**.

### Authentication

```
one entity.user authenticates with email and password
```

This sentence turns on sign-in for the entity. The compiler generates login and logout.

`password` is not a field you declare. Only a hash of it is stored **(proposed)**.

A password needs 8 characters or more, and at most 72 bytes **(proposed)**.

Login is `POST /login`, and logout is `POST /logout` **(proposed)**.

A session lasts 30 days **(proposed)**.

The other field must be `unique`, so it finds one record **(proposed)**.

#### Sessions

Sessions live on the server, in PostgreSQL. The browser holds a random token in a cookie.

The database stores only a hash of the token **(proposed)**. The cookie is `HttpOnly` and `Secure` **(proposed)**.

Logging out deletes the session, so it stops working at once.

Requests sent by other websites are refused with `403` **(proposed)**.

Built-in middleware finds the signed-in record. Scenarios don't describe any of this.

A request that needs sign-in, without a session, returns `401` **(proposed)**.

### Delete behaviour

Write it on the link. It says what happens when the linked record is deleted.

```
one entity.notification has one entity.user with fieldname recipient on delete remove
```

Deleting that user removes their notifications.

| Wording | When the linked record is deleted |
|---|---|
| `on delete block` | the delete is refused |
| `on delete remove` | this record is deleted too |
| `on delete clear` | this record stays, with an empty link |

`block` is the default.

`clear` on a required link is a build error.

A `has many` side always has records, so blocking means it can never be deleted.

In many-to-many, deleting either side removes only the links.

### Rules

A rule is a fact that must stay true about every record.

It lives in the entity file, so no scenario can forget it.

```
(RULE-001)
check assignee belongs to the entity.team
otherwise fail with "Assignee does not belong to this task's team."
```

Here the assignee must be on the task's team.

In a rule, `the entity.team` means this record's team.

Every request that creates or changes the record checks it. Scenarios don't mention it.

A rule about an empty link is skipped. A task with no assignee passes.

A broken rule returns `409 Conflict` with the message.

#### Where a rule is enforced

A rule lives in two places.

The service checks it before saving. It locks the other record until the save ends.

The database keeps it too, as a foreign key over two columns. This is the backstop.

Moving a user can break a rule too. The database refuses that move while tasks need them.

No scenario can move a user yet. So the service doesn't check moves.

#### Keeping the last one

```
(RULE-001)
check entity.team keeps at least one entity.user with team-role "admin"
otherwise fail with "Team must have at least one admin"
```

A team cannot lose its only admin. Demoting, moving or deleting them returns `409`.

A team with no admin is left alone. The rule starts once it has one.

A database trigger keeps it, so no request can get around it.

#### No loops

```
check parent never loops
otherwise fail with "A task cannot be its own ancestor."

check relationship "blocks" never loops
otherwise fail with "Tasks cannot block each other."
```

The first names a link to the same kind. The second names one value of the `many` link.

A value marked `(both ways)` cannot be used here, since it always loops.

#### Linked records stay alike

```
check linked entity.task has the same entity.board
otherwise fail with "Linked tasks must be on the same board."
```

`linked entity.task` is any task connected to this one, by any link.

A link added later is covered without changing the rule.

Moving a linked record is refused too. Database triggers keep both of these rules.

#### Rule names

`(RULE-001)` goes on its own line, above the `check`. It names the `check` and `otherwise` pair.

Errors and editor warnings call it `TASK ENTITY RULE-001`.

Unnamed rules are numbered in order, from `001`, for each entity.

Inserting a rule shifts the numbers of the rules after it.

Both records need exactly one link to the named entity.

## 5. Scenario files

A scenario says what one request does. Its lines run from top to bottom.

### Sentence patterns

```
check[(<name>)] current entity.<a> has [no | one] entity.<b>
check[(<name>)] current entity.<a> has <field> ["<value>"] in entity.<b>
check[(<name>)] no entity.<a> has <field> ["<value>"] in entity.<b>
check[(<name>)] entity.<a> has no <field> [of ("<value>" | new-<field>)] in entity.<b>
check[(<name>)] entity.<a> belongs to entity.<b>.<link>
check[(<name>)] <link> belongs to current entity.<b>
check[(<name>)] entity.<a> belongs to current entity.<b> [via entity.<a>.<link>]
[then] create one entity.<a> [with <fields>]
[then] update one entity.<a> [with <fields>]
[then] delete [one] entity.<a>
[then] [link | unlink] [current] entity.<a> [to | from] [current] entity.<b> [via entity.<a>.<link>] [with <field> "<value>"]
otherwise[(<name>)] fail with "<message>"
```

Lines appear in this order: `check`, actions, `otherwise`.

The first action may drop `then` **(proposed)**. Later actions start with `then`.

`check` and `otherwise` are optional. They must appear together **(proposed)**.

Requests don't use `when`. It is reserved for reacting to other events.

The file name becomes the method name.

The entity in the first action line owns the method **(proposed)**.

The whole scenario runs in one transaction **(proposed)**. Any failure undoes every change.

A failed `check` returns `409 Conflict` with the message **(proposed)**.

A failed ownership check returns `403 Forbidden`. See "Who a record belongs to".

### Checks and their messages

A name pairs each `check` with its `otherwise`:

```
check(CHECK-001) current entity.user has one entity.team
check(CHECK-002) assignee belongs to current entity.team
create one entity.task with title, assignee?
then link entity.task to current entity.team
otherwise(CHECK-001) fail with "Join a team first"
otherwise(CHECK-002) fail with "Assignee does not belong to team: {current entity.team.name}"
```

A name joins two lines only when both carry it.

All other lines pair in order. The first `check` left takes the first `otherwise` left.

The counts must match. Two lines with different names never pair.

Checks run from the top. The first failure stops the request **(proposed)**.

`assignee belongs to current entity.team` compares two team links.

It passes when the assignee's team is yours. It is skipped when no assignee is sent **(proposed)**.

### No nested declarations

A scenario states the conditions for success. It does not describe a decision path.

So a `check` never holds another `check`, and an action is written once.

Avoid this:

```
check no entity.user has role "admin" in entity.board
    create one entity.task with title
otherwise
    check current entity.user has role "admin" in entity.board
        create one entity.task with title
```

Write this instead:

```
check current entity.user has role "admin" in entity.board
    or no entity.user has role "admin" in entity.board
create one entity.task with title
```

#### How to flatten branches

1. List every path on which the action happens.
2. Join those paths with `or`, and write the action once.
3. Drop conditions another path already covers.

In step 3, "no admin, or has admin and I am one" shortens. It becomes "no admin, or I am one".

That shortcut is the absorption law of Boolean algebra.

#### Check for missing cases

Draw a decision table with a row for each case:

| Board has an admin? | You are | Allowed? |
|---|---|---|
| no | a member | yes |
| no | an outsider | no |
| yes | a member | no |
| yes | an admin | yes |

The outsider row is easy to miss. It needs its own `check` for membership.

Each separate reason to refuse gets its own `check` and message.

### Messages

Text in `{...}` is filled in when the request runs.

State the field to print, such as `{current entity.team.name}`.

### Naming records

`one` introduces a new record. After that, `entity.team` means the same record.

`the entity.team` also works **(proposed)**.

After `no`, `entity.team` means any team. It doesn't need introducing.

`current entity.user` is whoever sent the request. Using it means the request needs sign-in.

Only an entity that `authenticates` can sign in.

`current entity.team` is the signed-in user's team.

The compiler follows the user's link to find it. That needs exactly one link to `team`.

### Scenarios cannot create definitions

A scenario can only use entities and relationships from entity files.

A missing one is an error. The error suggests the line or file to add.

### Creating a record

`create-user.scenario.vf`

```
create one entity.user with email, name, password
```

`with` lists the fields the caller sends. Without it, every field is accepted.

Leaving a required field out of `with` is a build error. Callers never send `Id`.

An entity that `authenticates` needs `password` in the list.

#### Renaming an input

```
create one entity.user with email, name=userName, password
```

The field goes on the left. The key the caller sends goes on the right.

Here the app reads `userName` and saves it as `name`. Error messages say `userName`.

The compiler generates a request record, such as `CreateUserRequest`, and saves the entity.

#### Inputs the caller may skip

```
create one entity.task with
    title,
    description?,
    priority?
```

`?` means the caller may leave it out.

A listed input without `?` must be sent. This holds even for optional fields.

It only affects this request. The field stays optional in the entity file.

Use it on an optional field, or one with a default **(proposed)**.

A list can break onto new lines, with or without commas **(proposed)**.

### Linking records

`link` uses the relationship from the entity files.

Here `user` may have one `team`. So this sets the user's `team_id`:

```
then link current entity.user to entity.team
```

When two links could apply, `via` picks one:

```
then link entity.task to current entity.user via entity.task.reporter
```

`unlink` removes a link **(proposed)**.

### Updating a record

```
(SCENARIO-001)
check entity.task belongs to current entity.user via entity.task.reporter
update entity.task
otherwise fail with "You do not have permission to update this task."

(SCENARIO-002)
check entity.task belongs to current entity.user via entity.task.assignee
update entity.task with title, description, status, estimate, due-date
otherwise fail with "You do not have permission to update these fields."
```

This builds `PATCH /tasks/{id}`. Success returns `200` with the whole record.

#### Sending changes

The caller sends only what they want to change. Everything else stays as it is.

`null` empties an optional value. A required value cannot be emptied.

#### Who may change what

`with` lists the fields and links a caller may change. Without it, they may change all of them.

Each block under a `(NAME)` line is one permission. A caller gets every permission they pass.

So the reporter may change anything. The assignee may change five things.

A caller who passes no block gets the first block's message.

A caller who sends a name they may not change gets their own block's message.

Nothing is saved when any value is refused.

The entity file's rules and limits still apply. A record never counts as a duplicate of itself.

A missing record returns `404 Not Found`.

### Deleting a record

```
check entity.task belongs to current entity.user via entity.task.reporter
delete entity.task
otherwise fail with "You do not have permission to delete this task."
```

This builds `DELETE /tasks/{id}`. Success returns `204 No Content` **(proposed)**.

An ID with no record returns `404 Not Found`.

The entity file decides what happens to related records. A blocked delete returns `409 Conflict`.

A delete with no `check` is open to anyone. The build warns **(proposed)**.

### Who a record belongs to

`entity.task belongs to current entity.user` means the task links to you.

A task links to users twice. So `via entity.task.reporter` picks one.

`entity.task belongs to current entity.team` means the task is your team's.

A failed check about `current entity.user` returns `403 Forbidden`. Other checks return `409`.

### Logging changes

These go in an entity file. Each action gets its own line.

```
log entity.task creation
log entity.task updates in
    title, status, priority, assignee, estimate, due-date
log entity.task deletion
```

Only the stated actions are logged. `voc` builds the history table, here `task_logs`.

You don't write an entity file for it.

#### What gets written

| Action | Lines added |
|---|---|
| creation | one per listed field that has a value |
| updates | one per listed field that changed |
| deletion | one, with no field or values |

`creation` uses the fields of the `updates in` line, so it needs one.

| Column | Holds |
|---|---|
| `task_id`, `record_name` | which record, and its name then |
| `actor_id`, `actor_name` | who did it |
| `action`, `field` | `created`, `changed` or `deleted`, and which field |
| `from_value`, `to_value` | the old and new values |
| `from_name`, `to_name` | names, when the value is a link |

A name comes from `name`, else `title`, else the sign-in field.

A `with` value of a link to the same kind can be listed too, such as `relationship`.

Both records keep the line. The far end of a one-way value reads `incoming relationship`.

Adding, changing and removing the link are each kept, with the other record's name.

#### Guarantees

A database trigger writes each line. Every change is recorded, however it is made.

That covers `update`, `then update`, `link`, `on delete` and `when` files. New kinds of request need nothing extra.

The line is saved with the change. Neither happens without the other.

History stays when records or people are deleted. So it has no foreign keys.

The app tells the database who is signed in, on every query.

A change with nobody signed in has no actor. Sign-up and `when` files are examples.

Changes made straight in the database are recorded too, with no actor.

#### Not supported yet

- Reading history through a scenario.
- Removing old history.
- Logging pairs between two kinds, such as a user's role on a board.

### Generated tests

`voc build` writes request tests into `tests/`. You write nothing for them.

```
TEST_DATABASE_URL=postgres://... go test ./tests
```

Each test gets an empty schema, which is dropped afterwards. It sets up records, calls the API, then checks the database.

#### Where cases come from

| Line | Cases |
|---|---|
| `check ... otherwise fail with` | it passes, and it refuses with your message |
| `current entity.<name>` | signed out returns `401` |
| field types and limits | missing, too long or unknown values |
| `update` blocks | what each caller may and may not change |
| `get` | only your records, their order, page limits, cursor pages |
| `when ... otherwise do nothing` | it happens on create and update, with its text; it doesn't; no change |
| `log` | the history row is saved |

`when` work runs straight after each call, so tests don't wait.

Every line in your files is a promise. `voc` lists them all, separately from writing tests.

A promise no test proves is printed, with its file, line and reason.

```
not tested (1):
  update-task.scenario.vf:3: update-task: block 1 may change team (changing it alone would break a rule)
```

`tests/vof_coverage_gen_test.go` also names the test behind each proven promise.

#### Limits

The tests show the code matches your files. They can't show your files say the right thing.

A rule is checked twice, in code and by the database. These tests can't tell which one refused.

Responses are checked for status, messages and IDs, not every returned value.

Writing your own examples is not supported yet.

### Listing records

```
get entity.notifications for current entity.user
    limit to page-size with default 20 and at most 100,
    starting after cursor,
    order by entity.notification.created-at descending
```

This builds `GET /notifications`. No session returns `401`. No records returns an empty list.

#### Whose records

`for current entity.user` lists the records linked to you. So no `check` is needed.

`for current entity.team` lists your team's records. With no team, the list is empty.

Some entities link to the same place twice. Then add `via entity.task.assignee`.

#### A record the caller names

```
check current entity.user has role in entity.board
get entity.tasks for entity.board
otherwise fail with "You are not a member of this board."
```

Without `current`, the caller names the board: `GET /tasks?boardId=3`.

A missing `boardId` returns `400`. A board you're not in returns `403`, even if it doesn't exist.

With no `check`, anyone signed in can list any board. The build warns about that.

#### Pages

```
GET /notifications?pageSize=20&cursor=abc123
{"items": [...], "nextCursor": null}
```

`pageSize` outside the limit returns `400`. The defaults are 20, and 100 at most.

Every list pages by cursor. The reply carries `nextCursor`, and `null` means the end.

You needn't write `starting after cursor`, though you may.

A cursor remembers the last record. New records don't make any repeat or get skipped.

Without that line, only the first page can be read.

#### Order

`order by` names a required field, then `ascending` or `descending`.

Records with the same value are ordered by ID. Without `order by`, the newest come first.

#### Not supported yet

- Filtering, or ordering by two fields or an optional one.
- Two `get` files for one entity.
- A `check` on a `for current` list.

### Reacting to a change

A `when` file runs after something changes. No one sends it a request.

```
when entity.task.assignee is set
check entity.task.reporter is not entity.task.assignee
then create entity.notification with
    title = "{entity.task.reporter.name} assigned {entity.task.title} to you.",
    recipient = entity.task.assignee
otherwise do nothing
```

#### When it fires

"Set" means a new value, or a different one. Clearing it or saving it again does not fire.

Both `create` and `update` requests can fire it.

#### The lines

`check entity.a.x is [not] entity.a.y` decides whether to act.

`otherwise do nothing` skips the work. The request has already succeeded.

`then create` sets each value with `name = value`. Fields left out take their defaults.

A path reads the watched record, such as `entity.task.title`.

It can follow one link, such as `entity.task.reporter.name`.

`current` is not allowed. No one is signed in when it runs.

#### The outbox

The request saves an event in the same transaction as the record. You get both or neither.

The event keeps the values as they were at that moment.

A worker inside the app checks every second. The work and the "done" mark succeed together.

A failed event waits longer before each retry. After 10 tries it is marked failed.

Finished events are deleted after 7 days. Failed ones are kept.

If a linked record was deleted first, nothing is created.

Several app copies can run. They never take the same event.

#### Not supported yet

- Comparing or copying dates, decimals and yes-no values.
- Creating an entity that has rules, signs in, or sets a unique field.
- One `when` file setting off another.
- Watching a value that a `link` line sets.

### Where checks run

| Check | Layer |
|---|---|
| missing or invalid session | Presentation |
| missing data, wrong type, format or limit | Presentation |
| `check` lines, value already used, related record missing | Service |
| rules | Service, with the database as a backstop |
| final guard against duplicates | Database |

## 6. Example

`user.entity.vf`

```
one entity.user has
    name with at most 100 characters,
    unique email as email
one entity.user may have one entity.team
one entity.user authenticates with email and password
```

`team.entity.vf`

```
one entity.team has name with at most 100 characters
one entity.team has many entity.users
```

`create-team.scenario.vf`

```
check current entity.user has no entity.team
then create one entity.team with name
then link current entity.user to entity.team
otherwise fail with "User is already in a team."
```

## 7. Generated layers

```
Presentation → Service → DAC ← DAL → Database
```

| Layer | Folder | For the example |
|---|---|---|
| Presentation | `internal/handler` | `POST /teams` |
| Service | `internal/service` | `TeamService.CreateTeam` |
| DAC (Data Access Contract) | `internal/dac` | `dac.UserStore`, `dac.TeamStore` |
| DAL (Data Access Layer) | `internal/dal` | `dal.UserStore`, `dal.TeamStore` |
| Database | `db/migrations` | `users`, `teams` |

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
- Start each generated Go file with `// Code generated by voc. DO NOT EDIT.`
- Put hand-written code in separate files of the same package.
- Pass a `context.Context` as the first argument of data and service methods.
- Return an `error` for a failed check.
- Use `net/http` for endpoints **(proposed)**.
- Use `pgx` for data access. VOF writes the queries itself **(proposed)**.
- Use `goose` for migrations, embedded in the binary **(proposed)**.
- `app migrate` applies migrations. Starting the app never does **(proposed)**.
- A missing related record returns `422` **(proposed)**.

## 9. Build

`voc check` reports errors without writing files.

`voc build -out <folder>` writes elsewhere. The default is the project folder.

`voc migrate` writes the next migration. It takes the same folders.

Build removes generated files that are no longer needed. Run `go mod tidy` afterwards.

The compiler builds sign-in, `create`, `update`, `get`, `delete`, `link`, `check` and `when`.

It does not build these yet:

- `unlink`
- an update that could empty a `has many` side
- an update that moves a record a rule depends on
- a delete that could leave a `has many` side empty
- moving a record that is already linked
- removing a pair from a many-to-many link
- a membership check on an `update` or `delete`

For now, a request scenario needs one `create`, `update`, `delete` or `get` line.

An `update` file may hold several blocks, with one `update` line each.

Only one entity can authenticate.

Each entity can have one scenario each to create, update and delete.

A default only works on an enum, or `now` on a `datetime`.

Two entities cannot link to each other, even with named links.


Steps 6 and 7 below are not built either.

`voc build` does this:

1. Reads every `.vf` file in the project.
2. Parses each file. Reports every error with its file and line.
3. Merges all files into one model.
4. Checks for contradictions and unknown names.
5. Generates the code.
6. Writes the first migration, if the project has none.

Any error stops the build before files are written.

The build never changes a database. Run `app migrate` to apply migrations.

### Migrations

`vof.snapshot.json` records the database your migrations build. Commit it with them.

`voc build` writes `00001_initial.sql` once. It never rewrites a migration.

When your files move ahead of the database, the build warns you. Run `voc migrate`.

It writes the difference as `00002_changes.sql`, then `00003`, and updates the snapshot.

You may edit a migration before applying it. The snapshot still describes your `.vf` files.

If a migration was never applied anywhere, you may delete `db/migrations` and build again.

#### Safe changes

`voc` writes these:

- new entities and many-to-many links
- new optional fields and links, and new required fields with a default
- looser limits, more enum values, new defaults, and required becoming optional

#### Risky changes

`voc migrate` lists every risky change and writes no migration.

It assumes every table has rows. It never connects to your database.

The first time, it drafts `changes.vf` beside your entity files. You finish it and run again.

It never overwrites a `changes.vf` you already have.

#### The changes file

```
rename entity.task.title to name
remove entity.task.estimate
populate entity.task.priority with "medium"
```

| Line | Meaning |
|---|---|
| `rename` | keeps the data under the new name |
| `remove` | deletes a field, link or entity, with its data |
| `populate` | gives existing rows a value for a newly required field |

`#` starts a comment line. A draft comments out every `remove`, so you switch it on.

A draft guesses a rename when one field goes and a similar one appears. Check the guess.

`with ?` means not answered yet.

After writing the migration, `voc` copies your lines into it and deletes `changes.vf`.

Going down restores a removed column, but not its data.

#### Populating a link

A new required link needs a record to point at. `voc` can make one per group:

```
populate entity.task.board with one entity.board per entity.team with
    title = "General",
    team = entity.task.team
then link entity.board to every entity.user in entity.team with role "member"
```

Every team gets one board, even a team with no tasks.

Each task moves to its own team's board. The old `team` link says which.

| Line | Meaning |
|---|---|
| `title = "General"` | a value every new record gets |
| `team = entity.team` | the record belongs to its group |
| `then link ... to every ...` | pairs each record with everyone in its group |

`entity.team` and `entity.task.team` mean the same here.

Each required field of the new entity must be set. The migration runs in one transaction.

#### No line yet

- renaming an entity
- a type change, a tighter limit, or a removed enum value
- a new `unique`, or a new rule, on data you already have
- turning on sign-in for an entity that exists

For a required link, `voc` suggests **expand and contract**: add, move the data, then tighten.

The last step can't be written yet.

### The diagram

`voc build` adds `erd.vf` to the project folder if it's missing.

It never overwrites one, so your layout is safe.

A file named `erd.vf` opens in VS Code as a canvas of every entity and link.

Scroll to pan, pinch to zoom, and drag boxes to move them.

Click a line to read it, such as "One team may have many boards."

Two buttons at the top pick a schema. One, named after your folder, shows your tables.

`system` shows what `voc` creates for itself: sessions, the outbox and history logs.

The tables come from your `.vf` files, so the diagram can't go stale. `erd.vf` only keeps where each box sits.

`voc erd` prints the same data as JSON.

## 10. Errors and warnings

| Problem | Level |
|---|---|
| Sentence matches no pattern | error |
| Unknown entity or relationship | error |
| Entity file defines a different entity | error |
| Two lines contradict each other | error |
| An entity used before it is introduced | error |
| `current entity.x` with no single way to find it | error |
| A default that is not in the enum list | error |
| A `check` with no matching `otherwise` | error |
| Two rules in one entity share a name | error |
| `password` missing when creating an entity that authenticates | error |
| `on delete clear` on a required link | error |
| A scenario creates a `has many` record and adds nothing to it | error |
| Unique `text` field with no `at most` limit | error |
| Relationship stated from the `many` side only | warning |

## 11. Editor support (later)

The parser is a separate library. The compiler and editor extension both use it.

The editor will suggest entities after `entity.`. It will offer to create missing entity files.

## 12. Open questions

- How do checks compare field values, such as a date or status?
- How do you rename a field without losing its data?
- Should a scenario say whether it has an HTTP endpoint?
- How is an event written with `when`?
- How does a request say which existing record it means, such as a team to join?
- What happens if `link` finds a link already set and nothing checks it?

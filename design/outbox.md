# Outbox design

This is built. `SPEC.md` has the rules.

An outbox is a table of work to do later. A request writes to it, and a worker does the work.

## The wording

```
when entity.task.assignee is set
check entity.task.reporter is not entity.task.assignee
then create entity.notification with
    title = "{entity.task.reporter.name} assigned {entity.task.title} to you.",
    recipient = entity.task.assignee
otherwise do nothing
```

### When it fires

"Set" means the value is new, or changed to a different one.

Clearing it does not fire. Saving the same value again does not fire.

Both `create` and `update` requests can fire it.

### What the lines mean

`check` decides whether to act. `otherwise do nothing` skips the work without failing anything.

`current` is not allowed here. No one is signed in when the worker runs.

## What gets saved

The request writes the event in the same transaction as the task. You get both or neither.

There is one row for each `when` file. So each one retries on its own.

| Column | Holds |
|---|---|
| `id` | order of arrival |
| `handler` | which `when` file should run |
| `payload` | the values that file reads, as they were at save time |
| `created_at` | when it happened |
| `attempts`, `next_try_at` | retry state |
| `done_at`, `failed_at`, `last_error` | how it ended |

For this file, the values are the assignee, the reporter, their name and the title.

## The worker

It runs inside the app. There is nothing extra to deploy.

Every second, it takes the oldest ready row. It locks the row, so two app copies never share it.

It runs the `check`, creates the notification and marks the row done. All of that is one transaction.

### When it fails

The work is undone. The worker records the error and waits longer before each retry.

After 10 tries, the row is marked failed and left for a person to check.

Rows may finish out of order after a retry.

### When a record is gone

If the recipient was deleted first, the worker marks the row done and creates nothing.

### Cleaning up

Done rows are deleted after 7 days. Failed rows are kept.

## Where the code goes

| Layer | Job |
|---|---|
| Service (the request) | notices the change and writes the event |
| DAC and DAL | read and write the outbox table |
| Worker | picks up rows, like a handler for events |
| Service (the `when` file) | runs the check and creates the record |

## Build errors

- A path that does not exist, such as `entity.task.reporter.nickname`.
- A required field of the new record that nothing sets.
- `when` files that trigger each other in a loop.

## Open questions

Deleting a user is blocked while they have notifications. This wording on the link would fix that:

```
one entity.user with fieldname recipient on delete remove
```

Kahn cannot read records yet. So nobody can see their notifications until it can.

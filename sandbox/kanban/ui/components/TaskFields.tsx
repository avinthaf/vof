import type { Task, User } from '@/lib/api';
import { toShort } from '@/lib/duration';
import { input } from './ui';

export const statuses = ['todo', 'in-progress', 'complete', 'archived'];

// TaskFields lists the inputs. With a task, it also remembers the old values.
export function TaskFields({ task, users }: { task?: Task; users: User[] }) {
  const old = {
    title: task?.title ?? '',
    description: task?.description ?? '',
    status: task?.status ?? 'todo',
    priority: task?.priority ?? 'medium',
    assigneeId: String(task?.assigneeId ?? ''),
    dueDate: task?.dueDate ?? '',
    estimate: task?.estimate ? toShort(task.estimate) : '',
  };
  return (
    <>
      {task && <input type="hidden" name="id" value={task.id} />}
      {task && Object.entries(old).map(([key, v]) => <input key={key} type="hidden" name={`old.${key}`} value={v} />)}
      <label className="block text-sm">Title
        <input name="title" required maxLength={200} defaultValue={old.title} className={input} />
      </label>
      <label className="block text-sm">Description
        <textarea name="description" rows={3} defaultValue={old.description} className={input} />
      </label>
      <div className="grid grid-cols-2 gap-3">
        <label className="block text-sm">Status
          <select name="status" defaultValue={old.status} className={input}>
            {statuses.map((s) => <option key={s}>{s}</option>)}
          </select>
        </label>
        <label className="block text-sm">Priority
          <select name="priority" defaultValue={old.priority} className={input}>
            <option>high</option><option>medium</option><option>low</option>
          </select>
        </label>
        <label className="block text-sm">Assignee
          <select name="assigneeId" defaultValue={old.assigneeId} className={input}>
            <option value="">Nobody</option>
            {users.map((u) => <option key={u.id} value={u.id}>{u.name}</option>)}
          </select>
        </label>
        <label className="block text-sm">Due date
          <input type="date" name="dueDate" defaultValue={old.dueDate} className={input} />
        </label>
      </div>
      <label className="block text-sm">Estimate
        <input name="estimate" placeholder="1h33m" defaultValue={old.estimate} className={input} />
      </label>
    </>
  );
}

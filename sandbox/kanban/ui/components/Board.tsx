'use client';

import { useCallback, useOptimistic, useState, useTransition } from 'react';
import { createTask, deleteTask, moveTask, updateTask } from '@/app/actions';
import type { Task, User } from '@/lib/api';
import { ActionForm } from './ActionForm';
import { statuses, TaskFields } from './TaskFields';
import { button, quiet } from './ui';

export function Board({ boardId, tasks, users, me }: {
  boardId: number;
  tasks: Task[];
  users: User[];
  me?: number;
}) {
  const [open, setOpen] = useState<Task | 'new' | null>(null);
  const [error, setError] = useState('');
  const [, start] = useTransition();
  // Move the card at once. It snaps back if the API refuses.
  const [shown, move] = useOptimistic(tasks, (list, change: { id: number; status: string }) =>
    list.map((t) => (t.id === change.id ? { ...t, status: change.status } : t)));
  const close = useCallback(() => setOpen(null), []);
  const name = (id: number | null) => users.find((u) => u.id === id)?.name ?? 'Nobody';

  function drop(id: number, status: string) {
    if (!shown.some((t) => t.id === id && t.status !== status)) return;
    setError('');
    start(async () => {
      move({ id, status });
      const result = await moveTask(id, status);
      if (result.error) setError(result.error);
    });
  }

  function remove(id: number) {
    start(async () => {
      const result = await deleteTask(id);
      setError(result.error);
      close();
    });
  }

  return (
    <>
      <div className="mb-4 flex items-center justify-between gap-3">
        <button className={button} onClick={() => setOpen('new')}>New task</button>
        {error && <p role="alert" className="text-sm text-red-600">{error}</p>}
      </div>
      <div className="grid gap-4 md:grid-cols-4">
        {statuses.map((status) => (
          <section
            key={status}
            aria-label={status}
            onDragOver={(e) => e.preventDefault()}
            onDrop={(e) => drop(Number(e.dataTransfer.getData('text/plain')), status)}
            className="min-h-40 rounded-lg bg-slate-200/60 p-3"
          >
            <h2 className="mb-2 text-sm font-semibold capitalize">{status.replace('-', ' ')}</h2>
            <ul className="space-y-2">
              {shown.filter((t) => t.status === status).map((t) => (
                <li key={t.id} draggable onDragStart={(e) => e.dataTransfer.setData('text/plain', String(t.id))}>
                  <button onClick={() => setOpen(t)} className="w-full rounded-md bg-white p-3 text-left shadow-sm">
                    <span className="block text-sm font-medium">{t.title}</span>
                    <span className="mt-1 block text-xs text-slate-500">
                      {t.priority} · {name(t.assigneeId)}{t.dueDate && ` · due ${t.dueDate}`}
                    </span>
                    {t.parentId && (
                      <span className="mt-1 block text-xs text-slate-400">
                        Part of {tasks.find((p) => p.id === t.parentId)?.title ?? `task ${t.parentId}`}
                      </span>
                    )}
                  </button>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
      {open && (
        <div className="fixed inset-0 overflow-y-auto bg-black/40 p-4">
          <div role="dialog" aria-modal="true" className="mx-auto max-w-md space-y-3 rounded-lg bg-white p-4">
            <div className="flex items-center justify-between">
              <h2 className="font-semibold">{open === 'new' ? 'New task' : 'Edit task'}</h2>
              <button className={quiet} onClick={close}>Close</button>
            </div>
            {open !== 'new' && <p className="text-xs text-slate-500">Reported by {name(open.reporterId)}</p>}
            <ActionForm
              key={open === 'new' ? 'new' : open.id}
              action={open === 'new' ? createTask : updateTask}
              submit={open === 'new' ? 'Create' : 'Save'}
              onDone={close}
            >
              {open === 'new' && <input type="hidden" name="boardId" value={boardId} />}
              <TaskFields task={open === 'new' ? undefined : open} users={users} tasks={tasks} />
            </ActionForm>
            {open !== 'new' && open.reporterId === me && (
              <button className={`${quiet} text-red-600`} onClick={() => remove(open.id)}>Delete task</button>
            )}
          </div>
        </div>
      )}
    </>
  );
}

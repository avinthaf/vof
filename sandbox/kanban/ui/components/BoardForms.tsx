'use client';

import { useState } from 'react';
import { addMember, createBoard } from '@/app/actions';
import type { Member, User } from '@/lib/api';
import { ActionForm } from './ActionForm';
import { input, quiet } from './ui';

export function NewBoardForm({ onDone }: { onDone?: () => void }) {
  return (
    <ActionForm action={createBoard} submit="Create board" onDone={onDone}>
      <label className="block text-sm">Board title
        <input name="title" required maxLength={100} className={input} />
      </label>
      <label className="block text-sm">Description
        <textarea name="description" rows={2} className={input} />
      </label>
    </ActionForm>
  );
}

// BoardTools opens the "new board" and "add member" dialogs.
export function BoardTools({ boardId, users, members }: {
  boardId: number;
  users: User[];
  members: Member[];
}) {
  const [open, setOpen] = useState<'board' | 'member' | null>(null);
  const [saved, setSaved] = useState('');
  const show = (which: 'board' | 'member') => {
    setSaved('');
    setOpen(which);
  };

  return (
    <div className="ml-auto flex items-center gap-1">
      {saved && <p role="status" className="text-sm text-green-700">{saved}</p>}
      <button className={quiet} onClick={() => show('member')}>Add member</button>
      <button className={quiet} onClick={() => show('board')}>New board</button>
      {open && (
        <div className="fixed inset-0 z-10 overflow-y-auto bg-black/40 p-4">
          <div role="dialog" aria-modal="true" className="mx-auto max-w-md space-y-3 rounded-lg bg-white p-4">
            <div className="flex items-center justify-between">
              <h2 className="font-semibold">{open === 'board' ? 'New board' : 'Add member'}</h2>
              <button className={quiet} onClick={() => setOpen(null)}>Close</button>
            </div>
            {open === 'board' ? (
              <NewBoardForm onDone={() => setOpen(null)} />
            ) : (
              <ActionForm
                action={addMember}
                submit="Save"
                onDone={() => {
                  setOpen(null);
                  setSaved('Member saved.');
                }}
              >
                <input type="hidden" name="boardId" value={boardId} />
                <ul aria-label="Board members" className="text-sm text-slate-600">
                  {members.map((m) => <li key={m.id}>{m.name} · {m.role}</li>)}
                </ul>
                <label className="block text-sm">Teammate
                  <select name="userId" className={input}>
                    {users.map((u) => <option key={u.id} value={u.id}>{u.name} ({u.email})</option>)}
                  </select>
                </label>
                <label className="block text-sm">Role
                  <select name="newRole" defaultValue="member" className={input}>
                    <option>member</option><option>admin</option>
                  </select>
                </label>
                <p className="text-xs text-slate-500">Choosing someone already on the board changes their role.</p>
              </ActionForm>
            )}
          </div>
        </div>
      )}
    </div>
  );
}

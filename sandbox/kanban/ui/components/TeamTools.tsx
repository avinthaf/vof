'use client';

import { useState } from 'react';
import { addTeammate } from '@/app/actions';
import type { User } from '@/lib/api';
import { ActionForm } from './ActionForm';
import { input, quiet } from './ui';

// TeamTools lists the team, and adds people or changes their role.
export function TeamTools({ users }: { users: User[] }) {
  const [open, setOpen] = useState(false);

  return (
    <>
      <button className={quiet} onClick={() => setOpen(true)}>Team</button>
      {open && (
        <div className="fixed inset-0 z-10 overflow-y-auto bg-black/40 p-4">
          <div role="dialog" aria-modal="true" className="mx-auto max-w-md space-y-3 rounded-lg bg-white p-4">
            <div className="flex items-center justify-between">
              <h2 className="font-semibold">Team</h2>
              <button className={quiet} onClick={() => setOpen(false)}>Close</button>
            </div>
            <ul className="text-sm text-slate-600">
              {users.map((u) => <li key={u.id}>ID {u.id}: {u.name} · {u.teamRole}</li>)}
            </ul>
            <ActionForm action={addTeammate} submit="Save" onDone={() => setOpen(false)}>
              <label className="block text-sm">Person’s ID
                <input name="userId" type="number" min={1} required className={input} />
              </label>
              <label className="block text-sm">Team role
                <select name="newRole" defaultValue="member" className={input}>
                  <option>member</option><option>admin</option>
                </select>
              </label>
              <p className="text-xs text-slate-500">
                A new person sees their ID after signing up. A team admin can save this.
              </p>
            </ActionForm>
          </div>
        </div>
      )}
    </>
  );
}

import { cookies } from 'next/headers';
import { ActionForm } from '@/components/ActionForm';
import { Board } from '@/components/Board';
import { input } from '@/components/ui';
import { load, type Page, type Task, type User } from '@/lib/api';
import { createTeam } from './actions';

export default async function Home() {
  // The list files state no cursor, so 100 is the most we can read.
  const [users, tasks] = await Promise.all([
    load<Page<User>>('/users?pageSize=100'),
    load<Page<Task>>('/tasks?pageSize=100'),
  ]);

  // With no team, the teammate list is empty. With one, it includes you.
  if (users.items.length === 0) {
    return (
      <div className="mx-auto max-w-sm">
        <h1 className="mb-3 text-lg font-semibold">Create your team</h1>
        <ActionForm action={createTeam} submit="Create team">
          <label className="block text-sm">Team name
            <input name="name" required maxLength={100} className={input} />
          </label>
        </ActionForm>
      </div>
    );
  }

  const email = (await cookies()).get('email')?.value;
  const me = users.items.find((u) => u.email.toLowerCase() === email)?.id;
  return <Board tasks={tasks.items} users={users.items} me={me} />;
}

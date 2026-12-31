import Link from 'next/link';
import { cookies } from 'next/headers';
import { ActionForm } from '@/components/ActionForm';
import { Board } from '@/components/Board';
import { BoardTools, NewBoardForm } from '@/components/BoardForms';
import { input } from '@/components/ui';
import { load, type BoardInfo, type Page, type Task, type User } from '@/lib/api';
import { createTeam } from './actions';

export default async function Home({ searchParams }: { searchParams: Promise<{ board?: string }> }) {
  // The list files state no cursor, so 100 is the most we can read.
  const users = await load<Page<User>>('/users?pageSize=100');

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

  const boards = (await load<Page<BoardInfo>>('/boards?pageSize=100')).items;
  if (boards.length === 0) {
    return (
      <div className="mx-auto max-w-sm">
        <h1 className="mb-3 text-lg font-semibold">You’re not on any boards yet</h1>
        <p className="mb-3 text-sm text-slate-500">Create one, or ask a board admin to add you.</p>
        <NewBoardForm />
      </div>
    );
  }

  const wanted = Number((await searchParams).board);
  const board = boards.find((b) => b.id === wanted) ?? boards[0];
  // The list holds only boards you're on, so their tasks open.
  const tasks = await load<Page<Task>>(`/tasks?boardId=${board.id}&pageSize=100`);

  const email = (await cookies()).get('email')?.value;
  const me = users.items.find((u) => u.email.toLowerCase() === email)?.id;
  return (
    <>
      <div className="mb-4 flex flex-wrap items-center gap-2">
        <nav aria-label="Boards" className="flex flex-wrap gap-1">
          {boards.map((b) => (
            <Link
              key={b.id}
              href={`/?board=${b.id}`}
              aria-current={b.id === board.id ? 'page' : undefined}
              className={`rounded-md px-3 py-2 text-sm ${b.id === board.id ? 'bg-indigo-100 font-medium text-indigo-800' : 'text-slate-600 hover:bg-slate-100'}`}
            >
              {b.title}
            </Link>
          ))}
        </nav>
        <BoardTools key={board.id} boardId={board.id} users={users.items} />
      </div>
      {board.description && <p className="mb-3 text-sm text-slate-500">{board.description}</p>}
      <Board key={board.id} boardId={board.id} tasks={tasks.items} users={users.items} me={me} />
    </>
  );
}

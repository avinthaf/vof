import Link from 'next/link';
import { cookies } from 'next/headers';
import { ActionForm } from '@/components/ActionForm';
import { Board } from '@/components/Board';
import { BoardTools, NewBoardForm } from '@/components/BoardForms';
import { TeamTools } from '@/components/TeamTools';
import { input } from '@/components/ui';
import { load, type BoardInfo, type Member, type Page, type Task, type User } from '@/lib/api';
import { createTeam } from './actions';

export default async function Home({ searchParams }: { searchParams: Promise<{ board?: string }> }) {
  // Only the first page is read, so 100 is the most shown.
  const users = await load<Page<User>>('/users?pageSize=100');

  const jar = await cookies();
  const email = jar.get('email')?.value;
  // Set at sign-up as "id:email".
  const [uid, owner] = jar.get('uid')?.value.split(/:(.*)/) ?? [];

  // With no team, the teammate list is empty. With one, it includes you.
  if (users.items.length === 0) {
    return (
      <div className="mx-auto max-w-sm">
        <h1 className="mb-3 text-lg font-semibold">Create your team</h1>
        {owner === email && (
          <p className="mb-3 text-sm text-slate-500">
            Joining a team instead? Give its admin your ID: <strong>{uid}</strong>.
          </p>
        )}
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
        <div className="mt-4"><TeamTools users={users.items} /></div>
      </div>
    );
  }

  const wanted = Number((await searchParams).board);
  const board = boards.find((b) => b.id === wanted) ?? boards[0];
  // The list holds only boards you're on, so their tasks open.
  const tasks = await load<Page<Task>>(`/tasks?boardId=${board.id}&pageSize=100`);

  const members = await load<Page<Member>>(`/boards/${board.id}/users?pageSize=100`);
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
        <BoardTools key={board.id} boardId={board.id} users={users.items} members={members.items} />
        <TeamTools users={users.items} />
      </div>
      {board.description && <p className="mb-3 text-sm text-slate-500">{board.description}</p>}
      <Board key={board.id} boardId={board.id} tasks={tasks.items} users={users.items} me={me} />
    </>
  );
}

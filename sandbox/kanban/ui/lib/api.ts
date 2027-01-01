// Server-only calls to the app that voc generated.
import 'server-only';
import { cookies } from 'next/headers';
import { redirect } from 'next/navigation';

const base = process.env.API_URL ?? 'http://localhost:18080';

export type Task = {
  id: number;
  title: string;
  status: string;
  priority: string;
  description: string | null;
  estimate: string | null;
  dueDate: string | null;
  assigneeId: number | null;
  reporterId: number;
  boardId: number;
  parentId: number | null;
};
export type BoardInfo = { id: number; title: string; description: string | null; teamId: number };
export type User = { id: number; name: string; email: string; teamId: number | null; teamRole: string };
// role is the person's role on one board.
export type Member = User & { role: string };
export type Notification = { id: number; title: string; createdAt: string };
export type Page<T> = { items: T[]; nextCursor?: string | null };
export type Reply = { ok: boolean; status: number; data: any; error: string; cookie: string | null };

// call sends one request, with the caller's session.
export async function call(method: string, path: string, body?: unknown): Promise<Reply> {
  const session = (await cookies()).get('session')?.value;
  const response = await fetch(base + path, {
    method,
    cache: 'no-store',
    headers: {
      'Content-Type': 'application/json',
      ...(session ? { Cookie: `session=${session}` } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await response.json().catch(() => null);
  return {
    ok: response.ok,
    status: response.status,
    data,
    error: response.ok ? '' : (data?.errors?.join('. ') ?? `request failed (${response.status})`),
    cookie: response.headers.get('set-cookie'),
  };
}

// load reads data, and sends signed-out people to the sign-in page.
export async function load<T>(path: string): Promise<T> {
  const reply = await call('GET', path);
  if (reply.status === 401) redirect('/login');
  if (!reply.ok) throw new Error(reply.error);
  return reply.data as T;
}

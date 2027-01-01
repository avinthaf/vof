'use server';

import { revalidatePath } from 'next/cache';
import { cookies } from 'next/headers';
import { redirect } from 'next/navigation';
import { call } from '@/lib/api';
import { toApi } from '@/lib/duration';

export type Result = { error: string; done?: number };

const text = (form: FormData, key: string) => String(form.get(key) ?? '').trim();

const cookieOptions = {
  httpOnly: true,
  sameSite: 'lax' as const,
  secure: process.env.COOKIE_SECURE === 'true',
  path: '/',
};

async function startSession(email: string, password: string): Promise<Result> {
  const reply = await call('POST', '/login', { email, password });
  const token = reply.cookie?.match(/session=([^;]+)/)?.[1];
  if (!reply.ok || !token) return { error: reply.error || 'sign in failed' };
  const jar = await cookies();
  jar.set('session', token, cookieOptions);
  // The API has no "who am I", so remember the email.
  jar.set('email', email.toLowerCase(), cookieOptions);
  redirect('/');
}

export async function signIn(_: Result, form: FormData): Promise<Result> {
  return startSession(text(form, 'email'), String(form.get('password') ?? ''));
}

export async function signUp(_: Result, form: FormData): Promise<Result> {
  const email = text(form, 'email');
  const password = String(form.get('password') ?? '');
  const reply = await call('POST', '/users', { name: text(form, 'name'), email, password });
  if (!reply.ok) return { error: reply.error };
  // Admins add people by ID, and only sign-up tells us ours.
  (await cookies()).set('uid', `${reply.data.id}:${email.toLowerCase()}`, cookieOptions);
  return startSession(email, password);
}

export async function signOut() {
  await call('POST', '/logout');
  const jar = await cookies();
  jar.delete('session');
  jar.delete('email');
  redirect('/login');
}

async function send(method: string, path: string, body?: unknown): Promise<Result> {
  const reply = await call(method, path, body);
  if (reply.status === 401) redirect('/login');
  if (!reply.ok) return { error: reply.error };
  revalidatePath('/', 'layout');
  return { error: '', done: Date.now() };
}

export async function createTeam(_: Result, form: FormData) {
  return send('POST', '/teams', { name: text(form, 'name') });
}

// addTeammate adds someone to the team, or changes their team role.
export async function addTeammate(_: Result, form: FormData) {
  return send('POST', '/team/users', {
    userId: Number(form.get('userId')),
    newRole: text(form, 'newRole'),
  });
}

export async function createBoard(_: Result, form: FormData) {
  const description = text(form, 'description');
  return send('POST', '/boards', { title: text(form, 'title'), ...(description ? { description } : {}) });
}

// addMember adds someone to a board, or changes their role there.
export async function addMember(_: Result, form: FormData) {
  return send('POST', `/boards/${Number(form.get('boardId'))}/users`, {
    userId: Number(form.get('userId')),
    newRole: text(form, 'newRole'),
  });
}

const fields = ['title', 'description', 'status', 'priority', 'estimate', 'dueDate', 'assigneeId', 'boardId', 'parentId'];

function value(key: string, raw: string) {
  if (raw === '') return null;
  if (key === 'estimate') return toApi(raw);
  return ['assigneeId', 'boardId', 'parentId'].includes(key) ? Number(raw) : raw;
}

// addLink adds the link fields. The API refuses one without the other.
function addLink(body: Record<string, unknown>, form: FormData) {
  const other = text(form, 'otherTaskId');
  const relationship = text(form, 'newRelationship');
  if (other) body.otherTaskId = Number(other);
  if (relationship) body.newRelationship = relationship;
}

// badEstimate explains an estimate we can't read.
function badEstimate(form: FormData): Result | null {
  const raw = text(form, 'estimate');
  if (raw === '' || toApi(raw) !== null) return null;
  return { error: 'Write the estimate like 1h, 45m, 1h33m or 2d4h.' };
}

export async function createTask(_: Result, form: FormData) {
  const refused = badEstimate(form);
  if (refused) return refused;
  const body: Record<string, unknown> = {};
  for (const key of fields) {
    const raw = text(form, key);
    if (raw !== '') body[key] = value(key, raw);
  }
  addLink(body, form);
  return send('POST', '/tasks', body);
}

// updateTask sends only what changed, so assignees aren't refused for untouched fields.
export async function updateTask(_: Result, form: FormData) {
  const refused = badEstimate(form);
  if (refused) return refused;
  const body: Record<string, unknown> = {};
  for (const key of fields) {
    const raw = text(form, key);
    const before = text(form, `old.${key}`);
    if (form.has(key) && raw.replace(/\r\n/g, '\n') !== before.replace(/\r\n/g, '\n')) {
      body[key] = value(key, raw);
    }
  }
  addLink(body, form);
  if (Object.keys(body).length === 0) return { error: '', done: Date.now() };
  return send('PATCH', `/tasks/${Number(form.get('id'))}`, body);
}

export async function moveTask(id: number, status: string) {
  return send('PATCH', `/tasks/${Number(id)}`, { status });
}

export async function deleteTask(id: number) {
  return send('DELETE', `/tasks/${Number(id)}`);
}

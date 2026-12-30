import Link from 'next/link';
import { load, type Notification, type Page } from '@/lib/api';

export default async function Notifications({ searchParams }: { searchParams: Promise<{ cursor?: string }> }) {
  const { cursor } = await searchParams;
  const page = await load<Page<Notification>>(
    '/notifications' + (cursor ? `?cursor=${encodeURIComponent(cursor)}` : ''),
  );
  return (
    <div className="mx-auto max-w-xl">
      <h1 className="mb-3 text-lg font-semibold">Notifications</h1>
      {page.items.length === 0 && <p className="text-sm text-slate-500">Nothing yet.</p>}
      <ul className="space-y-2">
        {page.items.map((n) => (
          <li key={n.id} className="rounded-md bg-white p-3 shadow-sm">
            <p className="text-sm">{n.title}</p>
            <time className="text-xs text-slate-500">{new Date(n.createdAt).toLocaleString()}</time>
          </li>
        ))}
      </ul>
      {page.nextCursor && (
        <Link className="mt-3 inline-block text-sm text-indigo-600" href={`/notifications?cursor=${page.nextCursor}`}>
          Older
        </Link>
      )}
    </div>
  );
}

import type { ReactNode } from 'react';
import Link from 'next/link';
import { cookies } from 'next/headers';
import { quiet } from '@/components/ui';
import { signOut } from './actions';
import './globals.css';

export const metadata = { title: 'Kanban' };

export default async function Layout({ children }: { children: ReactNode }) {
  const signedIn = (await cookies()).has('session');
  return (
    <html lang="en">
      <body className="min-h-screen bg-slate-50 text-slate-900">
        <header className="flex items-center gap-2 border-b border-slate-200 bg-white px-4 py-2">
          <Link href="/" className="mr-auto font-semibold">Kanban</Link>
          {signedIn && (
            <>
              <Link href="/notifications" className={quiet}>Notifications</Link>
              <form action={signOut}><button className={quiet}>Sign out</button></form>
            </>
          )}
        </header>
        <main className="mx-auto max-w-6xl p-4">{children}</main>
      </body>
    </html>
  );
}

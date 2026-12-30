'use client';

import { startTransition, useActionState, useEffect, useRef, type ReactNode } from 'react';
import type { Result } from '@/app/actions';
import { button } from './ui';

// ActionForm runs a server action and shows what the API refused.
export function ActionForm({
  action,
  submit,
  onDone,
  children,
}: {
  action: (previous: Result, form: FormData) => Promise<Result>;
  submit: string;
  onDone?: () => void;
  children: ReactNode;
}) {
  const [state, run, pending] = useActionState(action, { error: '' });
  const seen = useRef(state.done);
  useEffect(() => {
    if (state.done && state.done !== seen.current) {
      seen.current = state.done;
      onDone?.();
    }
  }, [state.done, onDone]);

  return (
    <form
      action={run}
      // React clears a form after its action. Sending it ourselves keeps the typing.
      onSubmit={(e) => {
        e.preventDefault();
        const data = new FormData(e.currentTarget);
        startTransition(() => run(data));
      }}
      className="space-y-3"
    >
      {children}
      {state.error && <p role="alert" className="text-sm text-red-600">{state.error}</p>}
      <button className={button} disabled={pending}>{submit}</button>
    </form>
  );
}
